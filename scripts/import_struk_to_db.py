#!/usr/bin/env python3
"""Import cleaned receipt OCR data (struk_cleaned.csv) and WebP photos into serambi-pos.

Idempotent importer using deterministic UUIDv5 keys so re-runs never duplicate
suppliers, purchases, or purchase_items. Defaults to --dry-run (safe mode).

Usage:
  python3 scripts/import_struk_to_db.py --dry-run
  python3 scripts/import_struk_to_db.py --apply --tenant-slug oren-berkah
  python3 scripts/import_struk_to_db.py --apply --tenant-id <uuid> --database-url postgres://...
"""

from __future__ import annotations

import argparse
import csv
import hashlib
import os
import re
import shutil
import subprocess
import sys
import uuid
from collections import OrderedDict
from dataclasses import dataclass, field
from decimal import Decimal, InvalidOperation
from pathlib import Path
from typing import Iterable, Optional

# Fixed namespace for deterministic UUIDv5 generation across re-runs.
IMPORT_NAMESPACE = uuid.UUID("7f3b8c2a-6d41-4e95-b1a8-92e4c7d0f318")

DEFAULT_CSV = "../struk_cleaned.csv"
DEFAULT_WEBP_DIR = "../struk_webp"
DEFAULT_STORAGE_DIR = "storage/public"
DEFAULT_MATCH_THRESHOLD = 0.75
DEFAULT_DOCKER_CONTAINER = "serambi-pos-pg"
DEFAULT_PG_USER = "serambi"
DEFAULT_PG_DB = "serambi_pos"

PAYMENT_STATUS_MAP = {
    "LUNAS": "PAID",
    "PAID": "PAID",
    "SEBAGIAN": "PARTIAL",
    "PARTIAL": "PARTIAL",
    "BELUM_LUNAS": "UNPAID",
    "TEMPO": "UNPAID",
    "UNPAID": "UNPAID",
    "TIDAK_DIKETAHUI": "UNPAID",
    "": "UNPAID",
}


@dataclass
class SupplierRecord:
    id: uuid.UUID
    name: str
    notes: str = "Diimpor dari struk_cleaned.csv"


@dataclass
class PurchaseItemRecord:
    id: uuid.UUID
    purchase_id: uuid.UUID
    raw_item_name: str
    unit_name: str
    qty: Decimal
    unit_cost: int
    subtotal: int
    suggested_product_id: Optional[uuid.UUID]
    match_score: Optional[float]
    product_id: Optional[uuid.UUID] = None
    suggested_sku: str = ""
    suggested_name: str = ""


@dataclass
class PurchaseRecord:
    id: uuid.UUID
    source_file: str
    supplier_id: Optional[uuid.UUID]
    supplier_name: str
    invoice_no: str
    purchase_date: str
    total_amount: int
    payment_status: str
    status: str  # 'NEEDS_SUPPLIER' | 'COMPLETED'
    webp_source_path: Optional[Path]
    receipt_filename: str
    notes: str
    items: list[PurchaseItemRecord] = field(default_factory=list)


@dataclass
class ImportPlan:
    suppliers: list[SupplierRecord]
    purchases: list[PurchaseRecord]
    missing_webp: list[str]
    total_rows: int
    needs_supplier_count: int
    completed_supplier_count: int
    matched_items_count: int
    unmatched_items_count: int


def normalize_spaces(value: str) -> str:
    return re.sub(r"\s+", " ", (value or "").strip())


def normalize_supplier_key(name: str) -> str:
    return normalize_spaces(name).casefold()


def parse_uuid_or_none(value: str) -> Optional[uuid.UUID]:
    text = (value or "").strip()
    if not text:
        return None
    try:
        return uuid.UUID(text)
    except ValueError:
        return None


def parse_float_or_none(value: str) -> Optional[float]:
    text = (value or "").strip().replace(",", ".")
    if not text:
        return None
    try:
        return float(text)
    except ValueError:
        return None


