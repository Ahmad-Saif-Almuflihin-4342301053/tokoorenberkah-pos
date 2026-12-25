import {
  DUMMY_STORE,
  DUMMY_PRODUCTS,
  DUMMY_CUSTOMERS,
  DUMMY_INITIAL_ORDERS,
  DUMMY_INITIAL_SHIFT,
  DUMMY_SHIFT_HISTORY,
  DUMMY_INITIAL_WRITEOFFS,
  DUMMY_INITIAL_PRICE_ALERTS,
} from './mockData.js';
import { matchCatalog } from './quickTypeParser.js';
import {
  validateQrisPayload,
  generateDynamicQris,
  extractQrisMeta,
  renderQrToCanvas,
  inspectStaticQrisInput,
  decodeQrFromImageData,
  decodeQrisFromImageFile,
} from './qrisEmvco.js';
import { apiClient, LAST_TENANT_SLUG_KEY } from './api.js?v=20261223g';
import {
  PRINTER_PREFS_KEY,
  detectPrinterCapabilities,
  defaultPrinterMode,
  loadPrinterPrefs,
  savePrinterPrefs,
  buildEscPosBytes,
  buildEscPosReceiptBase64,
  buildRawBtUrl,
  connectBluetoothBlePrinter,
  connectSerialPrinter,
  formatPrinterError,
} from './thermalPrinter.js?v=20261215c';

export {
  buildEscPosBytes,
  buildEscPosReceiptBase64,
  buildRawBtUrl,
  loadPrinterPrefs,
  savePrinterPrefs,
  detectPrinterCapabilities,
  defaultPrinterMode,
  connectBluetoothBlePrinter,
  connectSerialPrinter,
  formatPrinterError,
};

const STORAGE_KEY = 'serambi_proto_state_v6';
const SCHEME_KEY = 'serambi_color_scheme';
const NAV_TAB_IDS = new Set([
  'beranda', 'kasir', 'transaksi', 'laci', 'barang', 'kulakan', 'opname',
  'retur', 'supplier', 'pelanggan', 'laporan', 'menu', 'pengaturan',
]);

function sameNavLayer(a, b) {
  if (!a && !b) return true;
  if (!a || !b) return false;
  return a.type === b.type && a.id === b.id;
}

export function computeTourCardPlacement({
  targetRect,
  viewportWidth = 360,
  viewportHeight = 760,
  cardWidth = 312,
  cardHeight = 164,
  pad = 12,
} = {}) {
  const vw = Math.max(300, Number(viewportWidth || 360));
  const vh = Math.max(400, Number(viewportHeight || 760));
  const cw = Math.min(Number(cardWidth || 312), vw - pad * 2);
  const ch = Math.max(110, Number(cardHeight || 164));
  const pointerGap = 44;

  const r = targetRect || { left: vw / 2 - 40, top: vh / 2 - 20, right: vw / 2 + 40, bottom: vh / 2 + 20, width: 80, height: 40 };
  const centerX = r.left + r.width / 2;
  const spaceBelow = vh - r.bottom;
  const spaceAbove = r.top;
  const placeBelow = spaceBelow >= ch + pointerGap + pad || spaceBelow >= spaceAbove;

  const rawLeft = centerX - cw / 2;
  const left = Math.round(Math.max(pad, Math.min(rawLeft, vw - cw - pad)));

  let top;
  let pointerTop;
  let pointerDir;
  if (placeBelow) {
    pointerDir = 'up';
    pointerTop = Math.round(Math.min(vh - ch - 46, r.bottom + 10));
    top = Math.round(Math.min(vh - ch - pad, Math.max(r.bottom + pointerGap, pointerTop + 36)));
  } else {
    pointerDir = 'down';
    pointerTop = Math.round(Math.max(ch + pad + 6, r.top - 44));
    top = Math.round(Math.max(pad, Math.min(r.top - ch - pointerGap, pointerTop - ch - 8)));
  }

  const pointerLeft = Math.round(Math.max(pad + 6, Math.min(centerX - 17, vw - pad - 40)));
  return {
    top,
    left,
    placement: placeBelow ? 'below' : 'above',
    pointerTop,
    pointerLeft,
    pointerDir,
  };
}

// Full standard units verified from real store backup + KG for loose weight
export const STORE_UNITS = Object.freeze([
  '1/4 KG',
  '1/2 KG',
  '3/4 KG',
  'KG',
  'GRAM',
  '1/4 LITER',
  '1/2 LITER',
  'LITER',
  'ML',
  '1/2 LUSIN',
  'LUSIN',
  'PCS',
  'BUNGKUS',
  'SACHET',
  'RENTENG',
  'IKAT',
  'PAK',
  'SLOP',
  'ROLL',
  'LEMBAR',
  'SET',
  'BOX',
  'DUS',
  'BAL',
  'SAK',
  'BOTOL',
  'KALENG',
  'POUCH',
  'JERIGEN',
  'GALON',
  'TUMPUK',
]);

export function wholesaleTotalPreview(unit) {
  if (!unit) return '';
  const minRaw = String(unit.wholesale_min_qty ?? '').trim().replace(',', '.');
  const min = Number(minRaw);
  const price = parseRupiahInput(unit.wholesale_price);
  if (!Number.isFinite(min) || min <= 0 || price <= 0) return '';
  const unitName = String(unit.unit || 'SATUAN').trim().toUpperCase() || 'SATUAN';
  const total = Math.round(min * price);
  return `Total ${minRaw} ${unitName} = ${formatRp(total)}`;
}

export function setBaseUnitRow(form, idx) {
  if (!form || !Array.isArray(form.units) || idx < 0 || idx >= form.units.length) return;
  const target = form.units[idx];
  const rawTargetOrig = Number(String(target._orig_conversion ?? target.conversion ?? 1).replace(',', '.'));
  const factor = Number.isFinite(rawTargetOrig) && rawTargetOrig > 0 ? rawTargetOrig : 1;
  form.units.forEach((row, i) => {
    const isBase = i === idx;
    row.is_base = isBase;
    if (row._orig_conversion === undefined) {
      const c = Number(String(row.conversion ?? 1).replace(',', '.'));
      row._orig_conversion = Number.isFinite(c) && c > 0 ? c : 1;
    }
    if (isBase) {
      row.conversion = '1';
    } else if (factor > 0) {
      row.conversion = String(roundQty(Number(row._orig_conversion) / factor));
    }
  });
}

export function computeBaseUnitSwitchMeta(form) {
  if (!form || !Array.isArray(form.units) || form.units.length === 0) {
    return {
      changed: false,
      converted: false,
      factor: 1,
      oldBaseUnit: '',
      newBaseUnit: '',
      previewStock: 0,
      previewCost: 0,
    };
  }
  const oldBaseUnit = String(form.orig_base_unit || form.base_unit || '').trim().toUpperCase();
  const baseRow = form.units.find((u) => u.is_base === true) || form.units[0];
  const newBaseUnit = String(baseRow?.unit || '').trim().toUpperCase();
  const rawOrigConv = Number(String(baseRow?._orig_conversion ?? baseRow?.conversion ?? 1).replace(',', '.'));
  const factor = Number.isFinite(rawOrigConv) && rawOrigConv > 0 ? rawOrigConv : 1;
  const changed = Boolean(oldBaseUnit && newBaseUnit && oldBaseUnit !== newBaseUnit);
  const converted = changed && Math.abs(factor - 1) > 0.0001;
  const origStock = Number(form.orig_stock ?? form.stock ?? 0);
  const origCost = Number(form.orig_cost_price ?? parseRupiahInput(form.cost_price) ?? 0);
  return {
    changed,
    converted,
    factor: converted ? factor : 1,
    oldBaseUnit,
    newBaseUnit,
    previewStock: converted ? roundQty(origStock / factor) : origStock,
    previewCost: converted ? Math.round(origCost * factor) : origCost,
  };
}

export function parseAndValidateUnits(unitRows) {
  if (!Array.isArray(unitRows) || unitRows.length === 0) {
    return { error: 'Minimal harus ada 1 satuan jual.', units: [], baseUnit: 'PCS' };
  }

  const hasExplicitBase = unitRows.some((r) => typeof r.is_base === 'boolean');
  if (hasExplicitBase) {
    const baseCount = unitRows.filter((r) => r.is_base === true).length;
    if (baseCount !== 1) {
      return { error: 'Pilih tepat 1 satuan sebagai satuan dasar.', units: [], baseUnit: 'PCS' };
    }
  }

  const seen = new Set();
  const units = [];
  const baseRow = hasExplicitBase
    ? unitRows.find((r) => r.is_base === true)
    : unitRows.find((r) => roundQty(String(r.conversion ?? '1').replace(',', '.')) === 1);
  const baseRetail = baseRow ? parseRupiahInput(baseRow.retail_price) : 0;

  for (let i = 0; i < unitRows.length; i += 1) {
    const row = unitRows[i];
    const unitName = String(row.unit || '')
      .trim()
      .toUpperCase();
    if (!unitName) {
      return { error: `Nama satuan ke-${i + 1} wajib diisi (mis. PAK, DUS, SLOP).`, units: [], baseUnit: 'PCS' };
    }
    if (seen.has(unitName)) {
      return { error: `Satuan "${unitName}" ganda. Gunakan nama satuan yang berbeda.`, units: [], baseUnit: 'PCS' };
    }
    seen.add(unitName);

    const conversion = roundQty(String(row.conversion ?? '1').replace(',', '.'));
    if (!Number.isFinite(conversion) || conversion <= 0) {
      return { error: `Isi / konversi untuk satuan ${unitName} harus lebih dari 0.`, units: [], baseUnit: 'PCS' };
    }

    let retail = parseRupiahInput(row.retail_price);
    if (retail <= 0 && conversion > 1 && baseRetail > 0) {
      retail = Math.round(baseRetail * conversion);
    }
    if (retail <= 0) {
      return { error: `Harga normal satuan ${unitName} wajib diisi > Rp 0.`, units: [], baseUnit: 'PCS' };
    }

    const wsMinRaw = String(row.wholesale_min_qty ?? '').trim();
    const wsPriceRaw = String(row.wholesale_price ?? '').trim();
    let wsMin = null;
    let wsPrice = null;

    if (wsMinRaw !== '' || wsPriceRaw !== '') {
      wsPrice = parseRupiahInput(wsPriceRaw);
      wsMin = wsMinRaw === '' ? null : roundQty(wsMinRaw.replace(',', '.'));
      if (wsPrice <= 0 || wsPrice >= retail) {
        return {
          error: `Harga grosir ${unitName} harus lebih murah dari harga normal (Rp ${retail.toLocaleString('id-ID')}).`,
          units: [],
          baseUnit: 'PCS',
        };
      }
      if (wsMin !== null && (!Number.isFinite(wsMin) || wsMin < 2)) {
        return {
          error: `Minimal beli grosir ${unitName} minimal 2 (atau kosongkan jika khusus langganan).`,
          units: [],
          baseUnit: 'PCS',
        };
      }
    }

    units.push({
      unit: unitName,
      conversion,
      barcode: row.barcode || null,
      retail_price: retail,
      wholesale_min_qty: wsMin,
      wholesale_price: wsPrice,
    });
  }

  const baseUnitRow =
    units.find((u) => u.conversion === 1) ||
    [...units].sort((a, b) => a.conversion - b.conversion)[0];

  return { error: '', units, baseUnit: baseUnitRow.unit };
}

function clone(obj) {
  return JSON.parse(JSON.stringify(obj));
}

function roundQty(n) {
  return Math.round(Number(n) * 1000) / 1000;
}

/**
 * Parser desimal/kuantitas ramah locale Indonesia untuk input stok & qty.
 * - Titik ribuan: "1.000" → 1000, "1.250.000" → 1250000
 * - Koma desimal: "1,5" → 1.5, "1.250,5" → 1250.5
 * Mengembalikan NaN untuk input rusak ("10,,5", "10 pcs") agar tidak diam-diam
 * menjadi 0/null dan mereset stok di backend.
 */
export function parseDecimalInput(raw) {
  const s = String(raw ?? '').trim();
  if (!s) return NaN;
  if (!/^\d[\d.,]*$/.test(s)) return NaN;

  let normalized;
  if (s.includes(',')) {
    if ((s.match(/,/g) || []).length > 1) return NaN;
    const [intPart, fracPart] = s.split(',');
    if (!fracPart) return NaN;
    if (!/^\d+$/.test(intPart) && !/^\d{1,3}(\.\d{3})*$/.test(intPart)) return NaN;
    normalized = `${intPart.replace(/\./g, '')}.${fracPart}`;
  } else if (s.includes('.')) {
    if (/^\d{1,3}(\.\d{3})+$/.test(s)) {
      normalized = s.replace(/\./g, '');
    } else if (/^\d+\.\d+$/.test(s)) {
      normalized = s;
    } else {
      return NaN;
    }
  } else {
    normalized = s;
  }

  const n = Number(normalized);
  return Number.isFinite(n) ? n : NaN;
}

/** Stok opsional: kosong → 0, invalid → NaN (agar pemanggil bisa menolak). */
function parseStockInput(raw) {
  const s = String(raw ?? '').trim();
  if (s === '') return 0;
  return parseDecimalInput(s);
}

/** Satuan dasar sebuah produk (konversi 1), fallback ke units[0]. */
function pickBaseUnit(product) {
  const units = Array.isArray(product?.units) ? product.units : [];
  return units.find((u) => Number(u.conversion) === 1) || units[0] || null;
}

function parseRupiahInput(val) {
  const digits = String(val ?? '').replace(/[^0-9]/g, '');
  return digits ? Math.max(0, parseInt(digits, 10)) : 0;
}

function groupRupiahDigits(digits) {
  if (!digits) return '';
  return digits.replace(/^0+(?=\d)/, '').replace(/\B(?=(\d{3})+(?!\d))/g, '.');
}

/**
 * Normalisasi nomor HP/WA ke digit saja dengan awalan 0 (08xx), supaya
 * pencarian "0812..." tetap cocok walau nomor tersimpan sebagai "62812...".
 */
function normalizePhoneDigits(val) {
  return String(val ?? '').replace(/[^0-9]/g, '').replace(/^62/, '0');
}

/** Cek nomor HP terhadap kata kunci pencarian, toleran format 08 vs 628. */
function phoneMatches(phone, query) {
  const p = normalizePhoneDigits(phone);
  const q = normalizePhoneDigits(query);
  if (!p || !q) return false;
  return p.includes(q) || p.replace(/^0/, '').includes(q.replace(/^0/, ''));
}

/**
 * Tampilan nominal untuk KETIKAN USER (x-model input text).
 * Titik dianggap pemisah ribuan: "12.500" → "12.500" → parse = 12500.
 * Jangan pakai untuk nilai dari API (NUMERIC), gunakan formatRupiahValue.
 */
function formatRupiahInput(val) {
  return groupRupiahDigits(String(val ?? '').replace(/[^0-9]/g, ''));
}

/**
 * Tampilan nominal untuk NILAI NUMERIK API/DB (NUMERIC(12,3)).
 * Nilai dibulatkan dulu ke integer, sehingga "15.500" (desimal 15,5 dari DB)
 * tidak terbaca sebagai lima belas ribu lima ratus (bug 1.000x).
 */
export function formatRupiahValue(val) {
  if (val === '' || val === null || val === undefined) return '';
  const n = Number(val);
  if (!Number.isFinite(n)) return '';
  return groupRupiahDigits(String(Math.max(0, Math.round(n))));
}

/**
 * Posisi kursor (indeks karakter) di string terformat agar berada tepat setelah
 * digit ke-`digitsBefore`. `digitsBefore <= 0` → kembali ke awal (posisi 0).
 * Murni & bebas DOM agar mudah diuji unit.
 */
export function caretPositionAfterFormat(formatted, digitsBefore) {
  if (!digitsBefore || digitsBefore <= 0) return 0;
  let count = 0;
  for (let i = 0; i < formatted.length; i++) {
    if (/[0-9]/.test(formatted[i])) count++;
    if (count >= digitsBefore) return i + 1;
  }
  return formatted.length;
}

/**
 * Hitung nilai terformat + posisi caret dari isi input mentah.
 * - `insertText` pada tengah/awal/akhir tidak boleh menghapus digit.
 * - Hanya aksi hapus (`delete*`) tepat setelah titik ribuan yang menggeser
 *   digit di kiri pemisah, karena browser hanya membuang titiknya.
 */
export function computeMoneyInputState(rawValue, caretPos, inputType = 'insertText') {
  const raw = String(rawValue ?? '');
  const pos = Math.max(0, Math.min(Number(caretPos) || 0, raw.length));
  let digitsBefore = raw.substring(0, pos).replace(/[^0-9]/g, '').length;
  let next = formatRupiahInput(raw);
  const deleting = String(inputType || '').startsWith('delete');

  if (
    deleting &&
    digitsBefore > 0 &&
    next.replace(/[^0-9]/g, '') === raw.replace(/[^0-9]/g, '') &&
    next.split('.').length > raw.split('.').length
  ) {
    const digits = next.replace(/[^0-9]/g, '').split('');
    digits.splice(digitsBefore - 1, 1);
    next = formatRupiahInput(digits.join(''));
    digitsBefore = Math.max(0, digitsBefore - 1);
  }

  return { value: next, caret: caretPositionAfterFormat(next, digitsBefore) };
}

/**
 * Estimasi laba Cek Cepat. `costPerBase` adalah HPP per satuan dasar,
 * sehingga harus dikali konversi satuan jual terpilih sebelum dibandingkan.
 */
export function computeQuickCheckMargin(retail, costPerBase, conversion = 1) {
  const r = Number(retail) || 0;
  const c = Number(costPerBase) || 0;
  const conv = Number(conversion) > 0 ? Number(conversion) : 1;
  const unitCost = Math.round(c * conv);
  if (!(r > 0) || !(unitCost > 0)) {
    return { amount: 0, ready: false, warning: false };
  }
  return { amount: r - unitCost, ready: true, warning: r <= unitCost };
}

export function isSameLocalDay(dateA, dateB = new Date()) {
  const a = dateA instanceof Date ? dateA : new Date(dateA);
  const b = dateB instanceof Date ? dateB : new Date(dateB);
  if (Number.isNaN(a.getTime()) || Number.isNaN(b.getTime())) return false;
  return (
    a.getFullYear() === b.getFullYear() &&
    a.getMonth() === b.getMonth() &&
    a.getDate() === b.getDate()
  );
}

/**
 * Pure server-mirrored pricing rule (anti-bocor: STAFF cannot override price or toggle wholesale).
 */
export function resolveUnitPrice(unitObj, qty = 1, customer = null, productId = null) {
  if (!unitObj) return { price: 0, isWholesale: false, reason: '' };
  const basePrice = Math.max(0, Number(unitObj.retail_price ?? unitObj.price ?? 0));

  // 1. Customer-specific per-product+unit custom price (e.g. SPPG custom price list)
  if (customer && productId != null && customer.custom_prices) {
    const exactKey = `${productId}:${unitObj.unit}`;
    const customPrice = Number(customer.custom_prices[exactKey] || 0);
    if (customPrice > 0) {
      return {
        price: customPrice,
        isWholesale: false,
        reason: `Khusus ${customer.name}`,
      };
    }
  }

  // 2. Customer-specific default markup/discount percentage (e.g. SPPG +10%)
  const markupPct = Number(customer?.price_markup_pct || 0);
  if (customer && Number.isFinite(markupPct) && markupPct !== 0 && basePrice > 0) {
    const raw = basePrice * (1 + markupPct / 100);
    const adjusted = basePrice >= 1000 ? Math.round(raw / 100) * 100 : Math.round(raw);
    const sign = markupPct > 0 ? '+' : '';
    return {
      price: Math.max(0, adjusted),
      isWholesale: false,
      reason: `${customer.name} (${sign}${markupPct}%)`,
    };
  }

  const wsPrice = Number(unitObj.wholesale_price || 0);
  const wsMin = Number(unitObj.wholesale_min_qty || 0);
  const q = Number(qty || 0);

  if (wsPrice > 0 && wsPrice < basePrice) {
    if (wsMin > 0 && q >= wsMin) {
      return {
        price: wsPrice,
        isWholesale: true,
        reason: `Grosir ≥ ${wsMin} ${unitObj.unit}`,
      };
    }
    if (customer?.default_tier === 'WHOLESALE') {
      return {
        price: wsPrice,
        isWholesale: true,
        reason: 'Harga Langganan',
      };
    }
  }

  return { price: basePrice, isWholesale: false, reason: '' };
}

/**
 * Display named customer (e.g. Dapur Melati) as primary title;
 * use queue_label (e.g. Ibu Kerudung Biru) as primary only for Pembeli Umum.
 */
export function orderDisplayTitle(ord) {
  if (!ord) return '';
  if (ord.customer_name && ord.customer_name !== 'Pembeli Umum') {
    return ord.customer_name;
  }
  return ord.queue_label || ord.customer_name || 'Pembeli Umum';
}

export function orderDisplaySubtitle(ord) {
  if (!ord) return '';
  if (ord.customer_name && ord.customer_name !== 'Pembeli Umum') {
    return ord.queue_label || '';
  }
  return ord.queue_label ? 'Pembeli Umum' : '';
}

export function toLocalDateKey(dateInput = new Date()) {
  const d = dateInput instanceof Date ? dateInput : new Date(dateInput);
  if (Number.isNaN(d.getTime())) return '';
  const y = d.getFullYear();
  const m = String(d.getMonth() + 1).padStart(2, '0');
  const day = String(d.getDate()).padStart(2, '0');
  return `${y}-${m}-${day}`;
}

function getPeriodBounds(period = 'today', refDate = new Date(), customRange = null) {
  const ref = refDate instanceof Date ? refDate : new Date(refDate);
  if (period === 'custom' && customRange && (customRange.startDate || customRange.endDate)) {
    const startStr = customRange.startDate || customRange.endDate;
    const endStr = customRange.endDate || customRange.startDate;
    const s = new Date(`${startStr}T00:00:00`);
    const e = new Date(`${endStr}T23:59:59.999`);
    if (!Number.isNaN(s.getTime()) && !Number.isNaN(e.getTime())) {
      const startMs = Math.min(s.getTime(), e.getTime());
      const endMs = Math.max(s.getTime(), e.getTime());
      return { startMs, endMs };
    }
  }

  const daysBack = period === '30d' ? 29 : period === '7d' ? 6 : 0;
  const start = new Date(ref);
  start.setDate(start.getDate() - daysBack);
  start.setHours(0, 0, 0, 0);
  const end = new Date(ref);
  end.setHours(23, 59, 59, 999);
  return { startMs: start.getTime(), endMs: end.getTime() };
}

export function filterOrdersByPeriod(orders, period = 'today', refDate = new Date(), customRange = null) {
  const { startMs, endMs } = getPeriodBounds(period, refDate, customRange);
  return orders.filter((o) => {
    const t = new Date(o.ordered_at).getTime();
    return Number.isFinite(t) && t >= startMs && t <= endMs;
  });
}

export function buildProductSalesReport(
  products,
  orders,
  period = '30d',
  refDate = new Date(),
  customRange = null
) {
  const periodOrders = filterOrdersByPeriod(orders, period, refDate, customRange).filter(
    (o) => o.status === 'PAID' || o.status === 'UNPAID'
  );
  const agg = new Map();

  for (const ord of periodOrders) {
    for (const it of ord.items || []) {
      const conv = Number(it.conversion || 1);
      const baseQty = roundQty(Number(it.qty || 0) * conv);
      const revenue = Math.round(Number(it.line_total || 0));
      const hpp = Number.isFinite(Number(it.line_hpp))
        ? Math.round(Number(it.line_hpp))
        : Math.round(Number(it.qty || 0) * Number(it.unit_hpp || 0));
      const prev = agg.get(it.product_id) || {
        qty_sold: 0,
        revenue: 0,
        profit: 0,
        order_count: 0,
      };
      agg.set(it.product_id, {
        qty_sold: roundQty(prev.qty_sold + baseQty),
        revenue: prev.revenue + revenue,
        profit: prev.profit + (revenue - hpp),
        order_count: prev.order_count + 1,
      });
    }
  }

  return products.map((p) => {
    const m = agg.get(p.id) || { qty_sold: 0, revenue: 0, profit: 0, order_count: 0 };
    const capitalTied =
      p.track_expiry && Array.isArray(p.batches) && p.batches.length > 0
        ? p.batches.reduce(
            (s, b) =>
              s +
              Math.round(
                Math.max(0, Number(b.remaining_qty || 0)) *
                  Number(b.unit_cost > 0 ? b.unit_cost : p.cost_price || 0)
              ),
            0
          )
        : Math.round(Number(p.stock || 0) * Number(p.cost_price || 0));
    return {
      ...p,
      qty_sold: m.qty_sold,
      revenue: m.revenue,
      profit: m.profit,
      order_count: m.order_count,
      capital_tied: capitalTied,
    };
  });
}

export function formatBatchAllocations(item, baseUnit = '') {
  if (!item || !Array.isArray(item.batch_allocations) || item.batch_allocations.length === 0) {
    return '';
  }
  const suffix = baseUnit ? ` ${baseUnit}` : '';
  return item.batch_allocations
    .map((al) => `${roundQty(al.qty_base ?? al.qty)}${suffix} ${al.batch_code ?? al.code} (@${formatRp(al.unit_cost)})`)
    .join(' + ');
}

/**
 * Pure financial consistency summary:
 * Recorded Revenue (PAID + UNPAID) === cash + qris + receivable strictly to the rupiah.
 * WAITING_APPROVAL is intentionally isolated out of Revenue & Payment Mix until confirmed.
 */
export function computeFinancialSummary(
  orders,
  shifts = [],
  period = 'today',
  refDate = new Date(),
  customRange = null,
  writeOffs = []
) {
  const periodOrders = filterOrdersByPeriod(orders, period, refDate, customRange);
  const { startMs, endMs } = getPeriodBounds(period, refDate, customRange);

  let recordedRevenue = 0;
  let recordedHpp = 0;
  let cash = 0;
  let qris = 0;
  let receivable = 0;
  let waitingCount = 0;
  let waitingTotal = 0;
  let recordedOrderCount = 0;

  for (const o of periodOrders) {
    if (o.status === 'WAITING_APPROVAL') {
      waitingCount += 1;
      waitingTotal += Number(o.grand_total || 0);
      continue;
    }
    if (o.status !== 'PAID' && o.status !== 'UNPAID') continue;

    recordedOrderCount += 1;
    const grand = Math.round(Number(o.grand_total || 0));
    const hpp = Math.round(Number(o.total_hpp || 0));
    recordedRevenue += grand;
    recordedHpp += hpp;

    if (o.status === 'PAID') {
      if (o.payment_method === 'QRIS' || o.payment_method === 'TRANSFER') qris += grand;
      else cash += grand;
    } else {
      const paid = Math.round(Number(o.paid_total || 0));
      if (paid > 0) {
        if (o.payment_method === 'QRIS' || o.payment_method === 'TRANSFER') qris += paid;
        else cash += paid;
      }
      receivable += Math.max(0, grand - paid);
    }
  }

  let cashOutTotal = 0;
  const seenMv = new Set();
  for (const sh of shifts) {
    if (!sh || !Array.isArray(sh.movements)) continue;
    for (const m of sh.movements) {
      if (seenMv.has(m.id)) continue;
      seenMv.add(m.id);
      const t = new Date(m.created_at).getTime();
      if (Number.isFinite(t) && t >= startMs && t <= endMs) {
        cashOutTotal += Math.round(Number(m.amount || 0));
      }
    }
  }

  let writeOffLossTotal = 0;
  for (const w of writeOffs || []) {
    if (!w || w.type !== 'EXPIRED_DAMAGED') continue;
    const t = new Date(w.created_at).getTime();
    if (Number.isFinite(t) && t >= startMs && t <= endMs) {
      writeOffLossTotal += Math.round(Number(w.loss_amount || 0));
    }
  }

  const grossProfit = recordedRevenue - recordedHpp;
  const netProfit = grossProfit - cashOutTotal - writeOffLossTotal;
  const mixTotal = cash + qris + receivable;
  const denom = Math.max(1, mixTotal);
  const cashPct = mixTotal > 0 ? Math.round((cash / denom) * 100) : 0;
  const qrisPct = mixTotal > 0 ? Math.round((qris / denom) * 100) : 0;

  return {
    recordedOrderCount,
    recordedRevenue,
    recordedHpp,
    grossProfit,
    cashOutTotal,
    writeOffLossTotal,
    netProfit,
    waitingCount,
    waitingTotal,
    cash,
    qris,
    receivable,
    mixTotal,
    cashPct,
    qrisPct,
    receivablePct: mixTotal > 0 ? Math.max(0, 100 - cashPct - qrisPct) : 0,
  };
}

export function sortBatchesFefo(batches) {
  if (!Array.isArray(batches)) return [];
  return [...batches].sort((a, b) => {
    const ea = a?.expiry_date || '9999-12-31';
    const eb = b?.expiry_date || '9999-12-31';
    return ea.localeCompare(eb);
  });
}

export function formatStockBreakdown(stock, units, baseUnit) {
  const numStock = roundQty(Math.max(0, Number(stock || 0)));
  const safeBase = baseUnit || 'PCS';
  if (!Array.isArray(units) || units.length === 0) return `${numStock} ${safeBase}`;
  let largest = null;
  for (const u of units) {
    const conv = Number(u?.conversion || 1);
    if (conv > 1 && (!largest || conv > Number(largest.conversion))) {
      largest = u;
    }
  }
  if (!largest || numStock < Number(largest.conversion)) {
    return `${numStock} ${safeBase}`;
  }
  const conv = Number(largest.conversion);
  const major = Math.floor(numStock / conv);
  const rem = roundQty(numStock - major * conv);
  return rem > 0 ? `${major} ${largest.unit} + ${rem} ${safeBase}` : `${major} ${largest.unit}`;
}

export function formatUnitPriceBreakdown(u, baseUnit) {
  if (!u) return '-';
  const conv = Number(u.conversion || 1);
  if (conv > 1) {
    const perBase = Math.round(Number(u.retail_price || 0) / conv);
    return `${u.unit} (${conv}) ${formatRp(u.retail_price)} · ${formatRp(perBase)}/${baseUnit || 'PCS'}`;
  }
  return `${u.unit} ${formatRp(u.retail_price)}`;
}

export function computeStockInConversion(qty, unitPrice, conversion = 1) {
  const conv = Math.max(0.0001, Number(conversion || 1));
  const safeQty = Math.max(0, Number(qty || 0));
  const safePrice = Math.max(0, Number(unitPrice || 0));
  return {
    baseQty: roundQty(safeQty * conv),
    unitCostPerBase: Math.round(safePrice / conv),
  };
}

export function parseAndValidateBatches(batchRows, fallbackCost = 0, requireExpiry = true) {
  if (!Array.isArray(batchRows) || batchRows.length === 0) {
    return { error: 'Minimal isi 1 batch stok.', batches: [], totalStock: 0 };
  }
  const batches = [];
  for (let i = 0; i < batchRows.length; i += 1) {
    const r = batchRows[i];
    const expiryDate = String(r.expiry_date || '').trim();
    if (requireExpiry && !/^\d{4}-\d{2}-\d{2}$/.test(expiryDate)) {
      return { error: `Tanggal kadaluarsa batch ke-${i + 1} wajib diisi.`, batches: [], totalStock: 0 };
    }
    const qty = roundQty(String(r.remaining_qty ?? '0').replace(',', '.'));
    if (!Number.isFinite(qty) || qty < 0) {
      return { error: `Jumlah stok batch ke-${i + 1} tidak valid.`, batches: [], totalStock: 0 };
    }
    const parsedCost = parseRupiahInput(r.unit_cost);
    const unitCost = parsedCost > 0 ? parsedCost : Math.max(0, Number(fallbackCost || 0));
    const parsedSell = parseRupiahInput(r.sell_price);
    const sellPrice = parsedSell > 0 ? parsedSell : 0;
    const code =
      String(r.code || '').trim() ||
      `B-${expiryDate ? expiryDate.replaceAll('-', '').slice(2) : 'TANPA'}-${i + 1}`;
    batches.push({
      code,
      expiry_date: expiryDate,
      remaining_qty: qty,
      unit_cost: unitCost,
      sell_price: sellPrice,
      notes: String(r.notes || '').trim(),
      received_at: r.received_at || new Date().toISOString(),
    });
  }
  const sorted = sortBatchesFefo(batches);
  const totalStock = roundQty(sorted.reduce((s, b) => s + b.remaining_qty, 0));
  return { error: '', batches: sorted, totalStock };
}

export function deductFromBatchesFefo(
  product,
  baseQty,
  refDate = new Date(),
  preferredBatchCode = null
) {
  const qtyNeeded = roundQty(Math.max(0, Number(baseQty || 0)));
  const fallbackCost = Math.max(0, Number(product?.cost_price || 0));

  if (!product || !Array.isArray(product.batches) || product.batches.length === 0) {
    if (product) {
      product.stock = roundQty(Math.max(0, Number(product.stock || 0) - qtyNeeded));
    }
    return {
      allocations: [],
      totalHpp: Math.round(qtyNeeded * fallbackCost),
      depletedWithCostChange: null,
    };
  }

  const today = new Date(refDate);
  today.setHours(0, 0, 0, 0);
  const todayMs = today.getTime();

  const sortedSellable = sortBatchesFefo(product.batches).filter((b) => {
    if (Number(b.remaining_qty || 0) <= 0) return false;
    if (!b.expiry_date) return true;
    const t = new Date(`${b.expiry_date}T00:00:00`).getTime();
    return Number.isNaN(t) || t >= todayMs;
  });

  const sellable =
    preferredBatchCode && sortedSellable.some((b) => b.code === preferredBatchCode)
      ? [
          ...sortedSellable.filter((b) => b.code === preferredBatchCode),
          ...sortedSellable.filter((b) => b.code !== preferredBatchCode),
        ]
      : sortedSellable;

  let remaining = qtyNeeded;
  let totalHpp = 0;
  const allocations = [];
  let lastDepletedCost = null;

  for (const b of sellable) {
    if (remaining <= 0) break;
    const avail = roundQty(Number(b.remaining_qty || 0));
    const take = roundQty(Math.min(remaining, avail));
    if (take <= 0) continue;

    const batchCost =
      Number.isFinite(Number(b.unit_cost)) && Number(b.unit_cost) > 0
        ? Number(b.unit_cost)
        : fallbackCost;
    b.remaining_qty = roundQty(avail - take);
    remaining = roundQty(remaining - take);
    totalHpp += take * batchCost;
    allocations.push({ code: b.code, qty: take, unit_cost: batchCost });

    if (b.remaining_qty <= 0) {
      lastDepletedCost = batchCost;
    }
  }

  if (remaining > 0) {
    totalHpp += remaining * fallbackCost;
  }

  product.stock = roundQty(
    product.batches.reduce((s, b) => s + Math.max(0, Number(b.remaining_qty || 0)), 0)
  );

  let depletedWithCostChange = null;
  if (lastDepletedCost !== null) {
    const nextSellable = sellable.find((b) => Number(b.remaining_qty || 0) > 0);
    if (nextSellable) {
      const nextCost =
        Number.isFinite(Number(nextSellable.unit_cost)) && Number(nextSellable.unit_cost) > 0
          ? Number(nextSellable.unit_cost)
          : fallbackCost;
      if (nextCost !== lastDepletedCost) {
        depletedWithCostChange = { oldCost: lastDepletedCost, newCost: nextCost };
        product.cost_price = nextCost;
      }
    }
  }

  return {
    allocations,
    totalHpp: Math.round(totalHpp),
    depletedWithCostChange,
  };
}

export function restoreToBatches(product, allocations, fallbackBaseQty = 0) {
  if (!product) return;
  if (Array.isArray(allocations) && allocations.length > 0 && Array.isArray(product.batches)) {
    for (const al of allocations) {
      const qty = roundQty(Number(al.qty ?? al.qty_base ?? 0));
      const code = al.code || al.batch_code;
      if (qty <= 0 || !code) continue;
      const existing = product.batches.find((b) => b.code === code);
      if (existing) {
        existing.remaining_qty = roundQty(Number(existing.remaining_qty || 0) + qty);
      } else {
        product.batches.push({
          code,
          expiry_date: '',
          remaining_qty: qty,
          unit_cost: Number(al.unit_cost || product.cost_price || 0),
          notes: 'Dikembalikan dari Void',
          received_at: new Date().toISOString(),
        });
      }
    }
    product.stock = roundQty(
      product.batches.reduce((s, b) => s + Math.max(0, Number(b.remaining_qty || 0)), 0)
    );
    return;
  }
  product.stock = roundQty(Number(product.stock || 0) + Number(fallbackBaseQty || 0));
}

export function productNearestExpiryDays(p, refDate = new Date()) {
  if (!p || p.track_expiry === false || !Array.isArray(p.batches) || p.batches.length === 0) return null;
  const today = new Date(refDate);
  today.setHours(0, 0, 0, 0);
  const todayMs = today.getTime();
  let minDays = null;

  for (const b of p.batches) {
    if (Number(b.remaining_qty || 0) <= 0 || !b.expiry_date) continue;
    const target = new Date(`${b.expiry_date}T00:00:00`);
    if (Number.isNaN(target.getTime())) continue;
    const diff = Math.round((target.getTime() - todayMs) / 86400000);
    if (minDays === null || diff < minDays) minDays = diff;
  }
  return minDays;
}

function csvCell(v) {
  const str = String(v ?? '');
  return /[",\n]/.test(str) ? `"${str.replace(/"/g, '""')}"` : str;
}

export function buildSalesCsv(reportRows, periodLabel = 'Bulan Ini') {
  const header = [
    'Periode',
    'Kode SKU',
    'Nama Barang',
    'Kode Barang / Alias',
    'Lokasi Rak',
    'Status',
    'Satuan Dasar',
    'Qty Terjual',
    'Omzet (Rp)',
    'Estimasi Profit (Rp)',
    'Sisa Stok',
    'HPP Modal (Rp)',
  ];
  const lines = [header.map(csvCell).join(',')];
  for (const r of reportRows) {
    lines.push(
      [
        periodLabel,
        r.sku,
        r.name,
        r.alias || '-',
        r.rack,
        r.is_active === false ? 'Diarsipkan' : 'Aktif',
        r.base_unit,
        r.qty_sold,
        r.revenue,
        r.profit,
        r.stock,
        r.cost_price,
      ]
        .map(csvCell)
        .join(',')
    );
  }
  return '\uFEFF' + lines.join('\r\n');
}

export function buildShiftCashCsv(shifts, orders, periodLabel = 'Bulan Ini') {
  const header = [
    'Periode',
    'Tanggal Shift',
    'PIC Laci',
    'Status',
    'Jam Buka',
    'Jam Tutup',
    'Modal Awal (Rp)',
    'Tunai Masuk Laci (Rp)',
    'Kas Keluar (Rp)',
    'Seharusnya di Laci (Rp)',
    'Fisik Disetor (Rp)',
    'Selisih Laci (Rp)',
    'QRIS Masuk Rekening BRI (Rp)',
  ];
  const lines = [header.map(csvCell).join(',')];

  for (const sh of shifts) {
    if (!sh) continue;
    const refDate = new Date(sh.opened_at);
    const dayOrders = orders.filter(
      (o) => o.status !== 'VOIDED' && o.status !== 'PENDING' && isSameLocalDay(o.ordered_at, refDate)
    );
    const cashOrdersSum = dayOrders
      .filter((o) => o.payment_method === 'CASH' && o.paid_total > 0)
      .reduce((s, o) => s + Number(o.paid_total || 0), 0);
    const qrisOrdersSum = dayOrders
      .filter((o) => o.status !== 'WAITING_APPROVAL' && o.payment_method === 'QRIS' && o.paid_total > 0)
      .reduce((s, o) => s + Number(o.paid_total || 0), 0);

    const cashIn = cashOrdersSum > 0 ? cashOrdersSum : Number(sh.cash_in_sales || 0);
    const qrisIn = qrisOrdersSum > 0 ? qrisOrdersSum : Number(sh.qris_in_sales || 0);
    const cashOut = (sh.movements || []).reduce((s, m) => s + Math.round(Number(m.amount || 0)), 0);

    lines.push(
      [
        periodLabel,
        toLocalDateKey(sh.opened_at),
        sh.pic_name,
        sh.status === 'OPEN' ? 'Masih Buka' : 'Ditutup',
        formatTimeHm(sh.opened_at),
        sh.closed_at ? formatTimeHm(sh.closed_at) : '-',
        sh.opening_cash,
        cashIn,
        cashOut,
        sh.expected_cash,
        sh.actual_cash ?? '-',
        sh.variance ?? '-',
        qrisIn,
      ]
        .map(csvCell)
        .join(',')
    );
  }
  return '\uFEFF' + lines.join('\r\n');
}

export function formatRp(n) {
  const num = Math.round(Number(n) || 0);
  const sign = num < 0 ? '−' : '';
  return `${sign}Rp ${Math.abs(num).toLocaleString('id-ID')}`;
}

export function formatCompactRp(n) {
  const num = Math.round(Number(n) || 0);
  const abs = Math.abs(num);
  if (abs >= 1_000_000) return `${(num / 1_000_000).toFixed(1).replace(/\.0$/, '')}jt`;
  if (abs >= 1_000) return `${Math.round(num / 1_000)}rb`;
  return String(num);
}

export function formatTimeHms(iso) {
  if (!iso) return '-';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '-';
  return d.toLocaleTimeString('id-ID', {
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
    hour12: false,
  });
}

export function formatTimeHm(iso) {
  if (!iso) return '-';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '-';
  return d.toLocaleTimeString('id-ID', {
    hour: '2-digit',
    minute: '2-digit',
    hour12: false,
  });
}

export function formatShortDate(iso) {
  if (!iso) return '-';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '-';
  return d.toLocaleDateString('id-ID', { weekday: 'short', day: 'numeric', month: 'short' });
}

export function formatMinutesAgo(iso) {
  if (!iso) return '-';
  const diffMs = Date.now() - new Date(iso).getTime();
  const mins = Math.max(0, Math.floor(diffMs / 60000));
  if (mins < 60) return `${mins} mnt lalu`;
  const hrs = Math.floor(mins / 60);
  if (hrs < 24) return `${hrs} jam lalu`;
  return `${Math.floor(hrs / 24)} hari lalu`;
}

export function daysUntil(dateStr) {
  if (!dateStr) return null;
  const target = new Date(`${dateStr}T00:00:00`);
  const today = new Date();
  today.setHours(0, 0, 0, 0);
  return Math.round((target.getTime() - today.getTime()) / 86400000);
}

/**
 * Menyusun payload PUT /opname/sessions/{id}/counts.
 * Hanya mengirim qty fisik + alasan; data sistem/HPP tidak pernah ikut,
 * termasuk saat aktor sedang dalam mode blind count.
 */
export function buildOpnameCountPayload(items, counts, { requireAll = false } = {}) {
  const rows = [];
  const sourceItems = Array.isArray(items) ? items : [];
  const draft = counts && typeof counts === 'object' ? counts : {};
  for (const item of sourceItems) {
    if (!item?.id) continue;
    const entry = draft[item.id] || {};
    const raw = String(entry.counted_qty ?? '').trim();
    if (raw === '') {
      if (requireAll) {
        return { items: [], error: `Qty fisik "${item.product_name || 'barang'}" belum diisi.` };
      }
      continue;
    }
    const qty = parseDecimalInput(raw);
    if (!Number.isFinite(qty) || qty < 0) {
      return { items: [], error: `Qty fisik "${item.product_name || 'barang'}" tidak valid.` };
    }
    rows.push({
      item_id: String(item.id),
      counted_qty: qty,
      reason: String(entry.reason ?? item.reason ?? '').trim(),
    });
  }
  if (requireAll && rows.length !== sourceItems.length) {
    return { items: [], error: 'Semua item wajib dihitung sebelum dikirim.' };
  }
  if (rows.length === 0) {
    return { items: [], error: 'Isi minimal satu qty fisik terlebih dahulu.' };
  }
  return { items: rows, error: '' };
}

/** Bangun draft input qty fisik per item dari detail sesi opname. */
export function buildOpnameCountDraft(items) {
  const draft = {};
  for (const item of Array.isArray(items) ? items : []) {
    if (!item?.id) continue;
    const counted = item.counted_qty;
    draft[item.id] = {
      counted_qty: counted === null || counted === undefined ? '' : String(counted),
      reason: String(item.reason ?? ''),
    };
  }
  return draft;
}

async function compressImageToWebp(file, maxDim = 960, quality = 0.75, { includeDataUrl = true } = {}) {
  let bitmap;
  try {
    bitmap = await createImageBitmap(file);
  } catch {
    bitmap = await new Promise((resolve, reject) => {
      const img = new Image();
      const url = URL.createObjectURL(file);
      img.onload = () => {
        URL.revokeObjectURL(url);
        resolve(img);
      };
      img.onerror = () => {
        URL.revokeObjectURL(url);
        reject(new Error('Gagal membaca gambar.'));
      };
      img.src = url;
    });
  }

  const w = bitmap.width;
  const h = bitmap.height;
  const scale = Math.min(1, maxDim / Math.max(w, h));
  const outW = Math.max(1, Math.round(w * scale));
  const outH = Math.max(1, Math.round(h * scale));

  const canvas = document.createElement('canvas');
  canvas.width = outW;
  canvas.height = outH;
  const ctx = canvas.getContext('2d');
  ctx.drawImage(bitmap, 0, 0, outW, outH);
  if (typeof bitmap.close === 'function') bitmap.close();

  const blob = await new Promise((resolve) => canvas.toBlob(resolve, 'image/webp', quality));
  if (!blob) throw new Error('Browser tidak mendukung kompresi WebP.');

  let dataUrl = '';
  if (includeDataUrl) {
    dataUrl = await new Promise((resolve) => {
      const reader = new FileReader();
      reader.onloadend = () => resolve(reader.result);
      reader.readAsDataURL(blob);
    });
  }

  return {
    dataUrl,
    blob,
    sizeKb: Math.max(1, Math.round(blob.size / 1024)),
    label: `nota-${Date.now().toString().slice(-4)}.webp`,
  };
}

const RECEIPT_WEBP_STEPS = [
  [2400, 0.86],
  [2400, 0.78],
  [2400, 0.70],
  [2000, 0.72],
  [1600, 0.65],
];
const RECEIPT_MAX_BYTES = 1_500_000;

export async function compressReceiptImageToWebp(file, compressor = compressImageToWebp) {
  let result = null;
  for (const [maxDim, quality] of RECEIPT_WEBP_STEPS) {
    result = await compressor(file, maxDim, quality, { includeDataUrl: false });
    if (!result?.blob || result.blob.size <= RECEIPT_MAX_BYTES) {
      return result;
    }
  }
  return result;
}

export async function acquireReceiptCameraStream(mediaDevices, facingMode = 'environment', deviceId = '') {
  const mode = facingMode || 'environment';
  const attempts = [];
  if (deviceId) {
    attempts.push({
      video: { deviceId: { exact: deviceId }, width: { ideal: 1920 }, height: { ideal: 1440 }, aspectRatio: { ideal: 4 / 3 } },
      audio: false,
    });
  }
  attempts.push(
    { video: { facingMode: { ideal: mode }, width: { ideal: 1920 }, height: { ideal: 1440 }, aspectRatio: { ideal: 4 / 3 } }, audio: false },
    { video: { facingMode: { ideal: mode }, width: { ideal: 1280 }, height: { ideal: 960 }, aspectRatio: { ideal: 4 / 3 } }, audio: false },
    { video: { facingMode: { ideal: mode }, width: { ideal: 960 }, height: { ideal: 720 }, aspectRatio: { ideal: 4 / 3 } }, audio: false },
    { video: { facingMode: { ideal: mode } }, audio: false },
  );
  let lastErr;
  for (const constraints of attempts) {
    try {
      return await mediaDevices.getUserMedia(constraints);
    } catch (err) {
      lastErr = err;
    }
  }
  throw lastErr;
}

export async function applyContinuousFocusIfSupported(videoTrack) {
  try {
    const caps = videoTrack?.getCapabilities?.();
    const advanced = [];
    if (Array.isArray(caps?.focusMode) && caps.focusMode.includes('continuous')) {
      advanced.push({ focusMode: 'continuous' });
    }
    if (caps?.zoom && typeof caps.zoom.min === 'number') {
      advanced.push({ zoom: caps.zoom.min });
    }
    if (advanced.length > 0) {
      await videoTrack.applyConstraints?.({ advanced });
    }
  } catch {
    // Non-blocking: ignore devices/browsers that reject focusMode/zoom constraints
  }
}

export async function captureReceiptBlobFromTrackOrVideo(videoTrack, video) {
  let rawBlob = null;
  if (
    typeof window !== 'undefined' &&
    typeof window.ImageCapture === 'function' &&
    videoTrack?.readyState === 'live'
  ) {
    try {
      const ic = new window.ImageCapture(videoTrack);
      let settings;
      if (typeof ic.getPhotoCapabilities === 'function') {
        try {
          const photoCaps = await ic.getPhotoCapabilities();
          const maxW = photoCaps?.imageWidth?.max;
          const maxH = photoCaps?.imageHeight?.max;
          if (maxW || maxH) {
            settings = {};
            if (maxW) settings.imageWidth = maxW;
            if (maxH) settings.imageHeight = maxH;
          }
        } catch {
          // Ignore getPhotoCapabilities failure and fall back to takePhoto()
        }
      }
      try {
        rawBlob = settings ? await ic.takePhoto(settings) : await ic.takePhoto();
      } catch {
        if (settings) {
          rawBlob = await ic.takePhoto();
        }
      }
    } catch {
      rawBlob = null;
    }
  }

  if (rawBlob) return rawBlob;
  if (!video || !video.videoWidth || !video.videoHeight) return null;

  const canvas = document.createElement('canvas');
  canvas.width = video.videoWidth;
  canvas.height = video.videoHeight;
  const ctx = canvas.getContext('2d');
  ctx.drawImage(video, 0, 0, canvas.width, canvas.height);
  return new Promise((resolve) => canvas.toBlob((b) => resolve(b), 'image/jpeg', 0.92));
}

export function normalizeRotationDeg(deg) {
  const n = Number(deg);
  if (!Number.isFinite(n)) return 0;
  const mod = ((Math.round(n / 90) * 90) % 360 + 360) % 360;
  return mod;
}

export function clampViewerZoom(z) {
  const n = Number(z);
  if (!Number.isFinite(n)) return 1;
  return Math.min(5, Math.max(1, n));
}

export function computeReceiptFitScale(stageW, stageH, natW, natH, deg = 0) {
  const sw = Number(stageW);
  const sh = Number(stageH);
  const nw = Number(natW);
  const nh = Number(natH);
  if (!Number.isFinite(sw) || !Number.isFinite(sh) || !Number.isFinite(nw) || !Number.isFinite(nh)) {
    return 1;
  }
  if (sw <= 0 || sh <= 0 || nw <= 0 || nh <= 0) return 1;
  const rot = normalizeRotationDeg(deg);
  const baseScale = Math.min(sw / nw, sh / nh);
  const renW = nw * baseScale;
  const renH = nh * baseScale;
  const boxW = rot === 90 || rot === 270 ? renH : renW;
  const boxH = rot === 90 || rot === 270 ? renW : renH;
  const fit = Math.min(sw / boxW, sh / boxH);
  return Number.isFinite(fit) && fit > 0 ? Math.min(1, fit) : 1;
}

export function buildPhotoPatchPayload(fields = {}) {
  const payload = {};
  if (!fields || typeof fields !== 'object') return payload;
  if (fields.doc_type !== undefined) payload.doc_type = fields.doc_type;
  if (fields.doc_type_custom !== undefined) payload.doc_type_custom = fields.doc_type_custom;
  if (fields.note !== undefined) payload.note = fields.note;
  if (fields.rotation_deg !== undefined) payload.rotation_deg = normalizeRotationDeg(fields.rotation_deg);
  if (fields.page_order !== undefined) payload.page_order = fields.page_order;
  return payload;
}

export function togglePickerSelectionOrder(items, uid) {
  if (!Array.isArray(items)) return [];
  const next = items.map((it) => ({ ...it }));
  const target = next.find((it) => it.uid === uid);
  if (!target) return next;
  if (target.selected) {
    target.selected = false;
    target.order = 0;
  } else {
    target.selected = true;
    target.order = next.filter((it) => it.selected && it.uid !== uid).length + 1;
  }
  const selectedSorted = next
    .filter((it) => it.selected)
    .sort((a, b) => (a.order || 0) - (b.order || 0));
  selectedSorted.forEach((it, idx) => {
    it.order = idx + 1;
  });
  return next;
}

export function mapCameraErrorMessage(err) {
  const name = err?.name || '';
  if (name === 'NotAllowedError' || name === 'SecurityError' || name === 'PermissionDeniedError') {
    return 'Izin kamera ditolak. Gunakan Pilih File atau izinkan kamera di pengaturan browser.';
  }
  if (name === 'NotReadableError' || name === 'TrackStartError') {
    return 'Kamera sedang dipakai aplikasi lain.';
  }
  if (name === 'NotFoundError' || name === 'DevicesNotFoundError' || name === 'OverconstrainedError') {
    return 'Kamera tidak tersedia di perangkat ini.';
  }
  return 'Kamera belum bisa dibuka. Gunakan Pilih File atau Kamera HP.';
}

export function supportsTorchTrack(track) {
  try {
    return Boolean(track?.getCapabilities?.()?.torch);
  } catch {
    return false;
  }
}

export function formatCompactItemCount(items) {
  if (!Array.isArray(items) || items.length === 0) return '0 item';
  const totalQty = roundQty(items.reduce((s, it) => s + Number(it.qty || 0), 0));
  return `${totalQty} item`;
}

export function resolveSheetGestureOutcome({
  isExpanded = false,
  deltaY = 0,
  velocityY = 0,
  viewportHeight = 800,
} = {}) {
  const vh = Math.max(320, Number(viewportHeight || 800));
  if (!isExpanded) {
    if (deltaY <= -48 || velocityY <= -0.45) return 'expand';
    if (deltaY >= 72 || velocityY >= 0.55) return 'close';
    return 'half';
  }
  if (deltaY >= Math.max(180, vh * 0.34) || velocityY >= 1.15) return 'close';
  if (deltaY >= 48 || velocityY >= 0.4) return 'half';
  return 'expand';
}

function resetSheetPresentation(dlg) {
  if (!dlg) return;
  delete dlg.dataset.sheetExpanded;
  delete dlg.dataset.sheetDragging;
  dlg.style.height = '';
  dlg.style.maxHeight = '';
  dlg.style.transform = '';
  dlg.style.borderTopLeftRadius = '';
  dlg.style.borderTopRightRadius = '';
  const handle = dlg.querySelector(':scope > .wise-sheet-handle');
  if (handle) {
    handle.setAttribute('aria-expanded', 'false');
    handle.setAttribute('aria-label', 'Perluas panel ke layar penuh');
  }
}

function setSheetExpanded(dlg, expanded, announce) {
  if (!dlg) return;
  dlg.dataset.sheetExpanded = expanded ? 'true' : 'false';
  const handle = dlg.querySelector(':scope > .wise-sheet-handle');
  if (handle) {
    handle.setAttribute('aria-expanded', expanded ? 'true' : 'false');
    handle.setAttribute(
      'aria-label',
      expanded ? 'Kembalikan panel ke setengah layar' : 'Perluas panel ke layar penuh'
    );
  }
  if (typeof announce === 'function') {
    announce(expanded ? 'Panel diperluas penuh' : 'Panel setengah layar');
  }
}

function attachSwipeableBottomSheets(announce, requestClose) {
  const isMobileViewport = () => window.innerWidth < 1024;

  for (const dlg of document.querySelectorAll('dialog.wise-sheet')) {
    if (dlg.dataset.sheetGestureBound) continue;
    dlg.dataset.sheetGestureBound = '1';
    const closeSheet = () => {
      if (typeof requestClose === 'function') requestClose(dlg);
    };

    const header = dlg.firstElementChild;
    const handle = document.createElement('button');
    handle.type = 'button';
    handle.className = 'wise-sheet-handle';
    handle.setAttribute('aria-expanded', 'false');
    handle.setAttribute('aria-label', 'Perluas panel ke layar penuh');
    dlg.insertBefore(handle, dlg.firstChild);
    if (header) header.classList.add('wise-sheet-drag-header');

    const clearInlineDrag = () => {
      delete dlg.dataset.sheetDragging;
      dlg.style.height = '';
      dlg.style.maxHeight = '';
      dlg.style.transform = '';
      dlg.style.borderTopLeftRadius = '';
      dlg.style.borderTopRightRadius = '';
    };

    dlg.addEventListener('close', () => resetSheetPresentation(dlg));

    handle.addEventListener('keydown', (e) => {
      if (!isMobileViewport()) return;
      const expanded = dlg.dataset.sheetExpanded === 'true';
      if (e.key === 'ArrowUp' && !expanded) {
        e.preventDefault();
        setSheetExpanded(dlg, true, announce);
      } else if (e.key === 'ArrowDown') {
        e.preventDefault();
        if (expanded) setSheetExpanded(dlg, false, announce);
        else closeSheet();
      }
    });

    const dragTargets = header ? [handle, header] : [handle];
    let activePointerId = null;
    let startY = 0;
    let lastY = 0;
    let startTime = 0;
    let startHeight = 0;
    let wasExpanded = false;
    let movedEnough = false;
    let suppressNextHandleClick = false;

    const onPointerDown = (e) => {
      if (!isMobileViewport() || e.button !== 0) return;
      const targetControl = e.target.closest('button, input, select, textarea, a');
      if (targetControl && targetControl !== handle) return;

      activePointerId = e.pointerId;
      startY = e.clientY;
      lastY = e.clientY;
      startTime = performance.now();
      startHeight = dlg.getBoundingClientRect().height;
      wasExpanded = dlg.dataset.sheetExpanded === 'true';
      movedEnough = false;
      e.currentTarget.setPointerCapture?.(e.pointerId);
    };

    const onPointerMove = (e) => {
      if (activePointerId !== e.pointerId) return;
      const deltaY = e.clientY - startY;
      lastY = e.clientY;
      if (!movedEnough) {
        if (Math.abs(deltaY) < 4) return;
        movedEnough = true;
        dlg.dataset.sheetDragging = 'true';
      }

      const vh = window.innerHeight || 800;
      const halfMax = Math.round(vh * 0.68);
      if (deltaY < 0) {
        const nextH = Math.min(vh, Math.round(startHeight - deltaY));
        const progress = Math.min(1, Math.max(0, (nextH - halfMax) / Math.max(1, vh - halfMax)));
        const radiusPx = Math.round(24 * (1 - progress));
        dlg.style.transform = '';
        dlg.style.maxHeight = '100dvh';
        dlg.style.height = `${nextH}px`;
        dlg.style.borderTopLeftRadius = `${radiusPx}px`;
        dlg.style.borderTopRightRadius = `${radiusPx}px`;
      } else if (wasExpanded) {
        const shrinkH = Math.max(halfMax, Math.round(vh - deltaY));
        const extraPull = Math.max(0, deltaY - (vh - halfMax));
        const progress = Math.min(1, deltaY / Math.max(1, vh - halfMax));
        const radiusPx = Math.round(24 * progress);
        dlg.style.maxHeight = '100dvh';
        dlg.style.height = `${shrinkH}px`;
        dlg.style.borderTopLeftRadius = `${radiusPx}px`;
        dlg.style.borderTopRightRadius = `${radiusPx}px`;
        dlg.style.transform = extraPull > 0 ? `translateY(${extraPull}px)` : '';
      } else {
        dlg.style.height = '';
        dlg.style.maxHeight = '';
        dlg.style.borderTopLeftRadius = '';
        dlg.style.borderTopRightRadius = '';
        dlg.style.transform = `translateY(${deltaY}px)`;
      }
    };

    const finishDrag = (e, cancelled = false) => {
      if (activePointerId !== e.pointerId) return;
      activePointerId = null;
      const deltaY = lastY - startY;
      const elapsedMs = Math.max(16, performance.now() - startTime);
      const velocityY = deltaY / elapsedMs;
      const didDrag = movedEnough;
      movedEnough = false;
      clearInlineDrag();

      if (!didDrag || cancelled) return;
      suppressNextHandleClick = true;
      setTimeout(() => {
        suppressNextHandleClick = false;
      }, 0);

      const outcome = resolveSheetGestureOutcome({
        isExpanded: wasExpanded,
        deltaY,
        velocityY,
        viewportHeight: window.innerHeight || 800,
      });
      if (outcome === 'close') {
        closeSheet();
      } else {
        setSheetExpanded(dlg, outcome === 'expand', announce);
      }
    };

    for (const target of dragTargets) {
      target.addEventListener('pointerdown', onPointerDown);
      target.addEventListener('pointermove', onPointerMove);
      target.addEventListener('pointerup', (e) => finishDrag(e, false));
      target.addEventListener('pointercancel', (e) => finishDrag(e, true));
      target.addEventListener('lostpointercapture', (e) => {
        if (activePointerId === e.pointerId) finishDrag(e, true);
      });
    }

    handle.addEventListener('click', () => {
      if (!isMobileViewport() || suppressNextHandleClick) return;
      const next = dlg.dataset.sheetExpanded !== 'true';
      setSheetExpanded(dlg, next, announce);
    });
  }
}

function attachMobileDrawer(app) {
  const drawer = document.getElementById('mobileDrawer');
  if (!drawer || drawer.dataset.drawerBound) return;
  drawer.dataset.drawerBound = '1';

  const scroller = drawer.querySelector('.wise-drawer-scroller');
  const sheet = drawer.querySelector('.wise-drawer-sheet');
  if (!scroller || !sheet) return;

  let openingGuard = false;
  let guardTimer = null;

  const updateFallbackBackdrop = () => {
    const sheetW = Math.max(1, sheet.offsetWidth);
    const ratio = Math.max(0, Math.min(1, 1 - scroller.scrollLeft / sheetW));
    drawer.style.setProperty('--drawer-backdrop', String(ratio));
  };

  if (!CSS.supports('animation-timeline: scroll()')) {
    scroller.addEventListener('scroll', updateFallbackBackdrop, { passive: true });
  }

  const finalizeClose = () => {
    if (drawer.open && typeof app._closeDialogElement === 'function') app._closeDialogElement(drawer);
    app.mobileDrawerOpen = false;
    drawer.style.setProperty('--drawer-backdrop', '0');
  };

  const visibleThreshold = 1 / Math.max(320, window.innerWidth || 360);
  const observer = new IntersectionObserver(
    (entries) => {
      if (!drawer.open || openingGuard) return;
      const entry = entries[entries.length - 1];
      if (!entry) return;
      if (entry.intersectionRatio < visibleThreshold) {
        finalizeClose();
      } else if (entry.intersectionRatio >= 0.98) {
        app.mobileDrawerOpen = true;
      }
    },
    { root: drawer, threshold: [visibleThreshold, 0.98] }
  );
  observer.observe(sheet);

  drawer.addEventListener('click', (e) => {
    if (!sheet.contains(e.target)) {
      app.closeMobileDrawer(false);
    }
  });

  drawer.addEventListener('cancel', (e) => {
    if (e.cancelable) {
      e.preventDefault();
      app.closeMobileDrawer(false);
    }
  });

  drawer.addEventListener('close', () => {
    app.mobileDrawerOpen = false;
  });

  app._openDrawerEl = async () => {
    if (drawer.open) return;
    openingGuard = true;
    clearTimeout(guardTimer);
    app._openDialogElement(drawer, 'mobileDrawer');
    app.mobileDrawerOpen = true;

    if (!CSS.supports('scroll-initial-target', 'nearest')) {
      scroller.scrollTo({ left: scroller.offsetWidth, behavior: 'instant' });
      updateFallbackBackdrop();
      await new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)));
    }
    scroller.scrollTo({ left: 0, behavior: 'auto' });
    if (!CSS.supports('animation-timeline: scroll()')) {
      drawer.style.setProperty('--drawer-backdrop', '1');
    }
    guardTimer = setTimeout(() => {
      openingGuard = false;
    }, 260);
  };

  app._closeDrawerEl = (instant = false) => {
    if (!drawer.open) {
      app.mobileDrawerOpen = false;
      return;
    }
    openingGuard = false;
    if (instant) {
      finalizeClose();
      return;
    }
    scroller.scrollTo({ left: scroller.offsetWidth, behavior: 'auto' });
    // Safety fallback if smooth scroll doesn't trigger intersection quickly
    setTimeout(() => {
      if (drawer.open && scroller.scrollLeft >= sheet.offsetWidth - 4) finalizeClose();
    }, 360);
  };
}

// Bab 5.1 Multi-Role Permission Presets (STAFF = union of CASHIER + FLOOR_STAFF)
const PERMISSION_KEYS = Object.freeze([
  'can_create_queue',
  'can_collect_payment',
  'can_open_close_shift',
  'can_void_paid',
  'can_view_cost_and_profit',
  'can_edit_prices',
  'can_manage_purchases',
  'can_submit_blind_opname',
  'can_approve_opname',
  'can_manage_settings',
]);

const BASE_ROLE_PERMISSIONS = {
  OWNER: Object.freeze({
    can_create_queue: true,
    can_collect_payment: true,
    can_open_close_shift: true,
    can_void_paid: true,
    can_view_cost_and_profit: true,
    can_edit_prices: true,
    can_manage_purchases: true,
    can_submit_blind_opname: true,
    can_approve_opname: true,
    can_manage_settings: true,
  }),
  STORE_HEAD: Object.freeze({
    can_create_queue: true,
    can_collect_payment: true,
    can_open_close_shift: true,
    can_void_paid: true,
    can_view_cost_and_profit: false,
    can_edit_prices: false,
    can_manage_purchases: true,
    can_submit_blind_opname: true,
    can_approve_opname: true,
    can_manage_settings: false,
  }),
  CASHIER: Object.freeze({
    can_create_queue: true,
    can_collect_payment: true,
    can_open_close_shift: true,
    can_void_paid: false,
    can_view_cost_and_profit: false,
    can_edit_prices: false,
    can_manage_purchases: false,
    can_submit_blind_opname: false,
    can_approve_opname: false,
    can_manage_settings: false,
  }),
  FLOOR_STAFF: Object.freeze({
    can_create_queue: true,
    can_collect_payment: false,
    can_open_close_shift: false,
    can_void_paid: false,
    can_view_cost_and_profit: false,
    can_edit_prices: false,
    can_manage_purchases: false,
    can_submit_blind_opname: true,
    can_approve_opname: false,
    can_manage_settings: false,
  }),
};

const STAFF_UNION_PERMISSIONS = Object.freeze(
  PERMISSION_KEYS.reduce((acc, key) => {
    acc[key] = Boolean(
      BASE_ROLE_PERMISSIONS.CASHIER[key] || BASE_ROLE_PERMISSIONS.FLOOR_STAFF[key]
    );
    return acc;
  }, {})
);

export const ROLE_PERMISSIONS = Object.freeze({
  ...BASE_ROLE_PERMISSIONS,
  STAFF: STAFF_UNION_PERMISSIONS,
});

export function resolveRolePermissions(role, overrides = null) {
  const key = String(role || 'STAFF').trim().toUpperCase();
  const base = ROLE_PERMISSIONS[key] || ROLE_PERMISSIONS.STAFF;
  if (!overrides || typeof overrides !== 'object') {
    return base;
  }
  const merged = { ...base };
  for (const perm of PERMISSION_KEYS) {
    if (typeof overrides[perm] === 'boolean') {
      merged[perm] = overrides[perm];
    }
  }
  return merged;
}

const MAX_RECEIPT_BYTES = 2 * 1024 * 1024;
const ALLOWED_RECEIPT_TYPES = new Set(['image/webp', 'image/png', 'image/jpeg']);
const ALLOWED_RECEIPT_EXT_RE = /\.(webp|png|jpe?g)$/i;

export function computePurchaseItemSubtotal(item) {
  if (!item) return 0;
  const qty = typeof item.qty === 'number' ? item.qty : parseDecimalInput(item.qty);
  const cost = typeof item.unit_cost === 'number' ? item.unit_cost : parseRupiahInput(item.unit_cost);
  if (!Number.isFinite(qty) || qty <= 0 || !Number.isFinite(cost) || cost < 0) return 0;
  return Math.round(qty * cost);
}

const PURCHASE_DOC_TYPE_LABELS = {
  AUTO: 'Otomatis',
  FAKTUR: 'Faktur',
  SEMENTARA: 'Nota Sementara',
  SURAT_JALAN: 'Surat Jalan',
  PELUNASAN: 'Pelunasan',
  KONSINYASI: 'Konsinyasi',
  RETUR: 'Retur',
  BIAYA: 'Biaya/Ongkir',
  LANJUTAN: 'Halaman Lanjutan',
  LAINNYA: 'Lainnya',
};

export const PURCHASE_DOC_TYPE_OPTIONS = [
  { value: 'ALL', label: 'Semua' },
  { value: 'AUTO', label: 'Otomatis' },
  { value: 'FAKTUR', label: 'Faktur' },
  { value: 'SEMENTARA', label: 'Nota Sementara' },
  { value: 'SURAT_JALAN', label: 'Surat Jalan' },
  { value: 'PELUNASAN', label: 'Pelunasan' },
  { value: 'KONSINYASI', label: 'Konsinyasi' },
  { value: 'RETUR', label: 'Retur' },
  { value: 'BIAYA', label: 'Biaya/Ongkir' },
  { value: 'LANJUTAN', label: 'Halaman Lanjutan' },
  { value: 'LAINNYA', label: 'Lainnya' },
];

export function labelExpenseCategory(cat) {
  const c = String(cat || 'UNSET').toUpperCase();
  if (c === 'BARANG') return 'Beli barang';
  if (c === 'OPERASIONAL') return 'Operasional';
  return 'Belum ditentukan';
}

export function labelPurchasePayment(status) {
  const s = String(status || '').toUpperCase();
  if (s === 'PAID') return 'Lunas';
  if (s === 'PARTIAL') return 'Sebagian';
  if (s === 'UNKNOWN') return 'Belum final';
  return 'Belum lunas';
}

export function labelPurchaseDocType(type, custom) {
  const t = String(type || 'AUTO').toUpperCase();
  if (t === 'LAINNYA') {
    const c = String(custom || '').trim();
    if (c) return c;
  }
  return PURCHASE_DOC_TYPE_LABELS[t] || 'Otomatis';
}

export function purchasePartyKey(p) {
  if (!p) return '__UNSET__';
  if (p.supplier_id) return String(p.supplier_id);
  if (String(p.expense_category || '').toUpperCase() === 'OPERASIONAL') return '__OPERASIONAL__';
  return '__UNSET__';
}

function purchasePartyLabel(key, purchases) {
  if (key === '__UNSET__') return 'Pihak belum dipilih';
  if (key === '__OPERASIONAL__') return 'Pengeluaran Operasional';
  for (const p of purchases) {
    const name = String(p?.supplier_name || '').trim();
    if (name) return name;
  }
  return 'Supplier terdaftar';
}

function purchaseMatchesSearch(p, q) {
  if (!q) return true;
  if (String(p.invoice_no || '').toLowerCase().includes(q)) return true;
  if (String(p.supplier_name || '').toLowerCase().includes(q)) return true;
  if (String(p.notes || '').toLowerCase().includes(q)) return true;
  if (Array.isArray(p.items) && p.items.some((it) => String(it?.raw_item_name || '').toLowerCase().includes(q))) {
    return true;
  }
  if (Array.isArray(p.photos) && p.photos.some((ph) => String(ph?.note || '').toLowerCase().includes(q))) {
    return true;
  }
  return false;
}

function purchasePhotoCount(p) {
  if (Array.isArray(p?.photos) && p.photos.length > 0) return p.photos.length;
  return p?.receipt_photo_url ? 1 : 0;
}

function purchaseMatchesDocType(p, docType) {
  const dt = String(docType || 'ALL').toUpperCase();
  if (dt === 'ALL') return true;
  if (!Array.isArray(p?.photos) || p.photos.length === 0) return false;
  return p.photos.some((ph) => String(ph?.doc_type || 'AUTO').toUpperCase() === dt);
}

function purchaseFormatTimeWib(iso) {
  if (!iso) return '';
  const dt = new Date(iso);
  if (Number.isNaN(dt.getTime())) return '';
  try {
    return new Intl.DateTimeFormat('id-ID', {
      timeZone: 'Asia/Jakarta',
      hour: '2-digit',
      minute: '2-digit',
      hour12: false,
    }).format(dt).replace('.', ':');
  } catch {
    const hh = String(dt.getHours()).padStart(2, '0');
    const mm = String(dt.getMinutes()).padStart(2, '0');
    return `${hh}:${mm}`;
  }
}

export function groupPurchasesByParty(purchases, opts = {}) {
  const list = Array.isArray(purchases) ? purchases : [];
  const q = String(opts.q || '').trim().toLowerCase();
  const expenseCategory = String(opts.expenseCategory || 'ALL').toUpperCase();
  const paymentStatus = String(opts.paymentStatus || 'ALL').toUpperCase();
  const docType = String(opts.docType || 'ALL').toUpperCase();
  const sort = String(opts.sort || 'newest');

  const buckets = new Map();
  for (const p of list) {
    if (!p) continue;
    const cat = String(p.expense_category || 'UNSET').toUpperCase();
    if (expenseCategory !== 'ALL' && cat !== expenseCategory) continue;
    const pay = String(p.payment_status || 'UNPAID').toUpperCase();
    if (paymentStatus !== 'ALL' && pay !== paymentStatus) continue;
    if (!purchaseMatchesDocType(p, docType)) continue;
    if (!purchaseMatchesSearch(p, q)) continue;

    const key = purchasePartyKey(p);
    if (!buckets.has(key)) buckets.set(key, []);
    buckets.get(key).push(p);
  }

  const groups = [];
  for (const [key, items] of buckets.entries()) {
    const cats = new Set(items.map((p) => String(p.expense_category || 'UNSET').toUpperCase()));
    let categorySummary = 'Belum ditentukan';
    if (cats.size > 1) categorySummary = 'Campuran';
    else if (cats.has('BARANG')) categorySummary = 'Beli barang';
    else if (cats.has('OPERASIONAL')) categorySummary = 'Operasional';

    let photoCount = 0;
    let totalAmount = 0;
    let hasUnpaid = false;
    let needsInfo = false;
    let latestDate = '';
    for (const p of items) {
      photoCount += purchasePhotoCount(p);
      totalAmount += Number(p.total_amount || 0);
      const pay = String(p.payment_status || 'UNPAID').toUpperCase();
      if (pay === 'UNPAID' || pay === 'PARTIAL') hasUnpaid = true;
      if (p.status === 'NEEDS_SUPPLIER' || key === '__UNSET__') needsInfo = true;
      const d = String(p.purchase_date || '');
      if (d && d > latestDate) latestDate = d;
    }

    groups.push({
      key,
      label: purchasePartyLabel(key, items),
      categorySummary,
      sessionCount: items.length,
      photoCount,
      totalAmount,
      hasUnpaid,
      needsInfo,
      latestDate,
      purchases: items,
    });
  }

  groups.sort((a, b) => {
    if (sort === 'name') return a.label.localeCompare(b.label, 'id-ID');
    if (sort === 'oldest') return (a.latestDate || '9999').localeCompare(b.latestDate || '9999');
    if (a.key === '__UNSET__' && b.key !== '__UNSET__') return -1;
    if (b.key === '__UNSET__' && a.key !== '__UNSET__') return 1;
    return (b.latestDate || '').localeCompare(a.latestDate || '');
  });

  return groups;
}

export function groupPartyPurchasesByDate(purchases, opts = {}) {
  const list = Array.isArray(purchases) ? purchases : [];
  const q = String(opts.q || '').trim().toLowerCase();
  const paymentStatus = String(opts.paymentStatus || 'ALL').toUpperCase();
  const docType = String(opts.docType || 'ALL').toUpperCase();
  const dateFrom = String(opts.dateFrom || '').trim();
  const dateTo = String(opts.dateTo || '').trim();

  const buckets = new Map();
  for (const p of list) {
    if (!p) continue;
    const pay = String(p.payment_status || 'UNPAID').toUpperCase();
    if (paymentStatus !== 'ALL' && pay !== paymentStatus) continue;
    if (!purchaseMatchesDocType(p, docType)) continue;
    if (!purchaseMatchesSearch(p, q)) continue;
    const dKey = String(p.purchase_date || '').trim();
    if (dateFrom && (!dKey || dKey < dateFrom)) continue;
    if (dateTo && (!dKey || dKey > dateTo)) continue;

    const bucketKey = dKey || 'Tanggal belum diisi';
    if (!buckets.has(bucketKey)) buckets.set(bucketKey, []);
    buckets.get(bucketKey).push({
      ...p,
      _timeLabel: purchaseFormatTimeWib(p.created_at),
      _photoCount: purchasePhotoCount(p),
      _firstPhoto: (Array.isArray(p.photos) && p.photos[0]) || null,
    });
  }

  const keys = Array.from(buckets.keys()).sort((a, b) => {
    const aEmpty = a === 'Tanggal belum diisi';
    const bEmpty = b === 'Tanggal belum diisi';
    if (aEmpty && !bEmpty) return 1;
    if (bEmpty && !aEmpty) return -1;
    return b.localeCompare(a);
  });

  return keys.map((dateKey) => {
    const items = buckets.get(dateKey);
    items.sort((a, b) => {
      const ta = String(a.created_at || '');
      const tb = String(b.created_at || '');
      if (ta && tb) return tb.localeCompare(ta);
      if (ta) return -1;
      if (tb) return 1;
      return String(b.id || '').localeCompare(String(a.id || ''));
    });
    return {
      dateKey,
      dateLabel: dateKey === 'Tanggal belum diisi' ? dateKey : (formatShortDate(`${dateKey}T00:00:00`) || dateKey),
      purchases: items,
    };
  });
}

function createEmptyPurchaseForm() {
  return {
    id: '',
    supplier_id: '',
    defer_supplier: false,
    invoice_no: '',
    purchase_date: toLocalDateKey(new Date()),
    payment_status: 'UNPAID',
    notes: '',
    apply_stock: false,
    receipt_file: null,
    receipt_preview_url: '',
    items: [],
  };
}

function createEmptyPurchaseDraftItem() {
  return {
    product_id: '',
    raw_item_name: '',
    unit_name: 'pcs',
    qty: 1,
    unit_cost: '',
    expiry_date: '',
  };
}

function createEmptySupplierForm() {
  return {
    id: '',
    name: '',
    phone: '',
    address: '',
    notes: '',
  };
}

function createEmptyOpnameLocationForm() {
  return {
    mode: 'LOCATION',
    area_id: '',
    area_name: '',
    code: '',
    name: '',
    error: '',
  };
}

function buildDemoPurchasesSeed() {
  const daysAgo = (n) => {
    const dt = new Date();
    dt.setDate(dt.getDate() - n);
    return toLocalDateKey(dt);
  };
  const suppliers = [
    {
      id: 'sup-demo-1',
      name: 'UD Berkah Plastik',
      phone: '081234567801',
      address: 'Jl. Pasar Baru No. 14',
      notes: 'Grosir kemasan & cup, kirim tiap Selasa',
      is_active: true,
    },
    {
      id: 'sup-demo-2',
      name: 'CV Sinar Tepung Mandiri',
      phone: '081298765402',
      address: 'Komp. Gudang Utama Blok C2',
      notes: 'Tempo 7 hari untuk pembelian > Rp 1 juta',
      is_active: true,
    },
    {
      id: 'sup-demo-3',
      name: 'Grosir Sembako Jaya',
      phone: '085611223344',
      address: 'Jl. Raya Niaga No. 88',
      notes: 'Minyak, gula, dan bahan kering',
      is_active: true,
    },
  ];
  const purchases = [
    {
      id: 'pur-demo-1',
      supplier_id: '',
      supplier_name: '',
      invoice_no: 'STRUK-DEMO-01',
      purchase_date: daysAgo(0),
      total_amount: 435000,
      payment_status: 'PAID',
      status: 'NEEDS_SUPPLIER',
      receipt_photo_url: '',
      notes: 'Struk foto cepat — nama supplier belum dilengkapi.',
      items: [
        { id: 'pi-demo-1', raw_item_name: 'Cup Puding 120ml', unit_name: 'DUS', qty: 1, unit_cost: 285000, subtotal: 285000 },
        { id: 'pi-demo-2', raw_item_name: 'Mika 2C Bening', unit_name: 'PAK', qty: 4, unit_cost: 37500, subtotal: 150000 },
      ],
    },
    {
      id: 'pur-demo-2',
      supplier_id: '',
      supplier_name: '',
      invoice_no: 'STRUK-DEMO-02',
      purchase_date: daysAgo(1),
      total_amount: 240000,
      payment_status: 'UNPAID',
      status: 'NEEDS_SUPPLIER',
      receipt_photo_url: '',
      notes: 'Nota tulis tangan dari kurir.',
      items: [
        { id: 'pi-demo-3', raw_item_name: 'Plastik PP Boyo 1kg', unit_name: 'PAK', qty: 40, unit_cost: 6000, subtotal: 240000 },
      ],
    },
    {
      id: 'pur-demo-3',
      supplier_id: 'sup-demo-2',
      supplier_name: 'CV Sinar Tepung Mandiri',
      invoice_no: 'INV-STM-2612',
      purchase_date: daysAgo(3),
      total_amount: 560000,
      payment_status: 'PAID',
      status: 'COMPLETED',
      receipt_photo_url: '',
      notes: 'Stok tepung untuk akhir pekan.',
      items: [
        { id: 'pi-demo-4', raw_item_name: 'Tepung Terigu Segitiga 1kg', unit_name: 'KG', qty: 50, unit_cost: 11200, subtotal: 560000 },
      ],
    },
    {
      id: 'pur-demo-4',
      supplier_id: 'sup-demo-1',
      supplier_name: 'UD Berkah Plastik',
      invoice_no: 'INV-BP-1042',
      purchase_date: daysAgo(6),
      total_amount: 318000,
      payment_status: 'PARTIAL',
      status: 'COMPLETED',
      receipt_photo_url: '',
      notes: 'DP Rp 150.000, sisa dibayar minggu depan.',
      items: [
        { id: 'pi-demo-5', raw_item_name: 'Sedotan Steril Hitam', unit_name: 'PAK', qty: 12, unit_cost: 9000, subtotal: 108000 },
        { id: 'pi-demo-6', raw_item_name: 'Kertas Nasi Cokelat', unit_name: 'PAK', qty: 10, unit_cost: 21000, subtotal: 210000 },
      ],
    },
  ];
  return { suppliers, purchases };
}

function revokeBlobUrl(url) {
  if (url && String(url).startsWith('blob:') && typeof URL !== 'undefined' && typeof URL.revokeObjectURL === 'function') {
    try { URL.revokeObjectURL(url); } catch {}
  }
}

export function createPosApp() {
  const printerCaps = detectPrinterCapabilities();
  const savedPrinterPrefs = loadPrinterPrefs(
    typeof localStorage !== 'undefined' ? localStorage : null,
    printerCaps
  );
  return {
    store: DUMMY_STORE,
    storeUnits: STORE_UNITS,
    role: 'STAFF',
    activeTab: 'beranda', // 'beranda' | 'transaksi' | 'laci' | 'barang' | 'kulakan' | 'opname' | 'retur' | 'supplier' | 'pelanggan' | 'laporan' | 'pengaturan' | 'kasir'
    settingsTab: 'umum', // 'umum' | 'printer' | 'qris_tim'
    orderFilter: 'PENDING',
    stockStatusFilter: 'ALL', // 'ALL' | 'EXPIRING' | 'LOW_STOCK'
    auditFilter: 'ALL', // 'ALL' | 'PENDING' | 'DONE' (Cek Cepat / opname)
    rackFilter: 'ALL',
    rackQuery: '',
    rackComboOpen: false,
    comboOpen: {},
    comboFilter: {},
    catalogFilterOpen: false,
    catalogViewMode: 'list', // 'list' | 'grid'
    catalogPageSize: 50,
    ordersPageSize: 50,
    colorSchemePref: 'light dark',
    resolvedDark: false,
    txStep: 1,

    products: [],
    customers: [],
    orders: [],
    suppliers: [],
    purchases: [],
    purchasesLoaded: false,
    purchasesLoading: false,
    purchaseFilter: 'ALL', // 'ALL' | 'NEEDS_SUPPLIER' | 'COMPLETED'
    purchaseSearch: '',
    selectedPurchasePartyKey: null,
    purchaseFilterOpen: false,
    purchaseExpenseFilter: 'ALL',
    purchasePaymentFilter: 'ALL',
    purchaseDocTypeFilter: 'ALL',
    purchaseSort: 'newest',
    purchasePartySearch: '',
    purchasePartyFilterOpen: false,
    purchasePartyPaymentFilter: 'ALL',
    purchasePartyDocTypeFilter: 'ALL',
    purchasePartyDateFrom: '',
    purchasePartyDateTo: '',
    supplierSearch: '',
    purchaseForm: createEmptyPurchaseForm(),
    purchaseDraftItem: createEmptyPurchaseDraftItem(),
    purchaseSupplierOpen: false,
    purchaseSupplierQuery: '',
    purchaseSubmitting: false,
    receiptViewer: { zoom: 1, rotate: 0, mobileExpanded: false },
    receiptStickyExpenseCategory: 'UNSET',
    receiptStickyAffectStock: true,
    receiptPickerDlg: {
      open: false,
      mode: 'draft',
      items: [],
      loadingFiles: false,
      cameraPreviewActive: false,
      cameraError: '',
      _stream: null,
      _handingOff: false,
    },
    receiptCameraDlg: {
      open: false,
      facingMode: 'environment',
      backCameras: [],
      selectedDeviceId: '',
      gridOn: true,
      torchOn: false,
      torchSupported: false,
      capturing: false,
      error: '',
      flashPulse: false,
      _stream: null,
    },
    receiptViewerDlg: {
      open: false,
      mode: 'draft',
      purchaseId: '',
      photos: [],
      activeIndex: 0,
      zoom: 1,
      panX: 0,
      panY: 0,
      stageW: 0,
      stageH: 0,
      natW: 0,
      natH: 0,
      expenseCategory: 'UNSET',
      paymentStatus: 'UNKNOWN',
      affectStock: true,
      supplierId: '',
      purchaseDate: '',
      saving: false,
      statusText: '',
      menuOpen: false,
      confirmDeleteId: '',
      error: '',
      qualityWarning: '',
      reopenPickerAfterClose: false,
      pendingAppend: false,
    },
    triageQueue: [],
    triageIndex: 0,
    triageSupplierId: '',
    triageSupplierQuery: '',
    triageInlineOpen: false,
    triageInlineForm: { name: '', phone: '', address: '' },
    triageSubmitting: false,
    supplierForm: createEmptySupplierForm(),
    supplierEditorOpen: false,
    supplierSubmitting: false,
    _ordersEtag: '',
    _ordersPollTimer: null,
    _pendingIdemKey: '',
    shift: null,
    shiftHistory: [],
    stockWriteOffs: [],
    priceAlerts: [],
    lastClosedSummary: null,
    customStaticQris: '',

    // Stok opname per rak (Phase 2A): agenda lokasi 2 lapis + sesi blind count
    opnameAreas: [],
    opnameSessions: [],
    opnameSession: null,
    opnameSessionOpen: false,
    opnameCounts: {},
    opnameRecountSelection: [],
    opnameRecountNote: '',
    opnameApproveNote: '',
    opnameLocationForm: createEmptyOpnameLocationForm(),
    opnameLoading: false,
    opnameSaving: false,
    opnameLoaded: false,
    opnameError: '',

    // Gacha "Cicil Rapikan Barang" (Beranda) — anti-dup per tenant/sesi
    tidyGacha: { current: null, drawnIds: [], doneIds: [] },

    get tidyGachaQueueEmpty() {
      return this.tidyGachaDrawPool().length === 0;
    },

    tidyGachaStoreKey() {
      // Kunci terpisah per tenant/sesi agar antrean gacha tidak bocor antar toko
      return 'serambi_pos_tidy_gacha::' + (this.store?.name || 'default-tenant');
    },

    tidyGachaLoad() {
      try {
        const raw = localStorage.getItem(this.tidyGachaStoreKey());
        if (raw) {
          const s = JSON.parse(raw);
          this.tidyGacha = {
            current: s.current && s.current.id != null ? s.current : null,
            drawnIds: Array.isArray(s.drawnIds) ? s.drawnIds : [],
            doneIds: Array.isArray(s.doneIds) ? s.doneIds : []
          };
        }
      } catch { /* data korup -> pakai default */ }
    },

    tidyGachaSave() {
      try { localStorage.setItem(this.tidyGachaStoreKey(), JSON.stringify(this.tidyGacha)); } catch { /* storage penuh/diblokir */ }
    },

    tidyGachaIssues(p) {
      const issues = [];
      if (!String(p.name || '').trim()) issues.push('nama kosong');
      if (!String(p.sku || p.barcode || p.code || '').trim()) issues.push('SKU/barcode belum ada');
      const sellPrice = Number(p.units?.[0]?.retail_price ?? p.price ?? p.sell_price ?? 0);
      if (!(sellPrice > 0)) issues.push('harga jual belum diisi');
      if (!(Number(p.cost_price ?? p.hpp ?? 0) > 0)) issues.push('HPP belum diisi');
      const batches = Array.isArray(p.batches) ? p.batches : [];
      if (batches.length === 0) issues.push('belum ada batch');
      else if (batches.some((b) => !(b.expiry_date || b.expired_at || b.expiry || b.expiredAt))) {
        issues.push('ada batch tanpa tanggal expired');
      }
      return issues;
    },

    tidyGachaDrawPool() {
      // Anti-dup: kandidat yang sudah ditarik (sedang aktif/lewati) atau sudah
      // ditandai selesai TIDAK ikut pool lagi sampai antrean di-reset.
      return (this.products || []).filter((p) => {
        if (!p || p.archived || p.is_archived) return false;
        if (p.is_active === false) return false;
        const id = String(p.id);
        if (this.tidyGacha.doneIds.includes(id) || this.tidyGacha.drawnIds.includes(id)) return false;
        return this.tidyGachaIssues(p).length > 0;
      });
    },

    tidyGachaDraw() {
      const pool = this.tidyGachaDrawPool();
      if (pool.length === 0) {
        this.tidyGacha.current = null;
        this.tidyGachaSave();
        return;
      }
      const pick = pool[Math.floor(Math.random() * pool.length)];
      const id = String(pick.id);
      this.tidyGacha.drawnIds.push(id);
      this.tidyGacha.current = { id, name: String(pick.name || '(Tanpa nama)').trim(), issues: this.tidyGachaIssues(pick) };
      this.tidyGachaSave();
    },

    tidyGachaOpen() {
      // Aksi cepat 1-klik: langsung buka Cek Cepat di Beranda tanpa pindah tab.
      const cur = this.tidyGacha.current;
      if (!cur) return;
      const prod = this.products.find((p) => String(p.id) === String(cur.id));
      if (!prod) return;
      if (!this.canQuickCheck()) {
        this.pushToast(`"${prod.name}" perlu dicek oleh Owner/Manager.`);
        return;
      }
      this.openQuickCheckDialog(prod, 'beranda_tidy', () => this.tidyGachaMarkDone());
    },

    tidyGachaMarkDone() {
      const cur = this.tidyGacha.current;
      if (!cur) return;
      const prod = this.products.find((p) => String(p.id) === String(cur.id));
      if (this.holdForQuickCheck(prod, 'gacha_quick_edit', () => this.tidyGachaMarkDone())) {
        return;
      }
      if (cur && !this.tidyGacha.doneIds.includes(String(cur.id))) this.tidyGacha.doneIds.push(String(cur.id));
      this.tidyGacha.current = null;
      this.tidyGachaSave();
      this.tidyGachaDraw(); // langsung tarik kandidat berikutnya
    },

    tidyGachaReset() {
      this.tidyGacha = { current: null, drawnIds: [], doneIds: [] };
      this.tidyGachaSave();
    },

    // Kasir state
    selectedCustomerId: 1,
    customerComboQuery: '',
    customerComboOpen: false,
    customerComboOpenMobile: false,
    queueLabel: '',
    cart: [],
    // Owner: Customer & Custom Pricing full page (opened from Sidebar/Drawer)
    customerSearchQuery: '',
    customerListShowAll: false,
    mobileCustomerEditorOpen: false,
    customerProductSearchQuery: '',
    customerProductDropdownOpen: false,
    selectedEditCustomerId: null,
    customerMassRuleOpen: false,
    customerPriceForm: {
      name: '',
      phone_wa: '',
      pricing_mode: 'NORMAL', // NORMAL | WHOLESALE | MARKUP | DISCOUNT
      percent_value: '10',
      custom_prices: {},
      add_product_id: '',
      add_unit: '',
      add_price: '',
      error: '',
    },
    editingOrderId: null,
    searchQuery: '',
    txSearchQuery: '',
    stockSearchQuery: '',
    desktopReportInlineOpen: false,
    searchShake: false,
    isListeningVoice: false,
    voiceTarget: '',

    // Transient UI & modal states
    isSubmitting: false,
    printerCaps,
    printerMode: savedPrinterPrefs.mode,
    directThermalPrint: savedPrinterPrefs.mode !== 'browser',
    printerPaperMm: savedPrinterPrefs.paperMm, // 58 (32 kolom) | 80 (48 kolom)
    isConnectingPrinter: false,
    isPrintingThermal: false,
    connectedPrinterName: '',
    connectedPrinterType: '',
    printerNotice: '',
    browserPrintTestMode: false,
    _printerHandle: null,
    thermalPrinterStatus: {
      checked: false,
      bridgeOnline: false,
      ready: false,
      code: '',
      device: '/dev/rfcomm0',
      message: '',
      hint: '',
    },
    toasts: [],
    liveMessage: '',

    // Payment & Receipt sheets
    payMethod: 'CASH',
    cashReceivedInput: '',
    dpAmountInput: '',
    dpMethod: 'CASH',
    checkoutError: '',
    dynamicQrisPayload: '',
    qrisMeta: { merchantName: DUMMY_STORE.name, nmid: '' },
    activeReceiptOrder: null,

    // Detail modals
    activeOrderDetail: null,
    activeShiftDetail: null,
    activeProductDetail: null,
    activeLightboxProduct: null,

    // Void modal
    voidTargetOrder: null,
    voidReason: '',
    voidShake: false,

    // Installment modal
    installmentTargetOrder: null,
    installmentAmount: '',
    installmentMethod: 'CASH',
    installmentError: '',

    // Owner: Add New Product modal (dynamic multi-unit + expiry batches + optional WebP photo)
    addProductForm: {
      name: '',
      alias: '',
      rack: 'RAK A1',
      cost_price: '',
      stock: '10',
      min_stock: '5',
      track_expiry: false,
      photo_url: '',
      photo_compressing: false,
      batches: [],
      units: [],
      error: '',
    },

    // Owner: Complete Edit Product modal (dynamic multi-unit + expiry batches + optional WebP photo)
    editProductTab: 'info',
    editSaveMenuOpen: false,
    expandedEditBatchKey: null,
    editProductForm: {
      id: null,
      sku: '',
      name: '',
      alias: '',
      rack: '',
      stock: 0,
      base_unit: 'PAK',
      cost_price: '',
      cost_input_unit: 'PAK',
      cost_input_raw: '',
      min_stock: '',
      is_active: true,
      track_expiry: false,
      photo_url: '',
      photo_compressing: false,
      change_reason: '',
      batches: [],
      units: [],
      error: '',
    },
    editBatchDeleteForm: { index: -1, code: '', reason: '', error: '' },
    batchAdjustReasonForm: { reason: '', error: '' },

    // Owner: Stock-in modal (with multi-unit conversion!)
    stockInProductQuery: '',
    stockInProductOpen: false,
    stockInForm: {
      product_id: '',
      unit_name: '',
      new_unit_conversion: '',
      qty: '',
      unit_buy_price: '',
      sell_price: '',
      expiry_date: '',
      notes: '',
      error: '',
    },

    // Cek Cepat Barang: form HPP/Modal + Harga Jual + Stok Saat Ini untuk
    // barang is_audited=false sebelum alur kasir/QR/gacha/stok masuk/edit jalan.
    quickCheck: {
      open: false,
      product_id: '',
      sku: '',
      product_name: '',
      base_unit: '',
      unit_name: '',
      unit_label: '',
      units: [],
      rack: '',
      is_active: true,
      cost_price: '',
      cost_input_unit: '',
      cost_input_raw: '',
      retail_price: '',
      stock: '',
      system_stock: '',
      source: 'pos_quick_edit',
      saving: false,
      error: '',
      queue_index: 0,
      queue_total: 0,
      queue_remaining: 0,
    },

    // Riwayat perubahan barang (product_field_changes) per product_id.
    productFieldChanges: {},

    // Owner: Batch Write-Off / Return Supplier modal
    writeOffForm: {
      product_id: null,
      product_name: '',
      base_unit: '',
      batch_code: '',
      expiry_date: '',
      max_qty: 0,      unit_cost: 0,
      qty: '',
      type: 'EXPIRED_DAMAGED',
      reason: '',
      error: '',
    },

    // Shift modals
    openShiftForm: { pic_name: '', opening_cash: formatRupiahValue(200000), error: '' },
    closeShiftForm: { actual_cash: '', error: '' },
    openingCashForm: { opening_cash: '', error: '' },
    deleteShiftTarget: null,
    deleteShiftError: '',
    movementForm: {
      amount: '',
      notes: '',
      proof_data_url: null,
      proof_label: '',
      proof_size_kb: 0,
      compressing: false,
      error: '',
    },

    // Reports (Wise Insights 2 sub-tabs + 1-Range + 1-door CSV)
    reportSubTab: 'keuangan', // 'keuangan' | 'produk'
    showProfitBreakdown: false,
    reportPeriod: '30d', // 'today' | '7d' | '30d' | 'custom'
    reportStartDate: '',
    reportEndDate: '',
    apiReportSummary: null,
    apiSettings: null,
    selectedChartBarIndex: null,
    activeReportKey: 'fast',
    reportSearchQuery: '',
    reportVisibleLimit: 20,
    qrisSettingsInput: '',
    qrisSettingsError: '',
    qrisDecodingImage: false,
    qrisScanError: '',
    qrisCameraActive: false,
    _qrisCameraStream: null,
    _qrisScanTimer: null,
    quickCustomerForm: { name: '', phone_wa: '', default_tier: 'RETAIL' },
    desktopProfileMenuOpen: false,
    desktopExportMenuOpen: false,
    expandedDesktopShiftId: null,
    mobileDrawerOpen: false,
    dataSource:
      typeof window !== 'undefined' &&
      window.location.protocol.startsWith('http') &&
      !/(?:^|[?&])mode=demo(?:&|$)/i.test(window.location.search)
        ? 'api'
        : 'demo',
    apiAuthReady:
      typeof window === 'undefined' ||
      !window.location.protocol.startsWith('http') ||
      /(?:^|[?&])mode=demo(?:&|$)/i.test(window.location.search),
    apiAuthenticated: false,
    apiUser: null,
    apiProviders: { saas_mode: true, google_enabled: false },
    authTab: 'owner',
    authMode: 'login',
    authForm: {
      store_name: '',
      full_name: '',
      email: '',
      phone: '',
      password: '',
      tenant_slug: '',
      username: '',
      pin: '',
      error: '',
      busy: false,
    },
    staffRoster: [],
    staffRosterStore: '',
    staffAccounts: [],
    staffForm: { full_name: '', username: '', pin: '', role: 'STAFF', error: '' },
    _tour: null,
    _openDrawerEl: null,
    _closeDrawerEl: null,
    _navDialogs: [],
    _navPendingBacks: 0,
    _navApplyingPop: false,
    _navReady: false,

    init() {
      this.loadState();
      this.syncColorScheme();
      this.initApiAuth();
      this.$nextTick(() => {
        attachSwipeableBottomSheets(
          (msg) => {
            this.liveMessage = msg;
          },
          (dlg) => this._closeDialogElement(dlg)
        );
        attachMobileDrawer(this);
      });

      window.addEventListener('storage', (e) => {
        if (e.key === SCHEME_KEY) this.syncColorScheme();
      });

      window.addEventListener('keydown', (e) => {
        if (e.key === 'Escape') {
          this.desktopProfileMenuOpen = false;
          this.desktopExportMenuOpen = false;
          return;
        }
        if (e.key === 'F2') {
          e.preventDefault();
          this.openNewTransaction();
          return;
        }
        if (e.key === '/' && !['INPUT', 'TEXTAREA', 'SELECT'].includes(document.activeElement?.tagName)) {
          e.preventDefault();
          queueMicrotask(() => {
            if (this.activeTab === 'barang') {
              document.getElementById('stok-search')?.focus();
            } else if (this.activeTab === 'pelanggan') {
              document.getElementById('pelanggan-search')?.focus();
            } else if (this.activeTab === 'transaksi') {
              document.getElementById('tx-list-search')?.focus();
            } else if (this.activeTab === 'kasir') {
              this.$refs.desktopSearchInput?.focus();
            } else {
              this.openNewTransaction();
            }
          });
        }
      });

      // --- Centralized browser/Android Back navigation (tabs, dialogs, subviews) ---
      this._initBrowserHistory();

      this.$watch('activeTab', (val) => {
        if ((val === 'kulakan' || val === 'supplier') && this.can('can_manage_purchases')) {
          this.loadPurchasesModule();
        }
        if (val !== 'kulakan') {
          this.selectedPurchasePartyKey = null;
          this.purchaseFilterOpen = false;
          this.purchasePartyFilterOpen = false;
        }
        if (val === 'opname') {
          this.loadOpnameAgenda();
        } else if (this.opnameSessionOpen) {
          this.closeOpnameSession();
        }
        this._syncNavHistory();
      });
      this.$watch('desktopReportInlineOpen', () => this._syncNavHistory());
      this.$watch('mobileCustomerEditorOpen', () => this._syncNavHistory());
      this.$watch('supplierEditorOpen', () => this._syncNavHistory());
      this.$watch('opnameSessionOpen', () => this._syncNavHistory());
      this.$watch('selectedPurchasePartyKey', () => this._syncNavHistory());

      window.addEventListener('popstate', (e) => this._handleNavPopState(e));

      this.$watch('role', () => this.saveState());
      this.$watch('cart', () => this.saveState());
      this.$watch('orders', () => this.saveState());
      this.$watch('products', () => this.saveState());
      this.$watch('customers', () => this.saveState());
      this.$watch('shift', () => this.saveState());
      this.$watch('shiftHistory', () => this.saveState());
      this.$watch('stockWriteOffs', () => this.saveState());
      this.$watch('priceAlerts', () => this.saveState());
      this.$watch('catalogViewMode', () => this.saveState());
      this.$watch('directThermalPrint', () => this.saveState());
      this.$watch('printerPaperMm', () => this.saveState());
      this.$watch('stockSearchQuery', () => { this.catalogPageSize = 50; });
      this.$watch('stockStatusFilter', () => { this.catalogPageSize = 50; });
      this.$watch('auditFilter', () => { this.catalogPageSize = 50; });
      this.$watch('rackFilter', () => { this.catalogPageSize = 50; });
      // Combobox: saat panel tertutup, teks input kembali menampilkan pilihan aktif.
      this.$watch('rackFilter', () => { if (!this.rackComboOpen) this.rackQuery = this.rackFilterLabel; });
      this.$watch('activeCustomer', (c) => { if (!this.customerComboOpen && !this.customerComboOpenMobile) this.customerComboQuery = this.customerComboLabel(c); });
      this.$watch('stockInSelectedProduct', () => { if (!this.stockInProductOpen) this.stockInProductQuery = this.stockInProductLabel; });
      this.$watch('orderFilter', () => { this.ordersPageSize = 50; });
      this.$watch('txSearchQuery', () => { this.ordersPageSize = 50; });
      this.tidyGachaLoad();
    },

    loadState() {
      if (this.dataSource === 'api') {
        this.store = { ...this.store, name: 'Toko Oren Berkah' };
        this.products = [];
        this.customers = [];
        this.orders = [];
        this.shift = null;
        this.shiftHistory = [];
        this.stockWriteOffs = [];
        this.priceAlerts = [];
        this.lastClosedSummary = null;
        this.customStaticQris = '';
        return;
      }
      try {
        const raw = localStorage.getItem(STORAGE_KEY);
        if (raw) {
          const s = JSON.parse(raw);
          this.role = s.role === 'OWNER' ? 'OWNER' : 'STAFF';
          this.activeTab = s.activeTab || 'beranda';
          this.catalogViewMode = s.catalogViewMode === 'grid' ? 'grid' : 'list';
          this.directThermalPrint = s.directThermalPrint !== false;
          this.printerPaperMm = Number(s.printerPaperMm) === 58 ? 58 : 80;
          const hasSavedPrinterPrefs = (() => {
            try {
              return Boolean(localStorage.getItem(PRINTER_PREFS_KEY));
            } catch {
              return false;
            }
          })();
          if (!hasSavedPrinterPrefs && (Number(s.printerPaperMm) === 58 || Number(s.printerPaperMm) === 80)) {
            this.printerPaperMm = Number(s.printerPaperMm) === 80 ? 80 : 58;
          }
          this.selectedCustomerId = s.selectedCustomerId || 1;
          this.queueLabel = s.queueLabel || '';
          this.cart = Array.isArray(s.cart) ? s.cart : [];
          this.products = Array.isArray(s.products) ? s.products : clone(DUMMY_PRODUCTS);
          this.customers = Array.isArray(s.customers) ? s.customers : clone(DUMMY_CUSTOMERS);
          // Non-destructive seed: ensure demo SPPG customer is available even on older saved states
          const seedSppg = DUMMY_CUSTOMERS.find((c) => c.code === 'SPPG-DAPUR');
          if (seedSppg && !this.customers.some((c) => c.code === 'SPPG-DAPUR')) {
            const nextId = Math.max(0, ...this.customers.map((c) => Number(c.id || 0))) + 1;
            this.customers.push({ ...clone(seedSppg), id: nextId });
          }
          this.orders = Array.isArray(s.orders) ? s.orders : clone(DUMMY_INITIAL_ORDERS);
          this.shift = s.shift || clone(DUMMY_INITIAL_SHIFT);
          this.shiftHistory = Array.isArray(s.shiftHistory)
            ? s.shiftHistory
            : clone(DUMMY_SHIFT_HISTORY);
          this.stockWriteOffs = Array.isArray(s.stockWriteOffs)
            ? s.stockWriteOffs
            : clone(DUMMY_INITIAL_WRITEOFFS);
          this.priceAlerts = Array.isArray(s.priceAlerts)
            ? s.priceAlerts
            : clone(DUMMY_INITIAL_PRICE_ALERTS);
          this.lastClosedSummary = s.lastClosedSummary || null;
          this.customStaticQris = s.customStaticQris || '';
          this.editingOrderId = s.editingOrderId || null;
          this.validateRoleTab();
          return;
        }
      } catch {
        // Fallback to clean seed state
      }
      this.resetDemoState(false);
    },

    saveState() {
      if (this.dataSource === 'api') return;
      try {
        localStorage.setItem(
          STORAGE_KEY,
          JSON.stringify({
            role: this.role,
            activeTab: this.activeTab,
            catalogViewMode: this.catalogViewMode,
            directThermalPrint: this.directThermalPrint,
            printerPaperMm: this.printerPaperMm,
            selectedCustomerId: this.selectedCustomerId,
            queueLabel: this.queueLabel,
            cart: this.cart,
            products: this.products,
            customers: this.customers,
            orders: this.orders,
            shift: this.shift,
            shiftHistory: this.shiftHistory,
            stockWriteOffs: this.stockWriteOffs,
            priceAlerts: this.priceAlerts,
            lastClosedSummary: this.lastClosedSummary,
            customStaticQris: this.customStaticQris,
            editingOrderId: this.editingOrderId,
          })
        );
      } catch {
        // Ignore quota errors
      }
    },

    resetDemoState(notify = true) {
      const todayKey = toLocalDateKey(new Date());
      const weekStart = new Date();
      weekStart.setDate(weekStart.getDate() - 6);

      this.role = 'STAFF';
      this.activeTab = 'beranda';
      this.orderFilter = 'PENDING';
      this.stockStatusFilter = 'ALL';
      this.auditFilter = 'ALL';
      this.rackFilter = 'ALL';
      this.catalogFilterOpen = false;
      this.catalogViewMode = 'list';
      this.selectedCustomerId = 1;
      this.queueLabel = '';
      this.cart = [];
      this.editingOrderId = null;
      this.txStep = 1;
      this.searchQuery = '';
      this.txSearchQuery = '';
      this.stockSearchQuery = '';
      this.desktopReportInlineOpen = false;
      this.activeOrderDetail = null;
      this.activeProductDetail = null;
      this.reportSubTab = 'keuangan';
      this.showProfitBreakdown = false;
      this.reportPeriod = '30d';
      this.reportStartDate = toLocalDateKey(weekStart);
      this.reportEndDate = todayKey;
      this.selectedChartBarIndex = null;
      this.products = clone(DUMMY_PRODUCTS);
      this.customers = clone(DUMMY_CUSTOMERS);
      this.orders = clone(DUMMY_INITIAL_ORDERS);
      this.shift = clone(DUMMY_INITIAL_SHIFT);
      this.shiftHistory = clone(DUMMY_SHIFT_HISTORY);
      this.stockWriteOffs = clone(DUMMY_INITIAL_WRITEOFFS);
      this.priceAlerts = clone(DUMMY_INITIAL_PRICE_ALERTS);
      this.lastClosedSummary = null;
      this.customStaticQris = '';
      this.saveState();
      if (notify) this.pushToast('Data simulasi 1 bulan di-reset ke kondisi awal.');
    },

    // --- Color scheme ---
    syncColorScheme() {
      let stored = null;
      try {
        stored = localStorage.getItem(SCHEME_KEY);
      } catch {
        stored = null;
      }
      this.colorSchemePref = stored === 'light' || stored === 'dark' ? stored : 'light dark';
      const meta = document.querySelector('meta[name="color-scheme"]');
      if (meta) meta.setAttribute('content', this.colorSchemePref);
      const sysDark = window.matchMedia && window.matchMedia('(prefers-color-scheme: dark)').matches;
      this.resolvedDark =
        this.colorSchemePref === 'dark' || (this.colorSchemePref === 'light dark' && sysDark);
    },

    toggleColorScheme() {
      const sysDark = window.matchMedia && window.matchMedia('(prefers-color-scheme: dark)').matches;
      const target = this.resolvedDark ? 'light' : 'dark';
      const sysCurrent = sysDark ? 'dark' : 'light';
      try {
        if (target === sysCurrent) {
          localStorage.removeItem(SCHEME_KEY);
        } else {
          localStorage.setItem(SCHEME_KEY, target);
        }
      } catch {
        // ignore
      }
      this.syncColorScheme();
    },

    // --- Role & Navigation ---
    async initApiAuth() {
      const providers = await apiClient.probeProviders();
      if (!providers) {
        this.dataSource = 'demo';
        this.loadState();
        this.apiAuthReady = true;
        return;
      }
      this.dataSource = 'api';
      this.apiProviders = providers;
      this.store.enableAuditGate = providers?.features?.audit_gate === true;
      this.apiAuthReady = false;
      try {
        const lastSlug = localStorage.getItem(LAST_TENANT_SLUG_KEY) || '';
        if (lastSlug) this.authForm.tenant_slug = lastSlug;
      } catch {}
      try {
        const me = await apiClient.getMe();
        if (me?.user) {
          await this.applyAuthenticatedUser(me.user);
        }
      } catch {
        this.apiAuthenticated = false;
        this.apiUser = null;
        if (this.authForm.tenant_slug) {
          await this.loadStaffRoster();
        }
      } finally {
        this.apiAuthReady = true;
      }
    },

    async applyAuthenticatedUser(user) {
      this.apiAuthenticated = true;
      this.apiUser = user;
      this.role = user.role === 'STAFF' ? 'STAFF' : 'OWNER';
      this.store = { ...this.store, name: user.store_name || this.store.name };
      if (!this.openShiftForm.pic_name) {
        this.openShiftForm.pic_name = user.full_name || (this.role === 'OWNER' ? 'Owner' : 'Kasir');
      }
      this.validateRoleTab();
      try {
        if (user.tenant_slug) localStorage.setItem(LAST_TENANT_SLUG_KEY, user.tenant_slug);
      } catch {}
      this.authForm.error = '';
      this.authForm.password = '';
      this.authForm.pin = '';
      if (this.role === 'OWNER') {
        await this.loadStaffAccounts();
      }
      await this.syncApiCatalogAndCustomers();
      if ((this.activeTab === 'kulakan' || this.activeTab === 'supplier') && this.can('can_manage_purchases')) {
        await this.loadPurchasesModule();
      }
      if (this.activeTab === 'opname') {
        await this.loadOpnameAgenda();
      }
    },

    async syncApiCatalogAndCustomers() {
      if (this.dataSource !== 'api' || !this.apiAuthenticated) return;
      try {
        const isMgmt = this.role === 'OWNER' || this.role === 'MANAGER';
        const [prodRes, custRes, ordRes, shiftRes, settingsRes, reportRes] = await Promise.all([
          apiClient.listProducts({ etag: this._productsEtag }),
          apiClient.listCustomers(),
          apiClient.listOrders({ etag: this._ordersEtag }),
          apiClient.listShifts(),
          apiClient.getSettings().catch(() => null),
          isMgmt
            ? apiClient.getReportSummary({
                period: this.reportPeriod,
                from: this.reportStartDate,
                to: this.reportEndDate,
              }).catch(() => null)
            : Promise.resolve(null),
        ]);
        if (settingsRes && typeof settingsRes === 'object') {
          this.apiSettings = settingsRes;
          this.customStaticQris = settingsRes.qris_static_payload || '';
          if (!this.qrisSettingsInput || this.activeTab === 'pengaturan') {
            this.qrisSettingsInput = this.customStaticQris;
          }
          if (settingsRes.store_name) this.store.name = settingsRes.store_name;
          if (settingsRes.store_address !== undefined) this.store.address = settingsRes.store_address;
          if (settingsRes.store_phone !== undefined) this.store.phone = settingsRes.store_phone;
          this.store.enableAuditGate = this.apiProviders?.features?.audit_gate === true;
        }
        if (reportRes && typeof reportRes === 'object') {
          this.apiReportSummary = reportRes;
          if (Array.isArray(reportRes.write_offs)) this.stockWriteOffs = reportRes.write_offs;
        }
        if (!prodRes?.notModified && Array.isArray(prodRes?.products)) {
          this.products = prodRes.products;
          this._productsEtag = prodRes.etag || '';
        }
        if (Array.isArray(custRes?.customers)) {
          this.customers = custRes.customers;
          const def = this.customers.find((c) => this.isDefaultCustomer(c)) || this.customers[0];
          const transactionActive = this.cart.length > 0 || this.editingOrderId != null;
          if (def && !transactionActive) this.selectedCustomerId = def.id;
        }
        if (!ordRes?.notModified && Array.isArray(ordRes?.orders)) {
          this.orders = ordRes.orders.map((o) => this.normalizeApiOrder(o));
          this._ordersEtag = ordRes.etag || '';
        }
        this.applyApiShiftsPayload(shiftRes);
        this.startOrdersPolling();
      } catch (err) {
        this.pushToast(err.message || 'Gagal memuat data toko.');
      }
    },

    async refreshApiShiftOnly() {
      if (this.dataSource !== 'api' || !this.apiAuthenticated) return;
      try {
        const shiftRes = await apiClient.listShifts();
        if (shiftRes) this.applyApiShiftsPayload(shiftRes);
      } catch {}
    },

    applyOrderStockDelta(order, direction) {
      const items = Array.isArray(order?.items) ? order.items : [];
      if (items.length === 0 || (direction !== 1 && direction !== -1)) return;
      let changed = false;
      for (const it of items) {
        const prod = this.products.find((p) => String(p.id) === String(it.product_id));
        if (!prod) continue;
        const unitObj = Array.isArray(prod.units)
          ? prod.units.find((u) => u.unit === it.unit)
          : null;
        const conv = unitObj ? Number(unitObj.conversion || 1) : Number(it.conversion || 1);
        const baseQty = roundQty(Number(it.qty || 0) * conv);
        const allocs = Array.isArray(it.batch_allocations) ? it.batch_allocations : [];
        if (direction === 1) {
          restoreToBatches(prod, allocs, baseQty);
          changed = true;
          continue;
        }
        if (allocs.length > 0 && Array.isArray(prod.batches) && prod.batches.length > 0) {
          let matchedAny = false;
          for (const al of allocs) {
            const qty = roundQty(Number(al.qty ?? al.qty_base ?? 0));
            const code = al.code || al.batch_code;
            if (qty <= 0 || !code) continue;
            const existing = prod.batches.find((b) => b.code === code);
            if (existing) {
              existing.remaining_qty = roundQty(Math.max(0, Number(existing.remaining_qty || 0) - qty));
              matchedAny = true;
            }
          }
          if (matchedAny) {
            prod.stock = roundQty(
              prod.batches.reduce((s, b) => s + Math.max(0, Number(b.remaining_qty || 0)), 0)
            );
          } else {
            prod.stock = roundQty(Math.max(0, Number(prod.stock || 0) - baseQty));
          }
        } else {
          deductFromBatchesFefo(prod, baseQty);
        }
        changed = true;
      }
      if (changed) this.products = [...this.products];
    },

    applyOrderShiftDelta(paymentMethod, amountDelta) {
      if (this.shift?.status !== 'OPEN') return;
      const delta = Math.round(Number(amountDelta || 0));
      if (!delta) return;
      if (paymentMethod === 'CASH') {
        this.shift.cash_in_sales = Math.max(0, Math.round((this.shift.cash_in_sales || 0) + delta));
        this.shift.expected_cash = Math.max(0, Math.round(Number(this.shift.expected_cash || 0) + delta));
        this.shift = { ...this.shift };
      } else if (paymentMethod === 'QRIS' || paymentMethod === 'TRANSFER') {
        this.shift.qris_in_sales = Math.max(0, Math.round((this.shift.qris_in_sales || 0) + delta));
        this.shift = { ...this.shift };
      }
    },

    async refreshApiLightState() {
      if (this.dataSource !== 'api' || !this.apiAuthenticated) return;
      try {
        const isMgmt = this.role === 'OWNER' || this.role === 'MANAGER';
        const [shiftRes, reportRes] = await Promise.all([
          apiClient.listShifts().catch(() => null),
          isMgmt
            ? apiClient.getReportSummary({
                period: this.reportPeriod,
                from: this.reportStartDate,
                to: this.reportEndDate,
              }).catch(() => null)
            : Promise.resolve(null),
        ]);
        if (shiftRes) this.applyApiShiftsPayload(shiftRes);
        if (reportRes && typeof reportRes === 'object') {
          this.apiReportSummary = reportRes;
          if (Array.isArray(reportRes.write_offs)) this.stockWriteOffs = reportRes.write_offs;
        }
      } catch {}
    },

    normalizeApiOrder(o) {
      if (!o || typeof o !== 'object') return o;
      const items = Array.isArray(o.items) ? o.items : [];
      return {
        ...o,
        id: String(o.id),
        customer_id: o.customer_id ? String(o.customer_id) : '',
        grand_total: Number(o.grand_total || 0),
        paid_total: Number(o.paid_total || 0),
        total_hpp: o.total_hpp != null ? Number(o.total_hpp) : undefined,
        cash_received: Number(o.cash_received || 0),
        change_amount: Number(o.change_amount || 0),
        items: items.map((it) => ({
          ...it,
          product_id: String(it.product_id),
          qty: Number(it.qty || 0),
          conversion: Number(it.conversion || 1),
          unit_price: Number(it.unit_price || 0),
          line_total: Number(it.line_total || 0),
          unit_hpp: it.unit_hpp != null ? Number(it.unit_hpp) : undefined,
        })),
      };
    },

    normalizeApiShift(sh) {
      if (!sh || typeof sh !== 'object') return null;
      const movements = Array.isArray(sh.movements) ? sh.movements : [];
      return {
        ...sh,
        id: String(sh.id),
        opening_cash: Number(sh.opening_cash || 0),
        cash_in_sales: Number(sh.cash_in_sales || 0),
        qris_in_sales: Number(sh.qris_in_sales || 0),
        cash_out_total: Number(sh.cash_out_total || 0),
        expected_cash: sh.expected_cash != null ? Number(sh.expected_cash) : undefined,
        actual_cash: sh.actual_cash != null ? Number(sh.actual_cash) : null,
        variance: sh.variance != null ? Number(sh.variance) : null,
        movements: movements.map((m) => ({
          ...m,
          id: String(m.id),
          amount: Number(m.amount || 0),
          proof_data_url: m.proof_data_url || m.proof_key || null,
        })),
      };
    },

    applyApiShiftsPayload(shiftRes) {
      if (!shiftRes || typeof shiftRes !== 'object') return;
      const history = Array.isArray(shiftRes.history)
        ? shiftRes.history.map((s) => this.normalizeApiShift(s)).filter(Boolean)
        : [];
      this.shiftHistory = history;
      if (shiftRes.active_shift) {
        this.shift = this.normalizeApiShift(shiftRes.active_shift);
      } else if (history[0] && isSameLocalDay(history[0].closed_at, new Date())) {
        this.shift = history[0];
      } else {
        this.shift = null;
      }
    },

    upsertOrderRecord(order) {
      if (!order) return;
      const idx = this.orders.findIndex((x) => String(x.id) === String(order.id));
      if (idx !== -1) {
        this.orders.splice(idx, 1, order);
        this.orders = [...this.orders];
      } else {
        this.orders = [order, ...this.orders];
      }
    },

    startOrdersPolling() {
      this.stopOrdersPolling();
      if (this.dataSource !== 'api' || typeof setInterval !== 'function') return;
      this._ordersPollTimer = setInterval(async () => {
        if (this.dataSource !== 'api' || !this.apiAuthenticated) {
          this.stopOrdersPolling();
          return;
        }
        if (typeof document !== 'undefined' && document.visibilityState === 'hidden') return;
        try {
          const res = await apiClient.listOrders({ etag: this._ordersEtag });
          if (!res.notModified && Array.isArray(res.orders)) {
            this.orders = res.orders.map((o) => this.normalizeApiOrder(o));
            this._ordersEtag = res.etag || '';
          }
        } catch {}
      }, 15000);
    },

    stopOrdersPolling() {
      if (this._ordersPollTimer) {
        clearInterval(this._ordersPollTimer);
        this._ordersPollTimer = null;
      }
    },

    nextOrderIdempotencyKey() {
      if (!this._pendingIdemKey) {
        this._pendingIdemKey =
          typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function'
            ? crypto.randomUUID()
            : `ord-${Date.now()}-${Math.random().toString(16).slice(2)}`;
      }
      return this._pendingIdemKey;
    },

    buildApiOrderPayload(options = {}) {
      const cust = this.activeCustomer;
      return {
        customer_id: cust?.id ? String(cust.id) : '',
        queue_label: this.queueLabel.trim(),
        pay_method: options.save_as_pending ? 'PENDING' : this.payMethod,
        save_as_pending: Boolean(options.save_as_pending),
        force_verify: Boolean(options.forceVerify),
        cash_received: this.payMethod === 'CASH' ? Math.round(this.cashReceivedNum) : 0,
        dp_amount: this.payMethod === 'UNPAID' ? Math.round(this.dpAmountNum) : 0,
        dp_method: this.payMethod === 'UNPAID' ? this.dpMethod : 'CASH',
        require_open_shift: this.role === 'STAFF',
        items: this.cart.map((c) => ({
          product_id: String(c.product_id),
          unit: c.unit,
          qty: Number(c.qty),
        })),
      };
    },

    isDefaultCustomer(c) {
      return Boolean(c && (c.is_default || c.code === 'UMUM' || String(c.id) === '1'));
    },

    async loadStaffRoster() {
      const slug = String(this.authForm.tenant_slug || '').trim();
      if (!slug) {
        this.staffRoster = [];
        this.staffRosterStore = '';
        return;
      }
      try {
        const res = await apiClient.getStaffRoster(slug);
        this.staffRoster = Array.isArray(res?.staff) ? res.staff : [];
        this.staffRosterStore = res?.store_name || '';
        this.authForm.error = '';
      } catch (err) {
        this.staffRoster = [];
        this.staffRosterStore = '';
        this.authForm.error = err.message || 'Kode toko tidak ditemukan.';
      }
    },

    async submitAuthOwner() {
      this.authForm.error = '';
      this.authForm.busy = true;
      try {
        const res =
          this.authMode === 'register'
            ? await apiClient.registerOwner({
                store_name: this.authForm.store_name,
                full_name: this.authForm.full_name,
                email: this.authForm.email,
                phone: this.authForm.phone,
                password: this.authForm.password,
              })
            : await apiClient.loginEmail(this.authForm.email, this.authForm.password);
        if (res?.user) {
          await this.applyAuthenticatedUser(res.user);
          this.pushToast(`Selamat datang, ${res.user.full_name}`);
        }
      } catch (err) {
        this.authForm.error = err.message || 'Gagal autentikasi.';
      } finally {
        this.authForm.busy = false;
      }
    },

    async submitAuthPin() {
      this.authForm.error = '';
      this.authForm.busy = true;
      try {
        const res = await apiClient.loginPin(
          this.authForm.tenant_slug,
          this.authForm.username,
          this.authForm.pin
        );
        if (res?.user) {
          await this.applyAuthenticatedUser(res.user);
          this.pushToast(`Halo ${res.user.full_name}, shift kasir siap.`);
        }
      } catch (err) {
        this.authForm.error = err.message || 'PIN atau username salah.';
      } finally {
        this.authForm.busy = false;
      }
    },

    async logoutApiSession() {
      this.stopOrdersPolling();
      this.stopQrisCameraScan();
      try {
        await apiClient.logout();
      } catch {}
      this.apiAuthenticated = false;
      this.apiUser = null;
      this.apiSettings = null;
      this.customStaticQris = '';
      this.qrisSettingsInput = '';
      this.qrisSettingsError = '';
      this.staffAccounts = [];
      this.orders = [];
      this.products = [];
      this.customers = [];
      this.suppliers = [];
      this.purchases = [];
      this.purchasesLoaded = false;
      this.purchasesLoading = false;
      this.triageQueue = [];
      this.triageIndex = 0;
      this.selectedCustomerId = 1;
      this.shift = null;
      this.shiftHistory = [];
      this.lastClosedSummary = null;
      this.apiReportSummary = null;
      this.cart = [];
      this.editingOrderId = null;
      this.activeOrderDetail = null;
      this.activeProductDetail = null;
      this._ordersEtag = '';
      this._productsEtag = '';
      this._pendingIdemKey = '';
      this.desktopProfileMenuOpen = false;
      this.closeMobileDrawer(true);
      if (this.authForm.tenant_slug) {
        await this.loadStaffRoster();
      }
      this.pushToast('Berhasil keluar dari akun.');
    },

    async loadStaffAccounts() {
      if (this.dataSource !== 'api' || this.role !== 'OWNER') return;
      try {
        const res = await apiClient.listStaff();
        this.staffAccounts = Array.isArray(res?.staff) ? res.staff : [];
      } catch {
        this.staffAccounts = [];
      }
    },

    async submitCreateStaff() {
      this.staffForm.error = '';
      try {
        await apiClient.createStaff({
          full_name: this.staffForm.full_name,
          username: this.staffForm.username,
          pin: this.staffForm.pin,
          role: this.staffForm.role,
        });
        this.staffForm = { full_name: '', username: '', pin: '', role: 'STAFF', error: '' };
        await this.loadStaffAccounts();
        this.pushToast('Akun kasir berhasil dibuat.');
      } catch (err) {
        this.staffForm.error = err.message || 'Gagal membuat akun kasir.';
      }
    },

    async toggleStaffActive(staff) {
      if (!staff) return;
      try {
        await apiClient.updateStaff(staff.id, { is_active: !staff.is_active });
        await this.loadStaffAccounts();
        this.pushToast(staff.is_active ? `Akses ${staff.full_name} dicabut.` : `${staff.full_name} diaktifkan kembali.`);
      } catch (err) {
        this.pushToast(err.message || 'Gagal memperbarui status kasir.');
      }
    },

    switchRole(nextRole) {
      this.role = nextRole;
      this.validateRoleTab();
      this.saveState();
      this.pushToast(
        nextRole === 'OWNER'
          ? 'Mode Owner/Adik aktif'
          : 'Mode Karyawan aktif'
      );
    },

    _navUrlForTab(tab) {
      if (typeof window === 'undefined' || !window.location) return '';
      const pathname = window.location.pathname || '';
      const search = window.location.search || '';
      return `${pathname}${search}#${tab}`;
    },

    _navMakeState(tab, layer = null, depth = 0) {
      return {
        __serambiNav: 1,
        tab,
        layer: layer ? { type: layer.type, id: layer.id } : null,
        depth,
      };
    },

    _navPushState(tab, layer, depth) {
      try {
        window.history.pushState(this._navMakeState(tab, layer, depth), '', this._navUrlForTab(tab));
      } catch { /* no history support (sandbox / restricted) */ }
    },

    _navReplaceState(tab, layer, depth) {
      try {
        window.history.replaceState(this._navMakeState(tab, layer, depth), '', this._navUrlForTab(tab));
      } catch { /* no history support (sandbox / restricted) */ }
    },

    _navRequestBack() {
      if (typeof window === 'undefined' || !window.history) return false;
      const state = window.history.state;
      // Never leave the app: only go back when the current entry is ours and has a layer.
      if (!state || state.__serambiNav !== 1 || (Number(state.depth) || 0) <= 0) return false;
      this._navPendingBacks = (Number(this._navPendingBacks) || 0) + 1;
      try {
        window.history.back();
      } catch {
        this._navPendingBacks = Math.max(0, (Number(this._navPendingBacks) || 0) - 1);
        return false;
      }
      return true;
    },

    _initBrowserHistory() {
      this._navDialogs = [];
      this._navPendingBacks = 0;
      this._navApplyingPop = false;
      this._navReady = false;
      if (typeof window === 'undefined' || !window.history || !window.location) return;
      const rawHash = String(window.location.hash || '').replace(/^#/, '');
      let hashTab = rawHash;
      try {
        hashTab = decodeURIComponent(rawHash);
      } catch { /* ignore malformed hash */ }
      if (NAV_TAB_IDS.has(hashTab)) this.activeTab = hashTab;
      this.validateRoleTab();
      this._navReady = true;
      try {
        window.history.replaceState(this._navMakeState(this.activeTab, null, 0), '', this._navUrlForTab(this.activeTab));
      } catch { /* no history support (sandbox / restricted) */ }
    },

    _currentNavSubviewId() {
      if (this.activeTab === 'opname' && this.opnameSessionOpen) return 'opnameSession';
      if (this.activeTab === 'kulakan' && this.selectedPurchasePartyKey) return 'purchaseParty';
      const viewportWidth = typeof window !== 'undefined' ? Number(window.innerWidth || 1024) : 1024;
      if (viewportWidth < 1024) {
        if (this.activeTab === 'supplier' && this.supplierEditorOpen) return 'supplierEditor';
        if (this.activeTab === 'pelanggan' && this.mobileCustomerEditorOpen) return 'customerEditor';
        return null;
      }
      if (this.activeTab === 'laporan' && this.desktopReportInlineOpen) return 'reportDrilldown';
      return null;
    },

    _currentNavLayers() {
      const layers = [];
      const subviewId = this._currentNavSubviewId();
      if (subviewId) layers.push({ type: 'subview', id: subviewId });
      const dialogs = Array.isArray(this._navDialogs) ? this._navDialogs : [];
      for (const id of dialogs) layers.push({ type: 'dialog', id });
      return layers;
    },

    _syncNavHistory() {
      if (!this._navReady || typeof window === 'undefined' || !window.history) return;
      if (this._navApplyingPop) return;
      if ((Number(this._navPendingBacks) || 0) > 0) return;
      const state = window.history.state;
      if (!state || state.__serambiNav !== 1) return;

      const layers = this._currentNavLayers();
      const desiredLayer = layers.length ? layers[layers.length - 1] : null;
      const desiredDepth = layers.length;
      const desiredTab = NAV_TAB_IDS.has(this.activeTab) ? this.activeTab : 'beranda';
      const currentDepth = Math.max(0, Number(state.depth) || 0);
      const currentLayer = state.layer || null;

      if (currentDepth > desiredDepth) {
        if (!this._navRequestBack()) this._navReplaceState(desiredTab, desiredLayer, desiredDepth);
        return;
      }
      if (currentDepth < desiredDepth) {
        this._navPushState(desiredTab, desiredLayer, desiredDepth);
        return;
      }
      if (!sameNavLayer(currentLayer, desiredLayer)) {
        this._navReplaceState(desiredTab, desiredLayer, desiredDepth);
        return;
      }
      if (state.tab !== desiredTab) {
        this._navPushState(desiredTab, desiredLayer, desiredDepth);
        return;
      }
      if (window.location && window.location.hash !== `#${desiredTab}`) {
        try {
          window.history.replaceState(state, '', this._navUrlForTab(desiredTab));
        } catch { /* ignore */ }
      }
    },

    _openDialogElement(dlg, id) {
      if (!dlg || dlg.open || typeof dlg.showModal !== 'function') return false;
      if (dlg.classList?.contains?.('wise-sheet')) resetSheetPresentation(dlg);
      dlg._serambiNavId = id;
      if (!dlg._serambiNavCloseBound && typeof dlg.addEventListener === 'function') {
        dlg._serambiNavCloseBound = true;
        dlg.addEventListener('close', () => this._onDialogClosed(dlg));
      }
      dlg.showModal();
      if (!Array.isArray(this._navDialogs)) this._navDialogs = [];
      const existingIndex = this._navDialogs.lastIndexOf(id);
      if (existingIndex >= 0) this._navDialogs.splice(existingIndex, 1);
      this._navDialogs.push(id);
      this._syncNavHistory();
      return true;
    },

    _closeDialogElement(dlg) {
      if (!dlg) return;
      if (dlg.open && typeof dlg.close === 'function') {
        try {
          dlg.close();
        } catch { /* ignore close errors */ }
      }
      this._onDialogClosed(dlg);
    },

    _onDialogClosed(dlg) {
      if (!dlg) return;
      const id = dlg._serambiNavId || (dlg.id === 'mobileDrawer' ? 'mobileDrawer' : '');
      if (!id) return;
      const list = Array.isArray(this._navDialogs) ? this._navDialogs : [];
      const idx = list.lastIndexOf(id);
      if (idx === -1) return;
      list.splice(idx, 1);
      if (id === 'mobileDrawer') this.mobileDrawerOpen = false;
      if (!this._navApplyingPop) this._syncNavHistory();
    },

    _closeNavLayer(layer) {
      if (!layer) return;
      if (layer.type === 'dialog') {
        if (layer.id === 'mobileDrawer') {
          if (typeof this._closeDrawerEl === 'function') {
            this.closeMobileDrawer(true);
            return;
          }
          const drawer = typeof document !== 'undefined' ? document.getElementById('mobileDrawer') : null;
          if (drawer) this._closeDialogElement(drawer);
          return;
        }
        this.closeDialog(layer.id);
        return;
      }
      if (layer.type === 'subview') {
        if (layer.id === 'supplierEditor') this.closeSupplierDialog();
        else if (layer.id === 'customerEditor') this.mobileCustomerEditorOpen = false;
        else if (layer.id === 'reportDrilldown') this.desktopReportInlineOpen = false;
        else if (layer.id === 'opnameSession') this.closeOpnameSession();
        else if (layer.id === 'purchaseParty') this.selectedPurchasePartyKey = null;
      }
    },

    _handleNavPopState(e) {
      if (typeof window === 'undefined' || !window.history) return;
      const pending = Number(this._navPendingBacks) || 0;
      if (pending > 0) {
        this._navPendingBacks = pending - 1;
        if (this._navPendingBacks === 0) this._syncNavHistory();
        return;
      }
      const state = e && Object.prototype.hasOwnProperty.call(e, 'state') ? e.state : window.history.state;
      if (!state || state.__serambiNav !== 1) return;
      const targetTab = NAV_TAB_IDS.has(state.tab) ? state.tab : 'beranda';
      const targetDepth = Math.max(0, Number(state.depth) || 0);
      const targetLayer = state.layer || null;

      this._navApplyingPop = true;
      try {
        let layers = this._currentNavLayers();
        let guard = 0;
        while (layers.length > targetDepth && guard < 40) {
          this._closeNavLayer(layers[layers.length - 1]);
          layers = this._currentNavLayers();
          guard += 1;
        }
        if (
          layers.length === targetDepth
          && targetDepth > 0
          && !sameNavLayer(layers[layers.length - 1], targetLayer)
        ) {
          while (layers.length > 0 && guard < 40) {
            this._closeNavLayer(layers[layers.length - 1]);
            layers = this._currentNavLayers();
            guard += 1;
          }
        }
        if (this.activeTab !== targetTab) this.activeTab = targetTab;
        this.validateRoleTab();
      } finally {
        this._navApplyingPop = false;
      }

      const layersAfter = this._currentNavLayers();
      const layerAfter = layersAfter.length ? layersAfter[layersAfter.length - 1] : null;
      const depthAfter = layersAfter.length;
      const stateAfter = window.history.state;
      if (
        !stateAfter
        || stateAfter.__serambiNav !== 1
        || stateAfter.tab !== this.activeTab
        || !sameNavLayer(stateAfter.layer || null, layerAfter)
        || (Number(stateAfter.depth) || 0) !== depthAfter
        || window.location.hash !== `#${this.activeTab}`
      ) {
        try {
          window.history.replaceState(
            this._navMakeState(this.activeTab, layerAfter, depthAfter),
            '',
            this._navUrlForTab(this.activeTab)
          );
        } catch { /* ignore */ }
      }
      this._syncNavHistory();
    },

    get permissions() {
      return resolveRolePermissions(this.role, this.apiUser?.permissions || null);
    },

    can(permission) {
      return Boolean(this.permissions?.[permission]);
    },

    formatProductMetaLine(sku, rack, stockText) {
      const parts = [];
      const cleanSku = String(sku || '').trim();
      const cleanRack = String(rack || '').trim();
      const cleanStock = String(stockText || '').trim();
      if (cleanSku) parts.push(cleanSku);
      if (cleanRack) parts.push(cleanRack);
      if (cleanStock) parts.push(cleanStock);
      return parts.join(' · ') || 'Belum ada detail';
    },

    validateRoleTab() {
      if (this.activeTab === 'kasir' && typeof window !== 'undefined' && window.innerWidth < 1024) {
        this.activeTab = 'beranda';
        return;
      }
      const tabGuards = {
        beranda: true,
        kasir: true,
        transaksi: true,
        laci: this.can('can_open_close_shift') || this.can('can_collect_payment'),
        barang: true,
        kulakan: this.can('can_manage_purchases'),
        opname: this.can('can_submit_blind_opname') || this.can('can_approve_opname'),
        retur:
          this.can('can_manage_purchases') ||
          this.can('can_submit_blind_opname') ||
          this.can('can_approve_opname'),
        supplier: this.can('can_manage_purchases'),
        pelanggan: this.can('can_edit_prices'),
        laporan: this.can('can_view_cost_and_profit'),
        menu: true,
        pengaturan: true,
      };
      if (!tabGuards[this.activeTab]) {
        this.activeTab = 'beranda';
      }
    },

    // --- Wise 2-Step Full-Screen (Mobile) & Split-Pane (Desktop) Transaction Flow ---
    focusKasirSearchInput() {
      this.$nextTick(() => {
        if (window.innerWidth >= 1024 && this.activeTab === 'kasir') {
          this.$refs.desktopSearchInput?.focus();
        } else {
          this.$refs.searchInput?.focus();
        }
      });
    },

    openNewTransaction() {
      this.txStep = 1;
      this.checkoutError = '';
      if (window.innerWidth >= 1024) {
        this.activeTab = 'kasir';
        this.focusKasirSearchInput();
        return;
      }
      this.openDialog('txDialog');
      this.focusKasirSearchInput();
    },

    closeTxDialog(keepKasirTab = false) {
      this.txStep = 1;
      this.checkoutError = '';
      this.closeDialog('txDialog');
      if (this.activeTab === 'kasir' && !keepKasirTab) {
        this.activeTab = 'beranda';
      }
    },

    goToPayStep() {
      if (this.cart.length === 0) return;
      const unaudited = this.cartUnauditedProducts();
      if (unaudited.length > 0) {
        if (!this.canQuickCheck()) {
          this.pushToast(
            `Ada ${unaudited.length} barang belum dicek. Minta Owner/Manager menyelesaikan Cek Cepat Barang terlebih dulu.`
          );
          return;
        }
        this._payCheckActive = true;
        this._payCheckTotal = unaudited.length;
        this._payCheckQueue = unaudited.map((p) => String(p.id));
        this._payCheckHistory = [];
        this.openPayQuickCheckNext();
        return;
      }
      this.enterPayStep();
    },

    enterPayStep() {
      this.payMethod = 'CASH';
      this.cashReceivedInput = formatRupiahValue(this.cartTotal);
      this.dpAmountInput = '';
      this.dpMethod = 'CASH';
      this.checkoutError = '';
      this.txStep = 2;
      this.refreshDynamicQris();
    },

    backToStep1() {
      this.checkoutError = '';
      this.txStep = 1;
    },

    // --- Top-Layer Toast & Native Dialog helpers ---
    syncToastPopover() {
      this.$nextTick(() => {
        const host = this.$refs.toastHost;
        if (!host || typeof host.showPopover !== 'function') return;
        try {
          if (this.toasts.length > 0) {
            if (host.matches(':popover-open')) host.hidePopover();
            host.showPopover();
          } else if (host.matches(':popover-open')) {
            host.hidePopover();
          }
        } catch {
          // Graceful fallback
        }
      });
    },

    pushToast(msg) {
      if (!msg) return;
      if (this.toasts.some((t) => t.msg === msg)) {
        this.syncToastPopover();
        return;
      }
      const id = Date.now() + Math.random();
      this.toasts = [...this.toasts.slice(-1), { id, msg }];
      this.liveMessage = msg;
      this.syncToastPopover();
      setTimeout(() => {
        this.toasts = this.toasts.filter((t) => t.id !== id);
        if (this.toasts.length === 0) this.syncToastPopover();
      }, 3600);
    },

    openDialog(refName) {
      this._showRefDialog(refName);
    },

    jumpToLaporanSection(elementId) {
      this.activeTab = 'laporan';
      this.reportSubTab = 'keuangan';
      this.$nextTick(() => {
        requestAnimationFrame(() => {
          const el = document.getElementById(elementId);
          if (el) {
            el.scrollIntoView({ behavior: 'smooth', block: 'center' });
            el.focus?.({ preventScroll: true });
          }
        });
      });
    },

    closeDialog(refName) {
      const dlg = this.$refs?.[refName];
      if (dlg && dlg.open) this._closeDialogElement(dlg);
    },

    openMobileDrawer() {
      if (typeof this._openDrawerEl === 'function') this._openDrawerEl();
    },

    closeMobileDrawer(instant = false) {
      if (typeof this._closeDrawerEl === 'function') this._closeDrawerEl(instant);
    },

    openSettingsPage() {
      this.desktopProfileMenuOpen = false;
      this.activeTab = 'pengaturan';
      this.qrisSettingsInput = this.customStaticQris || '';
      this.qrisSettingsError = '';
    },

    withSubmitLock(fn) {
      if (this.isSubmitting) return;
      this.isSubmitting = true;
      setTimeout(async () => {
        try {
          await fn();
        } finally {
          this.isSubmitting = false;
        }
      }, 240);
    },

    // --- Computed Helpers ---
    get activeCustomer() {
      return this.customers.find((c) => String(c.id) === String(this.selectedCustomerId)) || this.customers[0];
    },

    get hasConfiguredQris() {
      return Boolean((this.customStaticQris || '').trim());
    },

    get canShowDynamicQris() {
      return this.dataSource === 'demo' || this.hasConfiguredQris;
    },

    get activeStaticQris() {
      const custom = (this.customStaticQris || '').trim();
      if (custom) return custom;
      return this.dataSource === 'demo' ? this.store.staticQris : '';
    },

    get qrisInputPreview() {
      const check = inspectStaticQrisInput(this.qrisSettingsInput);
      return check.valid ? check.meta : null;
    },

    get searchResults() {
      if (!this.searchQuery.trim()) return [];
      return matchCatalog(this.products, this.searchQuery, 6);
    },

    get cartTotal() {
      return this.cart.reduce((sum, it) => sum + Math.round(it.qty * it.unit_price), 0);
    },

    get cartTotalHpp() {
      return this.cart.reduce((sum, it) => sum + Math.round(it.qty * it.unit_hpp), 0);
    },

    get cartPhysicalSummary() {
      return this.formatPhysicalCount(this.cart);
    },

    get cashReceivedNum() {
      return parseRupiahInput(this.cashReceivedInput);
    },

    get cashShortfall() {
      return Math.max(0, this.cartTotal - this.cashReceivedNum);
    },

    get cashChange() {
      return Math.max(0, this.cashReceivedNum - this.cartTotal);
    },

    get dpAmountNum() {
      return parseRupiahInput(this.dpAmountInput);
    },

    get unpaidRemaining() {
      return Math.max(0, this.cartTotal - this.dpAmountNum);
    },

    /**
     * Format pemisah ribuan "." saat user mengetik nominal.
     * Dipakai di template: x-model="form.field" @input="formatMoneyInput(form, 'field')".
     * Nilai yang disimpan tetap string terformat; parse tetap via parseRupiahInput.
     */
    formatMoneyInput(target, key, event) {
      if (!target) return;
      const el = event?.target;
      const state = computeMoneyInputState(target[key], el?.selectionStart, event?.inputType);
      target[key] = state.value;
      if (el && typeof el.setSelectionRange === 'function') {
        this.$nextTick(() => {
          if (el.value !== state.value) el.value = state.value;
          try { el.setSelectionRange(state.caret, state.caret); } catch {}
        });
      }
    },

    get staffCashExceedsLimit() {
      return this.role === 'STAFF' && this.cartTotal > this.store.cashApprovalLimit;
    },

    get shiftLockedForStaffToday() {
      return (
        this.role === 'STAFF' &&
        this.shift?.status === 'CLOSED' &&
        isSameLocalDay(this.shift.closed_at, new Date())
      );
    },

    get stockStatusCounts() {
      const base = this.products.filter((p) => p.is_active !== false);
      let expiring = 0;
      let lowStock = 0;
      for (const p of base) {
        if (p.stock <= p.min_stock) lowStock += 1;
        const d = productNearestExpiryDays(p);
        if (d !== null && d <= 30) expiring += 1;
      }
      return { all: base.length, expiring, lowStock };
    },

    get filteredProducts() {
      const q = this.stockSearchQuery.trim().toLowerCase();
      const archivedMode = this.stockStatusFilter === 'ARCHIVED';
      return this.products.filter((p) => {
        if (archivedMode) {
          if (p.is_active !== false) return false;
        } else {
          if (p.is_active === false) return false;
          if (this.stockStatusFilter === 'LOW_STOCK' && p.stock > p.min_stock) return false;
          if (this.stockStatusFilter === 'EXPIRING') {
            const d = productNearestExpiryDays(p);
            if (d === null || d > 30) return false;
          }
        }
        if (this.auditFilter === 'PENDING' && !this.isUnaudited(p)) return false;
        if (this.auditFilter === 'DONE' && this.isUnaudited(p)) return false;
        const rackOk = this.rackFilter === 'ALL' || p.rack === this.rackFilter;
        if (!rackOk) return false;
        if (!q) return true;
        return (
          p.sku.toLowerCase().includes(q) ||
          (p.alias || '').toLowerCase().includes(q) ||
          p.name.toLowerCase().includes(q) ||
          p.rack.toLowerCase().includes(q)
        );
      });
    },

    get quickPickProducts() {
      const out = [];
      for (const p of this.products) {
        if (p.is_active !== false) {
          out.push(p);
          if (out.length >= 12) break;
        }
      }
      return out;
    },

    // Barang aktif saja — untuk picker/combobox yang tidak boleh menampilkan arsip.
    get activeProducts() {
      return (this.products || []).filter((p) => p && p.is_active !== false);
    },

    get visibleProducts() {
      return this.filteredProducts.slice(0, this.catalogPageSize);
    },

    loadMoreCatalog() {
      this.catalogPageSize += 50;
    },

    get archivedCount() {
      return this.products.filter((p) => p.is_active === false).length;
    },

    get rackList() {
      const set = new Set(this.products.filter((p) => p.is_active !== false).map((p) => p.rack).filter(Boolean));
      const racks = Array.from(set).sort((a, b) => String(a).localeCompare(String(b), 'id', { sensitivity: 'base' }));
      return ['ALL', ...racks];
    },

    get rackFilterLabel() {
      return this.rackFilter === 'ALL' ? 'Semua Rak' : this.rackFilter;
    },

    get filteredRackList() {
      const q = String(this.rackQuery || '').trim().toLowerCase();
      if (!q) return this.rackList;
      return this.rackList.filter((rk) => (rk === 'ALL' ? 'semua rak' : String(rk).toLowerCase()).includes(q));
    },

    openRackCombo() {
      if (this.rackComboOpen) return;
      this.rackQuery = '';
      this.rackComboOpen = true;
    },

    closeRackCombo() {
      this.rackComboOpen = false;
      this.rackQuery = this.rackFilterLabel;
    },

    selectRackFromCombo(rk) {
      this.rackFilter = rk;
      this.closeRackCombo();
    },

    // --- Combobox generik (Satuan / Rak / Pelanggan): 1 klik langsung buka,
    // searchable, opsi A–Z, dan tetap creatable karena input tetap bebas ketik.
    sortComboList(list) {
      return [...(list || [])].sort((a, b) =>
        String(a).localeCompare(String(b), 'id', { sensitivity: 'base' })
      );
    },

    comboIsOpen(key) {
      return Boolean(this.comboOpen?.[key]);
    },

    openComboMenu(key) {
      if (!key || this.comboIsOpen(key)) return;
      this.comboOpen = { ...this.comboOpen, [key]: true };
      this.comboFilter = { ...this.comboFilter, [key]: '' };
    },

    closeComboMenu(key) {
      if (!key) return;
      this.comboOpen = { ...this.comboOpen, [key]: false };
    },

    onComboInput(key, value) {
      if (!key) return;
      this.comboOpen = { ...this.comboOpen, [key]: true };
      this.comboFilter = { ...this.comboFilter, [key]: String(value ?? '') };
    },

    filterComboOptions(options, key) {
      const q = String(this.comboFilter?.[key] ?? '').trim().toLowerCase();
      const sorted = this.sortComboList(options);
      if (!q) return sorted;
      return sorted.filter((opt) => String(opt).toLowerCase().includes(q));
    },

    unitComboOptions(key, form) {
      const names = new Set(this.storeUnits || []);
      for (const u of form?.units || []) {
        if (u?.unit) names.add(String(u.unit));
      }
      return this.filterComboOptions(Array.from(names), key);
    },

    rackComboOptions(key) {
      const racks = (this.rackList || []).filter((rk) => rk && rk !== 'ALL');
      return this.filterComboOptions(racks, key);
    },

    get activeCatalogFilterCount() {
      let n = 0;
      if (this.stockStatusFilter !== 'ALL') n += 1;
      if (this.auditFilter !== 'ALL') n += 1;
      if (this.rackFilter !== 'ALL') n += 1;
      return n;
    },

    get filteredOrders() {
      const q = String(this.txSearchQuery || '').trim().toLowerCase();
      return this.orders
        .filter((o) => o.status === this.orderFilter)
        .filter((o) => {
          if (!q) return true;
          const hay = [
            o.order_number,
            o.customer_name,
            o.queue_label,
            o.created_by,
            ...(o.items || []).map((i) => i.name),
          ]
            .filter(Boolean)
            .join(' ')
            .toLowerCase();
          return hay.includes(q);
        })
        .sort((a, b) => new Date(b.ordered_at) - new Date(a.ordered_at));
    },

    get visibleOrders() {
      return this.filteredOrders.slice(0, this.ordersPageSize);
    },

    loadMoreOrders() {
      this.ordersPageSize += 50;
    },

    get visibleGroupedOrders() {
      const groups = [];
      const map = new Map();
      const todayKey = toLocalDateKey(new Date());
      const yesterday = new Date();
      yesterday.setDate(yesterday.getDate() - 1);
      const yesterdayKey = toLocalDateKey(yesterday);

      for (const ord of this.visibleOrders) {
        const key = toLocalDateKey(ord.ordered_at) || 'other';
        let grp = map.get(key);
        if (!grp) {
          const dateLabel =
            key === todayKey
              ? 'Hari Ini'
              : key === yesterdayKey
              ? 'Kemarin'
              : formatShortDate(ord.ordered_at);
          grp = { dateKey: key, dateLabel, orders: [] };
          map.set(key, grp);
          groups.push(grp);
        }
        grp.orders.push(ord);
      }
      return groups;
    },

    get groupedFilteredOrders() {
      const groups = [];
      const map = new Map();
      const todayKey = toLocalDateKey(new Date());
      const yesterday = new Date();
      yesterday.setDate(yesterday.getDate() - 1);
      const yesterdayKey = toLocalDateKey(yesterday);

      for (const ord of this.filteredOrders) {
        const key = toLocalDateKey(ord.ordered_at) || 'other';
        let grp = map.get(key);
        if (!grp) {
          const dateLabel =
            key === todayKey
              ? 'Hari Ini'
              : key === yesterdayKey
              ? 'Kemarin'
              : formatShortDate(ord.ordered_at);
          grp = { dateKey: key, dateLabel, orders: [] };
          map.set(key, grp);
          groups.push(grp);
        }
        grp.orders.push(ord);
      }
      return groups;
    },

    get orderCounts() {
      const c = { PENDING: 0, WAITING_APPROVAL: 0, UNPAID: 0, PAID: 0, VOIDED: 0 };
      for (const o of this.orders) {
        if (c[o.status] !== undefined) c[o.status] += 1;
      }
      return c;
    },

    get todaySummary() {
      const todayPaid = filterOrdersByPeriod(this.orders, 'today').filter((o) => o.status === 'PAID');
      const todayPaidRevenue = todayPaid.reduce((s, o) => s + Number(o.grand_total || 0), 0);
      const todayPaidHpp = todayPaid.reduce((s, o) => s + Number(o.total_hpp || 0), 0);
      return {
        todayPaidOrders: todayPaid,
        todayPaidCount: todayPaid.length,
        todayCashCount: todayPaid.filter((o) => o.payment_method === 'CASH').length,
        todayQrisCount: todayPaid.filter((o) => o.payment_method === 'QRIS').length,
        todayPaidRevenue,
        todayPaidGrossProfit: todayPaidRevenue - todayPaidHpp,
      };
    },

    get customReportRange() {
      return { startDate: this.reportStartDate, endDate: this.reportEndDate };
    },

    get reportPeriodLabel() {
      if (this.reportPeriod === 'today') return 'Hari Ini';
      if (this.reportPeriod === '7d') return '7 Hari Terakhir';
      if (this.reportPeriod === 'custom') {
        const s = this.reportStartDate || toLocalDateKey(new Date());
        const e = this.reportEndDate || s;
        return s === e ? formatShortDate(`${s}T12:00:00`) : `${formatShortDate(`${s}T12:00:00`)} – ${formatShortDate(`${e}T12:00:00`)}`;
      }
      return 'Bulan Ini (30 Hari)';
    },

    get ownerDashboard() {
      const allShifts = [this.shift, ...(this.shiftHistory || [])].filter(Boolean);
      const todaySummary = this.todaySummary;

      // Live active queues/alerts across the store
      const pending = this.orders.filter((o) => o.status === 'PENDING');
      const waiting = this.orders.filter((o) => o.status === 'WAITING_APPROVAL');
      const unpaid = this.orders.filter((o) => o.status === 'UNPAID');
      const receivableTotal = unpaid.reduce((s, o) => s + (o.grand_total - o.paid_total), 0);

      // Period-filtered financial summary (100% mathematically locked: Omzet === Tunai + QRIS + Piutang!)
      const customRange = this.customReportRange;
      const fin = computeFinancialSummary(
        this.orders,
        allShifts,
        this.reportPeriod,
        new Date(),
        customRange,
        this.stockWriteOffs
      );
      const periodOrders = filterOrdersByPeriod(this.orders, this.reportPeriod, new Date(), customRange);
      const { startMs, endMs } = getPeriodBounds(this.reportPeriod, new Date(), customRange);
      const periodWriteOffs = (this.stockWriteOffs || []).filter((w) => {
        const t = new Date(w.created_at).getTime();
        return Number.isFinite(t) && t >= startMs && t <= endMs;
      });
      const periodVoided = periodOrders.filter((o) => o.status === 'VOIDED');
      const periodVoidTotal = periodVoided.reduce((s, o) => s + o.grand_total, 0);

      const salesMatrix = buildProductSalesReport(
        this.products,
        this.orders,
        this.reportPeriod,
        new Date(),
        customRange
      );
      const fastList = salesMatrix
        .filter((p) => p.qty_sold > 0)
        .sort((a, b) => b.revenue - a.revenue || b.qty_sold - a.qty_sold);
      const slowList = salesMatrix
        .filter((p) => p.is_active !== false && p.stock > 0 && p.qty_sold === 0)
        .sort((a, b) => b.capital_tied - a.capital_tied);

      const lowStockList = [...this.products]
        .filter((p) => p.is_active !== false && p.stock <= p.min_stock)
        .sort((a, b) => a.stock - b.stock);

      const expiringList = [];
      for (const p of this.products) {
        if (p.is_active === false || !p.track_expiry) continue;
        for (const b of p.batches || []) {
          if (b.remaining_qty <= 0) continue;
          const d = daysUntil(b.expiry_date);
          if (d !== null && d <= 30) {
            expiringList.push({
              product_id: p.id,
              sku: p.sku,
              name: p.name,
              rack: p.rack,
              unit: p.base_unit,
              batch_code: b.code,
              expiry_date: b.expiry_date,
              remaining_qty: b.remaining_qty,
              days_left: d,
            });
          }
        }
      }
      expiringList.sort((a, b) => a.days_left - b.days_left);

      const dashboard = {
        revenuePaid: todaySummary.todayPaidRevenue,
        grossProfit: todaySummary.todayPaidGrossProfit,
        periodOrderCount: fin.recordedOrderCount,
        periodRevenue: fin.recordedRevenue,
        periodHpp: fin.recordedHpp,
        periodGrossProfit: fin.grossProfit,
        periodCashOut: fin.cashOutTotal,
        periodWriteOffLoss: fin.writeOffLossTotal,
        periodWriteOffs,
        periodNetProfit: fin.netProfit,
        periodWaitingCount: fin.waitingCount,
        periodWaitingTotal: fin.waitingTotal,
        paymentMix: {
          cash: fin.cash,
          qris: fin.qris,
          receivable: fin.receivable,
          total: fin.mixTotal,
          cashPct: fin.cashPct,
          qrisPct: fin.qrisPct,
          receivablePct: fin.receivablePct,
        },
        pending,
        pendingTotal: pending.reduce((s, o) => s + o.grand_total, 0),
        waiting,
        unpaid,
        receivableTotal,
        voided: periodVoided,
        voidTotal: periodVoidTotal,
        salesMatrix,
        fastList,
        slowList,
        slowCapitalTotal: slowList.reduce((s, p) => s + p.capital_tied, 0),
        lowStockList,
        expiringList,
        stockAlertCount: lowStockList.length + expiringList.length,
      };
      const apiPatch = this.apiReportDashboardPatch();
      return apiPatch ? { ...dashboard, ...apiPatch } : dashboard;
    },

    apiReportDashboardPatch() {
      if (this.dataSource !== 'api') return null;
      const s = this.apiReportSummary;
      if (!s || typeof s !== 'object') return null;
      const cash = Number(s.cash_total || 0);
      const qris = Number(s.qris_total || 0) + Number(s.transfer_total || 0);
      const receivable = Number(s.receivable_total || 0);
      const total = cash + qris + receivable;
      const denom = Math.max(1, total);
      const cashPct = total > 0 ? Math.round((cash / denom) * 100) : 0;
      const qrisPct = total > 0 ? Math.round((qris / denom) * 100) : 0;
      return {
        periodOrderCount: Number(s.paid_count || 0) + Number(s.unpaid_count || 0),
        periodRevenue: Number(s.recorded_revenue || 0),
        periodHpp: Number(s.total_hpp || 0),
        periodGrossProfit: Number(s.gross_profit || 0),
        periodCashOut: 0,
        periodWriteOffLoss: Number(s.write_off_loss || 0),
        periodWriteOffs: Array.isArray(s.write_offs) ? s.write_offs : [],
        periodNetProfit: Number(s.net_profit || 0),
        periodWaitingCount: Number(s.waiting_count || 0),
        periodWaitingTotal: 0,
        paymentMix: {
          cash,
          qris,
          receivable,
          total,
          cashPct,
          qrisPct,
          receivablePct: total > 0 ? Math.max(0, 100 - cashPct - qrisPct) : 0,
        },
        voidTotal: Number(s.void_total || 0),
      };
    },

    get reportDrilldownFiltered() {
      const q = this.reportSearchQuery.trim().toLowerCase();
      const source =
        this.activeReportKey === 'slow'
          ? this.ownerDashboard.slowList
          : this.ownerDashboard.fastList;
      if (!q) return source;
      return source.filter(
        (p) =>
          p.name.toLowerCase().includes(q) ||
          p.sku.toLowerCase().includes(q) ||
          (p.alias || '').toLowerCase().includes(q) ||
          (p.rack || '').toLowerCase().includes(q)
      );
    },

    // --- Dynamic Trend Chart synced 100% to active reportPeriod! ---
    get reportTrendData() {
      const { startMs, endMs } = getPeriodBounds(this.reportPeriod, new Date(), this.customReportRange);
      const validOrders = this.orders.filter(
        (o) => (o.status === 'PAID' || o.status === 'UNPAID') &&
               new Date(o.ordered_at).getTime() >= startMs &&
               new Date(o.ordered_at).getTime() <= endMs
      );
      const totalDays = Math.max(1, Math.round((endMs - startMs) / 86_400_000));
      const shortDays = ['Min', 'Sen', 'Sel', 'Rab', 'Kam', 'Jum', 'Sab'];
      const shortMonths = ['Jan', 'Feb', 'Mar', 'Apr', 'Mei', 'Jun', 'Jul', 'Agu', 'Sep', 'Okt', 'Nov', 'Des'];
      const bars = [];

      if (this.reportPeriod === 'today' || totalDays === 1) {
        const d = new Date(startMs);
        const rev = validOrders.reduce((s, o) => s + o.grand_total, 0);
        const prof = rev - validOrders.reduce((s, o) => s + (o.total_hpp || 0), 0);
        const isToday = isSameLocalDay(d, new Date());
        bars.push({
          label: isToday ? 'Hari ini' : `${d.getDate()} ${shortMonths[d.getMonth()]}`,
          rangeLabel: (isToday ? 'Hari ini (' : '') + formatShortDate(d.toISOString()) + (isToday ? ')' : ''),
          revenue: rev,
          profit: prof,
          orderCount: validOrders.length,
        });
      } else if (totalDays <= 7) {
        const count = totalDays;
        for (let i = 0; i < count; i += 1) {
          const d = new Date(startMs + i * 86_400_000);
          const dayOrders = validOrders.filter((o) => isSameLocalDay(o.ordered_at, d));
          const rev = dayOrders.reduce((s, o) => s + o.grand_total, 0);
          const prof = rev - dayOrders.reduce((s, o) => s + (o.total_hpp || 0), 0);
          bars.push({
            label: isSameLocalDay(d, new Date()) ? 'Hari ini' : shortDays[d.getDay()],
            rangeLabel: d.toLocaleDateString('id-ID', { weekday: 'long', day: 'numeric', month: 'short' }),
            revenue: rev,
            profit: prof,
            orderCount: dayOrders.length,
          });
        }
      } else if (totalDays <= 45) {
        // Weekly buckets (2–5 bars) for 8–45 day ranges
        const bucketCount = Math.min(5, Math.max(2, Math.ceil(totalDays / 7)));
        const span = Math.ceil(totalDays / bucketCount);
        for (let b = 0; b < bucketCount; b += 1) {
          const bStart = startMs + b * span * 86_400_000;
          const bEnd = Math.min(endMs, startMs + ((b + 1) * span) * 86_400_000 - 1);
          const bucketOrders = validOrders.filter((o) => {
            const t = new Date(o.ordered_at).getTime();
            return t >= bStart && t <= bEnd;
          });
          const rev = bucketOrders.reduce((s, o) => s + o.grand_total, 0);
          const prof = rev - bucketOrders.reduce((s, o) => s + (o.total_hpp || 0), 0);
          const sDate = new Date(bStart);
          const eDate = new Date(bEnd);
          bars.push({
            label: `Mg ${b + 1}`,
            rangeLabel: `${sDate.getDate()}/${sDate.getMonth() + 1} – ${eDate.getDate()}/${eDate.getMonth() + 1}`,
            revenue: rev,
            profit: prof,
            orderCount: bucketOrders.length,
          });
        }
      } else {
        // Calendar-month buckets for multi-month custom ranges (> 45 days)
        const s0 = new Date(startMs);
        const e0 = new Date(endMs);
        const monthSlices = [];
        let curY = s0.getFullYear();
        let curM = s0.getMonth();
        const endY = e0.getFullYear();
        const endM = e0.getMonth();
        while (curY < endY || (curY === endY && curM <= endM)) {
          const mStart = Math.max(startMs, new Date(curY, curM, 1, 0, 0, 0, 0).getTime());
          const mEnd = Math.min(endMs, new Date(curY, curM + 1, 0, 23, 59, 59, 999).getTime());
          monthSlices.push({ year: curY, month: curM, start: mStart, end: mEnd });
          curM += 1;
          if (curM > 11) {
            curM = 0;
            curY += 1;
          }
        }

        const multiYear = s0.getFullYear() !== e0.getFullYear();
        const groupSize = monthSlices.length > 6 ? Math.ceil(monthSlices.length / 6) : 1;
        for (let i = 0; i < monthSlices.length; i += groupSize) {
          const group = monthSlices.slice(i, i + groupSize);
          const first = group[0];
          const last = group[group.length - 1];
          const bucketOrders = validOrders.filter((o) => {
            const t = new Date(o.ordered_at).getTime();
            return t >= first.start && t <= last.end;
          });
          const rev = bucketOrders.reduce((s, o) => s + o.grand_total, 0);
          const prof = rev - bucketOrders.reduce((s, o) => s + (o.total_hpp || 0), 0);
          const sDate = new Date(first.start);
          const eDate = new Date(last.end);
          const label =
            group.length === 1
              ? (multiYear ? `${shortMonths[first.month]} '${String(first.year).slice(-2)}` : shortMonths[first.month])
              : `${shortMonths[first.month]}–${shortMonths[last.month]}`;
          bars.push({
            label,
            rangeLabel: `${sDate.getDate()} ${shortMonths[sDate.getMonth()]} – ${eDate.getDate()} ${shortMonths[eDate.getMonth()]} ${eDate.getFullYear()}`,
            revenue: rev,
            profit: prof,
            orderCount: bucketOrders.length,
          });
        }
      }

      const maxRev = Math.max(1, ...bars.map((b) => b.revenue));
      return bars.map((b, idx) => ({
        ...b,
        idx,
        heightPct: b.revenue === 0 ? 4 : Math.max(14, Math.round((b.revenue / maxRev) * 100)),
      }));
    },

    get selectedChartBar() {
      if (this.selectedChartBarIndex === null || this.selectedChartBarIndex === undefined) {
        return null;
      }
      const list = this.reportTrendData;
      return list[this.selectedChartBarIndex] || null;
    },

    get reportHeroStats() {
      const { startMs, endMs } = getPeriodBounds(this.reportPeriod, new Date(), this.customReportRange);
      const daysInPeriod = Math.max(1, Math.round((endMs - startMs) / 86_400_000));
      const rev = Number(this.ownerDashboard.periodRevenue || 0);
      const net = Number(this.ownerDashboard.periodNetProfit || 0);
      const dailyAvg = Math.round(rev / daysInPeriod);
      const netMarginPct =
        rev > 0 ? ((net / rev) * 100).toFixed(1).replace('.', ',') : '0,0';

      const bars = this.reportTrendData;
      const maxBarRev = Math.max(1, ...bars.map((b) => b.revenue));
      const avgBarRevenue =
        bars.length > 0
          ? Math.round(bars.reduce((s, b) => s + b.revenue, 0) / bars.length)
          : 0;
      const avgBarHeightPct =
        avgBarRevenue > 0 ? Math.min(92, Math.max(12, Math.round((avgBarRevenue / maxBarRev) * 100))) : 0;

      return {
        daysInPeriod,
        dailyAvg,
        netMarginPct,
        avgBarRevenue,
        avgBarHeightPct,
      };
    },

    get topProductsPreview() {
      const top = this.ownerDashboard.fastList.slice(0, 5);
      const maxRev = Math.max(1, ...top.map((p) => Number(p.revenue || 0)));
      return top.map((p) => ({
        ...p,
        sharePct: Math.max(8, Math.round((Number(p.revenue || 0) / maxRev) * 100)),
      }));
    },

    toggleChartBar(idx) {
      this.selectedChartBarIndex = this.selectedChartBarIndex === idx ? null : idx;
    },

    selectReportPeriod(nextPeriod) {
      this.reportPeriod = nextPeriod;
      if (nextPeriod === 'custom' && (!this.reportStartDate || !this.reportEndDate)) {
        const s = new Date();
        s.setDate(s.getDate() - 6);
        this.reportStartDate = toLocalDateKey(s);
        this.reportEndDate = toLocalDateKey(new Date());
      }
      this.selectedChartBarIndex = null;
      if (this.dataSource === 'api' && this.apiAuthenticated) this.refreshApiLightState();
    },

    onReportDateChange() {
      this.selectedChartBarIndex = null;
      if (this.dataSource === 'api' && this.apiAuthenticated) this.refreshApiLightState();
    },

    // --- Transparent Shift Breakdown (Separates Cash Drawer vs Confirmed QRIS Bank!) ---
    shiftBreakdown(sh) {
      if (!sh) {
        return { cashOrders: [], qrisOrders: [], cashInTotal: 0, qrisInTotal: 0, cashOutTotal: 0 };
      }
      const refDate = new Date(sh.opened_at);
      const dayOrders = this.orders.filter(
        (o) =>
          o.status !== 'VOIDED' &&
          o.status !== 'PENDING' &&
          o.status !== 'WAITING_APPROVAL' &&
          isSameLocalDay(o.ordered_at, refDate)
      );
      const cashOrders = dayOrders.filter((o) => o.payment_method === 'CASH' && o.paid_total > 0);
      const qrisOrders = dayOrders.filter((o) => o.payment_method === 'QRIS' && o.paid_total > 0);
      const cashFromOrders = cashOrders.reduce((s, o) => s + Number(o.paid_total || 0), 0);
      const qrisFromOrders = qrisOrders.reduce((s, o) => s + Number(o.paid_total || 0), 0);

      return {
        cashOrders,
        qrisOrders,
        cashInTotal: cashOrders.length > 0 ? cashFromOrders : Number(sh.cash_in_sales || 0),
        qrisInTotal: qrisOrders.length > 0 ? qrisFromOrders : Number(sh.qris_in_sales || 0),
        cashOutTotal: this.shiftCashOutTotal(sh),
      };
    },

    productNearestExpiryDays(p) {
      return productNearestExpiryDays(p);
    },

    formatStockBreakdown(p) {
      if (!p) return '0';
      return formatStockBreakdown(p.stock, p.units, p.base_unit);
    },

    formatUnitPriceBreakdown(u, baseUnit) {
      return formatUnitPriceBreakdown(u, baseUnit);
    },

    formatOrderItemBatchBreakdown(item) {
      const prod = this.products.find((p) => p.id === item?.product_id);
      return formatBatchAllocations(item, prod?.base_unit || '');
    },

    orderProfitMarginPct(order) {
      const grand = Number(order?.grand_total || 0);
      if (grand <= 0) return '0%';
      const profit = grand - Number(order?.total_hpp || 0);
      return `${((profit / grand) * 100).toFixed(1).replace('.', ',')}%`;
    },

    sortedProductBatches(p) {
      return sortBatchesFefo(p?.batches || []);
    },

    batchStatusMeta(batch, allBatches = []) {
      const d = daysUntil(batch?.expiry_date);
      if (d !== null && d < 0) {
        return { tag: `Expired ${Math.abs(d)}h`, tone: 'unpaid', daysLeft: d };
      }
      const sellable = sortBatchesFefo(allBatches).filter((x) => {
        if (Number(x?.remaining_qty || 0) <= 0) return false;
        const dx = daysUntil(x?.expiry_date);
        return dx === null || dx >= 0;
      });
      const isOldest = sellable.length > 0 && sellable[0].code === batch?.code && sellable[0].expiry_date === batch?.expiry_date;
      if (isOldest) {
        return {
          tag: d !== null && d <= 30 ? `Stok Lama · H-${d}` : 'Stok Lama · Jual Dulu',
          tone: d !== null && d <= 30 ? 'pending' : 'paid',
          daysLeft: d,
        };
      }
      if (Number(batch?.remaining_qty || 0) <= 0) {
        return { tag: 'Habis', tone: 'muted', daysLeft: d };
      }
      return {
        tag: d !== null && d <= 30 ? `Stok Baru · H-${d}` : 'Stok Baru',
        tone: d !== null && d <= 30 ? 'pending' : 'muted',
        daysLeft: d,
      };
    },

    productHasPriceAlert(productId) {
      return this.role === 'OWNER' && this.priceAlerts.some((a) => a.product_id === productId);
    },

    dismissPriceAlert(productId) {
      this.priceAlerts = this.priceAlerts.filter((a) => a.product_id !== productId);
    },

    openProductByAlert(alert) {
      const prod = this.products.find((p) => p.id === alert?.product_id);
      if (!prod) {
        this.dismissPriceAlert(alert?.product_id);
        return;
      }
      this.openEditProductDialog(prod);
    },

    toggleCatalogView() {
      this.catalogViewMode = this.catalogViewMode === 'grid' ? 'list' : 'grid';
    },

    openPhotoLightbox(p) {
      if (!p || !p.photo_url) return;
      this.activeLightboxProduct = p;
      this.openDialog('photoLightboxDialog');
    },

    startVoiceSearch(target = 'cashier') {
      const SR = window.SpeechRecognition || window.webkitSpeechRecognition;
      if (!SR) {
        this.pushToast('Browser ini belum mendukung pencarian suara — silakan ketik kode barang.');
        return;
      }
      if (this.isListeningVoice) return;
      try {
        const rec = new SR();
        rec.lang = 'id-ID';
        rec.interimResults = false;
        rec.maxAlternatives = 1;
        this.isListeningVoice = true;
        this.voiceTarget = target;
        rec.onresult = (evt) => {
          const text = String(evt.results?.[0]?.[0]?.transcript || '').trim();
          if (text) {
            if (target === 'stock') this.stockSearchQuery = text;
            else this.searchQuery = text;
            this.pushToast(`Suara terbaca: "${text}"`);
          }
        };
        rec.onerror = () => {
          this.pushToast('Suara tidak tertangkap — coba ulangi atau ketik kode barang.');
        };
        rec.onend = () => {
          this.isListeningVoice = false;
          this.voiceTarget = '';
        };
        rec.start();
      } catch {
        this.isListeningVoice = false;
        this.voiceTarget = '';
        this.pushToast('Pencarian suara tidak tersedia di perangkat ini.');
      }
    },

    compactProductPriceSummary(p) {
      if (!p || !Array.isArray(p.units) || p.units.length === 0) return '-';
      const first = pickBaseUnit(p);
      const baseStr = formatUnitPriceBreakdown(first, p.base_unit);
      const extraCount = p.units.length - 1;
      const hasWs = p.units.some((u) => Number(u.wholesale_price || 0) > 0);
      const tags = [];
      if (extraCount > 0) tags.push(`+${extraCount} satuan`);
      if (hasWs) tags.push('Grosir');
      return tags.length > 0 ? `${baseStr} · ${tags.join(' · ')}` : baseStr;
    },

    primaryUnitPrice(p) {
      if (!p || !Array.isArray(p.units) || p.units.length === 0) {
        return { priceText: '-', unitText: '', extraUnits: 0 };
      }
      const first = pickBaseUnit(p);
      return {
        priceText: formatRp(first.retail_price),
        unitText: `/${first.unit}`,
        extraUnits: Math.max(0, p.units.length - 1),
      };
    },

    // --- Formatting & Status Helpers ---
    formatRp,
    formatCompactRp,
    formatCompactItemCount,
    formatTimeHms,
    formatTimeHm,
    formatShortDate,
    formatMinutesAgo,
    daysUntil,
    orderDisplayTitle,
    orderDisplaySubtitle,

    formatPhysicalCount(items) {
      const kinds = items.length;
      const totalQty = roundQty(items.reduce((s, it) => s + Number(it.qty || 0), 0));
      return `${kinds} Macam · ${totalQty} Item`;
    },

    shiftCashOutTotal(sh) {
      if (!sh || !Array.isArray(sh.movements)) return 0;
      return sh.movements.reduce((s, m) => s + Math.round(Number(m.amount || 0)), 0);
    },

    unitPriceFor(unitObj, qty = 1, productId = null) {
      return resolveUnitPrice(unitObj, qty, this.activeCustomer, productId).price;
    },

    unitPricingMeta(unitObj, qty = 1, productId = null) {
      return resolveUnitPrice(unitObj, qty, this.activeCustomer, productId);
    },

    productPriceSummary(p) {
      if (!p || !Array.isArray(p.units) || p.units.length === 0) return '-';
      const unitPrices = p.units.map((u) => `${u.unit} ${formatRp(u.retail_price)}`).join(' · ');
      const wsRules = p.units
        .filter((u) => Number(u.wholesale_price || 0) > 0 && Number(u.wholesale_price) < Number(u.retail_price))
        .map((u) =>
          Number(u.wholesale_min_qty || 0) > 0
            ? `Grosir ≥${u.wholesale_min_qty} ${u.unit}: ${formatRp(u.wholesale_price)}`
            : `Langganan ${u.unit}: ${formatRp(u.wholesale_price)}`
        );
      return wsRules.length > 0 ? `${unitPrices} · ${wsRules[0]}` : unitPrices;
    },

    statusLabel(status) {
      const map = {
        PENDING: 'Antrean',
        WAITING_APPROVAL: 'Perlu Dicek Owner',
        UNPAID: 'Belum Bayar',
        PAID: 'Lunas',
        VOIDED: 'Batal',
      };
      return map[status] || status;
    },

    statusAccentColor(status) {
      const map = {
        PAID: 'var(--status-paid)',
        PENDING: 'var(--status-pending)',
        WAITING_APPROVAL: 'var(--status-verify)',
        UNPAID: 'var(--status-unpaid)',
        VOIDED: 'var(--status-void)',
      };
      return map[status] || 'var(--border-strong)';
    },

    // --- Cart & Quick-Type Actions ---
    customerComboLabel(c) {
      if (!c) return '';
      if (this.isDefaultCustomer(c)) return c.name;
      const badge = this.customerPricingBadge(c);
      return badge === 'Normal' ? c.name : `${c.name} · ${badge}`;
    },

    get filteredCustomerOptions() {
      const q = String(this.customerComboQuery || '').trim().toLowerCase();
      const match = (c) => !q
        || String(c.name || '').toLowerCase().includes(q)
        || phoneMatches(c.phone_wa, q);
      const list = this.customers
        .filter(match)
        .sort((a, b) =>
          String(a.name || '').localeCompare(String(b.name || ''), 'id', { sensitivity: 'base' })
        );
      return [...list.filter((c) => this.isDefaultCustomer(c)), ...list.filter((c) => !this.isDefaultCustomer(c))];
    },

    openCustomerCombo(which = 'desktop') {
      const isMobile = which === 'mobile';
      if (isMobile ? this.customerComboOpenMobile : this.customerComboOpen) return;
      this.customerComboQuery = '';
      if (isMobile) this.customerComboOpenMobile = true;
      else this.customerComboOpen = true;
    },

    closeCustomerCombo(which = 'both') {
      if (which !== 'mobile') this.customerComboOpen = false;
      if (which !== 'desktop') this.customerComboOpenMobile = false;
      this.customerComboQuery = this.customerComboLabel(this.activeCustomer);
    },

    selectCustomerFromCombo(customerId) {
      this.onCustomerSelect(customerId);
      this.closeCustomerCombo();
    },

    onCustomerSelect(customerId) {
      const found = this.customers.find((c) => String(c.id) === String(customerId));
      this.selectedCustomerId = found ? found.id : customerId;
      this.repriceCart();
      this.saveState();
    },

    repriceCart() {
      this.cart = this.cart.map((item) => {
        const prod = this.products.find((p) => p.id === item.product_id);
        const unitObj = prod?.units.find((u) => u.unit === item.unit);
        if (!unitObj) return item;
        const pricing = this.unitPricingMeta(unitObj, item.qty, prod.id);
        return {
          ...item,
          units: prod.units,
          unit_price: pricing.price,
          price_reason: pricing.reason,
        };
      });
    },

    submitSearch(e) {
      if (e && (e.isComposing || e.keyCode === 229)) return;
      const results = this.searchResults;
      if (results.length === 0) {
        this.searchShake = true;
        setTimeout(() => {
          this.searchShake = false;
        }, 260);
        return;
      }
      this.addMatchToCart(results[0]);
    },

    addMatchToCart(match) {
      const { product, selectedUnit, qty } = match;
      if (!product) return;
      if (
        this.store.enableAuditGate === true &&
        this.holdForQuickCheck(product, 'pos_quick_edit', () => {
          const fresh = this.products.find((p) => String(p.id) === String(product.id));
          if (fresh && !this.isUnaudited(fresh)) this.addMatchToCart({ product: fresh, selectedUnit, qty });
        })
      ) {
        return;
      }
      const hpp = Math.round(product.cost_price * selectedUnit.conversion);
      const existing = this.cart.find(
        (c) => c.product_id === product.id && c.unit === selectedUnit.unit
      );
      if (existing) {
        existing.qty = roundQty(existing.qty + qty);
        const pricing = this.unitPricingMeta(selectedUnit, existing.qty, product.id);
        existing.unit_price = pricing.price;
        existing.price_reason = pricing.reason;
        this.cart = [...this.cart];
      } else {
        const nextQty = roundQty(qty);
        const pricing = this.unitPricingMeta(selectedUnit, nextQty, product.id);
        const batches = this.sellableBatchesFor(product.id);
        this.cart = [
          ...this.cart,
          {
            product_id: product.id,
            selected_batch_code: batches[0]?.code || null,
            sku: product.sku,
            name: product.name,
            rack: product.rack,
            unit: selectedUnit.unit,
            conversion: selectedUnit.conversion,
            qty: nextQty,
            unit_price: pricing.price,
            price_reason: pricing.reason,
            unit_hpp: hpp,
            units: product.units,
          },
        ];
      }
      this.searchQuery = '';
      this.pushToast(`${qty} ${selectedUnit.unit} ${product.name} masuk keranjang.`);
      this.focusKasirSearchInput();
    },

    addProductDirect(product) {
      this.addMatchToCart({
        product,
        selectedUnit: pickBaseUnit(product),
        qty: 1,
      });
    },

    changeCartItemUnit(index, unitObj) {
      const item = this.cart[index];
      if (!item || !unitObj) return;
      const mergeIndex = this.cart.findIndex(
        (c, i) =>
          i !== index &&
          c.product_id === item.product_id &&
          c.unit === unitObj.unit
      );
      if (mergeIndex !== -1) {
        const target = this.cart[mergeIndex];
        target.qty = roundQty(target.qty + item.qty);
        this.cart = this.cart.filter((_, i) => i !== index);
        this.recomputeCartItemPrice(target);
        return;
      }
      item.unit = unitObj.unit;
      item.conversion = unitObj.conversion;
      this.recomputeCartItemPrice(item);
      this.cart = [...this.cart];
    },

    // Koreksi cepat item keranjang Kasir tanpa meninggalkan layar transaksi:
    // buka modal Cek Cepat Barang yang sama (HPP, harga jual, stok, rak, arsip).
    openCartItemQuickEdit(item) {
      if (!item) return;
      const prod = this.products.find((p) => String(p.id) === String(item.product_id));
      if (!prod) {
        this.pushToast('Barang tidak ditemukan di katalog.');
        return;
      }
      this.openQuickCheckDialog(prod, 'pos_cart_quick_edit');
    },

    sellableBatchesFor(productId) {
      const prod = this.products.find((p) => p.id === productId);
      if (!prod || !Array.isArray(prod.batches) || prod.batches.length === 0) return [];
      const today = new Date();
      today.setHours(0, 0, 0, 0);
      const todayMs = today.getTime();
      return sortBatchesFefo(prod.batches).filter((b) => {
        if (Number(b.remaining_qty || 0) <= 0) return false;
        if (!b.expiry_date) return true;
        const t = new Date(`${b.expiry_date}T00:00:00`).getTime();
        return Number.isNaN(t) || t >= todayMs;
      });
    },

    selectCartBatch(index, batchCode) {
      const item = this.cart[index];
      if (!item) return;
      item.selected_batch_code = batchCode;
      this.recomputeCartItemPrice(item);
      this.cart = [...this.cart];
    },

    recomputeCartItemPrice(item) {
      const prod = this.products.find((p) => p.id === item.product_id);
      const unitObj = prod?.units?.find((u) => u.unit === item.unit);
      if (!prod || !unitObj) return;
      const pricing = this.unitPricingMeta(unitObj, item.qty, prod.id);
      item.unit_price = pricing.price;
      item.price_reason = pricing.reason;
      item.unit_hpp = Math.round(Number(prod.cost_price || 0) * item.conversion);
    },

    // --- Owner: Customer & Custom Pricing Full Page (Sidebar/Drawer) ---
    openCustomersPage(customerId = null) {
      if (!this.can('can_edit_prices')) return;
      this.activeTab = 'pelanggan';
      this.customerListShowAll = false;
      this.mobileCustomerEditorOpen = Boolean(customerId);
      const editable = this.customers.filter((c) => !this.isDefaultCustomer(c));
      const target =
        editable.find((c) => String(c.id) === String(customerId)) ||
        editable.find((c) => String(c.id) === String(this.selectedEditCustomerId)) ||
        editable.find((c) => c.code === 'SPPG-DAPUR') ||
        editable[0] ||
        null;
      if (target) {
        this.selectEditCustomer(target.id);
      } else {
        this.selectedEditCustomerId = null;
      }
      this._syncNavHistory();
    },

    openCustomersDialog(customerId = null) {
      this.openCustomersPage(customerId);
    },

    get filteredEditableCustomers() {
      const q = String(this.customerSearchQuery || '').trim().toLowerCase();
      return this.customers
        .filter((c) => !this.isDefaultCustomer(c))
        .filter((c) => !q || String(c.name || '').toLowerCase().includes(q) || phoneMatches(c.phone_wa, q));
    },

    get visibleEditableCustomers() {
      if (String(this.customerSearchQuery || '').trim() || this.customerListShowAll) {
        return this.filteredEditableCustomers;
      }
      return this.filteredEditableCustomers.slice(0, 6);
    },

    selectEditCustomer(customerId) {
      const c = this.customers.find((x) => String(x.id) === String(customerId));
      if (!c) return;
      const firstProd = this.products[0];
      const pct = Number(c.price_markup_pct || 0);
      let mode = 'NORMAL';
      let pctVal = '10';
      if (pct > 0) {
        mode = 'MARKUP';
        pctVal = String(pct);
      } else if (pct < 0) {
        mode = 'DISCOUNT';
        pctVal = String(Math.abs(pct));
      } else if (c.default_tier === 'WHOLESALE') {
        mode = 'WHOLESALE';
      }
      this.selectedEditCustomerId = c.id;
      this.customerMassRuleOpen = mode !== 'NORMAL';
      this.customerPriceForm = {
        name: c.name || '',
        phone_wa: c.phone_wa || '',
        pricing_mode: mode,
        percent_value: pctVal,
        custom_prices: { ...c.custom_prices },
        add_product_id: firstProd ? String(firstProd.id) : '',
        add_unit: firstProd?.units?.[0]?.unit || '',
        add_price: '',
        error: '',
      };
    },

    get customerPriceSelectedProduct() {
      return this.products.find((p) => String(p.id) === String(this.customerPriceForm.add_product_id)) || null;
    },

    get filteredCustomerPriceProducts() {
      const q = String(this.customerProductSearchQuery || '').trim().toLowerCase();
      const base = this.activeProducts;
      const list = !q
        ? base
        : base.filter((p) => {
            const hay = `${p.name || ''} ${p.sku || ''} ${p.alias || ''} ${p.rack || ''}`.toLowerCase();
            return hay.includes(q);
          });
      return list.slice(0, 8);
    },

    selectCustomerPriceProduct(productId) {
      this.customerPriceForm.add_product_id = String(productId);
      this.onCustomerPriceProductChange();
      this.customerProductSearchQuery = '';
      this.customerProductDropdownOpen = false;
    },

    get customerPriceSelectedUnitObj() {
      const prod = this.customerPriceSelectedProduct;
      if (!prod || !Array.isArray(prod.units)) return null;
      return prod.units.find((u) => u.unit === this.customerPriceForm.add_unit) || prod.units[0] || null;
    },

    get customerPriceSignedPct() {
      const raw = Math.abs(Number(String(this.customerPriceForm.percent_value || '0').replace(/[^\d.,]/g, '').replace(',', '.')));
      const safe = Number.isFinite(raw) ? Math.round(raw) : 0;
      if (this.customerPriceForm.pricing_mode === 'MARKUP') return safe;
      if (this.customerPriceForm.pricing_mode === 'DISCOUNT') return -Math.min(99, safe);
      return 0;
    },

    get customerPriceReference() {
      const prod = this.customerPriceSelectedProduct;
      const unitObj = this.customerPriceSelectedUnitObj;
      if (!prod || !unitObj) {
        return { normalPrice: 0, hppPrice: 0, modePrice: 0, customInputPrice: 0, deltaFromNormal: 0, profit: 0, isBelowHpp: false };
      }
      const normalPrice = Math.max(0, Number(unitObj.retail_price || 0));
      const hppPrice = Math.round(Number(prod.cost_price || 0) * Number(unitObj.conversion || 1));
      const signedPct = this.customerPriceSignedPct;
      let modePrice = normalPrice;
      if (signedPct !== 0 && normalPrice > 0) {
        const raw = normalPrice * (1 + signedPct / 100);
        modePrice = normalPrice >= 1000 ? Math.round(raw / 100) * 100 : Math.round(raw);
      } else if (this.customerPriceForm.pricing_mode === 'WHOLESALE' && Number(unitObj.wholesale_price || 0) > 0) {
        modePrice = Number(unitObj.wholesale_price);
      }
      const customInputPrice = parseRupiahInput(this.customerPriceForm.add_price);
      const effective = customInputPrice > 0 ? customInputPrice : modePrice;
      return {
        normalPrice,
        hppPrice,
        modePrice,
        customInputPrice,
        deltaFromNormal: effective - normalPrice,
        profit: effective - hppPrice,
        isBelowHpp: customInputPrice > 0 && customInputPrice < hppPrice,
      };
    },

    onCustomerPriceProductChange() {
      const prod = this.customerPriceSelectedProduct;
      if (!prod) return;
      this.customerPriceForm.add_unit = prod.units?.[0]?.unit || prod.base_unit || 'PCS';
      this.customerPriceForm.add_price = '';
    },

    get customerCustomPriceEntries() {
      const map = this.customerPriceForm.custom_prices || {};
      return Object.entries(map)
        .map(([key, price]) => {
          const [pidStr, unit] = key.split(':');
          const prod = this.products.find((p) => String(p.id) === String(pidStr));
          const unitObj = prod?.units?.find((u) => u.unit === unit);
          const normalPrice = Number(unitObj?.retail_price || 0);
          const hppPrice = Math.round(Number(prod?.cost_price || 0) * Number(unitObj?.conversion || 1));
          const customPrice = Number(price || 0);
          return {
            key,
            productName: prod?.name || `Barang #${pidStr}`,
            unit: unit || 'PCS',
            normalPrice,
            hppPrice,
            customPrice,
            profit: customPrice - hppPrice,
          };
        })
        .filter((e) => e.customPrice > 0);
    },

    addCustomerCustomPriceEntry() {
      const pid = String(this.customerPriceForm.add_product_id || '').trim();
      const unit = String(this.customerPriceForm.add_unit || '').trim();
      const price = parseRupiahInput(this.customerPriceForm.add_price);
      this.customerPriceForm.error = '';
      if (!pid || !unit || price <= 0) {
        this.customerPriceForm.error = 'Isi angka harga khusus (> Rp 0) terlebih dulu sebelum klik Pasang Harga.';
        return;
      }
      this.customerPriceForm.custom_prices = {
        ...this.customerPriceForm.custom_prices,
        [`${pid}:${unit}`]: price,
      };
      this.customerPriceForm.add_price = '';
    },

    removeCustomerCustomPriceEntry(key) {
      const next = { ...this.customerPriceForm.custom_prices };
      delete next[key];
      this.customerPriceForm.custom_prices = next;
    },

    async saveCustomerCustomPricing() {
      if (this.role !== 'OWNER') return;
      const c = this.customers.find((x) => String(x.id) === String(this.selectedEditCustomerId));
      if (!c) return;
      const name = String(this.customerPriceForm.name || '').trim();
      if (!name) {
        this.customerPriceForm.error = 'Nama pelanggan wajib diisi.';
        return;
      }
      const pendingPid = String(this.customerPriceForm.add_product_id || '').trim();
      const pendingUnit = String(this.customerPriceForm.add_unit || '').trim();
      const pendingPrice = parseRupiahInput(this.customerPriceForm.add_price);
      if (pendingPid && pendingUnit && pendingPrice > 0) {
        this.customerPriceForm.custom_prices = {
          ...this.customerPriceForm.custom_prices,
          [`${pendingPid}:${pendingUnit}`]: pendingPrice,
        };
        this.customerPriceForm.add_price = '';
      }

      const mode = this.customerPriceForm.pricing_mode || 'NORMAL';
      const signedPct = this.customerPriceSignedPct;
      const cleanPhone = String(this.customerPriceForm.phone_wa || '').replace(/[^\d]/g, '');
      const defaultTier =
        mode === 'WHOLESALE'
          ? 'WHOLESALE'
          : signedPct !== 0 || Object.keys(this.customerPriceForm.custom_prices || {}).length > 0
            ? 'CUSTOM'
            : 'RETAIL';
      const customPrices = { ...this.customerPriceForm.custom_prices };

      if (this.dataSource === 'api' && this.apiAuthenticated) {
        try {
          const updated = await apiClient.updateCustomer(c.id, {
            name,
            phone_wa: cleanPhone,
            default_tier: defaultTier,
            type: c.type || 'B2B',
            price_markup_pct: signedPct,
            custom_prices: customPrices,
          });
          this.customers = this.customers.map((x) => (String(x.id) === String(updated.id) ? updated : x));
          this.repriceCart();
          this.pushToast(`Pengaturan harga "${updated.name}" disimpan ke server.`);
        } catch (err) {
          this.customerPriceForm.error = err.message || 'Gagal menyimpan pengaturan pelanggan.';
        }
        return;
      }

      c.name = name;
      c.phone_wa = cleanPhone;
      c.price_markup_pct = signedPct;
      c.default_tier = defaultTier;
      c.custom_prices = customPrices;

      this.customers = [...this.customers];
      this.repriceCart();
      this.saveState();
      this.pushToast(`Pengaturan harga "${c.name}" disimpan.`);
    },

    customerPricingBadge(c) {
      if (!c || this.isDefaultCustomer(c)) return 'Normal';
      const count = Object.keys(c.custom_prices || {}).length;
      const pct = Number(c.price_markup_pct || 0);
      const parts = [];
      if (pct > 0) parts.push(`Naik +${pct}%`);
      else if (pct < 0) parts.push(`Diskon ${pct}%`);
      if (count > 0) parts.push(`${count} barang`);
      if (parts.length > 0) return parts.join(' · ');
      return c.default_tier === 'WHOLESALE' ? 'Grosir' : 'Normal';
    },

    stepCartQty(index, delta) {
      const item = this.cart[index];
      if (!item) return;
      const next = roundQty(item.qty + delta);
      if (next <= 0) {
        this.cart = this.cart.filter((_, i) => i !== index);
      } else {
        item.qty = next;
        this.recomputeCartItemPrice(item);
        this.cart = [...this.cart];
      }
    },

    clearCart() {
      this.cart = [];
      this.queueLabel = '';
      this.editingOrderId = null;
      this._pendingIdemKey = '';
      this.saveState();
    },

    simulateBarcodeScan(code) {
      this.closeDialog('scanDialog');
      this.searchQuery = code;
      const results = this.searchResults;
      if (results.length > 0) {
        this.addMatchToCart(results[0]);
      }
    },

    // --- Quick Add Customer ---
    async saveQuickCustomer() {
      const name = this.quickCustomerForm.name.trim();
      if (!name) {
        this.pushToast('Nama pelanggan wajib diisi.');
        return;
      }
      const tier =
        this.role === 'OWNER' && this.quickCustomerForm.default_tier === 'WHOLESALE'
          ? 'WHOLESALE'
          : 'RETAIL';
      const cleanPhone = this.quickCustomerForm.phone_wa.replace(/[^0-9]/g, '');

      if (this.dataSource === 'api' && this.apiAuthenticated) {
        try {
          const created = await apiClient.createCustomer({
            name,
            phone_wa: cleanPhone,
            default_tier: tier,
            type: tier === 'WHOLESALE' ? 'WHOLESALE' : 'RETAIL',
          });
          this.customers = [...this.customers, created];
          this.onCustomerSelect(created.id);
          if (this.activeTab === 'pelanggan') {
            this.selectEditCustomer(created.id);
          }
          this.quickCustomerForm = { name: '', phone_wa: '', default_tier: 'RETAIL' };
          this.closeDialog('customerDialog');
          this.pushToast(`Pelanggan "${created.name}" tersimpan.`);
        } catch (err) {
          this.pushToast(err.message || 'Gagal menambah pelanggan.');
        }
        return;
      }

      const nextId = Math.max(0, ...this.customers.map((c) => Number(c.id) || 0)) + 1;
      const cust = {
        id: nextId,
        code: name.toUpperCase().replace(/[^A-Z0-9]+/g, '-').slice(0, 16),
        name,
        type: tier === 'WHOLESALE' ? 'WHOLESALE' : 'RETAIL',
        default_tier: tier,
        phone_wa: cleanPhone,
        price_markup_pct: 0,
        custom_prices: {},
      };
      this.customers = [...this.customers, cust];
      this.onCustomerSelect(cust.id);
      if (this.activeTab === 'pelanggan') {
        this.selectEditCustomer(cust.id);
      }
      this.quickCustomerForm = { name: '', phone_wa: '', default_tier: 'RETAIL' };
      this.closeDialog('customerDialog');
      this.pushToast(`Pelanggan "${cust.name}" tersimpan.`);
    },

    // --- Checkout: Pending, Cash, QRIS (Voice Notif direct + Cek Mutasi option), DP/Unpaid ---
    firstUnauditedInCart() {
      return this.cart.find((c) => {
        const prod = this.products.find((p) => String(p.id) === String(c.product_id));
        return this.isUnaudited(prod);
      });
    },

    gateCartOnUnaudited(source, onResolved) {
      if (this.store.enableAuditGate !== true && !this.canQuickCheck()) return false;
      const item = this.firstUnauditedInCart();
      if (!item) return false;
      const prod = this.products.find((p) => String(p.id) === String(item.product_id));
      if (!this.holdForQuickCheck(prod, source, onResolved)) return false;
      return true;
    },

    sendCartToQueue() {
      if (this.cart.length === 0) return;
      if (
        this.gateCartOnUnaudited('pos_quick_edit', () => {
          if (!this.firstUnauditedInCart()) this.sendCartToQueue();
        })
      ) {
        return;
      }
      this.withSubmitLock(async () => {
        if (this.dataSource === 'api') {
          try {
            const payload = this.buildApiOrderPayload({ save_as_pending: true });
            const prevId = this.editingOrderId;
            const res = await apiClient.createOrder(payload, this.nextOrderIdempotencyKey());
            const order = this.normalizeApiOrder(res?.order);
            this._pendingIdemKey = '';
            if (prevId != null) {
              try {
                await apiClient.voidOrder(prevId, { reason: 'Diperbarui ke antrean baru' });
              } catch {}
              this.editingOrderId = null;
            }
            this.upsertOrderRecord(order);
            this.closeTxDialog();
            this.clearCart();
            this.orderFilter = 'PENDING';
            this.activeTab = 'transaksi';
            this.pushToast(`Order ${order.order_number} disimpan ke Antrean.`);
          } catch (err) {
            this.pushToast(err.message || 'Gagal menyimpan antrean.');
          }
          return;
        }
        const order = this.persistOrderRecord({
          status: 'PENDING',
          payment_method: null,
          paid_total: 0,
        });
        this.closeTxDialog();
        this.clearCart();
        this.orderFilter = 'PENDING';
        this.activeTab = 'transaksi';
        this.pushToast(`Order ${order.order_number} disimpan ke Antrean.`);
      });
    },

    setPayMethod(method) {
      this.payMethod = method;
      this.checkoutError = '';
      if (method === 'QRIS') {
        this.refreshDynamicQris();
      }
    },

    switchShortCashToDp() {
      const paidNow = this.cashReceivedNum;
      this.payMethod = 'UNPAID';
      this.dpMethod = 'CASH';
      this.dpAmountInput = paidNow > 0 && paidNow < this.cartTotal ? formatRupiahValue(paidNow) : '';
      this.checkoutError = '';
    },

    refreshDynamicQris() {
      if (this.cartTotal <= 0) return;
      if (!this.canShowDynamicQris) {
        this.dynamicQrisPayload = '';
        this.qrisMeta = { merchantName: this.store?.name || 'MERCHANT QRIS', nmid: '' };
        return;
      }
      try {
        this.dynamicQrisPayload = generateDynamicQris(this.activeStaticQris, this.cartTotal);
        this.qrisMeta = extractQrisMeta(this.dynamicQrisPayload);
        this.$nextTick(() => {
          if (this.$refs.qrisCanvas) {
            renderQrToCanvas(this.$refs.qrisCanvas, this.dynamicQrisPayload, 180);
          }
          if (this.$refs.qrisCanvasDesktop) {
            renderQrToCanvas(this.$refs.qrisCanvasDesktop, this.dynamicQrisPayload, 200);
          }
        });
      } catch (err) {
        this.pushToast(err.message);
      }
    },

    submitCheckout(options = {}) {
      if (this.cart.length === 0) return;
      if (
        this.gateCartOnUnaudited(this.editingOrderId ? 'qr_order_quick_edit' : 'pos_quick_edit', () => {
          if (!this.firstUnauditedInCart()) this.submitCheckout(options);
        })
      ) {
        return;
      }
      this.checkoutError = '';
      const forceVerify = Boolean(options.forceVerify);

      if (this.payMethod === 'PENDING') {
        this.sendCartToQueue();
        return;
      }

      if (this.payMethod === 'QRIS' && !this.canShowDynamicQris) {
        this.checkoutError =
          'QRIS toko belum didaftarkan. Daftarkan QRIS di Pengaturan atau pilih metode Tunai / Belum Bayar.';
        return;
      }

      if (
        this.payMethod === 'CASH' &&
        this.role === 'STAFF' &&
        !this.staffCashExceedsLimit &&
        this.shift?.status !== 'OPEN'
      ) {
        this.checkoutError = 'Shift laci belum dibuka. Buka laci dulu di menu Laci Kas.';
        return;
      }

      if (this.payMethod === 'CASH' && this.cashReceivedNum < this.cartTotal) {
        this.checkoutError = `Uang tunai kurang ${this.formatRp(this.cashShortfall)}. Tambah uang atau ketuk "Catat sebagai DP" di atas.`;
        return;
      }

      const dpNow = this.payMethod === 'UNPAID' ? this.dpAmountNum : 0;
      if (this.payMethod === 'UNPAID') {
        // AUD-15: bon/DP tanpa identitas pelanggan = piutang tak tertagih.
        const cust = this.activeCustomer || {};
        const custName = String(cust.name || '').trim();
        const custPhone = String(cust.phone_wa || '').replace(/[^0-9]/g, '');
        const isDefaultCustomer = !custName || custName === 'Pembeli Umum' || String(cust.id) === '1';
        if (isDefaultCustomer || custPhone.length < 10) {
          this.checkoutError = isDefaultCustomer
            ? 'Bon/DP wajib atas nama pelanggan terdaftar. Pilih pelanggan lain (bukan Pembeli Umum) atau daftarkan pelanggan baru dulu.'
            : `Nomor WhatsApp ${custName} belum lengkap (min. 10 digit). Lengkapi dulu sebelum mencatat bon/DP.`;
          this.pushToast(this.checkoutError);
          return;
        }
        if (dpNow >= this.cartTotal) {
          this.checkoutError = 'Nominal DP sudah penuh/melebihi total. Pilih metode Tunai atau QRIS untuk Lunas.';
          return;
        }
        if (
          dpNow > 0 &&
          this.dpMethod === 'CASH' &&
          this.role === 'STAFF' &&
          this.shift?.status !== 'OPEN'
        ) {
          this.checkoutError = 'Shift laci belum dibuka untuk menerima DP tunai.';
          return;
        }
      }

      this.withSubmitLock(async () => {
        if (this.dataSource === 'api') {
          try {
            const payload = this.buildApiOrderPayload({ forceVerify });
            const res = this.editingOrderId
              ? await apiClient.confirmOrder(this.editingOrderId, payload)
              : await apiClient.createOrder(payload, this.nextOrderIdempotencyKey());
            const order = this.normalizeApiOrder(res?.order);
            this._pendingIdemKey = '';
            this.upsertOrderRecord(order);
            if (!res?.replayed && order.status !== 'PENDING') {
              this.applyOrderStockDelta(order, -1);
            }
            if (!res?.replayed && order.status !== 'WAITING_APPROVAL' && Number(order.paid_total || 0) > 0) {
              this.applyOrderShiftDelta(order.payment_method, Number(order.paid_total || 0));
              this.refreshApiShiftOnly();
            }
            this.closeTxDialog(true);
            this.clearCart();
            this.activeReceiptOrder = order;
            this.openDialog('receiptDialog');

            if (order.status === 'WAITING_APPROVAL') {
              this.pushToast('Disimpan ke Cek Owner · Barang ditahan sampai Owner konfirmasi.');
            } else if (order.status === 'UNPAID') {
              const paidNow = order.paid_total || 0;
              this.pushToast(
                paidNow > 0
                  ? `DP ${this.formatRp(paidNow)} tercatat · Sisa piutang ${this.formatRp(order.grand_total - paidNow)}.`
                  : `Piutang ${order.order_number} dicatat atas nama ${order.customer_name}.`
              );
            } else {
              this.pushToast(`Transaksi ${order.order_number} lunas.`);
            }
          } catch (err) {
            this.checkoutError = err.message || 'Gagal memproses transaksi.';
          }
          return;
        }

        let finalStatus = 'PAID';
        let paidTotal = this.cartTotal;
        let paymentMethod = this.payMethod;

        if (this.payMethod === 'UNPAID') {
          finalStatus = 'UNPAID';
          paidTotal = dpNow;
          paymentMethod = dpNow > 0 ? this.dpMethod : null;
        } else if (this.payMethod === 'QRIS') {
          // Default Voice Notif BRImerchant: directly PAID!
          // If QRIS trouble / Voice Notif silent -> forceVerify sets WAITING_APPROVAL ("Cek Mutasi")
          finalStatus = forceVerify ? 'WAITING_APPROVAL' : 'PAID';
          paidTotal = finalStatus === 'PAID' ? this.cartTotal : 0;
        } else if (this.payMethod === 'CASH' && this.staffCashExceedsLimit) {
          finalStatus = 'WAITING_APPROVAL';
          paidTotal = 0;
        }

        const cashReceived = this.payMethod === 'CASH' ? Math.round(this.cashReceivedNum) : 0;
        const changeAmount =
          this.payMethod === 'CASH' ? Math.max(0, Math.round(this.cashReceivedNum - this.cartTotal)) : 0;

        const order = this.persistOrderRecord({
          status: finalStatus,
          payment_method: paymentMethod,
          paid_total: paidTotal,
          cash_received: cashReceived,
          change_amount: changeAmount,
        });

        this.deductProductStocks(order);
        if (finalStatus === 'PAID' && this.payMethod === 'CASH' && this.shift?.status === 'OPEN') {
          this.shift.cash_in_sales = Math.round((this.shift.cash_in_sales || 0) + this.cartTotal);
          this.shift.expected_cash = Math.round(Number(this.shift.expected_cash) + this.cartTotal);
          this.shift = { ...this.shift };
        } else if (finalStatus === 'UNPAID' && dpNow > 0 && this.dpMethod === 'CASH' && this.shift?.status === 'OPEN') {
          this.shift.cash_in_sales = Math.round((this.shift.cash_in_sales || 0) + dpNow);
          this.shift.expected_cash = Math.round(Number(this.shift.expected_cash) + dpNow);
          this.shift = { ...this.shift };
        }

        this.closeTxDialog(true);
        this.clearCart();
        this.activeReceiptOrder = order;
        this.openDialog('receiptDialog');

        if (finalStatus === 'WAITING_APPROVAL') {
          this.pushToast('Disimpan ke Cek Owner · Barang ditahan sampai Owner konfirmasi.');
        } else if (finalStatus === 'UNPAID') {
          this.pushToast(
            dpNow > 0
              ? `DP ${this.formatRp(dpNow)} tercatat · Sisa piutang ${this.formatRp(order.grand_total - dpNow)}.`
              : `Piutang ${order.order_number} dicatat atas nama ${order.customer_name}.`
          );
        } else {
          this.pushToast(`Transaksi ${order.order_number} lunas.`);
        }
      });
    },

    persistOrderRecord({ status, payment_method, paid_total, cash_received = 0, change_amount = 0 }) {
      const cust = this.activeCustomer;
      const items = this.cart.map((c) => ({
        product_id: c.product_id,
        sku: c.sku,
        name: c.name,
        unit: c.unit,
        conversion: c.conversion,
        qty: c.qty,
        unit_price: c.unit_price,
        unit_hpp: c.unit_hpp,
        line_total: Math.round(c.qty * c.unit_price),
      }));

      const nowIso = new Date().toISOString();
      if (this.editingOrderId) {
        const idx = this.orders.findIndex((o) => o.id === this.editingOrderId);
        if (idx !== -1) {
          const updated = {
            ...this.orders[idx],
            customer_id: cust.id,
            customer_name: cust.name,
            queue_label: this.queueLabel.trim(),
            status,
            price_tier: 'AUTO',
            payment_method,
            grand_total: this.cartTotal,
            paid_total,
            cash_received,
            change_amount,
            total_hpp: this.cartTotalHpp,
            ordered_at: nowIso,
            items,
          };
          this.orders.splice(idx, 1, updated);
          this.orders = [...this.orders];
          return updated;
        }
      }

      const nextNum = this.orders.length + 101;
      const newOrder = {
        id: Date.now(),
        order_number: `SRB-DEMO-${String(nextNum).padStart(4, '0')}`,
        customer_id: cust.id,
        customer_name: cust.name,
        queue_label: this.queueLabel.trim(),
        status,
        channel: 'POS',
        price_tier: 'AUTO',
        payment_method,
        grand_total: this.cartTotal,
        paid_total,
        cash_received,
        change_amount,
        total_hpp: this.cartTotalHpp,
        created_by: this.apiUser?.full_name || (this.role === 'OWNER' ? 'Owner' : 'Kasir'),
        ordered_at: nowIso,
        void_reason: '',
        voided_by: '',
        voided_at: null,
        items,
      };
      this.orders = [newOrder, ...this.orders];
      return newOrder;
    },

    deductProductStocks(orderOrItems) {
      const isOrderObj = !Array.isArray(orderOrItems) && orderOrItems && Array.isArray(orderOrItems.items);
      const items = isOrderObj ? orderOrItems.items : orderOrItems || [];
      let recalculatedOrderHpp = 0;

      for (const it of items) {
        const prod = this.products.find((p) => p.id === it.product_id);
        if (!prod) {
          recalculatedOrderHpp += Math.round(Number(it.qty || 0) * Number(it.unit_hpp || 0));
          continue;
        }
        const unitObj = prod.units.find((u) => u.unit === it.unit);
        const conv = unitObj ? unitObj.conversion : it.conversion || 1;
        const baseQty = roundQty(it.qty * conv);
        const res = deductFromBatchesFefo(prod, baseQty, new Date(), it.selected_batch_code || null);
        it.batch_allocations = res.allocations;
        it.line_hpp = res.totalHpp;
        it.unit_hpp = Math.round(res.totalHpp / Math.max(0.0001, Number(it.qty || 1)));
        recalculatedOrderHpp += res.totalHpp;

        if (res.depletedWithCostChange) {
          const { oldCost, newCost } = res.depletedWithCostChange;
          const remainingAlerts = this.priceAlerts.filter((a) => a.product_id !== prod.id);
          this.priceAlerts = [
            {
              id: `pa-${Date.now()}-${prod.id}`,
              product_id: prod.id,
              product_name: prod.name,
              old_cost: oldCost,
              new_cost: newCost,
              created_at: new Date().toISOString(),
            },
            ...remainingAlerts,
          ];
        }
      }

      if (isOrderObj) {
        orderOrItems.total_hpp = Math.round(recalculatedOrderHpp);
        this.orders = [...this.orders];
      }
      this.products = [...this.products];
    },

    restoreProductStocks(items) {
      for (const it of items) {
        const prod = this.products.find((p) => p.id === it.product_id);
        if (!prod) continue;
        const unitObj = prod.units.find((u) => u.unit === it.unit);
        const conv = unitObj ? unitObj.conversion : it.conversion || 1;
        const baseQty = roundQty(it.qty * conv);
        restoreToBatches(prod, it.batch_allocations, baseQty);
      }
      this.products = [...this.products];
    },

    // --- Order Detail Modal & Actions ---
    selectOrder(order) {
      if (!order) return;
      this.activeOrderDetail = order;
      if (typeof window === 'undefined' || window.innerWidth < 1024) {
        this.openDialog('orderDetailDialog');
      }
    },

    openOrderDetail(order) {
      if (!order) return;
      this.activeOrderDetail = order;
      this.openDialog('orderDetailDialog');
    },

    loadPendingToCheckout(order) {
      this.closeDialog('orderDetailDialog');
      this.editingOrderId = order.id;
      this.selectedCustomerId =
        order.customer_id ||
        this.customers.find((c) => this.isDefaultCustomer(c))?.id ||
        this.selectedCustomerId;
      this.queueLabel = order.queue_label || '';
      this.cart = order.items.map((it) => {
        const prod = this.products.find((p) => String(p.id) === String(it.product_id));
        const unitObj = prod?.units.find((u) => u.unit === it.unit);
        const pricing = unitObj
          ? this.unitPricingMeta(unitObj, it.qty, it.product_id)
          : { price: it.unit_price, reason: '' };
        return {
          product_id: it.product_id,
          sku: it.sku,
          name: it.name,
          rack: prod?.rack || '-',
          unit: it.unit,
          conversion: unitObj?.conversion || 1,
          qty: it.qty,
          unit_price: pricing.price,
          price_reason: pricing.reason,
          unit_hpp: it.unit_hpp || 0,
          units: prod?.units || [{ unit: it.unit, conversion: 1, retail_price: it.unit_price, wholesale_min_qty: null, wholesale_price: null }],
        };
      });
      this.txStep = 1;
      if (window.innerWidth >= 1024) {
        this.activeTab = 'kasir';
        this.focusKasirSearchInput();
      } else {
        this.openDialog('txDialog');
        this.focusKasirSearchInput();
      }
      this.pushToast(`Antrean ${order.order_number} dibuka — cek fisik lalu Lanjut Bayar.`);
    },

    approveOrder(order) {
      if (this.role !== 'OWNER' || !order) return;
      this.withSubmitLock(async () => {
        if (this.dataSource === 'api') {
          try {
            const prevStatus = order.status;
            const prevPaid = Number(order.paid_total || 0);
            const res = await apiClient.approveOrder(order.id);
            const updated = this.normalizeApiOrder(res?.order);
            this.upsertOrderRecord(updated);
            const paidDelta =
              prevStatus !== 'PAID' && updated.status === 'PAID'
                ? Math.max(0, Number(updated.paid_total || 0) - prevPaid)
                : 0;
            if (paidDelta > 0) {
              this.applyOrderShiftDelta(updated.payment_method, paidDelta);
              this.refreshApiShiftOnly();
            }
            if (this.activeOrderDetail && String(this.activeOrderDetail.id) === String(updated.id)) {
              this.activeOrderDetail = updated;
            }
            this.closeDialog('orderDetailDialog');
            this.pushToast(`${updated.order_number} dikonfirmasi LUNAS.`);
          } catch (err) {
            this.pushToast(err.message || 'Gagal menyetujui transaksi.');
          }
          return;
        }
        order.status = 'PAID';
        order.paid_total = order.grand_total;
        if (order.payment_method === 'CASH' && this.shift?.status === 'OPEN') {
          this.shift.cash_in_sales = Math.round((this.shift.cash_in_sales || 0) + order.grand_total);
          this.shift.expected_cash = Math.round(Number(this.shift.expected_cash) + order.grand_total);
          this.shift = { ...this.shift };
        }
        this.orders = [...this.orders];
        if (this.activeOrderDetail && String(this.activeOrderDetail.id) === String(order.id)) {
          this.activeOrderDetail = order;
        }
        this.closeDialog('orderDetailDialog');
        this.pushToast(`${order.order_number} dikonfirmasi LUNAS.`);
      });
    },

    openInstallmentDialog(order) {
      this.closeDialog('orderDetailDialog');
      this.closeDialog('reportDialog');
      this.installmentTargetOrder = order;
      this.installmentAmount = formatRupiahValue(order.grand_total - order.paid_total);
      this.installmentMethod = 'CASH';
      this.installmentError = '';
      this.openDialog('installmentDialog');
    },

    submitInstallment() {
      const order = this.installmentTargetOrder;
      if (!order) return;
      this.installmentError = '';
      const amt = parseRupiahInput(this.installmentAmount);
      const remaining = order.grand_total - order.paid_total;
      if (amt <= 0 || amt > remaining) {
        this.installmentError = `Nominal harus di antara Rp 1 s/d ${this.formatRp(remaining)}.`;
        return;
      }
      if (
        this.installmentMethod === 'CASH' &&
        this.role === 'STAFF' &&
        this.shift?.status !== 'OPEN'
      ) {
        this.installmentError = 'Shift laci belum dibuka untuk menerima cicilan tunai.';
        return;
      }

      this.withSubmitLock(async () => {
        if (this.dataSource === 'api') {
          try {
            const prevPaid = Number(order.paid_total || 0);
            const res = await apiClient.addInstallment(order.id, {
              amount: amt,
              payment_method: this.installmentMethod,
            });
            const updated = this.normalizeApiOrder(res?.order);
            this.upsertOrderRecord(updated);
            const paidDelta = Math.max(0, Number(updated.paid_total || 0) - prevPaid) || amt;
            this.applyOrderShiftDelta(this.installmentMethod || updated.payment_method, paidDelta);
            if (this.activeOrderDetail && String(this.activeOrderDetail.id) === String(updated.id)) {
              this.activeOrderDetail = updated;
            }
            this.closeDialog('installmentDialog');
            this.pushToast(
              updated.status === 'PAID'
                ? `Piutang ${updated.order_number} resmi LUNAS.`
                : `Cicilan ${this.formatRp(amt)} tercatat.`
            );
            const isMgmt = this.role === 'OWNER' || this.role === 'MANAGER';
            if (isMgmt && this.activeTab === 'laporan') {
              this.refreshApiLightState();
            } else {
              this.refreshApiShiftOnly();
            }
          } catch (err) {
            this.installmentError = err.message || 'Gagal mencatat cicilan.';
          }
          return;
        }
        order.paid_total += amt;
        if (this.installmentMethod === 'CASH' && this.shift?.status === 'OPEN') {
          this.shift.cash_in_sales = Math.round((this.shift.cash_in_sales || 0) + amt);
          this.shift.expected_cash = Math.round(Number(this.shift.expected_cash) + amt);
          this.shift = { ...this.shift };
        }
        if (order.paid_total >= order.grand_total) {
          order.status = 'PAID';
          this.pushToast(`Piutang ${order.order_number} resmi LUNAS.`);
        } else {
          this.pushToast(`Cicilan ${this.formatRp(amt)} tercatat.`);
        }
        this.orders = [...this.orders];
        if (this.activeOrderDetail && String(this.activeOrderDetail.id) === String(order.id)) {
          this.activeOrderDetail = order;
        }
        this.closeDialog('installmentDialog');
      });
    },

    openVoidDialog(order) {
      this.closeDialog('orderDetailDialog');
      this.voidTargetOrder = order;
      this.voidReason = '';
      this.voidShake = false;
      this.openDialog('voidDialog');
    },

    submitVoid() {
      const reason = this.voidReason.trim();
      if (reason.length < 10) {
        this.voidShake = true;
        setTimeout(() => {
          this.voidShake = false;
        }, 260);
        return;
      }

      const order = this.voidTargetOrder;
      if (!order || order.status === 'VOIDED') return;

      this.withSubmitLock(async () => {
        if (this.dataSource === 'api') {
          try {
            const prevStatus = order.status;
            const prevPaid = Number(order.paid_total || 0);
            const prevMethod = order.payment_method;
            const prevItems = Array.isArray(order.items) ? order.items : [];
            const res = await apiClient.voidOrder(order.id, { reason });
            const voided = this.normalizeApiOrder(res?.order);
            this.upsertOrderRecord(voided);
            if (['PAID', 'UNPAID', 'WAITING_APPROVAL'].includes(prevStatus)) {
              const itemsToRestore =
                Array.isArray(voided.items) && voided.items.length > 0 ? voided.items : prevItems;
              this.applyOrderStockDelta({ items: itemsToRestore }, 1);
            }
            if (['PAID', 'UNPAID'].includes(prevStatus) && prevPaid > 0) {
              this.applyOrderShiftDelta(prevMethod, -prevPaid);
              this.refreshApiShiftOnly();
            }
            if (this.activeOrderDetail && String(this.activeOrderDetail.id) === String(voided.id)) {
              this.activeOrderDetail = voided;
            }
            this.closeDialog('voidDialog');
            this.pushToast('Transaksi dibatalkan · Stok & kas diperbarui.');
          } catch (err) {
            this.pushToast(err.message || 'Gagal membatalkan transaksi.');
          }
          return;
        }
        const prevStatus = order.status;
        order.status = 'VOIDED';
        order.void_reason = reason;
        order.voided_by = this.apiUser?.full_name || (this.role === 'OWNER' ? 'Owner' : 'Kasir');
        order.voided_at = new Date().toISOString();

        if (['PAID', 'UNPAID', 'WAITING_APPROVAL'].includes(prevStatus)) {
          this.restoreProductStocks(order.items);
        }
        if (
          (prevStatus === 'PAID' || prevStatus === 'UNPAID') &&
          order.payment_method === 'CASH' &&
          order.paid_total > 0 &&
          this.shift?.status === 'OPEN'
        ) {
          this.shift.cash_in_sales = Math.max(0, Math.round((this.shift.cash_in_sales || 0) - order.paid_total));
          this.shift.expected_cash = Math.max(0, Math.round(Number(this.shift.expected_cash) - order.paid_total));
          this.shift = { ...this.shift };
        }

        this.orders = [...this.orders];
        if (this.activeOrderDetail && String(this.activeOrderDetail.id) === String(order.id)) {
          this.activeOrderDetail = order;
        }
        this.closeDialog('voidDialog');
        this.pushToast('Nota dibatalkan.');
      });
    },

    // --- Receipt & Print ---
    openReceiptForOrder(order) {
      this.closeDialog('orderDetailDialog');
      this.activeReceiptOrder = order;
      this.openDialog('receiptDialog');
    },

    buildWhatsAppText(order) {
      if (!order) return '';
      const lines = [
        `*${this.store.name}*`,
        this.store.address,
        `Telp: ${this.store.phone}`,
        '--------------------------------',
        `No: ${order.order_number}`,
        `Tgl: ${new Date(order.ordered_at).toLocaleString('id-ID')}`,
        `Pelanggan: ${order.customer_name}`,
        `Status: *${this.statusLabel(order.status).toUpperCase()}*`,
        '--------------------------------',
      ];
      for (const it of order.items) {
        lines.push(`${it.name}`);
        lines.push(`  ${it.qty} ${it.unit} x ${this.formatRp(it.unit_price)} = ${this.formatRp(it.line_total)}`);
      }
      lines.push('--------------------------------');
      lines.push(`*TOTAL: ${this.formatRp(order.grand_total)}*`);
      if (order.status === 'UNPAID') {
        lines.push(`Dibayar: ${this.formatRp(order.paid_total)}`);
        lines.push(`*Sisa Tagihan: ${this.formatRp(order.grand_total - order.paid_total)}*`);
      } else if (Number(order.cash_received || 0) > 0) {
        const change = Number.isFinite(Number(order.change_amount))
          ? Number(order.change_amount)
          : Math.max(0, Number(order.cash_received) - Number(order.grand_total || 0));
        lines.push(`Tunai: ${this.formatRp(order.cash_received)}`);
        lines.push(`*Kembalian: ${this.formatRp(change)}*`);
      }
      lines.push('');
      lines.push('Terima kasih sudah berbelanja.');
      return lines.join('\n');
    },

    buildReceiptPreviewText(order) {
      return this.buildWhatsAppText(order).replace(/\*/g, '');
    },

    buildWhatsAppUrl(order) {
      const cust = this.customers.find((c) => c.id === order?.customer_id);
      const phone = cust?.phone_wa || '';
      const text = encodeURIComponent(this.buildWhatsAppText(order));
      return phone ? `https://wa.me/${phone}?text=${text}` : `https://wa.me/?text=${text}`;
    },

    toggleDirectThermalPrint() {
      this.directThermalPrint = !this.directThermalPrint;
      this.pushToast(
        this.directThermalPrint
          ? 'Cetak langsung Bluetooth ESC/POS aktif.'
          : 'Cetak dialihkan ke dialog print browser.'
      );
    },

    getCostInputUnits(form) {
      if (!form) return [];
      const base = String(form.base_unit || 'PCS').trim().toUpperCase();
      const rawUnits = Array.isArray(form.units) ? form.units : [];
      const seen = new Set();
      const out = [];
      for (const u of rawUnits) {
        const name = String(u?.unit || u?.unit_name || '').trim().toUpperCase();
        const conv = Number(u?.conversion ?? u?.conversion_qty ?? 1);
        if (!name || !Number.isFinite(conv) || conv <= 0 || seen.has(name)) continue;
        seen.add(name);
        out.push({ unit: name, conversion: conv, retail_price: Number(u?.retail_price ?? 0) });
      }
      if (!seen.has(base)) {
        out.unshift({ unit: base, conversion: 1, retail_price: 0 });
      }
      return out;
    },

    getCostInputConversion(form) {
      if (!form) return 1;
      const selected = String(form.cost_input_unit || form.base_unit || 'PCS').trim().toUpperCase();
      const match = this.getCostInputUnits(form).find((u) => u.unit === selected);
      return match && match.conversion > 0 ? match.conversion : 1;
    },

    onCostRawInput(form, event) {
      if (!form) return;
      this.formatMoneyInput(form, 'cost_input_raw', event);
      const raw = parseRupiahInput(form.cost_input_raw);
      const conv = this.getCostInputConversion(form);
      const baseCost = conv > 1 ? Math.round(raw / conv) : raw;
      form.cost_price = formatRupiahValue(baseCost);
    },

    onChangeCostInputUnit(form, nextUnit) {
      if (!form) return;
      const target = String(nextUnit || form.base_unit || 'PCS').trim().toUpperCase();
      form.cost_input_unit = target;
      const baseCost = parseRupiahInput(form.cost_price);
      const conv = this.getCostInputConversion(form);
      form.cost_input_raw = baseCost > 0 ? formatRupiahValue(Math.round(baseCost * conv)) : '';
    },

    getSuspiciousCostSuggestion(form) {
      if (!form) return null;
      const base = String(form.base_unit || 'PCS').trim().toUpperCase();
      const selected = String(form.cost_input_unit || base).trim().toUpperCase();
      if (selected !== base) return null;
      const baseCost = parseRupiahInput(form.cost_price);
      if (!(baseCost > 0)) return null;

      const units = this.getCostInputUnits(form);
      const baseUnitObj = units.find((u) => u.unit === base);
      const baseRetail = Number(baseUnitObj?.retail_price || 0) || parseRupiahInput(form.retail_price);
      if (!(baseRetail > 0) || baseCost <= baseRetail) return null;

      const candidate = units.find((u) => u.conversion > 1 && Math.round(baseCost / u.conversion) < baseRetail);
      if (!candidate) return null;
      return {
        unitName: candidate.unit,
        conversion: candidate.conversion,
        suggestedBaseCost: Math.round(baseCost / candidate.conversion),
      };
    },

    applySuspiciousCostFix(form) {
      const sug = this.getSuspiciousCostSuggestion(form);
      if (!sug || !form) return;
      const rawVal = parseRupiahInput(form.cost_price);
      form.cost_input_unit = sug.unitName;
      form.cost_input_raw = formatRupiahValue(rawVal);
      form.cost_price = formatRupiahValue(sug.suggestedBaseCost);
    },

    async checkThermalPrinterStatus() {
      if (typeof window === 'undefined' || window.location.protocol === 'file:') {
        this.thermalPrinterStatus = {
          checked: true,
          bridgeOnline: false,
          ready: false,
          code: 'FILE_PROTOCOL',
          device: '/dev/rfcomm0',
          message: 'Mode file lokal (cetak lewat dialog browser).',
          hint: '',
        };
        return;
      }
      const ctrl = new AbortController();
      const timer = setTimeout(() => ctrl.abort(), 2500);
      try {
        const res = await fetch('/api/print/status', { signal: ctrl.signal, cache: 'no-store' });
        if (!res.ok) {
          this.thermalPrinterStatus = {
            checked: true,
            bridgeOnline: false,
            ready: false,
            code: 'NO_BRIDGE',
            device: '/dev/rfcomm0',
            message: 'Server statis biasa (fallback dialog print browser).',
            hint: 'Aplikasi jembatan printer belum aktif di komputer kasir',
          };
          return;
        }
        const data = await res.json();
        this.thermalPrinterStatus = {
          checked: true,
          bridgeOnline: true,
          ready: Boolean(data.ready),
          code: data.code || '',
          device: data.device || '/dev/rfcomm0',
          message: data.message || '',
          hint: data.hint || '',
        };
      } catch {
        this.thermalPrinterStatus = {
          checked: true,
          bridgeOnline: false,
          ready: false,
          code: 'OFFLINE',
          device: '/dev/rfcomm0',
          message: 'Bridge printer lokal tidak aktif (pakai dialog print browser).',
          hint: 'Aplikasi jembatan printer belum aktif di komputer kasir',
        };
      } finally {
        clearTimeout(timer);
      }
    },

    async sendThermalPrintPayload(payload, { allowBrowserFallback = true } = {}) {
      if (this.isPrintingThermal) return false;
      this.isPrintingThermal = true;
      const ctrl = new AbortController();
      const timer = setTimeout(() => ctrl.abort(), 8000);

      try {
        const res = await fetch('/api/print/thermal', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify(payload),
          signal: ctrl.signal,
        });

        if (res.status === 404 || res.status === 405 || res.status === 501) {
          if (allowBrowserFallback) {
            window.print();
            return true;
          }
          this.pushToast('Aplikasi jembatan printer belum aktif di komputer kasir');
          return false;
        }

        const data = await res.json().catch(() => ({}));
        if (res.ok && data.ok) {
          this.pushToast(data.message || 'Struk tercetak di printer 58mm.');
          return true;
        }

        await this.checkThermalPrinterStatus();
        const detail = data.hint ? `${data.message} (${data.hint})` : data.message || 'Gagal mencetak ke printer 58mm.';
        this.pushToast(detail);
        return false;
      } catch (err) {
        if (err?.name === 'AbortError') {
          this.pushToast('Printer 58mm tidak merespons (timeout 8 detik). Cek daya & koneksi Bluetooth.');
          return false;
        }
        if (allowBrowserFallback) {
          window.print();
          return true;
        }
        this.pushToast('Bridge printer lokal tidak terjangkau.');
        return false;
      } finally {
        clearTimeout(timer);
        this.isPrintingThermal = false;
      }
    },

    get printerColumns() {
      return Number(this.printerPaperMm) === 58 ? 32 : 48;
    },

    get printerModeHint() {
      if (this.printerMode === 'bluetooth') {
        return this.printerCaps?.hasWebBluetooth
          ? 'Cetak langsung via Bluetooth BLE (Chrome HP & Laptop, mis. RPP02N) tanpa aplikasi tambahan.'
          : 'Web Bluetooth tidak tersedia di browser ini. Pindah ke RawBT (Android) atau Browser.';
      }
      if (this.printerMode === 'serial') {
        return 'Laptop Windows/Linux: kirim langsung ke port Bluetooth (SPP/COM) yang sudah di-pair di OS.';
      }
      if (this.printerMode === 'rawbt') {
        return 'HP Android: kirim langsung ke aplikasi RawBT (cocok untuk RPP02 Bluetooth Classic).';
      }
      return 'Cetak lewat dialog Print browser / driver printer OS.';
    },

    setPrinterMode(mode) {
      const valid = new Set(['bluetooth', 'serial', 'rawbt', 'browser']);
      this.printerMode = valid.has(mode) ? mode : 'browser';
      this.directThermalPrint = this.printerMode !== 'browser';
      this.printerNotice = '';
      savePrinterPrefs(typeof localStorage !== 'undefined' ? localStorage : null, {
        mode: this.printerMode,
        paperMm: this.printerPaperMm,
      });
      const labels = {
        bluetooth: 'Mode cetak diatur ke Bluetooth Langsung (BLE).',
        serial: 'Mode cetak diatur ke Bluetooth Serial / COM (Laptop).',
        rawbt: 'Mode cetak diatur ke RawBT (HP Android).',
        browser: 'Mode cetak diatur ke Dialog Print Browser.',
      };
      this.pushToast(labels[this.printerMode]);
    },

    setPrinterPaperMm(mm) {
      this.printerPaperMm = Number(mm) === 80 ? 80 : 58;
      savePrinterPrefs(typeof localStorage !== 'undefined' ? localStorage : null, {
        mode: this.printerMode,
        paperMm: this.printerPaperMm,
      });
      this.pushToast(
        this.printerPaperMm === 80
          ? 'Lebar kertas printer diatur ke 80mm (48 kolom).'
          : 'Lebar kertas printer diatur ke 58mm (32 kolom).'
      );
    },

    async connectPrinter(preferredMode = this.printerMode) {
      if (this.isConnectingPrinter) return false;
      const targetMode = preferredMode === 'serial' ? 'serial' : 'bluetooth';
      this.isConnectingPrinter = true;
      this.printerNotice = '';
      try {
        if (this._printerHandle) {
          await this._printerHandle.disconnect?.();
          this._printerHandle = null;
          this.connectedPrinterName = '';
          this.connectedPrinterType = '';
        }
        const handle =
          targetMode === 'serial'
            ? await connectSerialPrinter()
            : await connectBluetoothBlePrinter();

        if (handle.type === 'ble' && handle.device?.addEventListener) {
          handle.device.addEventListener(
            'gattserverdisconnected',
            () => {
              if (this._printerHandle?.device === handle.device) {
                this._printerHandle = null;
                this.connectedPrinterName = '';
                this.connectedPrinterType = '';
                this.printerNotice =
                  'Koneksi Bluetooth printer terputus. Klik Hubungkan untuk menyambung ulang.';
              }
            },
            { once: true }
          );
        } else if (handle.type === 'serial' && handle.port?.addEventListener) {
          handle.port.addEventListener(
            'disconnect',
            () => {
              if (this._printerHandle?.port === handle.port) {
                this._printerHandle = null;
                this.connectedPrinterName = '';
                this.connectedPrinterType = '';
                this.printerNotice = 'Port serial/Bluetooth printer terputus.';
              }
            },
            { once: true }
          );
        }

        this._printerHandle = handle;
        this.connectedPrinterName = handle.name || 'Printer Thermal';
        this.connectedPrinterType = handle.type;
        this.pushToast(`Terhubung ke ${this.connectedPrinterName}`);
        return true;
      } catch (err) {
        const msg = formatPrinterError(err, targetMode, this.printerCaps);
        this.printerNotice = msg;
        this.pushToast(msg);
        return false;
      } finally {
        this.isConnectingPrinter = false;
      }
    },

    async disconnectPrinter() {
      if (this.isConnectingPrinter) return;
      try {
        await this._printerHandle?.disconnect?.();
      } finally {
        this._printerHandle = null;
        this.connectedPrinterName = '';
        this.connectedPrinterType = '';
        this.printerNotice = '';
        this.pushToast('Koneksi printer diputus.');
      }
    },

    async _printViaActiveMode({ order = null, test = false } = {}) {
      if (this.isPrintingThermal) return false;
      this.isPrintingThermal = true;
      try {
        if (this.printerMode === 'bluetooth' || this.printerMode === 'serial') {
          const expectedType = this.printerMode === 'serial' ? 'serial' : 'ble';
          const stillConnected =
            this._printerHandle &&
            this._printerHandle.type === expectedType &&
            this._printerHandle.isConnected?.();
          if (!stillConnected) {
            const connected = await this.connectPrinter(this.printerMode);
            if (!connected) return false;
          }
          const bytes = buildEscPosBytes({
            store: this.store,
            order,
            columns: this.printerColumns,
            test,
          });
          let timer;
          try {
            await Promise.race([
              this._printerHandle.write(bytes),
              new Promise((_, reject) => {
                timer = setTimeout(
                  () =>
                    reject(
                      new Error(
                        'Printer tidak merespons (timeout 10 detik). Cek daya & koneksi Bluetooth.'
                      )
                    ),
                  10000
                );
              }),
            ]);
            this.printerNotice = '';
            this.pushToast(
              test
                ? `Tes print ${this.printerPaperMm}mm terkirim.`
                : `Struk ${this.printerPaperMm}mm tercetak.`
            );
            return true;
          } catch (err) {
            const msg = formatPrinterError(err, this.printerMode, this.printerCaps);
            this.printerNotice = msg;
            this.pushToast(msg);
            return false;
          } finally {
            clearTimeout(timer);
          }
        }

        if (this.printerMode === 'rawbt') {
          const b64 = buildEscPosReceiptBase64({
            store: this.store,
            order,
            columns: this.printerColumns,
            test,
          });
          if (typeof window !== 'undefined') {
            window.location.href = buildRawBtUrl(b64);
          }
          this.printerNotice =
            'Pastikan aplikasi RawBT sudah terpasang di HP dan terhubung ke printer RPP02.';
          this.pushToast(test ? 'Tes print dikirim ke RawBT...' : 'Mengirim struk ke RawBT...');
          return true;
        }

        if (test && !order) {
          this.browserPrintTestMode = true;
          if (typeof window !== 'undefined') {
            await Promise.resolve();
            await new Promise((resolve) =>
              typeof requestAnimationFrame === 'function'
                ? requestAnimationFrame(() => resolve())
                : setTimeout(resolve, 0)
            );
            let cleaned = false;
            const cleanup = () => {
              if (cleaned) return;
              cleaned = true;
              this.browserPrintTestMode = false;
              window.removeEventListener?.('afterprint', cleanup);
            };
            window.addEventListener?.('afterprint', cleanup, { once: true });
            window.print?.();
            setTimeout(cleanup, 1500);
          } else {
            this.browserPrintTestMode = false;
          }
          return true;
        }

        if (typeof window !== 'undefined') window.print?.();
        return true;
      } finally {
        this.isPrintingThermal = false;
      }
    },

    async printThermal() {
      return this._printViaActiveMode({
        order: this.activeReceiptOrder || null,
        test: !this.activeReceiptOrder,
      });
    },

    async testPrintThermal() {
      return this._printViaActiveMode({
        order: null,
        test: true,
      });
    },

    // --- Product Row Popup / Desktop Inline Detail & Shared Dynamic Multi-Unit Helpers ---
    selectProduct(product) {
      if (!product) return;
      if (typeof window !== 'undefined' && window.innerWidth >= 1024) {
        this.activeProductDetail = this.activeProductDetail?.id === product.id ? null : product;
        return;
      }
      this.openProductPopup(product);
    },

    openProductPopup(product) {
      if (!product) return;
      if (this.role === 'OWNER') {
        this.openEditProductDialog(product);
      } else {
        this.activeProductDetail = product;
        this.openDialog('productDetailDialog');
      }
    },

    addUnitRowTo(form) {
      if (!form || !Array.isArray(form.units)) return;
      const isFirst = form.units.length === 0;
      form.units.push({
        unit: '',
        conversion: isFirst ? '1' : '',
        is_base: isFirst,
        _retail_auto: !isFirst,
        barcode: null,
        retail_price: '',
        wholesale_min_qty: '',
        wholesale_price: '',
        grosir_open: false,
      });
    },

    removeUnitRowFrom(form, idx) {
      if (!form || !Array.isArray(form.units) || form.units.length <= 1) return;
      const wasBase = Boolean(form.units[idx]?.is_base);
      form.units.splice(idx, 1);
      if (wasBase && form.units.length > 0) {
        setBaseUnitRow(form, 0);
      }
    },

    setBaseUnitRow(form, idx) {
      setBaseUnitRow(form, idx);
    },

    computeBaseUnitSwitchMeta(form) {
      return computeBaseUnitSwitchMeta(form);
    },

    // --- Product Photo (WebP Client-Side Compression) & Batch Row Helpers ---
    async handleProductPhotoChange(event, form) {
      const file = event?.target?.files?.[0];
      if (!file || !form) return;
      form.photo_compressing = true;
      form.error = '';
      try {
        const res = await compressImageToWebp(file, 320, 0.78);
        form.photo_url = res.dataUrl;
        this.pushToast('Foto bukti tersimpan');
      } catch (err) {
        form.error = err?.message || 'Gagal memproses foto produk.';
      } finally {
        form.photo_compressing = false;
        if (event?.target) event.target.value = '';
      }
    },

    removeProductPhoto(form) {
      if (!form) return;
      form.photo_url = '';
    },

    addBatchRowTo(form) {
      if (!form) return;
      if (!Array.isArray(form.batches)) form.batches = [];
      form.batches.push({
        code: '',
        expiry_date: '',
        remaining_qty: '0',
        unit_cost: String(form.cost_price || '0'),
        notes: '',
        received_at: new Date().toISOString(),
        saved: false,
        purchase_id: '',
        supplier_name: '',
        purchase_date: '',
        receipt_photo_url: '',
        has_sales: false,
      });
    },

    removeBatchRowFrom(form, idx) {
      if (!form || !Array.isArray(form.batches) || form.batches.length <= 1) return;
      form.batches.splice(idx, 1);
    },

    mapProductBatchesToForm(batches, fallbackCost = 0) {
      return sortBatchesFefo(batches || []).map((b) => ({
        code: b.code || '',
        expiry_date: b.expiry_date || '',
        remaining_qty: String(b.remaining_qty ?? 0),
        unit_cost: formatRupiahValue(b.unit_cost ?? fallbackCost ?? 0),
        sell_price: b.sell_price ? formatRupiahValue(b.sell_price) : '',
        notes: b.notes || '',
        received_at: b.received_at || new Date().toISOString(),
        saved: true,
        purchase_id: b.purchase_id || '',
        supplier_name: b.supplier_name || '',
        purchase_date: b.purchase_date || '',
        receipt_photo_url: b.receipt_photo_url || '',
        has_sales: Boolean(b.has_sales),
      }));
    },

    formBatchesTotalStock(form) {
      if (!form || !Array.isArray(form.batches)) return 0;
      return roundQty(
        form.batches.reduce(
          (s, b) => s + Math.max(0, roundQty(String(b.remaining_qty || '0').replace(',', '.'))),
          0
        )
      );
    },

    batchQtyValue(batch) {
      return roundQty(String(batch?.remaining_qty ?? '0').replace(',', '.'));
    },

    isStoredBatch(batch) {
      return batch?.saved === true;
    },

    isBatchDeletable(batch) {
      if (!this.isStoredBatch(batch) || batch.purchase_id || batch.has_sales) return false;
      const qty = this.batchQtyValue(batch);
      return Number.isFinite(qty) && qty <= 0.0001;
    },

    batchDisplayCode(batch) {
      const code = String(batch?.code || '').trim();
      if (!code) return 'Batch baru';
      return code.startsWith('INIT-IPOS') ? 'Stok awal' : code;
    },

    receiptLinkURL(batch) {
      const url = String(batch?.receipt_photo_url || '').trim();
      if (url.startsWith('/media/') || url.startsWith('http://') || url.startsWith('https://')) {
        return url;
      }
      return '';
    },

    batchSourceLine(batch) {
      const supplier = String(batch?.supplier_name || '').trim();
      const date = batch?.purchase_date ? formatShortDate(batch.purchase_date) : '';
      if (supplier && date) return `${supplier} · ${date}`;
      if (supplier) return supplier;
      if (date) return `Kulakan ${date}`;
      return this.isStoredBatch(batch) ? 'Tanpa faktur' : '';
    },

    batchReceivedDate(batch) {
      const raw = String(batch?.received_at || batch?.purchase_date || '').trim();
      return raw ? formatShortDate(raw) : '—';
    },

    editBatchKey(row) {
      const code = String(row?.b?.code || '').trim();
      return code ? code : `draft-${row?.idx ?? 0}`;
    },

    isEditBatchExpanded(row) {
      if (!this.isStoredBatch(row?.b)) return true;
      return this.expandedEditBatchKey === this.editBatchKey(row);
    },

    toggleEditBatchRow(row) {
      if (!this.isStoredBatch(row?.b)) return;
      const key = this.editBatchKey(row);
      this.expandedEditBatchKey = this.expandedEditBatchKey === key ? null : key;
    },

    editBatchRows() {
      return (this.editProductForm?.batches || []).map((b, idx) => ({ b, idx }));
    },

    editBatchOpenRows() {
      return this.editBatchRows().filter(({ b }) => {
        if (!this.isStoredBatch(b)) return true;
        const qty = this.batchQtyValue(b);
        return !Number.isFinite(qty) || qty > 0.0001;
      });
    },

    editBatchDoneRows() {
      return this.editBatchRows().filter(({ b }) => {
        if (!this.isStoredBatch(b)) return false;
        const qty = this.batchQtyValue(b);
        return Number.isFinite(qty) && qty <= 0.0001;
      });
    },

    editProductStockText() {
      const f = this.editProductForm;
      if (!f) return '';
      const stock = Array.isArray(f.batches) && f.batches.length > 0 ? this.formBatchesTotalStock(f) : f.stock;
      return `${stock ?? 0} ${f.base_unit || 'PCS'}`;
    },

    editProductSubtitle() {
      const f = this.editProductForm;
      if (!f) return '';
      const alias = String(f.alias || '').trim();
      const sku = String(f.sku || '').trim();
      const name = String(f.name || '').trim().toLowerCase();
      let label = alias;
      if (!label && sku && !name.includes(sku.toLowerCase())) {
        label = sku;
      }
      return this.formatProductMetaLine(label, f.rack, this.editProductStockText());
    },

    requestBatchDelete(idx) {
      const f = this.editProductForm;
      const batch = f?.batches?.[idx];
      if (!batch) return;
      if (!this.isStoredBatch(batch)) {
        this.removeBatchRowFrom(f, idx);
        return;
      }
      if (!this.isBatchDeletable(batch)) return;
      this.editBatchDeleteForm = { index: idx, code: batch.code, reason: '', error: '' };
      this.openDialog('batchDeleteDialog');
    },

    confirmBatchDelete() {
      const form = this.editBatchDeleteForm;
      const reason = String(form?.reason || '').trim();
      if (!reason) {
        this.editBatchDeleteForm.error = 'Alasan penghapusan wajib diisi.';
        return;
      }
      const f = this.editProductForm;
      if (!f || !Array.isArray(f.batches)) return;
      const idx = Number(form.index);
      if (!Number.isInteger(idx) || idx < 0 || idx >= f.batches.length) return;
      f.change_reason = this.mergeChangeReason(f.change_reason, reason);
      f.batches.splice(idx, 1);
      this.closeDialog('batchDeleteDialog');
    },

    mergeChangeReason(current, next) {
      const a = String(current || '').trim();
      const b = String(next || '').trim();
      if (!a) return b;
      if (!b || a === b) return a;
      if (a.split('; ').includes(b)) return a;
      return `${a}; ${b}`;
    },

    openBatchAdjustReasonDialog() {
      this.batchAdjustReasonForm = { reason: '', error: '' };
      this.openDialog('batchAdjustReasonDialog');
    },

    confirmBatchAdjustReason() {
      const reason = String(this.batchAdjustReasonForm?.reason || '').trim();
      if (!reason) {
        this.batchAdjustReasonForm.error = 'Alasan perubahan wajib diisi.';
        return;
      }
      this.editProductForm.change_reason = this.mergeChangeReason(this.editProductForm.change_reason, reason);
      this.closeDialog('batchAdjustReasonDialog');
      this.submitEditProduct();
    },

    unitConversionValue(unit) {
      return roundQty(String(unit?.conversion ?? '1').replace(',', '.'));
    },

    unitRoleLabel(unit) {
      return this.unitConversionValue(unit) === 1 ? 'Satuan Utama' : 'Satuan Tambahan';
    },

    unitAutoPrice(unit, form = this.editProductForm) {
      const units = form?.units || [];
      const base =
        units.find((u) => u.is_base === true) ||
        units.find((u) => this.unitConversionValue(u) === 1) ||
        units[0];
      const baseRetail = base ? parseRupiahInput(base.retail_price) : 0;
      const conv = this.unitConversionValue(unit);
      if (!Number.isFinite(conv) || conv <= 0) return 0;
      return Math.round(baseRetail * conv);
    },

    syncDerivedUnitPrices(form = this.editProductForm) {
      if (!form || !Array.isArray(form.units)) return;
      for (const u of form.units) {
        if (!u.is_base && u._retail_auto) {
          const auto = this.unitAutoPrice(u, form);
          u.retail_price = auto > 0 ? formatRupiahValue(auto) : '';
        }
      }
    },

    onUnitRetailInput(form, unit, event) {
      this.formatMoneyInput(unit, 'retail_price', event);
      if (!unit.is_base) {
        unit._retail_auto = false;
      } else {
        this.syncDerivedUnitPrices(form);
      }
    },

    onUnitRetailBlur(form, unit) {
      if (!unit.is_base && parseRupiahInput(unit.retail_price) <= 0) {
        unit._retail_auto = true;
        const auto = this.unitAutoPrice(unit, form);
        unit.retail_price = auto > 0 ? formatRupiahValue(auto) : '';
      }
    },

    wholesaleTotalPreview(unit) {
      return wholesaleTotalPreview(unit);
    },

    toggleUnitGrosir(unit, form = this.editProductForm) {
      if (!unit) return;
      const willOpen = !unit.grosir_open;
      unit.grosir_open = willOpen;
      if (willOpen) {
        if (parseRupiahInput(unit.wholesale_price) <= 0) {
          const effectiveRetail = parseRupiahInput(unit.retail_price) || this.unitAutoPrice(unit, form);
          if (effectiveRetail > 0) {
            unit.wholesale_price = formatRupiahValue(effectiveRetail);
          }
        }
      } else {
        const min = Number(String(unit.wholesale_min_qty ?? '').trim().replace(',', '.'));
        if (!Number.isFinite(min) || min <= 0) {
          unit.wholesale_price = '';
        }
      }
    },

    unitGrosirSummary(unit) {
      const min = String(unit?.wholesale_min_qty || '').trim();
      const price = parseRupiahInput(unit?.wholesale_price);
      if (price > 0) {
        return min ? `Grosir ≥${min}: ${formatRp(price)}` : `Harga langganan: ${formatRp(price)}`;
      }
      return '';
    },

    // --- Owner: Add New Product ---
    openAddProductDialog() {
      if (this.role !== 'OWNER') return;
      this.addProductForm = {
        name: '',
        alias: '',
        rack: 'RAK A1',
        cost_price: '',
        stock: '10',
        min_stock: '5',
        track_expiry: false,
        photo_url: '',
        photo_compressing: false,
        batches: [],
        units: [
          {
            unit: 'PAK',
            conversion: '1',
            barcode: null,
            retail_price: '',
            wholesale_min_qty: '',
            wholesale_price: '',
          },
        ],
        error: '',
      };
      this.openDialog('addProductDialog');
    },

    async submitAddProduct() {
      if (this.role !== 'OWNER') return;
      const f = this.addProductForm;
      f.error = '';

      const name = f.name.trim();
      const cost = parseRupiahInput(f.cost_price);
      const stockNum = parseStockInput(f.stock);
      const minStockNum = parseStockInput(f.min_stock);

      if (!name) {
        f.error = 'Nama barang wajib diisi.';
        return;
      }

      if (Number.isNaN(stockNum) || Number.isNaN(minStockNum)) {
        f.error = 'Stok & batas minimum harus angka valid (mis. 10 atau 1,5).';
        return;
      }
      let stock = Math.max(0, roundQty(stockNum));
      const minStock = Math.max(0, roundQty(minStockNum));

      const parsedUnits = parseAndValidateUnits(f.units);
      if (parsedUnits.error) {
        f.error = parsedUnits.error;
        return;
      }

      let batches = [];
      if (Array.isArray(f.batches) && f.batches.length > 0) {
        const parsedBatches = parseAndValidateBatches(f.batches, cost, false);
        if (parsedBatches.error) {
          f.error = parsedBatches.error;
          return;
        }
        batches = parsedBatches.batches;
        stock = parsedBatches.totalStock;
      }
      const trackExpiry = batches.length > 0;

      if (this.dataSource === 'api' && this.apiAuthenticated) {
        try {
          const photoUrl = await apiClient.uploadDataUrlMedia(f.photo_url, 'product.webp');
          const created = await apiClient.createProduct({
            alias: f.alias.trim(),
            name,
            rack: (f.rack || 'RAK A1').trim().toUpperCase(),
            cost_price: cost,
            stock,
            min_stock: minStock,
            track_expiry: trackExpiry,
            photo_url: photoUrl,
            is_active: true,
            units: parsedUnits.units,
            batches,
          });
          this.products = [created, ...this.products];
          this.closeDialog('addProductDialog');
          this.pushToast(`Barang "${created.name}" berhasil ditambahkan.`);
        } catch (err) {
          f.error = err.message || 'Gagal menyimpan barang baru.';
        }
        return;
      }

      const nextId = Math.max(0, ...this.products.map((p) => Number(p.id) || 0)) + 1;
      const skuBase = name
        .toUpperCase()
        .replace(/[^A-Z0-9]+/g, '-')
        .replace(/^-|-$/g, '')
        .slice(0, 12);

      const newProd = {
        id: nextId,
        sku: `${skuBase || 'BRG'}-${nextId}`,
        alias: f.alias.trim(),
        name,
        rack: (f.rack || 'RAK A1').trim().toUpperCase(),
        base_unit: parsedUnits.baseUnit,
        stock,
        min_stock: minStock,
        cost_price: cost,
        track_expiry: trackExpiry,
        photo_url: f.photo_url || '',
        is_active: true,
        batches,
        units: parsedUnits.units,
      };

      this.products = [newProd, ...this.products];
      this.closeDialog('addProductDialog');
      this.pushToast(`Barang "${newProd.name}" berhasil ditambahkan.`);
    },

    // --- Owner: Complete Edit Product (Editable units, expiry batches, photo) ---
    openEditProductDialog(product) {
      if (this.role !== 'OWNER' || !product) return;
      if (
        this.holdForQuickCheck(product, 'product_edit_quick_edit', () => {
          const fresh = this.products.find((p) => String(p.id) === String(product.id));
          if (fresh && !this.isUnaudited(fresh)) this.openEditProductDialog(fresh);
        })
      ) {
        return;
      }
      this.loadProductFieldChanges(product);
      this.editProductTab = 'info';
      this.editSaveMenuOpen = false;
      this.expandedEditBatchKey = null;
      this.editBatchDeleteForm = { index: -1, code: '', reason: '', error: '' };
      this.batchAdjustReasonForm = { reason: '', error: '' };
      this.editProductForm = {
        id: product.id,
        sku: product.sku,
        name: product.name,
        alias: product.alias || '',
        rack: product.rack || 'RAK A1',
        stock: product.stock,
        orig_stock: Number(product.stock ?? 0),
        orig_cost_price: Number(product.cost_price ?? 0),
        base_unit: product.base_unit,
        orig_base_unit: String(product.base_unit || '').trim().toUpperCase(),
        cost_price: formatRupiahValue(product.cost_price ?? 0),
        cost_input_unit: String(product.base_unit || 'PCS').trim().toUpperCase(),
        cost_input_raw: formatRupiahValue(product.cost_price ?? 0),
        min_stock: String(product.min_stock ?? 0),
        is_active: product.is_active !== false,
        track_expiry: Boolean(product.track_expiry),
        photo_url: product.photo_url || '',
        photo_compressing: false,
        change_reason: '',
        batches: this.mapProductBatchesToForm(product.batches || [], product.cost_price),
        units: product.units.map((u, idx) => {
          const origConv = Number(u.conversion ?? 1);
          const isBase = String(u.unit || '').trim().toUpperCase() === String(product.base_unit || '').trim().toUpperCase() || (idx === 0 && origConv === 1);
          const baseSrc = product.units.find((x) => String(x.unit || '').trim().toUpperCase() === String(product.base_unit || '').trim().toUpperCase()) || product.units[0];
          const baseRetailNum = Number(baseSrc?.retail_price ?? 0);
          const uRetailNum = Number(u.retail_price ?? 0);
          const isAuto = !isBase && (uRetailNum <= 0 || uRetailNum === Math.round(baseRetailNum * origConv));
          return {
            unit: u.unit,
            conversion: String(u.conversion ?? 1),
            _orig_conversion: Number.isFinite(origConv) && origConv > 0 ? origConv : 1,
            is_base: isBase,
            _retail_auto: isAuto,
            barcode: u.barcode || null,
            retail_price: formatRupiahValue(u.retail_price ?? ''),
            wholesale_min_qty: u.wholesale_min_qty ? String(u.wholesale_min_qty) : '',
            wholesale_price: u.wholesale_price ? formatRupiahValue(u.wholesale_price) : '',
            grosir_open: Boolean(u.wholesale_min_qty || u.wholesale_price),
          };
        }),
        error: '',
      };
      this.openDialog('editProductDialog');
    },

    validateEditProductDraft(f, prod) {
      const name = f.name.trim();
      const rack = (f.rack || 'RAK A1').trim().toUpperCase();
      const cost = parseRupiahInput(f.cost_price);
      const minStockNum = parseStockInput(f.min_stock);
      if (!name) {
        f.error = 'Nama barang wajib diisi.';
        return null;
      }
      if (Number.isNaN(minStockNum)) {
        f.error = 'Batas minimum harus angka valid (mis. 5 atau 1,5).';
        return null;
      }
      const minStock = Math.max(0, roundQty(minStockNum));
      const unitRows = f.units.map((u) =>
        this.unitConversionValue(u) > 1 ? { ...u, retail_price: '' } : u
      );
      const parsedUnits = parseAndValidateUnits(unitRows);
      if (parsedUnits.error) {
        f.error = parsedUnits.error;
        return null;
      }

      const hasBatches = Array.isArray(f.batches) && f.batches.length > 0;
      const hadBatches = Array.isArray(prod.batches) && prod.batches.length > 0;
      let nextBatches = Array.isArray(prod.batches) ? prod.batches : [];
      let nextStock = prod.stock;
      let nextTrackExpiry = Boolean(prod.track_expiry);
      if (hasBatches) {
        const parsedBatches = parseAndValidateBatches(f.batches, cost, false);
        if (parsedBatches.error) {
          f.error = parsedBatches.error;
          return null;
        }
        nextBatches = parsedBatches.batches;
        nextStock = parsedBatches.totalStock;
        nextTrackExpiry = true;
      } else if (hadBatches || nextTrackExpiry) {
        nextBatches = [];
        nextStock = 0;
        nextTrackExpiry = true;
      }
      return { name, rack, cost, minStock, parsedUnits, nextBatches, nextStock, nextTrackExpiry };
    },

    batchGuardState(nextBatches, fallbackCost, prod) {
      const original = Array.isArray(prod?.batches) ? prod.batches : [];
      const nextByCode = new Map((nextBatches || []).map((b) => [String(b.code || ''), b]));
      let needsReason = false;
      for (const orig of original) {
        const code = String(orig.code || '');
        if (!code) continue;
        const next = nextByCode.get(code);
        if (!next) {
          if (Number(orig.remaining_qty || 0) > 0.0001) {
            return {
              blocked: true,
              needsReason: false,
              message: `Batch ${code} masih bersisa. Kurangi lewat Rusak / Retur atau Stok Opname.`,
            };
          }
          if (orig.purchase_id || orig.has_sales) {
            return {
              blocked: true,
              needsReason: false,
              message: `Batch ${code} terhubung faktur atau pernah terjual, jadi tidak bisa dihapus.`,
            };
          }
          needsReason = true;
          continue;
        }
        if (Number(orig.remaining_qty || 0) - Number(next.remaining_qty || 0) > 0.0001) {
          needsReason = true;
        }
        const oldCost = Number(orig.unit_cost || 0);
        const newCost = Number(next.unit_cost || 0) || Number(fallbackCost || 0);
        if (oldCost > 0.0001 && Math.abs(oldCost - newCost) > 0.0001) {
          needsReason = true;
        }
      }
      return { blocked: false, needsReason, message: '' };
    },

    async submitEditProduct() {
      if (this.role !== 'OWNER') return;
      const f = this.editProductForm;
      const prod = this.products.find((p) => String(p.id) === String(f.id));
      if (!prod) return;
      f.error = '';

      const draft = this.validateEditProductDraft(f, prod);
      if (!draft) return;
      const baseMeta = computeBaseUnitSwitchMeta(f);
      if (!baseMeta.converted) {
        const guard = this.batchGuardState(draft.nextBatches, draft.cost, prod);
        if (guard.blocked) {
          f.error = guard.message;
          return;
        }
        if (guard.needsReason && !String(f.change_reason || '').trim()) {
          this.openBatchAdjustReasonDialog();
          return;
        }
      }

      this.withSubmitLock(async () => {
        if (this.dataSource === 'api' && this.apiAuthenticated) {
          try {
            const photoUrl = await apiClient.uploadDataUrlMedia(f.photo_url, 'product.webp');
            const payload = {
              alias: f.alias.trim(),
              name: draft.name,
              rack: draft.rack,
              base_unit: baseMeta.newBaseUnit || draft.parsedUnits.baseUnit,
              cost_price: draft.cost,
              min_stock: draft.minStock,
              track_expiry: draft.nextTrackExpiry,
              photo_url: photoUrl,
              is_active: f.is_active,
              units: draft.parsedUnits.units,
              batches: baseMeta.converted ? [] : draft.nextBatches,
              change_reason: String(f.change_reason || '').trim(),
            };
            if (baseMeta.converted) {
              payload.base_unit_conversion_factor = baseMeta.factor;
            }
            const updated = await apiClient.updateProduct(prod.id, payload);
            this.products = this.products.map((x) => (String(x.id) === String(updated.id) ? updated : x));
            if (this.activeProductDetail && String(this.activeProductDetail.id) === String(updated.id)) {
              this.activeProductDetail = updated;
            }
            this.dismissPriceAlert(prod.id);
            this.repriceCart();
            this.closeDialog('editProductDialog');
            this.pushToast(`Barang "${updated.name}" diperbarui.`);
          } catch (err) {
            f.error = err.message || 'Gagal memperbarui barang.';
          }
          return;
        }

        prod.batches = draft.nextBatches;
        prod.stock = draft.nextStock;
        prod.name = draft.name;
        prod.alias = f.alias.trim();
        prod.rack = draft.rack;
        prod.cost_price = draft.cost;
        prod.min_stock = draft.minStock;
        prod.is_active = f.is_active;
        prod.track_expiry = draft.nextTrackExpiry;
        prod.photo_url = f.photo_url || '';
        prod.base_unit = draft.parsedUnits.baseUnit;
        prod.units = draft.parsedUnits.units;
        prod.is_audited = true;

        this.dismissPriceAlert(prod.id);
        this.products = [...this.products];
        this.repriceCart();
        this.saveState();
        this.closeDialog('editProductDialog');
        this.pushToast(`Barang "${prod.name}" diperbarui.`);
      });
    },

    // --- Stock-In (Owner Only, with Multi-Unit Auto-Conversion!) ---
    openStockInDialog(product = null) {
      if (this.role !== 'OWNER') return;
      const target = product || this.products[0];
      if (!target) return;
      if (
        this.holdForQuickCheck(target, 'stock_in_quick_edit', () => {
          const fresh = this.products.find((p) => String(p.id) === String(target.id));
          if (fresh && !this.isUnaudited(fresh)) this.openStockInDialog(fresh);
        })
      ) {
        return;
      }
      const baseUnit = pickBaseUnit(target);
      const defaultUnit = baseUnit?.unit || target?.base_unit || 'PCS';
      const defaultConv = baseUnit?.conversion || 1;
      this.stockInProductOpen = false;
      this.stockInForm = {
        product_id: target.id,
        unit_name: defaultUnit,
        new_unit_conversion: '',
        qty: '1',
        unit_buy_price: formatRupiahValue(Math.round((target.cost_price || 0) * defaultConv)),
        sell_price: '',
        expiry_date: '',
        notes: '',
        error: '',
      };
      this.openDialog('stockInDialog');
    },

    get stockInSelectedProduct() {
      return this.products.find((p) => String(p.id) === String(this.stockInForm.product_id)) || null;
    },

    get stockInProductLabel() {
      const prod = this.stockInSelectedProduct;
      return prod ? `${prod.name} (${prod.rack})` : '';
    },

    get filteredStockInProducts() {
      const q = String(this.stockInProductQuery || '').trim().toLowerCase();
      const list = q
        ? this.activeProducts.filter((p) => `${p.name || ''} ${p.alias || ''} ${p.rack || ''}`.toLowerCase().includes(q))
        : this.activeProducts;
      // Batasi 20 baris agar tidak me-render ribuan node sekaligus.
      return list.slice(0, 20);
    },

    openStockInProductCombo() {
      if (this.stockInProductOpen) return;
      this.stockInProductQuery = '';
      this.stockInProductOpen = true;
    },

    closeStockInProductCombo() {
      this.stockInProductOpen = false;
      this.stockInProductQuery = this.stockInProductLabel;
    },

    selectStockInProduct(productId) {
      this.stockInForm.product_id = productId;
      this.onStockInProductChange();
      this.closeStockInProductCombo();
    },

    get stockInIsNewUnit() {
      const prod = this.stockInSelectedProduct;
      const name = String(this.stockInForm?.unit_name || '').trim().toUpperCase();
      if (!prod || !name) return false;
      const existing = Array.isArray(prod.units) ? prod.units : [];
      return !existing.some((u) => String(u?.unit || '').trim().toUpperCase() === name);
    },

    get stockInSelectedUnit() {
      const prod = this.stockInSelectedProduct;
      if (!prod || !Array.isArray(prod.units) || prod.units.length === 0) return null;
      const name = String(this.stockInForm.unit_name || '').trim().toUpperCase();
      return prod.units.find((u) => String(u?.unit || '').trim().toUpperCase() === name) || pickBaseUnit(prod);
    },

    get stockInConversionPreview() {
      const prod = this.stockInSelectedProduct;
      const isNew = this.stockInIsNewUnit;
      const unitObj = isNew ? null : this.stockInSelectedUnit;
      const parsedQty = parseDecimalInput(this.stockInForm.qty);
      const qty = Number.isFinite(parsedQty) ? roundQty(parsedQty) : 0;
      const buyPrice = parseRupiahInput(this.stockInForm.unit_buy_price);
      const newConvRaw = isNew ? parseDecimalInput(this.stockInForm.new_unit_conversion) : NaN;
      const conv = isNew
        ? (Number.isFinite(newConvRaw) && newConvRaw > 0 ? roundQty(newConvRaw) : 1)
        : (unitObj ? Number(unitObj.conversion || 1) : 1);
      const res = computeStockInConversion(qty, buyPrice, conv);
      const typedName = String(this.stockInForm.unit_name || '').trim().toUpperCase();
      return {
        ...res,
        conversion: conv,
        unitName: (isNew ? typedName : unitObj?.unit) || prod?.base_unit || 'PCS',
        baseUnit: prod?.base_unit || 'PCS',
      };
    },

    onStockInProductChange() {
      const prod = this.stockInSelectedProduct;
      if (!prod) return;
      const firstUnit = pickBaseUnit(prod);
      this.stockInForm.unit_name = firstUnit ? firstUnit.unit : prod.base_unit;
      const conv = firstUnit ? Number(firstUnit.conversion || 1) : 1;
      this.stockInForm.unit_buy_price = formatRupiahValue((prod.cost_price || 0) * conv);
      this.stockInForm.sell_price = '';
      this.stockInForm.expiry_date = '';
      this.stockInForm.notes = '';
      this.stockInForm.error = '';
    },

    onStockInUnitChange() {
      const prod = this.stockInSelectedProduct;
      const unitObj = this.stockInSelectedUnit;
      if (!prod || !unitObj) return;
      this.stockInForm.unit_buy_price = formatRupiahValue(
        (prod.cost_price || 0) * Number(unitObj.conversion || 1)
      );
    },

    submitStockIn() {
      const prod = this.stockInSelectedProduct;
      const parsedQty = parseDecimalInput(this.stockInForm.qty);
      const qtyInput = Number.isFinite(parsedQty) ? roundQty(parsedQty) : NaN;
      this.stockInForm.error = '';
      if (!prod) {
        this.stockInForm.error = 'Pilih barang yang akan distok.';
        return;
      }
      if (!Number.isFinite(qtyInput) || qtyInput <= 0) {
        this.stockInForm.error = 'Jumlah masuk harus angka valid dan lebih dari 0.';
        return;
      }
      if (prod.track_expiry && !/^\d{4}-\d{2}-\d{2}$/.test(String(this.stockInForm.expiry_date || ''))) {
        this.stockInForm.error = 'Barang berkadaluarsa wajib diisi tanggal EXP-nya.';
        return;
      }
      const typedUnitName = String(this.stockInForm.unit_name || '').trim().toUpperCase();
      const isNewUnit = this.stockInIsNewUnit;
      let newUnitObj = null;
      if (isNewUnit) {
        const parsedConv = parseDecimalInput(this.stockInForm.new_unit_conversion);
        if (!Number.isFinite(parsedConv) || parsedConv <= 0) {
          this.stockInForm.error = `Isi konversi untuk satuan baru ${typedUnitName} harus lebih dari 0.`;
          return;
        }
        const conv = roundQty(parsedConv);
        const baseObj = pickBaseUnit(prod);
        const baseRetail = Number(baseObj?.retail_price || 0);
        newUnitObj = {
          unit: typedUnitName,
          conversion: conv,
          retail_price: Math.round(baseRetail * conv),
          wholesale_min_qty: 0,
          wholesale_price: 0,
        };
      }
      const preview = this.stockInConversionPreview;
      const unitNameToSend = isNewUnit ? typedUnitName : this.stockInForm.unit_name;
      if (this.dataSource === 'api' && this.apiAuthenticated) {
        this.withSubmitLock(async () => {
          try {
            if (newUnitObj) {
              const nextUnits = [...(Array.isArray(prod.units) ? prod.units : []), newUnitObj];
              await apiClient.updateProduct(prod.id, {
                alias: prod.alias || '',
                name: prod.name,
                rack: prod.rack,
                cost_price: Number(prod.cost_price || 0),
                min_stock: Number(prod.min_stock || 0),
                track_expiry: Boolean(prod.track_expiry),
                photo_url: prod.photo_url || '',
                is_active: prod.is_active !== false,
                units: nextUnits,
                batches: prod.batches || [],
              });
            }
            const updated = await apiClient.stockInProduct(prod.id, {
              unit_name: unitNameToSend,
              qty: qtyInput,
              unit_buy_price: parseRupiahInput(this.stockInForm.unit_buy_price),
              sell_price: parseRupiahInput(this.stockInForm.sell_price),
              expiry_date: String(this.stockInForm.expiry_date || ''),
              notes: String(this.stockInForm.notes || ''),
            });
            this.products = this.products.map((x) => (String(x.id) === String(updated.id) ? updated : x));
            if (this.activeProductDetail && String(this.activeProductDetail.id) === String(updated.id)) {
              this.activeProductDetail = updated;
            }
            this.closeDialog('stockInDialog');
            this.pushToast(`+${preview.baseQty} ${prod.base_unit} ${prod.name} tersimpan ke server.`);
          } catch (err) {
            this.stockInForm.error = err.message || 'Gagal mencatat stok masuk.';
          }
        });
        return;
      }
      this.withSubmitLock(() => {
        if (newUnitObj) {
          prod.units = [...(Array.isArray(prod.units) ? prod.units : []), newUnitObj];
        }
        const addedBaseQty = preview.baseQty;
        const unitCostPerBase = preview.unitCostPerBase > 0 ? preview.unitCostPerBase : prod.cost_price;
        const customSellPrice = parseRupiahInput(this.stockInForm.sell_price);

        if (prod.track_expiry) {
          prod.batches = sortBatchesFefo([
            ...(prod.batches || []),
            {
              code: `IN-${Date.now().toString().slice(-4)}`,
              expiry_date: this.stockInForm.expiry_date,
              remaining_qty: addedBaseQty,
              unit_cost: unitCostPerBase,
              notes: String(this.stockInForm.notes || '').trim() || 'Stok baru masuk',
              received_at: new Date().toISOString(),
            },
          ]);
          prod.stock = roundQty(
            prod.batches.reduce((s, b) => s + Math.max(0, Number(b.remaining_qty || 0)), 0)
          );
        } else {
          prod.stock = roundQty(Number(prod.stock || 0) + addedBaseQty);
        }

        // Latest HPP always overrides old HPP for all products (expiring & non-expiring)
        if (unitCostPerBase > 0) {
          prod.cost_price = unitCostPerBase;
        }
        // If Owner enters a new selling price, override the base unit AND auto-sync larger units (conversion > 1)
        if (customSellPrice > 0 && Array.isArray(prod.units)) {
          const baseUnitObj = prod.units.find((u) => Number(u.conversion) === 1) || prod.units[0];
          if (baseUnitObj) {
            baseUnitObj.retail_price = customSellPrice;
          }
          prod.units.forEach((u) => {
            if (Number(u.conversion) > 1) {
              u.retail_price = Math.round(customSellPrice * Number(u.conversion));
            }
          });
        }

        this.products = [...this.products];
        this.closeDialog('stockInDialog');
        this.pushToast(
          `+${addedBaseQty} ${prod.base_unit} ${prod.name} tersimpan (HPP ${this.formatRp(unitCostPerBase)}/${prod.base_unit}).`
        );
      });
    },

    // --- Cek Cepat Barang (penahan alur untuk barang is_audited=false) ---
    cartUnauditedProducts() {
      const seen = new Set();
      const list = [];
      for (const item of this.cart || []) {
        const key = String(item.product_id);
        if (seen.has(key)) continue;
        const prod = this.products.find((p) => String(p.id) === key);
        if (!this.isUnaudited(prod)) continue;
        seen.add(key);
        list.push(prod);
      }
      return list;
    },

    get quickCheckQueueLabel() {
      if (!this._payCheckActive) return '';
      const index = Number(this.quickCheck.queue_index) || 0;
      const total = Number(this.quickCheck.queue_total) || 0;
      if (index < 1 || total < 1) return '';
      const remaining = Number(this.quickCheck.queue_remaining) || 0;
      return `Barang ${index} dari ${total}` + (remaining > 0 ? ` · Sisa ${remaining} barang lagi` : ' · Barang terakhir');
    },

    get quickCheckCanGoBack() {
      return this._payCheckActive && Number(this.quickCheck.queue_index) > 1;
    },

    goBackQuickCheck() {
      if (!this._payCheckActive) return;
      const history = Array.isArray(this._payCheckHistory) ? [...this._payCheckHistory] : [];
      if (history.length < 2) return;
      const currentId = history.pop();
      const prevId = history[history.length - 1];
      const product = this.products.find((p) => String(p.id) === String(prevId));
      if (!product) return;
      const queue = Array.isArray(this._payCheckQueue) ? [...this._payCheckQueue] : [];
      if (currentId) queue.unshift(String(currentId));
      this._payCheckQueue = queue;
      this._payCheckHistory = history;
      const total = Number(this._payCheckTotal) || history.length;
      this.openQuickCheckDialog(product);
      this.quickCheck = {
        ...this.quickCheck,
        queue_index: history.length,
        queue_total: total,
        queue_remaining: queue.length,
      };
    },

    get quickCheckSubmitLabel() {
      if (this.quickCheck.saving) return 'Menyimpan...';
      if (this._payCheckActive) {
        return (Number(this.quickCheck.queue_remaining) || 0) > 0
          ? 'Simpan & Lanjut →'
          : 'Simpan & Lanjut Bayar';
      }
      return 'Simpan Cek & Lanjutkan';
    },

    openPayQuickCheckNext() {
      const queue = Array.isArray(this._payCheckQueue) ? this._payCheckQueue : [];
      const productId = queue.shift();
      if (!productId) {
        this.finishPayQuickCheck();
        return;
      }
      const product = this.products.find((p) => String(p.id) === productId);
      if (!product || !this.isUnaudited(product)) {
        this.openPayQuickCheckNext();
        return;
      }
      const total = Number(this._payCheckTotal) || queue.length + 1;
      const index = total - queue.length;
      this.openQuickCheckDialog(product);
      this._payCheckHistory = [
        ...(Array.isArray(this._payCheckHistory) ? this._payCheckHistory : []),
        String(productId),
      ];
      this.quickCheck = {
        ...this.quickCheck,
        queue_index: index,
        queue_total: total,
        queue_remaining: queue.length,
      };
    },

    finishPayQuickCheck() {
      this._payCheckActive = false;
      this._payCheckQueue = [];
      this._payCheckTotal = 0;
      this._payCheckHistory = [];
      this.closeQuickCheckDialog();
      this.enterPayStep();
    },

    isUnaudited(product) {
      return Boolean(product) && this.dataSource === 'api' && product.is_audited === false;
    },

    canQuickCheck() {
      return this.role === 'OWNER' || this.role === 'MANAGER';
    },

    quickCheckUnit(product) {
      const units = Array.isArray(product?.units) ? product.units : [];
      return (
        units.find((u) => Number(u.conversion) === 1) ||
        units[0] || { unit: product?.base_unit || 'PCS', conversion: 1, retail_price: 0 }
      );
    },

    // Margin live untuk Cek Cepat: netral sampai HPP & harga jual terisi,
    // merah bila harga jual <= HPP.
    get quickCheckMargin() {
      const retail = parseRupiahInput(this.quickCheck.retail_price);
      const cost = parseRupiahInput(this.quickCheck.cost_price);
      const selected = (this.quickCheck.units || []).find(
        (u) =>
          String(u.unit ?? '').trim().toUpperCase() ===
          String(this.quickCheck.unit_name ?? '').trim().toUpperCase()
      );
      const conv = selected ? Number(selected.conversion) || 1 : 1;
      return computeQuickCheckMargin(retail, cost, conv);
    },

    // Ganti satuan Cek Cepat: hanya satuan terdaftar yang menimpa harga jual,
    // agar harga jual tidak pindah ke satuan lain saat user masih mengetik.
    pickQuickCheckUnit(name) {
      const key = String(name ?? '').trim().toUpperCase();
      if (!key) return;
      const unit = (this.quickCheck.units || []).find(
        (u) => String(u.unit ?? '').trim().toUpperCase() === key
      );
      if (!unit) return;
      const conv = Number(unit.conversion) || 1;
      this.quickCheck.unit_name = unit.unit;
      this.quickCheck.unit_label = conv > 1 ? `${unit.unit} (${conv})` : unit.unit;
      this.quickCheck.retail_price = formatRupiahValue(unit.retail_price ?? 0);
    },

    // Tahan alur bila barang belum dicek; setelah Cek Cepat tersimpan, lanjutkan
    // alur yang tertahan lewat continueFn. Mengembalikan true jika alur tertahan.
    holdForQuickCheck(product, source, continueFn) {
      if (!this.isUnaudited(product)) return false;
      if (!this.canQuickCheck()) {
        if (this.store.enableAuditGate !== true) return false;
        this.pushToast(
          `"${product.name}" belum dicek. Minta Owner/Manager menyelesaikan Cek Cepat Barang terlebih dulu.`
        );
        return true;
      }
      this.openQuickCheckDialog(product, source, continueFn);
      return true;
    },

    openQuickCheckDialog(product, source = 'pos_quick_edit', continueFn = null) {
      if (!product) return;
      const unit = this.quickCheckUnit(product);
      this.quickCheck = {
        open: true,
        product_id: String(product.id),
        sku: product.sku || '',
        product_name: product.name,
        base_unit: product.base_unit || 'PCS',
        unit_name: unit.unit,
        unit_label: Number(unit.conversion) > 1 ? `${unit.unit} (${unit.conversion})` : unit.unit,
        units: Array.isArray(product.units) ? product.units : [],
        rack: product.rack || '',
        is_active: product.is_active !== false,
        cost_price: formatRupiahValue(product.cost_price ?? 0),
        cost_input_unit: String(product.base_unit || 'PCS').trim().toUpperCase(),
        cost_input_raw: formatRupiahValue(product.cost_price ?? 0),
        retail_price: formatRupiahValue(unit.retail_price ?? 0),
        stock: String(roundQty(Number(product.stock ?? 0))).replace('.', ','),
        system_stock: String(roundQty(Number(product.stock ?? 0))).replace('.', ','),
        source,
        saving: false,
        error: '',
      };
      this._quickCheckContinue = typeof continueFn === 'function' ? continueFn : null;
      this.openDialog('quickCheckDialog');
      this.$nextTick(() => {
        const el = document.getElementById('qc-cost');
        if (el) el.focus?.({ preventScroll: true });
      });
    },

    closeQuickCheckDialog() {
      this._quickCheckContinue = null;
      this._payCheckActive = false;
      this._payCheckQueue = [];
      this._payCheckTotal = 0;
      this._payCheckHistory = [];
      this.quickCheck = {
        ...this.quickCheck,
        open: false,
        saving: false,
        error: '',
        queue_index: 0,
        queue_total: 0,
        queue_remaining: 0,
      };
      this.closeDialog('quickCheckDialog');
    },

    async submitQuickCheck() {
      const f = this.quickCheck;
      if (f.saving) return;
      const prod = this.products.find((p) => String(p.id) === String(f.product_id));
      if (!prod) {
        this.closeQuickCheckDialog();
        return;
      }
      f.error = '';
      const cost = parseRupiahInput(f.cost_price);
      const retail = parseRupiahInput(f.retail_price);
      const stockNum = parseStockInput(f.stock);
      if (!(cost > 0)) {
        f.error = 'HPP/Modal wajib diisi lebih dari 0.';
        return;
      }
      if (!(retail > 0)) {
        f.error = 'Harga Jual wajib diisi lebih dari 0.';
        return;
      }
      if (Number.isNaN(stockNum)) {
        f.error = 'Stok fisik harus angka valid (mis. 10 atau 1,5).';
        return;
      }
      const stock = Math.max(0, roundQty(stockNum));
      f.saving = true;
      try {
        const updated = await apiClient.quickEditProduct(
          prod.id,
          {
            unit_name: f.unit_name,
            cost_price: cost,
            retail_price: retail,
            stock,
            rack: String(f.rack ?? '').trim(),
            is_active: f.is_active !== false,
          },
          f.source
        );
        this.products = this.products.map((x) => (String(x.id) === String(updated.id) ? updated : x));
        if (this.activeProductDetail && String(this.activeProductDetail.id) === String(updated.id)) {
          this.activeProductDetail = updated;
        }
        if (updated.is_active === false) {
          this.cart = this.cart.filter((item) => String(item.product_id) !== String(updated.id));
        }
        this.repriceCart();
        this.quickCheck = { ...this.quickCheck, saving: false };
        this.pushToast(`Cek cepat "${updated.name}" tersimpan.`);
        if (this._payCheckActive) {
          if (Array.isArray(this._payCheckQueue) && this._payCheckQueue.length > 0) {
            this.openPayQuickCheckNext();
          } else {
            this.finishPayQuickCheck();
          }
          return;
        }
        const next = this._quickCheckContinue;
        this._quickCheckContinue = null;
        this.closeDialog('quickCheckDialog');
        if (typeof next === 'function') next();
      } catch (err) {
        this.quickCheck = { ...this.quickCheck, saving: false, error: err.message || 'Gagal menyimpan cek cepat.' };
      }
    },

    // Ringkasan riwayat perubahan barang (dipakai di detail/edit barang).
    async loadProductFieldChanges(product) {
      if (!product || this.dataSource !== 'api' || !this.apiAuthenticated) return;
      try {
        const res = await apiClient.listProductFieldChanges(product.id);
        const changes = Array.isArray(res?.changes) ? res.changes : [];
        this.productFieldChanges = this.productFieldChanges || {};
        this.productFieldChanges[String(product.id)] = changes;
      } catch {
        /* riwayat bersifat opsional, jangan ganggu alur utama */
      }
    },

    productChangesFor(productId) {
      const id = String(productId);
      return (this.productFieldChanges && this.productFieldChanges[id]) || [];
    },

    productChangeLabel(change) {
      const f = String(change?.field_name || '');
      if (f === 'cost_price') return 'Harga modal';
      if (f === 'current_stock') return 'Stok';
      if (f === 'min_stock') return 'Batas stok tipis';
      if (f === 'is_active') return 'Status barang';
      if (f.startsWith('batch_remaining:')) return `Sisa batch ${f.slice('batch_remaining:'.length)}`;
      if (f.startsWith('batch_unit_cost:')) return `Harga modal batch ${f.slice('batch_unit_cost:'.length)}`;
      if (f.startsWith('batch_deleted:')) return `Batch ${f.slice('batch_deleted:'.length)} dihapus`;
      if (f.startsWith('retail_price:')) return 'Harga jual ' + f.slice('retail_price:'.length);
      return f.replace(/_/g, ' ');
    },

    productChangeValue(change) {
      const v = String(change?.new_value ?? '');
      if (change?.field_name === 'is_active') return v === 'true' ? 'Aktif' : 'Arsip';
      return v;
    },

    productChangeActor(change) {
      const name = String(change?.actor_name || '').trim();
      return name || 'Sistem';
    },

    productChangeReason(change) {
      const source = String(change?.source_context || '');
      const sep = source.indexOf(': ');
      return sep >= 0 ? source.slice(sep + 2).trim() : '';
    },

    productChangeSummary(change) {
      const label = `${change?.old_value ?? ''} → ${this.productChangeValue(change)}`;
      const reason = this.productChangeReason(change);
      return reason ? `${label} · ${reason}` : label;
    },

    formatChangeTime(iso) {
      if (!iso) return '';
      const d = new Date(iso);
      if (Number.isNaN(d.getTime())) return '';
      return d.toLocaleString('id-ID', {
        day: '2-digit',
        month: 'short',
        hour: '2-digit',
        minute: '2-digit',
      });
    },

    // --- Owner: Tarik Batch (Rusak / Expired vs Retur Supplier) ---
    openWriteOffDialog(product, batch) {
      if (this.role !== 'OWNER' || !product || !batch) return;
      const maxQty = roundQty(Math.max(0, Number(batch.remaining_qty || 0)));
      if (maxQty <= 0) return;
      const d = daysUntil(batch.expiry_date);
      this.writeOffForm = {
        product_id: product.id,
        product_name: product.name,
        base_unit: product.base_unit,
        batch_code: batch.code,
        expiry_date: batch.expiry_date || '',
        max_qty: maxQty,
        unit_cost: parseRupiahInput(batch.unit_cost) || Number(product.cost_price || 0),
        qty: String(maxQty),
        type: 'EXPIRED_DAMAGED',
        reason: d !== null && d < 0 ? 'Lewat tanggal kadaluarsa' : 'Kemasan rusak / tidak layak jual',
        error: '',
      };
      this.openDialog('writeOffDialog');
    },

    submitWriteOff() {
      if (this.role !== 'OWNER') return;
      const f = this.writeOffForm;
      f.error = '';
      const parsedQty = parseDecimalInput(f.qty);
      const qty = Number.isFinite(parsedQty) ? roundQty(parsedQty) : NaN;
      if (!Number.isFinite(qty) || qty <= 0 || qty > f.max_qty) {
        f.error = `Jumlah keluar harus antara 1 sampai ${f.max_qty} ${f.base_unit}.`;
        return;
      }
      const prod = this.products.find((p) => String(p.id) === String(f.product_id));
      if (!prod) return;
      const batch = (prod.batches || []).find((b) => b.code === f.batch_code);
      if (!batch) return;

      if (this.dataSource === 'api' && this.apiAuthenticated) {
        this.withSubmitLock(async () => {
          try {
            const res = await apiClient.writeOffBatch(prod.id, {
              batch_code: batch.code,
              qty,
              type: f.type,
              reason: f.reason.trim(),
            });
            await this.syncApiCatalogAndCustomers();
            const fresh = this.products.find((p) => String(p.id) === String(prod.id)) || prod;
            if (this.editProductForm?.id === prod.id) {
              this.editProductForm.stock = fresh.stock;
              this.editProductForm.batches = this.mapProductBatchesToForm(
                fresh.batches || [],
                fresh.cost_price
              );
            }
            this.closeDialog('writeOffDialog');
            this.pushToast(
              res.type === 'EXPIRED_DAMAGED'
                ? `${qty} ${prod.base_unit} ${prod.name} ditarik (kerugian ${this.formatRp(res.loss_amount)}).`
                : `${qty} ${prod.base_unit} ${prod.name} dicatat Retur Supplier (stok dikurangi tanpa rugi).`
            );
          } catch (err) {
            f.error = err.message || 'Gagal menarik batch.';
          }
        });
        return;
      }

      this.withSubmitLock(() => {
        batch.remaining_qty = roundQty(Math.max(0, Number(batch.remaining_qty || 0) - qty));
        prod.stock = roundQty(
          prod.batches.reduce((s, b) => s + Math.max(0, Number(b.remaining_qty || 0)), 0)
        );
        const unitCost = Number(batch.unit_cost || f.unit_cost || prod.cost_price || 0);
        const isDamage = f.type === 'EXPIRED_DAMAGED';
        const lossAmount = isDamage ? Math.round(qty * unitCost) : 0;

        this.stockWriteOffs = [
          {
            id: `wo-${Date.now()}`,
            product_id: prod.id,
            product_name: prod.name,
            batch_code: batch.code,
            type: f.type,
            qty,
            base_unit: prod.base_unit,
            unit_cost: unitCost,
            loss_amount: lossAmount,
            reason: f.reason.trim() || (isDamage ? 'Rusak / Expired' : 'Retur Supplier'),
            created_at: new Date().toISOString(),
            actor: 'Owner',
          },
          ...this.stockWriteOffs,
        ];

        // Sync editProductForm live if currently open for this product
        if (this.editProductForm?.id === prod.id) {
          this.editProductForm.stock = prod.stock;
          this.editProductForm.batches = this.mapProductBatchesToForm(
            prod.batches || [],
            prod.cost_price
          );
        }

        this.products = [...this.products];
        this.closeDialog('writeOffDialog');
        this.pushToast(
          isDamage
            ? `${qty} ${prod.base_unit} ${prod.name} ditarik (kerugian ${this.formatRp(lossAmount)} tercatat di Laporan).`
            : `${qty} ${prod.base_unit} ${prod.name} dicatat Retur Supplier (stok dikurangi tanpa rugi).`
        );
      });
    },

    // --- Laci Kas (Lock Staff Reopen Same Day + Transparent Breakdown) ---
    openOpenShiftDialog() {
      if (this.shiftLockedForStaffToday) {
        this.pushToast('Laci hari ini sudah ditutup — hanya Owner yang dapat membuka ulang.');
        return;
      }
      this.openShiftForm = {
        pic_name: this.apiUser?.full_name || (this.role === 'OWNER' ? 'Owner' : 'Kasir'),
        opening_cash: formatRupiahValue(200000),
        error: '',
      };
      this.openDialog('openShiftDialog');
    },

    openCashOutDialog() {
      this.movementForm = {
        amount: '',
        notes: '',
        proof_data_url: null,
        proof_label: '',
        proof_size_kb: 0,
        compressing: false,
        error: '',
      };
      if (this.$refs.proofFileInput) this.$refs.proofFileInput.value = '';
      this.openDialog('cashOutDialog');
    },

    openCloseShiftDialog() {
      this.closeShiftForm = { actual_cash: '', error: '' };
      this.openDialog('closeShiftDialog');
    },

    openEditOpeningCashDialog() {
      if (this.role !== 'OWNER' || this.shift?.status !== 'OPEN') return;
      this.openingCashForm = {
        opening_cash: formatRupiahValue(this.shift.opening_cash || 0),
        error: '',
      };
      this.openDialog('editOpeningCashDialog');
    },

    submitEditOpeningCash() {
      if (this.role !== 'OWNER' || this.shift?.status !== 'OPEN') return;
      if (String(this.openingCashForm.opening_cash || '').trim() === '') {
        this.openingCashForm.error = 'Masukkan modal awal baru.';
        return;
      }
      const opening = parseRupiahInput(this.openingCashForm.opening_cash);
      if (!Number.isFinite(opening) || opening < 0) {
        this.openingCashForm.error = 'Modal awal tidak boleh negatif.';
        return;
      }
      this.withSubmitLock(async () => {
        if (this.dataSource === 'api') {
          try {
            const res = await apiClient.updateShiftOpeningCash(this.shift.id, {
              opening_cash: opening,
            });
            this.shift = this.normalizeApiShift(res?.shift);
            this.closeDialog('editOpeningCashDialog');
            this.pushToast(`Modal awal diperbarui menjadi ${this.formatRp(opening)}.`);
          } catch (err) {
            this.openingCashForm.error = err.message || 'Gagal memperbarui modal awal.';
          }
          return;
        }
        const delta = opening - (this.shift.opening_cash || 0);
        this.shift.opening_cash = opening;
        this.shift.expected_cash = Math.round(Number(this.shift.expected_cash || 0) + delta);
        this.shift = { ...this.shift };
        this.closeDialog('editOpeningCashDialog');
        this.pushToast(`Modal awal diperbarui menjadi ${this.formatRp(opening)}.`);
      });
    },

    openDeleteShiftDialog() {
      if (this.role !== 'OWNER' || this.shift?.status !== 'OPEN') return;
      this.deleteShiftTarget = this.shift;
      this.deleteShiftError = '';
      this.openDialog('deleteShiftDialog');
    },

    submitDeleteShift() {
      if (this.role !== 'OWNER') return;
      const target = this.deleteShiftTarget || this.shift;
      if (!target?.id) return;
      this.withSubmitLock(async () => {
        if (this.dataSource === 'api') {
          try {
            await apiClient.deleteShift(target.id);
          } catch (err) {
            this.deleteShiftError = err.message || 'Gagal menghapus shift.';
            return;
          }
        }
        this.shiftHistory = (this.shiftHistory || []).filter(
          (x) => String(x.id) !== String(target.id)
        );
        this.shift = null;
        this.deleteShiftTarget = null;
        this.closeDialog('deleteShiftDialog');
        this.pushToast('Shift kosong berhasil dihapus.');
      });
    },

    openShiftDetail(sh) {
      if (this.role !== 'OWNER' || !sh) return;
      this.activeShiftDetail = sh;
      this.openDialog('shiftDetailDialog');
    },

    async handleProofFileChange(event) {
      const file = event.target?.files?.[0];
      if (!file) return;
      this.movementForm.compressing = true;
      this.movementForm.error = '';
      try {
        const res = await compressImageToWebp(file, 960, 0.75);
        this.movementForm.proof_data_url = res.dataUrl;
        this.movementForm.proof_label = res.label;
        this.movementForm.proof_size_kb = res.sizeKb;
      } catch (err) {
        this.movementForm.error = err.message;
      } finally {
        this.movementForm.compressing = false;
      }
    },

    submitCashMovement() {
      if (this.shift?.status !== 'OPEN') {
        this.movementForm.error = 'Shift laci belum dibuka.';
        return;
      }
      const amount = parseRupiahInput(this.movementForm.amount);
      const notes = this.movementForm.notes.trim();
      if (amount <= 0 || notes.length < 3) {
        this.movementForm.error = 'Isi nominal > 0 dan keterangan kas keluar.';
        return;
      }
      if (!this.movementForm.proof_data_url) {
        this.movementForm.error = 'Lampirkan foto bukti nota (otomatis dikompres WebP).';
        return;
      }

      this.withSubmitLock(async () => {
        if (this.dataSource === 'api') {
          try {
            const proofKey = await apiClient.uploadDataUrlMedia(
              this.movementForm.proof_data_url,
              'cash-out.webp'
            );
            const res = await apiClient.recordCashMovement(this.shift.id, {
              type: 'CASH_OUT',
              amount,
              notes,
              proof_key: proofKey,
            });
            this.shift = this.normalizeApiShift(res?.shift);
            this.closeDialog('cashOutDialog');
            this.pushToast(`Kas keluar ${this.formatRp(amount)} tersimpan.`);
          } catch (err) {
            this.movementForm.error = err.message || 'Gagal mencatat kas keluar.';
          }
          return;
        }
        const mv = {
          id: Date.now(),
          type: 'CASH_OUT',
          amount,
          notes,
          actor: this.role === 'OWNER' ? 'Owner' : this.shift.pic_name,
          created_at: new Date().toISOString(),
          proof_label: this.movementForm.proof_label,
          proof_size_kb: this.movementForm.proof_size_kb,
          proof_data_url: this.movementForm.proof_data_url,
        };
        this.shift.expected_cash = Math.max(0, Math.round(this.shift.expected_cash - amount));
        this.shift.movements = [mv, ...(this.shift.movements || [])];
        this.shift = { ...this.shift };

        this.closeDialog('cashOutDialog');
        this.pushToast(`Kas keluar ${this.formatRp(amount)} & foto WebP (${mv.proof_size_kb} KB) tercatat.`);
      });
    },

    submitOpenShift() {
      if (this.shiftLockedForStaffToday) {
        this.openShiftForm.error = 'Laci hari ini sudah ditutup — hanya Owner yang dapat membuka ulang.';
        return;
      }
      const opening = parseRupiahInput(this.openShiftForm.opening_cash);
      this.withSubmitLock(async () => {
        if (this.dataSource === 'api') {
          try {
            const res = await apiClient.openShift({
              pic_name: this.openShiftForm.pic_name.trim() || this.apiUser?.full_name || 'Kasir',
              opening_cash: opening,
            });
            this.shift = this.normalizeApiShift(res?.shift);
            this.lastClosedSummary = null;
            this.closeDialog('openShiftDialog');
            this.pushToast(`Laci dibuka · PIC ${this.shift.pic_name}.`);
          } catch (err) {
            this.openShiftForm.error = err.message || 'Gagal membuka laci kas.';
          }
          return;
        }
        this.shift = {
          id: Date.now(),
          status: 'OPEN',
          pic_name: this.openShiftForm.pic_name.trim() || this.apiUser?.full_name || 'Kasir',
          opening_cash: opening,
          cash_in_sales: 0,
          expected_cash: opening,
          actual_cash: null,
          variance: null,
          opened_at: new Date().toISOString(),
          closed_at: null,
          movements: [],
        };
        this.lastClosedSummary = null;
        this.closeDialog('openShiftDialog');
        this.pushToast(`Laci dibuka · PIC ${this.shift.pic_name}.`);
      });
    },

    submitCloseShift() {
      if (this.shift?.status !== 'OPEN') return;
      this.closeShiftForm.error = '';
      if (String(this.closeShiftForm.actual_cash || '').trim() === '') {
        this.closeShiftForm.error = 'Masukkan hasil hitung fisik uang laci.';
        return;
      }
      const actual = parseRupiahInput(this.closeShiftForm.actual_cash);
      this.withSubmitLock(async () => {
        if (this.dataSource === 'api') {
          try {
            const res = await apiClient.closeShift(this.shift.id, { actual_cash: actual });
            const closedShift = this.normalizeApiShift(res?.shift);
            this.shift = closedShift;
            this.shiftHistory = [
              closedShift,
              ...this.shiftHistory.filter((x) => String(x.id) !== String(closedShift.id)),
            ];
            this.lastClosedSummary = {
              pic_name: closedShift.pic_name,
              expected_cash: closedShift.expected_cash ?? 0,
              actual_cash: closedShift.actual_cash ?? actual,
              variance: closedShift.variance ?? 0,
              closed_at: closedShift.closed_at,
            };
            this.closeDialog('closeShiftDialog');
            this.pushToast(
              this.role === 'STAFF'
                ? 'Laci ditutup · Setoran fisik terkirim ke Owner.'
                : `Laci ditutup · ${(closedShift.variance ?? 0) === 0 ? 'PAS' : 'Selisih ' + this.formatRp(closedShift.variance ?? 0)}.`
            );
          } catch (err) {
            this.closeShiftForm.error = err.message || 'Gagal menutup shift.';
          }
          return;
        }
        const expected = Math.round(this.shift.expected_cash);
        const variance = actual - expected;
        const bd = this.shiftBreakdown(this.shift);
        const closedShift = {
          ...clone(this.shift),
          cash_in_sales: bd.cashInTotal,
          qris_in_sales: bd.qrisInTotal,
          status: 'CLOSED',
          actual_cash: actual,
          variance,
          closed_at: new Date().toISOString(),
        };

        this.shift = closedShift;
        this.shiftHistory = [closedShift, ...this.shiftHistory];
        this.lastClosedSummary = {
          pic_name: closedShift.pic_name,
          expected_cash: expected,
          actual_cash: actual,
          variance,
          closed_at: closedShift.closed_at,
        };

        this.closeDialog('closeShiftDialog');
        this.pushToast(
          this.role === 'STAFF'
            ? 'Laci ditutup · Setoran fisik terkirim ke Owner.'
            : `Laci ditutup · ${variance === 0 ? 'PAS' : 'Selisih ' + this.formatRp(variance)}.`
        );
      });
    },

    // --- Owner Reports & CSV Download ---
    openReportDrilldown(key) {
      this.activeReportKey = key;
      this.reportSearchQuery = '';
      this.reportVisibleLimit = 20;
      if (typeof window !== 'undefined' && window.innerWidth >= 1024) {
        this.desktopReportInlineOpen = true;
        this._syncNavHistory();
        return;
      }
      this.openDialog('reportDialog');
    },

    downloadCsvFile(filename, csvText, toastMsg) {
      const blob = new Blob([csvText], { type: 'text/csv;charset=utf-8;' });
      const url = URL.createObjectURL(blob);
      const a = document.createElement('a');
      a.href = url;
      a.download = filename;
      document.body.appendChild(a);
      a.click();
      document.body.removeChild(a);
      URL.revokeObjectURL(url);
      this.pushToast(toastMsg);
    },

    async downloadApiReportCsv(type, fallbackFilename, successLabel) {
      const url = apiClient.reportExportUrl(type, {
        period: this.reportPeriod,
        from: this.reportStartDate,
        to: this.reportEndDate,
      });
      const res = await fetch(url, { credentials: 'same-origin' });
      if (!res.ok) {
        const data = await res.json().catch(() => null);
        throw new Error(data?.message || 'Gagal mengunduh laporan CSV.');
      }
      const csvText = await res.text();
      this.downloadCsvFile(fallbackFilename, csvText, successLabel);
    },

    exportMonthlyCsv() {
      if (this.dataSource === 'api') {
        this.closeDialog('exportDialog');
        this.downloadApiReportCsv(
          'sales',
          `serambi-barang-${this.reportPeriod}-${toLocalDateKey(new Date())}.csv`,
          `CSV Rekap Barang (${this.reportPeriodLabel}) diunduh dari server.`
        ).catch((err) => this.pushToast(err.message || 'Gagal mengekspor CSV barang.'));
        return;
      }
      const sorted = [...this.ownerDashboard.salesMatrix].sort(
        (a, b) => b.revenue - a.revenue || b.qty_sold - a.qty_sold
      );
      const csv = buildSalesCsv(sorted, this.reportPeriodLabel);
      this.closeDialog('exportDialog');
      this.downloadCsvFile(
        `serambi-barang-${this.reportPeriod}-${toLocalDateKey(new Date())}.csv`,
        csv,
        `CSV Rekap Barang (${sorted.length} SKU · ${this.reportPeriodLabel}) diunduh.`
      );
    },

    exportShiftCsv() {
      if (this.dataSource === 'api') {
        this.closeDialog('exportDialog');
        this.downloadApiReportCsv(
          'shifts',
          `serambi-shift-laci-${this.reportPeriod}-${toLocalDateKey(new Date())}.csv`,
          `CSV Shift & Arus Kas (${this.reportPeriodLabel}) diunduh dari server.`
        ).catch((err) => this.pushToast(err.message || 'Gagal mengekspor CSV shift.'));
        return;
      }
      const { startMs, endMs } = getPeriodBounds(this.reportPeriod, new Date(), this.customReportRange);
      const allShifts = [this.shift, ...(this.shiftHistory || [])].filter((sh) => {
        if (!sh) return false;
        const t = new Date(sh.opened_at).getTime();
        return Number.isFinite(t) && t >= startMs && t <= endMs;
      });
      const csv = buildShiftCashCsv(allShifts, this.orders, this.reportPeriodLabel);
      this.closeDialog('exportDialog');
      this.downloadCsvFile(
        `serambi-shift-laci-${this.reportPeriod}-${toLocalDateKey(new Date())}.csv`,
        csv,
        `CSV Shift & Arus Kas (${allShifts.length} shift · ${this.reportPeriodLabel}) diunduh.`
      );
    },

    openQrisSettings() {
      this.qrisSettingsInput = this.customStaticQris || '';
      this.qrisSettingsError = '';
      this.openDialog('qrisSettingsDialog');
    },

    openQrisRegistration() {
      if (this.role !== 'OWNER' && this.role !== 'MANAGER') {
        this.pushToast('Minta Owner mengunggah foto QRIS toko di Pengaturan.');
        return;
      }
      this.closeDialog('txDialog');
      if (typeof window !== 'undefined' && window.innerWidth >= 1024) {
        this.openSettingsPage();
        this.$nextTick(() => {
          const el = document.getElementById('qris-raw-inline');
          el?.scrollIntoView({ behavior: 'smooth', block: 'center' });
          el?.focus?.({ preventScroll: true });
        });
      } else {
        this.openQrisSettings();
      }
    },

    async handleQrisFileUpload(event) {
      const input = event?.target;
      const file = input?.files?.[0];
      if (input) input.value = '';
      if (!file) return;

      this.qrisDecodingImage = true;
      this.qrisSettingsError = '';
      try {
        const res = await decodeQrisFromImageFile(file);
        if (!res.valid) {
          this.qrisSettingsError = res.error;
          return;
        }
        this.qrisSettingsInput = res.payload;
        this.qrisSettingsError = '';
        this.pushToast(`QRIS "${res.meta.merchantName}" terbaca. Klik Simpan untuk mengaktifkan.`);
      } catch (err) {
        this.qrisSettingsError = err?.message || 'Gagal membaca gambar QRIS.';
      } finally {
        this.qrisDecodingImage = false;
      }
    },

    stopQrisCameraScan() {
      if (this._qrisScanTimer) {
        clearTimeout(this._qrisScanTimer);
        this._qrisScanTimer = null;
      }
      if (this._qrisCameraStream) {
        this._qrisCameraStream.getTracks().forEach((track) => track.stop());
        this._qrisCameraStream = null;
      }
      if (this.$refs?.qrisVideoEl) {
        this.$refs.qrisVideoEl.srcObject = null;
      }
      this.qrisCameraActive = false;
    },

    async startQrisCameraScan() {
      this.qrisScanError = '';
      this.qrisSettingsError = '';
      if (typeof navigator === 'undefined' || !navigator.mediaDevices?.getUserMedia) {
        this.$refs?.qrisCameraFileInput?.click();
        return;
      }
      this.stopQrisCameraScan();
      this.openDialog('qrisScanDialog');
      try {
        const stream = await navigator.mediaDevices.getUserMedia({
          video: { facingMode: { ideal: 'environment' } },
          audio: false,
        });
        this._qrisCameraStream = stream;
        this.qrisCameraActive = true;
        await this.$nextTick();
        const video = this.$refs?.qrisVideoEl;
        if (!video) return;
        video.srcObject = stream;
        await video.play();

        const workCanvas = document.createElement('canvas');
        const workCtx = workCanvas.getContext('2d', { willReadFrequently: true });
        const detector =
          typeof window !== 'undefined' && typeof window.BarcodeDetector === 'function'
            ? new window.BarcodeDetector({ formats: ['qr_code'] })
            : null;

        const scanFrame = async () => {
          if (!this.qrisCameraActive || !this._qrisCameraStream) return;
          if (video.readyState >= 2 && video.videoWidth > 0 && video.videoHeight > 0) {
            try {
              let foundText = null;
              if (detector) {
                const hits = await detector.detect(video).catch(() => []);
                if (hits?.[0]?.rawValue) foundText = String(hits[0].rawValue).trim();
              }
              if (!foundText && workCtx) {
                const scale = Math.min(1, 960 / Math.max(video.videoWidth, video.videoHeight));
                workCanvas.width = Math.max(1, Math.round(video.videoWidth * scale));
                workCanvas.height = Math.max(1, Math.round(video.videoHeight * scale));
                workCtx.drawImage(video, 0, 0, workCanvas.width, workCanvas.height);
                const imgData = workCtx.getImageData(0, 0, workCanvas.width, workCanvas.height);
                foundText = decodeQrFromImageData(imgData);
              }
              if (foundText) {
                const check = validateQrisPayload(foundText);
                if (check.valid) {
                  this.qrisSettingsInput = foundText;
                  this.qrisSettingsError = '';
                  this.stopQrisCameraScan();
                  this.closeDialog('qrisScanDialog');
                  const meta = extractQrisMeta(foundText);
                  this.pushToast(`QRIS "${meta.merchantName}" dipindai. Klik Simpan untuk mengaktifkan.`);
                  return;
                }
                this.qrisScanError = 'QR terbaca, tetapi bukan kode QRIS resmi (000201...).';
              }
            } catch {
              // Ignore single-frame decode errors and continue scanning
            }
          }
          this._qrisScanTimer = setTimeout(scanFrame, 200);
        };
        this._qrisScanTimer = setTimeout(scanFrame, 250);
      } catch (err) {
        this.stopQrisCameraScan();
        this.qrisScanError =
          err?.name === 'NotAllowedError'
            ? 'Izin kamera ditolak browser. Gunakan tombol "Ambil Foto / Pilih Gambar" di bawah.'
            : 'Kamera langsung tidak tersedia di perangkat ini. Pilih foto QRIS dari galeri.';
      }
    },

    saveCustomStaticQris() {
      const val = this.qrisSettingsInput.trim();
      this.qrisSettingsError = '';
      if (val) {
        const check = inspectStaticQrisInput(val);
        if (!check.valid) {
          this.qrisSettingsError = check.error;
          return;
        }
      }
      if (this.dataSource === 'api') {
        this.withSubmitLock(async () => {
          try {
            const updated = await apiClient.updateSettings({ qris_static_payload: val });
            this.apiSettings = updated;
            this.customStaticQris = updated?.qris_static_payload || val;
            this.qrisSettingsInput = this.customStaticQris;
            this.closeDialog('qrisSettingsDialog');
            if (this.payMethod === 'QRIS') this.refreshDynamicQris();
            if (!val) {
              this.pushToast('QRIS toko dikosongkan. Daftarkan QRIS sebelum memakai QRIS Dinamis.');
            } else {
              const meta = extractQrisMeta(this.customStaticQris);
              this.pushToast(`QRIS "${meta.merchantName}" disimpan ke server.`);
            }
          } catch (err) {
            this.qrisSettingsError = err.message || 'Gagal menyimpan QRIS ke server.';
          }
        });
        return;
      }
      if (!val) {
        this.customStaticQris = '';
        this.saveState();
        this.closeDialog('qrisSettingsDialog');
        if (this.payMethod === 'QRIS') this.refreshDynamicQris();
        this.pushToast('QRIS dikembalikan ke simulasi demo bawaan.');
        return;
      }
      this.customStaticQris = val;
      this.saveState();
      this.closeDialog('qrisSettingsDialog');
      if (this.payMethod === 'QRIS') this.refreshDynamicQris();
      const meta = extractQrisMeta(val);
      this.pushToast(`QRIS "${meta.merchantName}" disimpan lokal di browser ini.`);
    },

    async saveApiSettings(patch) {
      if (this.dataSource !== 'api') return null;
      const updated = await apiClient.updateSettings(patch);
      this.apiSettings = updated;
      if (updated?.store_name) this.store.name = updated.store_name;
      if (updated?.store_address !== undefined) this.store.address = updated.store_address;
      if (updated?.store_phone !== undefined) this.store.phone = updated.store_phone;
      if (updated?.qris_static_payload !== undefined) {
        this.customStaticQris = updated.qris_static_payload || '';
      }
      return updated;
    },

    // --- Kulakan, Struk & Master Supplier (Phase 1B) ---
    get needsSupplierCount() {
      return (this.purchases || []).filter((p) => p && p.status === 'NEEDS_SUPPLIER').length;
    },

    get purchaseDocTypeOptions() {
      return PURCHASE_DOC_TYPE_OPTIONS;
    },

    get purchaseActiveFilterCount() {
      let n = 0;
      if (this.purchaseExpenseFilter !== 'ALL') n++;
      if (this.purchasePaymentFilter !== 'ALL') n++;
      if (this.purchaseDocTypeFilter !== 'ALL') n++;
      if (this.purchaseSort !== 'newest') n++;
      return n;
    },

    get purchasePartyActiveFilterCount() {
      let n = 0;
      if (this.purchasePartyPaymentFilter !== 'ALL') n++;
      if (this.purchasePartyDocTypeFilter !== 'ALL') n++;
      if (this.purchasePartyDateFrom) n++;
      if (this.purchasePartyDateTo) n++;
      return n;
    },

    get purchasePartyGroups() {
      return groupPurchasesByParty(this.purchases, {
        q: this.purchaseSearch,
        expenseCategory: this.purchaseExpenseFilter,
        paymentStatus: this.purchasePaymentFilter,
        docType: this.purchaseDocTypeFilter,
        sort: this.purchaseSort,
      });
    },

    get selectedPurchasePartyGroup() {
      if (!this.selectedPurchasePartyKey) return null;
      const key = String(this.selectedPurchasePartyKey);
      const allGroups = groupPurchasesByParty(this.purchases, { sort: 'newest' });
      return allGroups.find((g) => g.key === key) || null;
    },

    get selectedPartyDateGroups() {
      const grp = this.selectedPurchasePartyGroup;
      if (!grp) return [];
      return groupPartyPurchasesByDate(grp.purchases, {
        q: this.purchasePartySearch,
        paymentStatus: this.purchasePartyPaymentFilter,
        docType: this.purchasePartyDocTypeFilter,
        dateFrom: this.purchasePartyDateFrom,
        dateTo: this.purchasePartyDateTo,
      });
    },

    openPurchaseParty(key) {
      this.selectedPurchasePartyKey = key || null;
      this.purchaseFilterOpen = false;
      this.purchasePartySearch = '';
      this.purchasePartyFilterOpen = false;
      this.purchasePartyPaymentFilter = 'ALL';
      this.purchasePartyDocTypeFilter = 'ALL';
      this.purchasePartyDateFrom = '';
      this.purchasePartyDateTo = '';
    },

    resetPurchaseFilters() {
      this.purchaseExpenseFilter = 'ALL';
      this.purchasePaymentFilter = 'ALL';
      this.purchaseDocTypeFilter = 'ALL';
      this.purchaseSort = 'newest';
    },

    resetPurchasePartyFilters() {
      this.purchasePartyPaymentFilter = 'ALL';
      this.purchasePartyDocTypeFilter = 'ALL';
      this.purchasePartyDateFrom = '';
      this.purchasePartyDateTo = '';
    },

    labelExpenseCategory(cat) {
      return labelExpenseCategory(cat);
    },

    labelPurchasePayment(status) {
      return labelPurchasePayment(status);
    },

    labelPurchaseDocType(type, custom) {
      return labelPurchaseDocType(type, custom);
    },

    purchaseDocTypeSummary(p) {
      if (!Array.isArray(p?.photos) || p.photos.length === 0) return '';
      const labels = [];
      const seen = new Set();
      for (const ph of p.photos) {
        const dt = String(ph?.doc_type || 'AUTO').toUpperCase();
        if (dt === 'AUTO') continue;
        const lbl = labelPurchaseDocType(dt, ph?.doc_type_custom);
        if (!seen.has(lbl)) {
          seen.add(lbl);
          labels.push(lbl);
        }
      }
      return labels.slice(0, 2).join(', ');
    },

    get filteredPurchases() {
      const filter = this.purchaseFilter || 'ALL';
      const q = String(this.purchaseSearch || '').trim().toLowerCase();
      return (this.purchases || []).filter((p) => {
        if (!p) return false;
        if (filter !== 'ALL' && p.status !== filter) return false;
        if (!q) return true;
        const itemHit = Array.isArray(p.items)
          && p.items.some((it) => String(it?.raw_item_name || '').toLowerCase().includes(q));
        return (
          String(p.invoice_no || '').toLowerCase().includes(q)
          || String(p.supplier_name || '').toLowerCase().includes(q)
          || String(p.notes || '').toLowerCase().includes(q)
          || itemHit
        );
      });
    },

    get filteredSuppliers() {
      const q = String(this.supplierSearch || '').trim().toLowerCase();
      return (this.suppliers || []).filter((s) => {
        if (!s || s.is_active === false) return false;
        if (!q) return true;
        return (
          String(s.name || '').toLowerCase().includes(q)
          || String(s.phone || '').toLowerCase().includes(q)
          || phoneMatches(s.phone, q)
          || String(s.address || '').toLowerCase().includes(q)
        );
      });
    },

    get purchaseFormTotal() {
      const items = this.purchaseForm?.items;
      if (!Array.isArray(items)) return 0;
      return items.reduce((sum, item) => sum + computePurchaseItemSubtotal(item), 0);
    },

    get currentTriagePurchase() {
      return this.triageQueue[this.triageIndex] || null;
    },

    _showRefDialog(refName) {
      const run = () => {
        const dlg = this.$refs?.[refName];
        if (dlg) this._openDialogElement(dlg, refName);
      };
      if (typeof this.$nextTick === 'function') this.$nextTick(run);
      else run();
    },

    _hideRefDialog(refName) {
      const dlg = this.$refs?.[refName];
      if (dlg && dlg.open) this._closeDialogElement(dlg);
    },

    async _parseApiJson(res, fallbackMsg) {
      const ct = res.headers?.get?.('content-type') || '';
      const data = ct.includes('application/json') ? await res.json().catch(() => null) : null;
      if (!res.ok) {
        throw new Error(data?.message || data?.error || fallbackMsg || `HTTP ${res.status}`);
      }
      return data;
    },

    _supplierNameById(id) {
      const match = (this.suppliers || []).find((s) => String(s.id) === String(id));
      return match ? match.name : '';
    },

    _upsertPurchaseLocal(saved) {
      if (!saved || !saved.id) return;
      const idx = (this.purchases || []).findIndex((p) => String(p.id) === String(saved.id));
      if (idx >= 0) {
        const next = [...this.purchases];
        next[idx] = saved;
        this.purchases = next;
      } else {
        this.purchases = [saved, ...(this.purchases || [])];
      }
    },

    _upsertSupplierLocal(saved) {
      if (!saved || !saved.id) return;
      const idx = (this.suppliers || []).findIndex((s) => String(s.id) === String(saved.id));
      if (idx >= 0) {
        const next = [...this.suppliers];
        next[idx] = saved;
        this.suppliers = next;
      } else {
        this.suppliers = [saved, ...(this.suppliers || [])];
      }
    },

    async loadPurchasesModule(force = false) {
      if (!this.can('can_manage_purchases')) return;
      if (this.purchasesLoading) return;
      if (this.purchasesLoaded && !force) return;

      if (this.dataSource !== 'api') {
        if (!this.purchasesLoaded || force) {
          const seed = buildDemoPurchasesSeed();
          this.suppliers = seed.suppliers;
          this.purchases = seed.purchases;
          this.purchasesLoaded = true;
        }
        return;
      }

      if (!this.apiAuthenticated) return;
      this.purchasesLoading = true;
      try {
        const [supRes, purRes] = await Promise.all([
          fetch('/api/v1/suppliers', { credentials: 'same-origin' }),
          fetch('/api/v1/purchases', { credentials: 'same-origin' }),
        ]);
        const supData = await this._parseApiJson(supRes, 'Gagal memuat daftar supplier.');
        const purData = await this._parseApiJson(purRes, 'Gagal memuat daftar faktur kulakan.');
        this.suppliers = Array.isArray(supData) ? supData : (Array.isArray(supData?.suppliers) ? supData.suppliers : []);
        this.purchases = Array.isArray(purData) ? purData : (Array.isArray(purData?.purchases) ? purData.purchases : []);
        this.purchasesLoaded = true;
      } catch (err) {
        this.pushToast(err?.message || 'Gagal memuat modul kulakan & supplier.');
      } finally {
        this.purchasesLoading = false;
      }
    },

    openPurchaseDialog(purchase = null) {
      revokeBlobUrl(this.purchaseForm?.receipt_preview_url);
      if (purchase && purchase.id) {
        const items = Array.isArray(purchase.items)
          ? purchase.items.map((it) => ({
              id: it.id || '',
              product_id: it.product_id || '',
              raw_item_name: it.raw_item_name || '',
              unit_name: it.unit_name || 'pcs',
              qty: Number(it.qty || 1),
              unit_cost: Number(it.unit_cost || 0),
              subtotal: computePurchaseItemSubtotal(it),
              expiry_date: it.expiry_date || '',
            }))
          : [];
        this.purchaseForm = {
          id: purchase.id,
          supplier_id: purchase.supplier_id || '',
          defer_supplier: !purchase.supplier_id || purchase.status === 'NEEDS_SUPPLIER',
          invoice_no: purchase.invoice_no || '',
          purchase_date: purchase.purchase_date || toLocalDateKey(new Date()),
          payment_status: purchase.payment_status || 'UNPAID',
          notes: purchase.notes || '',
          apply_stock: false,
          receipt_file: null,
          receipt_preview_url: purchase.receipt_photo_url || '',
          items,
        };
      } else {
        this.purchaseForm = createEmptyPurchaseForm();
      }
      this.purchaseDraftItem = createEmptyPurchaseDraftItem();
      this.purchaseSupplierOpen = false;
      this.purchaseSupplierQuery = this._supplierNameById(this.purchaseForm.supplier_id);
      this.receiptViewer = { zoom: 1, rotate: 0, mobileExpanded: false };
      this._showRefDialog('purchaseDialog');
    },

    closePurchaseDialog() {
      revokeBlobUrl(this.purchaseForm?.receipt_preview_url);
      if (this.purchaseForm) this.purchaseForm.receipt_file = null;
      this.purchaseSupplierOpen = false;
      this._hideRefDialog('purchaseDialog');
    },

    // =========================================================================
    // LAYAR 5: FULLSCREEN DARK RECEIPT VIEWER (Multi-foto, Zoom, Putar 90°)
    // =========================================================================
    get activeReceiptPhoto() {
      const photos = this.receiptViewerDlg?.photos;
      if (!Array.isArray(photos) || photos.length === 0) return null;
      const idx = Math.max(0, Math.min(photos.length - 1, this.receiptViewerDlg.activeIndex || 0));
      return photos[idx] || null;
    },

    get activeReceiptFitScale() {
      const d = this.receiptViewerDlg;
      const p = this.activeReceiptPhoto;
      if (!d || !p) return 1;
      return computeReceiptFitScale(d.stageW, d.stageH, d.natW, d.natH, p.rotation_deg || 0);
    },

    get activeReceiptImageTransform() {
      const d = this.receiptViewerDlg;
      const p = this.activeReceiptPhoto;
      if (!d || !p) return '';
      const deg = normalizeRotationDeg(p.rotation_deg || 0);
      const scale = this.activeReceiptFitScale * clampViewerZoom(d.zoom || 1);
      const px = Number(d.panX || 0);
      const py = Number(d.panY || 0);
      return `translate3d(${px}px, ${py}px, 0) scale(${scale}) rotate(${deg}deg)`;
    },

    get receiptDocTypeChoices() {
      return PURCHASE_DOC_TYPE_OPTIONS.filter((opt) => opt.value !== 'ALL');
    },

    _resetReceiptGestureState() {
      this._rvPointers = new Map();
      this._rvPinchStartDist = 0;
      this._rvPinchStartZoom = 1;
      this._rvDragStartX = 0;
      this._rvDragStartY = 0;
      this._rvPanStartX = 0;
      this._rvPanStartY = 0;
      this._rvSwipeStartX = 0;
      this._rvSwipeStartY = 0;
      this._rvLastTapAt = 0;
    },

    _revokeReceiptDraftUrls(photos) {
      if (!Array.isArray(photos)) return;
      for (const p of photos) {
        if (p && p._isBlobUrl && p.photo_url) {
          revokeBlobUrl(p.photo_url);
        }
      }
    },

    _measureReceiptStage() {
      const stage = this.$refs?.receiptViewerStage;
      if (!stage) return;
      const rect = stage.getBoundingClientRect();
      this.receiptViewerDlg.stageW = Math.round(rect.width);
      this.receiptViewerDlg.stageH = Math.round(rect.height);
    },

    _bindReceiptViewerResize() {
      if (this._rvResizeHandler) return;
      this._rvResizeHandler = () => {
        if (this.receiptViewerDlg.open) this._measureReceiptStage();
      };
      window.addEventListener('resize', this._rvResizeHandler);
    },

    _unbindReceiptViewerResize() {
      if (!this._rvResizeHandler) return;
      window.removeEventListener('resize', this._rvResizeHandler);
      this._rvResizeHandler = null;
    },

    get receiptPickerSelectedCount() {
      return (this.receiptPickerDlg.items || []).filter((it) => it.selected).length;
    },

    get receiptPickerLastPreviewUrl() {
      const items = this.receiptPickerDlg.items || [];
      if (items.length === 0) return '';
      return items[items.length - 1].previewUrl || '';
    },

    _stopStream(stream) {
      if (!stream || typeof stream.getTracks !== 'function') return;
      stream.getTracks().forEach((t) => {
        try { t.stop(); } catch { /* noop */ }
      });
    },

    _stopReceiptPickerStream() {
      if (this.receiptPickerDlg._stream) {
        this._stopStream(this.receiptPickerDlg._stream);
        this.receiptPickerDlg._stream = null;
      }
      const video = this.$refs?.receiptPickerVideo;
      if (video && video.srcObject) video.srcObject = null;
      this.receiptPickerDlg.cameraPreviewActive = false;
    },

    _stopReceiptCameraStream() {
      if (this.receiptCameraDlg._stream) {
        this._stopStream(this.receiptCameraDlg._stream);
        this.receiptCameraDlg._stream = null;
      }
      const video = this.$refs?.receiptCameraVideo;
      if (video && video.srcObject) video.srcObject = null;
      this.receiptCameraDlg.torchOn = false;
      this.receiptCameraDlg.torchSupported = false;
    },

    _bindReceiptCameraVisibility() {
      if (this._rcVisHandler) return;
      this._rcVisHandler = () => {
        if (document.visibilityState === 'hidden') {
          this._stopReceiptCameraStream();
          this._stopReceiptPickerStream();
        }
      };
      document.addEventListener('visibilitychange', this._rcVisHandler);
    },

    _unbindReceiptCameraVisibility() {
      if (!this._rcVisHandler) return;
      if (!this.receiptPickerDlg.open && !this.receiptCameraDlg.open) {
        document.removeEventListener('visibilitychange', this._rcVisHandler);
        this._rcVisHandler = null;
      }
    },

    _appendFilesToReceiptPicker(files) {
      const list = Array.from(files || []).filter(Boolean);
      if (list.length === 0) return;
      let nextOrder = this.receiptPickerDlg.items.filter((it) => it.selected).length;
      const newItems = list.map((file, idx) => {
        nextOrder += 1;
        return {
          uid: `pk-${Date.now()}-${idx}-${Math.random().toString(36).slice(2, 7)}`,
          previewUrl: URL.createObjectURL(file),
          file,
          selected: true,
          order: nextOrder,
          doc_type: 'AUTO',
          doc_type_custom: '',
          note: '',
          rotation_deg: 0,
        };
      });
      this.receiptPickerDlg.items = [...this.receiptPickerDlg.items, ...newItems];
    },

    async _startReceiptPickerPreview() {
      this._stopReceiptPickerStream();
      this.receiptPickerDlg.cameraError = '';
      if (!navigator?.mediaDevices?.getUserMedia) {
        this.receiptPickerDlg.cameraError = mapCameraErrorMessage(new Error('NoMediaDevices'));
        return;
      }
      try {
        const stream = await navigator.mediaDevices.getUserMedia({
          video: { facingMode: 'environment' },
          audio: false,
        });
        if (!this.receiptPickerDlg.open || this.receiptCameraDlg.open) {
          this._stopStream(stream);
          return;
        }
        this.receiptPickerDlg._stream = stream;
        this.receiptPickerDlg.cameraPreviewActive = true;
        this.$nextTick(() => {
          const video = this.$refs?.receiptPickerVideo;
          if (video && this.receiptPickerDlg._stream === stream) {
            video.srcObject = stream;
            video.play?.().catch(() => {});
          }
        });
      } catch (err) {
        this.receiptPickerDlg.cameraPreviewActive = false;
        this.receiptPickerDlg.cameraError = mapCameraErrorMessage(err);
      }
    },

    openReceiptPicker(mode = 'draft') {
      this._revokeReceiptDraftUrls(
        (this.receiptPickerDlg.items || []).map((it) => ({ photo_url: it.previewUrl, _isBlobUrl: true }))
      );
      this.receiptPickerDlg.mode = mode === 'append' ? 'append' : 'draft';
      this.receiptPickerDlg.items = [];
      this.receiptPickerDlg.loadingFiles = false;
      this.receiptPickerDlg.cameraError = '';
      this.receiptPickerDlg._handingOff = false;
      this.receiptPickerDlg.open = true;
      this._bindReceiptCameraVisibility();
      this.openDialog('receiptPickerDialog');
      this.$nextTick(() => this._startReceiptPickerPreview());
    },

    closeReceiptPicker() {
      this.closeDialog('receiptPickerDialog');
    },

    onReceiptPickerClose() {
      this._stopReceiptPickerStream();
      if (!this.receiptPickerDlg._handingOff) {
        this._revokeReceiptDraftUrls(
          (this.receiptPickerDlg.items || []).map((it) => ({ photo_url: it.previewUrl, _isBlobUrl: true }))
        );
      } else {
        const unselected = (this.receiptPickerDlg.items || []).filter((it) => !it.selected);
        this._revokeReceiptDraftUrls(
          unselected.map((it) => ({ photo_url: it.previewUrl, _isBlobUrl: true }))
        );
      }
      this.receiptPickerDlg.open = false;
      this.receiptPickerDlg.items = [];
      this.receiptPickerDlg._handingOff = false;
      this._unbindReceiptCameraVisibility();
    },

    toggleReceiptPickerItem(uid) {
      this.receiptPickerDlg.items = togglePickerSelectionOrder(this.receiptPickerDlg.items, uid);
    },

    triggerReceiptPickerFileInput() {
      const input = this.$refs?.receiptFilePicker;
      if (!input) return;
      input.value = '';
      input.click();
    },

    triggerReceiptNativeCameraInput() {
      const input = this.$refs?.receiptNativeCameraInput;
      if (!input) return;
      input.value = '';
      input.click();
    },

    handleReceiptNativeCameraSelection(event) {
      const files = Array.from(event?.target?.files || []);
      if (files.length === 0) return;
      this._appendFilesToReceiptPicker(files);
      if (this.receiptCameraDlg.open) {
        this.closeReceiptCamera();
      }
    },

    async confirmReceiptPickerSelection() {
      const selected = (this.receiptPickerDlg.items || [])
        .filter((it) => it.selected)
        .sort((a, b) => (a.order || 0) - (b.order || 0));
      if (selected.length === 0) {
        this.receiptPickerDlg._handingOff = false;
        return;
      }

      const mapped = selected.map((it, idx) => ({
        id: '',
        _localId: `draft-${Date.now()}-${idx}-${Math.random().toString(36).slice(2, 7)}`,
        _file: it.file,
        _isBlobUrl: true,
        _uploadFailed: false,
        photo_url: it.previewUrl,
        doc_type: it.doc_type || 'AUTO',
        doc_type_custom: it.doc_type_custom || '',
        note: it.note || '',
        rotation_deg: normalizeRotationDeg(it.rotation_deg || 0),
      }));

      this.receiptPickerDlg._handingOff = true;
      const mode = this.receiptPickerDlg.mode;
      try {
        this.closeReceiptPicker();
      } catch (err) {
        this.receiptPickerDlg._handingOff = false;
        throw err;
      }

      if (mode === 'append' && this.receiptViewerDlg.open) {
        const startIdx = this.receiptViewerDlg.photos.length;
        this.receiptViewerDlg.photos.push(...mapped);
        this.receiptViewerDlg.activeIndex = startIdx;
        this.receiptViewerDlg.zoom = 1;
        this.receiptViewerDlg.panX = 0;
        this.receiptViewerDlg.panY = 0;
        this.receiptViewerDlg.error = '';
        if (this.receiptViewerDlg.mode === 'existing' && this.receiptViewerDlg.purchaseId && this.dataSource === 'api') {
          await this._uploadPendingReceiptPhotos(this.receiptViewerDlg.purchaseId);
        }
        return;
      }

      this._revokeReceiptDraftUrls(this.receiptViewerDlg.photos);
      this._resetReceiptGestureState();
      this.receiptViewerDlg = {
        ...this.receiptViewerDlg,
        open: true,
        mode: 'draft',
        purchaseId: '',
        photos: mapped,
        activeIndex: 0,
        zoom: 1,
        panX: 0,
        panY: 0,
        natW: 0,
        natH: 0,
        expenseCategory: this.receiptStickyExpenseCategory || 'UNSET',
        paymentStatus: 'UNKNOWN',
        affectStock: this.receiptStickyAffectStock !== false,
        supplierId: '',
        purchaseDate: toLocalDateKey(new Date()),
        saving: false,
        statusText: '',
        menuOpen: false,
        confirmDeleteId: '',
        error: '',
        qualityWarning: '',
        reopenPickerAfterClose: false,
        pendingAppend: false,
      };
      this.openDialog('receiptViewerDialog');
      this._bindReceiptViewerResize();
      this.$nextTick(() => this._measureReceiptStage());
    },

    async _startReceiptCameraStream() {
      this._stopReceiptCameraStream();
      this.receiptCameraDlg.error = '';
      if (!navigator?.mediaDevices?.getUserMedia) {
        this.receiptCameraDlg.error = mapCameraErrorMessage(new Error('NoMediaDevices'));
        return;
      }
      try {
        const stream = await acquireReceiptCameraStream(
          navigator.mediaDevices,
          this.receiptCameraDlg.facingMode,
          this.receiptCameraDlg.selectedDeviceId
        );
        if (!this.receiptCameraDlg.open) {
          this._stopStream(stream);
          return;
        }
        this.receiptCameraDlg._stream = stream;
        const videoTrack = stream.getVideoTracks?.()[0] || null;
        this.receiptCameraDlg.torchSupported = supportsTorchTrack(videoTrack);
        this.receiptCameraDlg.torchOn = false;
        void applyContinuousFocusIfSupported(videoTrack);
        if (typeof navigator.mediaDevices.enumerateDevices === 'function') {
          navigator.mediaDevices.enumerateDevices().then((devices) => {
            if (this.receiptCameraDlg._stream !== stream) return;
            const back = (devices || []).filter(
              (d) => d.kind === 'videoinput' && d.label && /back|rear|environment/i.test(d.label)
            );
            this.receiptCameraDlg.backCameras = back;
          }).catch(() => {});
        }
        this.$nextTick(() => {
          const video = this.$refs?.receiptCameraVideo;
          if (video && this.receiptCameraDlg._stream === stream) {
            video.srcObject = stream;
            video.play?.().catch(() => {});
          }
        });
      } catch (err) {
        this.receiptCameraDlg.error = mapCameraErrorMessage(err);
      }
    },

    openReceiptCamera() {
      this._stopReceiptPickerStream();
      this.receiptCameraDlg.open = true;
      this.receiptCameraDlg.error = '';
      this.receiptCameraDlg.capturing = false;
      this.receiptCameraDlg.flashPulse = false;
      this._bindReceiptCameraVisibility();
      this.openDialog('receiptCameraDialog');
      this.$nextTick(() => this._startReceiptCameraStream());
    },

    closeReceiptCamera() {
      this.closeDialog('receiptCameraDialog');
    },

    onReceiptCameraClose() {
      this._stopReceiptCameraStream();
      this.receiptCameraDlg.open = false;
      this.receiptCameraDlg.capturing = false;
      this.receiptCameraDlg.flashPulse = false;
      if (this.receiptPickerDlg.open && !this.receiptPickerDlg._handingOff) {
        this.$nextTick(() => this._startReceiptPickerPreview());
      }
      this._unbindReceiptCameraVisibility();
    },

    async switchReceiptCameraLens() {
      const list = this.receiptCameraDlg.backCameras || [];
      if (list.length < 2) return;
      const curIdx = list.findIndex((d) => d.deviceId === this.receiptCameraDlg.selectedDeviceId);
      const next = list[(curIdx + 1) % list.length];
      this.receiptCameraDlg.selectedDeviceId = next?.deviceId || '';
      await this._startReceiptCameraStream();
    },

    openNativeReceiptCamera() {
      this.closeReceiptCamera();
      this.$nextTick(() => {
        const input = this.$refs?.receiptNativeCameraInput;
        if (input) {
          input.value = '';
          input.click();
        }
      });
    },

    async toggleReceiptCameraFacing() {
      this.receiptCameraDlg.facingMode =
        this.receiptCameraDlg.facingMode === 'environment' ? 'user' : 'environment';
      await this._startReceiptCameraStream();
    },

    toggleReceiptCameraGrid() {
      this.receiptCameraDlg.gridOn = !this.receiptCameraDlg.gridOn;
    },

    async toggleReceiptCameraTorch() {
      const track = this.receiptCameraDlg._stream?.getVideoTracks?.()[0];
      if (!track || !this.receiptCameraDlg.torchSupported) return;
      const next = !this.receiptCameraDlg.torchOn;
      try {
        await track.applyConstraints({ advanced: [{ torch: next }] });
        this.receiptCameraDlg.torchOn = next;
      } catch {
        this.receiptCameraDlg.torchSupported = false;
        this.receiptCameraDlg.torchOn = false;
      }
    },

    async captureReceiptCameraPhoto() {
      if (this.receiptCameraDlg.capturing) return;
      const video = this.$refs?.receiptCameraVideo;
      const videoTrack = this.receiptCameraDlg._stream?.getVideoTracks?.()[0] || null;
      const canCaptureVideo = Boolean(video && video.videoWidth && video.videoHeight);
      const canCaptureTrack = Boolean(
        typeof window !== 'undefined' &&
        typeof window.ImageCapture === 'function' &&
        videoTrack?.readyState === 'live'
      );
      if (!canCaptureVideo && !canCaptureTrack) return;

      this.receiptCameraDlg.capturing = true;
      this.receiptCameraDlg.flashPulse = true;
      setTimeout(() => { this.receiptCameraDlg.flashPulse = false; }, 140);

      try {
        const rawBlob = await captureReceiptBlobFromTrackOrVideo(videoTrack, video);
        if (!rawBlob) return;

        let finalFile;
        try {
          const compressed = await compressReceiptImageToWebp(rawBlob);
          if (compressed && compressed.blob) {
            finalFile = new File([compressed.blob], `nota-${Date.now()}.webp`, {
              type: compressed.blob.type || 'image/webp',
            });
          } else {
            finalFile = new File([rawBlob], `nota-${Date.now()}.jpg`, { type: 'image/jpeg' });
          }
        } catch {
          finalFile = new File([rawBlob], `nota-${Date.now()}.jpg`, { type: 'image/jpeg' });
        }

        this._appendFilesToReceiptPicker([finalFile]);
      } finally {
        this.receiptCameraDlg.capturing = false;
      }
    },

    async finishReceiptCameraToViewer() {
      if (this.receiptPickerSelectedCount === 0) return;
      this.receiptPickerDlg._handingOff = true;
      this.closeReceiptCamera();
      await this.confirmReceiptPickerSelection();
    },

    openReceiptFilePicker(mode = 'draft', purchase = null) {
      const input = this.$refs?.receiptFilePicker;
      if (!input) {
        this.openPurchaseDialog(purchase);
        return;
      }
      this.receiptViewerDlg.pendingAppend = mode === 'append';
      if (mode === 'existing' && purchase?.id) {
        this.receiptViewerDlg.purchaseId = purchase.id;
      }
      input.value = '';
      input.click();
    },

    async handleReceiptFileSelection(event) {
      const files = Array.from(event?.target?.files || []);
      if (files.length === 0) {
        this.receiptViewerDlg.pendingAppend = false;
        return;
      }
      if (this.receiptPickerDlg.open) {
        this._appendFilesToReceiptPicker(files);
        if (this.receiptCameraDlg.open) {
          this.closeReceiptCamera();
        }
        return;
      }
      const isAppend = this.receiptViewerDlg.open && this.receiptViewerDlg.pendingAppend;
      this.receiptViewerDlg.pendingAppend = false;

      const newItems = files.map((file, idx) => ({
        id: '',
        _localId: `draft-${Date.now()}-${idx}-${Math.random().toString(36).slice(2, 7)}`,
        _file: file,
        _isBlobUrl: true,
        _uploadFailed: false,
        photo_url: URL.createObjectURL(file),
        doc_type: 'AUTO',
        doc_type_custom: '',
        note: '',
        rotation_deg: 0,
      }));

      if (isAppend) {
        const startIdx = this.receiptViewerDlg.photos.length;
        this.receiptViewerDlg.photos.push(...newItems);
        this.receiptViewerDlg.activeIndex = startIdx;
        this.receiptViewerDlg.zoom = 1;
        this.receiptViewerDlg.panX = 0;
        this.receiptViewerDlg.panY = 0;
        this.receiptViewerDlg.error = '';
        if (this.receiptViewerDlg.mode === 'existing' && this.receiptViewerDlg.purchaseId && this.dataSource === 'api') {
          await this._uploadPendingReceiptPhotos(this.receiptViewerDlg.purchaseId);
        }
        return;
      }

      this._revokeReceiptDraftUrls(this.receiptViewerDlg.photos);
      this._resetReceiptGestureState();
      this.receiptViewerDlg = {
        ...this.receiptViewerDlg,
        open: true,
        mode: 'draft',
        purchaseId: '',
        photos: newItems,
        activeIndex: 0,
        zoom: 1,
        panX: 0,
        panY: 0,
        natW: 0,
        natH: 0,
        expenseCategory: this.receiptStickyExpenseCategory || 'UNSET',
        paymentStatus: 'UNKNOWN',
        affectStock: this.receiptStickyAffectStock !== false,
        supplierId: '',
        purchaseDate: toLocalDateKey(new Date()),
        saving: false,
        statusText: '',
        menuOpen: false,
        confirmDeleteId: '',
        error: '',
        qualityWarning: '',
        reopenPickerAfterClose: false,
        pendingAppend: false,
      };
      this.openDialog('receiptViewerDialog');
      this._bindReceiptViewerResize();
      this.$nextTick(() => this._measureReceiptStage());
    },

    openReceiptViewerForPurchase(purchase) {
      if (!purchase || !purchase.id) return;
      const rawPhotos = Array.isArray(purchase.photos) && purchase.photos.length > 0
        ? purchase.photos
        : purchase.receipt_photo_url
          ? [{
              id: '',
              photo_url: purchase.receipt_photo_url,
              doc_type: 'AUTO',
              doc_type_custom: '',
              note: purchase.notes || '',
              rotation_deg: 0,
            }]
          : [];
      if (rawPhotos.length === 0) {
        this.openPurchaseDialog(purchase);
        return;
      }
      this._revokeReceiptDraftUrls(this.receiptViewerDlg.photos);
      this._resetReceiptGestureState();
      this.receiptViewerDlg = {
        ...this.receiptViewerDlg,
        open: true,
        mode: 'existing',
        purchaseId: purchase.id,
        photos: rawPhotos.map((ph, idx) => ({
          id: ph.id || '',
          _localId: ph.id || `ex-${idx}`,
          _file: null,
          _isBlobUrl: false,
          _uploadFailed: false,
          photo_url: ph.photo_url || '',
          doc_type: ph.doc_type || 'AUTO',
          doc_type_custom: ph.doc_type_custom || '',
          note: ph.note || '',
          rotation_deg: normalizeRotationDeg(ph.rotation_deg || 0),
        })),
        activeIndex: 0,
        zoom: 1,
        panX: 0,
        panY: 0,
        natW: 0,
        natH: 0,
        expenseCategory: purchase.expense_category || 'UNSET',
        paymentStatus: purchase.payment_status || 'UNKNOWN',
        affectStock: purchase.affect_stock !== false,
        purchaseDate: purchase.purchase_date || toLocalDateKey(new Date()),
        saving: false,
        statusText: 'Tersimpan',
        menuOpen: false,
        confirmDeleteId: '',
        error: '',
        reopenPickerAfterClose: false,
        pendingAppend: false,
      };
      this.openDialog('receiptViewerDialog');
      this._bindReceiptViewerResize();
      this.$nextTick(() => this._measureReceiptStage());
    },

    closeReceiptViewer() {
      this.closeDialog('receiptViewerDialog');
    },

    onReceiptViewerClose() {
      const reopen = Boolean(this.receiptViewerDlg.reopenPickerAfterClose);
      this._revokeReceiptDraftUrls(this.receiptViewerDlg.photos);
      this._unbindReceiptViewerResize();
      this._resetReceiptGestureState();
      this.receiptViewerDlg.open = false;
      this.receiptViewerDlg.menuOpen = false;
      this.receiptViewerDlg.confirmDeleteId = '';
      this.receiptViewerDlg.error = '';
      this.receiptViewerDlg.reopenPickerAfterClose = false;
      this.receiptViewerDlg.photos = [];
      if (reopen) {
        this.$nextTick(() => this.openReceiptFilePicker('draft'));
      }
    },

    onReceiptImgLoad(event) {
      const img = event?.target;
      if (!img) return;
      const natW = img.naturalWidth || 0;
      const natH = img.naturalHeight || 0;
      this.receiptViewerDlg.natW = natW;
      this.receiptViewerDlg.natH = natH;
      this.receiptViewerDlg.qualityWarning = this._evaluateReceiptPhotoQuality(img, natW, natH);
      this._measureReceiptStage();
    },

    _evaluateReceiptPhotoQuality(img, natW, natH) {
      if (natW > 0 && natH > 0 && Math.min(natW, natH) < 800) {
        return 'Resolusi foto rendah (<800px) — pastikan teks nota terbaca.';
      }
      try {
        const canvas = document.createElement('canvas');
        const size = 160;
        canvas.width = size;
        canvas.height = size;
        const ctx = canvas.getContext('2d', { willReadFrequently: true });
        if (!ctx) return '';
        ctx.drawImage(img, 0, 0, size, size);
        const data = ctx.getImageData(0, 0, size, size).data;
        let sum = 0;
        let clipped = 0;
        const total = data.length / 4;
        for (let i = 0; i < data.length; i += 4) {
          const lum = 0.299 * data[i] + 0.587 * data[i + 1] + 0.114 * data[i + 2];
          sum += lum;
          if (lum > 248) clipped += 1;
        }
        const avg = sum / total;
        if (avg < 45) return 'Foto terlalu gelap — coba nyalakan lampu atau pindah ke tempat terang.';
        if (avg > 235 || clipped / total > 0.45) return 'Foto terlalu silau — hindari pantulan cahaya langsung.';
      } catch {
        // Non-blocking: ignore tainted canvas / cross-origin image errors
      }
      return '';
    },

    selectReceiptPhoto(index) {
      const photos = this.receiptViewerDlg.photos;
      if (!Array.isArray(photos) || photos.length === 0) return;
      const next = Math.max(0, Math.min(photos.length - 1, Number(index) || 0));
      if (next === this.receiptViewerDlg.activeIndex) return;
      this.receiptViewerDlg.activeIndex = next;
      this.receiptViewerDlg.zoom = 1;
      this.receiptViewerDlg.panX = 0;
      this.receiptViewerDlg.panY = 0;
      this.receiptViewerDlg.confirmDeleteId = '';
      this.receiptViewerDlg.error = '';
      this.receiptViewerDlg.qualityWarning = '';
    },

    resetReceiptZoom() {
      this.receiptViewerDlg.zoom = 1;
      this.receiptViewerDlg.panX = 0;
      this.receiptViewerDlg.panY = 0;
    },

    onReceiptPointerDown(event) {
      if (!this._rvPointers) this._rvPointers = new Map();
      this._rvPointers.set(event.pointerId, { x: event.clientX, y: event.clientY });
      if (typeof event.currentTarget?.setPointerCapture === 'function') {
        try { event.currentTarget.setPointerCapture(event.pointerId); } catch {}
      }
      if (this._rvPointers.size === 2) {
        const pts = Array.from(this._rvPointers.values());
        this._rvPinchStartDist = Math.hypot(pts[1].x - pts[0].x, pts[1].y - pts[0].y) || 1;
        this._rvPinchStartZoom = this.receiptViewerDlg.zoom || 1;
      } else if (this._rvPointers.size === 1) {
        this._rvDragStartX = event.clientX;
        this._rvDragStartY = event.clientY;
        this._rvPanStartX = this.receiptViewerDlg.panX || 0;
        this._rvPanStartY = this.receiptViewerDlg.panY || 0;
        this._rvSwipeStartX = event.clientX;
        this._rvSwipeStartY = event.clientY;
      }
    },

    onReceiptPointerMove(event) {
      if (!this._rvPointers || !this._rvPointers.has(event.pointerId)) return;
      this._rvPointers.set(event.pointerId, { x: event.clientX, y: event.clientY });
      if (this._rvPointers.size === 2) {
        const pts = Array.from(this._rvPointers.values());
        const dist = Math.hypot(pts[1].x - pts[0].x, pts[1].y - pts[0].y);
        if (this._rvPinchStartDist > 0) {
          this.receiptViewerDlg.zoom = clampViewerZoom(this._rvPinchStartZoom * (dist / this._rvPinchStartDist));
        }
      } else if (this._rvPointers.size === 1 && (this.receiptViewerDlg.zoom || 1) > 1) {
        this.receiptViewerDlg.panX = this._rvPanStartX + (event.clientX - this._rvDragStartX);
        this.receiptViewerDlg.panY = this._rvPanStartY + (event.clientY - this._rvDragStartY);
      }
    },

    onReceiptPointerUp(event) {
      if (!this._rvPointers) return;
      const wasSingle = this._rvPointers.size === 1;
      this._rvPointers.delete(event.pointerId);
      if (wasSingle && (this.receiptViewerDlg.zoom || 1) === 1) {
        const dx = event.clientX - this._rvSwipeStartX;
        const dy = event.clientY - this._rvSwipeStartY;
        if (Math.abs(dx) > 55 && Math.abs(dx) > Math.abs(dy) * 1.4) {
          const step = dx < 0 ? 1 : -1;
          this.selectReceiptPhoto(this.receiptViewerDlg.activeIndex + step);
        }
      }
    },

    onReceiptDoubleClick() {
      if ((this.receiptViewerDlg.zoom || 1) > 1) {
        this.resetReceiptZoom();
      } else {
        this.receiptViewerDlg.zoom = 2.5;
      }
    },

    onReceiptWheel(event) {
      const delta = event.deltaY < 0 ? 0.25 : -0.25;
      const next = clampViewerZoom((this.receiptViewerDlg.zoom || 1) + delta);
      this.receiptViewerDlg.zoom = next;
      if (next === 1) {
        this.receiptViewerDlg.panX = 0;
        this.receiptViewerDlg.panY = 0;
      }
    },

    async rotateActiveReceiptPhoto(delta = 90) {
      const photo = this.activeReceiptPhoto;
      if (!photo) return;
      const prevDeg = normalizeRotationDeg(photo.rotation_deg || 0);
      const nextDeg = normalizeRotationDeg(prevDeg + delta);
      photo.rotation_deg = nextDeg;
      this.receiptViewerDlg.panX = 0;
      this.receiptViewerDlg.panY = 0;
      this.receiptViewerDlg.error = '';

      if (this.receiptViewerDlg.mode === 'existing' && photo.id && this.receiptViewerDlg.purchaseId && this.dataSource === 'api') {
        this.receiptViewerDlg.statusText = 'Menyimpan...';
        try {
          await apiClient.updatePurchasePhoto(
            this.receiptViewerDlg.purchaseId,
            photo.id,
            buildPhotoPatchPayload({ rotation_deg: nextDeg })
          );
          this._syncPurchasePhotoLocal(this.receiptViewerDlg.purchaseId, photo.id, { rotation_deg: nextDeg });
          this.receiptViewerDlg.statusText = 'Tersimpan';
        } catch (err) {
          photo.rotation_deg = prevDeg;
          this.receiptViewerDlg.statusText = '';
          this.receiptViewerDlg.error = err?.message || 'Gagal menyimpan rotasi.';
        }
      }
    },

    async updateActivePhotoMeta(patch) {
      const photo = this.activeReceiptPhoto;
      if (!photo) return;
      const cleanPatch = buildPhotoPatchPayload(patch);
      if (Object.keys(cleanPatch).length === 0) return;
      const prev = {
        doc_type: photo.doc_type,
        doc_type_custom: photo.doc_type_custom,
        note: photo.note,
      };
      Object.assign(photo, cleanPatch);
      this.receiptViewerDlg.error = '';

      if (this.receiptViewerDlg.mode === 'existing' && photo.id && this.receiptViewerDlg.purchaseId && this.dataSource === 'api') {
        this.receiptViewerDlg.statusText = 'Menyimpan...';
        try {
          await apiClient.updatePurchasePhoto(this.receiptViewerDlg.purchaseId, photo.id, cleanPatch);
          this._syncPurchasePhotoLocal(this.receiptViewerDlg.purchaseId, photo.id, cleanPatch);
          this.receiptViewerDlg.statusText = 'Tersimpan';
        } catch (err) {
          Object.assign(photo, prev);
          this.receiptViewerDlg.statusText = '';
          this.receiptViewerDlg.error = err?.message || 'Gagal menyimpan catatan foto.';
        }
      }
    },

    async updateViewerPurchaseMeta(patch) {
      if (!patch || typeof patch !== 'object') return;
      if (patch.expense_category !== undefined) {
        this.receiptViewerDlg.expenseCategory = patch.expense_category;
        this.receiptStickyExpenseCategory = patch.expense_category;
      }
      if (patch.payment_status !== undefined) {
        this.receiptViewerDlg.paymentStatus = patch.payment_status;
      }
      if (patch.affect_stock !== undefined) {
        this.receiptViewerDlg.affectStock = Boolean(patch.affect_stock);
        this.receiptStickyAffectStock = Boolean(patch.affect_stock);
      }
      if (patch.supplier_id !== undefined) {
        this.receiptViewerDlg.supplierId = patch.supplier_id || '';
      }

      if (this.receiptViewerDlg.mode === 'existing' && this.receiptViewerDlg.purchaseId && this.dataSource === 'api') {
        this.receiptViewerDlg.statusText = 'Menyimpan...';
        this.receiptViewerDlg.error = '';
        try {
          const updated = await apiClient.updatePurchase(this.receiptViewerDlg.purchaseId, patch);
          if (updated && updated.id) {
            this._upsertPurchaseLocal(updated);
          }
          this.receiptViewerDlg.statusText = 'Tersimpan';
        } catch (err) {
          this.receiptViewerDlg.statusText = '';
          this.receiptViewerDlg.error = err?.message || 'Gagal memperbarui nota.';
        }
      }
    },

    _syncPurchasePhotoLocal(purchaseId, photoId, patch) {
      const idx = this.purchases.findIndex((p) => p.id === purchaseId);
      if (idx === -1) return;
      const p = this.purchases[idx];
      if (!Array.isArray(p.photos)) return;
      const phIdx = p.photos.findIndex((ph) => ph.id === photoId);
      if (phIdx !== -1) {
        Object.assign(p.photos[phIdx], patch);
      }
    },

    async _prepareReceiptUploadBlob(file) {
      const isWebp = String(file?.type || '').toLowerCase() === 'image/webp'
        || /\.webp$/i.test(String(file?.name || ''));
      if (file && isWebp && file.size > 0 && file.size <= MAX_RECEIPT_BYTES) {
        return { blob: file, filename: file.name || 'nota.webp' };
      }
      try {
        const compressed = await compressReceiptImageToWebp(file);
        if (compressed?.blob) {
          return { blob: compressed.blob, filename: compressed.label || 'nota.webp' };
        }
        const res = await fetch(compressed.dataUrl);
        return { blob: await res.blob(), filename: compressed.label || 'nota.webp' };
      } catch {
        if (file && file.size <= MAX_RECEIPT_BYTES) {
          return { blob: file, filename: file.name || 'nota.jpg' };
        }
        throw new Error('Ukuran gambar melebihi batas maksimal 2 MB.');
      }
    },

    async _uploadPendingReceiptPhotos(purchaseId) {
      let failedCount = 0;
      for (let i = 0; i < this.receiptViewerDlg.photos.length; i += 1) {
        const item = this.receiptViewerDlg.photos[i];
        if (!item || item.id || !item._file) continue;
        this.receiptViewerDlg.statusText = `Mengunggah ${i + 1}/${this.receiptViewerDlg.photos.length}...`;
        try {
          const { blob, filename } = await this._prepareReceiptUploadBlob(item._file);
          const fd = new FormData();
          fd.append('file', blob, filename);
          if (item.doc_type) fd.append('doc_type', item.doc_type);
          if (item.doc_type_custom) fd.append('doc_type_custom', item.doc_type_custom);
          if (item.note) fd.append('note', item.note);
          fd.append('rotation_deg', String(normalizeRotationDeg(item.rotation_deg || 0)));
          const savedPhoto = await apiClient.addPurchasePhoto(purchaseId, fd);
          item.id = savedPhoto?.id || item.id;
          if (savedPhoto?.photo_url) {
            if (item._isBlobUrl) revokeBlobUrl(item.photo_url);
            item.photo_url = savedPhoto.photo_url;
            item._isBlobUrl = false;
          }
          item._uploadFailed = false;
        } catch (err) {
          item._uploadFailed = true;
          failedCount += 1;
          this.receiptViewerDlg.error = err?.message || `Foto #${i + 1} gagal diunggah. Coba simpan ulang.`;
        }
      }
      return failedCount;
    },

    async saveDraftReceiptSession(andNew = false) {
      if (this.receiptViewerDlg.saving) return;
      this.receiptViewerDlg.saving = true;
      this.receiptViewerDlg.error = '';
      this.receiptViewerDlg.menuOpen = false;
      this.receiptStickyExpenseCategory = this.receiptViewerDlg.expenseCategory || 'UNSET';
      this.receiptStickyAffectStock = this.receiptViewerDlg.affectStock !== false;

      try {
        if (this.dataSource !== 'api') {
          const localId = this.receiptViewerDlg.purchaseId || `local-pur-${Date.now()}`;
          const localPurchase = {
            id: localId,
            supplier_id: this.receiptViewerDlg.supplierId || null,
            invoice_no: '',
            purchase_date: this.receiptViewerDlg.purchaseDate || toLocalDateKey(new Date()),
            payment_status: this.receiptViewerDlg.paymentStatus || 'UNKNOWN',
            expense_category: this.receiptViewerDlg.expenseCategory || 'UNSET',
            affect_stock: this.receiptViewerDlg.affectStock !== false,
            status: this.receiptViewerDlg.supplierId ? 'COMPLETED' : 'NEEDS_SUPPLIER',
            receipt_photo_url: this.receiptViewerDlg.photos[0]?.photo_url || '',
            photos: this.receiptViewerDlg.photos.map((ph, idx) => ({
              id: ph.id || `local-ph-${Date.now()}-${idx}`,
              photo_url: ph.photo_url,
              doc_type: ph.doc_type || 'AUTO',
              doc_type_custom: ph.doc_type_custom || '',
              note: ph.note || '',
              rotation_deg: normalizeRotationDeg(ph.rotation_deg || 0),
            })),
            items: [],
            total_amount: 0,
            created_at: new Date().toISOString(),
          };
          this._upsertPurchaseLocal(localPurchase);
          this.pushToast('Nota tersimpan');
          this.receiptViewerDlg.reopenPickerAfterClose = Boolean(andNew);
          this.closeReceiptViewer();
          return;
        }

        let purchaseId = this.receiptViewerDlg.purchaseId;
        if (!purchaseId) {
          this.receiptViewerDlg.statusText = 'Membuat nota...';
          const created = await apiClient.createPurchase({
            supplier_id: this.receiptViewerDlg.supplierId || null,
            invoice_no: '',
            purchase_date: this.receiptViewerDlg.purchaseDate || toLocalDateKey(new Date()),
            payment_status: this.receiptViewerDlg.paymentStatus || 'UNKNOWN',
            expense_category: this.receiptViewerDlg.expenseCategory || 'UNSET',
            affect_stock: this.receiptViewerDlg.affectStock !== false,
            items: [],
          });
          purchaseId = created?.id || '';
          if (!purchaseId) throw new Error('Gagal membuat nota baru.');
          this.receiptViewerDlg.purchaseId = purchaseId;
          this._upsertPurchaseLocal(created);
        }

        const failedCount = await this._uploadPendingReceiptPhotos(purchaseId);
        if (failedCount > 0) {
          this.receiptViewerDlg.statusText = `${failedCount} foto gagal`;
          return;
        }

        const updated = this.purchases.find((p) => p.id === purchaseId);
        if (updated) {
          const prevById = new Map(
            (Array.isArray(updated.photos) ? updated.photos : [])
              .filter((prev) => prev && prev.id)
              .map((prev) => [prev.id, prev]),
          );
          updated.photos = this.receiptViewerDlg.photos.map((ph) => {
            const prev = ph.id ? prevById.get(ph.id) : null;
            return {
              ...prev,
              id: ph.id,
              photo_url: ph.photo_url,
              doc_type: ph.doc_type || 'AUTO',
              doc_type_custom: ph.doc_type_custom || '',
              note: ph.note || '',
              rotation_deg: normalizeRotationDeg(ph.rotation_deg || 0),
            };
          });
          if (!updated.receipt_photo_url && updated.photos[0]?.photo_url) {
            updated.receipt_photo_url = updated.photos[0].photo_url;
          }
        }
        this.pushToast('Nota tersimpan');
        this.receiptViewerDlg.reopenPickerAfterClose = Boolean(andNew);
        this.closeReceiptViewer();
      } catch (err) {
        this.receiptViewerDlg.statusText = '';
        this.receiptViewerDlg.error = err?.message || 'Gagal menyimpan nota.';
      } finally {
        this.receiptViewerDlg.saving = false;
      }
    },

    async splitActiveReceiptPhoto() {
      const photo = this.activeReceiptPhoto;
      if (!photo || !photo.id || this.receiptViewerDlg.photos.length <= 1) return;
      if (this.dataSource !== 'api') return;
      this.receiptViewerDlg.saving = true;
      this.receiptViewerDlg.error = '';
      try {
        const res = await apiClient.splitPurchasePhoto(this.receiptViewerDlg.purchaseId, photo.id);
        if (res?.source_purchase) this._upsertPurchaseLocal(res.source_purchase);
        if (res?.new_purchase) this._upsertPurchaseLocal(res.new_purchase);
        this.receiptViewerDlg.photos = this.receiptViewerDlg.photos.filter((ph) => ph.id !== photo.id);
        this.receiptViewerDlg.activeIndex = Math.max(0, this.receiptViewerDlg.activeIndex - 1);
        this.receiptViewerDlg.menuOpen = false;
        this.pushToast('Dipisahkan ke nota baru');
      } catch (err) {
        this.receiptViewerDlg.error = err?.message || 'Gagal memisahkan foto.';
      } finally {
        this.receiptViewerDlg.saving = false;
      }
    },

    async deleteActiveReceiptPhoto() {
      const photo = this.activeReceiptPhoto;
      if (!photo) return;
      this.receiptViewerDlg.error = '';
      if (this.receiptViewerDlg.mode === 'existing' && photo.id && this.dataSource === 'api') {
        this.receiptViewerDlg.saving = true;
        try {
          await apiClient.deletePurchasePhoto(this.receiptViewerDlg.purchaseId, photo.id);
          const idx = this.purchases.findIndex((p) => p.id === this.receiptViewerDlg.purchaseId);
          if (idx !== -1 && Array.isArray(this.purchases[idx].photos)) {
            this.purchases[idx].photos = this.purchases[idx].photos.filter((ph) => ph.id !== photo.id);
          }
        } catch (err) {
          this.receiptViewerDlg.saving = false;
          this.receiptViewerDlg.error = err?.message || 'Gagal menghapus foto.';
          return;
        }
        this.receiptViewerDlg.saving = false;
      } else if (photo._isBlobUrl) {
        revokeBlobUrl(photo.photo_url);
      }

      const nextPhotos = this.receiptViewerDlg.photos.filter((ph) => ph !== photo);
      this.receiptViewerDlg.photos = nextPhotos;
      this.receiptViewerDlg.confirmDeleteId = '';
      this.receiptViewerDlg.menuOpen = false;
      if (nextPhotos.length === 0) {
        this.closeReceiptViewer();
      } else {
        this.receiptViewerDlg.activeIndex = Math.min(this.receiptViewerDlg.activeIndex, nextPhotos.length - 1);
        this.resetReceiptZoom();
      }
    },

    openPurchaseDetailsFromViewer() {
      const purchase = this.purchases.find((p) => p.id === this.receiptViewerDlg.purchaseId) || null;
      this.closeReceiptViewer();
      this.$nextTick(() => this.openPurchaseDialog(purchase));
    },

    get filteredPurchaseSuppliers() {
      const q = String(this.purchaseSupplierQuery || '').trim().toLowerCase();
      return (this.suppliers || []).filter((s) => {
        if (!s || s.is_active === false) return false;
        if (!q) return true;
        return (
          String(s.name || '').toLowerCase().includes(q)
          || String(s.phone || '').toLowerCase().includes(q)
          || phoneMatches(s.phone, q)
        );
      });
    },

    get purchaseSupplierExactMatch() {
      const q = String(this.purchaseSupplierQuery || '').trim().toLowerCase();
      if (!q) return true;
      return (this.suppliers || []).some(
        (s) => s && s.is_active !== false && String(s.name || '').trim().toLowerCase() === q
      );
    },

    openPurchaseSupplierCombo() {
      if (this.purchaseForm?.defer_supplier) {
        this.purchaseForm.defer_supplier = false;
      }
      if (!this.purchaseSupplierOpen) {
        this.purchaseSupplierOpen = true;
        this.purchaseSupplierQuery = '';
      }
    },

    closePurchaseSupplierCombo() {
      this.purchaseSupplierOpen = false;
      this.purchaseSupplierQuery = this.purchaseForm?.supplier_id
        ? this._supplierNameById(this.purchaseForm.supplier_id)
        : '';
    },

    selectPurchaseSupplier(supplier) {
      if (!supplier || !supplier.id) return;
      this.purchaseForm.supplier_id = supplier.id;
      this.purchaseForm.defer_supplier = false;
      this.purchaseSupplierQuery = supplier.name || '';
      this.purchaseSupplierOpen = false;
    },

    clearPurchaseSupplier() {
      this.purchaseForm.supplier_id = '';
      this.purchaseForm.defer_supplier = true;
      this.purchaseSupplierQuery = '';
      this.purchaseSupplierOpen = false;
    },

    async createPurchaseSupplierFromQuery() {
      if (this.supplierSubmitting) return;
      const name = String(this.purchaseSupplierQuery || '').trim();
      if (!name) {
        this.pushToast('Ketik nama supplier baru terlebih dahulu.');
        return;
      }
      this.supplierSubmitting = true;
      try {
        let created;
        if (this.dataSource === 'api') {
          const res = await fetch('/api/v1/suppliers', {
            method: 'POST',
            credentials: 'same-origin',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ name, phone: '', address: '', notes: '' }),
          });
          const data = await this._parseApiJson(res, 'Gagal menambahkan supplier baru.');
          created = data?.supplier || data;
        } else {
          created = {
            id: `sup-demo-${Date.now()}`,
            name,
            phone: '',
            address: '',
            notes: '',
            is_active: true,
          };
        }
        this._upsertSupplierLocal(created);
        this.selectPurchaseSupplier(created);
        this.pushToast(`Supplier "${created.name}" ditambahkan & dipilih.`);
      } catch (err) {
        this.pushToast(err?.message || 'Gagal menambahkan supplier baru.');
      } finally {
        this.supplierSubmitting = false;
      }
    },

    handlePurchaseReceiptFile(event) {
      const input = event?.target;
      const file = input?.files?.[0];
      if (!file) return;

      const mimeOk = ALLOWED_RECEIPT_TYPES.has(String(file.type || '').toLowerCase());
      const extOk = !file.type && ALLOWED_RECEIPT_EXT_RE.test(String(file.name || ''));
      if (!mimeOk && !extOk) {
        if (input) input.value = '';
        this.pushToast('Format foto struk harus WebP, PNG, atau JPEG.');
        return;
      }
      if (Number(file.size || 0) > MAX_RECEIPT_BYTES) {
        if (input) input.value = '';
        this.pushToast('Ukuran foto struk melebihi batas maksimal 2 MB.');
        return;
      }
      revokeBlobUrl(this.purchaseForm.receipt_preview_url);
      this.purchaseForm.receipt_file = file;
      this.purchaseForm.receipt_preview_url =
        typeof URL !== 'undefined' && typeof URL.createObjectURL === 'function'
          ? URL.createObjectURL(file)
          : '';
    },

    computePurchaseItemSubtotal(item) {
      return computePurchaseItemSubtotal(item);
    },

    addPurchaseDraftItem() {
      const draft = this.purchaseDraftItem || createEmptyPurchaseDraftItem();
      let name = String(draft.raw_item_name || '').trim();
      if (!name && draft.product_id) {
        const prod = (this.products || []).find((p) => String(p.id) === String(draft.product_id));
        if (prod?.name) name = String(prod.name).trim();
      }
      if (!name) {
        this.pushToast('Nama item barang wajib diisi.');
        return false;
      }
      const qty = typeof draft.qty === 'number' ? draft.qty : parseDecimalInput(draft.qty);
      if (!Number.isFinite(qty) || qty <= 0) {
        this.pushToast('Jumlah item harus lebih dari 0.');
        return false;
      }
      const unitCost = typeof draft.unit_cost === 'number'
        ? Math.max(0, Math.round(draft.unit_cost))
        : parseRupiahInput(draft.unit_cost);
      const roundedQty = roundQty(qty);
      const newItem = {
        product_id: String(draft.product_id || '').trim(),
        raw_item_name: name,
        unit_name: String(draft.unit_name || 'pcs').trim() || 'pcs',
        qty: roundedQty,
        unit_cost: unitCost,
        subtotal: computePurchaseItemSubtotal({ qty: roundedQty, unit_cost: unitCost }),
        expiry_date: String(draft.expiry_date || '').trim(),
      };
      this.purchaseForm.items = [...(this.purchaseForm.items || []), newItem];
      this.purchaseDraftItem = createEmptyPurchaseDraftItem();
      return true;
    },

    removePurchaseItem(idx) {
      if (!Array.isArray(this.purchaseForm?.items)) return;
      if (idx < 0 || idx >= this.purchaseForm.items.length) return;
      this.purchaseForm.items = this.purchaseForm.items.filter((_, i) => i !== idx);
    },

    async submitPurchase() {
      if (this.purchaseSubmitting) return;
      const form = this.purchaseForm || createEmptyPurchaseForm();
      const items = Array.isArray(form.items) ? form.items : [];
      const isEdit = Boolean(form.id);
      if (!isEdit && items.length === 0) {
        this.pushToast('Tambahkan minimal 1 item barang sebelum menyimpan faktur.');
        return;
      }
      const defer = Boolean(form.defer_supplier) || !String(form.supplier_id || '').trim();
      const status = defer ? 'NEEDS_SUPPLIER' : 'COMPLETED';
      const supplierId = defer ? '' : String(form.supplier_id).trim();
      const invoiceNo = String(form.invoice_no || '').trim()
        || `STRUK-${toLocalDateKey(new Date()).replaceAll('-', '')}`;
      const purchaseDate = String(form.purchase_date || '').trim() || toLocalDateKey(new Date());
      const paymentStatus = ['UNPAID', 'PARTIAL', 'PAID'].includes(form.payment_status)
        ? form.payment_status
        : 'UNPAID';
      const totalAmount = this.purchaseFormTotal;
      const normalizedItems = items.map((it) => ({
        product_id: it.product_id || undefined,
        raw_item_name: String(it.raw_item_name || '').trim(),
        unit_name: String(it.unit_name || 'pcs').trim() || 'pcs',
        qty: roundQty(it.qty),
        unit_cost: Math.max(0, Math.round(Number(it.unit_cost || 0))),
        subtotal: computePurchaseItemSubtotal(it),
        expiry_date: it.expiry_date || undefined,
      }));

      this.purchaseSubmitting = true;
      try {
        if (this.dataSource === 'api') {
          let saved;
          if (isEdit) {
            const res = await fetch(`/api/v1/purchases/${encodeURIComponent(form.id)}`, {
              method: 'PATCH',
              credentials: 'same-origin',
              headers: { 'Content-Type': 'application/json' },
              body: JSON.stringify({
                supplier_id: supplierId,
                invoice_no: invoiceNo,
                purchase_date: purchaseDate,
                total_amount: totalAmount,
                payment_status: paymentStatus,
                status,
                notes: String(form.notes || '').trim(),
              }),
            });
            const data = await this._parseApiJson(res, 'Gagal memperbarui faktur kulakan.');
            saved = data?.purchase || data;
          } else {
            const res = await fetch('/api/v1/purchases', {
              method: 'POST',
              credentials: 'same-origin',
              headers: { 'Content-Type': 'application/json' },
              body: JSON.stringify({
                supplier_id: supplierId || undefined,
                invoice_no: invoiceNo,
                purchase_date: purchaseDate,
                total_amount: totalAmount,
                payment_status: paymentStatus,
                status,
                notes: String(form.notes || '').trim(),
                apply_stock: Boolean(form.apply_stock),
                items: normalizedItems,
              }),
            });
            const data = await this._parseApiJson(res, 'Gagal menyimpan faktur kulakan.');
            saved = data?.purchase || data;
          }

          if (form.receipt_file && saved?.id) {
            const fd = new FormData();
            fd.append('file', form.receipt_file);
            const upRes = await fetch(`/api/v1/purchases/${encodeURIComponent(saved.id)}/receipt`, {
              method: 'POST',
              credentials: 'same-origin',
              body: fd,
            });
            const upData = await this._parseApiJson(upRes, 'Faktur tersimpan, tetapi gagal mengunggah foto struk.');
            saved = upData?.purchase || { ...saved, receipt_photo_url: upData?.url || saved.receipt_photo_url };
          }
          this._upsertPurchaseLocal(saved);
        } else {
          const existing = isEdit
            ? (this.purchases || []).find((p) => String(p.id) === String(form.id))
            : null;
          const saved = {
            ...existing,
            id: isEdit ? form.id : `pur-demo-${Date.now()}`,
            supplier_id: supplierId,
            supplier_name: supplierId ? this._supplierNameById(supplierId) : '',
            invoice_no: invoiceNo,
            purchase_date: purchaseDate,
            total_amount: totalAmount,
            payment_status: paymentStatus,
            status,
            receipt_photo_url: form.receipt_preview_url || existing?.receipt_photo_url || '',
            notes: String(form.notes || '').trim(),
            items: normalizedItems,
          };
          this._upsertPurchaseLocal(saved);
        }

        this.closePurchaseDialog();
        this.pushToast(isEdit ? 'Faktur kulakan diperbarui.' : 'Faktur kulakan berhasil disimpan.');
      } catch (err) {
        this.pushToast(err?.message || 'Gagal menyimpan faktur kulakan.');
      } finally {
        this.purchaseSubmitting = false;
      }
    },

    openSupplierTriage() {
      const queue = (this.purchases || []).filter((p) => p && p.status === 'NEEDS_SUPPLIER');
      if (queue.length === 0) {
        this.pushToast('Semua faktur sudah memiliki supplier.');
        return;
      }
      this.triageQueue = queue;
      this.triageIndex = 0;
      this.triageSupplierId = '';
      this.triageSupplierQuery = '';
      this.triageInlineOpen = false;
      this.triageInlineForm = { name: '', phone: '', address: '' };
      this._showRefDialog('supplierTriageDialog');
    },

    closeSupplierTriage() {
      this.triageInlineOpen = false;
      this._hideRefDialog('supplierTriageDialog');
    },

    async createInlineSupplier() {
      if (this.supplierSubmitting) return;
      const name = String(this.triageInlineForm?.name || '').trim();
      if (!name) {
        this.pushToast('Nama supplier baru wajib diisi.');
        return;
      }
      const payload = {
        name,
        phone: String(this.triageInlineForm?.phone || '').trim(),
        address: String(this.triageInlineForm?.address || '').trim(),
        notes: '',
      };

      this.supplierSubmitting = true;
      try {
        let created;
        if (this.dataSource === 'api') {
          const res = await fetch('/api/v1/suppliers', {
            method: 'POST',
            credentials: 'same-origin',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify(payload),
          });
          const data = await this._parseApiJson(res, 'Gagal menambahkan supplier baru.');
          created = data?.supplier || data;
        } else {
          created = { id: `sup-demo-${Date.now()}`, ...payload, is_active: true };
        }
        this._upsertSupplierLocal(created);
        this.triageSupplierId = created.id;
        this.triageInlineForm = { name: '', phone: '', address: '' };
        this.triageInlineOpen = false;
        this.pushToast(`Supplier "${created.name}" ditambahkan & dipilih.`);
      } catch (err) {
        this.pushToast(err?.message || 'Gagal menambahkan supplier baru.');
      } finally {
        this.supplierSubmitting = false;
      }
    },

    async saveAndNextTriage() {
      if (this.triageSubmitting) return;
      const current = this.currentTriagePurchase;
      if (!current) {
        this.closeSupplierTriage();
        return;
      }
      const supplierId = String(this.triageSupplierId || '').trim();
      if (!supplierId) {
        this.pushToast('Pilih atau tambahkan supplier terlebih dahulu.');
        return;
      }

      this.triageSubmitting = true;
      try {
        let updated;
        if (this.dataSource === 'api') {
          const res = await fetch(`/api/v1/purchases/${encodeURIComponent(current.id)}`, {
            method: 'PATCH',
            credentials: 'same-origin',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ supplier_id: supplierId, status: 'COMPLETED' }),
          });
          const data = await this._parseApiJson(res, 'Gagal menyimpan supplier untuk faktur ini.');
          updated = data?.purchase || data;
        } else {
          updated = {
            ...current,
            supplier_id: supplierId,
            supplier_name: this._supplierNameById(supplierId),
            status: 'COMPLETED',
          };
        }
        this._upsertPurchaseLocal(updated);
        this.triageQueue = this.triageQueue.filter((p) => String(p.id) !== String(current.id));
        this.triageSupplierId = '';
        this.triageSupplierQuery = '';
        this.triageInlineOpen = false;

        if (this.triageQueue.length === 0) {
          this.closeSupplierTriage();
          this.pushToast('Semua faktur selesai dilengkapi supplier.');
        } else {
          this.triageIndex = Math.min(this.triageIndex, this.triageQueue.length - 1);
          this.pushToast('Supplier tersimpan. Lanjut faktur berikutnya.');
        }
      } catch (err) {
        this.pushToast(err?.message || 'Gagal memperbarui supplier faktur.');
      } finally {
        this.triageSubmitting = false;
      }
    },

    skipTriage() {
      if (!Array.isArray(this.triageQueue) || this.triageQueue.length === 0) return;
      this.triageSupplierId = '';
      this.triageInlineOpen = false;
      if (this.triageQueue.length === 1) {
        this.pushToast('Hanya tersisa 1 faktur dalam antrean.');
        return;
      }
      if (this.triageIndex >= this.triageQueue.length - 1) {
        this.triageIndex = 0;
        this.pushToast('Kembali ke faktur pertama dalam antrean.');
      } else {
        this.triageIndex += 1;
      }
    },

    openSupplierDialog(supplier = null) {
      if (supplier && supplier.id) {
        this.supplierForm = {
          id: supplier.id,
          name: supplier.name || '',
          phone: supplier.phone || '',
          address: supplier.address || '',
          notes: supplier.notes || '',
        };
      } else {
        this.supplierForm = createEmptySupplierForm();
      }
      this.supplierEditorOpen = true;
      this._syncNavHistory();
    },

    closeSupplierDialog() {
      this.supplierEditorOpen = false;
      this.supplierForm = createEmptySupplierForm();
      this._syncNavHistory();
    },

    async saveSupplier() {
      if (this.supplierSubmitting) return;
      const form = this.supplierForm || createEmptySupplierForm();
      const name = String(form.name || '').trim();
      if (!name) {
        this.pushToast('Nama supplier wajib diisi.');
        return;
      }
      const isEdit = Boolean(form.id);
      const payload = {
        name,
        phone: String(form.phone || '').trim(),
        address: String(form.address || '').trim(),
        notes: String(form.notes || '').trim(),
      };

      this.supplierSubmitting = true;
      try {
        let saved;
        if (this.dataSource === 'api') {
          const url = isEdit
            ? `/api/v1/suppliers/${encodeURIComponent(form.id)}`
            : '/api/v1/suppliers';
          const res = await fetch(url, {
            method: isEdit ? 'PATCH' : 'POST',
            credentials: 'same-origin',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify(payload),
          });
          const data = await this._parseApiJson(
            res,
            isEdit ? 'Gagal memperbarui supplier.' : 'Gagal menyimpan supplier baru.'
          );
          saved = data?.supplier || data;
        } else {
          const existing = isEdit
            ? (this.suppliers || []).find((s) => String(s.id) === String(form.id))
            : null;
          saved = {
            ...existing,
            id: isEdit ? form.id : `sup-demo-${Date.now()}`,
            ...payload,
            is_active: existing?.is_active !== false,
          };
        }
        this._upsertSupplierLocal(saved);
        this.closeSupplierDialog();
        this.pushToast(isEdit ? 'Data supplier diperbarui.' : 'Supplier baru ditambahkan.');
      } catch (err) {
        this.pushToast(err?.message || 'Gagal menyimpan supplier.');
      } finally {
        this.supplierSubmitting = false;
      }
    },

    // --- Stok Opname per Rak (Phase 2A): agenda lokasi 2 lapis + blind count ---
    get opnameCanApprove() {
      return this.can('can_approve_opname');
    },

    get opnameCanManageLocations() {
      if (this.dataSource !== 'api' || !this.apiAuthenticated) return false;
      const role = String(this.apiUser?.role || this.role || '').toUpperCase();
      return role === 'OWNER' || role === 'MANAGER';
    },

    get opnameSessionStatus() {
      return String(this.opnameSession?.status || '');
    },

    get opnameIsCounting() {
      const st = this.opnameSessionStatus;
      return st === 'DRAFT' || st === 'NEEDS_RECOUNT';
    },

    get opnameIsReview() {
      return this.opnameSessionStatus === 'MENUNGGU_REVIEW';
    },

    get opnameProgressCounted() {
      return Number(this.opnameSession?.progress?.counted || 0);
    },

    get opnameProgressTotal() {
      return Number(this.opnameSession?.progress?.total || 0);
    },

    get opnameProgressPercent() {
      const total = this.opnameProgressTotal;
      if (!total) return 0;
      return Math.min(100, Math.round((this.opnameProgressCounted / total) * 100));
    },

    opnameStatusLabel(status) {
      switch (String(status || '').toUpperCase()) {
        case 'DRAFT':
          return 'Draft Hitung';
        case 'MENUNGGU_REVIEW':
          return 'Menunggu Review';
        case 'NEEDS_RECOUNT':
          return 'Perlu Hitung Ulang';
        case 'APPROVED':
          return 'Disetujui';
        default:
          return status || '-';
      }
    },

    opnameAgeLabel(location) {
      const days = location?.days_since_opname;
      if (days === null || days === undefined) return 'Belum pernah opname';
      const n = Number(days);
      if (!Number.isFinite(n)) return 'Belum pernah opname';
      if (n <= 0) return 'Diopname hari ini';
      return `${n} hari sejak opname`;
    },

    formatOpnameQty(value) {
      if (value === null || value === undefined || value === '') return '-';
      const n = Number(value);
      if (!Number.isFinite(n)) return '-';
      return n.toLocaleString('id-ID', { maximumFractionDigits: 3 });
    },

    formatOpnameDelta(value) {
      if (value === null || value === undefined) return '-';
      const n = Number(value);
      if (!Number.isFinite(n)) return '-';
      const abs = Math.abs(n).toLocaleString('id-ID', { maximumFractionDigits: 3 });
      if (n > 0) return `+${abs}`;
      if (n < 0) return `−${abs}`;
      return '0';
    },

    opnameSessionsForLocation(locationId) {
      return (this.opnameSessions || []).filter((s) => String(s.location_id) === String(locationId));
    },

    opnameActiveSessionFor(location) {
      const activeId = String(location?.active_session_id || '');
      if (activeId) {
        // Backend hanya mengembalikan sesi milik viewer untuk STAFF; bila tidak ada
        // di daftar berarti sesi aktif milik petugas lain (terkunci).
        return (this.opnameSessions || []).find((s) => String(s.id) === activeId) || null;
      }
      return (
        this.opnameSessionsForLocation(location?.id).find((s) => s.status !== 'APPROVED') || null
      );
    },

    opnameLocationLocked(location) {
      return Boolean(location?.active_session_id) && !this.opnameActiveSessionFor(location);
    },

    async loadOpnameAgenda() {
      if (this.dataSource !== 'api' || !this.apiAuthenticated) {
        this.opnameLoaded = true;
        return;
      }
      if (this.opnameLoading) return;
      this.opnameLoading = true;
      this.opnameError = '';
      try {
        const [locRes, sessRes] = await Promise.all([
          apiClient.listLocations(),
          apiClient.listOpnameSessions({ limit: 100 }),
        ]);
        this.opnameAreas = Array.isArray(locRes?.areas) ? locRes.areas : [];
        this.opnameSessions = Array.isArray(sessRes?.sessions) ? sessRes.sessions : [];
        this.opnameLoaded = true;
      } catch (err) {
        this.opnameError = err?.message || 'Gagal memuat agenda opname.';
      } finally {
        this.opnameLoading = false;
      }
    },

    async startOpname(location) {
      if (!location || this.opnameSaving || this.opnameLoading) return;
      if (this.dataSource !== 'api' || !this.apiAuthenticated) return;
      const existing = this.opnameActiveSessionFor(location);
      if (existing) {
        await this.openOpnameSession(existing.id);
        return;
      }
      if (this.opnameLocationLocked(location)) {
        this.pushToast('Rak ini sedang dihitung petugas lain.');
        return;
      }
      this.opnameSaving = true;
      try {
        const res = await apiClient.createOpnameSession({ location_id: location.id });
        const session = res?.session || null;
        if (session) {
          await this.openOpnameSession(session.id, session);
        }
        this.pushToast(`Opname ${location.name} dimulai.`);
        this.loadOpnameAgenda();
      } catch (err) {
        this.pushToast(err?.message || 'Gagal memulai opname.');
      } finally {
        this.opnameSaving = false;
      }
    },

    async openOpnameSession(sessionId, preloaded = null) {
      if (!sessionId || this.opnameLoading) return;
      this.opnameLoading = true;
      try {
        const detail = preloaded?.items
          ? preloaded
          : (await apiClient.getOpnameSession(sessionId))?.session;
        if (!detail) throw new Error('Sesi opname tidak ditemukan.');
        this.opnameSession = detail;
        this.opnameCounts = buildOpnameCountDraft(detail.items);
        this.opnameRecountSelection = [];
        this.opnameRecountNote = '';
        this.opnameApproveNote = '';
        this.opnameSessionOpen = true;
      } catch (err) {
        this.pushToast(err?.message || 'Gagal membuka sesi opname.');
      } finally {
        this.opnameLoading = false;
      }
    },

    closeOpnameSession() {
      this.opnameSessionOpen = false;
      this.opnameSession = null;
      this.opnameCounts = {};
      this.opnameRecountSelection = [];
      this.opnameRecountNote = '';
      this.opnameApproveNote = '';
    },

    toggleOpnameRecountItem(itemId) {
      const id = String(itemId || '');
      if (!id) return;
      const current = Array.isArray(this.opnameRecountSelection) ? this.opnameRecountSelection : [];
      if (current.includes(id)) {
        this.opnameRecountSelection = current.filter((x) => x !== id);
      } else {
        this.opnameRecountSelection = [...current, id];
      }
    },

    async saveOpnameDraft() {
      const session = this.opnameSession;
      if (!session || this.opnameSaving) return;
      if (!this.opnameIsCounting) {
        this.pushToast('Sesi ini tidak dapat diubah lagi.');
        return;
      }
      const payload = buildOpnameCountPayload(session.items, this.opnameCounts, {
        requireAll: false,
      });
      if (payload.error) {
        this.pushToast(payload.error);
        return;
      }
      this.opnameSaving = true;
      try {
        const res = await apiClient.saveOpnameCounts(session.id, { items: payload.items });
        const saved = res?.session || null;
        if (saved) {
          this.opnameSession = saved;
          this.opnameCounts = buildOpnameCountDraft(saved.items);
        }
        this.pushToast('Draft hitung fisik disimpan.');
      } catch (err) {
        this.pushToast(err?.message || 'Gagal menyimpan draft opname.');
      } finally {
        this.opnameSaving = false;
      }
    },

    async submitOpnameForReview() {
      const session = this.opnameSession;
      if (!session || this.opnameSaving) return;
      if (!this.opnameIsCounting) {
        this.pushToast('Sesi ini tidak dapat dikirim ulang.');
        return;
      }
      const payload = buildOpnameCountPayload(session.items, this.opnameCounts, {
        requireAll: true,
      });
      if (payload.error) {
        this.pushToast(payload.error);
        return;
      }
      this.opnameSaving = true;
      try {
        await apiClient.saveOpnameCounts(session.id, { items: payload.items });
        const res = await apiClient.submitOpnameSession(session.id);
        const submitted = res?.session || null;
        if (submitted) {
          this.opnameSession = submitted;
          this.opnameCounts = buildOpnameCountDraft(submitted.items);
        }
        this.pushToast('Opname dikirim untuk review.');
        this.loadOpnameAgenda();
      } catch (err) {
        this.pushToast(err?.message || 'Gagal mengirim opname untuk review.');
      } finally {
        this.opnameSaving = false;
      }
    },

    async requestOpnameRecount() {
      const session = this.opnameSession;
      if (!session || this.opnameSaving) return;
      if (!this.opnameCanApprove) return;
      if (!this.opnameIsReview) {
        this.pushToast('Hitung ulang hanya untuk sesi yang menunggu review.');
        return;
      }
      const ids = Array.isArray(this.opnameRecountSelection) ? this.opnameRecountSelection : [];
      if (ids.length === 0) {
        this.pushToast('Pilih minimal satu item yang perlu dihitung ulang.');
        return;
      }
      this.opnameSaving = true;
      try {
        const res = await apiClient.recountOpnameSession(session.id, {
          item_ids: ids,
          note: String(this.opnameRecountNote || '').trim(),
        });
        const updated = res?.session || null;
        if (updated) {
          this.opnameSession = updated;
          this.opnameCounts = buildOpnameCountDraft(updated.items);
        }
        this.opnameRecountSelection = [];
        this.opnameRecountNote = '';
        this.pushToast('Permintaan hitung ulang dikirim ke petugas.');
        this.loadOpnameAgenda();
      } catch (err) {
        this.pushToast(err?.message || 'Gagal meminta hitung ulang.');
      } finally {
        this.opnameSaving = false;
      }
    },

    openOpnameApproveDialog() {
      if (!this.opnameCanApprove || !this.opnameSession) return;
      this.opnameApproveNote = '';
      this.openDialog('opnameApproveDialog');
    },

    closeOpnameApproveDialog() {
      this.closeDialog('opnameApproveDialog');
    },

    async approveOpname() {
      const session = this.opnameSession;
      if (!session || !this.opnameCanApprove || this.opnameSaving) return;
      if (!this.opnameIsReview) {
        this.pushToast('Hanya sesi yang menunggu review yang bisa disetujui.');
        return;
      }
      this.opnameSaving = true;
      try {
        const res = await apiClient.approveOpnameSession(session.id, {
          note: String(this.opnameApproveNote || '').trim(),
        });
        this.closeDialog('opnameApproveDialog');
        const adjusted = Number(res?.adjusted_items || 0);
        this.pushToast(`Stok ${session.location_name || 'rak'} disesuaikan (${adjusted} item).`);
        this.closeOpnameSession();
        this.loadOpnameAgenda();
        if (this.dataSource === 'api' && this.apiAuthenticated) {
          this._productsEtag = '';
          this.syncApiCatalogAndCustomers();
        }
      } catch (err) {
        this.pushToast(err?.message || 'Gagal menyetujui opname.');
      } finally {
        this.opnameSaving = false;
      }
    },

    openOpnameLocationForm(mode = 'LOCATION', area = null) {
      if (!this.opnameCanManageLocations) {
        this.pushToast('Hanya Owner/Manager yang dapat menambah area atau lokasi.');
        return;
      }
      this.opnameLocationForm = {
        ...createEmptyOpnameLocationForm(),
        mode: mode === 'AREA' ? 'AREA' : 'LOCATION',
        area_id: String(area?.id || ''),
      };
      this.openDialog('opnameLocationDialog');
    },

    closeOpnameLocationForm() {
      this.closeDialog('opnameLocationDialog');
    },

    async saveOpnameLocationEntry() {
      const form = this.opnameLocationForm;
      if (!form || this.opnameSaving) return;
      form.error = '';
      if (form.mode === 'AREA') {
        const name = String(form.area_name || '').trim();
        if (!name) {
          form.error = 'Nama area utama wajib diisi.';
          return;
        }
        this.opnameSaving = true;
        try {
          await apiClient.createLocationArea({
            name,
            sort_order: (this.opnameAreas || []).length + 1,
          });
          this.closeDialog('opnameLocationDialog');
          this.pushToast(`Area ${name} ditambahkan.`);
          this.loadOpnameAgenda();
        } catch (err) {
          form.error = err?.message || 'Gagal menambah area utama.';
        } finally {
          this.opnameSaving = false;
        }
        return;
      }

      const areaId = String(form.area_id || '').trim();
      const code = String(form.code || '').trim();
      const name = String(form.name || '').trim();
      if (!areaId || !code || !name) {
        form.error = 'Area, kode, dan nama titik simpan wajib diisi.';
        return;
      }
      this.opnameSaving = true;
      try {
        await apiClient.createLocation({
          area_id: areaId,
          code,
          name,
          sort_order: 0,
        });
        this.closeDialog('opnameLocationDialog');
        this.pushToast(`Lokasi ${name} ditambahkan.`);
        this.loadOpnameAgenda();
      } catch (err) {
        form.error = err?.message || 'Gagal menambah titik simpan.';
      } finally {
        this.opnameSaving = false;
      }
    },
  };
}

if (typeof window !== 'undefined') {
  if (window.Alpine) {
    window.Alpine.data('serambiPos', createPosApp);
  } else {
    document.addEventListener('alpine:init', () => {
      window.Alpine.data('serambiPos', createPosApp);
    });
  }
}
