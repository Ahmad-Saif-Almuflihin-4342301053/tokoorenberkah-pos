export const RECEIPT_WEBP_STEPS = [
  [2400, 0.86],
  [2400, 0.78],
  [2400, 0.70],
  [2000, 0.72],
  [1600, 0.65],
];

export const RECEIPT_MAX_BYTES = 1_500_000;

export const AI_EXTRACTION_LABELS = {
  QUEUED: 'Antre',
  PROCESSING: 'Membaca...',
  READY_REVIEW: 'Siap Review',
  SUCCEEDED: 'Siap Review',
  NEEDS_REVIEW: 'Perlu Cek',
  FAILED: 'Gagal',
  STALE: 'Basi',
  COMMITTED: 'Diterapkan',
};

export const AI_TAX_CONFLICT_FLAGS = new Set([
  'tax_mode_conflict',
  'ppn_mismatch',
  'tax_mismatch',
  'grand_total_mismatch',
]);

export function computeFittedPhotoDimensions(stageW, stageH, natW, natH, rotationDeg = 0) {
  const sw = Number(stageW);
  const sh = Number(stageH);
  const nw = Number(natW);
  const nh = Number(natH);
  if (!Number.isFinite(sw) || !Number.isFinite(sh) || !Number.isFinite(nw) || !Number.isFinite(nh) || sw <= 0 || sh <= 0 || nw <= 0 || nh <= 0) {
    return { fitW: 0, fitH: 0, visW: 0, visH: 0 };
  }
  const deg = ((Math.round(Number(rotationDeg) || 0) % 360) + 360) % 360;
  const isQuarter = deg === 90 || deg === 270;
  const effW = isQuarter ? nh : nw;
  const effH = isQuarter ? nw : nh;
  const scale = Math.min(sw / effW, sh / effH);
  const fitW = nw * scale;
  const fitH = nh * scale;
  return {
    fitW,
    fitH,
    visW: isQuarter ? fitH : fitW,
    visH: isQuarter ? fitW : fitH,
  };
}

export function computeClampedPan(stageW, stageH, fitW, fitH, zoom, rotationDeg = 0, panX = 0, panY = 0) {
  const sw = Math.max(0, Number(stageW) || 0);
  const sh = Math.max(0, Number(stageH) || 0);
  const fw = Math.max(0, Number(fitW) || 0);
  const fh = Math.max(0, Number(fitH) || 0);
  const z = Math.max(1, Number(zoom) || 1);
  const deg = ((Math.round(Number(rotationDeg) || 0) % 360) + 360) % 360;
  const isQuarter = deg === 90 || deg === 270;
  const scaledW = (isQuarter ? fh : fw) * z;
  const scaledH = (isQuarter ? fw : fh) * z;
  const maxPanX = Math.max(0, (scaledW - sw) / 2);
  const maxPanY = Math.max(0, (scaledH - sh) / 2);
  const rawX = Number(panX) || 0;
  const rawY = Number(panY) || 0;
  const clampedX = Math.max(-maxPanX, Math.min(maxPanX, rawX));
  const clampedY = Math.max(-maxPanY, Math.min(maxPanY, rawY));
  return {
    panX: clampedX === 0 ? 0 : clampedX,
    panY: clampedY === 0 ? 0 : clampedY,
    maxPanX,
    maxPanY,
  };
}

export function computeMagnifierProjection({
  visW,
  visH,
  cursorX,
  cursorY,
  boxW = 340,
  boxH = 340,
  zoomFactor = 2.5,
  rotationDeg = 0,
} = {}) {
  const vw = Math.max(1, Number(visW) || 1);
  const vh = Math.max(1, Number(visH) || 1);
  const bw = Math.max(1, Number(boxW) || 340);
  const bh = Math.max(1, Number(boxH) || 340);
  const z = Math.max(1, Number(zoomFactor) || 2.5);
  const deg = ((Math.round(Number(rotationDeg) || 0) % 360) + 360) % 360;
  const isQuarter = deg === 90 || deg === 270;

  const cx = Math.max(0, Math.min(vw, Number(cursorX) || 0));
  const cy = Math.max(0, Math.min(vh, Number(cursorY) || 0));
  const nx = cx / vw;
  const ny = cy / vh;

  const lensW = Math.min(vw, bw / z);
  const lensH = Math.min(vh, bh / z);
  const lensLeft = Math.max(0, Math.min(vw - lensW, cx - lensW / 2));
  const lensTop = Math.max(0, Math.min(vh - lensH, cy - lensH / 2));

  const rawW = isQuarter ? vh : vw;
  const rawH = isQuarter ? vw : vh;
  const zoomedW = vw * z;
  const zoomedH = vh * z;

  const rawTx = bw / 2 - cx * z;
  const rawTy = bh / 2 - cy * z;
  const tx = zoomedW >= bw ? Math.max(bw - zoomedW, Math.min(0, rawTx)) : (bw - zoomedW) / 2;
  const ty = zoomedH >= bh ? Math.max(bh - zoomedH, Math.min(0, rawTy)) : (bh - zoomedH) / 2;

  return {
    nx,
    ny,
    lensW,
    lensH,
    lensLeft,
    lensTop,
    rawW,
    rawH,
    visW: vw,
    visH: vh,
    zoomedW,
    zoomedH,
    tx: tx === 0 ? 0 : tx,
    ty: ty === 0 ? 0 : ty,
    boxW: bw,
    boxH: bh,
    zoomFactor: z,
    rotationDeg: deg,
  };
}

function createDefaultMagnifierState() {
  return {
    active: false,
    boxW: 340,
    boxH: 340,
    zoomFactor: 2.5,
    lensW: 0,
    lensH: 0,
    reticleLeft: 0,
    reticleTop: 0,
    visW: 0,
    visH: 0,
    rawW: 0,
    rawH: 0,
    tx: 0,
    ty: 0,
    rotationDeg: 0,
  };
}

export function normalizeIsoDate(val) {
  const s = String(val || '').trim();
  if (!/^\d{4}-\d{2}-\d{2}$/.test(s)) return '';
  const dt = new Date(`${s}T00:00:00`);
  if (Number.isNaN(dt.getTime())) return '';
  return s;
}

export function isOlderThanCurrentMonth(isoDate, nowDate = new Date()) {
  const norm = normalizeIsoDate(isoDate);
  if (!norm) return false;
  const ym = norm.slice(0, 7);
  const curYm = `${nowDate.getFullYear()}-${String(nowDate.getMonth() + 1).padStart(2, '0')}`;
  return ym < curYm;
}

export function isOlderThanDays(isoDate, maxDays = 7, nowDate = new Date()) {
  const norm = normalizeIsoDate(isoDate);
  if (!norm) return false;
  const [y, m, d] = norm.split('-').map(Number);
  const targetUtc = Date.UTC(y, m - 1, d);
  const nowUtc = Date.UTC(nowDate.getFullYear(), nowDate.getMonth(), nowDate.getDate());
  const diffDays = Math.floor((nowUtc - targetUtc) / 86400000);
  return diffDays > Math.max(0, Math.floor(Number(maxDays || 0)));
}

export function computeDueDateFromTerm(purchaseDate, days) {
  const norm = normalizeIsoDate(purchaseDate);
  const base = norm ? new Date(`${norm}T00:00:00`) : new Date();
  const n = Math.max(0, Math.floor(Number(days || 0)));
  base.setDate(base.getDate() + n);
  return `${base.getFullYear()}-${String(base.getMonth() + 1).padStart(2, '0')}-${String(base.getDate()).padStart(2, '0')}`;
}

export function parseCompoundDiscountRate(raw) {
  const s = String(raw ?? '').trim();
  if (!s) return { valid: false, rates: [], factor: 1, effectivePct: 0 };
  const parts = s.split('+').map((p) => p.trim()).filter(Boolean);
  if (parts.length === 0) return { valid: false, rates: [], factor: 1, effectivePct: 0 };
  const rates = [];
  let factor = 1;
  for (const part of parts) {
    const r = parseAiNumericInput(part);
    if (!Number.isFinite(r) || r <= 0 || r >= 100) {
      return { valid: false, rates: [], factor: 1, effectivePct: 0 };
    }
    rates.push(r);
    factor *= (1 - r / 100);
  }
  const effectivePct = Math.round((1 - factor) * 10000) / 100;
  return { valid: true, rates, factor, effectivePct };
}

export function parseAiNumericInput(raw) {
  if (typeof raw === 'number') return Number.isFinite(raw) ? raw : 0;
  let s = String(raw ?? '').trim().replace(/[^\d.,-]/g, '');
  if (!s) return 0;
  if (s.includes(',') && s.includes('.')) {
    s = s.replace(/\./g, '').replace(',', '.');
  } else if (s.includes(',')) {
    const parts = s.split(',');
    s = parts.length === 2 && parts[1].length <= 4 ? `${parts[0]}.${parts[1]}` : s.replace(/,/g, '');
  } else if (s.includes('.')) {
    const parts = s.split('.');
    if (parts.length > 2 || (parts.length === 2 && parts[1].length === 3)) {
      s = s.replace(/\./g, '');
    }
  }
  const num = Number(s);
  return Number.isFinite(num) ? num : 0;
}

export function formatAiNumericDisplay(val) {
  const n = Number(val);
  if (!Number.isFinite(n) || n === 0) return '';
  return n.toLocaleString('id-ID', { maximumFractionDigits: 4 });
}

export function formatAiDecimalMoneyInput(raw) {
  const cleaned = String(raw ?? '').replace(/[^0-9,]/g, '');
  if (!cleaned) return '';
  const commaIdx = cleaned.indexOf(',');
  const intDigits = (commaIdx >= 0 ? cleaned.slice(0, commaIdx) : cleaned).replace(/^0+(?=\d)/, '');
  const formattedInt = intDigits.replace(/\B(?=(\d{3})+(?!\d))/g, '.');
  if (commaIdx < 0) return formattedInt;
  const decDigits = cleaned.slice(commaIdx + 1).replace(/,/g, '').slice(0, 4);
  return `${formattedInt || '0'},${decDigits}`;
}

export function computeAiDecimalMoneyInputState(rawValue, caretPos, inputType = 'insertText') {
  const raw = String(rawValue ?? '');
  const pos = Math.max(0, Math.min(Number(caretPos) || 0, raw.length));
  const before = raw.substring(0, pos);
  let tokensBefore = before.replace(/[^0-9,]/g, '').length;
  let next = formatAiDecimalMoneyInput(raw);
  const deleting = String(inputType || '').startsWith('delete');
  if (
    deleting &&
    tokensBefore > 0 &&
    next.replace(/[^0-9,]/g, '') === raw.replace(/[^0-9,]/g, '') &&
    next.split('.').length > raw.split('.').length
  ) {
    const chars = next.replace(/[^0-9,]/g, '').split('');
    chars.splice(tokensBefore - 1, 1);
    next = formatAiDecimalMoneyInput(chars.join(''));
    tokensBefore = Math.max(0, tokensBefore - 1);
  }
  let caret = 0;
  if (tokensBefore > 0) {
    let count = 0;
    caret = next.length;
    for (let i = 0; i < next.length; i++) {
      if (/[0-9,]/.test(next[i])) count += 1;
      if (count >= tokensBefore) {
        caret = i + 1;
        break;
      }
    }
  }
  return { value: next, caret };
}

export function resolveAiPurchaseUnitConversion(row) {
  if (!row) return 0;
  const purchaseUnit = String(row.unit_name ?? row.unit ?? '').trim().toUpperCase();
  const units = Array.isArray(row.units) ? row.units : [];
  const activeBase = units.find((u) => u?.is_base && String(u?.unit || '').trim());
  const baseUnit = String(activeBase?.unit || row.base_unit || '').trim().toUpperCase();
  if (purchaseUnit && baseUnit && purchaseUnit === baseUnit) {
    return 1;
  }
  if (purchaseUnit && units.length > 0) {
    const matched = units.find((u) => String(u?.unit || '').trim().toUpperCase() === purchaseUnit);
    const conv = parseAiNumericInput(matched?.conversion ?? matched?.conversion_qty);
    if (conv > 0) return conv;
  }
  if (purchaseUnit && units.length === 0 && Array.isArray(row.unit_options)) {
    const opt = row.unit_options.find((u) => String(u?.unit_name || '').trim().toUpperCase() === purchaseUnit);
    const conv = Number(opt?.conversion || 0);
    if (conv > 0) return conv;
  }
  const manual = parseAiNumericInput(row.unit_conversion);
  return manual > 0 ? manual : 0;
}

export function isAiPurchaseUnitRegistered(row) {
  if (!row) return true;
  const purchaseUnit = String(row.unit_name ?? row.unit ?? '').trim().toUpperCase();
  if (!purchaseUnit) return true;
  const units = Array.isArray(row.units) ? row.units : [];
  const activeBase = units.find((u) => u?.is_base && String(u?.unit || '').trim());
  const baseUnit = String(activeBase?.unit || row.base_unit || '').trim().toUpperCase();
  if (baseUnit && purchaseUnit === baseUnit) return true;
  if (units.length > 0) {
    const matched = units.find((u) => String(u?.unit || '').trim().toUpperCase() === purchaseUnit);
    return parseAiNumericInput(matched?.conversion ?? matched?.conversion_qty) > 0;
  }
  if (Array.isArray(row.unit_options) && row.unit_options.length > 0) {
    return row.unit_options.some((u) => String(u?.unit_name || '').trim().toUpperCase() === purchaseUnit);
  }
  return true;
}

export function normalizeTaxModeChoice(raw) {
  const upper = String(raw || '').trim().toUpperCase();
  if (upper === 'EXCLUDED' || upper === 'INCLUDED') return upper;
  return 'NONE';
}

export function deriveAiTaxMode(sumLines, grandTotal, ppnAmount, includedOverride = false, userEdited = false) {
  const ppn = Number(ppnAmount || 0);
  if (!(ppn > 0)) return 'NONE';
  if (includedOverride === true) return 'INCLUDED';
  if (userEdited === true) return 'EXCLUDED';
  const sum = Number(sumLines || 0);
  const grand = Number(grandTotal || 0);
  if (grand > 0 && Math.abs(sum - grand) <= 5) return 'INCLUDED';
  return 'EXCLUDED';
}

export function formatAiRowDiscountSummary(row, fmtCost = formatAiNumericDisplay) {
  if (!row) return '';
  const qty = Number(row.qty || 0);
  const price = Number(row.unit_price || 0);
  const gross = Math.round(Math.max(0, qty * price));
  const net = computeAiRowLineSubtotal(row);
  const diffDisc = gross > net ? gross - net : 0;
  const rawDisc = Math.abs(Number(row.line_discount || 0));
  const disc = Math.max(rawDisc, diffDisc);
  const pct = String(row.discount_percent || '').trim();
  if (!pct && disc < 5) return '';
  const fmt = (v) => fmtCost(v) || formatAiNumericDisplay(v) || '0';
  const pctPart = pct ? `${pct}% · ` : '';
  return `Diskon baris: −Rp ${fmt(disc)} (${pctPart}dari Rp ${fmt(gross)} → Rp ${fmt(net)})`;
}

export function formatAiRowTaxHppNotice(item, header = {}, fmtCost = formatAiNumericDisplay) {
  const taxMode = normalizeTaxModeChoice(header?.tax_mode);
  const ppn = Math.max(0, Number(header?.ppn_amount || 0));
  if (!(ppn > 0)) return '';
  if (taxMode === 'INCLUDED') {
    return 'Sudah termasuk pajak.';
  }
  if (taxMode !== 'EXCLUDED') return '';
  const eff = Number(item?.effective_hpp || 0);
  if (!(eff > 0)) return '';
  const qty = Number(item?.qty || 0);
  const lineNet = item?.use_line_total_for_hpp
    ? Math.max(0, Number(item?.line_total ?? item?.line_subtotal ?? item?.subtotal ?? 0))
    : Math.max(0, qty * Number(item?.unit_price || 0) - Math.abs(Number(item?.line_discount || 0)));
  const rawPerUnit = qty > 0 ? Math.round((lineNet / qty) * 10000) / 10000 : Number(item?.unit_price || 0);
  const taxPart = Math.round(Math.max(0, eff - rawPerUnit) * 10000) / 10000;
  const unitName = String(item?.unit_name || 'PCS').trim().toUpperCase();
  const fmt = (v) => {
    const n = Number(v || 0);
    if (!(n > 0)) return '0';
    return fmtCost(n) || formatAiNumericDisplay(n) || '0';
  };
  return `Setelah pajak jadi Rp ${fmt(eff)} / ${unitName} (Rp ${fmt(rawPerUnit)} + pajak Rp ${fmt(taxPart)})`;
}

export function formatAiHppBasisSummary(header = {}, fmtCost = formatAiNumericDisplay, opts = {}) {
  const taxMode = normalizeTaxModeChoice(header?.tax_mode);
  const ppn = Math.max(0, Number(header?.ppn_amount || 0));
  if (taxMode === 'EXCLUDED' && ppn > 0) {
    return `Modal sudah termasuk pajak Rp ${fmtCost(ppn) || formatAiNumericDisplay(ppn)}.`;
  }
  if (taxMode === 'INCLUDED') {
    return 'Harga sudah termasuk pajak.';
  }
  const grandTotal = Number(header?.grand_total || 0);
  const sumLines = opts?.sumLines != null ? Number(opts.sumLines) : Number(header?.subtotal_ref || 0);
  if (grandTotal > 0 && sumLines > 0 && Math.abs(grandTotal - sumLines) > 5) {
    const diff = Math.round(Math.abs(grandTotal - sumLines));
    return `Beda Rp ${fmtCost(diff) || formatAiNumericDisplay(diff)} dari Total Nota (belum jelas pajak/ongkir/diskon).`;
  }
  return 'Harga belum termasuk pajak.';
}

export function formatMergeDocKindLabel(docKind) {
  const k = String(docKind || '').trim().toUpperCase();
  const map = {
    SURAT_JALAN: 'Surat Jalan',
    PELUNASAN: 'Bukti Pelunasan / Surat Bayar',
    SEMENTARA: 'Nota Sementara',
    RETUR: 'Nota Retur',
    KONSINYASI: 'Nota Konsinyasi',
    LANJUTAN: 'Halaman Lanjutan / Total',
  };
  return map[k] || 'Dokumen Pendukung';
}

export function shouldLoadMergeCandidates(purchase, ext) {
  const status = String(purchase?.status || '').toUpperCase();
  if (status === 'COMPLETED') return false;
  const photos = Array.isArray(purchase?.photos) ? purchase.photos : [];
  const photoCount = photos.length > 0 ? photos.length : Number(purchase?.photo_count || 0);
  if (photoCount <= 0) return false;
  const totalAmount = Number(purchase?.total_amount || 0);
  const items = Array.isArray(ext?.extracted_json?.items)
    ? ext.extracted_json.items
    : (Array.isArray(purchase?.items) ? purchase.items : []);
  const flags = Array.isArray(ext?.hard_flags) ? ext.hard_flags : [];
  const nonStdKinds = new Set(['SURAT_JALAN', 'PELUNASAN', 'SEMENTARA', 'RETUR', 'KONSINYASI', 'LANJUTAN']);
  // Never flag a real invoice that already has price/items + an attached SURAT_JALAN thumbnail.
  if (flags.some((f) => {
    const s = String(f || '');
    if (s === 'item_kosong') return true;
    if (s.startsWith('dokumen_non_standar:')) {
      if (s === 'dokumen_non_standar:SURAT_JALAN' && totalAmount > 0 && items.length > 0) return false;
      return true;
    }
    return false;
  })) return true;
  if (photos.length > 0 && !(totalAmount > 0 && items.length > 0) && photos.every((ph) => nonStdKinds.has(String(ph?.doc_type || '').toUpperCase()))) {
    return true;
  }
  if (items.length === 0 && totalAmount > 0) return true;
  return false;
}

export function formatSiblingRelayLabel(sib, fallbackIdx = 0, total = 0) {
  const idx = Number(sib?.index) > 0 ? Number(sib.index) : fallbackIdx + 1;
  const tot = Number(sib?.total) > 0 ? Number(sib.total) : total;
  const sup = String(sib?.supplier_name || '').trim();
  const label = sup || 'Belum diisi';
  return tot > 0 ? `Nota ${idx}/${tot} · ${label}` : `Nota ${idx} · ${label}`;
}

export function getNextSiblingPurchase(siblings, currentPurchaseId) {
  if (!Array.isArray(siblings) || siblings.length <= 1) return null;
  const idx = siblings.findIndex((s) => s && String(s.id) === String(currentPurchaseId));
  if (idx < 0 || idx + 1 >= siblings.length) return null;
  return siblings[idx + 1] || null;
}

export function resolveDocumentPhotoIndex(doc, photos) {
  if (!Array.isArray(photos) || photos.length === 0) return 0;
  const pageNum = Array.isArray(doc?.page_numbers) && doc.page_numbers.length > 0
    ? Number(doc.page_numbers[0])
    : 0;
  if (Number.isFinite(pageNum) && pageNum >= 1) {
    const byPageNo = photos.findIndex((ph) => Number(ph?.page_no) === pageNum);
    if (byPageNo >= 0) return byPageNo;
    if (pageNum - 1 < photos.length) return pageNum - 1;
  }
  return 0;
}

export function formatIndonesianDateShort(iso) {
  const s = String(iso ?? '').trim();
  if (!s) return '';
  const m = s.match(/^(\d{4})-(\d{2})-(\d{2})/);
  const months = ['Jan', 'Feb', 'Mar', 'Apr', 'Mei', 'Jun', 'Jul', 'Agu', 'Sep', 'Okt', 'Nov', 'Des'];
  if (m) {
    const day = parseInt(m[3], 10);
    const monIdx = parseInt(m[2], 10) - 1;
    if (monIdx >= 0 && monIdx < 12 && day >= 1 && day <= 31) {
      return `${day} ${months[monIdx]} ${m[1]}`;
    }
  }
  const d = new Date(s);
  if (Number.isNaN(d.getTime())) return '';
  return `${d.getDate()} ${months[d.getMonth()]} ${d.getFullYear()}`;
}

export function formatOlahNotaInfoSummary(header = {}, paymentStatus = 'UNKNOWN', taxMode = 'NONE') {
  const payMap = {
    PAID: 'Lunas',
    UNPAID: 'Tempo/Kredit',
    PARTIAL: 'Sebagian',
    UNKNOWN: 'Belum dicatat',
  };
  const taxMap = {
    INCLUDED: 'Termasuk PPN',
    EXCLUDED: 'PPN',
    NONE: 'Non-PPN',
  };
  const sup = String(header?.supplier_query || header?.supplier_name || '').trim() || 'Supplier belum dipilih';
  const dt = formatIndonesianDateShort(header?.purchase_date);
  const pay = payMap[String(paymentStatus || 'UNKNOWN').toUpperCase()] || 'Belum dicatat';
  const sales = String(header?.sales_name || '').trim();
  const tax = taxMap[String(taxMode || header?.tax_mode || 'NONE').toUpperCase()] || 'Non-PPN';
  return [sup, dt, pay, sales, tax].filter(Boolean).join(' · ');
}

function formatWaRupiah(amount) {
  const n = Math.max(0, Math.round(Number(amount) || 0));
  return n.toLocaleString('id-ID');
}

/**
 * Format daftar barang Olah Nota menjadi pesan WhatsApp bersih berbasis HPP final
 * (sudah dipotong diskon & ditambah pajak) untuk ditanyakan ke owner.
 */