def parse_decimal(value: str, default: Decimal = Decimal("0")) -> Decimal:
    text = (value or "").strip()
    if not text:
        return default
    # Handle plain integers/decimals and thousand-separated strings.
    cleaned = re.sub(r"[^\d.,-]", "", text)
    if not cleaned:
        return default
    if "," in cleaned and "." in cleaned:
        if cleaned.rfind(",") > cleaned.rfind("."):
            cleaned = cleaned.replace(".", "").replace(",", ".")
        else:
            cleaned = cleaned.replace(",", "")
    elif "," in cleaned:
        parts = cleaned.split(",")
        if len(parts) == 2 and len(parts[1]) in (1, 2):
            cleaned = cleaned.replace(",", ".")
        else:
            cleaned = cleaned.replace(",", "")
    try:
        return Decimal(cleaned)
    except InvalidOperation:
        return default


def parse_int_amount(value: str, default: int = 0) -> int:
    text = (value or "").strip()
    if not text:
        return default
    cleaned = re.sub(r"[^\d.,-]", "", text)
    if re.fullmatch(r"-?\d{1,3}(\.\d{3})+", cleaned):
        cleaned = cleaned.replace(".", "")
    dec = parse_decimal(cleaned, Decimal(default))
    return int(dec.to_integral_value())


def normalize_payment_status(raw_status: str) -> str:
    status = normalize_spaces(raw_status).upper()
    return PAYMENT_STATUS_MAP.get(status, "UNPAID")


def deterministic_receipt_filename(source_file: str) -> str:
    digest = hashlib.sha256(source_file.encode("utf-8")).hexdigest()[:16]
    return f"struk-{digest}.webp"


def make_supplier_id(tenant_key: str, supplier_name: str) -> uuid.UUID:
    return uuid.uuid5(
        IMPORT_NAMESPACE,
        f"{tenant_key}:supplier:{normalize_supplier_key(supplier_name)}",
    )


def make_purchase_id(tenant_key: str, source_file: str) -> uuid.UUID:
    return uuid.uuid5(IMPORT_NAMESPACE, f"{tenant_key}:purchase:{source_file}")


def make_item_id(tenant_key: str, source_file: str, item_index: int) -> uuid.UUID:
    return uuid.uuid5(
        IMPORT_NAMESPACE,
        f"{tenant_key}:purchase_item:{source_file}:{item_index}",
    )


def build_purchase_notes(first_row: dict[str, str], source_file: str) -> str:
    parts = [f"Sumber: {source_file}"]
    raw_pay = normalize_spaces(first_row.get("status_bayar", "")).upper()
    if raw_pay:
        parts.append(f"Status bayar OCR: {raw_pay}")
    due_date = normalize_spaces(first_row.get("jatuh_tempo", ""))
    if due_date:
        parts.append(f"Jatuh tempo: {due_date}")
    clarity = normalize_spaces(first_row.get("kejelasan", ""))
    if clarity:
        parts.append(f"Kejelasan OCR: {clarity}")
    ai_note = normalize_spaces(first_row.get("catatan_ai", ""))
    if ai_note:
        parts.append(f"Catatan OCR: {ai_note}")
    return " | ".join(parts)


def resolve_webp_path(source_file: str, webp_dir: Path) -> Optional[Path]:
    stem = Path(source_file).stem
    candidate = webp_dir / f"{stem}.webp"
    if candidate.is_file():
        return candidate
    # Fallback case-insensitive match if filesystem casing differs.
    target_lower = f"{stem}.webp".casefold()
    if webp_dir.is_dir():
        for entry in webp_dir.iterdir():
            if entry.is_file() and entry.name.casefold() == target_lower:
                return entry
    return None


def build_import_plan(
    csv_path: Path,
    webp_dir: Path,
    tenant_key: str,
    match_threshold: float,
) -> ImportPlan:
    if not csv_path.is_file():
        raise FileNotFoundError(f"CSV file not found: {csv_path}")

    with csv_path.open("r", encoding="utf-8-sig", newline="") as fh:
        reader = csv.DictReader(fh)
        rows = list(reader)

    grouped: OrderedDict[str, list[dict[str, str]]] = OrderedDict()
    for row in rows:
        source_file = normalize_spaces(row.get("nama_file", ""))
        if not source_file:
            continue
        grouped.setdefault(source_file, []).append(row)

    suppliers_by_key: OrderedDict[str, SupplierRecord] = OrderedDict()
    purchases: list[PurchaseRecord] = []
    missing_webp: list[str] = []
    needs_supplier_count = 0
    completed_supplier_count = 0
    matched_items_count = 0
    unmatched_items_count = 0

    for source_file, receipt_rows in grouped.items():
        first = receipt_rows[0]
        raw_supplier = normalize_spaces(first.get("supplier", ""))
        status_supplier = normalize_spaces(first.get("status_supplier", "")).upper()

        needs_supplier = (status_supplier == "PERLU_ISI_SUPPLIER") or (not raw_supplier)
        supplier_id: Optional[uuid.UUID] = None
        if needs_supplier:
            purchase_status = "NEEDS_SUPPLIER"
            needs_supplier_count += 1
        else:
            purchase_status = "COMPLETED"
            completed_supplier_count += 1
            sup_key = normalize_supplier_key(raw_supplier)
            if sup_key not in suppliers_by_key:
                suppliers_by_key[sup_key] = SupplierRecord(
                    id=make_supplier_id(tenant_key, raw_supplier),
                    name=raw_supplier,
                )
            supplier_id = suppliers_by_key[sup_key].id

        webp_path = resolve_webp_path(source_file, webp_dir)
        if webp_path is None:
            missing_webp.append(source_file)

        purchase_id = make_purchase_id(tenant_key, source_file)
        items: list[PurchaseItemRecord] = []
        subtotal_sum = 0
        for idx, row in enumerate(receipt_rows):
            raw_item_name = normalize_spaces(row.get("nama_barang", "")) or "(item tanpa nama)"
            unit_name = normalize_spaces(row.get("satuan", ""))
            qty = max(Decimal("0"), parse_decimal(row.get("qty", ""), Decimal("0")))
            unit_cost = max(0, parse_int_amount(row.get("harga_satuan", ""), 0))
            subtotal = max(0, parse_int_amount(row.get("subtotal", ""), 0))
            subtotal_sum += subtotal

            suggested_pid = parse_uuid_or_none(row.get("saran_product_id", ""))
            score = parse_float_or_none(row.get("skor_match", ""))
            product_id: Optional[uuid.UUID] = None
            if (
                suggested_pid is not None
                and score is not None
                and score >= match_threshold
            ):
                product_id = suggested_pid
                matched_items_count += 1
            else:
                unmatched_items_count += 1

            items.append(
                PurchaseItemRecord(
                    id=make_item_id(tenant_key, source_file, idx),
                    purchase_id=purchase_id,
                    raw_item_name=raw_item_name,
                    unit_name=unit_name,
                    qty=qty,
                    unit_cost=unit_cost,
                    subtotal=subtotal,
                    suggested_product_id=suggested_pid,
                    match_score=score,
                    product_id=product_id,
                    suggested_sku=normalize_spaces(row.get("saran_sku", "")),
                    suggested_name=normalize_spaces(row.get("saran_nama_produk", "")),
                )
            )

        total_amount = max(0, parse_int_amount(first.get("total_nota", ""), 0))
        if total_amount == 0 and subtotal_sum > 0:
            total_amount = subtotal_sum

        purchase_date = normalize_spaces(first.get("tanggal", ""))
        invoice_no = normalize_spaces(first.get("no_nota", ""))
        payment_status = normalize_payment_status(first.get("status_bayar", ""))

        purchases.append(
            PurchaseRecord(
                id=purchase_id,
                source_file=source_file,
                supplier_id=supplier_id,
                supplier_name=raw_supplier,
                invoice_no=invoice_no,
                purchase_date=purchase_date,
                total_amount=total_amount,
                payment_status=payment_status,
                status=purchase_status,
                webp_source_path=webp_path,
                receipt_filename=deterministic_receipt_filename(source_file),
                notes=build_purchase_notes(first, source_file),
                items=items,
            )
        )

    return ImportPlan(
        suppliers=list(suppliers_by_key.values()),
        purchases=purchases,
        missing_webp=missing_webp,
        total_rows=len(rows),
        needs_supplier_count=needs_supplier_count,
        completed_supplier_count=completed_supplier_count,
        matched_items_count=matched_items_count,
        unmatched_items_count=unmatched_items_count,
    )