export function buildAiReviewWaMessage(header = {}, items = []) {
  const list = Array.isArray(items) ? items : [];
  const invoiceNo = String(header?.invoice_no || '').trim() || 'Tanpa Nomor';
  const supplier = String(header?.supplier_query || header?.supplier_name || '').trim() || 'Supplier';
  const dateStr = formatIndonesianDateShort(header?.purchase_date);
  const subHeader = dateStr
    ? `${supplier} (${dateStr}) · Modal sudah bersih dari diskon / pajak`
    : `${supplier} · Modal sudah bersih dari diskon / pajak`;

  const itemBlocks = list.map((row, idx) => {
    const name = String(row?.product_query || '').trim() || String(row?.raw_name || '').trim() || 'Barang tanpa nama';
    const qty = Number(row?.qty || 0);
    const qtyDisplay = formatAiNumericDisplay(qty) || '0';
    const unitUpper = String(row?.unit_name || 'PCS').trim().toUpperCase() || 'PCS';
    const unitLower = unitUpper.toLowerCase();
    const unitHpp = row?.effective_hpp != null && row?.effective_hpp !== ''
      ? Number(row.effective_hpp)
      : Number(row?.unit_price || 0);
    const lineTotal = qty * unitHpp;
    return [
      `${idx + 1}. ${name}`,
      `   Beli: ${qtyDisplay} ${unitUpper} · Modal: Rp ${formatWaRupiah(unitHpp)}/${unitLower} (Total Rp ${formatWaRupiah(lineTotal)})`,
    ].join('\n');
  });

  const sections = [`*Cek Barang — ${invoiceNo}*\n${subHeader}`];
  if (itemBlocks.length > 0) {
    sections.push(itemBlocks.join('\n'));
  }
  sections.push(
    [
      'Balas per nomor ya:',
      '• Nama barang di toko',
      '• Dijual eceran apa aja & isinya? (misal: 1 bal = 200 pak, 1 bendel = 5 pak / 1 pail = 5 kg)',
      '• Harga jualnya (ecer / bendel / utuh) 🙏',
    ].join('\n')
  );
  return sections.join('\n\n');
}

function formatWaItemLine(row, num) {
  const name = String(row?.product_query || '').trim() || String(row?.raw_name || '').trim() || 'Barang tanpa nama';
  const qty = Number(row?.qty || 0);
  const qtyDisplay = formatAiNumericDisplay(qty) || '0';
  const unitUpper = String(row?.unit_name || 'PCS').trim().toUpperCase() || 'PCS';
  const unitLower = unitUpper.toLowerCase();
  const unitHpp = row?.effective_hpp != null && row?.effective_hpp !== ''
    ? Number(row.effective_hpp)
    : Number(row?.unit_price || 0);
  const lineTotal = qty * unitHpp;
  return [
    `${num}. ${name}`,
    `   Beli: ${qtyDisplay} ${unitUpper} · Modal: Rp ${formatWaRupiah(unitHpp)}/${unitLower} (Total Rp ${formatWaRupiah(lineTotal)})`,
  ].join('\n');
}

function normalizeWaItemKey(row) {
  const pid = String(row?.product_id || '').trim();
  if (pid) return `pid:${pid}`;
  const name = String(row?.product_query || row?.raw_name || '').trim().toLowerCase().replace(/\s+/g, ' ');
  return name ? `name:${name}` : '';
}

function productHasRetailPrice(product) {
  if (!product || product.is_active === false) return false;
  if (Number(product.retail_price || 0) > 0) return true;
  if (Array.isArray(product.units)) {
    return product.units.some((u) => Number(u?.retail_price || 0) > 0);
  }
  return false;
}

/**
 * Filter baris nota untuk WA: lewati barang yang sudah tertaut ke produk katalog
 * aktif yang sudah memiliki harga jual (retail_price > 0).
 */
export function filterWaItemsNeedingPrice(items = [], products = []) {
  const list = Array.isArray(items) ? items : [];
  const catalog = Array.isArray(products) ? products : [];
  if (!catalog.length) {
    return { items: list, skippedPriced: 0 };
  }
  const pricedById = new Map();
  for (const p of catalog) {
    if (p && p.id && productHasRetailPrice(p)) {
      pricedById.set(String(p.id), true);
    }
  }
  if (pricedById.size === 0) {
    return { items: list, skippedPriced: 0 };
  }
  const kept = [];
  let skippedPriced = 0;
  for (const row of list) {
    const pid = String(row?.product_id || '').trim();
    if (pid && pricedById.has(pid)) {
      skippedPriced += 1;
      continue;
    }
    kept.push(row);
  }
  return { items: kept, skippedPriced };
}

/**
 * Gabungkan beberapa nota menjadi 1 pesan WhatsApp dengan nomor urut bersambung (1..M),
 * deduplikasi barang yang sama lintas nota, dan 1 footer tunggal di paling bawah.
 */
export function buildAiReviewWaBatchMessage(entries = []) {
  const rawList = Array.isArray(entries) ? entries.filter((e) => Array.isArray(e?.items) && e.items.length > 0) : [];
  if (rawList.length === 0) return '';
  const seen = new Set();
  const list = [];
  for (const entry of rawList) {
    const uniqueItems = [];
    for (const row of entry.items) {
      const k = normalizeWaItemKey(row);
      if (k && seen.has(k)) continue;
      if (k) seen.add(k);
      uniqueItems.push(row);
    }
    if (uniqueItems.length > 0) {
      list.push({ ...entry, items: uniqueItems });
    }
  }
  if (list.length === 0) return '';
  if (list.length === 1) {
    return buildAiReviewWaMessage(list[0].header, list[0].items);
  }
  let globalIdx = 1;
  const blocks = list.map((entry, idx) => {
    const header = entry?.header || {};
    const invoiceNo = String(header?.invoice_no || '').trim() || 'Tanpa Nomor';
    const supplier = String(header?.supplier_query || header?.supplier_name || '').trim() || 'Supplier';
    const dateStr = formatIndonesianDateShort(header?.purchase_date);
    const subTitle = `*[${idx + 1}] ${invoiceNo} · ${supplier}${dateStr ? ` (${dateStr})` : ''}*`;
    const lines = entry.items.map((row) => formatWaItemLine(row, globalIdx++));
    return [subTitle, ...lines].join('\n');
  });
  const totalItems = globalIdx - 1;
  return [
    `*Cek Barang — ${list.length} Nota*\nModal sudah bersih dari diskon / pajak`,
    ...blocks,
    [
      `Balas per nomor (1–${totalItems}) ya:`,
      '• Nama barang di toko',
      '• Dijual eceran apa aja & isinya? (misal: 1 bal = 200 pak, 1 bendel = 5 pak / 1 pail = 5 kg)',
      '• Harga jualnya (ecer / bendel / utuh) 🙏',
    ].join('\n'),
  ].join('\n\n');
}

async function copyTextToClipboard(text) {
  if (typeof navigator !== 'undefined' && navigator.clipboard && typeof navigator.clipboard.writeText === 'function') {
    try {
      await navigator.clipboard.writeText(text);
      return true;
    } catch {
      // Fallback below for non-HTTPS or restricted clipboard contexts.
    }
  }
  if (typeof document === 'undefined' || !document.body) return false;
  const ta = document.createElement('textarea');
  ta.value = text;
  ta.setAttribute('readonly', '');
  ta.style.position = 'fixed';
  ta.style.left = '-9999px';
  document.body.appendChild(ta);
  ta.select();
  let ok = false;
  try {
    ok = document.execCommand('copy');
  } catch {
    ok = false;
  }
  document.body.removeChild(ta);
  return ok;
}

export function createDefaultCropRect() {
  return { x: 0, y: 0, w: 1, h: 1 };
}

export function updateCropRectDrag(rect = createDefaultCropRect(), handle = 'move', dxNorm = 0, dyNorm = 0, minSize = 0.08) {
  const minS = Math.max(0.02, Math.min(0.5, Number(minSize) || 0.08));
  const x0 = Math.max(0, Math.min(1 - minS, Number(rect?.x ?? 0)));
  const y0 = Math.max(0, Math.min(1 - minS, Number(rect?.y ?? 0)));
  const w0 = Math.max(minS, Math.min(1 - x0, Number(rect?.w ?? 1)));
  const h0 = Math.max(minS, Math.min(1 - y0, Number(rect?.h ?? 1)));
  const r0 = x0 + w0;
  const b0 = y0 + h0;
  const dx = Number(dxNorm) || 0;
  const dy = Number(dyNorm) || 0;

  if (handle === 'move') {
    return {
      x: Math.max(0, Math.min(1 - w0, x0 + dx)),
      y: Math.max(0, Math.min(1 - h0, y0 + dy)),
      w: w0,
      h: h0,
    };
  }
  let left = x0;
  let top = y0;
  let right = r0;
  let bottom = b0;
  if (handle === 'w' || handle === 'nw' || handle === 'sw') {
    left = Math.max(0, Math.min(right - minS, x0 + dx));
  }
  if (handle === 'e' || handle === 'ne' || handle === 'se') {
    right = Math.min(1, Math.max(left + minS, r0 + dx));
  }
  if (handle === 'n' || handle === 'nw' || handle === 'ne') {
    top = Math.max(0, Math.min(bottom - minS, y0 + dy));
  }
  if (handle === 's' || handle === 'sw' || handle === 'se') {
    bottom = Math.min(1, Math.max(top + minS, b0 + dy));
  }
  return {
    x: left,
    y: top,
    w: right - left,
    h: bottom - top,
  };
}

export function computeCropPixelBounds(rect, width, height) {
  const natW = Math.max(1, Math.round(Number(width) || 0));
  const natH = Math.max(1, Math.round(Number(height) || 0));
  const x = Math.max(0, Math.min(1, Number(rect?.x ?? 0)));
  const y = Math.max(0, Math.min(1, Number(rect?.y ?? 0)));
  const w = Math.max(0.01, Math.min(1 - x, Number(rect?.w ?? 1)));
  const h = Math.max(0.01, Math.min(1 - y, Number(rect?.h ?? 1)));
  const sx = Math.max(0, Math.min(natW - 1, Math.round(x * natW)));
  const sy = Math.max(0, Math.min(natH - 1, Math.round(y * natH)));
  const sw = Math.max(1, Math.min(natW - sx, Math.round(w * natW)));
  const sh = Math.max(1, Math.min(natH - sy, Math.round(h * natH)));
  return { sx, sy, sw, sh };
}

export function createAiReviewState() {
  return {
    open: false,
    loading: false,
    committing: false,
    splitting: false,
    dirty: false,
    confirmDiscardOpen: false,
    pendingQueueSkip: false,
    queueMode: '',
    confirmCommitOpen: false,
    confirmExtractOpen: false,
    confirmDeletePhotoOpen: false,
    confirmDeleteDraftOpen: false,
    deletingDraft: false,
    reopenConfirmOpen: false,
    reopenReason: '',
    reopenSubmitting: false,
    reopenError: '',
    reopenUsedDetails: [],
    mergeDocKind: '',
    mergeIsNonStandalone: false,
    mergeCandidatesLoading: false,
    mergeCandidates: [],
    mergeShowAllCandidates: false,
    mergeSearchOpen: false,
    mergeSearchQuery: '',
    mergeSearchResults: [],
    mergeSearchLoading: false,
    mergeConfirmTarget: null,
    mergingPhoto: false,
    mergeError: '',
    uploadingPhoto: false,
    deletingPhoto: false,
    markPaidOpen: false,
    markPaidNote: '',
    confirmUnpaidOpen: false,
    updatingPayment: false,
    notes: '',
    error: '',
    fieldErrors: {},
    activeTab: 'items',
    itemFilter: 'all',
    activeItemKey: '',
    headerMenuOpen: false,
    purchaseStatus: 'DRAFT',
    committedAt: '',
    paymentStatus: 'UNKNOWN',
    siblings: [],
    photoZoom: 1,
    photoPanX: 0,
    photoPanY: 0,
    photoStageW: 0,
    photoStageH: 0,
    photoNatW: 0,
    photoNatH: 0,
    magnifier: createDefaultMagnifierState(),
    cropMode: false,
    cropRect: createDefaultCropRect(),
    cropKeepOriginal: false,
    cropSaving: false,
    purchaseId: '',
    extractionId: '',
    status: '',
    isStale: false,
    photos: [],
    activePhotoIndex: 0,
    documents: [],
    hardFlags: [],
    aiNotes: [],
    intentMode: 'NEW',
    taxMode: 'NONE',
    taxConflict: false,
    affectStock: true,
    updateHppMaster: true,
    header: {
      supplier_id: '',
      supplier_name: '',
      supplier_query: '',
      supplier_picker_open: false,
      supplier_highlight_idx: -1,
      supplier_creating: false,
      invoice_no: '',
      purchase_date: '',
      sales_name: '',
      payment_term: '',
      due_date: '',
      po_no: '',
      so_no: '',
      show_po_so: false,
      extra_metadata_pairs: [],
      show_extra_meta: false,
      tax_mode: 'NONE',
      items_already_gross: false,
      ppn_amount: 0,
      ppn_amount_display: '',
      ppn_rate_input: '11',
      ppn_included_override: false,
      tax_user_edited: false,
      paper_grand_total: 0,
      discount_total: 0,
      discount_total_display: '',
      discount_rate_input: '',
      rounding: 0,
      grand_total: 0,
      grand_total_display: '',
      subtotal_ref: 0,
    },
    items: [],
  };
}

export function getAiExtractionBadgeInfo(status) {
  const key = String(status || '').toUpperCase();
  const label = AI_EXTRACTION_LABELS[key] || '';
  if (!label) return null;
  let tone = 'neutral';
  if (key === 'READY_REVIEW' || key === 'SUCCEEDED' || key === 'COMMITTED') tone = 'ok';
  else if (key === 'NEEDS_REVIEW' || key === 'STALE') tone = 'warn';
  else if (key === 'FAILED') tone = 'error';
  else if (key === 'QUEUED' || key === 'PROCESSING') tone = 'busy';
  return { status: key, label, tone };
}

export function computeAiRowLineSubtotal(item) {
  if (!item) return 0;
  if (item.use_line_total_for_hpp) {
    const rawTotal = Number(item.line_total ?? item.line_subtotal ?? item.subtotal ?? 0);
    if (Number.isFinite(rawTotal) && rawTotal >= 0) {
      return Math.round(rawTotal);
    }
  }
  const qty = Number(item.qty || 0);
  const price = Number(item.unit_price || 0);
  const disc = Math.abs(Number(item.line_discount || 0));
  return Math.round(Math.max(0, qty * price - disc));
}

export function computeAiRowEffectiveHpp(item, header = {}) {
  if (!item?._hppDirty && item?.effective_unit_hpp_backend != null && Number.isFinite(Number(item.effective_unit_hpp_backend))) {
    return Math.round(Number(item.effective_unit_hpp_backend) * 10000) / 10000;
  }
  const qty = Number(item?.qty || 0);
  if (!(qty > 0)) return 0;
  const lineNet = item?.use_line_total_for_hpp
    ? Math.max(0, Number(item?.line_total ?? item?.line_subtotal ?? item?.subtotal ?? 0))
    : Math.max(0, qty * Number(item?.unit_price || 0) - Math.abs(Number(item?.line_discount || 0)));
  const baseUnitNet = lineNet / qty;
  const taxMode = normalizeTaxModeChoice(header?.tax_mode);
  const bypassGrossGuard = Boolean(header?.tax_user_edited) && taxMode === 'EXCLUDED';
  const ppn = taxMode === 'EXCLUDED' && (bypassGrossGuard || !header?.items_already_gross)
    ? Math.max(0, Number(header?.ppn_amount || 0))
    : 0;
  const sumRef = Number(header?.subtotal_ref || 0);
  const headerDisc = Math.abs(Number(header?.discount_total || 0));
  if (sumRef > 0 && (ppn > 0 || headerDisc > 0)) {
    const ratio = lineNet / sumRef;
    const allocatedNet = Math.max(0, lineNet - headerDisc * ratio + ppn * ratio);
    return Math.round((allocatedNet / qty) * 10000) / 10000;
  }
  return Math.round(baseUnitNet * 10000) / 10000;
}

export function computeAiReviewEffectiveTotal(header = {}, items = []) {
  const list = Array.isArray(items) ? items : [];
  const sumLines = list.length > 0
    ? list.reduce((sum, it) => sum + computeAiRowLineSubtotal(it), 0)
    : Number(header?.subtotal_ref || 0);
  if (header?.tax_user_edited && sumLines > 0) {
    const taxMode = normalizeTaxModeChoice(header?.tax_mode);
    const ppn = taxMode === 'EXCLUDED' ? Math.max(0, Number(header?.ppn_amount || 0)) : 0;
    const disc = Math.abs(Number(header?.discount_total || 0));
    const round = Number(header?.rounding || 0);
    return Math.max(0, Math.round(sumLines - disc + round + ppn));
  }
  return Math.max(0, Math.round(Number(header?.grand_total || 0)));
}

export function computeAiReviewTotalDiff(header, items) {
  const list = Array.isArray(items) ? items : [];
  if (list.length === 0) return { total: 0, itemsTotal: 0, diff: 0 };
  const itemsTotal = list.reduce((sum, it) => sum + computeAiRowLineSubtotal(it), 0);
  const taxMode = normalizeTaxModeChoice(header?.tax_mode);
  const bypassGrossGuard = Boolean(header?.tax_user_edited) && taxMode === 'EXCLUDED';
  const ppn = taxMode === 'EXCLUDED' && (bypassGrossGuard || !header?.items_already_gross)
    ? Math.max(0, Number(header?.ppn_amount || 0))
    : 0;
  const total = header?.tax_user_edited
    ? computeAiReviewEffectiveTotal(header, list)
    : Number(header?.grand_total || 0);
  if (total <= 0) return { total: 0, itemsTotal: Math.round(itemsTotal), diff: 0 };
  const diff = Math.round(total - (itemsTotal + ppn));
  return { total, itemsTotal: Math.round(itemsTotal), diff };
}

export function getNormalizedCatalogUnits(product) {
  if (!product) return [];
  const baseName = String(product.base_unit || 'PCS').trim().toUpperCase() || 'PCS';
  const rawUnits = Array.isArray(product.units) ? product.units : [];
  const byName = new Map();

  for (const u of rawUnits) {
    const name = String(u?.unit_name || u?.unit || u?.name || '').trim().toUpperCase();
    if (!name) continue;
    const conv = Number(u?.conversion_qty ?? u?.conversion ?? 1);
    const validConv = Number.isFinite(conv) && conv > 0 ? conv : 1;
    const retail = Math.max(0, Number(u?.retail_price || 0));
    const wsMin = Math.max(0, Number(u?.wholesale_min_qty || 0));
    const wsPrice = Math.max(0, Number(u?.wholesale_price || 0));
    byName.set(name, {
      unit_name: name,
      conversion_qty: name === baseName ? 1 : validConv,
      retail_price: retail,
      wholesale_min_qty: wsMin,
      wholesale_price: wsPrice,
      is_base: name === baseName,
    });
  }

  if (!byName.has(baseName)) {
    byName.set(baseName, {
      unit_name: baseName,
      conversion_qty: 1,
      retail_price: Math.max(0, Number(product.retail_price || 0)),
      wholesale_min_qty: 0,
      wholesale_price: 0,
      is_base: true,
    });
  }

  return Array.from(byName.values()).sort((a, b) => {
    if (a.is_base && !b.is_base) return -1;
    if (!a.is_base && b.is_base) return 1;
    return a.conversion_qty - b.conversion_qty;
  });
}

export function estimateCatalogUnitConversions(buyUnitCost, product) {
  const cost = Number(buyUnitCost || 0);
  if (!(cost > 0) || !product) return { basis: 'none', entries: [] };
  const units = getNormalizedCatalogUnits(product);
  if (units.length === 0) return { basis: 'none', entries: [] };

  const costPrice = Number(product.cost_price || 0);
  const entries = [];
  if (costPrice > 0) {
    for (const u of units) {
      const perUnitModal = costPrice * u.conversion_qty;
      if (!(perUnitModal > 0)) continue;
      const approx = cost / perUnitModal;
      if (approx >= 0.5) {
        entries.push({
          unit_name: u.unit_name,
          conversion_qty: u.conversion_qty,
          is_base: u.is_base,
          approx_qty: Math.round(approx * 10) / 10,
          ref_price: perUnitModal,
          basis: 'cost',
        });
      }
    }
    return { basis: entries.length > 0 ? 'cost' : 'none', entries };
  }

  for (const u of units) {
    const retail = Number(u.retail_price || 0);
    if (!(retail > 0)) continue;
    const approx = cost / retail;
    if (approx >= 0.5) {
      entries.push({
        unit_name: u.unit_name,
        conversion_qty: u.conversion_qty,
        is_base: u.is_base,
        approx_qty: Math.round(approx * 10) / 10,
        ref_price: retail,
        basis: 'retail',
      });
    }
  }
  return { basis: entries.length > 0 ? 'retail' : 'none', entries };
}

export function countNewCatalogProductsInAiReview(items) {
  const list = Array.isArray(items) ? items : [];
  return list.filter((it) => it && !String(it.product_id || '').trim()).length;
}

export function findPotentialDuplicatePurchase(purchases, candidate) {
  const list = Array.isArray(purchases) ? purchases : [];
  if (!candidate) return null;
  const selfId = String(candidate.purchaseId || candidate.id || '').trim();
  const candDate = String(candidate.purchase_date || '').trim();
  const candTotal = Number(candidate.total_amount || 0);
  if (!candDate || candTotal <= 0) return null;
  const normSup = (v) => String(v || '').toLowerCase().replace(/^(pt\.?|cv\.?|ud\.?|toko)\s+/i, '').replace(/[^a-z0-9]+/g, ' ').trim();
  const candSupId = String(candidate.supplier_id || '').trim();
  const candSupNorm = normSup(candidate.supplier_name || candidate.supplier_query || '');
  if (!candSupId && !candSupNorm) return null;

  for (const p of list) {
    if (!p || String(p.id || '').trim() === selfId) continue;
    const pDate = String(p.purchase_date || '').trim();
    const pTotal = Number(p.total_amount || 0);
    if (pDate !== candDate || pTotal <= 0 || Math.abs(pTotal - candTotal) > 1) continue;
    const pSupId = String(p.supplier_id || '').trim();
    const pSupNorm = normSup(p.supplier_name || '');
    const sameSupplier = (candSupId && pSupId && candSupId === pSupId)
      || (candSupNorm && pSupNorm && candSupNorm === pSupNorm);
    if (sameSupplier) return p;
  }
  return null;
}

export function formatAiCommitErrorMessage(err) {
  const code = String(err?.code || '').trim();
  const status = Number(err?.status) || 0;
  if (code === 'unit_has_customer_prices') {
    return 'Satuan masih dipakai harga kontrak pelanggan dan tidak bisa dihapus. Pertahankan satuan lama sebagai satuan sekunder.';
  }
  if (code === 'product_in_active_opname') {
    return 'Satuan dasar belum bisa diubah karena barang sedang masuk sesi opname aktif.';
  }
  if (code === 'purchase_already_committed' || status === 409) {
    return 'Nota ini sudah disimpan oleh admin lain. Tutup lalu muat ulang daftar nota.';
  }
  if (status === 403) {
    return 'Akses simpan nota khusus Owner atau Manager.';
  }
  return err?.message || 'Gagal menerapkan draft nota.';
}