def sql_literal(value: object) -> str:
    if value is None:
        return "NULL"
    if isinstance(value, bool):
        return "TRUE" if value else "FALSE"
    if isinstance(value, (int, Decimal)):
        return str(value)
    if isinstance(value, uuid.UUID):
        return f"'{value}'"
    text = str(value).replace("\x00", "").replace("'", "''")
    return f"'{text}'"


class DbRunner:
    """Thin DB runner supporting psycopg v3 (preferred) with psql/docker fallback."""

    def __init__(
        self,
        database_url: Optional[str],
        docker_container: str,
        pg_user: str,
        pg_db: str,
    ) -> None:
        self.database_url = (database_url or "").strip() or os.environ.get("DATABASE_URL", "").strip()
        self.docker_container = docker_container
        self.pg_user = pg_user
        self.pg_db = pg_db
        self._psycopg = self._try_import_psycopg()

    @staticmethod
    def _try_import_psycopg():
        try:
            import psycopg  # type: ignore

            return psycopg
        except ImportError:
            return None

    def _psql_cmd(self, extra_args: list[str]) -> list[str]:
        if self.database_url and shutil.which("psql"):
            return ["psql", self.database_url, "-v", "ON_ERROR_STOP=1", *extra_args]
        if shutil.which("docker"):
            return [
                "docker",
                "exec",
                "-i",
                self.docker_container,
                "psql",
                "-U",
                self.pg_user,
                "-d",
                self.pg_db,
                "-v",
                "ON_ERROR_STOP=1",
                *extra_args,
            ]
        raise RuntimeError(
            "No database client available: install psycopg, install psql with DATABASE_URL, or ensure docker is available."
        )

    def mode_label(self) -> str:
        if self._psycopg and self.database_url:
            return "psycopg"
        if self.database_url and shutil.which("psql"):
            return "psql"
        return f"docker exec ({self.docker_container})"

    def query_rows(self, sql: str) -> list[list[str]]:
        if self._psycopg and self.database_url:
            with self._psycopg.connect(self.database_url) as conn:
                with conn.cursor() as cur:
                    cur.execute(sql)
                    return [["" if c is None else str(c) for c in row] for row in cur.fetchall()]
        cmd = self._psql_cmd(["-At", "-F", "\t", "-c", sql])
        out = subprocess.check_output(cmd, text=True)
        lines = [ln for ln in out.splitlines() if ln.strip()]
        return [ln.split("\t") for ln in lines]

    def execute_statements_tx(self, sql_script: str) -> None:
        if self._psycopg and self.database_url:
            with self._psycopg.connect(self.database_url) as conn:
                with conn.transaction():
                    with conn.cursor() as cur:
                        cur.execute(sql_script)
            return
        cmd = self._psql_cmd(["--single-transaction"])
        proc = subprocess.run(cmd, input=sql_script, text=True, capture_output=True)
        if proc.returncode != 0:
            raise RuntimeError(
                f"psql failed (exit {proc.returncode}): {proc.stderr.strip() or proc.stdout.strip()}"
            )


def resolve_tenant(
    db: DbRunner,
    tenant_id_arg: Optional[str],
    tenant_slug_arg: Optional[str],
) -> tuple[uuid.UUID, str]:
    if tenant_id_arg:
        tid = parse_uuid_or_none(tenant_id_arg)
        if tid is None:
            raise ValueError(f"Invalid --tenant-id UUID: {tenant_id_arg}")
        rows = db.query_rows(
            f"SELECT id, slug FROM tenants WHERE id = {sql_literal(tid)} LIMIT 1;"
        )
        if not rows:
            raise RuntimeError(f"Tenant ID not found in database: {tid}")
        return uuid.UUID(rows[0][0]), rows[0][1]

    if tenant_slug_arg:
        rows = db.query_rows(
            f"SELECT id, slug FROM tenants WHERE slug = {sql_literal(tenant_slug_arg.strip())} LIMIT 1;"
        )
        if not rows:
            raise RuntimeError(f"Tenant slug not found in database: {tenant_slug_arg}")
        return uuid.UUID(rows[0][0]), rows[0][1]

    rows = db.query_rows(
        "SELECT id, slug FROM tenants WHERE subscription_status IN ('ACTIVE', 'TRIAL', 'GRACE') "
        "ORDER BY created_at ASC LIMIT 2;"
    )
    if not rows:
        rows = db.query_rows("SELECT id, slug FROM tenants ORDER BY created_at ASC LIMIT 2;")
    if not rows:
        raise RuntimeError("No tenants found in database.")
    if len(rows) > 1:
        print(
            f"[warn] Multiple active tenants found; defaulting to oldest tenant '{rows[0][1]}' ({rows[0][0]}). "
            "Pass --tenant-id or --tenant-slug to target a specific tenant.",
            file=sys.stderr,
        )
    return uuid.UUID(rows[0][0]), rows[0][1]


def fetch_existing_product_ids(db: DbRunner, tenant_id: uuid.UUID) -> set[uuid.UUID]:
    rows = db.query_rows(
        f"SELECT id FROM products WHERE tenant_id = {sql_literal(tenant_id)};"
    )
    found: set[uuid.UUID] = set()
    for row in rows:
        parsed = parse_uuid_or_none(row[0])
        if parsed is not None:
            found.add(parsed)
    return found


def copy_receipt_photos(
    purchases: Iterable[PurchaseRecord],
    storage_dir: Path,
    tenant_id: uuid.UUID,
) -> tuple[int, int]:
    """Copy WebP receipts into <storage_dir>/<tenant_id>/receipts/<filename>.webp.

    Matches internal/storage/local.go convention so files are served at
    /media/<tenant_id>/receipts/<filename>.webp.
    """
    target_dir = storage_dir / str(tenant_id) / "receipts"
    target_dir.mkdir(parents=True, exist_ok=True)
    copied = 0
    skipped = 0
    for purchase in purchases:
        if purchase.webp_source_path is None:
            continue
        dest = target_dir / purchase.receipt_filename
        if dest.is_file() and dest.stat().st_size == purchase.webp_source_path.stat().st_size:
            skipped += 1
            continue
        shutil.copy2(purchase.webp_source_path, dest)
        copied += 1
    return copied, skipped