export function buildAiCommitPayload(d, nowDateKey = '') {
  const mode = String(d?.intentMode || (d?.affectStock ? 'NEW' : 'ARCHIVE')).toUpperCase();
  const isReference = mode === 'REFERENCE';
  const isNew = mode === 'NEW';
  const extraMetadata = {};
  for (const pair of (d?.header?.extra_metadata_pairs || [])) {
    const k = String(pair?.key || '').trim();
    if (k) extraMetadata[k] = String(pair?.value || '').trim();
  }
  if (d?.header?.po_no) extraMetadata.po_no = String(d.header.po_no).trim();
  if (d?.header?.so_no) extraMetadata.so_no = String(d.header.so_no).trim();
  if (d?.header?.payment_term) extraMetadata.payment_term = String(d.header.payment_term).trim();

  const dueDate = normalizeIsoDate(d?.header?.due_date);
  const purchaseDate = normalizeIsoDate(d?.header?.purchase_date) || nowDateKey;
  const taxMode = normalizeTaxModeChoice(d?.header?.tax_mode);
  const ppnAmount = Math.max(0, Math.round(Number(d?.header?.ppn_amount || 0)));
  const discountTotal = Math.max(0, Math.round(Number(d?.header?.discount_total || 0)));
  extraMetadata.discount_total = discountTotal;

  const payload = {
    applied_extraction_id: d?.extractionId || undefined,
    idempotency_key: `commit-${d?.purchaseId || ''}-${d?.extractionId || Date.now()}`,
    supplier_id: d?.header?.supplier_id || undefined,
    invoice_no: String(d?.header?.invoice_no || '').trim(),
    purchase_date: purchaseDate,
    sales_name: String(d?.header?.sales_name || '').trim(),
    accounting_role: isReference ? 'REFERENCE_ONLY' : 'PRIMARY',
    affect_stock: isNew,
    update_hpp: isNew,
    tax_mode: taxMode,
    ppn_amount: ppnAmount,
    extra_metadata: extraMetadata,
    items: (d?.items || []).map((it) => {
      const convNum = resolveAiPurchaseUnitConversion(it);
      const rawUnitCost = Number(it?.effective_hpp || it?.unit_price || 0);
      const unitCost4 = Math.round(rawUnitCost * 10000) / 10000;
      const itemPayload = {
        raw_item_name: String(it?.raw_name || '').trim(),
        product_id: it?.product_id || undefined,
        unit_name: String(it?.unit_name || 'PCS').trim().toUpperCase(),
        qty: Number(it?.qty || 0),
        unit_cost: unitCost4,
        save_alias: !isReference
          && Boolean(String(it?.raw_name || '').trim())
          && Boolean(it?.product_id || String(it?.product_query || it?.raw_name || '').trim()),
      };
      if (!it?.product_id) {
        const inlineName = String(it?.product_query || it?.raw_name || '').trim();
        if (inlineName) itemPayload.product_name = inlineName;
        itemPayload.base_unit = String(it?.base_unit || it?.unit_name || 'PCS').trim().toUpperCase();
      }
      if (it?.rack_location && String(it.rack_location).trim()) {
        itemPayload.rack_location = String(it.rack_location).trim().toUpperCase();
      }
      if (it?.location_id && String(it.location_id).trim()) {
        itemPayload.location_id = String(it.location_id).trim();
      }
      if (it?.track_expiry === true || String(it?.expiry_date || '').trim()) {
        itemPayload.track_expiry = true;
      }
      const normExp = normalizeIsoDate(it?.expiry_date);
      if (normExp) {
        itemPayload.expiry_date = normExp;
      }
      if (it?.use_line_total_for_hpp) {
        itemPayload.use_line_total_for_hpp = true;
        const sub = Math.round(computeAiRowLineSubtotal(it));
        if (sub > 0) itemPayload.subtotal = sub;
      }
      if (Array.isArray(it?.units) && it.units.length > 0) {
        itemPayload.units = it.units.map((u) => {
          const uName = String(u?.unit || '').trim().toUpperCase();
          const uConv = parseAiNumericInput(u?.conversion) || 1;
          const uRetail = Math.round(Number(String(u?.retail_price ?? '0').replace(/[^0-9]/g, '') || 0));
          const wsMinRaw = String(u?.wholesale_min_qty ?? '').trim();
          const wsPriceRaw = String(u?.wholesale_price ?? '').trim();
          const wsMin = wsMinRaw ? parseAiNumericInput(wsMinRaw) : 0;
          const wsPrice = wsPriceRaw ? Math.round(Number(wsPriceRaw.replace(/[^0-9]/g, '') || 0)) : 0;
          const mapped = {
            unit: uName,
            conversion: Math.round(uConv * 1000) / 1000,
            retail_price: uRetail,
            is_base: Boolean(u?.is_base),
          };
          if (wsMin > 0) mapped.wholesale_min_qty = Math.round(wsMin * 1000) / 1000;
          if (wsPrice > 0) mapped.wholesale_price = wsPrice;
          return mapped;
        }).filter((u) => u.unit);
        if (it?.replace_units) itemPayload.replace_units = true;
      }
      if (convNum > 0 && (it?.unit_conversion_required || it?.unit_conversion_custom || Math.abs(convNum - 1) > 0.0001)) {
        itemPayload.unit_conversion = convNum;
      }
      return itemPayload;
    }),
  };
  if (dueDate) {
    payload.due_date = dueDate;
  }
  const effectiveTotal = d?.header?.tax_user_edited
    ? computeAiReviewEffectiveTotal(d.header, d.items)
    : Math.max(0, Math.round(Number(d?.header?.grand_total || 0)));
  if (effectiveTotal > 0) {
    payload.total_amount = effectiveTotal;
    if (d?.header?.tax_user_edited) {
      payload.grand_total = effectiveTotal;
    }
  }
  return payload;
}

export async function compressReceiptImageToWebp(file, compressor) {
  let result = null;
  for (const [maxDim, quality] of RECEIPT_WEBP_STEPS) {
    result = await compressor(file, maxDim, quality, { includeDataUrl: false });
    if (!result?.blob || result.blob.size <= RECEIPT_MAX_BYTES) {
      return result;
    }
  }
  return result;
}

export function createReceiptViewerState() {
  return {
    open: false,
    mode: 'draft',
    readonly: false,
    title: '',
    subtitle: '',
    purchaseId: '',
    photos: [],
    pendingDeleteIds: [],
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
    dirty: false,
    headerDirty: false,
    supplierPickerOpen: false,
    supplierQuery: '',
    supplierCreating: false,
    composerFocused: false,
    saving: false,
    statusText: '',
    menuOpen: false,
    error: '',
    qualityWarning: '',
    pendingAppend: false,
  };
}

function makeLocalPhoto(file, idx, normalizeRotationDeg) {
  return {
    id: '',
    _localId: `draft-${Date.now()}-${idx}-${Math.random().toString(36).slice(2, 7)}`,
    _file: file,
    _isBlobUrl: true,
    _uploadFailed: false,
    _dirtyMeta: false,
    photo_url: URL.createObjectURL(file),
    doc_type: 'AUTO',
    doc_type_custom: '',
    note: '',
    rotation_deg: normalizeRotationDeg(0),
  };
}

function mapExistingPhoto(ph, idx, normalizeRotationDeg) {
  return {
    id: ph.id || '',
    _localId: ph.id || `ex-${idx}`,
    _file: null,
    _isBlobUrl: false,
    _uploadFailed: false,
    _dirtyMeta: false,
    photo_url: ph.photo_url || '',
    doc_type: ph.doc_type || 'AUTO',
    doc_type_custom: ph.doc_type_custom || '',
    note: ph.note || '',
    rotation_deg: normalizeRotationDeg(ph.rotation_deg || 0),
  };
}