def generate_import_sql(
    plan: ImportPlan,
    tenant_id: uuid.UUID,
) -> str:
    lines: list[str] = ["SET standard_conforming_strings = on;"]

    for sup in plan.suppliers:
        lines.append(
            "INSERT INTO suppliers (id, tenant_id, name, phone, address, notes, is_active) VALUES ("
            f"{sql_literal(sup.id)}, {sql_literal(tenant_id)}, {sql_literal(sup.name)}, "
            f"'', '', {sql_literal(sup.notes)}, TRUE"
            ") ON CONFLICT (id) DO NOTHING;"
        )

    for p in plan.purchases:
        receipt_url = (
            f"/media/{tenant_id}/receipts/{p.receipt_filename}"
            if p.webp_source_path is not None
            else ""
        )
        purchase_date_sql = sql_literal(p.purchase_date) if p.purchase_date else "CURRENT_DATE"
        lines.append(
            "INSERT INTO purchases ("
            "id, tenant_id, supplier_id, invoice_no, purchase_date, total_amount, "
            "payment_status, status, receipt_photo_url, notes, created_by"
            ") VALUES ("
            f"{sql_literal(p.id)}, {sql_literal(tenant_id)}, {sql_literal(p.supplier_id)}, "
            f"{sql_literal(p.invoice_no)}, {purchase_date_sql}, {sql_literal(p.total_amount)}, "
            f"{sql_literal(p.payment_status)}, {sql_literal(p.status)}, "
            f"{sql_literal(receipt_url)}, {sql_literal(p.notes)}, NULL"
            ") ON CONFLICT (id) DO NOTHING;"
        )
        for item in p.items:
            lines.append(
                "INSERT INTO purchase_items ("
                "id, tenant_id, purchase_id, product_id, raw_item_name, unit_name, "
                "qty, unit_cost, subtotal, expiry_date, batch_id"
                ") VALUES ("
                f"{sql_literal(item.id)}, {sql_literal(tenant_id)}, {sql_literal(item.purchase_id)}, "
                f"{sql_literal(item.product_id)}, {sql_literal(item.raw_item_name)}, "
                f"{sql_literal(item.unit_name)}, {sql_literal(item.qty)}, "
                f"{sql_literal(item.unit_cost)}, {sql_literal(item.subtotal)}, NULL, NULL"
                ") ON CONFLICT (id) DO NOTHING;"
            )

    return "\n".join(lines) + "\n"


def print_summary(
    plan: ImportPlan,
    mode: str,
    csv_path: Path,
    webp_dir: Path,
    storage_dir: Path,
    match_threshold: float,
    tenant_label: str,
) -> None:
    total_items = plan.matched_items_count + plan.unmatched_items_count
    print(f"=== Struk Import Summary ({mode}) ===")
    print(f"CSV               : {csv_path}")
    print(f"WebP dir          : {webp_dir}")
    print(f"Storage dir       : {storage_dir} -> /media/{tenant_label}/receipts/*.webp")
    print(f"Tenant            : {tenant_label}")
    print(f"Match threshold   : {match_threshold:.2f}")
    print(f"Total CSV rows    : {plan.total_rows}")
    print(f"Total receipts    : {len(plan.purchases)}")
    print(f"  COMPLETED       : {plan.completed_supplier_count} (valid supplier)")
    print(f"  NEEDS_SUPPLIER  : {plan.needs_supplier_count} (PERLU_ISI_SUPPLIER / empty)")
    print(f"Unique suppliers  : {len(plan.suppliers)}")
    print(f"Total items       : {total_items}")
    print(f"  Matched products: {plan.matched_items_count} (skor_match >= {match_threshold:.2f})")
    print(f"  Unmatched raw   : {plan.unmatched_items_count} (product_id = NULL)")
    print(f"Missing WebP      : {len(plan.missing_webp)}")
    if plan.missing_webp:
        for fn in plan.missing_webp:
            print(f"  - {fn}")


def parse_args(argv: Optional[list[str]] = None) -> argparse.Namespace:
    parser = argparse.ArgumentParser(
        description="Import struk_cleaned.csv and WebP receipt photos into serambi-pos (idempotent)."
    )
    parser.add_argument("--csv", default=DEFAULT_CSV, help=f"Path to CSV file (default: {DEFAULT_CSV})")
    parser.add_argument(
        "--webp-dir",
        default=DEFAULT_WEBP_DIR,
        help=f"Directory containing .webp receipts (default: {DEFAULT_WEBP_DIR})",
    )
    parser.add_argument(
        "--storage-dir",
        default=DEFAULT_STORAGE_DIR,
        help=(
            f"Local storage public root directory matching LOCAL_STORAGE_DIR (default: {DEFAULT_STORAGE_DIR}). "
            "Receipt photos are stored under <storage-dir>/<tenant_id>/receipts/."
        ),
    )
    parser.add_argument("--tenant-id", default=None, help="Target tenant UUID")
    parser.add_argument("--tenant-slug", default=None, help="Target tenant slug")
    parser.add_argument(
        "--database-url",
        default=None,
        help="PostgreSQL connection URL (falls back to DATABASE_URL env or docker exec psql)",
    )
    parser.add_argument(
        "--match-threshold",
        type=float,
        default=DEFAULT_MATCH_THRESHOLD,
        help=(
            f"Minimum skor_match to populate purchase_items.product_id (default: {DEFAULT_MATCH_THRESHOLD}). "
            "Below threshold, product_id stays NULL and raw_item_name is preserved."
        ),
    )
    parser.add_argument(
        "--docker-container",
        default=DEFAULT_DOCKER_CONTAINER,
        help=f"Docker Postgres container name for fallback (default: {DEFAULT_DOCKER_CONTAINER})",
    )
    parser.add_argument("--pg-user", default=DEFAULT_PG_USER, help=f"Postgres user for docker fallback (default: {DEFAULT_PG_USER})")
    parser.add_argument("--pg-db", default=DEFAULT_PG_DB, help=f"Postgres database for docker fallback (default: {DEFAULT_PG_DB})")

    mode_group = parser.add_mutually_exclusive_group()
    mode_group.add_argument(
        "--dry-run",
        action="store_true",
        help="Preview import summary without copying files or writing to DB (default)",
    )
    mode_group.add_argument(
        "--apply",
        action="store_true",
        help="Copy WebP photos and execute transactional idempotent DB import",
    )
    return parser.parse_args(argv)


def main(argv: Optional[list[str]] = None) -> int:
    args = parse_args(argv)
    if not (0.0 <= args.match_threshold <= 1.0):
        print("Error: --match-threshold must be between 0.0 and 1.0", file=sys.stderr)
        return 2

    csv_path = Path(args.csv)
    webp_dir = Path(args.webp_dir)
    storage_dir = Path(args.storage_dir)
    apply_mode = bool(args.apply)

    if not apply_mode:
        tenant_label = args.tenant_id or args.tenant_slug or "<tenant_id>"
        plan = build_import_plan(csv_path, webp_dir, tenant_label, args.match_threshold)
        print_summary(
            plan=plan,
            mode="DRY-RUN",
            csv_path=csv_path,
            webp_dir=webp_dir,
            storage_dir=storage_dir,
            match_threshold=args.match_threshold,
            tenant_label=tenant_label,
        )
        print("\nDry-run complete. No files copied and no database changes made.")
        print("Re-run with --apply (and --tenant-id / --tenant-slug) to execute import.")
        return 0

    db = DbRunner(
        database_url=args.database_url,
        docker_container=args.docker_container,
        pg_user=args.pg_user,
        pg_db=args.pg_db,
    )
    print(f"DB backend        : {db.mode_label()}")
    tenant_id, tenant_slug = resolve_tenant(db, args.tenant_id, args.tenant_slug)
    plan = build_import_plan(csv_path, webp_dir, str(tenant_id), args.match_threshold)

    # Guard against FK failures if a high-confidence saran_product_id doesn't exist in this tenant.
    if plan.matched_items_count > 0:
        existing_pids = fetch_existing_product_ids(db, tenant_id)
        dropped = 0
        for p in plan.purchases:
            for item in p.items:
                if item.product_id is not None and item.product_id not in existing_pids:
                    item.product_id = None
                    dropped += 1
        if dropped > 0:
            plan.matched_items_count -= dropped
            plan.unmatched_items_count += dropped
            print(
                f"[warn] {dropped} suggested product_id(s) not found in tenant {tenant_slug}; set to NULL.",
                file=sys.stderr,
            )

    print_summary(
        plan=plan,
        mode="APPLY",
        csv_path=csv_path,
        webp_dir=webp_dir,
        storage_dir=storage_dir,
        match_threshold=args.match_threshold,
        tenant_label=f"{tenant_slug} ({tenant_id})",
    )

    sql_script = generate_import_sql(plan, tenant_id)
    db.execute_statements_tx(sql_script)
    copied, skipped = copy_receipt_photos(plan.purchases, storage_dir, tenant_id)
    print(
        f"\nApply complete. Transaction committed. "
        f"WebP photos copied: {copied}, already present: {skipped}."
    )
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