function buildLocalPurchase(d, toLocalDateKey, normalizeRotationDeg) {
  const localId = d.purchaseId || `local-pur-${Date.now()}`;
  return {
    id: localId,
    supplier_id: d.supplierId || null,
    invoice_no: '',
    purchase_date: d.purchaseDate || toLocalDateKey(new Date()),
    payment_status: d.paymentStatus || 'UNKNOWN',
    expense_category: d.expenseCategory || 'UNSET',
    affect_stock: d.affectStock !== false,
    status: d.supplierId ? 'COMPLETED' : 'NEEDS_SUPPLIER',
    receipt_photo_url: d.photos[0]?.photo_url || '',
    photos: d.photos.map((ph, idx) => ({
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
}

function syncPurchasePhotosFromViewer(purchase, viewerPhotos, normalizeRotationDeg) {
  if (!purchase) return;
  const prevById = new Map(
    (Array.isArray(purchase.photos) ? purchase.photos : [])
      .filter((prev) => prev && prev.id)
      .map((prev) => [prev.id, prev]),
  );
  purchase.photos = viewerPhotos.map((ph) => {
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
  purchase.receipt_photo_url = purchase.photos[0]?.photo_url || '';
}

export function createReceiptCaptureMethods(deps) {
  const {
    apiClient,
    compressImageToWebp,
    revokeBlobUrl,
    normalizeRotationDeg,
    clampViewerZoom,
    computeReceiptFitScale,
    buildPhotoPatchPayload,
    PURCHASE_DOC_TYPE_OPTIONS,
    MAX_RECEIPT_BYTES,
    toLocalDateKey,
  } = deps;

  return {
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
      const zoom = clampViewerZoom(d.zoom || 1);
      const fit = computeFittedPhotoDimensions(d.stageW, d.stageH, d.natW, d.natH, deg);
      const hasFit = fit.fitW > 0 && fit.fitH > 0;
      const scale = hasFit ? zoom : this.activeReceiptFitScale * zoom;
      const clamped = hasFit
        ? computeClampedPan(d.stageW, d.stageH, fit.fitW, fit.fitH, zoom, deg, d.panX, d.panY)
        : { panX: Number(d.panX || 0), panY: Number(d.panY || 0) };
      return `translate3d(${clamped.panX}px, ${clamped.panY}px, 0) scale(${scale}) rotate(${deg}deg)`;
    },

    get activeReceiptImageStyle() {
      const d = this.receiptViewerDlg;
      const p = this.activeReceiptPhoto;
      if (!d || !p) return '';
      const deg = normalizeRotationDeg(p.rotation_deg || 0);
      const fit = computeFittedPhotoDimensions(d.stageW, d.stageH, d.natW, d.natH, deg);
      const sizeCss = fit.fitW > 0 && fit.fitH > 0
        ? `width:${fit.fitW}px; height:${fit.fitH}px; max-width:none; max-height:none;`
        : 'max-width:100%; max-height:100%; object-fit:contain;';
      return `${sizeCss} transform-origin: center center; transform: ${this.activeReceiptImageTransform};`;
    },

    get activeAiPhotoStyle() {
      const d = this.aiReviewDlg;
      const p = d?.photos?.[d.activePhotoIndex];
      if (!d || !p) return '';
      const deg = normalizeRotationDeg(p.rotation_deg || 0);
      const zoom = clampViewerZoom(d.photoZoom || 1);
      const stageW = Math.max(0, (d.photoStageW || 0) - 16);
      const stageH = Math.max(0, (d.photoStageH || 0) - 16);
      const fit = computeFittedPhotoDimensions(stageW, stageH, d.photoNatW, d.photoNatH, deg);
      const hasFit = fit.fitW > 0 && fit.fitH > 0;
      const clamped = hasFit
        ? computeClampedPan(stageW, stageH, fit.fitW, fit.fitH, zoom, deg, d.photoPanX, d.photoPanY)
        : { panX: Number(d.photoPanX || 0), panY: Number(d.photoPanY || 0) };
      const sizeCss = hasFit
        ? `width:${fit.fitW}px; height:${fit.fitH}px; max-width:none; max-height:none;`
        : 'max-width:100%; max-height:100%; object-fit:contain;';
      return `${sizeCss} transform-origin: center center; transform: translate3d(${clamped.panX}px, ${clamped.panY}px, 0) scale(${zoom}) rotate(${deg}deg);`;
    },

    get activeAiPhotoVisSize() {
      const d = this.aiReviewDlg;
      const p = d?.photos?.[d.activePhotoIndex];
      if (!d || !p) return { visW: 0, visH: 0 };
      const deg = normalizeRotationDeg(p.rotation_deg || 0);
      const stageW = Math.max(0, (d.photoStageW || 0) - 16);
      const stageH = Math.max(0, (d.photoStageH || 0) - 16);
      const fit = computeFittedPhotoDimensions(stageW, stageH, d.photoNatW, d.photoNatH, deg);
      return { visW: fit.visW || 0, visH: fit.visH || 0 };
    },

    get receiptDocTypeChoices() {
      return PURCHASE_DOC_TYPE_OPTIONS.filter((opt) => opt.value !== 'ALL');
    },

    get viewerSupplierName() {
      const id = this.receiptViewerDlg?.supplierId;
      if (!id) return '';
      const sup = (this.suppliers || []).find((s) => s && s.id === id);
      return sup ? sup.name : '';
    },

    get filteredViewerSuppliers() {
      const q = String(this.receiptViewerDlg?.supplierQuery || '').trim().toLowerCase();
      const list = (this.suppliers || []).filter((s) => {
        if (!s || s.is_active === false) return false;
        if (!q) return true;
        return String(s.name || '').toLowerCase().includes(q);
      });
      return list.slice(0, 20);
    },

    get viewerSupplierExactMatch() {
      const q = String(this.receiptViewerDlg?.supplierQuery || '').trim().toLowerCase();
      if (!q) return true;
      return (this.suppliers || []).some(
        (s) => s && s.is_active !== false && String(s.name || '').trim().toLowerCase() === q,
      );
    },

    get hasFailedReceiptUploads() {
      return (this.receiptViewerDlg?.photos || []).some((ph) => ph && ph._uploadFailed);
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

    get receiptViewerSubmitLabel() {
      const d = this.receiptViewerDlg;
      if (d?.saving) return d.statusText || 'Menyimpan...';
      const photos = Array.isArray(d?.photos) ? d.photos : [];
      const hasNew = photos.some((p) => p && !p.id && Boolean(p._file));
      if (hasNew && this.dataSource === 'api') {
        return photos.length > 1 ? `Proses AI (${photos.length} foto)` : 'Simpan & Baca AI';
      }
      return 'Simpan';
    },

    triggerDirectReceiptCamera(mode = 'draft', supplierId = '') {
      const isAppend = mode === 'append';
      this.receiptViewerDlg.pendingAppend = isAppend;
      if (!isAppend) {
        const cleanSup = String(supplierId || '').trim();
        this._pendingDraftSupplierId = (cleanSup && !cleanSup.startsWith('__')) ? cleanSup : '';
      }
      const input = this.$refs?.receiptNativeCameraInput;
      if (!input) return;
      input.value = '';
      input.click();
    },

    triggerDirectReceiptGallery(mode = 'draft', supplierId = '') {
      const isAppend = mode === 'append';
      this.receiptViewerDlg.pendingAppend = isAppend;
      if (!isAppend) {
        const cleanSup = String(supplierId || '').trim();
        this._pendingDraftSupplierId = (cleanSup && !cleanSup.startsWith('__')) ? cleanSup : '';
      }
      const input = this.$refs?.receiptFilePicker;
      if (!input) return;
      input.value = '';
      input.click();
    },

    handleDirectReceiptFiles(event, mode = 'draft') {
      const files = Array.from(event?.target?.files || []);
      if (files.length === 0) {
        this.receiptViewerDlg.pendingAppend = false;
        return;
      }
      const isAppend = this.receiptViewerDlg.open && (mode === 'append' || this.receiptViewerDlg.pendingAppend);
      this.receiptViewerDlg.pendingAppend = false;
      const newItems = files.map((file, idx) => makeLocalPhoto(file, idx, normalizeRotationDeg));

      if (isAppend) {
        const startIdx = this.receiptViewerDlg.photos.length;
        this.receiptViewerDlg.photos.push(...newItems);
        this.receiptViewerDlg.activeIndex = startIdx;
        this.receiptViewerDlg.dirty = true;
        this.receiptViewerDlg.error = '';
        this.resetReceiptZoom();
        return;
      }

      this._openViewerWithDraftPhotos(newItems);
    },

    _openViewerWithDraftPhotos(photos) {
      this._revokeReceiptDraftUrls(this.receiptViewerDlg.photos);
      this._resetReceiptGestureState();
      const prefillSupplierId = this._pendingDraftSupplierId || '';
      this._pendingDraftSupplierId = '';
      this.receiptViewerDlg = {
        ...createReceiptViewerState(),
        open: true,
        mode: 'draft',
        photos,
        supplierId: prefillSupplierId,
        expenseCategory: 'UNSET',
        paymentStatus: 'UNKNOWN',
        affectStock: true,
        purchaseDate: toLocalDateKey(new Date()),
        dirty: true,
      };
      this.openDialog('receiptViewerDialog');
      this._bindReceiptViewerResize();
      this.$nextTick(() => this._measureReceiptStage());
    },

    openReceiptFilePicker(mode = 'draft', purchase = null) {
      if (mode === 'existing' && purchase?.id) {
        this.receiptViewerDlg.purchaseId = purchase.id;
      }
      this.triggerDirectReceiptGallery(mode);
    },

    handleReceiptFileSelection(event) {
      this.handleDirectReceiptFiles(event);
    },

    handleReceiptNativeCameraSelection(event) {
      this.handleDirectReceiptFiles(event);
    },

    openPhotoViewer({ photos = [], initialIndex = 0, title = '', subtitle = '' } = {}) {
      const normalized = (Array.isArray(photos) ? photos : [])
        .map((item, idx) => {
          if (typeof item === 'string') {
            const url = item.trim();
            return url ? { _localId: `ro-${idx}`, id: '', photo_url: url, doc_type: 'AUTO', doc_type_custom: '', note: '', rotation_deg: 0, _isBlobUrl: false } : null;
          }
          if (!item || typeof item !== 'object') return null;
          const url = String(item.photo_url || item.url || '').trim();
          if (!url) return null;
          return {
            _localId: item._localId || item.id || `ro-${idx}`,
            id: item.id || '',
            photo_url: url,
            doc_type: item.doc_type || 'AUTO',
            doc_type_custom: item.doc_type_custom || '',
            note: item.note || item.caption || '',
            rotation_deg: normalizeRotationDeg(item.rotation_deg || 0),
            _isBlobUrl: false,
          };
        })
        .filter(Boolean);
      if (normalized.length === 0) return false;
      const safeIndex = Math.max(0, Math.min(normalized.length - 1, Number(initialIndex) || 0));
      this._revokeReceiptDraftUrls(this.receiptViewerDlg.photos);
      this._resetReceiptGestureState();
      this.receiptViewerDlg = {
        ...createReceiptViewerState(),
        open: true,
        mode: 'readonly',
        readonly: true,
        title: String(title || '').trim(),
        subtitle: String(subtitle || '').trim(),
        photos: normalized,
        activeIndex: safeIndex,
      };
      this.openDialog('receiptViewerDialog');
      this._bindReceiptViewerResize();
      this.$nextTick(() => this._measureReceiptStage());
      return true;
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
        ...createReceiptViewerState(),
        open: true,
        mode: 'existing',
        purchaseId: purchase.id,
        photos: rawPhotos.map((ph, idx) => mapExistingPhoto(ph, idx, normalizeRotationDeg)),
        expenseCategory: purchase.expense_category || 'UNSET',
        paymentStatus: purchase.payment_status || 'UNKNOWN',
        affectStock: purchase.affect_stock !== false,
        supplierId: purchase.supplier_id || '',
        purchaseDate: purchase.purchase_date || toLocalDateKey(new Date()),
      };
      this.openDialog('receiptViewerDialog');
      this._bindReceiptViewerResize();
      this.$nextTick(() => this._measureReceiptStage());
    },

    closeReceiptViewer() {
      this.closeDialog('receiptViewerDialog');
    },

    onReceiptViewerClose() {
      this._revokeReceiptDraftUrls(this.receiptViewerDlg.photos);
      this._unbindReceiptViewerResize();
      this._resetReceiptGestureState();
      this.receiptViewerDlg = createReceiptViewerState();
    },

    onReceiptImgLoad(event) {
      const img = event?.target;
      if (!img) return;
      this.receiptViewerDlg.natW = img.naturalWidth || 0;
      this.receiptViewerDlg.natH = img.naturalHeight || 0;
      this.receiptViewerDlg.qualityWarning = this._evaluateReceiptPhotoQuality(img, img.naturalWidth || 0, img.naturalHeight || 0);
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
      this.receiptViewerDlg.error = '';
      this.receiptViewerDlg.qualityWarning = '';
      this.resetReceiptZoom();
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
        const d = this.receiptViewerDlg;
        const p = this.activeReceiptPhoto;
        const deg = normalizeRotationDeg(p?.rotation_deg || 0);
        const fit = computeFittedPhotoDimensions(d.stageW, d.stageH, d.natW, d.natH, deg);
        const rawX = this._rvPanStartX + (event.clientX - this._rvDragStartX);
        const rawY = this._rvPanStartY + (event.clientY - this._rvDragStartY);
        if (fit.fitW > 0 && fit.fitH > 0) {
          const clamped = computeClampedPan(d.stageW, d.stageH, fit.fitW, fit.fitH, d.zoom || 1, deg, rawX, rawY);
          d.panX = clamped.panX;
          d.panY = clamped.panY;
        } else {
          d.panX = rawX;
          d.panY = rawY;
        }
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
          this.selectReceiptPhoto(this.receiptViewerDlg.activeIndex + (dx < 0 ? 1 : -1));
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
      } else {
        const d = this.receiptViewerDlg;
        const p = this.activeReceiptPhoto;
        const deg = normalizeRotationDeg(p?.rotation_deg || 0);
        const fit = computeFittedPhotoDimensions(d.stageW, d.stageH, d.natW, d.natH, deg);
        if (fit.fitW > 0 && fit.fitH > 0) {
          const clamped = computeClampedPan(d.stageW, d.stageH, fit.fitW, fit.fitH, next, deg, d.panX, d.panY);
          d.panX = clamped.panX;
          d.panY = clamped.panY;
        }
      }
    },

    rotateActiveReceiptPhoto(delta = 90) {
      const photo = this.activeReceiptPhoto;
      if (!photo) return;
      photo.rotation_deg = normalizeRotationDeg((photo.rotation_deg || 0) + delta);
      if (!this.receiptViewerDlg.readonly) {
        if (photo.id) photo._dirtyMeta = true;
        this.receiptViewerDlg.dirty = true;
      }
      this.receiptViewerDlg.panX = 0;
      this.receiptViewerDlg.panY = 0;
      this.receiptViewerDlg.error = '';
    },

    updateActivePhotoMeta(patch) {
      const photo = this.activeReceiptPhoto;
      if (!photo) return;
      const cleanPatch = buildPhotoPatchPayload(patch);
      if (Object.keys(cleanPatch).length === 0) return;
      Object.assign(photo, cleanPatch);
      if (photo.id) photo._dirtyMeta = true;
      this.receiptViewerDlg.dirty = true;
      this.receiptViewerDlg.error = '';
    },

    updateViewerPurchaseMeta(patch) {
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
      this.receiptViewerDlg.headerDirty = true;
      this.receiptViewerDlg.dirty = true;
      this.receiptViewerDlg.error = '';
    },

    removeReceiptPhotoLocal(idx) {
      const photos = this.receiptViewerDlg.photos;
      if (!Array.isArray(photos) || idx < 0 || idx >= photos.length) return;
      const [removed] = photos.splice(idx, 1);
      if (removed) {
        if (removed.id) {
          this.receiptViewerDlg.pendingDeleteIds.push(removed.id);
        } else if (removed._isBlobUrl && removed.photo_url) {
          revokeBlobUrl(removed.photo_url);
        }
      }
      this.receiptViewerDlg.dirty = true;
      this.receiptViewerDlg.error = '';
      if (photos.length === 0) {
        this.receiptViewerDlg.activeIndex = 0;
      } else {
        this.receiptViewerDlg.activeIndex = Math.min(this.receiptViewerDlg.activeIndex, photos.length - 1);
      }
      this.resetReceiptZoom();
    },

    openViewerSupplierPicker() {
      this.receiptViewerDlg.supplierPickerOpen = true;
      this.receiptViewerDlg.supplierQuery = '';
      this.$nextTick(() => this.$refs?.viewerSupplierSearchInput?.focus?.());
    },

    closeViewerSupplierPicker() {
      this.receiptViewerDlg.supplierPickerOpen = false;
      this.receiptViewerDlg.supplierQuery = '';
    },

    selectViewerSupplier(sup) {
      this.updateViewerPurchaseMeta({ supplier_id: sup?.id || null });
      this.closeViewerSupplierPicker();
    },

    async createViewerSupplierFromQuery() {
      const name = String(this.receiptViewerDlg.supplierQuery || '').trim();
      if (!name || this.receiptViewerDlg.supplierCreating) return;
      this.receiptViewerDlg.supplierCreating = true;
      this.receiptViewerDlg.error = '';
      try {
        const res = this.dataSource === 'api'
          ? await apiClient.createSupplier({ name })
          : { id: `local-sup-${Date.now()}`, name, is_active: true };
        const created = res?.supplier || res;
        if (created && created.id) {
          if (!this.suppliers.some((s) => s && s.id === created.id)) {
            this.suppliers = [created, ...this.suppliers];
          }
          this.updateViewerPurchaseMeta({ supplier_id: created.id });
          this.closeViewerSupplierPicker();
        }
      } catch (err) {
        this.receiptViewerDlg.error = err?.message || 'Gagal menambah PT baru.';
      } finally {
        this.receiptViewerDlg.supplierCreating = false;
      }
    },

    autoGrowReceiptNote(el) {
      if (!el) return;
      el.style.height = 'auto';
      const nextH = Math.min(120, Math.max(38, el.scrollHeight || 38));
      el.style.height = `${nextH}px`;
    },

    async _prepareReceiptUploadBlob(file) {
      const isWebp = String(file?.type || '').toLowerCase() === 'image/webp'
        || /\.webp$/i.test(String(file?.name || ''));
      if (file && isWebp && file.size > 0 && file.size <= MAX_RECEIPT_BYTES) {
        return { blob: file, filename: file.name || 'nota.webp' };
      }
      try {
        const compressed = await compressReceiptImageToWebp(file, compressImageToWebp);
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
      const total = this.receiptViewerDlg.photos.length;
      for (let i = 0; i < total; i += 1) {
        const item = this.receiptViewerDlg.photos[i];
        if (!item || item.id || !item._file) continue;
        this.receiptViewerDlg.statusText = `Mengunggah ${i + 1}/${total}...`;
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
          item._dirtyMeta = false;
        } catch (err) {
          item._uploadFailed = true;
          failedCount += 1;
          this.receiptViewerDlg.error = err?.message || `Foto #${i + 1} gagal diunggah. Coba simpan ulang.`;
        }
      }
      return failedCount;
    },

    async _commitDirtyPhotoMetadata(purchaseId) {
      for (const ph of this.receiptViewerDlg.photos) {
        if (!ph || !ph.id || !ph._dirtyMeta) continue;
        const patch = buildPhotoPatchPayload({
          doc_type: ph.doc_type,
          doc_type_custom: ph.doc_type_custom,
          note: ph.note,
          rotation_deg: ph.rotation_deg,
        });
        if (Object.keys(patch).length > 0) {
          await apiClient.updatePurchasePhoto(purchaseId, ph.id, patch);
        }
        ph._dirtyMeta = false;
      }
    },

    async _commitPendingDeletes(purchaseId) {
      const ids = [...this.receiptViewerDlg.pendingDeleteIds];
      this.receiptViewerDlg.pendingDeleteIds = [];
      for (const photoId of ids) {
        await apiClient.deletePurchasePhoto(purchaseId, photoId);
      }
    },

    async _ensurePurchaseHeaderCommitted() {
      const d = this.receiptViewerDlg;
      const payload = {
        supplier_id: d.supplierId || null,
        invoice_no: '',
        purchase_date: d.purchaseDate || toLocalDateKey(new Date()),
        payment_status: d.paymentStatus || 'UNKNOWN',
        expense_category: d.expenseCategory || 'UNSET',
        affect_stock: d.affectStock !== false,
      };
      if (!d.purchaseId) {
        d.statusText = 'Membuat nota...';
        const created = await apiClient.createPurchase({ ...payload, items: [] });
        if (!created?.id) throw new Error('Gagal membuat nota baru.');
        d.purchaseId = created.id;
        this._upsertPurchaseLocal(created);
        d.headerDirty = false;
        return created.id;
      }
      if (d.headerDirty) {
        d.statusText = 'Menyimpan rincian...';
        const updated = await apiClient.updatePurchase(d.purchaseId, {
          supplier_id: payload.supplier_id,
          payment_status: payload.payment_status,
          expense_category: payload.expense_category,
          affect_stock: payload.affect_stock,
        });
        if (updated && updated.id) this._upsertPurchaseLocal(updated);
        d.headerDirty = false;
      }
      return d.purchaseId;
    },

    async saveReceiptViewerChanges() {
      if (this.receiptViewerDlg.readonly || this.receiptViewerDlg.saving) return;
      this.receiptViewerDlg.saving = true;
      this.receiptViewerDlg.error = '';
      this.receiptViewerDlg.menuOpen = false;

      try {
        if (this.dataSource !== 'api') {
          this._upsertPurchaseLocal(buildLocalPurchase(this.receiptViewerDlg, toLocalDateKey, normalizeRotationDeg));
          this.pushToast('Nota tersimpan');
          this.closeReceiptViewer();
          return;
        }
        const hadNewPhotos = this.receiptViewerDlg.photos.some((item) => item && !item.id && Boolean(item._file));
        const purchaseId = await this._ensurePurchaseHeaderCommitted();
        const failedCount = await this._uploadPendingReceiptPhotos(purchaseId);
        if (failedCount > 0) {
          this.receiptViewerDlg.statusText = `${failedCount} foto gagal`;
          return;
        }
        await this._commitDirtyPhotoMetadata(purchaseId);
        await this._commitPendingDeletes(purchaseId);
        const existing = this.purchases.find((p) => p.id === purchaseId);
        syncPurchasePhotosFromViewer(existing, this.receiptViewerDlg.photos, normalizeRotationDeg);
        this.receiptViewerDlg.dirty = false;
        const canAutoExtract = hadNewPhotos
          && String(existing?.status || 'DRAFT').toUpperCase() !== 'COMPLETED'
          && typeof apiClient?.triggerPurchaseExtraction === 'function'
          && typeof this.triggerPurchaseAiExtract === 'function';
        this.pushToast('Nota tersimpan');
        this.closeReceiptViewer();
        if (canAutoExtract) {
          this.triggerPurchaseAiExtract(purchaseId);
        }
      } catch (err) {
        this.receiptViewerDlg.statusText = '';
        this.receiptViewerDlg.error = err?.message || 'Gagal menyimpan nota.';
      } finally {
        this.receiptViewerDlg.saving = false;
      }
    },

    async saveDraftReceiptSession() {
      return this.saveReceiptViewerChanges();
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

    openPurchaseDetailsFromViewer() {
      const purchase = this.purchases.find((p) => p.id === this.receiptViewerDlg.purchaseId) || null;
      this.closeReceiptViewer();
      this.$nextTick(() => this.openPurchaseDialog(purchase));
    },

    getPurchaseAiBadge(purchase) {
      if (!purchase || !purchase.id) return null;
      const cached = this.aiExtractionsByPurchaseId?.[purchase.id];
      const status = cached?.status || purchase.extraction_status || '';
      return getAiExtractionBadgeInfo(status);
    },

    isPurchaseAiBusy(purchaseId) {
      if (!purchaseId) return false;
      if (this._aiTriggeringIds?.[purchaseId]) return true;
      const status = String(this.aiExtractionsByPurchaseId?.[purchaseId]?.status || '').toUpperCase();
      return status === 'QUEUED' || status === 'PROCESSING';
    },

    async triggerPurchaseAiExtract(purchaseOrId) {
      const purchaseId = typeof purchaseOrId === 'string' ? purchaseOrId : purchaseOrId?.id;
      if (!purchaseId) return;
      if (!this._aiTriggeringIds) this._aiTriggeringIds = {};
      if (!this.aiExtractionsByPurchaseId) this.aiExtractionsByPurchaseId = {};
      if (this.isPurchaseAiBusy(purchaseId)) return;

      this._aiTriggeringIds = { ...this._aiTriggeringIds, [purchaseId]: true };
      try {
        const res = await apiClient.triggerPurchaseExtraction(purchaseId);
        const ext = res?.extraction || res || { status: 'QUEUED' };
        this.aiExtractionsByPurchaseId = {
          ...this.aiExtractionsByPurchaseId,
          [purchaseId]: { ...ext, status: ext.status || 'QUEUED' },
        };
        const p = (this.purchases || []).find((row) => row && row.id === purchaseId);
        if (p) p.extraction_status = ext.status || 'QUEUED';
        this.pushToast('Pembacaan nota AI dimulai');
        this._startAiExtractPolling(purchaseId);
      } catch (err) {
        this.pushToast(err?.message || 'Gagal memulai baca nota AI');
      } finally {
        const next = { ...(this._aiTriggeringIds || {}) };
        delete next[purchaseId];
        this._aiTriggeringIds = next;
      }
    },

    _startAiExtractPolling(purchaseId, maxAttempts = 30, intervalMs = 3000) {
      if (!this._aiPollTimers) this._aiPollTimers = {};
      if (this._aiPollTimers[purchaseId]) {
        clearTimeout(this._aiPollTimers[purchaseId]);
      }
      let attempts = 0;
      const tick = async () => {
        attempts += 1;
        try {
          const res = await apiClient.getLatestPurchaseExtraction(purchaseId);
          const ext = res?.extraction || res;
          if (ext && ext.status) {
            this.aiExtractionsByPurchaseId = {
              ...(this.aiExtractionsByPurchaseId || {}),
              [purchaseId]: ext,
            };
            const p = (this.purchases || []).find((row) => row && row.id === purchaseId);
            if (p) p.extraction_status = ext.status;
            const upper = String(ext.status).toUpperCase();
            if (upper !== 'QUEUED' && upper !== 'PROCESSING') {
              delete this._aiPollTimers[purchaseId];
              if (upper === 'READY_REVIEW' || upper === 'SUCCEEDED') {
                await this._refreshPurchaseAfterAiDone(purchaseId, ext, 0);
              }
              return;
            }
          }
        } catch {
          // Bounded silent retry on transient polling error
        }
        if (attempts < maxAttempts) {
          this._aiPollTimers[purchaseId] = setTimeout(tick, intervalMs);
        } else {
          delete this._aiPollTimers[purchaseId];
        }
      };
      this._aiPollTimers[purchaseId] = setTimeout(tick, intervalMs);
    },

    async _refreshPurchaseAfterAiDone(purchaseId, initialExt = null, resyncAttempt = 0) {
      let latestExt = initialExt;
      const fresh = typeof apiClient?.getPurchase === 'function'
        ? await apiClient.getPurchase(purchaseId).catch(() => null)
        : null;
      if (fresh && fresh.id && typeof this._upsertPurchaseLocal === 'function') {
        this._upsertPurchaseLocal(fresh);
      }

      const freshSiblings = Array.isArray(fresh?.siblings) ? fresh.siblings : [];
      const extDocs = Array.isArray(initialExt?.documents_json)
        ? initialExt.documents_json
        : Array.isArray(initialExt?.documents)
          ? initialExt.documents
          : Array.isArray(initialExt?.extracted_json?.documents)
            ? initialExt.extracted_json.documents
            : [];
      const looksMultiPreSplit = extDocs.length > 1 || Boolean(initialExt?.extracted_json?.multi_receipt_detected);

      // Re-fetch latest extraction when backend auto-split has committed siblings so we don't keep pre-split docs.
      const autoSplitJustCommitted = freshSiblings.length > 1 && looksMultiPreSplit;
      if (autoSplitJustCommitted && typeof apiClient?.getLatestPurchaseExtraction === 'function') {
        const extRes = await apiClient.getLatestPurchaseExtraction(purchaseId).catch(() => null);
        const refreshedExt = extRes?.extraction || extRes;
        if (refreshedExt && refreshedExt.status) {
          latestExt = refreshedExt;
          this.aiExtractionsByPurchaseId = {
            ...(this.aiExtractionsByPurchaseId || {}),
            [purchaseId]: refreshedExt,
          };
        }
        if (typeof this.pushToast === 'function') {
          this.pushToast(`Nota dipisah menjadi ${freshSiblings.length} nota terpisah di daftar Nota Pengeluaran.`);
        }
      }

      if (typeof this.loadPurchasesModule === 'function') {
        await this.loadPurchasesModule(true);
      }

      const rv = this.receiptViewerDlg;
      if (
        rv?.open
        && !rv.readonly
        && rv.mode === 'existing'
        && rv.purchaseId === purchaseId
        && !rv.dirty
        && !rv.saving
        && fresh
        && Array.isArray(fresh.photos)
      ) {
        rv.photos = fresh.photos.map((ph, idx) => mapExistingPhoto(ph, idx, normalizeRotationDeg));
        rv.activeIndex = Math.max(0, Math.min(rv.activeIndex, Math.max(0, rv.photos.length - 1)));
      }

      const ar = this.aiReviewDlg;
      if (
        ar?.open
        && ar.purchaseId === purchaseId
        && !ar.dirty
        && !ar.committing
        && fresh
        && typeof this._hydrateAiReviewFromExtraction === 'function'
      ) {
        const isFreshCompleted = String(fresh.status || '').toUpperCase() === 'COMPLETED';
        const hydrated = this._hydrateAiReviewFromExtraction(fresh, latestExt || {}, { preferExtraction: !isFreshCompleted });
        this.aiReviewDlg = {
          ...hydrated,
          queueMode: ar.queueMode || '',
          activeTab: ar.activeTab || 'items',
          itemFilter: ar.itemFilter || 'all',
          activeItemKey: ar.activeItemKey || '',
          purchaseStatus: String(fresh.status || 'DRAFT').toUpperCase(),
          committedAt: String(fresh.committed_at || ''),
          paymentStatus: String(fresh.payment_status || 'UNKNOWN').toUpperCase(),
          siblings: freshSiblings,
          reopenConfirmOpen: false,
          reopenReason: '',
          reopenSubmitting: false,
          reopenError: '',
          reopenUsedDetails: [],
        };
      }

      // finalizeExtractionSuccess updates READY_REVIEW slightly before auto-split commits; retry briefly if still pre-split.
      if (fresh && looksMultiPreSplit && freshSiblings.length <= 1 && resyncAttempt < 3) {
        if (!this._aiPollTimers) this._aiPollTimers = {};
        this._aiPollTimers[purchaseId] = setTimeout(() => {
          this._refreshPurchaseAfterAiDone(purchaseId, latestExt, resyncAttempt + 1);
        }, 1500);
        return;
      }

      if (this._aiPollTimers) delete this._aiPollTimers[purchaseId];
      if (typeof this.pushToast === 'function') {
        this.pushToast(
          autoSplitJustCommitted
            ? `AI selesai — terpisah jadi ${freshSiblings.length} nota`
            : 'AI selesai membaca nota'
        );
      }
    },

    _buildAiUnitOptions(product) {
      return getNormalizedCatalogUnits(product).map((u) => ({
        unit_name: u.unit_name,
        conversion: u.conversion_qty,
      }));
    },

    _buildAiItemUnitsFromProduct(product) {
      const fmtRp = (v) => {
        const n = Math.round(Number(v || 0));
        if (!(n > 0)) return '';
        return typeof this.formatRupiahInput === 'function'
          ? this.formatRupiahInput(String(n))
          : n.toLocaleString('id-ID');
      };
      return getNormalizedCatalogUnits(product).map((u) => ({
        unit: u.unit_name,
        conversion: String(u.conversion_qty),
        retail_price: fmtRp(u.retail_price),
        wholesale_min_qty: u.wholesale_min_qty > 0 ? String(u.wholesale_min_qty) : '',
        wholesale_price: fmtRp(u.wholesale_price),
        is_base: u.is_base,
        grosir_open: Boolean(u.wholesale_min_qty > 0 || u.wholesale_price > 0),
      }));
    },

    _hydrateAiReviewFromExtraction(purchase, ext, opts = {}) {
      const result = ext?.extracted_json || ext?.result_json || ext?.result || ext?.extracted || {};
      const rawDocs = Array.isArray(ext?.documents_json)
        ? ext.documents_json
        : Array.isArray(result?.documents)
          ? result.documents
          : [];
      const documents = rawDocs.map((doc, idx) => ({
        index: idx,
        doc_type: doc?.doc_type || 'FAKTUR',
        invoice_number: doc?.invoice_number || doc?.invoice_no || '',
        supplier_name: doc?.supplier_name || doc?.supplier || '',
        role: doc?.role || (idx === 0 ? 'PRIMARY' : 'REFERENCE_ONLY'),
      }));

      const extraMetaObj = result?.extra_metadata && typeof result.extra_metadata === 'object'
        ? result.extra_metadata
        : {};
      const ignoredMetaKeys = new Set([
        'sales_name', 'salesman', 'sales', 'penjual',
        'due_date', 'jatuh_tempo', 'term', 'top', 'payment_term',
        'po_no', 'nomor_po', 'so_no', 'nomor_so',
        'customer', 'pelanggan', 'alamat_customer', 'customer_address', 'delivery_address', 'halaman',
      ]);
      const extraPairs = Object.entries(extraMetaObj)
        .filter(([key, value]) => {
          const k = String(key || '').trim().toLowerCase();
          return k && !ignoredMetaKeys.has(k) && String(value ?? '').trim() !== '';
        })
        .map(([key, value]) => ({
          key: String(key),
          value: value == null ? '' : String(value),
        }));

      const hasSavedItems = Array.isArray(purchase?.items) && purchase.items.length > 0;
      const mapSavedPurchaseItems = () => (purchase.items || []).map((pi) => {
        const rawLabel = String(
          pi?.raw_name || pi?.raw_item_name || pi?.item_name || pi?.product_name || pi?.name || ''
        ).trim();
        const sub = Number(pi?.subtotal ?? pi?.line_subtotal ?? 0);
        return {
          product_id: pi?.product_id || '',
          matched_product_name: pi?.product_name || '',
          raw_name: rawLabel,
          raw_item_name: String(pi?.raw_item_name || rawLabel).trim(),
          item_name: String(pi?.item_name || '').trim(),
          product_name: String(pi?.product_name || '').trim(),
          unit_name: pi?.unit_name || 'PCS',
          qty: Number(pi?.qty || 0),
          unit_price: Number(pi?.unit_cost ?? pi?.unit_price ?? 0),
          line_subtotal: sub,
          subtotal: sub,
          line_discount: 0,
          note: pi?.notes || '',
        };
      });
      const preferExtraction = Boolean(opts?.preferExtraction) && Array.isArray(result?.items) && result.items.length > 0;
      const useSavedItems = hasSavedItems && !preferExtraction;
      const rawItems = useSavedItems
        ? mapSavedPurchaseItems()
        : (Array.isArray(result?.items) && result.items.length > 0 ? result.items : []);
      const backendEffectiveItems = !useSavedItems && Array.isArray(ext?.effective_items) ? ext.effective_items : [];
      const subtotalRef = rawItems.reduce((sum, it) => {
        const sub = Number(it?.line_subtotal ?? it?.subtotal ?? 0);
        if (sub > 0) return sum + sub;
        const q = Number(it?.qty || 0);
        const pr = Number(it?.unit_price || 0);
        const d = Math.abs(Number(it?.line_discount || 0));
        return sum + Math.max(0, q * pr - d);
      }, 0);

      const detectedSupplierName = String(result?.supplier_name || result?.supplier || purchase?.supplier_name || '').trim();
      let resolvedSupplierId = purchase?.supplier_id || '';
      let resolvedSupplierQuery = '';
      if (resolvedSupplierId) {
        const existingSup = (this.suppliers || []).find((s) => s && s.id === resolvedSupplierId);
        resolvedSupplierQuery = existingSup?.name || detectedSupplierName;
      } else if (detectedSupplierName) {
        const norm = (v) => String(v || '').toLowerCase().replace(/^(pt\.?|cv\.?|ud\.?|toko)\s+/i, '').replace(/[^a-z0-9]+/g, ' ').trim();
        const targetNorm = norm(detectedSupplierName);
        const matchedSup = (this.suppliers || []).find((s) => s && s.is_active !== false && norm(s.name) === targetNorm);
        if (matchedSup) {
          resolvedSupplierId = matchedSup.id;
          resolvedSupplierQuery = matchedSup.name;
        } else {
          resolvedSupplierQuery = detectedSupplierName;
        }
      }

      const hardFlags = Array.isArray(ext?.hard_flags)
        ? ext.hard_flags
        : Array.isArray(result?.hard_flags)
          ? result.hard_flags
          : [];
      const aiNotes = Array.isArray(ext?.ai_notes)
        ? ext.ai_notes
        : Array.isArray(result?.notes)
          ? result.notes
          : [];

      const purchaseDate = hasSavedItems
        ? (normalizeIsoDate(purchase?.purchase_date || result?.purchase_date || result?.date) || toLocalDateKey(new Date()))
        : (normalizeIsoDate(result?.purchase_date || result?.date || purchase?.purchase_date) || toLocalDateKey(new Date()));
      const rawDue = hasSavedItems
        ? String(purchase?.due_date || result?.due_date || extraMetaObj.due_date || extraMetaObj.jatuh_tempo || '').trim()
        : String(result?.due_date || extraMetaObj.due_date || extraMetaObj.jatuh_tempo || purchase?.due_date || '').trim();
      const rawTerm = String(extraMetaObj.payment_term || extraMetaObj.term || extraMetaObj.top || (!normalizeIsoDate(rawDue) ? rawDue : '')).trim();
      const dueDate = normalizeIsoDate(rawDue);
      const purchaseMeta = purchase?.extra_metadata && typeof purchase.extra_metadata === 'object'
        ? purchase.extra_metadata
        : {};
      const hasPurchaseMetaTaxMode = purchaseMeta.tax_mode !== undefined && purchaseMeta.tax_mode !== null && String(purchaseMeta.tax_mode).trim() !== '';
      const hasPurchaseMetaPpn = purchaseMeta.ppn_amount !== undefined && purchaseMeta.ppn_amount !== null;
      const hasPurchaseMetaDisc = purchaseMeta.discount_total !== undefined && purchaseMeta.discount_total !== null;
      const rawTaxMode = normalizeTaxModeChoice(
        hasPurchaseMetaTaxMode ? purchaseMeta.tax_mode : (ext?.tax_mode || result?.tax_mode)
      );
      const discountTotal = Math.abs(Number(hasPurchaseMetaDisc ? purchaseMeta.discount_total : (ext?.discount_total ?? result?.discount_total ?? 0)));
      const rounding = Number(ext?.rounding ?? result?.rounding ?? 0);
      const ppnAmount = Math.max(
        0,
        Number(hasPurchaseMetaPpn ? purchaseMeta.ppn_amount : (ext?.ppn_amount ?? result?.ppn_amount ?? 0))
      );
      const grandTotal = hasSavedItems && Number(purchase?.total_amount ?? 0) > 0
        ? Number(purchase.total_amount)
        : (Number(ext?.grand_total ?? result?.grand_total ?? 0) || Number(purchase?.total_amount ?? 0));
      const ppnIncludedOverride = rawTaxMode === 'INCLUDED';
      const taxMode = ppnAmount > 0
        ? deriveAiTaxMode(subtotalRef, grandTotal, ppnAmount, ppnIncludedOverride)
        : (ppnIncludedOverride ? 'INCLUDED' : 'NONE');
      const itemsAlreadyGross = grandTotal > 0 && Math.abs(subtotalRef - discountTotal + rounding - grandTotal) <= 50;
      const taxConflict = hardFlags.some((fl) => AI_TAX_CONFLICT_FLAGS.has(String(typeof fl === 'string' ? fl : fl?.code || '').toLowerCase()));

      const header = {
        supplier_id: resolvedSupplierId,
        supplier_name: detectedSupplierName,
        supplier_query: resolvedSupplierQuery,
        supplier_picker_open: false,
        supplier_highlight_idx: -1,
        supplier_creating: false,
        invoice_no: hasSavedItems
          ? (purchase?.invoice_no || result?.invoice_number || result?.invoice_no || '')
          : (result?.invoice_number || result?.invoice_no || purchase?.invoice_no || ''),
        purchase_date: purchaseDate,
        sales_name: hasSavedItems
          ? (purchase?.sales_name || result?.sales_name || extraMetaObj.sales_name || extraMetaObj.salesman || extraMetaObj.penjual || extraMetaObj.sales || '')
          : (result?.sales_name || extraMetaObj.sales_name || extraMetaObj.salesman || extraMetaObj.penjual || extraMetaObj.sales || ''),
        payment_term: rawTerm,
        due_date: dueDate,
        po_no: result?.po_no || extraMetaObj.po_no || extraMetaObj.nomor_po || '',
        so_no: result?.so_no || extraMetaObj.so_no || extraMetaObj.nomor_so || '',
        show_po_so: false,
        extra_metadata_pairs: extraPairs,
        show_extra_meta: false,
        tax_mode: taxMode,
        items_already_gross: itemsAlreadyGross,
        ppn_amount: ppnAmount,
        ppn_amount_display: ppnAmount > 0 ? formatAiNumericDisplay(ppnAmount) : '',
        ppn_rate_input: '11',
        ppn_included_override: ppnIncludedOverride,
        tax_user_edited: false,
        paper_grand_total: grandTotal,
        discount_total: discountTotal,
        discount_total_display: discountTotal > 0 ? formatAiNumericDisplay(discountTotal) : '',
        discount_rate_input: '',
        rounding,
        grand_total: grandTotal,
        grand_total_display: grandTotal > 0 ? formatAiNumericDisplay(grandTotal) : '',
        subtotal_ref: subtotalRef,
      };

      const suggByIndex = new Map();
      if (Array.isArray(ext?.match_suggestions)) {
        for (const s of ext.match_suggestions) {
          if (s && typeof s.item_index === 'number') {
            suggByIndex.set(s.item_index, Array.isArray(s.candidates) ? s.candidates.slice(0, 3) : []);
          }
        }
      }

      const items = rawItems.map((it, idx) => {
        const rawSugg = suggByIndex.get(idx) || (Array.isArray(it?.match_suggestions) ? it.match_suggestions.slice(0, 3) : []);
        const suggestions = rawSugg.map((s) => ({
          id: s.product_id || s.id || '',
          product_id: s.product_id || s.id || '',
          name: s.product_name || s.name || '',
          product_name: s.product_name || s.name || '',
          is_alias: Boolean(s.is_alias || String(s.source || '').toLowerCase() === 'alias'),
          score: Number(s.score || 0),
        })).filter((s) => s.id && s.name);
        const matchedProd = it?.product_id
          ? (this.products || []).find((p) => p && p.id === it.product_id)
          : null;
        const unitOptions = matchedProd ? this._buildAiUnitOptions(matchedProd) : [];
        const unitName = String(it?.unit_name || it?.unit || (matchedProd?.base_unit || 'PCS')).trim().toUpperCase();
        const needsConv = Boolean(matchedProd && unitName && !unitOptions.some((u) => u.unit_name === unitName));
        const beEff = backendEffectiveItems[idx]?.effective_unit_hpp;
        const qty = Number(it?.qty || 0);
        const unitPrice = Number(it?.unit_price ?? it?.unit_cost ?? 0);
        const lineDisc = Math.abs(Number(it?.line_discount || 0));
        const rawLineSub = Number(it?.line_subtotal ?? it?.subtotal ?? it?.line_total ?? 0);
        const grossLine = Math.round(Math.max(0, qty * unitPrice));
        const computedFromDisc = Math.round(Math.max(0, qty * unitPrice - lineDisc));
        const lineTotal = rawLineSub > 0 ? Math.round(rawLineSub) : computedFromDisc;
        const hasNetDiff = rawLineSub > 0 && Math.abs(lineTotal - computedFromDisc) >= 1;
        const useLineTotal = Boolean(it?.use_line_total_for_hpp) || hasNetDiff;
        const effectiveLineDisc = useLineTotal ? Math.max(lineDisc, Math.max(0, grossLine - lineTotal)) : lineDisc;
        const discountPercent = String(it?.discount_percent || '').trim();
        const resolvedRawName = String(
          it?.raw_name || it?.raw_item_name || it?.name || it?.item_name || it?.product_name || ''
        ).trim();
        const resolvedProdQuery = String(
          matchedProd?.name || it?.matched_product_name || (it?.product_id ? it?.product_name : '') || ''
        ).trim();
        const row = {
          _key: `ai-row-${idx}-${Math.random().toString(36).slice(2, 6)}`,
          _hppDirty: false,
          raw_name: resolvedRawName,
          product_id: matchedProd?.id || it?.product_id || '',
          product_query: resolvedProdQuery,
          match_suggestions: suggestions,
          unit_name: unitName,
          unit_options: unitOptions,
          units: matchedProd ? this._buildAiItemUnitsFromProduct(matchedProd) : [],
          _unitsEditedManual: false,
          unit_conversion: '',
          unit_conversion_required: needsConv,
          unit_conversion_custom: false,
          qty,
          qty_display: formatAiNumericDisplay(qty),
          unit_price: unitPrice,
          unit_price_display: formatAiNumericDisplay(unitPrice),
          line_subtotal: lineTotal,
          line_total: lineTotal,
          line_total_display: lineTotal > 0 ? formatAiNumericDisplay(lineTotal) : '',
          use_line_total_for_hpp: useLineTotal,
          line_discount: effectiveLineDisc,
          discount_percent: discountPercent,
          effective_unit_hpp_backend: beEff != null ? Number(beEff) : null,
          effective_hpp: 0,
          save_alias: Boolean(matchedProd?.id || it?.product_id),
          track_expiry: Boolean(matchedProd?.track_expiry || it?.expiry_date),
          expiry_date: normalizeIsoDate(it?.expiry_date),
          pickerOpen: false,
          productCreating: false,
          unreadable: Boolean(it?.unreadable),
          note: it?.note || '',
        };
        row.effective_hpp = computeAiRowEffectiveHpp(row, header);
        return row;
      });

      const photos = Array.isArray(purchase?.photos) && purchase.photos.length > 0
        ? purchase.photos
        : purchase?.receipt_photo_url
          ? [{ id: '', photo_url: purchase.receipt_photo_url, rotation_deg: 0 }]
          : [];

      let intentMode = 'NEW';
      if (String(purchase?.accounting_role || '').toUpperCase() === 'REFERENCE_ONLY') {
        intentMode = 'REFERENCE';
      } else if (purchase?.affect_stock === false || isOlderThanDays(purchaseDate, 7)) {
        intentMode = 'ARCHIVE';
      }

      return {
        ...createAiReviewState(),
        open: true,
        activeTab: 'items',
        purchaseId: purchase?.id || '',
        extractionId: ext?.id || '',
        status: ext?.status || 'READY_REVIEW',
        isStale: Boolean(ext?.is_stale),
        photos,
        activePhotoIndex: 0,
        documents,
        hardFlags,
        aiNotes,
        intentMode,
        taxMode,
        taxConflict,
        affectStock: intentMode === 'NEW',
        updateHppMaster: intentMode === 'NEW',
        notes: String(purchase?.notes || ''),
        header,
        items,
      };
    },

    get isOlahNotaReadOnly() {
      const d = this.aiReviewDlg;
      if (!d) return false;
      return String(d.purchaseStatus || '').toUpperCase() === 'COMPLETED' || Boolean(d.committedAt);
    },

    get canReopenCurrentPurchase() {
      const d = this.aiReviewDlg;
      if (!d || !this.isOlahNotaReadOnly) return false;
      if (!d.purchaseId || this.dataSource !== 'api') return false;
      const role = String(this.role || this.apiUser?.role || '').toUpperCase();
      return role === 'OWNER' || role === 'MANAGER';
    },

    get olahNotaInfoSummary() {
      const d = this.aiReviewDlg || {};
      return formatOlahNotaInfoSummary(d.header, d.paymentStatus, d.taxMode);
    },

    get olahNotaNextSibling() {
      return getNextSiblingPurchase(this.aiReviewDlg?.siblings, this.aiReviewDlg?.purchaseId);
    },

    get aiReviewTotalDiff() {
      return computeAiReviewTotalDiff(this.aiReviewDlg?.header, this.aiReviewDlg?.items);
    },

    get aiReviewDisplayTotal() {
      const d = this.aiReviewDlg;
      if (!d?.header) return 0;
      if (!this.isOlahNotaReadOnly && d.header.tax_user_edited) {
        return computeAiReviewEffectiveTotal(d.header, d.items);
      }
      return Math.max(0, Math.round(Number(d.header.grand_total || 0)));
    },

    get aiReviewNewProductCount() {
      const d = this.aiReviewDlg;
      if (!d || String(d.intentMode || '').toUpperCase() === 'REFERENCE') return 0;
      return countNewCatalogProductsInAiReview(d.items);
    },

    get aiReviewDuplicateWarning() {
      const d = this.aiReviewDlg;
      if (!d) return null;
      return findPotentialDuplicatePurchase(this.purchases, {
        purchaseId: d.purchaseId,
        supplier_id: d.header?.supplier_id,
        supplier_name: d.header?.supplier_query || d.header?.supplier_name,
        purchase_date: d.header?.purchase_date,
        total_amount: d.header?.grand_total,
      });
    },

    requestAiReviewExtract() {
      const d = this.aiReviewDlg;
      if (!d || !d.purchaseId || this.isOlahNotaReadOnly || this.isPurchaseAiBusy(d.purchaseId)) return;
      d.headerMenuOpen = false;
      if ((Array.isArray(d.items) && d.items.length > 0) || d.dirty) {
        d.confirmExtractOpen = true;
        return;
      }
      return this.confirmAiReviewExtract();
    },

    cancelAiReviewExtract() {
      if (this.aiReviewDlg) this.aiReviewDlg.confirmExtractOpen = false;
    },

    confirmAiReviewExtract() {
      const d = this.aiReviewDlg;
      if (!d || !d.purchaseId) return;
      d.confirmExtractOpen = false;
      return this.triggerPurchaseAiExtract(d.purchaseId);
    },

    async _ensureAiReviewPurchaseCreated() {
      const d = this.aiReviewDlg;
      if (!d) return '';
      if (d.purchaseId) return d.purchaseId;
      if (this.dataSource !== 'api') {
        const localId = `local-pur-${Date.now()}`;
        d.purchaseId = localId;
        this._upsertPurchaseLocal?.({
          id: localId,
          supplier_id: d.header?.supplier_id || '',
          invoice_no: String(d.header?.invoice_no || '').trim(),
          purchase_date: normalizeIsoDate(d.header?.purchase_date) || toLocalDateKey(new Date()),
          payment_status: d.paymentStatus || 'UNKNOWN',
          expense_category: 'BARANG',
          affect_stock: String(d.intentMode || 'NEW').toUpperCase() === 'NEW',
          status: 'DRAFT',
          photos: [],
          items: [],
          total_amount: 0,
        });
        return localId;
      }
      const created = await apiClient.createPurchase({
        supplier_id: d.header?.supplier_id || null,
        invoice_no: String(d.header?.invoice_no || '').trim(),
        purchase_date: normalizeIsoDate(d.header?.purchase_date) || toLocalDateKey(new Date()),
        payment_status: d.paymentStatus || 'UNKNOWN',
        expense_category: 'BARANG',
        affect_stock: String(d.intentMode || 'NEW').toUpperCase() === 'NEW',
        items: [],
      });
      if (!created?.id) throw new Error('Gagal membuat draft nota.');
      d.purchaseId = created.id;
      this._upsertPurchaseLocal?.(created);
      return created.id;
    },

    async addPhotosToAiReview(files) {
      const d = this.aiReviewDlg;
      if (!d || this.isOlahNotaReadOnly || d.uploadingPhoto) return;
      const list = Array.from(files || []).filter(Boolean);
      if (list.length === 0) return;
      d.uploadingPhoto = true;
      d.error = '';
      try {
        const purchaseId = d.purchaseId || (typeof this._ensureAiReviewPurchaseCreated === 'function' ? await this._ensureAiReviewPurchaseCreated() : '');
        if (!purchaseId) return;
        for (const file of list) {
          if (this.dataSource === 'api' && typeof apiClient.addPurchasePhoto === 'function') {
            const { blob, filename } = await this._prepareReceiptUploadBlob(file);
            const fd = new FormData();
            fd.append('file', blob, filename);
            const res = await apiClient.addPurchasePhoto(purchaseId, fd);
            const photo = res?.photo || res;
            if (photo && photo.photo_url) {
              d.photos = [...(d.photos || []), photo];
              d.activePhotoIndex = d.photos.length - 1;
              d.photoZoom = 1;
            }
          }
        }
        const p = (this.purchases || []).find((row) => row && row.id === purchaseId);
        if (p) {
          p.photos = [...(d.photos || [])];
          p.photo_count = d.photos.length;
          if (!p.receipt_photo_url && d.photos[0]?.photo_url) {
            p.receipt_photo_url = d.photos[0].photo_url;
          }
        }
        if (d.extractionId) {
          d.isStale = true;
          this.aiExtractionsByPurchaseId = {
            ...(this.aiExtractionsByPurchaseId || {}),
            [purchaseId]: {
              ...(this.aiExtractionsByPurchaseId?.[purchaseId] || {}),
              is_stale: true,
            },
          };
        }
        this.pushToast('Foto nota ditambahkan');
      } catch (err) {
        d.error = err?.message || 'Gagal mengunggah foto nota.';
      } finally {
        d.uploadingPhoto = false;
      }
    },

    requestDeleteAiReviewPhoto() {
      const d = this.aiReviewDlg;
      if (!d || this.isOlahNotaReadOnly || !d.photos?.length) return;
      d.confirmDeletePhotoOpen = true;
    },

    cancelDeleteAiReviewPhoto() {
      if (this.aiReviewDlg) this.aiReviewDlg.confirmDeletePhotoOpen = false;
    },

    async confirmDeleteAiReviewPhoto() {
      const d = this.aiReviewDlg;
      if (!d || !d.purchaseId || this.isOlahNotaReadOnly || d.deletingPhoto) return;
      const idx = Math.max(0, Number(d.activePhotoIndex) || 0);
      const photo = d.photos?.[idx];
      if (!photo) {
        d.confirmDeletePhotoOpen = false;
        return;
      }
      d.deletingPhoto = true;
      d.error = '';
      try {
        if (this.dataSource === 'api') {
          if (photo.id && typeof apiClient.deletePurchasePhoto === 'function') {
            await apiClient.deletePurchasePhoto(d.purchaseId, photo.id);
          } else if (!photo.id && typeof apiClient.updatePurchase === 'function') {
            await apiClient.updatePurchase(d.purchaseId, { receipt_photo_url: '' });
          }
        }
        const nextPhotos = (d.photos || []).filter((_, i) => i !== idx);
        d.photos = nextPhotos;
        d.activePhotoIndex = Math.max(0, Math.min(idx, nextPhotos.length - 1));
        d.photoZoom = 1;
        d.confirmDeletePhotoOpen = false;
        const p = (this.purchases || []).find((row) => row && row.id === d.purchaseId);
        if (p) {
          p.photos = [...nextPhotos];
          p.photo_count = nextPhotos.length;
          p.receipt_photo_url = nextPhotos[0]?.photo_url || '';
        }
        if (d.extractionId) {
          d.isStale = true;
          this.aiExtractionsByPurchaseId = {
            ...(this.aiExtractionsByPurchaseId || {}),
            [d.purchaseId]: {
              ...(this.aiExtractionsByPurchaseId?.[d.purchaseId] || {}),
              is_stale: true,
            },
          };
        }
        this.pushToast('Foto nota dihapus');
      } catch (err) {
        d.error = err?.message || 'Gagal menghapus foto nota.';
      } finally {
        d.deletingPhoto = false;
      }
    },

    requestDeleteAiReviewDraft() {
      const d = this.aiReviewDlg;
      if (!d || !d.purchaseId || this.isOlahNotaReadOnly || d.deletingDraft) return;
      d.headerMenuOpen = false;
      d.confirmCommitOpen = false;
      d.confirmDiscardOpen = false;
      d.confirmDeleteDraftOpen = true;
    },

    cancelDeleteAiReviewDraft() {
      if (this.aiReviewDlg) this.aiReviewDlg.confirmDeleteDraftOpen = false;
    },

    async confirmDeleteAiReviewDraft() {
      const d = this.aiReviewDlg;
      if (!d || !d.purchaseId || this.isOlahNotaReadOnly || d.deletingDraft) return;
      const targetId = d.purchaseId;
      d.deletingDraft = true;
      d.error = '';
      try {
        if (this.dataSource === 'api' && typeof apiClient.deletePurchase === 'function') {
          await apiClient.deletePurchase(targetId);
        }
        this.purchases = (this.purchases || []).filter((p) => p && String(p.id) !== String(targetId));
        if (this.aiExtractionsByPurchaseId && this.aiExtractionsByPurchaseId[targetId]) {
          const nextExt = { ...this.aiExtractionsByPurchaseId };
          delete nextExt[targetId];
          this.aiExtractionsByPurchaseId = nextExt;
        }
        d.dirty = false;
        d.confirmDeleteDraftOpen = false;
        this.closeAiReview(true);
        this.pushToast('Draft nota dihapus');
      } catch (err) {
        d.error = err?.message || 'Gagal menghapus draft nota.';
      } finally {
        if (this.aiReviewDlg) this.aiReviewDlg.deletingDraft = false;
      }
    },

    async submitAiReviewMarkPaid() {
      const d = this.aiReviewDlg;
      if (!d || !d.purchaseId || d.updatingPayment) return;
      d.updatingPayment = true;
      d.error = '';
      try {
        const extraNote = String(d.markPaidNote || '').trim();
        const mergedNotes = extraNote
          ? (d.notes ? `${d.notes}\nPelunasan: ${extraNote}` : `Pelunasan: ${extraNote}`)
          : (d.notes || '');
        const payload = { payment_status: 'PAID', notes: mergedNotes };
        const updated = this.dataSource === 'api'
          ? await apiClient.updatePurchase(d.purchaseId, payload)
          : { id: d.purchaseId, ...payload };
        if (updated && updated.id) this._upsertPurchaseLocal(updated);
        const p = (this.purchases || []).find((row) => row && row.id === d.purchaseId);
        if (p) {
          p.payment_status = 'PAID';
          p.notes = mergedNotes;
        }
        d.paymentStatus = 'PAID';
        d.notes = mergedNotes;
        d.markPaidOpen = false;
        d.markPaidNote = '';
        this.pushToast('Nota ditandai Lunas');
      } catch (err) {
        d.error = err?.message || 'Gagal menandai nota lunas.';
      } finally {
        d.updatingPayment = false;
      }
    },

    async submitAiReviewMarkUnpaid() {
      const d = this.aiReviewDlg;
      if (!d || !d.purchaseId || d.updatingPayment) return;
      d.updatingPayment = true;
      d.error = '';
      try {
        const payload = { payment_status: 'UNPAID' };
        const updated = this.dataSource === 'api'
          ? await apiClient.updatePurchase(d.purchaseId, payload)
          : { id: d.purchaseId, ...payload };
        if (updated && updated.id) this._upsertPurchaseLocal(updated);
        const p = (this.purchases || []).find((row) => row && row.id === d.purchaseId);
        if (p) p.payment_status = 'UNPAID';
        d.paymentStatus = 'UNPAID';
        d.confirmUnpaidOpen = false;
        this.pushToast('Status Lunas dibatalkan');
      } catch (err) {
        d.error = err?.message || 'Gagal membatalkan status lunas.';
      } finally {
        d.updatingPayment = false;
      }
    },

    formatSiblingRelayLabel(sib, idx = 0, total = 0) {
      return formatSiblingRelayLabel(sib, idx, total);
    },

    visibleAiHardFlags() {
      const flags = Array.isArray(this.aiReviewDlg?.hardFlags) ? this.aiReviewDlg.hardFlags : [];
      if (!this.aiReviewDlg?.mergeIsNonStandalone) return flags;
      return flags.filter((fl) => {
        const s = typeof fl === 'string' ? fl : (fl?.code || '');
        return !String(s).startsWith('dokumen_non_standar:') && String(s) !== 'item_kosong';
      });
    },

    formatMergeDocKindLabel(docKind) {
      return formatMergeDocKindLabel(docKind);
    },

    async loadMergeCandidatesForAiReview(purchaseId) {
      if (!purchaseId || typeof apiClient.getPurchaseMergeCandidates !== 'function') return;
      if (!this.aiReviewDlg || this.aiReviewDlg.purchaseId !== purchaseId) return;
      this.aiReviewDlg.mergeCandidatesLoading = true;
      this.aiReviewDlg.mergeError = '';
      try {
        const res = await apiClient.getPurchaseMergeCandidates(purchaseId);
        if (!this.aiReviewDlg || this.aiReviewDlg.purchaseId !== purchaseId) return;
        this.aiReviewDlg.mergeDocKind = String(res?.doc_kind || '');
        this.aiReviewDlg.mergeIsNonStandalone = Boolean(res?.is_non_standalone);
        this.aiReviewDlg.mergeCandidates = Array.isArray(res?.candidates) ? res.candidates : [];
        this.aiReviewDlg.mergeShowAllCandidates = false;
      } catch (_) {
        if (this.aiReviewDlg && this.aiReviewDlg.purchaseId === purchaseId) {
          this.aiReviewDlg.mergeCandidates = [];
        }
      } finally {
        if (this.aiReviewDlg && this.aiReviewDlg.purchaseId === purchaseId) {
          this.aiReviewDlg.mergeCandidatesLoading = false;
        }
      }
    },

    toggleMergeSearchPanel() {
      const d = this.aiReviewDlg;
      if (!d) return;
      d.mergeSearchOpen = !d.mergeSearchOpen;
      d.mergeError = '';
      if (d.mergeSearchOpen && d.mergeSearchQuery && d.mergeSearchResults.length === 0) {
        this.runMergeCandidateSearch(d.mergeSearchQuery);
      }
    },

    onMergeSearchInput() {
      const d = this.aiReviewDlg;
      if (!d) return;
      const q = String(d.mergeSearchQuery || '').trim();
      if (this._mergeSearchTimer) clearTimeout(this._mergeSearchTimer);
      if (!q) {
        d.mergeSearchResults = [];
        d.mergeSearchLoading = false;
        return;
      }
      this._mergeSearchTimer = setTimeout(() => {
        this.runMergeCandidateSearch(q);
      }, 250);
    },

    async runMergeCandidateSearch(q) {
      const d = this.aiReviewDlg;
      if (!d || !d.purchaseId || typeof apiClient.getPurchaseMergeCandidates !== 'function') return;
      const pid = d.purchaseId;
      d.mergeSearchLoading = true;
      try {
        const res = await apiClient.getPurchaseMergeCandidates(pid, q);
        if (!this.aiReviewDlg || this.aiReviewDlg.purchaseId !== pid) return;
        this.aiReviewDlg.mergeSearchResults = Array.isArray(res?.candidates) ? res.candidates : [];
      } catch (_) {
        if (this.aiReviewDlg && this.aiReviewDlg.purchaseId === pid) {
          this.aiReviewDlg.mergeSearchResults = [];
        }
      } finally {
        if (this.aiReviewDlg && this.aiReviewDlg.purchaseId === pid) {
          this.aiReviewDlg.mergeSearchLoading = false;
        }
      }
    },

    requestMergePhotoInto(candidate) {
      const d = this.aiReviewDlg;
      if (!d || !candidate || !candidate.id) return;
      d.mergeConfirmTarget = candidate;
      d.mergeError = '';
    },

    cancelMergePhotoInto() {
      const d = this.aiReviewDlg;
      if (!d || d.mergingPhoto) return;
      d.mergeConfirmTarget = null;
      d.mergeError = '';
    },

    async confirmMergePhotoInto() {
      const d = this.aiReviewDlg;
      if (!d || !d.purchaseId || !d.mergeConfirmTarget?.id || d.mergingPhoto) return;
      const sourceId = d.purchaseId;
      const target = d.mergeConfirmTarget;
      const docType = String(target.doc_type_to_set || d.mergeDocKind || 'LANJUTAN').toUpperCase();
      d.mergingPhoto = true;
      d.mergeError = '';
      try {
        const res = await apiClient.mergePurchasePhotoInto(sourceId, {
          target_purchase_id: target.id,
          doc_type: docType,
        });
        if (Array.isArray(this.purchases)) {
          this.purchases = this.purchases.filter((p) => p && p.id !== sourceId);
        }
        if (this.aiExtractionsByPurchaseId && sourceId in this.aiExtractionsByPurchaseId) {
          const next = { ...this.aiExtractionsByPurchaseId };
          delete next[sourceId];
          this.aiExtractionsByPurchaseId = next;
        }
        d.mergeConfirmTarget = null;
        d.dirty = false;
        if (typeof this.loadPurchasesModule === 'function') {
          await this.loadPurchasesModule(true);
        }
        const targetLabel = target.invoice_no || target.supplier_name || 'nota tujuan';
        if (typeof this.pushToast === 'function') {
          this.pushToast(
            res?.should_reextract
              ? `Foto digabung ke ${targetLabel}. AI sedang membaca ulang...`
              : `Foto digabung ke ${targetLabel}. Draft kosong sudah dihapus.`
          );
        }
        await this.openAiReviewForPurchase(target.id, { queueMode: d.queueMode || '' });
        if (res?.should_reextract && typeof this.startAiExtractionForPurchase === 'function') {
          this.startAiExtractionForPurchase(target.id);
        }
      } catch (err) {
        if (this.aiReviewDlg && this.aiReviewDlg.purchaseId === sourceId) {
          this.aiReviewDlg.mergeError = err?.message || 'Gagal menggabungkan foto. Coba lagi.';
        }
      } finally {
        if (this.aiReviewDlg) this.aiReviewDlg.mergingPhoto = false;
      }
    },

    formatIndonesianDateShort(iso) {
      return formatIndonesianDateShort(iso);
    },

    jumpToAiReviewDocumentPage(doc) {
      const idx = resolveDocumentPhotoIndex(doc, this.aiReviewDlg?.photos);
      this.aiReviewDlg.activePhotoIndex = idx;
      this.aiReviewDlg.photoZoom = 1;
      this.aiReviewDlg.photoPanX = 0;
      this.aiReviewDlg.photoPanY = 0;
    },

    openAiReviewPhotoFullscreen() {
      this.hideAiMagnifier();
      const d = this.aiReviewDlg;
      if (!d || !Array.isArray(d.photos) || d.photos.length === 0) return false;
      return this.openPhotoViewer({
        photos: d.photos,
        initialIndex: d.activePhotoIndex || 0,
        title: d.header?.invoice_no || 'Foto Nota',
        subtitle: this.olahNotaInfoSummary,
      });
    },

    openManualOlahNota() {
      const base = createAiReviewState();
      this.aiReviewDlg = {
        ...base,
        open: true,
        activeTab: 'info',
        purchaseStatus: 'DRAFT',
        intentMode: 'NEW',
        affectStock: true,
        updateHppMaster: true,
        header: {
          ...base.header,
          purchase_date: toLocalDateKey(new Date()),
        },
      };
      this.openDialog('aiReviewDialog');
    },

    async openAiReviewSibling(siblingOrId) {
      const id = typeof siblingOrId === 'string' ? siblingOrId : siblingOrId?.id;
      if (!id || id === this.aiReviewDlg?.purchaseId) return false;
      if (this.aiReviewDlg?.dirty && !this.aiReviewDlg?.committing) {
        this.aiReviewDlg.confirmDiscardOpen = true;
        return false;
      }
      await this.openAiReviewForPurchase(id, { queueMode: this.aiReviewDlg?.queueMode || '' });
      return true;
    },

    async openAiReviewForPurchase(purchaseOrId, opts = {}) {
      let purchase = typeof purchaseOrId === 'string'
        ? (this.purchases || []).find((p) => p && p.id === purchaseOrId)
        : purchaseOrId;
      const purchaseId = typeof purchaseOrId === 'string' ? purchaseOrId : purchaseOrId?.id;
      if (!purchaseId) return;
      const queueMode = String(opts?.queueMode || '');

      this.aiReviewDlg = {
        ...createAiReviewState(),
        open: true,
        loading: true,
        queueMode,
        purchaseId,
        purchaseStatus: String(purchase?.status || 'DRAFT').toUpperCase(),
        committedAt: String(purchase?.committed_at || ''),
        paymentStatus: String(purchase?.payment_status || 'UNKNOWN').toUpperCase(),
        siblings: Array.isArray(purchase?.siblings) ? purchase.siblings : [],
        photos: Array.isArray(purchase?.photos) ? purchase.photos : [],
      };
      this.openDialog('aiReviewDialog');

      try {
        if (this.dataSource === 'api' && typeof apiClient.getPurchase === 'function') {
          const fresh = await apiClient.getPurchase(purchaseId).catch(() => null);
          if (fresh && fresh.id) {
            purchase = fresh;
            this._upsertPurchaseLocal(fresh);
          }
        }
        let ext = this.aiExtractionsByPurchaseId?.[purchaseId] || null;
        const extStatus = String(purchase?.extraction_status || '').toUpperCase();
        const hasExtractionCandidate = Boolean(extStatus && extStatus !== 'NONE' && extStatus !== 'NOT_STARTED');
        if (hasExtractionCandidate && (!ext || (!ext.extracted_json && !ext.result_json && !ext.result && !ext.extracted))) {
          const res = await apiClient.getLatestPurchaseExtraction(purchaseId).catch(() => null);
          ext = res?.extraction || res || null;
          if (ext) {
            this.aiExtractionsByPurchaseId = {
              ...(this.aiExtractionsByPurchaseId || {}),
              [purchaseId]: ext,
            };
          }
        }
        const hydrated = this._hydrateAiReviewFromExtraction(purchase || { id: purchaseId }, ext || {});
        this.aiReviewDlg = {
          ...hydrated,
          queueMode,
          pendingQueueSkip: false,
          purchaseStatus: String(purchase?.status || 'DRAFT').toUpperCase(),
          committedAt: String(purchase?.committed_at || ''),
          paymentStatus: String(purchase?.payment_status || 'UNKNOWN').toUpperCase(),
          siblings: Array.isArray(purchase?.siblings) ? purchase.siblings : [],
          itemFilter: 'all',
          activeItemKey: '',
          reopenConfirmOpen: false,
          reopenReason: '',
          reopenSubmitting: false,
          reopenError: '',
          reopenUsedDetails: [],
        };
        if (
          this.dataSource === 'api'
          && typeof apiClient.getPurchaseMergeCandidates === 'function'
          && shouldLoadMergeCandidates(purchase || { id: purchaseId }, ext || {})
        ) {
          this.loadMergeCandidatesForAiReview(purchaseId);
        }
      } catch (err) {
        this.aiReviewDlg.loading = false;
        this.aiReviewDlg.error = err?.message || 'Belum ada hasil ekstraksi AI untuk nota ini.';
      }
    },

    markAiReviewDirty() {
      if (this.aiReviewDlg) this.aiReviewDlg.dirty = true;
    },

    closeAiReview(force = false) {
      if (!force && this.comboOpen) {
        const openAiCombos = Object.keys(this.comboOpen).filter((k) => k.startsWith('ai-unit-') && this.comboOpen[k]);
        if (openAiCombos.length > 0) {
          for (const k of openAiCombos) this.closeComboMenu?.(k);
          return;
        }
      }
      if (!force && this.aiReviewDlg?.mergeConfirmTarget) {
        this.cancelMergePhotoInto();
        return;
      }
      if (!force && this.aiReviewDlg?.reopenConfirmOpen) {
        this.cancelReopenPurchase();
        return;
      }
      if (!force && this.aiReviewDlg?.confirmDeleteDraftOpen) {
        this.cancelDeleteAiReviewDraft();
        return;
      }
      if (!force && this.aiReviewDlg?.dirty && !this.aiReviewDlg?.committing) {
        this.aiReviewDlg.confirmDiscardOpen = true;
        return;
      }
      this.hideAiMagnifier();
      this.closeDialog('aiReviewDialog');
    },

    cancelDiscardAiReview() {
      if (this.aiReviewDlg) {
        this.aiReviewDlg.confirmDiscardOpen = false;
        this.aiReviewDlg.pendingQueueSkip = false;
      }
    },

    confirmDiscardAiReview() {
      const shouldSkip = Boolean(this.aiReviewDlg?.pendingQueueSkip);
      if (this.aiReviewDlg) {
        this.aiReviewDlg.dirty = false;
        this.aiReviewDlg.confirmDiscardOpen = false;
        this.aiReviewDlg.pendingQueueSkip = false;
      }
      if (shouldSkip) {
        return this._advanceNotaQueueAfterSkip();
      }
      this.hideAiMagnifier();
      this.closeDialog('aiReviewDialog');
    },

    skipCurrentNotaInQueue() {
      const d = this.aiReviewDlg;
      if (!d || d.queueMode !== 'beranda' || d.committing || d.loading) return;
      if (d.dirty) {
        d.pendingQueueSkip = true;
        d.confirmDiscardOpen = true;
        return;
      }
      return this._advanceNotaQueueAfterSkip();
    },

    async _advanceNotaQueueAfterSkip() {
      const currentId = String(this.aiReviewDlg?.purchaseId || '');
      if (currentId && typeof this.skipNotaToday === 'function') {
        this.skipNotaToday(currentId);
      }
      const next = (this.notaQueue || []).find((row) => row && String(row.id) !== currentId);
      if (next && next.id) {
        await this.openAiReviewForPurchase(next, { queueMode: 'beranda' });
      } else {
        this.closeAiReview(true);
        this.pushToast?.('Semua nota berfoto sudah beres');
      }
    },

    onAiReviewClose() {
      this.aiReviewDlg = createAiReviewState();
    },

    requestAiReviewCommit() {
      const d = this.aiReviewDlg;
      if (!d || d.committing || d.loading) return;
      d.headerMenuOpen = false;
      d.confirmDiscardOpen = false;
      d.confirmCommitOpen = true;
    },

    cancelCommitAiReview() {
      if (this.aiReviewDlg) this.aiReviewDlg.confirmCommitOpen = false;
    },

    requestReopenPurchase() {
      const d = this.aiReviewDlg;
      if (!d || !this.canReopenCurrentPurchase || d.reopenSubmitting) return;
      d.reopenConfirmOpen = true;
      d.reopenReason = '';
      d.reopenError = '';
      d.reopenUsedDetails = [];
    },

    cancelReopenPurchase() {
      const d = this.aiReviewDlg;
      if (!d || d.reopenSubmitting) return;
      d.reopenConfirmOpen = false;
      d.reopenReason = '';
      d.reopenError = '';
      d.reopenUsedDetails = [];
    },

    async submitReopenPurchase() {
      const d = this.aiReviewDlg;
      if (!d || !d.purchaseId || d.reopenSubmitting) return;
      const reason = String(d.reopenReason || '').trim();
      if (reason.length < 3) {
        d.reopenError = 'Alasan buka ulang minimal 3 karakter.';
        d.reopenUsedDetails = [];
        return;
      }
      d.reopenSubmitting = true;
      d.reopenError = '';
      d.reopenUsedDetails = [];
      try {
        const res = await apiClient.reopenPurchase(d.purchaseId, reason);
        const updated = res?.purchase || null;
        if (updated && updated.id) {
          this._upsertPurchaseLocal(updated);
        }
        const rolledBack = Number(res?.rolled_back_batches || 0);
        if (rolledBack > 0 && this.dataSource === 'api' && typeof this.syncApiCatalogAndCustomers === 'function') {
          this._productsEtag = '';
          await this.syncApiCatalogAndCustomers();
        }
        await this.openAiReviewForPurchase(updated || d.purchaseId, { queueMode: d.queueMode || '' });
        const msg = rolledBack > 0
          ? `Nota dibuka ulang ke Draft (${rolledBack} batch stok ditarik sementara).`
          : 'Nota dibuka ulang ke Draft.';
        this.pushToast?.(msg);
      } catch (err) {
        const code = String(err?.code || '').toLowerCase();
        if (code === 'purchase_batch_already_used' || err?.status === 409) {
          const details = Array.isArray(err?.details) ? err.details : [];
          d.reopenUsedDetails = details;
          if (code === 'purchase_not_completed') {
            d.reopenError = err?.message || 'Nota ini tidak lagi berstatus tersimpan (COMPLETED).';
          } else if (code === 'purchase_batch_already_used') {
            d.reopenError = 'Sebagian batch dari nota ini sudah terpakai/berubah sehingga tidak bisa dibuka ulang.';
          } else {
            d.reopenError = err?.message || 'Nota tidak dapat dibuka ulang saat ini.';
          }
        } else {
          d.reopenError = err?.message || 'Gagal membuka ulang nota.';
        }
      } finally {
        if (this.aiReviewDlg) this.aiReviewDlg.reopenSubmitting = false;
      }
    },

    setAiIntentMode(mode) {
      const m = ['NEW', 'ARCHIVE', 'REFERENCE'].includes(mode) ? mode : 'NEW';
      this.aiReviewDlg.intentMode = m;
      this.aiReviewDlg.affectStock = m === 'NEW';
      this.aiReviewDlg.updateHppMaster = m === 'NEW';
      this.markAiReviewDirty();
    },

    setAiTaxMode(mode) {
      const norm = normalizeTaxModeChoice(mode);
      if (this.aiReviewDlg?.header) {
        this.aiReviewDlg.header.tax_user_edited = true;
        this.aiReviewDlg.header.ppn_included_override = norm === 'INCLUDED';
        this.aiReviewDlg.header.tax_mode = norm;
      }
      this.aiReviewDlg.taxMode = norm;
      this.recalcAllAiRowsHpp(true);
      this.markAiReviewDirty();
    },

    onAiPpnAmountInput(val, event) {
      if (!this.aiReviewDlg?.header) return;
      this.aiReviewDlg.header.ppn_amount_display = String(val ?? '');
      if (typeof this.formatMoneyInput === 'function') {
        this.formatMoneyInput(this.aiReviewDlg.header, 'ppn_amount_display', event);
      } else {
        const digits = String(val ?? '').replace(/[^0-9]/g, '');
        const clean = digits ? Number(digits).toLocaleString('id-ID') : '';
        this.aiReviewDlg.header.ppn_amount_display = clean;
        if (event?.target && event.target.value !== clean) event.target.value = clean;
      }
      const clean = this.aiReviewDlg.header.ppn_amount_display;
      this.aiReviewDlg.header.tax_user_edited = true;
      const num = Math.max(0, Math.round(parseAiNumericInput(clean)));
      this.aiReviewDlg.header.ppn_amount = num;
      if (num <= 0) {
        this.aiReviewDlg.header.ppn_included_override = false;
        this.aiReviewDlg.header.tax_mode = 'NONE';
      }
      this.recalcAllAiRowsHpp(true);
      this.markAiReviewDirty();
    },

    onAiPpnIncludedToggle() {
      if (this.aiReviewDlg?.header) {
        this.aiReviewDlg.header.tax_user_edited = true;
      }
      this.recalcAllAiRowsHpp(true);
      this.markAiReviewDirty();
    },

    applyAiPpnByRate(rawRate) {
      const d = this.aiReviewDlg;
      if (!d?.header) return;
      const rateStr = rawRate !== undefined ? rawRate : (d.header.ppn_rate_input ?? '11');
      const rate = parseAiNumericInput(rateStr);
      const itemsSub = (d.items || []).reduce((sum, it) => sum + computeAiRowLineSubtotal(it), 0);
      const ppn = rate > 0 ? Math.round(itemsSub * (rate / 100)) : 0;
      d.header.tax_user_edited = true;
      d.header.ppn_amount = ppn;
      d.header.ppn_amount_display = ppn > 0 ? formatAiNumericDisplay(ppn) : '';
      if (ppn <= 0) {
        d.header.ppn_included_override = false;
        d.header.tax_mode = 'NONE';
      }
      this.recalcAllAiRowsHpp(true);
      this.markAiReviewDirty();
    },

    applyAiPpn11Percent() {
      this.applyAiPpnByRate(11);
    },

    onAiGrandTotalInput(val, event) {
      if (!this.aiReviewDlg?.header) return;
      this.aiReviewDlg.header.grand_total_display = String(val ?? '');
      if (typeof this.formatMoneyInput === 'function') {
        this.formatMoneyInput(this.aiReviewDlg.header, 'grand_total_display', event);
      } else {
        const digits = String(val ?? '').replace(/[^0-9]/g, '');
        const clean = digits ? Number(digits).toLocaleString('id-ID') : '';
        this.aiReviewDlg.header.grand_total_display = clean;
        if (event?.target && event.target.value !== clean) event.target.value = clean;
      }
      const num = Math.max(0, Math.round(parseAiNumericInput(this.aiReviewDlg.header.grand_total_display)));
      this.aiReviewDlg.header.grand_total = num;
      this.aiReviewDlg.header.paper_grand_total = num;
      this.aiReviewDlg.header.tax_user_edited = false;
      this.markAiReviewDirty();
    },

    onAiDiscountAmountInput(val, event) {
      if (!this.aiReviewDlg?.header) return;
      this.aiReviewDlg.header.discount_total_display = String(val ?? '');
      if (typeof this.formatMoneyInput === 'function') {
        this.formatMoneyInput(this.aiReviewDlg.header, 'discount_total_display', event);
      } else {
        const digits = String(val ?? '').replace(/[^0-9]/g, '');
        const clean = digits ? Number(digits).toLocaleString('id-ID') : '';
        this.aiReviewDlg.header.discount_total_display = clean;
        if (event?.target && event.target.value !== clean) event.target.value = clean;
      }
      const clean = this.aiReviewDlg.header.discount_total_display;
      this.aiReviewDlg.header.tax_user_edited = true;
      const num = Math.max(0, Math.round(parseAiNumericInput(clean)));
      this.aiReviewDlg.header.discount_total = num;
      this.recalcAllAiRowsHpp(true);
      this.markAiReviewDirty();
    },

    applyAiDiscountByRate(rawRate) {
      const d = this.aiReviewDlg;
      if (!d?.header) return;
      const rateStr = rawRate !== undefined ? rawRate : (d.header.discount_rate_input ?? '');
      const parsed = parseCompoundDiscountRate(rateStr);
      const itemsSub = (d.items || []).reduce((sum, it) => sum + computeAiRowLineSubtotal(it), 0);
      const disc = parsed.valid ? Math.round(itemsSub * (1 - parsed.factor)) : 0;
      d.header.tax_user_edited = true;
      d.header.discount_total = disc;
      d.header.discount_total_display = disc > 0 ? formatAiNumericDisplay(disc) : '';
      this.recalcAllAiRowsHpp(true);
      this.markAiReviewDirty();
      if (parsed.valid && parsed.rates.length > 1 && typeof this.pushToast === 'function') {
        this.pushToast(`Diskon efektif ${String(parsed.effectivePct).replace('.', ',')}% → Rp ${disc.toLocaleString('id-ID')}`);
      }
    },

    onAiDiscountRateInput(val, event) {
      const clean = String(val ?? '').replace(/[^0-9.,+ ]/g, '');
      if (this.aiReviewDlg?.header) this.aiReviewDlg.header.discount_rate_input = clean;
      if (event?.target && event.target.value !== clean) event.target.value = clean;
    },

    async saveAiReviewAsDraft() {
      const d = this.aiReviewDlg;
      if (!d || d.committing || this.isOlahNotaReadOnly) return;
      d.headerMenuOpen = false;
      d.error = '';
      d.committing = true;
      try {
        const purchaseId = d.purchaseId || (typeof this._ensureAiReviewPurchaseCreated === 'function' ? await this._ensureAiReviewPurchaseCreated() : '');
        if (!purchaseId) return;
        const supId = String(d.header?.supplier_id || '').trim();
        const total = Math.max(0, Math.round(Number(this.aiReviewDisplayTotal || d.header?.grand_total || 0)));
        const payload = {
          invoice_no: String(d.header?.invoice_no || '').trim(),
          total_amount: total,
          status: supId ? 'DRAFT' : 'NEEDS_SUPPLIER',
          affect_stock: String(d.intentMode || 'NEW').toUpperCase() === 'NEW',
          notes: String(d.notes || ''),
        };
        if (supId) payload.supplier_id = supId;
        const normDate = normalizeIsoDate(d.header?.purchase_date);
        if (normDate) payload.purchase_date = normDate;

        const updated = await apiClient.updatePurchase(purchaseId, payload);
        if (updated) this._upsertPurchaseLocal(updated);
        d.purchaseStatus = updated?.status || payload.status;
        d.dirty = false;
        this.pushToast('Draft tersimpan — nota masih muncul di Beranda');
      } catch (err) {
        d.error = err?.message || 'Gagal menyimpan draft nota.';
      } finally {
        d.committing = false;
      }
    },

    applyAiPpnDiffFromGrandTotal() {
      const d = this.aiReviewDlg;
      if (!d?.header) return;
      const itemsSub = (d.items || []).reduce((sum, it) => sum + computeAiRowLineSubtotal(it), 0);
      const paperTotal = Number(d.header.paper_grand_total || d.header.grand_total || 0);
      const diff = Math.round(paperTotal - itemsSub);
      if (!(diff > 5)) return;
      d.header.tax_user_edited = true;
      d.header.ppn_included_override = false;
      d.header.ppn_amount = diff;
      d.header.ppn_amount_display = formatAiNumericDisplay(diff);
      this.recalcAllAiRowsHpp(true);
      this.markAiReviewDirty();
    },

    getAiPpnGrandTotalDiff() {
      const d = this.aiReviewDlg;
      if (!d?.header) return 0;
      const itemsSub = (d.items || []).reduce((sum, it) => sum + computeAiRowLineSubtotal(it), 0);
      const paperTotal = Number(d.header.paper_grand_total || d.header.grand_total || 0);
      return Math.round(paperTotal - itemsSub);
    },

    shouldShowAiPpnIncludedOverride() {
      const d = this.aiReviewDlg;
      return Boolean(d?.header && Number(d.header.ppn_amount || 0) > 0);
    },

    applyAiPaymentTerm(days, label) {
      if (!this.aiReviewDlg?.header) return;
      this.aiReviewDlg.header.payment_term = label;
      this.aiReviewDlg.header.due_date = computeDueDateFromTerm(this.aiReviewDlg.header.purchase_date, days);
      this.markAiReviewDirty();
    },

    setAiDocumentRole(docIndex, role) {
      const docs = this.aiReviewDlg?.documents;
      if (!Array.isArray(docs) || !docs[docIndex]) return;
      docs[docIndex].role = role === 'REFERENCE_ONLY' ? 'REFERENCE_ONLY' : 'PRIMARY';
      this.markAiReviewDirty();
    },

    async splitAiReviewDocuments() {
      const d = this.aiReviewDlg;
      if (!d || !d.purchaseId || d.splitting) return;
      d.splitting = true;
      d.headerMenuOpen = false;
      d.error = '';
      try {
        const res = await apiClient.splitPurchaseDocuments(d.purchaseId);
        const created = Array.isArray(res?.children) && res.children.length > 0
          ? res.children
          : (Array.isArray(res?.created_purchases) ? res.created_purchases : []);
        const nextSiblings = Array.isArray(res?.siblings) ? res.siblings : [];
        if (res?.source_purchase && res.source_purchase.id) {
          this._upsertPurchaseLocal({ ...res.source_purchase, siblings: nextSiblings });
        }
        for (const cp of created) {
          if (cp && cp.id) this._upsertPurchaseLocal({ ...cp, siblings: nextSiblings });
        }
        const extRes = await apiClient.getLatestPurchaseExtraction(d.purchaseId);
        const ext = extRes?.extraction || extRes || {};
        this.aiExtractionsByPurchaseId = {
          ...(this.aiExtractionsByPurchaseId || {}),
          [d.purchaseId]: ext,
        };
        const purchase = (this.purchases || []).find((p) => p && p.id === d.purchaseId);
        const hydrated = this._hydrateAiReviewFromExtraction(purchase || { id: d.purchaseId }, ext);
        this.aiReviewDlg = {
          ...hydrated,
          queueMode: String(d?.queueMode || ''),
          pendingQueueSkip: false,
          purchaseStatus: String(purchase?.status || 'DRAFT').toUpperCase(),
          committedAt: String(purchase?.committed_at || ''),
          paymentStatus: String(purchase?.payment_status || 'UNKNOWN').toUpperCase(),
          siblings: nextSiblings,
        };
        this.pushToast(`${created.length} nota tambahan dipisah jadi draft baru`);
      } catch (err) {
        d.error = err?.message || 'Gagal memisahkan multi-nota.';
      } finally {
        if (this.aiReviewDlg) this.aiReviewDlg.splitting = false;
      }
    },

    aiReviewItemNeedsCheck(row) {
      return Boolean(row?.unreadable || !row?.product_id || (row?.unit_conversion_required && !(parseAiNumericInput(row?.unit_conversion) > 0)));
    },

    aiReviewFilterCounts() {
      const items = this.aiReviewDlg?.items || [];
      let warn = 0;
      let unlinked = 0;
      for (const row of items) {
        if (!row?.product_id) unlinked += 1;
        if (this.aiReviewItemNeedsCheck(row)) warn += 1;
      }
      return { all: items.length, warn, unlinked };
    },

    filteredAiReviewItems() {
      const items = this.aiReviewDlg?.items || [];
      if (this.isOlahNotaReadOnly) return items;
      const f = this.aiReviewDlg?.itemFilter || 'all';
      if (f === 'unlinked') return items.filter((r) => !r?.product_id);
      if (f === 'warn') return items.filter((r) => this.aiReviewItemNeedsCheck(r));
      return items;
    },

    async copyAiReviewForWa() {
      const rawItems = this.filteredAiReviewItems();
      const { items, skippedPriced } = filterWaItemsNeedingPrice(rawItems, this.products);
      if (!items.length) {
        if (typeof this.pushToast === 'function') {
          this.pushToast(
            skippedPriced > 0
              ? `Semua barang (${skippedPriced}) sudah punya harga jual`
              : 'Tidak ada barang untuk disalin'
          );
        }
        return false;
      }
      const text = buildAiReviewWaMessage(this.aiReviewDlg?.header, items);
      const copied = await copyTextToClipboard(text);
      if (typeof this.pushToast === 'function') {
        const skipSuffix = skippedPriced > 0 ? `, ${skippedPriced} berharga dilewati` : '';
        this.pushToast(copied ? `Teks WA disalin (${items.length} barang${skipSuffix})` : 'Gagal menyalin teks ke clipboard');
      }
      return copied;
    },

    addAiReviewToWaBatch() {
      const rawItems = this.filteredAiReviewItems();
      const { items, skippedPriced } = filterWaItemsNeedingPrice(rawItems, this.products);
      if (!items.length) {
        if (typeof this.pushToast === 'function') {
          this.pushToast(
            skippedPriced > 0
              ? `Semua barang (${skippedPriced}) sudah punya harga jual`
              : 'Tidak ada barang untuk ditambahkan'
          );
        }
        return false;
      }
      const header = { ...(this.aiReviewDlg?.header || {}) };
      const key = String(this.aiReviewDlg?.purchaseId || header.invoice_no || `nota-${Date.now()}`);
      const queue = Array.isArray(this.waBatchQueue) ? [...this.waBatchQueue] : [];
      const entry = {
        key,
        header,
        items: items.map((r) => ({ ...r })),
      };
      const existingIdx = queue.findIndex((q) => q.key === key);
      if (existingIdx >= 0) {
        queue[existingIdx] = entry;
      } else {
        queue.push(entry);
      }
      this.waBatchQueue = queue;
      if (typeof this.pushToast === 'function') {
        const skipSuffix = skippedPriced > 0 ? ` (${skippedPriced} berharga dilewati)` : '';
        this.pushToast(`Masuk batch WA (${queue.length} nota)${skipSuffix}`);
      }
      return true;
    },

    async copyAiReviewWaBatch() {
      const queue = Array.isArray(this.waBatchQueue) ? this.waBatchQueue : [];
      if (!queue.length) {
        if (typeof this.pushToast === 'function') {
          this.pushToast('Batch WA masih kosong');
        }
        return false;
      }
      const text = buildAiReviewWaBatchMessage(queue);
      const copied = await copyTextToClipboard(text);
      if (copied) {
        const count = queue.length;
        this.waBatchQueue = [];
        if (typeof this.pushToast === 'function') {
          this.pushToast(`Batch WA disalin (${count} nota)`);
        }
      } else if (typeof this.pushToast === 'function') {
        this.pushToast('Gagal menyalin batch ke clipboard');
      }
      return copied;
    },

    clearAiReviewWaBatch() {
      this.waBatchQueue = [];
      if (typeof this.pushToast === 'function') {
        this.pushToast('Batch WA dikosongkan');
      }
    },

    toggleAiReviewItem(key) {
      if (!this.aiReviewDlg || this.isOlahNotaReadOnly) return;
      this.aiReviewDlg.activeItemKey = this.aiReviewDlg.activeItemKey === key ? '' : key;
    },

    addAiReviewItem() {
      if (!this.aiReviewDlg) return;
      const key = `ai-row-new-${Date.now()}-${Math.random().toString(36).slice(2, 5)}`;
      const row = {
        _key: key,
        _hppDirty: true,
        raw_name: '',
        product_id: '',
        product_query: '',
        match_suggestions: [],
        unit_name: 'PCS',
        unit_options: [],
        unit_conversion: '',
        unit_conversion_required: false,
        unit_conversion_custom: false,
        qty: 1,
        qty_display: '1',
        unit_price: 0,
        unit_price_display: '',
        line_subtotal: 0,
        line_total: 0,
        line_total_display: '',
        use_line_total_for_hpp: false,
        line_discount: 0,
        effective_unit_hpp_backend: null,
        effective_hpp: 0,
        save_alias: false,
        track_expiry: false,
        expiry_date: '',
        pickerOpen: false,
        productCreating: false,
        unreadable: false,
        note: '',
      };
      this.aiReviewDlg.items.push(row);
      this.aiReviewDlg.activeItemKey = key;
      this.aiReviewDlg.itemFilter = 'all';
      this.markAiReviewDirty();
    },

    removeAiReviewItem(key) {
      if (!this.aiReviewDlg) return;
      this.aiReviewDlg.items = (this.aiReviewDlg.items || []).filter((r) => r._key !== key);
      if (this.aiReviewDlg.activeItemKey === key) this.aiReviewDlg.activeItemKey = '';
      this.recalcAllAiRowsHpp(true);
      this.markAiReviewDirty();
    },

    formatAiHardFlagLabel(fl) {
      const raw = typeof fl === 'string' ? fl : (fl?.message || fl?.code || '');
      if (raw.startsWith('dokumen_non_standar:')) {
        const kind = raw.slice('dokumen_non_standar:'.length).replace(/_/g, ' ').trim();
        if (kind.toUpperCase() === 'SURAT JALAN') {
          return 'Dokumen ini terbaca sebagai SURAT JALAN — jika ada Fakturnya, lampirkan foto ini di Faktur lalu hapus draft ini.';
        }
        return `Dokumen ini terbaca sebagai ${kind} (bukan nota kulakan biasa).`;
      }
      const map = {
        multi_receipt_detected: 'Ada lebih dari 1 nota di foto ini — klik tombol "Pisah Jadi Nota" di atas atau di menu ▾.',
        arithmetic_mismatch: 'Total nota berbeda dengan jumlah barang — periksa angka.',
        grand_total_mismatch: 'Total akhir tidak cocok dengan item — cek diskon/PPN.',
        aritmatika_baris_tidak_cocok: 'Ada baris barang yang perkalian qty × harganya berbeda dari total di kertas — cek satuan/harga.',
        aritmatika_total_tidak_cocok: 'Total akhir di kertas berbeda dari jumlah barang — cek potongan/diskon tulisan tangan, ongkir, atau PPN.',
        items_beda_subtotal: 'Jumlah baris barang belum sama dengan subtotal nota — cek apakah ada baris terlewat atau diskon.',
        baris_subtotal_kosong: 'Ada baris barang yang total harganya belum terbaca.',
        grand_total_kosong: 'Total akhir di kertas tidak terlihat jelas — cek manual.',
        tax_mode_conflict: 'Mode PPN bertentangan dengan total nota — cek pilihan Pajak.',
        konflik_pajak_excluded_vs_included: 'Harga barang terlihat sudah termasuk PPN — cek pilihan Pajak di Info Nota.',
        konflik_pajak_included_vs_excluded: 'PPN terlihat ditambahkan di akhir nota — cek pilihan Pajak di Info Nota.',
        ppn_terdeteksi_tax_mode_belum_jelas: 'Ada nilai PPN di nota, tapi status Pajak (Sudah/Belum PPN) perlu dipastikan.',
        tax_excluded_ppn_amount_kosong: 'Nota memakai PPN terpisah, tapi nominal PPN-nya belum terbaca.',
        ppn_mismatch: 'Nominal PPN perlu diperiksa kembali.',
        supplier_mirip_nama_pembeli: 'Nama supplier terbaca seperti nama toko sendiri — pilih supplier yang benar di Info Nota.',
        tahun_2_digit: 'Tanggal di kertas memakai tahun 2 digit — pastikan tanggal nota sudah benar.',
        baris_tidak_terbaca: 'Ada baris yang kurang jelas — cek foto nota.',
        item_kosong: 'Belum ada baris barang yang terbaca.',
        dokumen_non_standar: 'Dokumen bukan faktur beli biasa.',
        item_asing_perlu_cek: 'Ada barang yang belum tertaut ke katalog.',
      };
      return map[raw] || raw.replace(/_/g, ' ');
    },

    measureAiPhotoStage() {
      const stage = this.$refs?.aiPhotoStage;
      if (!stage || !this.aiReviewDlg) return;
      const rect = stage.getBoundingClientRect();
      if (rect.width > 0 && rect.height > 0) {
        this.aiReviewDlg.photoStageW = Math.round(rect.width);
        this.aiReviewDlg.photoStageH = Math.round(rect.height);
      }
    },

    onAiPhotoLoad(event) {
      const img = event?.target;
      if (!img || !this.aiReviewDlg) return;
      this.aiReviewDlg.photoNatW = img.naturalWidth || 0;
      this.aiReviewDlg.photoNatH = img.naturalHeight || 0;
      this.measureAiPhotoStage();
    },

    selectAiReviewPhoto(idx) {
      if (!this.aiReviewDlg) return;
      this.aiReviewDlg.activePhotoIndex = idx;
      this.aiReviewDlg.photoZoom = 1;
      this.aiReviewDlg.photoPanX = 0;
      this.aiReviewDlg.photoPanY = 0;
      this.aiReviewDlg.cropMode = false;
      this.hideAiMagnifier();
    },

    startAiPhotoCrop() {
      const d = this.aiReviewDlg;
      if (!d || this.isOlahNotaReadOnly || !d.photos?.[d.activePhotoIndex]) return;
      d.photoZoom = 1;
      d.photoPanX = 0;
      d.photoPanY = 0;
      d.cropRect = createDefaultCropRect();
      d.cropKeepOriginal = false;
      d.cropMode = true;
      this.hideAiMagnifier();
      this.measureAiPhotoStage();
    },

    cancelAiPhotoCrop() {
      if (!this.aiReviewDlg) return;
      this.aiReviewDlg.cropMode = false;
      this.aiReviewDlg.cropSaving = false;
      this._aiCropDrag = null;
    },

    resetAiPhotoCrop() {
      if (!this.aiReviewDlg) return;
      this.aiReviewDlg.cropRect = createDefaultCropRect();
      this._aiCropDrag = null;
    },

    onAiCropPointerDown(handle, event) {
      const d = this.aiReviewDlg;
      if (!d?.cropMode || d.cropSaving) return;
      event.preventDefault();
      event.stopPropagation();
      this._aiCropDrag = {
        handle: handle || 'move',
        pointerId: event.pointerId,
        startX: event.clientX,
        startY: event.clientY,
        startRect: { ...d.cropRect },
      };
      if (typeof event.currentTarget?.setPointerCapture === 'function') {
        try { event.currentTarget.setPointerCapture(event.pointerId); } catch {}
      }
    },

    onAiCropPointerMove(event) {
      const d = this.aiReviewDlg;
      const drag = this._aiCropDrag;
      if (!d?.cropMode || !drag || drag.pointerId !== event.pointerId) return;
      const vis = this.activeAiPhotoVisSize;
      if (!(vis.visW > 0) || !(vis.visH > 0)) return;
      const dxNorm = (event.clientX - drag.startX) / vis.visW;
      const dyNorm = (event.clientY - drag.startY) / vis.visH;
      d.cropRect = updateCropRectDrag(drag.startRect, drag.handle, dxNorm, dyNorm);
    },

    onAiCropPointerUp(event) {
      if (this._aiCropDrag && this._aiCropDrag.pointerId === event.pointerId) {
        this._aiCropDrag = null;
      }
    },

    async applyAiPhotoCrop() {
      const d = this.aiReviewDlg;
      const idx = Math.max(0, Number(d?.activePhotoIndex) || 0);
      const oldPhoto = d?.photos?.[idx];
      if (!d || this.isOlahNotaReadOnly || !oldPhoto?.photo_url || d.cropSaving) return;
      d.cropSaving = true;
      d.error = '';
      let objectUrl = '';
      try {
        const res = await fetch(oldPhoto.photo_url);
        if (!res.ok) throw new Error('Gagal mengunduh foto untuk dipotong.');
        const srcBlob = await res.blob();
        objectUrl = URL.createObjectURL(srcBlob);
        const img = await new Promise((resolve, reject) => {
          const el = new Image();
          el.onload = () => resolve(el);
          el.onerror = () => reject(new Error('Gagal memuat gambar nota.'));
          el.src = objectUrl;
        });

        const deg = normalizeRotationDeg(oldPhoto.rotation_deg || 0);
        const natW = img.naturalWidth || img.width;
        const natH = img.naturalHeight || img.height;
        const rotCanvas = document.createElement('canvas');
        const isQuarter = deg === 90 || deg === 270;
        rotCanvas.width = isQuarter ? natH : natW;
        rotCanvas.height = isQuarter ? natW : natH;
        const rctx = rotCanvas.getContext('2d');
        rctx.translate(rotCanvas.width / 2, rotCanvas.height / 2);
        rctx.rotate((deg * Math.PI) / 180);
        rctx.drawImage(img, -natW / 2, -natH / 2);

        const { sx, sy, sw, sh } = computeCropPixelBounds(d.cropRect, rotCanvas.width, rotCanvas.height);
        const outCanvas = document.createElement('canvas');
        outCanvas.width = sw;
        outCanvas.height = sh;
        outCanvas.getContext('2d').drawImage(rotCanvas, sx, sy, sw, sh, 0, 0, sw, sh);

        const rawBlob = await new Promise((resolve, reject) => {
          outCanvas.toBlob(
            (b) => (b ? resolve(b) : reject(new Error('Gagal memproses potongan foto.'))),
            'image/webp',
            0.88
          );
        });
        const fileObj = new File([rawBlob], 'nota-crop.webp', { type: 'image/webp' });
        const { blob, filename } = await this._prepareReceiptUploadBlob(fileObj);

        const purchaseId = d.purchaseId || (typeof this._ensureAiReviewPurchaseCreated === 'function' ? await this._ensureAiReviewPurchaseCreated() : '');
        if (!purchaseId) throw new Error('Draft nota belum siap.');

        if (this.dataSource === 'api' && typeof apiClient.addPurchasePhoto === 'function') {
          const fd = new FormData();
          fd.append('file', blob, filename);
          if (oldPhoto.doc_type) fd.append('doc_type', oldPhoto.doc_type);
          if (oldPhoto.doc_type_custom) fd.append('doc_type_custom', oldPhoto.doc_type_custom);
          if (oldPhoto.note) fd.append('note', oldPhoto.note);
          fd.append('rotation_deg', '0');

          const uploadRes = await apiClient.addPurchasePhoto(purchaseId, fd);
          const newPhoto = uploadRes?.photo || uploadRes;
          if (!newPhoto?.photo_url) throw new Error('Server tidak mengembalikan foto potongan.');

          let nextPhotos = [...(d.photos || [])];
          if (!d.cropKeepOriginal && oldPhoto.id && typeof apiClient.deletePurchasePhoto === 'function') {
            await apiClient.deletePurchasePhoto(purchaseId, oldPhoto.id);
            nextPhotos.splice(idx, 1, newPhoto);
            d.activePhotoIndex = idx;
          } else {
            nextPhotos.push(newPhoto);
            d.activePhotoIndex = nextPhotos.length - 1;
          }
          d.photos = nextPhotos;
          const p = (this.purchases || []).find((row) => row && row.id === purchaseId);
          if (p) {
            p.photos = [...nextPhotos];
            p.photo_count = nextPhotos.length;
            if (nextPhotos[0]?.photo_url) p.receipt_photo_url = nextPhotos[0].photo_url;
          }
        }
        if (d.extractionId) {
          d.isStale = true;
          this.aiExtractionsByPurchaseId = {
            ...(this.aiExtractionsByPurchaseId || {}),
            [purchaseId]: {
              ...(this.aiExtractionsByPurchaseId?.[purchaseId] || {}),
              is_stale: true,
            },
          };
        }
        d.cropMode = false;
        d.photoZoom = 1;
        d.photoPanX = 0;
        d.photoPanY = 0;
        this.pushToast('Foto dipotong — klik Baca Nota (AI) untuk baca ulang');
      } catch (err) {
        d.error = err?.message || 'Gagal memotong foto nota.';
      } finally {
        if (objectUrl) URL.revokeObjectURL(objectUrl);
        d.cropSaving = false;
        this._aiCropDrag = null;
      }
    },

    hideAiMagnifier() {
      if (this.aiReviewDlg?.magnifier) {
        this.aiReviewDlg.magnifier.active = false;
      }
    },

    rotateAiReviewActivePhoto() {
      const ph = this.aiReviewDlg?.photos?.[this.aiReviewDlg.activePhotoIndex];
      if (!ph) return;
      ph.rotation_deg = normalizeRotationDeg((ph.rotation_deg || 0) + 90);
      this.aiReviewDlg.photoPanX = 0;
      this.aiReviewDlg.photoPanY = 0;
      if (this.aiReviewDlg.cropMode) {
        this.aiReviewDlg.cropRect = createDefaultCropRect();
      }
      this.hideAiMagnifier();
      this.measureAiPhotoStage();
    },

    toggleAiPhotoZoom() {
      if (!this.aiReviewDlg) return;
      const nextZoom = (this.aiReviewDlg.photoZoom || 1) > 1 ? 1 : 2;
      this.aiReviewDlg.photoZoom = nextZoom;
      this.aiReviewDlg.photoPanX = 0;
      this.aiReviewDlg.photoPanY = 0;
      this.hideAiMagnifier();
      this.measureAiPhotoStage();
    },

    onAiPhotoClick() {
      if (this.aiReviewDlg?.cropMode) return;
      if (this._aiPhotoDidDrag) {
        this._aiPhotoDidDrag = false;
        return;
      }
      this.toggleAiPhotoZoom();
    },

    onAiPhotoPointerDown(event) {
      const d = this.aiReviewDlg;
      if (!d || d.cropMode || (d.photoZoom || 1) <= 1) return;
      if (event.target?.closest?.('button')) return;
      this.measureAiPhotoStage();
      this._aiDragActive = true;
      this._aiPhotoDidDrag = false;
      this._aiDragPointerId = event.pointerId;
      this._aiDragStartX = event.clientX;
      this._aiDragStartY = event.clientY;
      this._aiPanStartX = d.photoPanX || 0;
      this._aiPanStartY = d.photoPanY || 0;
      if (typeof event.currentTarget?.setPointerCapture === 'function') {
        try { event.currentTarget.setPointerCapture(event.pointerId); } catch {}
      }
    },

    onAiPhotoPointerMove(event) {
      const d = this.aiReviewDlg;
      if (!d) return;
      if (d.cropMode) {
        this.onAiCropPointerMove(event);
        return;
      }
      if (this._aiDragActive && this._aiDragPointerId === event.pointerId && (d.photoZoom || 1) > 1) {
        const dx = event.clientX - this._aiDragStartX;
        const dy = event.clientY - this._aiDragStartY;
        if (Math.abs(dx) > 4 || Math.abs(dy) > 4) this._aiPhotoDidDrag = true;
        const p = d.photos?.[d.activePhotoIndex];
        const deg = normalizeRotationDeg(p?.rotation_deg || 0);
        const stageW = Math.max(0, (d.photoStageW || 0) - 16);
        const stageH = Math.max(0, (d.photoStageH || 0) - 16);
        const fit = computeFittedPhotoDimensions(stageW, stageH, d.photoNatW, d.photoNatH, deg);
        const rawX = this._aiPanStartX + dx;
        const rawY = this._aiPanStartY + dy;
        if (fit.fitW > 0 && fit.fitH > 0) {
          const clamped = computeClampedPan(stageW, stageH, fit.fitW, fit.fitH, d.photoZoom || 1, deg, rawX, rawY);
          d.photoPanX = clamped.panX;
          d.photoPanY = clamped.panY;
        } else {
          d.photoPanX = rawX;
          d.photoPanY = rawY;
        }
        return;
      }

      // Desktop hover kaca pembesar samping otomatis (tanpa saklar, zoom normal saja)
      const isDesktopHover = typeof window !== 'undefined'
        && window.innerWidth >= 1024
        && event.pointerType === 'mouse'
        && typeof window.matchMedia === 'function'
        && window.matchMedia('(hover: hover) and (pointer: fine)').matches;
      if (!isDesktopHover || (d.photoZoom || 1) > 1.01) {
        this.hideAiMagnifier();
        return;
      }
      const img = this.$refs?.aiPhotoImg;
      const stage = this.$refs?.aiPhotoStage;
      const p = d.photos?.[d.activePhotoIndex];
      if (!img || !stage || !p) {
        this.hideAiMagnifier();
        return;
      }
      const imgRect = img.getBoundingClientRect();
      const stageRect = stage.getBoundingClientRect();
      if (
        imgRect.width <= 0 || imgRect.height <= 0
        || event.clientX < imgRect.left || event.clientX > imgRect.right
        || event.clientY < imgRect.top || event.clientY > imgRect.bottom
      ) {
        this.hideAiMagnifier();
        return;
      }
      const proj = computeMagnifierProjection({
        visW: imgRect.width,
        visH: imgRect.height,
        cursorX: event.clientX - imgRect.left,
        cursorY: event.clientY - imgRect.top,
        boxW: 340,
        boxH: 340,
        zoomFactor: 2.5,
        rotationDeg: p.rotation_deg || 0,
      });
      d.magnifier = {
        ...proj,
        active: true,
        reticleLeft: (imgRect.left - stageRect.left) + proj.lensLeft,
        reticleTop: (imgRect.top - stageRect.top) + proj.lensTop,
      };
    },

    onAiPhotoPointerUp(event) {
      if (this.aiReviewDlg?.cropMode) {
        this.onAiCropPointerUp(event);
      }
      if (this._aiDragPointerId === event.pointerId) {
        this._aiDragActive = false;
        this._aiDragPointerId = null;
      }
    },

    onAiPhotoPointerLeave() {
      this._aiDragActive = false;
      this._aiDragPointerId = null;
      this.hideAiMagnifier();
    },

    filteredSuppliersForAiReview() {
      const q = String(this.aiReviewDlg?.header?.supplier_query || '').trim().toLowerCase();
      return (this.suppliers || [])
        .filter((s) => s && s.is_active !== false && (!q || String(s.name || '').toLowerCase().includes(q)))
        .slice(0, 12);
    },

    clearAiReviewSupplier() {
      const h = this.aiReviewDlg?.header;
      if (!h) return;
      h.supplier_id = '';
      h.supplier_query = '';
      h.supplier_highlight_idx = -1;
      h.supplier_picker_open = true;
      this.markAiReviewDirty();
    },

    moveAiSupplierHighlight(delta) {
      const h = this.aiReviewDlg?.header;
      const list = this.filteredSuppliersForAiReview();
      if (!h || list.length === 0) return;
      h.supplier_picker_open = true;
      const next = (Number(h.supplier_highlight_idx ?? -1) + delta + list.length) % list.length;
      h.supplier_highlight_idx = next;
    },

    selectHighlightedAiSupplier() {
      const h = this.aiReviewDlg?.header;
      const list = this.filteredSuppliersForAiReview();
      const idx = Number(h?.supplier_highlight_idx ?? -1);
      if (idx >= 0 && list[idx]) this.selectAiReviewSupplier(list[idx]);
    },

    selectAiReviewSupplier(sup) {
      if (!this.aiReviewDlg?.header) return;
      this.aiReviewDlg.header.supplier_id = sup?.id || '';
      this.aiReviewDlg.header.supplier_query = sup?.name || '';
      this.aiReviewDlg.header.supplier_highlight_idx = -1;
      this.aiReviewDlg.header.supplier_picker_open = false;
      this.markAiReviewDirty();
    },

    async createAiReviewSupplierFromQuery() {
      const h = this.aiReviewDlg?.header;
      if (!h || h.supplier_creating) return;
      const name = String(h.supplier_query || h.supplier_name || '').trim();
      if (!name) return;
      h.supplier_creating = true;
      this.aiReviewDlg.error = '';
      try {
        const res = this.dataSource === 'api'
          ? await apiClient.createSupplier({ name })
          : { id: `local-sup-${Date.now()}`, name, is_active: true };
        const created = res?.supplier || res;
        if (created && created.id) {
          if (!this.suppliers.some((s) => s && s.id === created.id)) {
            this.suppliers = [created, ...this.suppliers];
          }
          h.supplier_id = created.id;
          h.supplier_query = created.name;
          h.supplier_picker_open = false;
          this.markAiReviewDirty();
          this.pushToast(`PT "${created.name}" ditambahkan & dipilih`);
        }
      } catch (err) {
        this.aiReviewDlg.error = err?.message || 'Gagal menambahkan PT baru.';
      } finally {
        h.supplier_creating = false;
      }
    },

    computeAiRowLineSubtotal(row) {
      return computeAiRowLineSubtotal(row);
    },

    recalcAllAiRowsHpp(forceDirty = false) {
      const d = this.aiReviewDlg;
      if (!d) return;
      const items = d.items || [];
      const subtotalRef = items.reduce((sum, it) => sum + computeAiRowLineSubtotal(it), 0);
      d.header.subtotal_ref = subtotalRef;
      const nextTaxMode = deriveAiTaxMode(
        subtotalRef,
        d.header?.paper_grand_total || d.header?.grand_total,
        d.header?.ppn_amount,
        Boolean(d.header?.ppn_included_override),
        Boolean(d.header?.tax_user_edited),
      );
      d.header.tax_mode = nextTaxMode;
      d.taxMode = nextTaxMode;
      if (d.header.tax_user_edited && subtotalRef > 0) {
        d.header.grand_total = computeAiReviewEffectiveTotal(d.header, items);
      }
      for (const it of items) {
        if (forceDirty) it._hppDirty = true;
        it.unit_conversion_required = Boolean(it.product_id && !isAiPurchaseUnitRegistered(it));
        it.effective_hpp = computeAiRowEffectiveHpp(it, d.header);
      }
    },

    recalcAiRowHpp(row) {
      if (!row) return;
      row._hppDirty = true;
      this.recalcAllAiRowsHpp(true);
    },

    onAiRowUseLineTotalToggle(row) {
      if (!row) return;
      if (row.use_line_total_for_hpp && !(Number(row.line_total) > 0)) {
        const seeded = Math.round(Math.max(0, Number(row.qty || 0) * Number(row.unit_price || 0) - Math.abs(Number(row.line_discount || 0))));
        row.line_total = seeded;
        row.line_subtotal = seeded;
        row.line_total_display = seeded > 0 ? formatAiNumericDisplay(seeded) : '';
      }
      this.recalcAllAiRowsHpp(true);
      this.markAiReviewDirty();
    },

    onAiRowLineTotalInput(row, val, event) {
      if (!row) return;
      row.use_line_total_for_hpp = true;
      row.line_total_display = String(val ?? '');
      if (typeof this.formatMoneyInput === 'function') {
        this.formatMoneyInput(row, 'line_total_display', event);
      } else {
        const digits = String(val ?? '').replace(/[^0-9]/g, '');
        const clean = digits ? Number(digits).toLocaleString('id-ID') : '';
        row.line_total_display = clean;
        if (event?.target && event.target.value !== clean) event.target.value = clean;
      }
      const total = Math.max(0, Math.round(parseAiNumericInput(row.line_total_display)));
      row.line_total = total;
      row.line_subtotal = total;
      if (Number(row.qty || 0) > 0) {
        const unitPrice = Math.round((total / Number(row.qty)) * 10000) / 10000;
        row.unit_price = unitPrice;
        row.unit_price_display = formatAiNumericDisplay(unitPrice);
      }
      this.recalcAllAiRowsHpp(true);
      this.markAiReviewDirty();
    },

    onAiRowQtyInput(row, val) {
      if (!row) return;
      row.qty_display = val;
      row.qty = parseAiNumericInput(val);
      if (row.use_line_total_for_hpp && Number(row.line_total || 0) > 0 && Number(row.qty || 0) > 0) {
        const unitPrice = Math.round((Number(row.line_total) / Number(row.qty)) * 10000) / 10000;
        row.unit_price = unitPrice;
        row.unit_price_display = formatAiNumericDisplay(unitPrice);
      } else {
        const sub = Math.round(Math.max(0, Number(row.qty || 0) * Number(row.unit_price || 0) - Math.abs(Number(row.line_discount || 0))));
        row.line_subtotal = sub;
        row.line_total = sub;
        row.line_total_display = sub > 0 ? formatAiNumericDisplay(sub) : '';
      }
      this.recalcAllAiRowsHpp(true);
      this.markAiReviewDirty();
    },

    onAiRowPriceInput(row, val, event) {
      if (!row) return;
      row.use_line_total_for_hpp = false;
      const el = event?.target;
      const state = computeAiDecimalMoneyInputState(val, el?.selectionStart, event?.inputType);
      row.unit_price_display = state.value;
      if (el) {
        el.value = state.value;
        if (typeof el.setSelectionRange === 'function') {
          try {
            el.setSelectionRange(state.caret, state.caret);
          } catch (_) {
            // ignore unsupported input types
          }
        }
      }
      row.unit_price = parseAiNumericInput(state.value);
      const sub = Math.round(Math.max(0, Number(row.qty || 0) * Number(row.unit_price || 0) - Math.abs(Number(row.line_discount || 0))));
      row.line_subtotal = sub;
      row.line_total = sub;
      row.line_total_display = sub > 0 ? formatAiNumericDisplay(sub) : '';
      this.recalcAllAiRowsHpp(true);
      this.markAiReviewDirty();
    },

    onAiRowConvInput(row, val) {
      if (!row) return;
      row.unit_conversion = val;
      row.unit_conversion_custom = parseAiNumericInput(val) > 0;
      this.markAiReviewDirty();
    },

    filteredProductsForAiRow(row) {
      const q = String(row?.product_query || '').trim().toLowerCase();
      if (!q && Array.isArray(row?.match_suggestions) && row.match_suggestions.length > 0) {
        return row.match_suggestions.slice(0, 3).map((s) => ({
          id: s.product_id || s.id,
          name: s.product_name || s.name || '',
          is_alias: Boolean(s.is_alias || String(s.source || '').toLowerCase() === 'alias'),
          score: s.score,
          _raw: (this.products || []).find((p) => p && p.id === (s.product_id || s.id)) || null,
        }));
      }
      return (this.products || [])
        .filter((p) => {
          if (!p || p.is_active === false) return false;
          if (!q) return true;
          return `${p.name || ''} ${p.sku || ''} ${p.alias || ''}`.toLowerCase().includes(q);
        })
        .slice(0, 15)
        .map((p) => ({
          id: p.id,
          name: p.name,
          is_alias: false,
          _raw: p,
        }));
    },

    clearAiRowProduct(row) {
      if (!row) return;
      row.product_id = '';
      row.product_query = '';
      row.unit_options = [];
      row.units = [];
      row._unitsEditedManual = false;
      row.track_expiry = Boolean(row.expiry_date);
      row.unit_conversion_required = false;
      row.unit_conversion = '';
      row.unit_conversion_custom = false;
      row.save_alias = false;
      row.pickerOpen = true;
      this.markAiReviewDirty();
    },

    selectAiRowProduct(row, option) {
      if (!row || !option) return;
      const prevProdId = String(row.product_id || '').trim();
      const nextProdId = String(option.id || '').trim();
      const prod = option._raw || (this.products || []).find((p) => p && p.id === option.id) || null;
      row.product_id = nextProdId;
      row.product_query = option.name || prod?.name || '';
      row.save_alias = Boolean(row.product_id && row.raw_name);
      if (prod) {
        row.track_expiry = Boolean(prod.track_expiry || row.expiry_date);
        row.unit_options = this._buildAiUnitOptions(prod);
        if (prevProdId !== nextProdId || !row._unitsEditedManual || !Array.isArray(row.units) || row.units.length === 0) {
          row.units = typeof this._buildAiItemUnitsFromProduct === 'function'
            ? this._buildAiItemUnitsFromProduct(prod)
            : getNormalizedCatalogUnits(prod).map((u) => ({
                unit: u.unit_name,
                conversion: String(u.conversion_qty),
                retail_price: u.retail_price > 0 ? Math.round(u.retail_price).toLocaleString('id-ID') : '',
                wholesale_min_qty: u.wholesale_min_qty > 0 ? String(u.wholesale_min_qty) : '',
                wholesale_price: u.wholesale_price > 0 ? Math.round(u.wholesale_price).toLocaleString('id-ID') : '',
                is_base: u.is_base,
                grosir_open: Boolean(u.wholesale_min_qty > 0 || u.wholesale_price > 0),
              }));
          row._unitsEditedManual = false;
        }
        const curUnit = String(row.unit_name || '').trim().toUpperCase();
        if (!curUnit && row.unit_options[0]) {
          row.unit_name = row.unit_options[0].unit_name;
          row.unit_conversion_required = false;
        } else {
          // NEVER silently downgrade unit (e.g. PAK -> PCS). Require inline conversion instead.
          row.unit_conversion_required = !row.unit_options.some((u) => u.unit_name === curUnit);
          if (!row.unit_conversion_required) {
            row.unit_conversion = '';
            row.unit_conversion_custom = false;
          }
        }
      }
      row.pickerOpen = false;
      this.markAiReviewDirty();
    },

    getAiRowCatalogProduct(row) {
      if (!row?.product_id) return null;
      return (this.products || []).find((p) => p && p.id === row.product_id) || null;
    },

    getAiRowReadOnlyUnitsSummary(row) {
      if (!row?.product_id) return null;
      const prod = (this.products || []).find((p) => p && String(p.id) === String(row.product_id));
      if (!prod) return null;
      const units = getNormalizedCatalogUnits(prod);
      if (units.length === 0) return null;
      const baseCost = Number(prod.cost_price || 0);
      const baseUnit = String(prod.base_unit || 'PCS').toUpperCase();
      return {
        productId: prod.id,
        baseUnit,
        units: units.map((u) => {
          const modal = Math.round(baseCost * Number(u.conversion_qty || 1));
          const retail = Math.round(Number(u.retail_price || 0));
          return {
            unit_name: u.unit_name,
            conversion_qty: u.conversion_qty,
            is_base: u.is_base,
            modal,
            retail_price: retail,
          };
        }),
      };
    },

    getAiRowCatalogSummary(row) {
      const prod = this.getAiRowCatalogProduct(row);
      if (!prod) return null;
      const units = getNormalizedCatalogUnits(prod);
      const baseUnit = String(prod.base_unit || units[0]?.unit_name || 'PCS').trim().toUpperCase();
      const stock = Number(prod.stock ?? prod.stock_qty ?? 0);
      const costPrice = Number(prod.cost_price || 0);
      return {
        stock,
        base_unit: baseUnit,
        cost_price: costPrice,
        units: units.map((u) => ({
          ...u,
          modal: Math.round(costPrice * u.conversion_qty * 10000) / 10000,
        })),
      };
    },

    getAiRowBuyConversion(row) {
      return resolveAiPurchaseUnitConversion(row);
    },

    getAiRowBaseUnitHpp(row) {
      const eff = Number(row?.effective_hpp || row?.unit_price || 0);
      if (!(eff > 0)) return 0;
      const buyConv = this.getAiRowBuyConversion(row);
      if (!(buyConv > 0)) return 0;
      return Math.round((eff / buyConv) * 10000) / 10000;
    },

    getAiRowUnitLiveModal(row, u) {
      const baseHpp = this.getAiRowBaseUnitHpp(row);
      if (!(baseHpp > 0)) return 0;
      const uConv = parseAiNumericInput(u?.conversion ?? u?.conversion_qty ?? 1) || 1;
      const buyConv = this.getAiRowBuyConversion(row);
      const eff = Number(row?.effective_hpp || row?.unit_price || 0);
      if (eff > 0 && buyConv > 0 && Math.abs(uConv - buyConv) < 0.0001) {
        return Math.round(eff * 10000) / 10000;
      }
      const raw = Math.round(baseHpp * uConv * 10000) / 10000;
      return Math.abs(raw - Math.round(raw)) < 0.01 ? Math.round(raw) : raw;
    },

    getAiRowUnitLiveMargin(row, u) {
      const retail = Number(String(u?.retail_price ?? '0').replace(/[^0-9]/g, '') || 0);
      if (!(retail > 0)) return null;
      const modal = this.getAiRowUnitLiveModal(row, u);
      if (!(modal > 0)) return null;
      return Math.round(retail - modal);
    },

    formatAiRowConversionTeaser(row) {
      const prod = this.getAiRowCatalogProduct(row);
      if (!prod) return '';
      const buyCost = Number(row?.effective_hpp || row?.unit_price || 0);
      const est = estimateCatalogUnitConversions(buyCost, prod);
      if (!est.entries || est.entries.length === 0) return '';
      const baseUnit = String(prod.base_unit || 'PCS').trim().toUpperCase();
      const fmtQty = (n) => formatAiNumericDisplay(n);
      if (est.basis === 'cost') {
        const parts = est.entries.map((e) => (
          e.is_base
            ? `±${fmtQty(e.approx_qty)} ${e.unit_name}`
            : `±${fmtQty(e.approx_qty)} ${e.unit_name} (1 ${e.unit_name} = ${fmtQty(e.conversion_qty)} ${baseUnit})`
        ));
        return `Acuan modal lama → ${parts.join(' · ')} — tetap cek fisik`;
      }
      const parts = est.entries.map((e) => `~${fmtQty(e.approx_qty)} ${e.unit_name}`);
      return `Acuan harga jual lama → kisaran ${parts.join(' · ')} — tetap cek fisik`;
    },

    getAiRowBaseUnitName(row) {
      if (Array.isArray(row?.units)) {
        const activeBase = row.units.find((u) => u?.is_base && String(u?.unit || '').trim());
        if (activeBase) return String(activeBase.unit).trim().toUpperCase();
      }
      const prod = this.getAiRowCatalogProduct?.(row);
      if (prod?.base_unit) return String(prod.base_unit).trim().toUpperCase();
      if (row?.unit_options?.[0]?.unit_name) return String(row.unit_options[0].unit_name).trim().toUpperCase();
      return 'PCS';
    },

    formatAiRowDiscountSummary(row) {
      const fmt = (v) => (typeof this.formatCostInput === 'function' ? this.formatCostInput(v) : formatAiNumericDisplay(v));
      return formatAiRowDiscountSummary(row, fmt);
    },

    getAiRowTaxHppNotice(row) {
      const fmt = typeof this.formatCostInput === 'function' ? this.formatCostInput : formatAiNumericDisplay;
      return formatAiRowTaxHppNotice(row, this.aiReviewDlg?.header, fmt);
    },

    getAiHppBasisSummary() {
      return formatAiHppBasisSummary(this.aiReviewDlg?.header, formatAiNumericDisplay, {
        sumLines: this.aiReviewTotalDiff?.itemsTotal,
      });
    },

    formatAiRowEffectiveHppSummary(row) {
      const eff = Number(row?.effective_hpp || 0);
      const unitName = String(row?.unit_name || 'PCS').trim().toUpperCase();
      const fmtCost = (v) => (typeof this.formatCostInput === 'function' ? this.formatCostInput(v) : formatAiNumericDisplay(v));
      const head = `HPP Efektif: Rp ${fmtCost(eff)} / ${unitName}`;
      const buyConv = resolveAiPurchaseUnitConversion(row);
      const baseUnit = typeof this.getAiRowBaseUnitName === 'function'
        ? this.getAiRowBaseUnitName(row)
        : String(
          row?.units?.find((u) => u?.is_base && String(u?.unit || '').trim())?.unit
          || this.getAiRowCatalogProduct?.(row)?.base_unit
          || row?.base_unit
          || row?.unit_options?.[0]?.unit_name
          || 'PCS'
        ).trim().toUpperCase();
      if (buyConv > 0 && Math.abs(buyConv - 1) > 0.0001 && eff > 0 && baseUnit && baseUnit !== unitName) {
        const baseHpp = Math.round((eff / buyConv) * 10000) / 10000;
        return `${head} (Rp ${fmtCost(baseHpp)} / ${baseUnit})`;
      }
      return head;
    },

    getAiRowOverpricedUnits(row) {
      if (!row?.product_id) return [];
      const baseHpp = this.getAiRowBaseUnitHpp(row);
      if (!(baseHpp > 0)) return [];
      const sourceUnits = Array.isArray(row.units) && row.units.length > 0
        ? row.units.map((u) => ({
            unit_name: String(u?.unit || '').trim().toUpperCase(),
            conversion_qty: parseAiNumericInput(u?.conversion) || 1,
            retail_price: Number(String(u?.retail_price ?? '0').replace(/[^0-9]/g, '') || 0),
          }))
        : getNormalizedCatalogUnits(this.getAiRowCatalogProduct(row));
      const over = [];
      for (const u of sourceUnits) {
        if (!u.unit_name || !(u.retail_price > 0)) continue;
        const modal = baseHpp * u.conversion_qty;
        if (modal > u.retail_price) over.push(u.unit_name);
      }
      return over;
    },

    aiUnitComboOptions(key, row) {
      const seen = new Set();
      const priority = [];
      const addOpt = (raw, target) => {
        const norm = String(raw || '').trim().toUpperCase();
        if (!norm || seen.has(norm)) return;
        seen.add(norm);
        target.push(norm);
      };
      for (const u of row?.units || []) addOpt(u?.unit, priority);
      for (const u of row?.unit_options || []) addOpt(u?.unit_name, priority);
      const presets = [];
      for (const u of this.storeUnits || []) addOpt(u, presets);
      const combined = [...priority, ...presets];
      const q = String(this.comboFilter?.[key] ?? '').trim().toLowerCase();
      if (!q) return combined;
      return combined.filter((opt) => opt.toLowerCase().includes(q));
    },

    onAiRowUnitChange(row, unitName) {
      if (!row) return;
      const norm = String(unitName || '').trim().toUpperCase();
      row.unit_name = norm;
      row.unit_conversion_required = Boolean(row.product_id && !isAiPurchaseUnitRegistered(row));
      if (!row.unit_conversion_required) {
        row.unit_conversion = '';
        row.unit_conversion_custom = false;
      }
      this.recalcAllAiRowsHpp(true);
      this.markAiReviewDirty();
    },

    onAiItemUnitNameChange(row, u, unitName) {
      if (!row || !u) return;
      const norm = String(unitName || '').trim().toUpperCase();
      u.unit = norm;
      if (u.is_base && norm) {
        row.base_unit = norm;
      }
      row._unitsEditedManual = true;
      this.recalcAllAiRowsHpp(true);
      this.markAiReviewDirty();
    },

    addAiItemUnitRow(row) {
      if (!row) return;
      if (!Array.isArray(row.units)) row.units = [];
      const isFirst = row.units.length === 0;
      row.units.push({
        unit: isFirst ? String(row.base_unit || row.unit_name || 'PCS').toUpperCase() : '',
        conversion: isFirst ? '1' : '',
        is_base: isFirst,
        retail_price: '',
        wholesale_min_qty: '',
        wholesale_price: '',
        grosir_open: false,
      });
      this.recalcAllAiRowsHpp(true);
      this.markAiReviewDirty();
    },

    removeAiItemUnitRow(row, idx) {
      if (!row || !Array.isArray(row.units) || row.units.length <= 1) return;
      if (row.product_id && row.units[idx]?.is_base) return;
      const wasBase = Boolean(row.units[idx]?.is_base);
      row.units.splice(idx, 1);
      if (wasBase && row.units.length > 0) {
        row.units[0].is_base = true;
        row.units[0].conversion = '1';
        row.base_unit = String(row.units[0].unit || 'PCS').trim().toUpperCase();
      }
      row.replace_units = true;
      row._unitsEditedManual = true;
      this.recalcAllAiRowsHpp(true);
      this.markAiReviewDirty();
    },

    setAiItemBaseUnit(row, idx) {
      if (!row || !Array.isArray(row.units) || idx < 0 || idx >= row.units.length) return;
      if (row.product_id) return;
      const targetConv = parseAiNumericInput(row.units[idx]?.conversion) || 1;
      row.units.forEach((u, i) => {
        const isBase = i === idx;
        u.is_base = isBase;
        if (isBase) {
          u.conversion = '1';
          row.base_unit = String(u.unit || 'PCS').trim().toUpperCase();
        } else if (targetConv > 0) {
          const orig = parseAiNumericInput(u.conversion) || 1;
          u.conversion = String(Math.round((orig / targetConv) * 1000) / 1000).replace('.', ',');
        }
      });
      row._unitsEditedManual = true;
      this.recalcAllAiRowsHpp(true);
      this.markAiReviewDirty();
    },

    validateAiReview() {
      const d = this.aiReviewDlg;
      const errs = {};
      if (!d) return null;
      const mode = String(d.intentMode || 'NEW').toUpperCase();
      if (mode === 'NEW' && (!Array.isArray(d.items) || d.items.length === 0)) {
        errs.items = 'Belanja Baru minimal harus memiliki 1 baris barang.';
        d.fieldErrors = errs;
        return { message: errs.items, tab: 'items', itemKey: '' };
      }
      for (const row of (d.items || [])) {
        if (row.product_id && row.unit_conversion_required && !(parseAiNumericInput(row.unit_conversion) > 0)) {
          const msg = `Isi konversi satuan untuk "${row.raw_name || row.product_query}" (${row.unit_name} → satuan dasar).`;
          errs[`conv_${row._key}`] = msg;
          d.fieldErrors = errs;
          return { message: msg, tab: 'items', itemKey: row._key };
        }
        if (Array.isArray(row.units)) {
          for (const u of row.units) {
            const wsPrice = Math.round(Number(String(u?.wholesale_price ?? '').replace(/[^0-9]/g, '') || 0));
            const wsMin = parseAiNumericInput(u?.wholesale_min_qty);
            if (wsPrice > 0 && !(wsMin > 0)) {
              const msg = `Minimal beli grosir ${String(u?.unit || 'satuan').toUpperCase()} wajib lebih dari 0 bila harga grosir diisi.`;
              errs[`ws_${row._key}`] = msg;
              d.fieldErrors = errs;
              return { message: msg, tab: 'items', itemKey: row._key };
            }
          }
        }
      }
      if (!normalizeIsoDate(d.header?.purchase_date)) {
        errs.purchase_date = 'Tanggal nota harus valid (YYYY-MM-DD).';
        d.fieldErrors = errs;
        return { message: errs.purchase_date, tab: 'info', itemKey: '' };
      }
      d.fieldErrors = {};
      return null;
    },

    async submitAiReviewCommit({ continueNext = false } = {}) {
      const d = this.aiReviewDlg;
      if (!d || d.committing) return;
      d.confirmCommitOpen = false;
      d.error = '';
      const invalid = this.validateAiReview();
      if (invalid) {
        d.error = invalid.message;
        d.activeTab = invalid.tab;
        if (invalid.itemKey) d.activeItemKey = invalid.itemKey;
        this.$nextTick?.(() => {
          const el = this.$refs?.aiReviewDialog?.querySelector('[data-ai-invalid="true"]');
          if (el && typeof el.scrollIntoView === 'function') {
            el.scrollIntoView({ behavior: 'smooth', block: 'center' });
          }
        });
        return;
      }

      const isBerandaQueue = d.queueMode === 'beranda';
      const nextSibling = continueNext ? this.olahNotaNextSibling : null;
      d.committing = true;
      try {
        const purchaseId = d.purchaseId || (typeof this._ensureAiReviewPurchaseCreated === 'function' ? await this._ensureAiReviewPurchaseCreated() : '');
        if (!purchaseId) return;
        const payload = buildAiCommitPayload(d, toLocalDateKey(new Date()));
        const res = await apiClient.commitPurchase(purchaseId, payload);
        if (res?.purchase) this._upsertPurchaseLocal(res.purchase);
        this.aiExtractionsByPurchaseId = {
          ...(this.aiExtractionsByPurchaseId || {}),
          [purchaseId]: {
            ...(this.aiExtractionsByPurchaseId?.[purchaseId] || {}),
            status: 'COMMITTED',
          },
        };
        const p = (this.purchases || []).find((row) => row && row.id === purchaseId);
        if (p) {
          p.extraction_status = 'COMMITTED';
          p.status = 'COMPLETED';
        }
        d.dirty = false;
        d.purchaseStatus = 'COMPLETED';
        if (this.dataSource === 'api' && typeof this.syncApiCatalogAndCustomers === 'function') {
          this._productsEtag = '';
          await this.syncApiCatalogAndCustomers();
        }
        this.pushToast('Nota berhasil disimpan & diterapkan');
        if (isBerandaQueue) {
          if (this.dataSource === 'api' && typeof this.loadPurchasesModule === 'function') {
            try { await this.loadPurchasesModule(true); } catch { /* tetap pakai state lokal */ }
          }
          const nextQueueNota = (this.notaQueue || []).find((row) => row && String(row.id) !== String(d.purchaseId));
          if (nextQueueNota && nextQueueNota.id) {
            await this.openAiReviewForPurchase(nextQueueNota, { queueMode: 'beranda' });
          } else {
            this.closeAiReview(true);
            this.pushToast('Semua nota berfoto sudah beres');
          }
        } else if (nextSibling && nextSibling.id) {
          await this.openAiReviewForPurchase(nextSibling.id);
        } else {
          this.closeAiReview(true);
        }
      } catch (err) {
        d.error = formatAiCommitErrorMessage(err);
      } finally {
        d.confirmCommitOpen = false;
        d.committing = false;
      }
    },
  };
}
