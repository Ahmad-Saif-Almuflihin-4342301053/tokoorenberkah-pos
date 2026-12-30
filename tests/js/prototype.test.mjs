import test from 'node:test';
import assert from 'node:assert/strict';

import { parseQuickType, matchCatalog } from '../../web/static/js/quickTypeParser.js';
import {
  crc16Ccitt,
  parseTlv,
  validateQrisPayload,
  generateDynamicQris,
  extractQrisMeta,
  isLikelyMerchantIdOnly,
  inspectStaticQrisInput,
  decodeQrFromImageData,
} from '../../web/static/js/qrisEmvco.js';
import {
  DUMMY_PRODUCTS,
  DUMMY_STORE,
  DUMMY_CUSTOMERS,
  DUMMY_INITIAL_ORDERS,
  DUMMY_SHIFT_HISTORY,
} from '../../web/static/js/mockData.js';
import {
  resolveUnitPrice,
  normalizeRotationDeg,
  clampViewerZoom,
  computeReceiptFitScale,
  buildPhotoPatchPayload,
  compressReceiptImageToWebp,
  orderDisplayTitle,
  orderDisplaySubtitle,
  toLocalDateKey,
  filterOrdersByPeriod,
  buildProductSalesReport,
  buildSalesCsv,
  buildShiftCashCsv,
  computeFinancialSummary,
  productNearestExpiryDays,
  sortBatchesFefo,
  formatStockBreakdown,
  formatUnitPriceBreakdown,
  formatBatchAllocations,
  computeStockInConversion,
  parseAndValidateBatches,
  deductFromBatchesFefo,
  restoreToBatches,
  parseAndValidateUnits,
  STORE_UNITS,
  createPosApp,
  formatCompactItemCount,
  resolveSheetGestureOutcome,
  buildEscPosReceiptBase64,
  parseDecimalInput,
  caretPositionAfterFormat,
  computeMoneyInputState,
  formatRupiahValue,
  buildNotaQueue,
  formatNotaQueueDate,
  notaSkipStorageKey,
  computeQuickCheckMargin,
  roundCost4,
  roundQty3,
  formatCostInput,
  parseCostInput,
  computeUnitMargin,
  formatIndonesianDate,
  formatQuickEditErrorMessage,
  ROLE_PERMISSIONS,
  resolveRolePermissions,
  computePurchaseItemSubtotal,
  labelExpenseCategory,
  labelPurchasePayment,
  labelPurchaseDocType,
  purchasePartyKey,
  groupPurchasesByParty,
  groupPartyPurchasesByDate,
  buildOpnameCountPayload,
  buildOpnameCountDraft,
  setBaseUnitRow,
  computeBaseUnitSwitchMeta,
  wholesaleTotalPreview,
} from '../../web/static/js/app.js';
import {
  PRINTER_PREFS_KEY,
  SPP_SERVICE_UUID,
  BLE_CHUNK_SIZE,
  buildEscPosBytes,
  buildRawBtUrl,
  loadPrinterPrefs,
  savePrinterPrefs,
  connectBluetoothBlePrinter,
  connectSerialPrinter,
} from '../../web/static/js/thermalPrinter.js';
import fs from 'node:fs';
import path from 'node:path';

test('quickTypeParser handles leading qty + unit + query', () => {
  const res = parseQuickType('2 dus cup');
  assert.equal(res.qty, 2);
  assert.equal(res.unitHint, 'DUS');
  assert.equal(res.query, 'cup');
});

test('quickTypeParser handles trailing qty + unit', () => {
  const res = parseQuickType('cup 2 dus');
  assert.equal(res.qty, 2);
  assert.equal(res.unitHint, 'DUS');
  assert.equal(res.query, 'cup');
});

test('quickTypeParser resolves Indonesian unit aliases (renceng, bks, lsn, ktg)', () => {
  const renceng = parseQuickType('3 renceng kopi');
  assert.deepEqual({ qty: renceng.qty, unit: renceng.unitHint, q: renceng.query }, {
    qty: 3,
    unit: 'RENTENG',
    q: 'kopi',
  });

  const bks = parseQuickType('2 bks rokok');
  assert.equal(bks.unitHint, 'BUNGKUS');
  assert.equal(bks.qty, 2);

  const lsn = parseQuickType('1 lsn tisu');
  assert.equal(lsn.unitHint, 'LUSIN');

  const ktg = parseQuickType('4 ktg plastik');
  assert.equal(ktg.unitHint, 'PAK');
});

test('quickTypeParser handles decimal quantities (dot and comma)', () => {
  const dotRes = parseQuickType('0.5 kg gula');
  assert.equal(dotRes.qty, 0.5);
  assert.equal(dotRes.unitHint, 'KG');
  assert.equal(dotRes.query, 'gula');

  const commaRes = parseQuickType('1,5 kg gula');
  assert.equal(commaRes.qty, 1.5);
  assert.equal(commaRes.unitHint, 'KG');
  assert.equal(commaRes.query, 'gula');
});

test('quickTypeParser handles multiplier syntax (3x mika) and bare SKU codes', () => {
  const mul = parseQuickType('3x mika');
  assert.equal(mul.qty, 3);
  assert.equal(mul.unitHint, null);
  assert.equal(mul.query, 'mika');

  const sku = parseQuickType('MIKA-2C');
  assert.equal(sku.qty, 1);
  assert.equal(sku.unitHint, null);
  assert.equal(sku.query, 'MIKA-2C');
});

test('matchCatalog selects matching product, unit, and qty cleanly', () => {
  const dusMatch = matchCatalog(DUMMY_PRODUCTS, '2 dus cup');
  assert.ok(dusMatch.length > 0);
  assert.equal(dusMatch[0].product.sku, 'CUP-120ML');
  assert.equal(dusMatch[0].selectedUnit.unit, 'DUS');
  assert.equal(dusMatch[0].qty, 2);
  assert.equal(dusMatch[0].unitMatched, true);

  const exactSku = matchCatalog(DUMMY_PRODUCTS, 'MIKA-2C');
  assert.equal(exactSku[0].product.sku, 'MIKA-2C');
  assert.equal(exactSku[0].selectedUnit.unit, 'PAK');
  assert.equal(exactSku[0].qty, 1);

  const barcodeHit = matchCatalog(DUMMY_PRODUCTS, '8990001000012');
  assert.equal(barcodeHit[0].product.sku, 'CUP-120ML');
  assert.equal(barcodeHit[0].selectedUnit.unit, 'DUS');
});

test('matchCatalog preserves numeric product codes like 120ml or 18 VINS without treating leading digits as qty', () => {
  const synthetic = [
    ...DUMMY_PRODUCTS,
    {
      id: 99,
      sku: '18 VINS',
      name: 'Mika 18 Vins',
      rack: 'RAK A1',
      base_unit: 'PAK',
      units: [{ unit: 'PAK', conversion: 1, barcode: null, retail_price: 5000, wholesale_price: 4500 }],
    },
  ];
  const res120 = matchCatalog(synthetic, '120ml');
  assert.equal(res120[0].product.sku, 'CUP-120ML');
  assert.equal(res120[0].qty, 1);

  const res18 = matchCatalog(synthetic, '18 vins');
  assert.equal(res18[0].product.sku, '18 VINS');
  assert.equal(res18[0].qty, 1);
});

test('qrisEmvco CRC16-CCITT matches official EMVCo test vector', () => {
  // Known standard EMVCo CRC16-CCITT test vector over "123456789" -> "29B1"
  assert.equal(crc16Ccitt('123456789'), '29B1');
});

test('qrisEmvco validates dummy static QRIS and converts to valid dynamic QRIS', () => {
  const staticCheck = validateQrisPayload(DUMMY_STORE.staticQris);
  assert.equal(staticCheck.valid, true, staticCheck.error);

  const dyn = generateDynamicQris(DUMMY_STORE.staticQris, 15000);
  const dynCheck = validateQrisPayload(dyn);
  assert.equal(dynCheck.valid, true, dynCheck.error);

  const tags = parseTlv(dyn);
  const tag01 = tags.find((t) => t.tag === '01');
  const tag54 = tags.find((t) => t.tag === '54');
  const tag63 = tags.find((t) => t.tag === '63');

  assert.equal(tag01?.value, '12');
  assert.equal(tag54?.value, '15000');
  assert.equal(tag54?.length, 5);
  assert.ok(dyn.includes('5405150005802ID'));
  assert.equal(tag63?.value, crc16Ccitt(dyn.slice(0, -4)));

  const meta = extractQrisMeta(dyn);
  assert.equal(meta.merchantName, 'TOKO SERAMBI BERKAH');
  assert.equal(meta.isDynamic, true);
  assert.equal(meta.amount, 15000);
});

test('qrisEmvco rejects zero/negative amounts and corrupted payloads', () => {
  assert.throws(() => generateDynamicQris(DUMMY_STORE.staticQris, 0));
  assert.throws(() => generateDynamicQris(DUMMY_STORE.staticQris, -5000));
  assert.throws(() => generateDynamicQris(DUMMY_STORE.staticQris.slice(0, -4) + '0000', 10000));
});

test('resolveUnitPrice supports optional wholesale min_qty, unit-only pricing, and single-price items', () => {
  const retailCust = DUMMY_CUSTOMERS[0]; // Pembeli Umum (RETAIL)
  const b2bCust = DUMMY_CUSTOMERS[1]; // Dapur Melati (WHOLESALE)

  // 1. Multi-unit without wholesale discount (Cup Puding DUS/SLOP/PCS)
  const cup = DUMMY_PRODUCTS.find((p) => p.sku === 'CUP-120ML');
  const cupDus = cup.units.find((u) => u.unit === 'DUS');
  assert.deepEqual(resolveUnitPrice(cupDus, 1, retailCust), { price: 315000, isWholesale: false, reason: '' });
  assert.deepEqual(resolveUnitPrice(cupDus, 5, b2bCust), { price: 315000, isWholesale: false, reason: '' });

  // 2. Single-price item without wholesale discount (Mika 2C)
  const mika = DUMMY_PRODUCTS.find((p) => p.sku === 'MIKA-2C');
  assert.deepEqual(resolveUnitPrice(mika.units[0], 20, b2bCust), { price: 42000, isWholesale: false, reason: '' });

  // 3. Optional wholesale min_qty (Plastik PP 1kg: >= 10 PAK -> Rp 6.800)
  const plastik = DUMMY_PRODUCTS.find((p) => p.sku === 'PLK-BOYO-1KG');
  const plastikPak = plastik.units.find((u) => u.unit === 'PAK');
  assert.deepEqual(resolveUnitPrice(plastikPak, 9, retailCust), { price: 7500, isWholesale: false, reason: '' });
  assert.deepEqual(resolveUnitPrice(plastikPak, 10, retailCust), {
    price: 6800,
    isWholesale: true,
    reason: 'Grosir ≥ 10 PAK',
  });
  assert.deepEqual(resolveUnitPrice(plastikPak, 1, b2bCust), {
    price: 6800,
    isWholesale: true,
    reason: 'Harga Langganan',
  });
});

test('matchCatalog matches handwritten marker-code aliases like segitiga and boyo', () => {
  const sgt = matchCatalog(DUMMY_PRODUCTS, 'segitiga');
  assert.ok(sgt.length > 0);
  assert.equal(sgt[0].product.sku, 'TPG-SGT-1KG');
  assert.equal(sgt[0].qty, 1);

  const sgtQty = matchCatalog(DUMMY_PRODUCTS, '5 kg segitiga');
  assert.equal(sgtQty[0].product.sku, 'TPG-SGT-1KG');
  assert.equal(sgtQty[0].selectedUnit.unit, 'KG');
  assert.equal(sgtQty[0].qty, 5);

  const boyo = matchCatalog(DUMMY_PRODUCTS, 'boyo 1kg');
  assert.equal(boyo[0].product.sku, 'PLK-BOYO-1KG');
});

test('orderDisplayTitle shows named customer first and queue_label for Pembeli Umum', () => {
  const b2bOrder = { customer_name: 'Dapur Melati', queue_label: 'Order WA Pagi' };
  assert.equal(orderDisplayTitle(b2bOrder), 'Dapur Melati');
  assert.equal(orderDisplaySubtitle(b2bOrder), 'Order WA Pagi');

  const umumNamedQueue = { customer_name: 'Pembeli Umum', queue_label: 'Ibu Kerudung Biru' };
  assert.equal(orderDisplayTitle(umumNamedQueue), 'Ibu Kerudung Biru');
  assert.equal(orderDisplaySubtitle(umumNamedQueue), 'Pembeli Umum');
});

test('30-day dummy dataset aggregates consistently across today, 7d, and 30d + CSV export', () => {
  assert.ok(DUMMY_PRODUCTS.length >= 25, 'Expected >= 25 products for pagination demo');
  assert.ok(DUMMY_INITIAL_ORDERS.length >= 25, 'Expected 1 month of dummy orders');
  assert.ok(DUMMY_SHIFT_HISTORY.length >= 4, 'Expected multi-day shift history');

  const todayOrders = filterOrdersByPeriod(DUMMY_INITIAL_ORDERS, 'today');
  const weekOrders = filterOrdersByPeriod(DUMMY_INITIAL_ORDERS, '7d');
  const monthOrders = filterOrdersByPeriod(DUMMY_INITIAL_ORDERS, '30d');

  assert.ok(todayOrders.length < weekOrders.length);
  assert.ok(weekOrders.length < monthOrders.length);

  const monthReport = buildProductSalesReport(DUMMY_PRODUCTS, DUMMY_INITIAL_ORDERS, '30d');
  const soldItems = monthReport.filter((r) => r.qty_sold > 0);
  const unsoldItems = monthReport.filter((r) => r.qty_sold === 0);
  assert.ok(soldItems.length >= 20, `Expected >= 20 sold items in 30d, got ${soldItems.length}`);
  assert.ok(unsoldItems.length >= 2, 'Expected at least 2 dead-stock/slow items');

  const csv = buildSalesCsv(monthReport, 'Bulan Ini');
  assert.ok(csv.startsWith('\uFEFFPeriode,Kode SKU,Nama Barang'));
  assert.ok(csv.includes('Tepung Terigu Segitiga 1kg'));
  assert.ok(csv.includes('segitiga, sgt, terigu'));
});

test('parseAndValidateUnits supports editing unit names, 3+ units, and rejects duplicates', () => {
  assert.ok(STORE_UNITS.includes('TUMPUK'));
  assert.ok(STORE_UNITS.includes('SLOP'));

  const ok = parseAndValidateUnits([
    { unit: 'pcs', conversion: '1', retail_price: '400', wholesale_min_qty: '', wholesale_price: '' },
    { unit: 'tumpuk', conversion: '25', retail_price: '9000', wholesale_min_qty: '', wholesale_price: '' },
    { unit: 'dus', conversion: '500', retail_price: '165000', wholesale_min_qty: '3', wholesale_price: '160000' },
  ]);
  assert.equal(ok.error, '');
  assert.equal(ok.baseUnit, 'PCS');
  assert.equal(ok.units.length, 3);
  assert.equal(ok.units[1].unit, 'TUMPUK');
  assert.equal(ok.units[2].wholesale_price, 160000);

  const dup = parseAndValidateUnits([
    { unit: 'pak', conversion: '1', retail_price: '5000' },
    { unit: 'PAK', conversion: '5', retail_price: '24000' },
  ]);
  assert.match(dup.error, /ganda/i);

  const tumpukQuick = parseQuickType('2 tumpuk mika');
  assert.equal(tumpukQuick.qty, 2);
  assert.equal(tumpukQuick.unitHint, 'TUMPUK');
});

test('computeFinancialSummary reconciles recordedRevenue === cash + qris + receivable and excludes WAITING_APPROVAL', () => {
  const refDate = new Date('2026-12-06T12:00:00+07:00');
  const syntheticOrders = [
    {
      id: 'o1',
      status: 'PAID',
      payment_method: 'CASH',
      grand_total: 100000,
      paid_total: 100000,
      total_hpp: 75000,
      ordered_at: '2026-12-06T09:00:00+07:00',
      items: [{ qty: 1, unit_hpp: 75000 }],
    },
    {
      id: 'o2',
      status: 'PAID',
      payment_method: 'QRIS',
      grand_total: 50000,
      paid_total: 50000,
      total_hpp: 35000,
      ordered_at: '2026-12-06T10:00:00+07:00',
      items: [{ qty: 1, unit_hpp: 35000 }],
    },
    {
      id: 'o3',
      status: 'UNPAID',
      payment_method: 'CASH',
      grand_total: 80000,
      paid_total: 30000, // DP tunai 30rb, piutang sisa 50rb
      total_hpp: 60000,
      ordered_at: '2026-12-06T11:00:00+07:00',
      items: [{ qty: 1, unit_hpp: 60000 }],
    },
    {
      id: 'o4',
      status: 'WAITING_APPROVAL',
      payment_method: 'QRIS',
      grand_total: 99000,
      paid_total: 0,
      total_hpp: 70000,
      ordered_at: '2026-12-06T11:30:00+07:00',
      items: [{ qty: 1, unit_hpp: 70000 }],
    },
    {
      id: 'o5',
      status: 'VOIDED',
      payment_method: 'CASH',
      grand_total: 25000,
      paid_total: 0,
      total_hpp: 15000,
      ordered_at: '2026-12-06T08:00:00+07:00',
      items: [{ qty: 1, unit_hpp: 15000 }],
    },
  ];
  const shifts = [
    {
      id: 's1',
      opened_at: '2026-12-06T07:00:00+07:00',
      movements: [
        { id: 'm1', type: 'CASH_OUT', amount: 15000, created_at: '2026-12-06T09:30:00+07:00' },
      ],
    },
    // Duplicate shift id / movement id must be deduped
    {
      id: 's1',
      opened_at: '2026-12-06T07:00:00+07:00',
      movements: [
        { id: 'm1', type: 'CASH_OUT', amount: 15000, created_at: '2026-12-06T09:30:00+07:00' },
      ],
    },
  ];

  const sum = computeFinancialSummary(syntheticOrders, shifts, 'today', refDate);
  assert.equal(sum.recordedOrderCount, 3);
  assert.equal(sum.recordedRevenue, 230000);
  assert.equal(sum.cash, 130000);
  assert.equal(sum.qris, 50000);
  assert.equal(sum.receivable, 50000);
  assert.equal(sum.mixTotal, sum.recordedRevenue);
  assert.equal(sum.cash + sum.qris + sum.receivable, sum.recordedRevenue);
  assert.equal(sum.recordedHpp, 170000);
  assert.equal(sum.grossProfit, 60000);
  assert.equal(sum.cashOutTotal, 15000);
  assert.equal(sum.netProfit, 45000);
  assert.equal(sum.waitingCount, 1);
  assert.equal(sum.waitingTotal, 99000);

  // Full 30d dummy dataset also reconciles to the exact rupiah
  const full30d = computeFinancialSummary(DUMMY_INITIAL_ORDERS, DUMMY_SHIFT_HISTORY, '30d');
  assert.equal(full30d.cash + full30d.qris + full30d.receivable, full30d.recordedRevenue);
  assert.equal(full30d.mixTotal, full30d.recordedRevenue);
});

test('filterOrdersByPeriod custom range, toLocalDateKey, productNearestExpiryDays, and buildShiftCashCsv work accurately', () => {
  const ref = new Date('2026-12-06T12:00:00+07:00');
  const todayKey = toLocalDateKey(ref);
  assert.equal(todayKey, '2026-12-06');

  const todayOnly = filterOrdersByPeriod(DUMMY_INITIAL_ORDERS, 'today');
  const monthAll = filterOrdersByPeriod(DUMMY_INITIAL_ORDERS, '30d');
  const paidToday = todayOnly.filter((o) => o.status === 'PAID');
  const paidMonth = monthAll.filter((o) => o.status === 'PAID');
  assert.ok(paidToday.length < paidMonth.length, 'Today paid count must be smaller than 30d paid count');

  // Custom single-day range matches today's orders
  const customToday = filterOrdersByPeriod(
    DUMMY_INITIAL_ORDERS,
    'custom',
    new Date(),
    { startDate: toLocalDateKey(new Date()), endDate: toLocalDateKey(new Date()) }
  );
  assert.equal(customToday.length, todayOnly.length);

  // Expiry helper highlights expired and near-expiry products while returning null for non-expiring
  const expiredSosis = DUMMY_PRODUCTS.find((p) => p.sku === 'SOSIS-SAPI');
  const noExpiryCup = DUMMY_PRODUCTS.find((p) => p.sku === 'CUP-120ML');
  assert.ok(productNearestExpiryDays(expiredSosis) < 0);
  assert.equal(productNearestExpiryDays(noExpiryCup), null);

  // Non-destructive toggle OFF hides expiry alerts even if batches remain stored
  const hiddenExpiry = { ...expiredSosis, track_expiry: false };
  assert.equal(productNearestExpiryDays(hiddenExpiry), null);

  // Shift CSV separates Tunai vs QRIS cleanly
  const shiftCsv = buildShiftCashCsv(DUMMY_SHIFT_HISTORY, DUMMY_INITIAL_ORDERS, 'Bulan Ini');
  assert.ok(shiftCsv.startsWith('\uFEFFPeriode,Tanggal Shift,PIC Laci'));
  assert.ok(shiftCsv.includes('Tunai Masuk Laci (Rp)'));
  assert.ok(shiftCsv.includes('QRIS Masuk Rekening BRI (Rp)'));
});

test('deductFromBatchesFefo computes per-batch HPP, skips expired batches, triggers price alert, and restores cleanly on Void', () => {
  const refDate = new Date('2026-12-06T10:00:00+07:00');
  const tepung = {
    id: 16,
    sku: 'TPG-SGT-1KG',
    base_unit: 'KG',
    stock: 46,
    cost_price: 11200,
    track_expiry: true,
    batches: [
      { code: 'TP-NEW', expiry_date: '2027-04-05', remaining_qty: 36, unit_cost: 12100 },
      { code: 'TP-OLD', expiry_date: '2026-12-31', remaining_qty: 10, unit_cost: 11200 },
    ],
  };

  // Deduct 12 KG -> 10 KG @ 11200 + 2 KG @ 12100 = 136200, triggers cost-change alert!
  const res = deductFromBatchesFefo(tepung, 12, refDate);
  assert.equal(res.totalHpp, 136200);
  assert.deepEqual(res.allocations, [
    { code: 'TP-OLD', qty: 10, unit_cost: 11200 },
    { code: 'TP-NEW', qty: 2, unit_cost: 12100 },
  ]);
  assert.deepEqual(res.depletedWithCostChange, { oldCost: 11200, newCost: 12100 });
  assert.equal(tepung.stock, 34);
  assert.equal(tepung.cost_price, 12100);

  // Void restores exact quantities back to original batches
  restoreToBatches(tepung, res.allocations, 12);
  assert.equal(tepung.stock, 46);
  assert.equal(tepung.batches.find((b) => b.code === 'TP-OLD').remaining_qty, 10);
  assert.equal(tepung.batches.find((b) => b.code === 'TP-NEW').remaining_qty, 36);

  // Expired batch must be skipped during FEFO deduction
  const sosis = {
    id: 7,
    stock: 6,
    cost_price: 44000,
    track_expiry: true,
    batches: [
      { code: 'SS-EXP', expiry_date: '2026-12-03', remaining_qty: 2, unit_cost: 44000 },
      { code: 'SS-OK', expiry_date: '2026-12-30', remaining_qty: 4, unit_cost: 45500 },
    ],
  };
  const sosisRes = deductFromBatchesFefo(sosis, 3, refDate);
  assert.deepEqual(sosisRes.allocations, [{ code: 'SS-OK', qty: 3, unit_cost: 45500 }]);
  assert.equal(sosisRes.totalHpp, 136500);
  assert.equal(sosis.batches.find((b) => b.code === 'SS-EXP').remaining_qty, 2);
  assert.equal(sosis.batches.find((b) => b.code === 'SS-OK').remaining_qty, 1);
});

test('writeOffs EXPIRED_DAMAGED reduce netProfit without distorting revenue, while RETURN_SUPPLIER has zero loss', () => {
  const refDate = new Date('2026-12-06T12:00:00+07:00');
  const orders = [
    {
      id: 'w1',
      status: 'PAID',
      payment_method: 'CASH',
      grand_total: 200000,
      paid_total: 200000,
      total_hpp: 140000,
      ordered_at: '2026-12-06T09:00:00+07:00',
      items: [],
    },
  ];
  const writeOffs = [
    {
      id: 'wo-1',
      type: 'EXPIRED_DAMAGED',
      loss_amount: 22000,
      created_at: '2026-12-06T10:00:00+07:00',
    },
    {
      id: 'wo-2',
      type: 'RETURN_SUPPLIER',
      loss_amount: 0,
      created_at: '2026-12-06T10:30:00+07:00',
    },
  ];

  const sum = computeFinancialSummary(orders, [], 'today', refDate, null, writeOffs);
  assert.equal(sum.recordedRevenue, 200000);
  assert.equal(sum.cash + sum.qris + sum.receivable, sum.recordedRevenue);
  assert.equal(sum.grossProfit, 60000);
  assert.equal(sum.writeOffLossTotal, 22000);
  assert.equal(sum.netProfit, 38000);
});

test('formatStockBreakdown, formatUnitPriceBreakdown, computeStockInConversion, and parseAndValidateBatches work accurately', () => {
  const mikaUnits = [
    { unit: 'BUNGKUS', conversion: 1, retail_price: 2500 },
    { unit: 'DOS', conversion: 135, retail_price: 324000 },
  ];
  assert.equal(formatStockBreakdown(626, mikaUnits, 'BUNGKUS'), '4 DOS + 86 BUNGKUS');
  assert.equal(formatStockBreakdown(270, mikaUnits, 'BUNGKUS'), '2 DOS');
  assert.equal(formatStockBreakdown(22, mikaUnits, 'BUNGKUS'), '22 BUNGKUS');

  assert.equal(
    formatUnitPriceBreakdown(mikaUnits[1], 'BUNGKUS'),
    'DOS (135) Rp 324.000 · Rp 2.400/BUNGKUS'
  );
  assert.equal(formatUnitPriceBreakdown(mikaUnits[0], 'BUNGKUS'), 'BUNGKUS Rp 2.500');

  assert.deepEqual(computeStockInConversion(2, 305000, 25), {
    baseQty: 50,
    unitCostPerBase: 12200,
  });

  const sorted = sortBatchesFefo([
    { code: 'B2', expiry_date: '2027-08-01' },
    { code: 'B1', expiry_date: '2027-01-15' },
  ]);
  assert.equal(sorted[0].code, 'B1');

  const batchOk = parseAndValidateBatches(
    [
      { expiry_date: '2027-06-01', remaining_qty: '25', unit_cost: '12100', notes: 'Gudang' },
      { expiry_date: '2027-01-10', remaining_qty: '10', unit_cost: '11200', notes: 'Rak depan' },
    ],
    11000
  );
  assert.equal(batchOk.error, '');
  assert.equal(batchOk.totalStock, 35);
  assert.equal(batchOk.batches[0].expiry_date, '2027-01-10');

  const batchErr = parseAndValidateBatches([{ expiry_date: '', remaining_qty: '5' }], 10000);
  assert.match(batchErr.error, /wajib diisi/i);

  const batchOptional = parseAndValidateBatches([{ expiry_date: '', remaining_qty: '5' }], 10000, false);
  assert.equal(batchOptional.error, '');
  assert.equal(batchOptional.totalStock, 5);
  assert.equal(batchOptional.batches[0].expiry_date, '');
  assert.equal(batchOptional.batches[0].code, 'B-TANPA-1');

  assert.equal(
    formatBatchAllocations(
      {
        batch_allocations: [
          { code: 'KP-2601', qty: 80, unit_cost: 1150 },
          { code: 'KP-2605', qty: 40, unit_cost: 1300 },
        ],
      },
      'PCS'
    ),
    '80 PCS KP-2601 (@Rp 1.150) + 40 PCS KP-2605 (@Rp 1.300)'
  );

  assert.equal(
    formatBatchAllocations(
      {
        batch_allocations: [
          { batch_code: 'KP-2601', qty_base: 80, unit_cost: 1150 },
          { batch_code: 'KP-2605', qty_base: 40, unit_cost: 1300 },
        ],
      },
      'PCS'
    ),
    '80 PCS KP-2601 (@Rp 1.150) + 40 PCS KP-2605 (@Rp 1.300)'
  );
});

test('Wise Laporan state: unified hero stats, chart bar toggle, top 5 preview, and piutang sub-tab jump', () => {
  const app = createPosApp();
  app.$nextTick = (fn) => fn();
  app.$refs = {};
  app.pushToast = () => {};
  app.products = structuredClone(DUMMY_PRODUCTS);
  app.customers = structuredClone(DUMMY_CUSTOMERS);
  app.orders = structuredClone(DUMMY_INITIAL_ORDERS);
  app.shiftHistory = structuredClone(DUMMY_SHIFT_HISTORY);
  app.writeOffs = [];

  assert.equal(app.reportSubTab, 'keuangan');
  assert.equal(app.showProfitBreakdown, false);
  assert.equal(app.selectedChartBar, null);

  const hero = app.reportHeroStats;
  assert.equal(hero.daysInPeriod, 30);
  assert.ok(hero.dailyAvg > 0);
  assert.match(hero.netMarginPct, /^-?\d+,\d$/);
  assert.ok(hero.avgBarRevenue > 0);
  assert.ok(hero.avgBarHeightPct >= 12 && hero.avgBarHeightPct <= 92);

  app.toggleChartBar(0);
  assert.equal(app.selectedChartBarIndex, 0);
  assert.ok(app.selectedChartBar !== null);
  app.toggleChartBar(0);
  assert.equal(app.selectedChartBar, null);

  app.toggleChartBar(1);
  app.selectReportPeriod('7d');
  assert.equal(app.selectedChartBarIndex, null);
  assert.equal(app.reportHeroStats.daysInPeriod, 7);

  app.selectReportPeriod('30d');
  const top5 = app.topProductsPreview;
  assert.equal(top5.length, 5);
  assert.equal(top5[0].sharePct, 100);
  assert.ok(top5.every((p) => p.sharePct >= 8 && p.sharePct <= 100));

  app.reportSubTab = 'produk';
  app.$nextTick = () => {};
  app.jumpToLaporanSection('laporan-piutang');
  assert.equal(app.activeTab, 'laporan');
  assert.equal(app.reportSubTab, 'keuangan');

  // Multi-month custom range (> 45 days) groups by calendar month instead of "Mg 1..5"
  app.reportPeriod = 'custom';
  app.reportStartDate = '2026-07-30';
  app.reportEndDate = '2026-12-06';
  const multiMonth = app.reportTrendData;
  assert.deepEqual(
    multiMonth.map((b) => b.label),
    ['Jul', 'Agu', 'Sep', 'Okt', 'Nov', 'Des']
  );
  assert.equal(multiMonth[0].revenue, 0);
  assert.equal(multiMonth[0].heightPct, 4);

  // Use actual latest order date so test stays deterministic on any calendar day
  const latestOrderIso = app.orders.reduce((max, o) => {
    const d = String(o.ordered_at || '').slice(0, 10);
    return d > max ? d : max;
  }, '');
  const endDt = new Date(`${latestOrderIso}T00:00:00`);
  const startDt = new Date(endDt);
  startDt.setMonth(startDt.getMonth() - 5);
  app.reportStartDate = `${startDt.getFullYear()}-${String(startDt.getMonth() + 1).padStart(2, '0')}-01`;
  app.reportEndDate = latestOrderIso;
  const rollingMultiMonth = app.reportTrendData;
  assert.ok(rollingMultiMonth.length >= 5 && rollingMultiMonth[rollingMultiMonth.length - 1].revenue > 0);

  // Full-year custom range caps cleanly at <= 6 grouped month bars
  app.reportStartDate = '2026-01-01';
  app.reportEndDate = '2026-12-31';
  const fullYear = app.reportTrendData;
  assert.equal(fullYear.length, 6);
  assert.deepEqual(
    fullYear.map((b) => b.label),
    ['Jan–Feb', 'Mar–Apr', 'Mei–Jun', 'Jul–Agu', 'Sep–Okt', 'Nov–Des']
  );
});

test('formatCompactItemCount and resolveSheetGestureOutcome handle minimalist counts and half/full/close gestures', () => {
  assert.equal(formatCompactItemCount([]), '0 item');
  assert.equal(formatCompactItemCount([{ qty: 1 }]), '1 item');
  assert.equal(formatCompactItemCount([{ qty: 2 }, { qty: 4.5 }]), '6.5 item');

  // From half sheet: swipe up -> expand, small wiggle -> stay half, swipe down -> close
  assert.equal(resolveSheetGestureOutcome({ isExpanded: false, deltaY: -60, velocityY: -0.2 }), 'expand');
  assert.equal(resolveSheetGestureOutcome({ isExpanded: false, deltaY: -20, velocityY: -0.6 }), 'expand');
  assert.equal(resolveSheetGestureOutcome({ isExpanded: false, deltaY: 20, velocityY: 0.1 }), 'half');
  assert.equal(resolveSheetGestureOutcome({ isExpanded: false, deltaY: 90, velocityY: 0.2 }), 'close');
  assert.equal(resolveSheetGestureOutcome({ isExpanded: false, deltaY: 30, velocityY: 0.7 }), 'close');

  // From full-screen sheet: small drag -> stay expanded, medium drag down -> half, deep/fast drag down -> close
  assert.equal(resolveSheetGestureOutcome({ isExpanded: true, deltaY: 20, velocityY: 0.1, viewportHeight: 760 }), 'expand');
  assert.equal(resolveSheetGestureOutcome({ isExpanded: true, deltaY: 80, velocityY: 0.2, viewportHeight: 760 }), 'half');
  assert.equal(resolveSheetGestureOutcome({ isExpanded: true, deltaY: 300, velocityY: 0.4, viewportHeight: 760 }), 'close');
  assert.equal(resolveSheetGestureOutcome({ isExpanded: true, deltaY: 60, velocityY: 1.3, viewportHeight: 760 }), 'close');
});

test('deductFromBatchesFefo supports preferredBatchCode for both expiring and non-expiring products', () => {
  const nonExpProd = {
    id: 501,
    track_expiry: false,
    cost_price: 5000,
    stock: 30,
    batches: [
      { code: 'OLD-501', expiry_date: '', remaining_qty: 10, unit_cost: 5000 },
      { code: 'IN-9001', expiry_date: '', remaining_qty: 20, unit_cost: 6200 },
    ],
  };
  // Cashier explicitly picks Stok Baru (IN-9001)
  const res = deductFromBatchesFefo(nonExpProd, 5, new Date('2026-12-06T12:00:00+07:00'), 'IN-9001');
  assert.equal(res.totalHpp, 31000);
  assert.equal(res.allocations[0].code, 'IN-9001');
  assert.equal(nonExpProd.batches[1].remaining_qty, 15);
  assert.equal(nonExpProd.batches[0].remaining_qty, 10);
  assert.equal(nonExpProd.stock, 25);
});

test('Stock-in DUS-to-PCS conversion & latest HPP/price override work for all products', () => {
  // Customer example: 1 DUS Aqua (40 gelas) = Rp 30.000 -> +40 PCS, HPP Rp 750/PCS
  const conv = computeStockInConversion(1, 30000, 40);
  assert.equal(conv.baseQty, 40);
  assert.equal(conv.unitCostPerBase, 750);

  const app = createPosApp();
  app.$nextTick = (fn) => fn();
  app.$refs = {};
  app.pushToast = () => {};
  const prod = structuredClone(DUMMY_PRODUCTS[0]); // Cup Puding 120ml (PCS normal = 400)
  prod.cost_price = 260;
  prod.stock = 100;
  app.products = [prod];
  app.role = 'OWNER';
  app.withSubmitLock = (fn) => fn();
  app.closeDialog = () => {};
  app.pushToast = () => {};
  app.saveState = () => {};

  // Stock-in with new HPP & optional new selling price overwrites latest cost_price & base retail_price
  app.stockInForm = {
    product_id: prod.id,
    unit_name: 'SLOP', // conversion 50
    qty: '2',
    unit_buy_price: '20000', // 20000 / 50 = HPP 400/PCS
    sell_price: '500',
    expiry_date: '',
    notes: '',
    error: '',
  };
  app.submitStockIn();
  assert.equal(prod.stock, 200);
  assert.equal(prod.cost_price, 400);
  assert.equal(prod.units.find((u) => u.unit === 'PCS').retail_price, 500);
  assert.equal(prod.units.find((u) => u.unit === 'SLOP').retail_price, 25000);
  assert.equal(prod.units.find((u) => u.unit === 'DUS').retail_price, 500000);

  // parseAndValidateUnits auto-computes empty retail_price for conversion > 1 from base unit
  const autoUnits = parseAndValidateUnits([
    { unit: 'PCS', conversion: '1', retail_price: '500', wholesale_min_qty: '', wholesale_price: '' },
    { unit: 'SLOP', conversion: '50', retail_price: '', wholesale_min_qty: '', wholesale_price: '' },
    { unit: 'DUS', conversion: '1000', retail_price: '', wholesale_min_qty: '', wholesale_price: '' },
  ]);
  assert.equal(autoUnits.error, '');
  assert.equal(autoUnits.units.find((u) => u.unit === 'SLOP').retail_price, 25000);
  assert.equal(autoUnits.units.find((u) => u.unit === 'DUS').retail_price, 500000);

  // Cart always uses latest retail price & latest HPP, and auto-applies customer custom pricing (e.g. SPPG)
  const item = {
    product_id: prod.id,
    unit: 'PCS',
    conversion: 1,
    qty: 1,
    unit_price: 400,
    unit_hpp: 260,
    price_reason: 'Normal',
  };
  app.cart = [item];
  app.recomputeCartItemPrice(item);
  assert.equal(item.unit_price, 500);
  assert.equal(item.unit_hpp, 400);

  // Customer-level SPPG custom pricing (markup % + per-product override) auto-updates cart on customer select
  const sppg = {
    id: 7,
    code: 'SPPG-DAPUR',
    name: 'SPPG Dapur Sehat',
    type: 'B2B',
    default_tier: 'CUSTOM',
    price_markup_pct: 10,
    custom_prices: { [`${prod.id}:SLOP`]: 28000 },
  };
  app.customers = [{ id: 1, name: 'Pembeli Umum', default_tier: 'RETAIL' }, sppg];
  app.onCustomerSelect(7);
  // PCS has no explicit override -> uses +10% markup (500 * 1.1 = 550)
  assert.equal(app.cart[0].unit_price, 550);
  assert.ok(app.cart[0].price_reason.includes('SPPG'));

  // SLOP has explicit per-product override -> uses Rp 28.000 directly
  const slopUnit = prod.units.find((u) => u.unit === 'SLOP');
  const slopMeta = resolveUnitPrice(slopUnit, 1, sppg, prod.id);
  assert.equal(slopMeta.price, 28000);
  assert.equal(slopMeta.reason, 'Khusus SPPG Dapur Sehat');

  // Switching back to Pembeli Umum restores normal price without touching catalog
  app.onCustomerSelect(1);
  assert.equal(app.cart[0].unit_price, 500);
  assert.equal(prod.units.find((u) => u.unit === 'PCS').retail_price, 500);

  // Full-page customer pricing editor exposes normal price, HPP, profit & below-HPP warning
  app.selectEditCustomer(7);
  assert.equal(app.customerPriceForm.pricing_mode, 'MARKUP');
  assert.equal(app.customerPriceForm.percent_value, '10');
  app.customerPriceForm.add_product_id = String(prod.id);
  app.customerPriceForm.add_unit = 'SLOP';
  app.customerPriceForm.add_price = '15000'; // HPP = 400*50 = 20000 -> below HPP!
  assert.equal(app.customerPriceReference.normalPrice, 25000);
  assert.equal(app.customerPriceReference.hppPrice, 20000);
  assert.equal(app.customerPriceReference.isBelowHpp, true);
  app.customerPriceForm.add_price = '28000';
  assert.equal(app.customerPriceReference.isBelowHpp, false);
  assert.equal(app.customerPriceReference.profit, 8000);
});

test('QRIS upload helpers reject NMID/MID-only input, decode via jsQR, and block dummy QR in API mode', () => {
  // 1. NMID & MID text detection explains why image/scan is needed
  assert.deepEqual(isLikelyMerchantIdOnly('ID1025447764503'), { matched: true, label: 'NMID' });
  assert.deepEqual(isLikelyMerchantIdOnly('42391944'), { matched: true, label: 'MID' });

  const nmidCheck = inspectStaticQrisInput('ID1025447764503');
  assert.equal(nmidCheck.valid, false);
  assert.match(nmidCheck.error, /NMID.*Upload Foto QRIS/i);

  const midCheck = inspectStaticQrisInput('42391944');
  assert.equal(midCheck.valid, false);
  assert.match(midCheck.error, /MID.*Upload Foto QRIS/i);

  const validCheck = inspectStaticQrisInput(DUMMY_STORE.staticQris);
  assert.equal(validCheck.valid, true);
  assert.equal(validCheck.meta.merchantName, 'TOKO SERAMBI BERKAH');
  assert.equal(validCheck.meta.nmid, 'ID1020000000001');

  // 2. decodeQrFromImageData bridges cleanly to globalThis.jsQR
  const prevJsQr = globalThis.jsQR;
  try {
    globalThis.jsQR = () => ({ data: DUMMY_STORE.staticQris });
    const decoded = decodeQrFromImageData({
      data: new Uint8ClampedArray(16),
      width: 2,
      height: 2,
    });
    assert.equal(decoded, DUMMY_STORE.staticQris);
  } finally {
    globalThis.jsQR = prevJsQr;
  }

  // 3. API mode guardrail: NO dummy QRIS fallback when customStaticQris is empty
  const app = createPosApp();
  app.$nextTick = (fn) => fn();
  app.$refs = {};
  app.pushToast = () => {};
  app.dataSource = 'api';
  app.customStaticQris = '';
  app.cart = [{ product_id: 1, unit: 'PCS', qty: 1, unit_price: 10000, unit_hpp: 7000 }];
  app.payMethod = 'QRIS';

  assert.equal(app.hasConfiguredQris, false);
  assert.equal(app.canShowDynamicQris, false);
  assert.equal(app.activeStaticQris, '');

  app.refreshDynamicQris();
  assert.equal(app.dynamicQrisPayload, '');
  assert.equal(app.qrisMeta.nmid, '');

  app.submitCheckout();
  assert.match(app.checkoutError, /belum didaftarkan/i);

  // 4. Once Owner configures a real QRIS payload in API mode, dynamic QRIS works cleanly
  app.customStaticQris = DUMMY_STORE.staticQris;
  app.$nextTick = (fn) => fn();
  assert.equal(app.hasConfiguredQris, true);
  assert.equal(app.canShowDynamicQris, true);
  app.refreshDynamicQris();
  assert.equal(validateQrisPayload(app.dynamicQrisPayload).valid, true);
  assert.equal(app.qrisMeta.amount, 10000);

  // 5. Demo mode remains usable with dummy static fallback
  const demoApp = createPosApp();
  demoApp.dataSource = 'demo';
  demoApp.customStaticQris = '';
  assert.equal(demoApp.canShowDynamicQris, true);
  assert.equal(demoApp.activeStaticQris, demoApp.store.staticQris);
});

test('buildEscPosReceiptBase64 formats test slip & order receipt in 32 and 48 columns', () => {
  const b64Test = buildEscPosReceiptBase64({
    store: { name: 'Toko Oren Berkah' },
    columns: 32,
    test: true,
  });
  const txtTest = Buffer.from(b64Test, 'base64').toString('ascii');
  assert.ok(txtTest.startsWith('\x1B@'));
  assert.match(txtTest, /TOKO OREN BERKAH/);
  assert.match(txtTest, /TES PRINT THERMAL \(32 KOLOM\)/);

  const b64Order = buildEscPosReceiptBase64({
    store: { name: 'Toko Oren Berkah', phone: '0812345' },
    order: {
      order_number: 'ORD-001',
      ordered_at: '2026-12-15T10:30:00+07:00',
      customer_name: 'SPPG Jogoroto',
      items: [{ name: 'Cup Puding', qty: 2, unit: 'SLOP', unit_price: 16500 }],
      grand_total: 33000,
      paid_total: 33000,
      cash_received: 33000,
      payment_method: 'CASH',
      status: 'PAID',
    },
    columns: 48,
  });
  const txtOrder = Buffer.from(b64Order, 'base64').toString('ascii');
  assert.match(txtOrder, /ORD-001/);
  assert.match(txtOrder, /Telp: 0812345/);
  assert.match(txtOrder, /Tgl/);
  assert.match(txtOrder, /Status/);
  assert.match(txtOrder, /LUNAS/);
  assert.match(txtOrder, /Cup Puding/);
  assert.match(txtOrder, /TOTAL/);
  assert.match(txtOrder, /33\.000/);
  assert.match(txtOrder, /Kembalian/);
  assert.match(txtOrder, /Rp 0/);
  assert.match(txtOrder, /Terima kasih sudah berbelanja\./);
});

test('parseDecimalInput handles Indonesian thousands/decimal separators safely', () => {
  assert.equal(parseDecimalInput('1000'), 1000);
  assert.equal(parseDecimalInput('1.000'), 1000);
  assert.equal(parseDecimalInput('1.250.000'), 1250000);
  assert.equal(parseDecimalInput('1,5'), 1.5);
  assert.equal(parseDecimalInput('1.250,5'), 1250.5);
  assert.equal(parseDecimalInput(''), NaN);
  assert.equal(parseDecimalInput('10,,5'), NaN);
  assert.equal(parseDecimalInput('10 pcs'), NaN);
});

test('caretPositionAfterFormat keeps caret after the right digit', () => {
  assert.equal(caretPositionAfterFormat('1.500', 0), 0);
  assert.equal(caretPositionAfterFormat('1.500', 1), 1);
  assert.equal(caretPositionAfterFormat('1.500', 2), 3);
  assert.equal(caretPositionAfterFormat('1.500', 4), 5);
  assert.equal(caretPositionAfterFormat('1.500', 99), 5);
});

test('computeMoneyInputState keeps inserted digits at any caret position', () => {
  assert.deepEqual(computeMoneyInputState('1110', 3, 'insertText'), { value: '1.110', caret: 4 });
  assert.deepEqual(computeMoneyInputState('5110', 1, 'insertText'), { value: '5.110', caret: 1 });
  assert.deepEqual(computeMoneyInputState('1105', 4, 'insertText'), { value: '1.105', caret: 5 });
  assert.deepEqual(computeMoneyInputState('12345', 1, 'insertText'), { value: '12.345', caret: 1 });
  // Backspace tepat setelah titik ribuan tetap menghapus digit kiri (bukan macet).
  assert.deepEqual(computeMoneyInputState('16500', 2, 'deleteContentBackward'), { value: '1.500', caret: 1 });
  assert.deepEqual(computeMoneyInputState('16500', 2, 'insertText'), { value: '16.500', caret: 2 });
});

test('filteredProducts shows only archived products when Diarsipkan filter is active', () => {
  const app = createPosApp();
  app.$nextTick = (fn) => fn();
  app.$refs = {};
  app.pushToast = () => {};
  app.products = [
    { id: 'aktif', name: 'Barang Aktif', sku: 'A', alias: '', rack: 'R1', is_active: true, stock: 5, min_stock: 1 },
    { id: 'arsip', name: 'Barang Arsip', sku: 'B', alias: '', rack: 'R1', is_active: false, stock: 5, min_stock: 1 },
  ];
  app.stockStatusFilter = 'ARCHIVED';
  assert.deepEqual(app.filteredProducts.map((p) => p.id), ['arsip']);
  app.stockStatusFilter = 'ALL';
  assert.deepEqual(app.filteredProducts.map((p) => p.id), ['aktif']);
});

test('formatRupiahValue returns empty for blank and clamps negatives', () => {
  assert.equal(formatRupiahValue(''), '');
  assert.equal(formatRupiahValue(null), '');
  assert.equal(formatRupiahValue(undefined), '');
  assert.equal(formatRupiahValue(-5000), '0');
  assert.equal(formatRupiahValue(16500), '16.500');
});

test('computeQuickCheckMargin multiplies base HPP by selected unit conversion', () => {
  const loss = computeQuickCheckMargin(22000, 1000, 24);
  assert.equal(loss.amount, -2000);
  assert.equal(loss.ready, true);
  assert.equal(loss.warning, true);

  const profit = computeQuickCheckMargin(30000, 1000, 24);
  assert.equal(profit.amount, 6000);
  assert.equal(profit.warning, false);

  assert.equal(computeQuickCheckMargin(0, 1000, 1).ready, false);
});

test('computeFinancialSummary keeps TRANSFER out of cash drawer', () => {
  const now = new Date().toISOString();
  const summary = computeFinancialSummary(
    [
      { status: 'PAID', payment_method: 'TRANSFER', grand_total: 10000, total_hpp: 6000, ordered_at: now },
      { status: 'PAID', payment_method: 'CASH', grand_total: 4000, total_hpp: 2000, ordered_at: now },
    ],
    [],
    'today',
    new Date(),
    null,
    []
  );
  assert.equal(summary.cash, 4000);
  assert.equal(summary.qris, 10000);
});

test('goToPayStep queues unaudited products before entering payment', () => {
  const app = createPosApp();
  app.$nextTick = (fn) => fn();
  app.$refs = {};
  app.pushToast = () => {};
  app.dataSource = 'api';
  app.role = 'OWNER';
  app.products = [
    {
      id: 'p1',
      name: 'Kopi Bubuk',
      is_audited: false,
      cost_price: 12000,
      base_unit: 'PCS',
      units: [{ unit: 'PCS', conversion: 1, retail_price: 15000 }],
      stock: 5,
    },
    {
      id: 'p2',
      name: 'Gula Aren',
      is_audited: false,
      cost_price: 8000,
      base_unit: 'PCS',
      units: [{ unit: 'PCS', conversion: 1, retail_price: 10000 }],
      stock: 3,
    },
  ];
  app.cart = [{ product_id: 'p1' }, { product_id: 'p2' }, { product_id: 'p1' }];
  app.$nextTick = () => {};
  app.openDialog = () => {};
  app.closeDialog = () => {};
  app.refreshDynamicQris = () => {};

  app.goToPayStep();
  assert.equal(app.txStep, 1);
  assert.equal(app.quickCheck.product_id, 'p1');
  assert.equal(app.quickCheck.queue_index, 1);
  assert.equal(app.quickCheck.queue_total, 2);
  assert.equal(app.quickCheck.queue_remaining, 1);
  assert.equal(app.quickCheck.cost_price, formatRupiahValue(12000));
  assert.equal(app.quickCheck.retail_price, formatRupiahValue(15000));
  assert.equal(app.quickCheckSubmitLabel, 'Simpan & Lanjut →');
  assert.match(app.quickCheckQueueLabel, /Barang 1 dari 2 · Sisa 1 barang lagi/);

  app.products = app.products.map((p) => (p.id === 'p1' ? { ...p, is_audited: true } : p));
  app.openPayQuickCheckNext();
  assert.equal(app.quickCheck.product_id, 'p2');
  assert.equal(app.quickCheck.queue_index, 2);
  assert.equal(app.quickCheck.queue_remaining, 0);
  assert.equal(app.quickCheckSubmitLabel, 'Simpan & Lanjut Bayar');

  app.products = app.products.map((p) => (p.id === 'p2' ? { ...p, is_audited: true } : p));
  app.openPayQuickCheckNext();
  assert.equal(app.txStep, 2);
  assert.equal(app.payMethod, 'CASH');
});

test('changeCartItemUnit merges duplicate product+unit rows and recomputes wholesale price', () => {
  const app = createPosApp();
  app.$nextTick = (fn) => fn();
  app.$refs = {};
  app.pushToast = () => {};
  const unitPcs = {
    unit: 'PCS',
    conversion: 1,
    retail_price: 15000,
    wholesale_min_qty: 5,
    wholesale_price: 12000,
  };
  const unitDus = {
    unit: 'DUS',
    conversion: 10,
    retail_price: 140000,
    wholesale_min_qty: null,
    wholesale_price: null,
  };
  app.products = [
    {
      id: 'p1',
      name: 'Kopi Bubuk',
      sku: 'KP-1',
      rack: 'R1',
      cost_price: 10000,
      units: [unitPcs, unitDus],
    },
  ];
  app.customers = [{ id: 1, name: 'Pembeli Umum', is_default: true }];
  app.selectedCustomerId = 1;
  app.cart = [
    {
      product_id: 'p1',
      name: 'Kopi Bubuk',
      unit: 'PCS',
      conversion: 1,
      qty: 3,
      unit_price: 15000,
      unit_hpp: 10000,
      units: [unitPcs, unitDus],
    },
    {
      product_id: 'p1',
      name: 'Kopi Bubuk',
      unit: 'DUS',
      conversion: 10,
      qty: 2,
      unit_price: 140000,
      unit_hpp: 100000,
      units: [unitPcs, unitDus],
    },
  ];

  app.changeCartItemUnit(1, unitPcs);

  assert.equal(app.cart.length, 1);
  assert.equal(app.cart[0].unit, 'PCS');
  assert.equal(app.cart[0].qty, 5);
  assert.equal(app.cart[0].unit_price, 12000);
  assert.match(app.cart[0].price_reason, /Grosir/);
});

test('logoutApiSession clears all sensitive API state', async () => {
  const app = createPosApp();
  app.$nextTick = (fn) => fn();
  app.$refs = {};
  app.pushToast = () => {};
  app.dataSource = 'api';
  app.apiAuthenticated = true;
  app.authForm.tenant_slug = '';
  app.products = [{ id: 1, name: 'Rahasia', cost_price: 12345 }];
  app.customers = [{ id: 2, name: 'SPPG' }];
  app.selectedCustomerId = 2;
  app.shift = { status: 'OPEN', expected_cash: 500000 };
  app.shiftHistory = [{ id: 9 }];
  app.lastClosedSummary = { expected_cash: 500000, variance: 0 };
  app.apiReportSummary = { net: 1 };
  app.cart = [{ product_id: 1, unit: 'PCS', qty: 1 }];
  app.editingOrderId = 42;
  app.activeOrderDetail = { id: 42, status: 'PENDING' };
  app.activeProductDetail = { id: 1 };
  app.orders = [{ id: 42 }];
  app._ordersEtag = '"orders-old"';
  app._productsEtag = '"products-old"';
  app._pendingIdemKey = 'idem-old';
  app.stopQrisCameraScan = () => {};
  app.closeMobileDrawer = () => {};
  app.pushToast = () => {};

  await app.logoutApiSession();

  assert.deepEqual(app.products, []);
  assert.deepEqual(app.customers, []);
  assert.equal(app.selectedCustomerId, 1);
  assert.equal(app.shift, null);
  assert.deepEqual(app.shiftHistory, []);
  assert.equal(app.lastClosedSummary, null);
  assert.equal(app.apiReportSummary, null);
  assert.deepEqual(app.cart, []);
  assert.equal(app.editingOrderId, null);
  assert.equal(app.activeOrderDetail, null);
  assert.equal(app.activeProductDetail, null);
  assert.deepEqual(app.orders, []);
  assert.equal(app._ordersEtag, '');
  assert.equal(app._productsEtag, '');
  assert.equal(app._pendingIdemKey, '');
});

test('buildEscPosBytes handles UNPAID receipts with remaining balance and trailing feed', () => {
  const bytes = buildEscPosBytes({
    store: { name: 'Toko Oren Berkah' },
    order: {
      order_number: 'ORD-UNPAID-1',
      customer_name: 'Warung Bu Siti',
      status: 'UNPAID',
      items: [{ name: 'Gula Pasir 1kg', qty: 3, unit: 'KG', unit_price: 17000 }],
      grand_total: 51000,
      paid_total: 20000,
    },
    columns: 32,
  });
  assert.ok(bytes instanceof Uint8Array);
  const text = Buffer.from(bytes).toString('latin1');
  assert.match(text, /ORD-UNPAID-1/);
  assert.match(text, /DP \/ BAYAR/);
  assert.match(text, /20\.000/);
  assert.match(text, /SISA TAGIHAN/);
  assert.match(text, /31\.000/);
  assert.ok(text.endsWith('\x1Bd\x04'));
});

test('buildRawBtUrl uses Android Intent URI on Android and rawbt scheme elsewhere', () => {
  const payload = 'SGVsbG8=';
  assert.equal(
    buildRawBtUrl(payload, { userAgent: 'Mozilla/5.0 (Linux; Android 13; Pixel 7) AppleWebKit/537.36' }),
    `intent:base64,${payload}#Intent;scheme=rawbt;package=ru.a402d.rawbtprinter;end;`
  );
  assert.equal(
    buildRawBtUrl(payload, { userAgent: 'Mozilla/5.0 (Windows NT 10.0; Win64; x64)' }),
    `rawbt:base64,${payload}`
  );
});

test('loadPrinterPrefs and savePrinterPrefs default to 58mm and persist across API mode', () => {
  const storeMap = new Map();
  const mockStorage = {
    getItem: (k) => (storeMap.has(k) ? storeMap.get(k) : null),
    setItem: (k, v) => storeMap.set(k, String(v)),
  };

  const defaults = loadPrinterPrefs(mockStorage, {
    hasWebBluetooth: false,
    hasWebSerial: false,
    isAndroid: false,
    isSecureContext: true,
  });
  assert.deepEqual(defaults, { mode: 'browser', paperMm: 58 });

  assert.equal(savePrinterPrefs(mockStorage, { mode: 'serial', paperMm: 80 }), true);
  assert.ok(storeMap.has(PRINTER_PREFS_KEY));

  const reloaded = loadPrinterPrefs(mockStorage, {
    hasWebBluetooth: true,
    hasWebSerial: true,
    isAndroid: false,
    isSecureContext: true,
  });
  assert.deepEqual(reloaded, { mode: 'serial', paperMm: 80 });

  // Also verify createPosApp persists printerMode & printerPaperMm in API mode via globalThis.localStorage
  const prevStorage = globalThis.localStorage;
  globalThis.localStorage = mockStorage;
  try {
    const app = createPosApp();
  app.$nextTick = (fn) => fn();
  app.$refs = {};
  app.pushToast = () => {};
    app.$nextTick = (fn) => fn();
    app.dataSource = 'api';
    app.saveState(); // must not wipe printer prefs
    app.setPrinterMode('bluetooth');
    app.setPrinterPaperMm(58);
    assert.deepEqual(loadPrinterPrefs(mockStorage), { mode: 'bluetooth', paperMm: 58 });
  } finally {
    globalThis.localStorage = prevStorage;
  }
});

test('connectBluetoothBlePrinter picks writable characteristic and chunks writes <= 20 bytes', async () => {
  const writes = [];
  const readOnlyChar = {
    uuid: '00002a00-0000-1000-8000-00805f9b34fb',
    properties: { read: true, write: false, writeWithoutResponse: false },
  };
  const printerChar = {
    uuid: '00002af1-0000-1000-8000-00805f9b34fb',
    properties: { writeWithoutResponse: true, write: true },
    writeValueWithoutResponse: async (chunk) => {
      writes.push(Buffer.from(chunk));
    },
  };
  const mockNav = {
    bluetooth: {
      requestDevice: async (opts) => {
        assert.equal(opts.acceptAllDevices, true);
        assert.ok(opts.optionalServices.includes('000018f0-0000-1000-8000-00805f9b34fb'));
        return {
          name: 'RPP02N',
          addEventListener: () => {},
          gatt: {
            connected: true,
            connect: async () => ({
              getPrimaryServices: async () => [
                {
                  uuid: '000018f0-0000-1000-8000-00805f9b34fb',
                  getCharacteristics: async () => [readOnlyChar, printerChar],
                },
              ],
            }),
            disconnect: () => {},
          },
        };
      },
    },
  };

  const handle = await connectBluetoothBlePrinter(mockNav);
  assert.equal(handle.type, 'ble');
  assert.equal(handle.name, 'RPP02N');

  const payload = buildEscPosBytes({ store: { name: 'Toko Oren Berkah' }, columns: 32, test: true });
  assert.ok(payload.length > BLE_CHUNK_SIZE);
  await handle.write(payload);

  assert.ok(writes.length > 1);
  for (const chunk of writes) {
    assert.ok(chunk.length > 0 && chunk.length <= BLE_CHUNK_SIZE);
  }
  assert.deepEqual(Buffer.concat(writes), Buffer.from(payload));
});

test('connectSerialPrinter requests SPP Bluetooth port, falls back on TypeError, writes and releases lock', async () => {
  const calls = [];
  const written = [];
  let lockReleased = false;
  const mockPort = {
    writable: null,
    getInfo: () => ({ bluetoothServiceClassId: SPP_SERVICE_UUID }),
    open: async ({ baudRate }) => {
      assert.equal(baudRate, 9600);
      mockPort.writable = {
        getWriter: () => ({
          write: async (chunk) => {
            written.push(Buffer.from(chunk));
          },
          releaseLock: () => {
            lockReleased = true;
          },
        }),
      };
    },
    close: async () => {},
  };

  const mockNav = {
    serial: {
      requestPort: async (opts) => {
        calls.push(opts);
        if (opts?.allowedBluetoothServiceClassIds) {
          assert.deepEqual(opts.allowedBluetoothServiceClassIds, [SPP_SERVICE_UUID]);
          const err = new TypeError('allowedBluetoothServiceClassIds unsupported');
          err.name = 'TypeError';
          throw err;
        }
        return mockPort;
      },
    },
  };

  const handle = await connectSerialPrinter(mockNav);
  assert.equal(calls.length, 2);
  assert.equal(handle.type, 'serial');
  assert.equal(handle.name, 'Printer Bluetooth (SPP)');

  const payload = buildEscPosBytes({ store: { name: 'Toko Oren Berkah' }, columns: 32, test: true });
  await handle.write(payload);
  assert.equal(lockReleased, true);
  assert.deepEqual(Buffer.concat(written), Buffer.from(payload));
});

test('compiled app.css @media print scopes hiding inside div[x-data] and keeps .print-only visible', () => {
  const cssPath = path.resolve(process.cwd(), 'web/static/css/app.css');
  const css = fs.readFileSync(cssPath, 'utf8');
  assert.ok(!css.includes('body>:not(.print-only)'), 'must not hide body > div[x-data]');
  assert.ok(css.includes('body>div[x-data]>:not(.print-only)'), 'must hide siblings inside x-data wrapper');
  assert.ok(css.includes('.print-only.print-80mm'), 'must include 80mm print width rule');
});

test('buildEscPosBytes prints DISKON before TOTAL only when discount_total > 0', () => {
  const baseOrder = {
    order_number: 'ORD-DISCOUNT-1',
    items: [{ name: 'Kopi Bubuk', qty: 1, unit: 'PCS', unit_price: 50000 }],
    grand_total: 45000,
  };

  const withDiscount = Buffer.from(
    buildEscPosBytes({
      store: { name: 'Toko Oren Berkah' },
      order: { ...baseOrder, discount_total: 5000 },
      columns: 32,
    })
  ).toString('latin1');
  const discountPos = withDiscount.indexOf('Diskon');
  const totalPos = withDiscount.indexOf('TOTAL');
  assert.ok(discountPos >= 0, 'must print Diskon line');
  assert.ok(discountPos < totalPos, 'Diskon must appear before TOTAL');
  assert.match(withDiscount, /5\.000/);

  const withoutDiscount = Buffer.from(
    buildEscPosBytes({
      store: { name: 'Toko Oren Berkah' },
      order: baseOrder,
      columns: 32,
    })
  ).toString('latin1');
  assert.ok(!withoutDiscount.includes('Diskon'), 'must not print Diskon when discount is zero');
});

test('API post-transaction sync updates local state directly and avoids redundant full resyncs', async () => {
  const prevFetch = globalThis.fetch;
  const calledUrls = [];
  const makeJsonRes = (data) => ({
    ok: true,
    status: 200,
    headers: new Headers({ 'content-type': 'application/json' }),
    json: async () => data,
  });

  const shiftStub = {
    id: 'sh-1',
    status: 'OPEN',
    pic_name: 'Kasir',
    opening_cash: 100000,
    cash_in_sales: 0,
    qris_in_sales: 0,
    cash_out_total: 0,
    expected_cash: 100000,
    opened_at: '2026-12-20T08:00:00Z',
    movements: [],
  };

  let nextOrderResponse = null;
  globalThis.fetch = async (url) => {
    const u = String(url);
    calledUrls.push(u);
    if (u === '/api/v1/shifts') {
      return makeJsonRes({ active_shift: shiftStub, history: [] });
    }
    if (u === '/api/v1/orders' || /\/api\/v1\/orders\/.+\/(approve|installments|void|confirm)$/.test(u)) {
      return makeJsonRes({ order: nextOrderResponse, replayed: false });
    }
    throw new Error(`Unexpected redundant API call: ${u}`);
  };

  try {
    const app = createPosApp();
  app.$nextTick = (fn) => fn();
  app.$refs = {};
  app.pushToast = () => {};
    app.dataSource = 'api';
    app.apiAuthenticated = true;
    app.role = 'OWNER';
    app.activeTab = 'kasir';
    app.withSubmitLock = async (fn) => fn();
    app.closeTxDialog = () => {};
    app.clearCart = () => {
      app.cart = [];
    };
    app.openDialog = () => {};
    app.closeDialog = () => {};
    app.pushToast = () => {};
    app.saveState = () => {};
    app.products = [
      {
        id: 'p-1',
        sku: 'SKU-1',
        name: 'Cup Puding',
        base_unit: 'PCS',
        stock: 50,
        cost_price: 500,
        is_audited: true,
        units: [{ unit: 'PCS', conversion: 1, retail_price: 1000 }],
        batches: [
          { code: 'B-OLD', remaining_qty: 20, unit_cost: 500, expiry_date: '2026-12-30' },
          { code: 'B-NEW', remaining_qty: 30, unit_cost: 600, expiry_date: '2027-02-01' },
        ],
      },
    ];
    app.customers = [{ id: 'c-1', name: 'Warung Maju', phone_wa: '081234567890', default_tier: 'RETAIL' }];
    app.selectedCustomerId = 'c-1';
    app.shift = structuredClone(shiftStub);

    // 1. submitCheckout (CASH PAID) updates order, batch stock, and shift immediately; hits only POST /orders + GET /shifts
    calledUrls.length = 0;
    app.cart = [{ product_id: 'p-1', name: 'Cup Puding', unit: 'PCS', conversion: 1, qty: 25, unit_price: 1000, unit_hpp: 500 }];
    app.payMethod = 'CASH';
    app.cashReceivedInput = '25000';
    nextOrderResponse = {
      id: 'ord-1',
      order_number: 'ORD-001',
      customer_id: 'c-1',
      customer_name: 'Warung Maju',
      status: 'PAID',
      payment_method: 'CASH',
      grand_total: 25000,
      paid_total: 25000,
      items: [
        {
          product_id: 'p-1',
          unit: 'PCS',
          conversion: 1,
          qty: 25,
          unit_price: 1000,
          line_total: 25000,
          batch_allocations: [
            { batch_code: 'B-OLD', qty_base: 20, unit_cost: 500 },
            { batch_code: 'B-NEW', qty_base: 5, unit_cost: 600 },
          ],
        },
      ],
    };
    await app.submitCheckout();
    await new Promise((r) => setImmediate(r));
    assert.deepEqual(calledUrls, ['/api/v1/orders', '/api/v1/shifts']);
    assert.equal(app.products[0].stock, 25);
    assert.equal(app.products[0].batches.find((b) => b.code === 'B-OLD').remaining_qty, 0);
    assert.equal(app.products[0].batches.find((b) => b.code === 'B-NEW').remaining_qty, 25);
    assert.equal(app.orders[0].id, 'ord-1');

    // 2. submitVoid restores API batch_allocations ({ batch_code, qty_base }) and only calls POST /void + GET /shifts
    calledUrls.length = 0;
    app.voidTargetOrder = structuredClone(app.orders[0]);
    app.voidReason = 'Salah input jumlah barang oleh kasir';
    nextOrderResponse = { ...app.voidTargetOrder, status: 'VOIDED' };
    await app.submitVoid();
    await new Promise((r) => setImmediate(r));
    assert.deepEqual(calledUrls, ['/api/v1/orders/ord-1/void', '/api/v1/shifts']);
    assert.equal(app.products[0].stock, 50);
    assert.equal(app.products[0].batches.find((b) => b.code === 'B-OLD').remaining_qty, 20);
    assert.equal(app.products[0].batches.find((b) => b.code === 'B-NEW').remaining_qty, 30);

    // 3. approveOrder updates shift locally and hits only POST /approve + GET /shifts
    calledUrls.length = 0;
    const waitingOrder = {
      id: 'ord-2',
      order_number: 'ORD-002',
      status: 'WAITING_APPROVAL',
      payment_method: 'CASH',
      grand_total: 15000,
      paid_total: 0,
      items: [],
    };
    app.orders = [waitingOrder];
    nextOrderResponse = { ...waitingOrder, status: 'PAID', paid_total: 15000 };
    await app.approveOrder(waitingOrder);
    await new Promise((r) => setImmediate(r));
    assert.deepEqual(calledUrls, ['/api/v1/orders/ord-2/approve', '/api/v1/shifts']);
    assert.equal(app.orders[0].status, 'PAID');

    // 4. submitInstallment off laporan tab hits only POST /installments + GET /shifts (skips reports/summary)
    calledUrls.length = 0;
    const unpaidOrder = {
      id: 'ord-3',
      order_number: 'ORD-003',
      status: 'UNPAID',
      payment_method: 'CASH',
      grand_total: 20000,
      paid_total: 5000,
      items: [],
    };
    app.orders = [unpaidOrder];
    app.installmentTargetOrder = unpaidOrder;
    app.installmentAmount = '15000';
    app.installmentMethod = 'CASH';
    nextOrderResponse = { ...unpaidOrder, status: 'PAID', paid_total: 20000 };
    await app.submitInstallment();
    await new Promise((r) => setImmediate(r));
    assert.deepEqual(calledUrls, ['/api/v1/orders/ord-3/installments', '/api/v1/shifts']);
    assert.equal(app.orders[0].status, 'PAID');
    assert.equal(app.orders[0].paid_total, 20000);
  } finally {
    globalThis.fetch = prevFetch;
  }
});

test('Bab 5.1 permissions presets: OWNER, STORE_HEAD, CASHIER, FLOOR_STAFF, and STAFF = CASHIER ∪ FLOOR_STAFF', () => {
  // STAFF is strictly the union of CASHIER and FLOOR_STAFF
  for (const key of Object.keys(ROLE_PERMISSIONS.OWNER)) {
    assert.equal(
      ROLE_PERMISSIONS.STAFF[key],
      Boolean(ROLE_PERMISSIONS.CASHIER[key] || ROLE_PERMISSIONS.FLOOR_STAFF[key]),
      `STAFF.${key} must equal CASHIER.${key} || FLOOR_STAFF.${key}`
    );
  }

  // Spot-check critical matrix rules
  assert.equal(ROLE_PERMISSIONS.OWNER.can_view_cost_and_profit, true);
  assert.equal(ROLE_PERMISSIONS.OWNER.can_manage_settings, true);
  assert.equal(ROLE_PERMISSIONS.STORE_HEAD.can_manage_purchases, true);
  assert.equal(ROLE_PERMISSIONS.STORE_HEAD.can_approve_opname, true);
  assert.equal(ROLE_PERMISSIONS.STORE_HEAD.can_view_cost_and_profit, false);
  assert.equal(ROLE_PERMISSIONS.STORE_HEAD.can_manage_settings, false);
  assert.equal(ROLE_PERMISSIONS.CASHIER.can_open_close_shift, true);
  assert.equal(ROLE_PERMISSIONS.CASHIER.can_submit_blind_opname, false);
  assert.equal(ROLE_PERMISSIONS.FLOOR_STAFF.can_create_queue, true);
  assert.equal(ROLE_PERMISSIONS.FLOOR_STAFF.can_submit_blind_opname, true);
  assert.equal(ROLE_PERMISSIONS.FLOOR_STAFF.can_collect_payment, false);
  assert.equal(ROLE_PERMISSIONS.FLOOR_STAFF.can_open_close_shift, false);
  assert.equal(ROLE_PERMISSIONS.STAFF.can_open_close_shift, true);
  assert.equal(ROLE_PERMISSIONS.STAFF.can_submit_blind_opname, true);
  assert.equal(ROLE_PERMISSIONS.STAFF.can_manage_purchases, false);

  // Per-user overrides allow enabling optional STORE_HEAD flags cleanly
  const promotedHead = resolveRolePermissions('STORE_HEAD', { can_view_cost_and_profit: true });
  assert.equal(promotedHead.can_view_cost_and_profit, true);
  assert.equal(promotedHead.can_manage_settings, false);

  // createPosApp().can() and validateRoleTab() follow role permissions dynamically
  const app = createPosApp();
  app.$nextTick = (fn) => fn();
  app.$refs = {};
  app.pushToast = () => {};
  app.role = 'OWNER';
  assert.equal(app.can('can_manage_purchases'), true);
  app.activeTab = 'kulakan';
  app.validateRoleTab();
  assert.equal(app.activeTab, 'kulakan');

  app.role = 'STORE_HEAD';
  app.activeTab = 'supplier';
  app.validateRoleTab();
  assert.equal(app.activeTab, 'supplier');
  app.activeTab = 'laporan';
  app.validateRoleTab();
  assert.equal(app.activeTab, 'beranda');

  app.role = 'FLOOR_STAFF';
  app.activeTab = 'laci';
  app.validateRoleTab();
  assert.equal(app.activeTab, 'beranda');
  app.activeTab = 'opname';
  app.validateRoleTab();
  assert.equal(app.activeTab, 'opname');

  app.role = 'STAFF';
  app.activeTab = 'laci';
  app.validateRoleTab();
  assert.equal(app.activeTab, 'laci');
  app.activeTab = 'menu';
  app.validateRoleTab();
  assert.equal(app.activeTab, 'menu');

  // Header metadata line formatter
  assert.equal(app.formatProductMetaLine('BRG-01', 'RAK A1', 'Sisa 12 PCS'), 'BRG-01 · RAK A1 · Sisa 12 PCS');
  assert.equal(app.formatProductMetaLine('', 'RAK B2', 'Sisa 4 PAK'), 'RAK B2 · Sisa 4 PAK');
});

test('Hybrid Navigation Opsi C, Menu hub, new tab shells, and Bab 3 visual rules are wired cleanly', () => {
  const htmlPath = path.resolve(process.cwd(), 'web/prototype.html');
  const html = fs.readFileSync(htmlPath, 'utf8');

  // Desktop Sidebar has 3 Opsi C sections and uses can(...) instead of hardcoded role === 'OWNER'
  const desktopNavMatch = html.match(/<nav aria-label="Navigasi Desktop"[\s\S]*?<\/nav>/);
  assert.ok(desktopNavMatch, 'Desktop sidebar nav must exist');
  const desktopNav = desktopNavMatch[0];
  assert.ok(desktopNav.includes('Kasir &amp; Harian'));
  assert.ok(desktopNav.includes('Gudang &amp; Kulakan'));
  assert.ok(desktopNav.includes('Master &amp; Bisnis'));
  assert.ok(!desktopNav.includes("role === 'OWNER'"), 'Desktop sidebar must use can(...) instead of role === OWNER');
  assert.ok(desktopNav.includes("can('can_manage_purchases')"));
  assert.ok(desktopNav.includes("can('can_view_cost_and_profit')"));
  assert.ok(desktopNav.includes("can('can_edit_prices')"));
  assert.ok(desktopNav.includes("can('can_open_close_shift')"));
  assert.ok(desktopNav.includes("activeTab = 'kulakan'"));
  assert.ok(desktopNav.includes("activeTab = 'opname'"));
  assert.ok(desktopNav.includes("activeTab = 'retur'"));
  assert.ok(desktopNav.includes("activeTab = 'supplier'"));

  // Mobile Bottom Navbar has 4 clean slots (no redundant Menu tab); secondary nav lives in #mobileDrawer
  const mobileNavMatch = html.match(/<nav aria-label="Navigasi Bawah"[\s\S]*?<\/nav>/);
  assert.ok(mobileNavMatch, 'Mobile bottom nav must exist');
  const mobileNav = mobileNavMatch[0];
  assert.ok(mobileNav.includes('grid-cols-4'));
  assert.ok(!mobileNav.includes("role === 'OWNER'"), 'Mobile bottom nav must use can(...) instead of role === OWNER');
  for (const label of ['Beranda', 'Transaksi', 'Laci Kas', 'Barang']) {
    assert.ok(mobileNav.includes(`>${label}<`), `Mobile bottom nav missing slot: ${label}`);
  }
  assert.ok(!mobileNav.includes('>Menu<'), 'Redundant Menu tab should be removed from mobile bottom nav');

  // Secondary menu lives in #mobileDrawer and new tab shells exist
  assert.ok(!html.includes(`x-if="activeTab === 'menu'"`), 'Separate menu tab should be deleted');
  const drawerMatch = html.match(/<dialog id="mobileDrawer"[\s\S]*?<\/dialog>/);
  assert.ok(drawerMatch, '#mobileDrawer must exist');
  assert.ok(drawerMatch[0].includes("activeTab = 'kulakan'"));
  assert.ok(drawerMatch[0].includes("activeTab = 'supplier'"));
  assert.ok(drawerMatch[0].includes('logoutApiSession()'));
  assert.ok(html.includes(`activeTab === 'kulakan'`));
  assert.ok(html.includes(`activeTab === 'opname'`));
  assert.ok(html.includes(`activeTab === 'retur'`));
  assert.ok(html.includes(`activeTab === 'supplier'`));

  // Bab 3.1 header hierarchy on addProductDialog, editProductDialog, and quickCheckDialog
  assert.ok(html.includes('>TAMBAH BARANG</p>'));
  assert.ok(html.includes('>CEK CEPAT</p>'));
  assert.ok(html.includes('editProductSubtitle()'));
  assert.ok(html.includes('formatProductMetaLine(quickCheck.sku, quickCheck.rack'));

  // Bab 3.2 CSS tokens & dialog input contrast rules
  const cssSrcPath = path.resolve(process.cwd(), 'web/src/input.css');
  const cssSrc = fs.readFileSync(cssSrcPath, 'utf8');
  assert.ok(cssSrc.includes('background-color: var(--canvas-bg);'));
  assert.ok(cssSrc.includes('border: 1px solid var(--border-strong);'));
  assert.ok(cssSrc.includes('border-color: var(--wise-forest);'));
  assert.ok(cssSrc.includes('border-color: var(--wise-lime);'));
  assert.ok(cssSrc.includes('--canvas-bg: #0F172A;'));
});

function createMockNavBrowser({ pathname = '/pos', search = '?mode=api', hash = '', innerWidth = 390 } = {}) {
  const location = { pathname, search, hash, protocol: 'https:' };
  const entries = [{ state: null, url: `${pathname}${search}${hash}` }];
  let index = 0;
  const listeners = [];

  const currentUrl = () => `${location.pathname}${location.search}${location.hash}`;
  const applyUrl = (url) => {
    const raw = String(url || '');
    const hashIdx = raw.indexOf('#');
    const pathAndSearch = hashIdx >= 0 ? raw.slice(0, hashIdx) : raw;
    const hashPart = hashIdx >= 0 ? raw.slice(hashIdx) : '';
    const queryIdx = pathAndSearch.indexOf('?');
    location.pathname = queryIdx >= 0 ? pathAndSearch.slice(0, queryIdx) : pathAndSearch;
    location.search = queryIdx >= 0 ? pathAndSearch.slice(queryIdx) : '';
    location.hash = hashPart;
  };
  const dispatchPopState = (state) => {
    for (const fn of [...listeners]) fn({ state });
  };
  const history = {
    get state() {
      return entries[index] ? entries[index].state : null;
    },
    get length() {
      return entries.length;
    },
    backCalls: 0,
    pushState(state, _title, url) {
      entries.splice(index + 1);
      if (url) applyUrl(url);
      entries.push({ state, url: currentUrl() });
      index = entries.length - 1;
    },
    replaceState(state, _title, url) {
      if (url) applyUrl(url);
      entries[index] = { state, url: currentUrl() };
    },
    back() {
      history.backCalls += 1;
      if (index <= 0) return;
      index -= 1;
      const entry = entries[index];
      applyUrl(entry.url);
      queueMicrotask(() => dispatchPopState(entry.state));
    },
  };
  const win = {
    location,
    history,
    innerWidth,
    addEventListener(type, fn) {
      if (type === 'popstate') listeners.push(fn);
    },
  };
  return {
    window: win,
    history,
    location,
    flush: () => new Promise((resolve) => setTimeout(resolve, 0)),
  };
}

function createMockDialog() {
  const listeners = new Map();
  return {
    open: false,
    classList: { contains: () => false },
    dataset: {},
    showModal() {
      this.open = true;
    },
    close() {
      if (!this.open) return;
      this.open = false;
      for (const fn of listeners.get('close') || []) fn({ target: this });
    },
    addEventListener(type, fn) {
      const list = listeners.get(type) || [];
      list.push(fn);
      listeners.set(type, list);
    },
  };
}

function setupMockNavApp({ hash = '', innerWidth = 390, role = 'OWNER' } = {}) {
  const previousWindow = globalThis.window;
  const app = createPosApp();
  app.role = role;
  app.$nextTick = (fn) => fn();
  app.$refs = {};
  const browser = createMockNavBrowser({ hash, innerWidth });
  globalThis.window = browser.window;
  app._initBrowserHistory();
  browser.window.addEventListener('popstate', (e) => app._handleNavPopState(e));
  const cleanup = () => {
    if (previousWindow === undefined) delete globalThis.window;
    else globalThis.window = previousWindow;
  };
  return { app, browser, cleanup };
}

test('Stok opname: payload blind count hanya qty fisik + alasan dan menerima qty 0', () => {
  const items = [
    { id: 'i-1', product_name: 'Minyak 1L' },
    { id: 'i-2', product_name: 'Gula 1kg' },
  ];

  const zero = buildOpnameCountPayload(items, { 'i-1': { counted_qty: '0', reason: 'kosong' } });
  assert.equal(zero.error, '');
  assert.deepEqual(zero.items, [{ item_id: 'i-1', counted_qty: 0, reason: 'kosong' }]);
  assert.ok(!('system_qty' in zero.items[0]));
  assert.ok(!('delta' in zero.items[0]));
  assert.ok(!('unit_cost' in zero.items[0]));

  const partial = buildOpnameCountPayload(items, { 'i-1': { counted_qty: '2,5' } }, { requireAll: true });
  assert.equal(partial.items.length, 0);
  assert.match(partial.error, /belum diisi/);

  const all = buildOpnameCountPayload(
    items,
    { 'i-1': { counted_qty: '2,5' }, 'i-2': { counted_qty: '7' } },
    { requireAll: true }
  );
  assert.equal(all.error, '');
  assert.deepEqual(all.items.map((row) => row.counted_qty), [2.5, 7]);

  const invalid = buildOpnameCountPayload(items, { 'i-1': { counted_qty: 'dua' } });
  assert.equal(invalid.items.length, 0);
  assert.match(invalid.error, /tidak valid/);

  const empty = buildOpnameCountPayload(items, {});
  assert.equal(empty.items.length, 0);
  assert.match(empty.error, /minimal satu/);

  const draft = buildOpnameCountDraft([
    { id: 'i-1', counted_qty: 0, reason: 'susut' },
    { id: 'i-2', counted_qty: null, reason: '' },
  ]);
  assert.deepEqual(draft, {
    'i-1': { counted_qty: '0', reason: 'susut' },
    'i-2': { counted_qty: '', reason: '' },
  });
});

test('Stok opname: agenda API dan aksi blind count memakai endpoint Phase 2A', async () => {
  const calls = [];
  const putBodies = [];
  const makeJsonRes = (data) => ({
    ok: true,
    status: 200,
    headers: new Headers({ 'content-type': 'application/json' }),
    json: async () => data,
  });
  const location = {
    id: 'loc-1',
    area_id: 'ar-1',
    area_name: 'Gudang',
    code: 'RAK-A1',
    name: 'Rak A1',
    sku_count: 2,
    last_opname_at: null,
    days_since_opname: null,
    active_session_id: '',
  };
  const sessionDraft = {
    id: 'ses-1',
    location_id: 'loc-1',
    location_name: 'Rak A1',
    area_name: 'Gudang',
    location_code: 'RAK-A1',
    status: 'DRAFT',
    items: [
      { id: 'it-1', product_name: 'Minyak', base_unit: 'PCS', layer_label: 'Lapis A', counted_qty: null, reason: '' },
      { id: 'it-2', product_name: 'Gula', base_unit: 'PCS', layer_label: 'Lapis B', counted_qty: null, reason: '' },
    ],
    progress: { counted: 0, total: 2 },
  };
  globalThis.fetch = async (url, opts = {}) => {
    const u = String(url);
    const method = String(opts.method || 'GET').toUpperCase();
    calls.push(`${method} ${u}`);
    if (u === '/api/v1/locations' && method === 'GET') {
      return makeJsonRes({ areas: [{ id: 'ar-1', name: 'Gudang', locations: [location] }] });
    }
    if (u === '/api/v1/opname/sessions?limit=100' && method === 'GET') {
      return makeJsonRes({ sessions: [] });
    }
    if (u === '/api/v1/opname/sessions' && method === 'POST') {
      return makeJsonRes({ session: sessionDraft });
    }
    if (u === '/api/v1/opname/sessions/ses-1/counts' && method === 'PUT') {
      const body = JSON.parse(opts.body);
      putBodies.push(body);
      const items = sessionDraft.items.map((it) => {
        const row = body.items.find((entry) => entry.item_id === it.id);
        return row ? { ...it, counted_qty: row.counted_qty, reason: row.reason } : it;
      });
      const counted = items.filter((it) => it.counted_qty !== null).length;
      return makeJsonRes({ session: { ...sessionDraft, items, progress: { counted, total: 2 } } });
    }
    if (u === '/api/v1/opname/sessions/ses-1/submit' && method === 'POST') {
      return makeJsonRes({ session: { ...sessionDraft, status: 'MENUNGGU_REVIEW' } });
    }
    throw new Error(`Unexpected API call: ${method} ${u}`);
  };

  try {
    const app = createPosApp();
    app.$nextTick = (fn) => fn();
    app.$refs = {};
    app.pushToast = () => {};
    app.dataSource = 'api';
    app.apiAuthenticated = true;
    app.role = 'STAFF';

    await app.loadOpnameAgenda();
    assert.equal(app.opnameLoaded, true);
    assert.equal(app.opnameAreas.length, 1);
    assert.equal(app.opnameAreas[0].locations[0].sku_count, 2);
    assert.equal(calls[0], 'GET /api/v1/locations');

    await app.startOpname(location);
    assert.equal(app.opnameSessionOpen, true);
    assert.equal(app.opnameSession.id, 'ses-1');
    assert.deepEqual(Object.keys(app.opnameCounts), ['it-1', 'it-2']);

    app.opnameCounts['it-1'].counted_qty = '4';
    app.opnameCounts['it-1'].reason = 'susut';
    await app.saveOpnameDraft();
    assert.deepEqual(putBodies[0], {
      items: [{ item_id: 'it-1', counted_qty: 4, reason: 'susut' }],
    });

    app.opnameCounts['it-1'].counted_qty = '4';
    app.opnameCounts['it-2'].counted_qty = '2';
    await app.submitOpnameForReview();
    assert.equal(app.opnameSessionStatus, 'MENUNGGU_REVIEW');
    assert.deepEqual(putBodies[1], {
      items: [
        { item_id: 'it-1', counted_qty: 4, reason: 'susut' },
        { item_id: 'it-2', counted_qty: 2, reason: '' },
      ],
    });
    assert.ok(calls.includes('POST /api/v1/opname/sessions/ses-1/submit'));

    await new Promise((resolve) => setTimeout(resolve, 0));
  } finally {
    delete globalThis.fetch;
  }
});

test('Stok opname UI: dialog lewat helper terpusat, blind count tersembunyi, dan nominal ter-mask', () => {
  const html = fs.readFileSync(path.resolve(process.cwd(), 'web/prototype.html'), 'utf8');

  assert.ok(html.includes('x-ref="opnameLocationDialog"'));
  assert.ok(html.includes('x-ref="opnameApproveDialog"'));
  const appSrc = fs.readFileSync(path.resolve(process.cwd(), 'web/static/js/app.js'), 'utf8');
  assert.ok(appSrc.includes(`openDialog('opnameApproveDialog')`));
  assert.ok(appSrc.includes(`closeDialog('opnameLocationDialog')`));
  assert.ok(appSrc.includes(`closeDialog('opnameApproveDialog')`));
  assert.ok(appSrc.includes(`return 'opnameSession'`));
  assert.ok(appSrc.includes(`layer.id === 'opnameSession'`));

  const opnameSection = html.match(/<section aria-labelledby="h-opname"[\s\S]*?<\/section>/);
  assert.ok(opnameSection, 'Opname tab section must exist');
  const section = opnameSection[0];
  for (const marker of [
    'Simpan Draft',
    'Kirim untuk Review',
    'Minta Hitung Ulang',
    'Setujui &amp; Sesuaikan Stok',
    'Mulai Opname',
    'opnameAgeLabel(loc)',
  ]) {
    assert.ok(section.includes(marker), `Opname section missing marker: ${marker}`);
  }
  assert.ok(section.includes('opnameCanApprove'), 'Blind count must be gated by can_approve_opname');
  assert.ok(section.includes('data-clarity-mask="true"'), 'Value delta must be Clarity-masked');
  assert.ok(section.includes('layer_label'), 'Count rows must expose per-layer labels');

  assert.ok(!html.includes("' Lapis'"), 'Barang rows must not show multi-layer badge');
  assert.ok(!html.includes('onToggleTrackExpiry('), 'Batch aktif toggle must be removed from product forms');
  assert.ok(!html.includes('Tgl EXP *'), 'Expiry date must be optional in product forms');
  assert.ok(html.includes('Hitung fisik barang per rak untuk mencocokkan stok di aplikasi.'));
});

test('Centralized Back navigation: tab change returns to previous tab and keeps ?mode=api', async () => {
  const { app, browser, cleanup } = setupMockNavApp();
  try {
    assert.equal(app.activeTab, 'beranda');
    assert.equal(browser.location.search, '?mode=api');
    assert.equal(browser.location.hash, '#beranda');
    assert.deepEqual(browser.history.state, {
      __serambiNav: 1,
      tab: 'beranda',
      layer: null,
      depth: 0,
    });

    app.activeTab = 'kulakan';
    app._syncNavHistory();
    assert.equal(browser.history.state.tab, 'kulakan');
    assert.equal(browser.location.hash, '#kulakan');
    assert.equal(browser.location.search, '?mode=api');

    browser.history.back();
    await browser.flush();

    assert.equal(app.activeTab, 'beranda');
    assert.equal(browser.history.state.tab, 'beranda');
    assert.equal(browser.history.state.depth, 0);
    assert.equal(browser.location.hash, '#beranda');
    assert.equal(browser.location.search, '?mode=api');
  } finally {
    cleanup();
  }
});

test('Centralized Back navigation: closes open dialog without leaving tab or double-backing', async () => {
  const { app, browser, cleanup } = setupMockNavApp();
  try {
    app.activeTab = 'kulakan';
    app._syncNavHistory();
    const tx = createMockDialog();
    app.$refs.txDialog = tx;

    app.openDialog('txDialog');
    assert.equal(tx.open, true);
    assert.equal(browser.history.state.tab, 'kulakan');
    assert.deepEqual(browser.history.state.layer, { type: 'dialog', id: 'txDialog' });
    assert.equal(browser.history.state.depth, 1);

    const backCallsBefore = browser.history.backCalls;
    browser.history.back();
    await browser.flush();

    assert.equal(tx.open, false);
    assert.equal(app.activeTab, 'kulakan');
    assert.equal(browser.history.state.depth, 0);
    assert.equal(browser.history.state.layer, null);
    assert.equal(browser.history.state.tab, 'kulakan');
    assert.equal(browser.location.hash, '#kulakan');
    assert.equal(
      browser.history.backCalls,
      backCallsBefore + 1,
      'native dialog close during popstate must not trigger a second history.back()'
    );
  } finally {
    cleanup();
  }
});

test('Centralized Back navigation: stacked dialogs close LIFO on successive Back presses', async () => {
  const { app, browser, cleanup } = setupMockNavApp();
  try {
    app.activeTab = 'barang';
    app._syncNavHistory();
    const dialogA = createMockDialog();
    const dialogB = createMockDialog();
    app.$refs.dialogA = dialogA;
    app.$refs.dialogB = dialogB;

    app.openDialog('dialogA');
    app.openDialog('dialogB');
    assert.equal(browser.history.state.depth, 2);
    assert.deepEqual(browser.history.state.layer, { type: 'dialog', id: 'dialogB' });

    browser.history.back();
    await browser.flush();
    assert.equal(dialogB.open, false);
    assert.equal(dialogA.open, true);
    assert.equal(browser.history.state.depth, 1);
    assert.deepEqual(browser.history.state.layer, { type: 'dialog', id: 'dialogA' });

    browser.history.back();
    await browser.flush();
    assert.equal(dialogB.open, false);
    assert.equal(dialogA.open, false);
    assert.equal(browser.history.state.depth, 0);
    assert.equal(browser.history.state.layer, null);
    assert.equal(app.activeTab, 'barang');
  } finally {
    cleanup();
  }
});

test('Centralized Back navigation: UI close and native close each back once without double-back', async () => {
  const { app, browser, cleanup } = setupMockNavApp();
  try {
    app.activeTab = 'transaksi';
    app._syncNavHistory();

    const dialogA = createMockDialog();
    app.$refs.dialogA = dialogA;
    app.openDialog('dialogA');
    const beforeUiClose = browser.history.backCalls;

    app.closeDialog('dialogA');
    await browser.flush();
    assert.equal(dialogA.open, false);
    assert.equal(browser.history.backCalls, beforeUiClose + 1);
    assert.equal(browser.history.state.depth, 0);
    assert.equal(browser.history.state.tab, 'transaksi');
    assert.equal(app.activeTab, 'transaksi');

    const dialogB = createMockDialog();
    app.$refs.dialogB = dialogB;
    app.openDialog('dialogB');
    const beforeNativeClose = browser.history.backCalls;
    dialogB.close();
    await browser.flush();
    assert.equal(dialogB.open, false);
    assert.equal(browser.history.backCalls, beforeNativeClose + 1);
    assert.equal(browser.history.state.depth, 0);
    assert.equal(browser.history.state.tab, 'transaksi');
    assert.equal(app.activeTab, 'transaksi');

    browser.history.back();
    await browser.flush();
    assert.equal(app.activeTab, 'beranda');
    assert.equal(browser.history.backCalls, beforeNativeClose + 2);
  } finally {
    cleanup();
  }
});

test('Centralized Back navigation: reads valid initial hash and pushes one report drilldown layer', async () => {
  const { app, browser, cleanup } = setupMockNavApp({ hash: '#kulakan', innerWidth: 1280 });
  try {
    assert.equal(app.activeTab, 'kulakan');
    assert.equal(browser.location.hash, '#kulakan');
    assert.equal(browser.location.search, '?mode=api');
    assert.equal(browser.history.state.depth, 0);
    assert.equal(browser.history.state.tab, 'kulakan');

    app.activeTab = 'laporan';
    app._syncNavHistory();
    const reportDialog = createMockDialog();
    app.$refs.reportDialog = reportDialog;
    const beforeDrilldown = browser.history.length;

    app.openReportDrilldown('fast');
    assert.equal(app.desktopReportInlineOpen, true);
    assert.equal(reportDialog.open, false, 'desktop drilldown must not also open reportDialog');
    assert.equal(browser.history.length, beforeDrilldown + 1, 'report drilldown must push exactly one history layer');
    assert.equal(browser.history.state.depth, 1);
    assert.deepEqual(browser.history.state.layer, { type: 'subview', id: 'reportDrilldown' });

    browser.history.back();
    await browser.flush();
    assert.equal(app.desktopReportInlineOpen, false);
    assert.equal(app.activeTab, 'laporan');
    assert.equal(browser.history.state.depth, 0);
  } finally {
    cleanup();
  }
});

test('Centralized Back navigation: sub-view opnameSession kembali ke agenda tab opname', async () => {
  const { app, browser, cleanup } = setupMockNavApp({ hash: '#opname' });
  try {
    assert.equal(app.activeTab, 'opname');
    assert.equal(browser.history.state.depth, 0);

    app.opnameSession = { id: 'ses-1', status: 'DRAFT', location_name: 'Rak A1', items: [] };
    app.opnameSessionOpen = true;
    app._syncNavHistory();
    assert.equal(browser.history.state.depth, 1);
    assert.deepEqual(browser.history.state.layer, { type: 'subview', id: 'opnameSession' });

    browser.history.back();
    await browser.flush();

    assert.equal(app.opnameSessionOpen, false);
    assert.equal(app.opnameSession, null);
    assert.equal(app.activeTab, 'opname');
    assert.equal(browser.history.state.depth, 0);
    assert.equal(browser.history.state.layer, null);
    assert.equal(browser.location.hash, '#opname');
    assert.equal(browser.location.search, '?mode=api');
  } finally {
    cleanup();
  }
});

test('Kulakan & Supplier: demo seed, NEEDS_SUPPLIER filter, search matching, and subtotal/total calculation', async () => {
  const app = createPosApp();
  app.$nextTick = (fn) => fn();
  app.$refs = {};
  app.pushToast = () => {};
  app.pushToast = () => {};

  // Permission guard: STAFF cannot load purchases module
  app.role = 'STAFF';
  await app.loadPurchasesModule();
  assert.equal(app.purchasesLoaded, false);
  assert.equal(app.purchases.length, 0);

  // OWNER loads demo seed with NEEDS_SUPPLIER and COMPLETED purchases
  app.role = 'OWNER';
  await app.loadPurchasesModule();
  assert.equal(app.purchasesLoaded, true);
  assert.ok(app.suppliers.length >= 2);
  assert.ok(app.needsSupplierCount >= 2);

  app.purchaseFilter = 'NEEDS_SUPPLIER';
  assert.equal(app.filteredPurchases.length, app.needsSupplierCount);
  assert.ok(app.filteredPurchases.every((p) => p.status === 'NEEDS_SUPPLIER'));

  app.purchaseFilter = 'COMPLETED';
  assert.ok(app.filteredPurchases.length >= 1);
  assert.ok(app.filteredPurchases.every((p) => p.status === 'COMPLETED'));

  // Search matches invoice_no, supplier_name, and raw_item_name
  app.purchaseFilter = 'ALL';
  app.purchaseSearch = 'STRUK-DEMO-01';
  assert.equal(app.filteredPurchases.length, 1);
  assert.equal(app.filteredPurchases[0].invoice_no, 'STRUK-DEMO-01');

  app.purchaseSearch = 'Sinar Tepung';
  assert.equal(app.filteredPurchases.length, 1);
  assert.equal(app.filteredPurchases[0].invoice_no, 'INV-STM-2612');

  app.purchaseSearch = 'Sedotan Steril';
  assert.equal(app.filteredPurchases.length, 1);
  assert.equal(app.filteredPurchases[0].invoice_no, 'INV-BP-1042');

  // Supplier search filters active suppliers by name/phone/address
  app.supplierSearch = 'Berkah Plastik';
  assert.equal(app.filteredSuppliers.length, 1);
  app.supplierSearch = '081298765402';
  assert.equal(app.filteredSuppliers.length, 1);
  app.supplierSearch = '';

  // Subtotal & purchaseFormTotal safe arithmetic
  assert.equal(computePurchaseItemSubtotal({ qty: 2.5, unit_cost: 12000 }), 30000);
  assert.equal(computePurchaseItemSubtotal({ qty: '1,5', unit_cost: '10.000' }), 15000);
  assert.equal(computePurchaseItemSubtotal({ qty: 0, unit_cost: 5000 }), 0);
  assert.equal(computePurchaseItemSubtotal({ qty: -1, unit_cost: 5000 }), 0);

  app.openPurchaseDialog();
  app.purchaseDraftItem = { product_id: '', raw_item_name: 'Cup Puding', unit_name: 'DUS', qty: 2, unit_cost: 285000, expiry_date: '' };
  assert.equal(app.addPurchaseDraftItem(), true);
  app.purchaseDraftItem = { product_id: '', raw_item_name: 'Gula Pasir', unit_name: 'KG', qty: '1,5', unit_cost: '16.000', expiry_date: '' };
  assert.equal(app.addPurchaseDraftItem(), true);
  assert.equal(app.purchaseFormTotal, 594000);
  app.removePurchaseItem(1);
  assert.equal(app.purchaseFormTotal, 570000);
  app.closePurchaseDialog();
});

test('Kulakan & Supplier: triage queue flow and local supplier CRUD', async () => {
  const app = createPosApp();
  app.$nextTick = (fn) => fn();
  app.$refs = {};
  app.pushToast = () => {};
  app.pushToast = () => {};
  app.role = 'STORE_HEAD';
  await app.loadPurchasesModule();

  const initialNeeds = app.needsSupplierCount;
  assert.ok(initialNeeds >= 2);

  // Open triage queue (F3b: openSupplierTriage redirects to Olah Nota; legacy queue stays testable)
  let redirectedPurchase = null;
  app.openAiReviewForPurchase = (p) => { redirectedPurchase = p; };
  app.openSupplierTriage();
  assert.ok(redirectedPurchase && redirectedPurchase.status === 'NEEDS_SUPPLIER', 'openSupplierTriage harus mengarahkan ke Olah Nota');
  app._legacyOpenSupplierTriageUnused();
  assert.equal(app.triageQueue.length, initialNeeds);
  assert.equal(app.triageIndex, 0);
  const firstId = app.currentTriagePurchase.id;

  // skipTriage advances to next item
  app.skipTriage();
  assert.equal(app.triageIndex, 1);
  assert.notEqual(app.currentTriagePurchase.id, firstId);

  // createInlineSupplier adds and auto-selects the new supplier
  app.triageInlineOpen = true;
  app.triageInlineForm = { name: 'Toko Sumber Baru', phone: '081300001111', address: 'Jl. Melati 9' };
  await app.createInlineSupplier();
  assert.equal(app.triageInlineOpen, false);
  assert.ok(app.triageSupplierId);
  const inlineSup = app.suppliers.find((s) => s.id === app.triageSupplierId);
  assert.equal(inlineSup?.name, 'Toko Sumber Baru');

  // saveAndNextTriage marks item COMPLETED and removes it from NEEDS_SUPPLIER queue
  const triagedId = app.currentTriagePurchase.id;
  await app.saveAndNextTriage();
  const updatedPurchase = app.purchases.find((p) => p.id === triagedId);
  assert.equal(updatedPurchase.status, 'COMPLETED');
  assert.equal(updatedPurchase.supplier_id, inlineSup.id);
  assert.equal(updatedPurchase.supplier_name, 'Toko Sumber Baru');
  assert.equal(app.needsSupplierCount, initialNeeds - 1);
  assert.equal(app.triageQueue.length, initialNeeds - 1);

  // Local supplier CRUD: create then edit
  app.openSupplierDialog();
  app.supplierForm = { id: '', name: 'CV Maju Bersama', phone: '082233445566', address: 'Blok A', notes: 'Cash' };
  await app.saveSupplier();
  const createdSup = app.suppliers.find((s) => s.name === 'CV Maju Bersama');
  assert.ok(createdSup);

  app.openSupplierDialog(createdSup);
  app.supplierForm.phone = '082299998888';
  app.supplierForm.notes = 'Tempo 14 hari';
  await app.saveSupplier();
  const editedSup = app.suppliers.find((s) => s.id === createdSup.id);
  assert.equal(editedSup.phone, '082299998888');
  assert.equal(editedSup.notes, 'Tempo 14 hari');

  // Submitting purchase with defer_supplier creates NEEDS_SUPPLIER entry
  app.openPurchaseDialog();
  app.purchaseForm.defer_supplier = true;
  app.purchaseForm.invoice_no = 'STRUK-TEST-99';
  app.purchaseDraftItem = { product_id: '', raw_item_name: 'Tisu Pack', unit_name: 'PAK', qty: 3, unit_cost: 12000, expiry_date: '' };
  app.addPurchaseDraftItem();
  await app.submitPurchase();
  const createdPurchase = app.purchases.find((p) => p.invoice_no === 'STRUK-TEST-99');
  assert.ok(createdPurchase);
  assert.equal(createdPurchase.status, 'NEEDS_SUPPLIER');
  assert.equal(createdPurchase.total_amount, 36000);
});

test('Static check: fetch calls to /api/v1/suppliers and /api/v1/purchases use credentials: same-origin', () => {
  const appPath = path.resolve(process.cwd(), 'web/static/js/app.js');
  const src = fs.readFileSync(appPath, 'utf8');
  const directMatches = [
    ...src.matchAll(/fetch\(\s*(?:`[^`]*\/api\/v1\/(?:suppliers|purchases)[^`]*`|'[^']*\/api\/v1\/(?:suppliers|purchases)[^']*'),\s*\{[\s\S]*?\}\s*\)/g),
  ];
  assert.ok(directMatches.length >= 6, `Expected at least 6 direct supplier/purchase fetch calls, found ${directMatches.length}`);
  for (const m of directMatches) {
    assert.ok(
      m[0].includes("credentials: 'same-origin'"),
      `Missing credentials: 'same-origin' in fetch call: ${m[0]}`
    );
  }
  const saveSupplierBlock = src.match(/async saveSupplier\(\)\s*\{[\s\S]*?\n    \},/);
  assert.ok(saveSupplierBlock, 'saveSupplier method must exist');
  assert.ok(saveSupplierBlock[0].includes('/api/v1/suppliers'));
  assert.ok(saveSupplierBlock[0].includes("credentials: 'same-origin'"));
});

test('Phase 1 final UI polish: sidebar scroll, minimalist menu list, master-detail supplier, drawer stockIn, and safe purchase/customer forms', async () => {
  const htmlPath = path.resolve(process.cwd(), 'web/prototype.html');
  const html = fs.readFileSync(htmlPath, 'utf8');

  // 1. Desktop sidebar nav has flex-1 min-h-0 overflow-y-auto inside flex-col container
  const desktopNav = html.match(/<nav aria-label="Navigasi Desktop"[^>]*>/);
  assert.ok(desktopNav, 'Desktop nav must exist');
  assert.ok(desktopNav[0].includes('flex-1'));
  assert.ok(desktopNav[0].includes('min-h-0'));
  assert.ok(desktopNav[0].includes('overflow-y-auto'));

  // 2. Mobile secondary nav lives inside #mobileDrawer with plain divide-y sections and Logout at bottom
  const drawerBlock = html.match(/<dialog id="mobileDrawer"[\s\S]*?<\/dialog>/);
  assert.ok(drawerBlock, '#mobileDrawer must exist');
  assert.ok(drawerBlock[0].includes('divide-y divide-[var(--border-subtle)]'));
  assert.ok(drawerBlock[0].includes('Gudang &amp; Kulakan'));
  assert.ok(drawerBlock[0].includes('Master &amp; Bisnis'));
  assert.ok(drawerBlock[0].indexOf('logoutApiSession()') > drawerBlock[0].indexOf('Pengaturan, QRIS &amp; Tema'));

  // 3. Supplier tab is Master-Detail 2-col, no redundant + Baru button, and supplierDialog popup is removed
  assert.ok(!html.includes('x-ref="supplierDialog"'), 'supplierDialog popup should be removed');
  const supplierTab = html.match(/<template x-if="can\('can_manage_purchases'\) && activeTab === 'supplier'">[\s\S]*?<\/section>\s*<\/template>/);
  assert.ok(supplierTab, 'Supplier tab must exist');
  assert.ok(supplierTab[0].includes('lg:grid-cols-12'));
  assert.ok(supplierTab[0].includes('supplierEditorOpen'));
  assert.ok(supplierTab[0].includes('saveSupplier()'));
  assert.ok(!supplierTab[0].includes('+ Baru'), 'Redundant + Baru button should be removed from supplier tab');

  // 4. stockInDialog is a right drawer with @close reset, full-area click + chevron, and Clarity masking
  const stockInMatch = html.match(/<dialog x-ref="stockInDialog"[\s\S]*?<\/dialog>/);
  assert.ok(stockInMatch, 'stockInDialog must exist');
  assert.ok(stockInMatch[0].includes('wise-drawer-right'));
  assert.ok(stockInMatch[0].includes("@close=\"closeStockInProductCombo(); closeComboMenu('si-unit')\""));
  assert.ok(stockInMatch[0].includes('@click="openStockInProductCombo()"'));
  assert.ok(stockInMatch[0].includes('▾'));
  const siCostInput = stockInMatch[0].match(/<input id="si-cost"[^>]*>/);
  assert.ok(siCostInput && siCostInput[0].includes('data-clarity-mask="true"'));
  assert.ok(stockInMatch[0].includes('data-clarity-mask="true" x-text="\'+\' + stockInConversionPreview.baseQty'));

  // 5. quickCheckDialog resets comboboxes on close
  const qcTag = html.match(/<dialog x-ref="quickCheckDialog"[^>]*>/);
  assert.ok(qcTag && qcTag[0].includes("@close=\"closeComboMenu('qc-unit'); closeComboMenu('qc-rack'); resetQuickCheckState()\""));

  // 6 & 7. Sesi F3b: purchaseDialog & supplierTriageDialog dipensiunkan ke Olah Nota (aiReviewDialog)
  assert.ok(!html.includes('x-ref="purchaseDialog"'), 'purchaseDialog harus dipensiunkan ke Olah Nota');
  assert.ok(!html.includes('x-ref="supplierTriageDialog"'), 'supplierTriageDialog harus dipensiunkan ke Olah Nota');

  // 8. Pelanggan & Harga places Harga Khusus Barang Tertentu before collapsible Aturan Harga Massal
  const custTab = html.match(/<template x-if="can\('can_edit_prices'\) && activeTab === 'pelanggan'">[\s\S]*?<\/section>\s*<\/template>/);
  assert.ok(custTab, 'Pelanggan tab must exist');
  const specialIdx = custTab[0].indexOf('2. Harga Khusus Barang Tertentu');
  const massIdx = custTab[0].indexOf('Aturan Harga Massal (Opsional)');
  assert.ok(specialIdx > 0 && massIdx > specialIdx, 'Harga Khusus Barang Tertentu must appear before Aturan Harga Massal');
  assert.ok(custTab[0].includes('customerMassRuleOpen'));

  // 9. Runtime safety: openSupplierDialog / closeSupplierDialog work without supplierDialog ref, and customerMassRuleOpen auto-opens for non-NORMAL mode
  const app = createPosApp();
  app.$nextTick = (fn) => fn();
  app.$refs = {};
  app.pushToast = () => {};
  app.openSupplierDialog();
  assert.equal(app.supplierEditorOpen, true);
  app.closeSupplierDialog();
  assert.equal(app.supplierEditorOpen, false);
  app.customers = [
    { id: 'c-norm', name: 'Pembeli Biasa', price_markup_pct: 0, default_tier: 'RETAIL', custom_prices: {} },
    { id: 'c-sppg', name: 'SPPG', price_markup_pct: 10, default_tier: 'RETAIL', custom_prices: {} },
  ];
  app.selectEditCustomer('c-norm');
  assert.equal(app.customerMassRuleOpen, false);
  app.selectEditCustomer('c-sppg');
  assert.equal(app.customerMassRuleOpen, true);

  // 10. Batch 1 polish: default qty='1' in stockIn and Edit Barang sets is_audited=true
  await app.loadPurchasesModule();
  app.openPurchaseDialog();
  app.purchaseSupplierQuery = 'Toko Baru Uji';
  assert.equal(app.purchaseSupplierExactMatch, false);
  await app.createPurchaseSupplierFromQuery();
  const autoSup = app.suppliers.find((s) => s.name === 'Toko Baru Uji');
  assert.ok(autoSup);
  assert.equal(String(app.purchaseForm.supplier_id), String(autoSup.id));

  app.products = [
    { id: 'p-saos', sku: 'SAOS-35', name: '35ML CUP SAOS', rack: 'RAK L4', cost_price: 9000, min_stock: 2, stock: 10, base_unit: 'BUNGKUS', is_active: true, is_audited: false, units: [{ unit: 'BUNGKUS', conversion: 1, retail_price: 12500 }] },
  ];
  app.editProductForm = { id: 'p-saos', sku: 'SAOS-35', alias: '', name: '35ML CUP SAOS', rack: 'RAK L4', cost_price: '9000', min_stock: '2', is_active: true, track_expiry: false, photo_url: '', units: [{ unit: 'BUNGKUS', conversion: '1', retail_price: '12500' }, { unit: 'DUS', conversion: '500', retail_price: '6250000' }], batches: [], change_reason: '', error: '' };
  app.role = 'OWNER';
  app.withSubmitLock = (fn) => fn();
  await app.submitEditProduct();
  assert.equal(app.products[0].is_audited, true);
  app.openStockInDialog(app.products[0]);
  assert.equal(app.stockInForm.qty, '1');

  // 11. P0 avatar drawer fix + redundant buttons removed + inline new unit in stockIn
  const appSrc = fs.readFileSync(path.resolve(process.cwd(), 'web/static/js/app.js'), 'utf8');
  assert.ok(!appSrc.includes('attachDialogFallbacks('), 'Dead attachDialogFallbacks call must be removed');
  assert.ok(!supplierTab[0].includes('>Menu</button>'), 'supplier tab should not have redundant Menu button');
  assert.ok(!supplierTab[0].includes('>Batal</button>'), 'supplier tab should not have redundant Batal button');

  assert.ok(stockInMatch[0].includes("openComboMenu('si-unit')"));
  assert.ok(stockInMatch[0].includes('stockInIsNewUnit'));
  assert.ok(stockInMatch[0].includes('id="si-new-conv"'));

  app.openStockInDialog(app.products[0]);
  app.stockInForm.unit_name = 'RENCENG';
  assert.equal(app.stockInIsNewUnit, true);
  app.stockInForm.new_unit_conversion = '10';
  app.stockInForm.qty = '2';
  app.stockInForm.unit_buy_price = '12000';
  assert.equal(app.stockInConversionPreview.baseQty, 20);
  app.withSubmitLock = (fn) => fn();
  await app.submitStockIn();
  assert.equal(app.products[0].stock, 30);
  assert.ok(app.products[0].units.some((u) => u.unit === 'RENCENG' && u.conversion === 10));

  // 12. Closing Phase 1 polish: full 12-col row click on Barang, 3-tab Pengaturan, drawer -> openSettingsPage, compact Edit Barang header
  const barangRowMatch = html.match(/<div @click="selectProduct\(p\)" class="flex cursor-pointer items-center gap-3 lg:grid lg:grid-cols-12/);
  assert.ok(barangRowMatch, 'Barang desktop 12-col row wrapper must have @click="selectProduct(p)"');
  assert.ok(html.includes('@click.stop="openPhotoLightbox(p)"'), 'Photo thumbnail must stop propagation');
  assert.ok(!/<button[^>]*@click="selectProduct\(p\)"[^>]*class="hidden/.test(html), 'Kolom Rak/Harga/Stok tidak boleh berupa button dengan handler selectProduct ganda');
  assert.ok(html.includes('<div class="hidden text-left font-mono text-xs font-bold text-[var(--text-body)] lg:col-span-2 lg:block" x-text="p.rack"></div>'), 'Kolom Rak desktop harus berupa div tanpa aksi ganda');
  assert.ok(!html.includes('aria-label="Stok aman"'), 'Placeholder strip status kosong tidak boleh dirender');

  assert.equal(app.settingsTab, 'umum');
  const settingsTabMatch = html.match(/<template x-if="activeTab === 'pengaturan'">[\s\S]*?<\/section>\s*<\/template>/);
  assert.ok(settingsTabMatch, 'Pengaturan tab must exist');
  assert.ok(settingsTabMatch[0].includes("settingsTab = 'umum'"));
  assert.ok(settingsTabMatch[0].includes("settingsTab = 'printer'"));
  assert.ok(settingsTabMatch[0].includes("settingsTab = 'qris_tim'"));
  assert.ok(!settingsTabMatch[0].includes('logoutApiSession()'), 'Duplicate Keluar should be removed from Pengaturan');
  assert.ok(!settingsTabMatch[0].includes("activeTab = 'laci'"), 'Stray Laci Kas link should be removed from Pengaturan');
  assert.ok(drawerBlock[0].includes('openSettingsPage()'), '#mobileDrawer should open unified Pengaturan page');

  const editForm = html.match(/<dialog x-ref="editProductDialog"[\s\S]*?<\/dialog>/);
  assert.ok(editForm, 'editProductDialog must exist');
  assert.ok(editForm[0].includes('editProductSubtitle()'));
  assert.ok(!editForm[0].includes('>EDIT BARANG</p>'), 'Edit Barang eyebrow must be removed for a single calm header');
  assert.ok(editForm[0].includes('aria-label="Kembali"'), 'Header must keep plain back arrow button');
  assert.ok(editForm[0].includes("x-text=\"isSubmitting ? 'Menyimpan...' : 'Simpan'\""), 'Split button Simpan must expose a loading label');
  assert.ok(editForm[0].includes('editSaveMenuOpen = !editSaveMenuOpen'), 'Split button dropdown toggle must exist');
  assert.ok(editForm[0].includes('+ Stok Masuk'), 'Popover must include + Stok Masuk action');
  assert.ok(editForm[0].includes('editMetaOpen = !editMetaOpen'), 'Edit Barang V3 must include collapsible Ubah Info toggle');
  assert.ok(editForm[0].includes('productHistoryEntries'), 'Edit Barang V3 must include Jejak Nota Kulakan & Batch');
  assert.ok(editForm[0].includes('flex min-h-0 flex-1 flex-col'), 'Edit Barang form must be a column layout');
  assert.ok(!editForm[0].includes('pb-28 lg:pb-24'), 'Floating overlay spacing must be removed');
  assert.ok(!editForm[0].includes('pointer-events-none absolute inset-x-5'), 'Save button must not float over content');
  assert.ok(editForm[0].includes('editProductForm.error'), 'Inline submit error must stay inside the form');
  assert.ok(html.includes('x-ref="batchDeleteDialog"'), 'Batch delete confirmation dialog must exist');
  assert.ok(html.includes('x-ref="batchAdjustReasonDialog"'), 'Batch change reason dialog must exist');
  assert.ok(!html.includes('confirm('), 'Native confirm must never be used');

  // 13. Edit Barang batch guard helpers, receipt link safety, and derived unit price
  app.editProductForm = {
    id: 'p-batch',
    base_unit: 'PCS',
    stock: 0,
    units: [
      { unit: 'PCS', conversion: '1', retail_price: '2500' },
      { unit: 'DUS', conversion: '24', retail_price: '' },
    ],
    batches: [
      { code: 'B-01', remaining_qty: '5', saved: true, purchase_id: '', has_sales: false },
      { code: 'B-02', remaining_qty: '0', saved: true, purchase_id: '', has_sales: false },
      { code: '', remaining_qty: '0', saved: false },
    ],
    error: '',
  };
  assert.equal(app.mergeChangeReason('', 'salah input'), 'salah input');
  assert.equal(app.mergeChangeReason('salah input', 'koreksi HPP'), 'salah input; koreksi HPP');
  assert.equal(app.mergeChangeReason('salah input', 'salah input'), 'salah input');
  assert.equal(app.receiptLinkURL({ receipt_photo_url: '/media/a/b.webp' }), '/media/a/b.webp');
  assert.equal(app.receiptLinkURL({ receipt_photo_url: 'https://x/y.webp' }), 'https://x/y.webp');
  assert.equal(app.receiptLinkURL({ receipt_photo_url: 'javascript:alert(1)' }), '');
  assert.deepEqual(app.editBatchOpenRows().map((r) => r.b.code), ['B-01', '']);
  assert.deepEqual(app.editBatchDoneRows().map((r) => r.b.code), ['B-02']);
  assert.equal(app.isBatchDeletable(app.editProductForm.batches[1]), true);
  assert.equal(app.isBatchDeletable({ ...app.editProductForm.batches[1], has_sales: true }), false);
  assert.equal(app.isBatchDeletable(app.editProductForm.batches[0]), false);
  assert.equal(app.editProductStockText(), '5 PCS');
  assert.equal(app.unitAutoPrice({ conversion: '24' }), 60000);
  assert.equal(app.batchDisplayCode({ code: 'INIT-IPOS-1' }), 'Stok awal');
});

test('Edit Barang guards: reason dialog, batch deletion merge, and omission blocking', async () => {
  const app = createPosApp();
  app.$nextTick = (fn) => fn();
  app.$refs = {};
  app.pushToast = () => {};
  app.role = 'OWNER';
  app.dataSource = 'local';
  app.withSubmitLock = (fn) => fn();
  app.repriceCart = () => {};
  app.dismissPriceAlert = () => {};
  app.saveState = () => {};
  const opened = [];
  app.openDialog = (name) => opened.push(name);
  app.closeDialog = (name) => opened.push('close:' + name);

  app.products = [
    {
      id: 'p-guard',
      sku: 'BRG-G',
      name: 'Kopi Guard',
      rack: 'RAK A1',
      cost_price: 2000,
      min_stock: 2,
      stock: 8,
      base_unit: 'PCS',
      is_active: true,
      track_expiry: true,
      is_audited: true,
      units: [{ unit: 'PCS', conversion: 1, retail_price: 3000 }],
      batches: [
        { code: 'B-01', remaining_qty: 8, unit_cost: 2000, purchase_id: '', has_sales: false },
        { code: 'B-02', remaining_qty: 0, unit_cost: 2000, purchase_id: '', has_sales: false },
      ],
    },
  ];

  app.openEditProductDialog(app.products[0]);
  assert.equal(app.editProductForm.change_reason, '');
  assert.equal(app.editProductForm.batches.length, 2);
  assert.equal(app.editProductForm.batches[0].saved, true);

  app.editProductForm.batches[0].remaining_qty = '6';
  await app.submitEditProduct();
  assert.ok(opened.includes('batchAdjustReasonDialog'), 'Qty decrease without reason must open reason dialog');
  assert.equal(app.products[0].stock, 8);

  app.requestBatchDelete(1);
  assert.equal(app.editBatchDeleteForm.code, 'B-02');
  app.confirmBatchDelete();
  assert.equal(app.editBatchDeleteForm.error, 'Alasan penghapusan wajib diisi.');
  app.editBatchDeleteForm.reason = 'salah input batch';
  app.confirmBatchDelete();
  assert.equal(app.editProductForm.batches.length, 1);
  assert.equal(app.editProductForm.change_reason, 'salah input batch');

  app.batchAdjustReasonForm.reason = 'stok rusak';
  app.confirmBatchAdjustReason();
  await new Promise((resolve) => setTimeout(resolve, 0));
  assert.equal(app.products[0].stock, 6);
  assert.equal(app.products[0].batches.length, 1);
  assert.equal(app.products[0].batches[0].remaining_qty, 6);

  app.openEditProductDialog(app.products[0]);
  assert.equal(app.editProductForm.change_reason, '', 'Reason must reset every time Edit Barang opens');
  app.editProductForm.batches = [];
  app.editProductForm.change_reason = 'hapus';
  await app.submitEditProduct();
  assert.ok(
    app.editProductForm.error.includes('masih bersisa'),
    'Omission of an active batch must be blocked client-side'
  );
});

test('setBaseUnitRow & computeBaseUnitSwitchMeta: tanpa rounding drift & deteksi rename vs konversi', () => {
  const form = {
    orig_base_unit: 'PCS',
    base_unit: 'PCS',
    orig_stock: 36,
    orig_cost_price: 1000,
    units: [
      { unit: 'PCS', conversion: '1', _orig_conversion: 1, is_base: true, retail_price: '1.500' },
      { unit: 'DUS', conversion: '12', _orig_conversion: 12, is_base: false, retail_price: '17.000' },
    ],
  };

  // Switch PCS -> DUS (k=12)
  setBaseUnitRow(form, 1);
  assert.equal(form.units[0].is_base, false);
  assert.equal(form.units[1].is_base, true);
  assert.equal(form.units[1].conversion, '1');
  const metaDus = computeBaseUnitSwitchMeta(form);
  assert.equal(metaDus.changed, true);
  assert.equal(metaDus.converted, true);
  assert.equal(metaDus.factor, 12);
  assert.equal(metaDus.newBaseUnit, 'DUS');
  assert.equal(metaDus.previewStock, 3);
  assert.equal(metaDus.previewCost, 12000);

  // Switch back DUS -> PCS (no rounding drift from _orig_conversion)
  setBaseUnitRow(form, 0);
  assert.equal(form.units[0].is_base, true);
  assert.equal(form.units[0].conversion, '1');
  assert.equal(form.units[1].conversion, '12');
  const metaBack = computeBaseUnitSwitchMeta(form);
  assert.equal(metaBack.changed, false);
  assert.equal(metaBack.converted, false);
  assert.equal(metaBack.factor, 1);

  // Rename label only (k=1)
  form.units[0].unit = 'BKS';
  const metaRename = computeBaseUnitSwitchMeta(form);
  assert.equal(metaRename.changed, true);
  assert.equal(metaRename.converted, false);
  assert.equal(metaRename.factor, 1);
  assert.equal(metaRename.newBaseUnit, 'BKS');
});

test('wholesaleTotalPreview & _retail_auto: hitung total grosir & pertahankan harga manual', () => {
  assert.equal(
    wholesaleTotalPreview({ unit: 'DUS', wholesale_min_qty: '3', wholesale_price: '1.710.000' }),
    'Total 3 DUS = Rp 5.130.000'
  );
  assert.equal(wholesaleTotalPreview({ unit: 'DUS', wholesale_min_qty: '', wholesale_price: '1.710.000' }), '');
  assert.equal(wholesaleTotalPreview({ unit: 'DUS', wholesale_min_qty: '3', wholesale_price: '' }), '');

  const parsed = parseAndValidateUnits([
    { unit: 'PCS', conversion: '1', is_base: true, retail_price: '1.500' },
    { unit: 'DUS', conversion: '12', is_base: false, _retail_auto: false, retail_price: '16.500' },
  ]);
  assert.equal(parsed.error, '');
  assert.equal(parsed.units[1].retail_price, 16500);
});

test('Nota Pengeluaran: pure helpers for labels, party grouping, search, filter, and date-time grouping', () => {
  assert.equal(labelExpenseCategory('BARANG'), 'Beli barang');
  assert.equal(labelExpenseCategory('OPERASIONAL'), 'Operasional');
  assert.equal(labelExpenseCategory('UNSET'), 'Belum ditentukan');

  assert.equal(labelPurchasePayment('PAID'), 'Lunas');
  assert.equal(labelPurchasePayment('PARTIAL'), 'Sebagian');
  assert.equal(labelPurchasePayment('UNPAID'), 'Belum lunas');
  assert.equal(labelPurchasePayment('UNKNOWN'), 'Belum final');

  assert.equal(labelPurchaseDocType('FAKTUR'), 'Faktur');
  assert.equal(labelPurchaseDocType('LAINNYA', 'Bukti Transfer'), 'Bukti Transfer');

  assert.equal(purchasePartyKey({ supplier_id: 'sup-1', expense_category: 'BARANG' }), 'sup-1');
  assert.equal(purchasePartyKey({ supplier_id: '', expense_category: 'OPERASIONAL' }), '__OPERASIONAL__');
  assert.equal(purchasePartyKey({ supplier_id: '', expense_category: 'UNSET' }), '__UNSET__');

  const sample = [
    {
      id: 'p1',
      supplier_id: 'sup-1',
      supplier_name: 'Toko Makmur',
      invoice_no: 'INV-1',
      purchase_date: '2026-12-17',
      created_at: '2026-12-17T08:30:00+07:00',
      total_amount: 100000,
      payment_status: 'PAID',
      expense_category: 'BARANG',
      status: 'COMPLETED',
      items: [{ raw_item_name: 'Gula Pasir' }],
      photos: [{ id: 'ph1', doc_type: 'FAKTUR', note: 'kirim pagi', photo_url: '/a.webp' }],
    },
    {
      id: 'p2',
      supplier_id: '',
      supplier_name: '',
      invoice_no: 'OPS-1',
      purchase_date: '2026-12-18',
      created_at: '2026-12-18T10:00:00+07:00',
      total_amount: 25000,
      payment_status: 'UNKNOWN',
      expense_category: 'OPERASIONAL',
      status: 'NEEDS_SUPPLIER',
      items: [],
      photos: [{ id: 'ph2', doc_type: 'BIAYA', note: 'bensin kurir', photo_url: '/b.webp' }],
    },
    {
      id: 'p3',
      supplier_id: '',
      supplier_name: '',
      invoice_no: '',
      purchase_date: '2026-12-16',
      created_at: '2026-12-16T09:15:00+07:00',
      total_amount: 50000,
      payment_status: 'UNPAID',
      expense_category: 'UNSET',
      status: 'NEEDS_SUPPLIER',
      items: [],
      photos: [{ id: 'ph3', doc_type: 'AUTO', note: 'belum jelas', photo_url: '/c.webp' }],
    },
  ];

  // Default sort puts __UNSET__ on top
  const defaultGroups = groupPurchasesByParty(sample);
  assert.equal(defaultGroups[0].key, '__UNSET__');
  assert.equal(defaultGroups.length, 3);

  // Search matches photos[].note
  const noteSearch = groupPurchasesByParty(sample, { q: 'bensin kurir' });
  assert.equal(noteSearch.length, 1);
  assert.equal(noteSearch[0].key, '__OPERASIONAL__');

  // Filter by expenseCategory, docType, paymentStatus
  assert.equal(groupPurchasesByParty(sample, { expenseCategory: 'OPERASIONAL' }).length, 1);
  assert.equal(groupPurchasesByParty(sample, { docType: 'FAKTUR' }).length, 1);
  assert.equal(groupPurchasesByParty(sample, { paymentStatus: 'UNKNOWN' }).length, 1);

  // Date & time grouping with range filter
  const dateGroups = groupPartyPurchasesByDate(
    [
      sample[0],
      {
        ...sample[0],
        id: 'p1b',
        invoice_no: 'INV-2',
        created_at: '2026-12-17T14:45:00+07:00',
      },
      {
        ...sample[0],
        id: 'p1c',
        invoice_no: 'INV-OLD',
        purchase_date: '2026-12-10',
        created_at: '2026-12-10T07:00:00+07:00',
      },
    ],
    { dateFrom: '2026-12-15', dateTo: '2026-12-20' },
  );
  assert.equal(dateGroups.length, 1);
  assert.equal(dateGroups[0].dateKey, '2026-12-17');
  assert.equal(dateGroups[0].purchases.length, 2);
  assert.equal(dateGroups[0].purchases[0].invoice_no, 'INV-2');
  assert.equal(dateGroups[0].purchases[1].invoice_no, 'INV-1');
});

test('Nota Pengeluaran HTML: uses human label and omits WebP jargon in kulakan tab', async () => {
  const { readFileSync } = await import('node:fs');
  const html = fs.readFileSync(path.resolve(process.cwd(), 'web/prototype.html'), 'utf8');
  assert.ok(html.includes('Nota Pengeluaran'));
  const start = html.indexOf("activeTab === 'kulakan'");
  assert.ok(start >= 0);
  const end = html.indexOf('</section>', start);
  const kulakanSection = html.slice(start, end);
  assert.ok(!/WebP/i.test(kulakanSection));
});

test('Layar 5 viewer geometry: normalizeRotationDeg, clampViewerZoom, computeReceiptFitScale', () => {
  assert.equal(normalizeRotationDeg(-90), 270);
  assert.equal(normalizeRotationDeg(360), 0);
  assert.equal(normalizeRotationDeg(450), 90);
  assert.equal(normalizeRotationDeg(180), 180);
  assert.equal(normalizeRotationDeg(NaN), 0);

  assert.equal(clampViewerZoom(0.2), 1);
  assert.equal(clampViewerZoom(3), 3);
  assert.equal(clampViewerZoom(9), 5);
  assert.equal(clampViewerZoom(undefined), 1);

  const stageW = 360;
  const stageH = 560;
  const natW = 1080;
  const natH = 1920;
  const scale90 = computeReceiptFitScale(stageW, stageH, natW, natH, 90);
  assert.ok(scale90 > 0 && scale90 <= 1);
  const baseScale = Math.min(stageW / natW, stageH / natH);
  const rotatedW = natH * baseScale * scale90;
  const rotatedH = natW * baseScale * scale90;
  assert.ok(rotatedW <= stageW + 0.01);
  assert.ok(rotatedH <= stageH + 0.01);

  assert.equal(computeReceiptFitScale(0, 560, 1080, 1920, 90), 1);
  assert.equal(computeReceiptFitScale(360, -10, 1080, 1920, 90), 1);
  assert.equal(computeReceiptFitScale(360, 560, 0, 1920, 0), 1);
});

test('Layar 5 buildPhotoPatchPayload only includes defined keys', () => {
  const patch = buildPhotoPatchPayload({
    note: 'Lunas via transfer',
    rotation_deg: -90,
    doc_type: undefined,
    page_order: undefined,
  });
  assert.deepEqual(patch, { note: 'Lunas via transfer', rotation_deg: 270 });
  assert.deepEqual(buildPhotoPatchPayload({}), {});
});

test('Layar 5 HTML: receiptViewerDialog exists, masks sensitive data, and avoids jargon', async () => {
  const { readFileSync } = await import('node:fs');
  const html = fs.readFileSync(path.resolve(process.cwd(), 'web/prototype.html'), 'utf8');
  const start = html.indexOf('x-ref="receiptViewerDialog"');
  assert.ok(start >= 0, 'receiptViewerDialog must exist');
  const end = html.indexOf('</dialog>', start);
  assert.ok(end > start);
  const dlg = html.slice(start, end);
  assert.ok(dlg.includes('data-clarity-mask="true"'));
  assert.ok(!/\b(WebP|OCR|presigned)\b/i.test(dlg));
});

test('V2 Receipt HTML: no picker/camera dialogs, no PT: Otomatis, has direct Foto Nota & Galeri buttons', () => {
  const html = fs.readFileSync(new URL('../../web/prototype.html', import.meta.url), 'utf8');
  assert.ok(!html.includes('x-ref="receiptPickerDialog"'), 'receiptPickerDialog must be removed');
  assert.ok(!html.includes('x-ref="receiptCameraDialog"'), 'receiptCameraDialog must be removed');
  assert.ok(!html.includes('PT: Otomatis'), 'PT: Otomatis select must be removed');
  assert.ok(html.includes("triggerDirectReceiptCamera('draft')"), '+ Foto Nota button must trigger direct camera');
  assert.ok(html.includes("triggerDirectReceiptGallery('draft')"), 'Galeri button must trigger direct gallery');
  assert.ok(html.includes('x-ref="receiptViewerDialog"'), 'receiptViewerDialog must exist');
  assert.ok(html.includes('viewerSupplierSearchInput'), 'searchable PT picker must exist');
  assert.ok(html.includes('saveReceiptViewerChanges()'), 'Simpan button must call saveReceiptViewerChanges');
});

test('V2 Receipt Staging-Commit: local remove does not call DELETE before Simpan; close cancels', async () => {
  const { createReceiptCaptureMethods, createReceiptViewerState } = await import('../../web/static/js/receiptCapture.js');
  let deleteCalls = 0;
  const methods = createReceiptCaptureMethods({
    apiClient: {
      deletePurchasePhoto: async () => { deleteCalls += 1; },
      createPurchase: async (p) => ({ ...p, id: 'pur-1' }),
      updatePurchase: async (id, p) => ({ ...p, id }),
      addPurchasePhoto: async () => ({ id: 'ph-new', photo_url: '/u/new.webp' }),
      updatePurchasePhoto: async () => ({}),
      createSupplier: async ({ name }) => ({ id: 'sup-new', name, is_active: true }),
    },
    compressImageToWebp: async (f) => ({ blob: f, label: 'nota.webp' }),
    revokeBlobUrl: () => {},
    normalizeRotationDeg: (d) => ((Number(d) || 0) % 360 + 360) % 360,
    clampViewerZoom: (z) => Math.max(1, Math.min(4, z)),
    computeReceiptFitScale: () => 1,
    buildPhotoPatchPayload: (p) => p,
    PURCHASE_DOC_TYPE_OPTIONS: [{ value: 'AUTO', label: 'Otomatis' }],
    MAX_RECEIPT_BYTES: 2_000_000,
    toLocalDateKey: () => '2026-12-25',
  });

  const ctx = {
    ...methods,
    dataSource: 'api',
    purchases: [{ id: 'pur-1', photos: [{ id: 'ph-1', photo_url: '/u/1.webp' }] }],
    suppliers: [{ id: 'sup-1', name: 'PT Maju', is_active: true }],
    receiptStickyExpenseCategory: 'UNSET',
    receiptStickyAffectStock: true,
    receiptViewerDlg: {
      ...createReceiptViewerState(),
      open: true,
      mode: 'existing',
      purchaseId: 'pur-1',
      photos: [{ id: 'ph-1', _localId: 'ph-1', photo_url: '/u/1.webp', rotation_deg: 0 }],
    },
    openDialog: () => {},
    closeDialog: () => { ctx.onReceiptViewerClose(); },
    pushToast: () => {},
    _upsertPurchaseLocal: () => {},
    $nextTick: (fn) => fn(),
  };

  ctx.removeReceiptPhotoLocal(0);
  assert.equal(deleteCalls, 0, 'DELETE must not be called before Simpan');
  assert.deepEqual(ctx.receiptViewerDlg.pendingDeleteIds, ['ph-1']);

  ctx.onReceiptViewerClose();
  assert.equal(deleteCalls, 0, 'Back/close must cancel pending delete');
  assert.equal(ctx.purchases[0].photos.length, 1, 'Server/local purchase photo must remain untouched');
});

test('V2 Receipt: supplier quick-create and retry failed upload without duplicate purchase', async () => {
  const { createReceiptCaptureMethods, createReceiptViewerState } = await import('../../web/static/js/receiptCapture.js');
  let createPurchaseCalls = 0;
  let uploadCalls = 0;
  const methods = createReceiptCaptureMethods({
    apiClient: {
      createPurchase: async (p) => { createPurchaseCalls += 1; return { ...p, id: 'pur-99', photos: [] }; },
      updatePurchase: async (id, p) => ({ ...p, id }),
      addPurchasePhoto: async () => {
        uploadCalls += 1;
        if (uploadCalls === 1) throw new Error('Jaringan putus');
        return { id: 'ph-99', photo_url: '/u/99.webp' };
      },
      updatePurchasePhoto: async () => ({}),
      deletePurchasePhoto: async () => {},
      createSupplier: async ({ name }) => ({ id: 'sup-99', name, is_active: true }),
    },
    compressImageToWebp: async (f) => ({ blob: f, label: 'nota.webp' }),
    revokeBlobUrl: () => {},
    normalizeRotationDeg: (d) => ((Number(d) || 0) % 360 + 360) % 360,
    clampViewerZoom: (z) => Math.max(1, Math.min(4, z)),
    computeReceiptFitScale: () => 1,
    buildPhotoPatchPayload: (p) => p,
    PURCHASE_DOC_TYPE_OPTIONS: [{ value: 'AUTO', label: 'Otomatis' }],
    MAX_RECEIPT_BYTES: 2_000_000,
    toLocalDateKey: () => '2026-12-25',
  });

  const ctx = {
    ...methods,
    dataSource: 'api',
    purchases: [],
    suppliers: [],
    receiptStickyExpenseCategory: 'UNSET',
    receiptStickyAffectStock: true,
    receiptViewerDlg: {
      ...createReceiptViewerState(),
      open: true,
      mode: 'draft',
      supplierQuery: 'PT Berkah Baru',
      photos: [{ id: '', _localId: 'd1', _file: new Blob([new Uint8Array(16)], { type: 'image/webp' }), _isBlobUrl: false, photo_url: 'blob:1', rotation_deg: 0 }],
    },
    openDialog: () => {},
    closeDialog: () => {},
    pushToast: () => {},
    _upsertPurchaseLocal: (p) => { ctx.purchases.push(p); },
    $nextTick: (fn) => fn(),
  };

  await ctx.createViewerSupplierFromQuery();
  assert.equal(ctx.receiptViewerDlg.supplierId, 'sup-99');
  assert.equal(ctx.suppliers.length, 1);

  await ctx.saveReceiptViewerChanges();
  assert.equal(createPurchaseCalls, 1);
  assert.equal(ctx.receiptViewerDlg.photos[0]._uploadFailed, true);

  await ctx.saveReceiptViewerChanges();
  assert.equal(createPurchaseCalls, 1, 'Retry must NOT create duplicate purchase');
  assert.equal(ctx.receiptViewerDlg.photos[0]._uploadFailed, false);
  assert.equal(ctx.receiptViewerDlg.photos[0].id, 'ph-99');
});

test('Sesi B: buildAiCommitPayload selaras kontrak Go commit.go', async () => {
  const { buildAiCommitPayload, createAiReviewState } = await import('../../web/static/js/receiptCapture.js');
  const d = createAiReviewState();
  d.purchaseId = 'pur-1';
  d.extractionId = 'ext-1';
  d.intentMode = 'REFERENCE';
  d.header.supplier_id = 'sup-1';
  d.header.invoice_no = 'INV-001';
  d.header.purchase_date = '2026-12-10';
  d.header.due_date = '14 hari'; // invalid ISO -> must be omitted
  d.header.payment_term = '14 hari';
  d.items = [
    {
      raw_name: 'INDOMIE (4PAK X 8)',
      product_id: 'prod-1',
      unit_name: 'PAK',
      unit_conversion: '8',
      unit_conversion_required: true,
      qty: 2,
      unit_price: 80000,
      effective_hpp: 80000,
    },
  ];
  const payload = buildAiCommitPayload(d, '2026-12-26');
  assert.equal(payload.applied_extraction_id, 'ext-1');
  assert.equal(payload.extraction_id, undefined);
  assert.equal(payload.accounting_role, 'REFERENCE_ONLY');
  assert.equal(payload.affect_stock, false);
  assert.equal(payload.update_hpp, false);
  assert.equal(payload.due_date, undefined);
  assert.equal(payload.extra_metadata.payment_term, '14 hari');
  assert.equal(payload.items[0].raw_item_name, 'INDOMIE (4PAK X 8)');
  assert.equal(payload.items[0].raw_name, undefined);
  assert.equal(payload.items[0].unit_conversion, 8);
});

test('Sesi B: computeAiRowEffectiveHpp anti-double-PPN dan hormati backend effective_items', async () => {
  const { computeAiRowEffectiveHpp } = await import('../../web/static/js/receiptCapture.js');

  assert.equal(
    computeAiRowEffectiveHpp({ qty: 10, unit_price: 10000, effective_unit_hpp_backend: 11100, _hppDirty: false }, { tax_mode: 'INCLUDED' }),
    11100,
  );
  assert.equal(
    computeAiRowEffectiveHpp({ qty: 10, unit_price: 10000, _hppDirty: true }, { tax_mode: 'INCLUDED', ppn_amount: 11000, subtotal_ref: 100000 }),
    10000,
  );
  assert.equal(
    computeAiRowEffectiveHpp({ qty: 10, unit_price: 10000, _hppDirty: true }, { tax_mode: 'NONE', ppn_amount: 11000, subtotal_ref: 100000 }),
    10000,
  );
  assert.equal(
    computeAiRowEffectiveHpp({ qty: 10, unit_price: 10000, _hppDirty: true }, { tax_mode: 'EXCLUDED', items_already_gross: true, ppn_amount: 11000, subtotal_ref: 100000 }),
    10000,
  );
  assert.equal(
    computeAiRowEffectiveHpp({ qty: 10, unit_price: 10000, _hppDirty: true }, { tax_mode: 'EXCLUDED', items_already_gross: false, ppn_amount: 11000, subtotal_ref: 100000 }),
    11100,
  );
});

test('Sesi B: selectAiRowProduct tidak silent downgrade satuan & getPurchaseAiBadge baca extraction_status', async () => {
  const { createReceiptCaptureMethods } = await import('../../web/static/js/receiptCapture.js');
  const methods = createReceiptCaptureMethods({
    apiClient: {},
    toLocalDateKey: () => '2026-12-26',
    normalizeRotationDeg: (d) => d,
    compressImageFile: async () => ({}),
  });
  const ctx = {
    products: [{ id: 'p-1', name: 'Minyak', base_unit: 'PCS', units: [] }],
    aiExtractionsByPurchaseId: {},
    markAiReviewDirty() {},
  };
  ctx._buildAiUnitOptions = methods._buildAiUnitOptions.bind(ctx);
  ctx.selectAiRowProduct = methods.selectAiRowProduct.bind(ctx);
  ctx.getPurchaseAiBadge = methods.getPurchaseAiBadge.bind(ctx);
  const row = { product_id: '', product_query: '', raw_name: 'MINYAK PAK', unit_name: 'PAK', unit_options: [], unit_conversion: '', unit_conversion_required: false };
  ctx.selectAiRowProduct(row, { id: 'p-1', name: 'Minyak' });
  assert.equal(row.unit_name, 'PAK');
  assert.equal(row.unit_conversion_required, true);

  const badge = ctx.getPurchaseAiBadge({ id: 'pur-47', extraction_status: 'READY_REVIEW' });
  assert.equal(badge.label, 'Siap Review');
  const badgeSucc = ctx.getPurchaseAiBadge({ id: 'pur-48', extraction_status: 'SUCCEEDED' });
  assert.equal(badgeSucc.label, 'Siap Review');
});

test('Sesi B: helper tanggal TOP dan arsip lama', async () => {
  const { isOlderThanCurrentMonth, computeDueDateFromTerm } = await import('../../web/static/js/receiptCapture.js');
  const now = new Date('2026-12-26T10:00:00');
  assert.equal(isOlderThanCurrentMonth('2026-11-30', now), true);
  assert.equal(isOlderThanCurrentMonth('2026-12-01', now), false);
  assert.equal(computeDueDateFromTerm('2026-12-10', 14), '2026-12-24');
  assert.equal(computeDueDateFromTerm('2026-12-10', 0), '2026-12-10');
});

test('Sesi F1: viewer foto tunggal readonly, tanpa photoLightboxDialog & target="_blank" struk, serta guard dirty & reset antrean Back LIFO', async () => {
  const { readFileSync } = await import('node:fs');
  const html = fs.readFileSync(path.resolve(process.cwd(), 'web/prototype.html'), 'utf8');
  assert.ok(!html.includes('photoLightboxDialog'), 'photoLightboxDialog duplikat harus dihapus');
  assert.ok(!html.includes('target="_blank" rel="noopener noreferrer" @click.stop class="rounded-full bg-[var(--canvas-subtle)] px-2.5 py-0.5 text-[11px] font-semibold text-[var(--status-verify)] hover:underline">Lihat Struk</a>'), 'Link Lihat Struk target="_blank" harus diganti');
  assert.ok(!/<a[^>]*receiptLinkURL[^>]*target="_blank"/.test(html), 'Tidak boleh ada <a target="_blank"> untuk receiptLinkURL yang tertinggal');
  assert.ok(html.includes('openBatchReceiptViewer(row.b, editProductForm.name)'), 'Edit Barang Tab Batch harus memanggil viewer tunggal');
  assert.ok(html.includes("resetQuickCheckState()"), 'quickCheckDialog @close harus mereset state antrean');
  assert.ok(html.includes('receiptViewerDlg.readonly'), 'receiptViewerDialog harus mendukung mode readonly');
  assert.ok(html.includes('app.css?v=20261230f') && html.includes('app.js?v=20261230f'), 'Cache-buster ?v= harus dinaikkan');

  const { createReceiptCaptureMethods, createReceiptViewerState } = await import('../../web/static/js/receiptCapture.js');
  const opened = [];
  const methods = createReceiptCaptureMethods({
    apiClient: {},
    normalizeRotationDeg: (d) => ((Number(d) % 360) + 360) % 360,
    compressImageFile: async () => ({}),
    toLocalDateKey: () => '2026-12-27',
  });
  const ctx = {
    receiptViewerDlg: createReceiptViewerState(),
    _revokeReceiptDraftUrls() {},
    _resetReceiptGestureState() {},
    _bindReceiptViewerResize() {},
    _measureReceiptStage() {},
    $nextTick(fn) { fn(); },
    openDialog(name) { opened.push(name); },
  };
  Object.defineProperty(ctx, 'activeReceiptPhoto', {
    get() { return this.receiptViewerDlg.photos[this.receiptViewerDlg.activeIndex] || null; },
  });
  ctx.openPhotoViewer = methods.openPhotoViewer.bind(ctx);
  ctx.rotateActiveReceiptPhoto = methods.rotateActiveReceiptPhoto.bind(ctx);
  ctx.saveReceiptViewerChanges = methods.saveReceiptViewerChanges.bind(ctx);

  const ok = ctx.openPhotoViewer({
    photos: ['/media/a.webp', { photo_url: '/media/b.webp', caption: 'Halaman 2' }],
    initialIndex: 1,
    title: 'Struk · Minyak',
    subtitle: 'PT ABC · 27 Des',
  });
  assert.equal(ok, true);
  assert.deepEqual(opened, ['receiptViewerDialog']);
  assert.equal(ctx.receiptViewerDlg.mode, 'readonly');
  assert.equal(ctx.receiptViewerDlg.readonly, true);
  assert.equal(ctx.receiptViewerDlg.activeIndex, 1);
  assert.equal(ctx.receiptViewerDlg.title, 'Struk · Minyak');
  ctx.rotateActiveReceiptPhoto(90);
  assert.equal(ctx.receiptViewerDlg.photos[1].rotation_deg, 90);
  assert.equal(ctx.receiptViewerDlg.dirty, false, 'Putar foto readonly tidak boleh menandai dirty');
  await ctx.saveReceiptViewerChanges();
  assert.equal(ctx.receiptViewerDlg.saving, false, 'saveReceiptViewerChanges harus no-op di mode readonly');

  const app = createPosApp();
  app._payCheckActive = true;
  app._payCheckQueue = ['p1', 'p2'];
  app._payCheckTotal = 2;
  app._payCheckHistory = ['p1'];
  app._quickCheckContinue = () => {};
  app.resetQuickCheckState();
  assert.equal(app._payCheckActive, false);
  assert.deepEqual(app._payCheckQueue, []);
  assert.equal(app._payCheckTotal, 0);
  assert.deepEqual(app._payCheckHistory, []);
  assert.equal(app._quickCheckContinue, null);

  let confirmCalled = false;
  app.aiReviewDlg = { dirty: true, committing: false, confirmDiscardOpen: false };
  app.closeAiReview = (force) => {
    if (!force && app.aiReviewDlg.dirty) {
      confirmCalled = true;
      app.aiReviewDlg.confirmDiscardOpen = true;
    }
  };
  const closeResult = app._closeNavLayer({ type: 'dialog', id: 'aiReviewDialog' });
  assert.equal(closeResult, false, 'Back LIFO harus diblokir saat aiReviewDialog dirty');
  assert.equal(confirmCalled, true);
  assert.equal(app.aiReviewDlg.confirmDiscardOpen, true);

  let quickClosed = false;
  app._payCheckQueue = ['p-leftover'];
  app.closeDialog = () => { quickClosed = true; };
  app._closeNavLayer({ type: 'dialog', id: 'quickCheckDialog' });
  assert.equal(quickClosed, true);
  assert.deepEqual(app._payCheckQueue, [], 'Back LIFO harus membersihkan _payCheckQueue');
});

test('Sesi F2: quickCheckDialog multi-satuan, HPP 4 desimal, bukti nota viewer F1, source & error 409/403', async () => {
  const { readFileSync } = await import('node:fs');
  const html = fs.readFileSync(path.resolve(process.cwd(), 'web/prototype.html'), 'utf8');
  const qcMatch = html.match(/<dialog x-ref="quickCheckDialog"[\s\S]*?<\/dialog>/);
  assert.ok(qcMatch, 'quickCheckDialog harus ada');
  const qcHtml = qcMatch[0];
  assert.ok(qcHtml.includes('Bukti nota terakhir'), 'Strip bukti nota terakhir harus ada');
  assert.ok(qcHtml.includes('openQuickCheckReceiptViewer()'), 'Tombol Lihat Nota harus memanggil openQuickCheckReceiptViewer');
  assert.ok(!/<a[^>]*target="_blank"/.test(qcHtml), 'quickCheckDialog tidak boleh punya <a target="_blank">');
  assert.ok(qcHtml.includes('data-clarity-mask="true"'), 'HPP/modal/nota harus di-mask untuk Clarity');
  assert.ok(qcHtml.includes('setBaseUnitRow(quickCheck, idx)'), 'Radio satuan dasar harus reuse setBaseUnitRow');
  assert.ok(qcHtml.includes('wholesaleTotalPreview(u)'), 'Pratinjau grosir harus reuse wholesaleTotalPreview');
  assert.ok(!qcHtml.includes('bg-amber-') && !qcHtml.includes('bg-rose-'), 'Tidak boleh ada pill/badge warna dekoratif baru');
  assert.ok(html.includes('app.css?v=20261230f') && html.includes('app.js?v=20261230f'));

  // (a) HPP 4 desimal tidak terpotong Math.round
  assert.equal(roundCost4(10210.33334), 10210.3333);
  assert.equal(roundQty3(0.2504), 0.25);
  assert.equal(formatCostInput(10210.3333), '10.210,3333');
  assert.equal(formatCostInput(12000), '12.000');
  assert.equal(parseCostInput('10.210,3333'), 10210.3333);
  assert.equal(parseCostInput('10210.3333'), 10210.3333);
  const m = computeUnitMargin(2000, 1021.3333, 1);
  assert.equal(m.unitCost, 1021.3333);
  assert.equal(m.amount, 979);
  assert.equal(m.ready, true);
  assert.equal(m.warning, false);

  // Format tanggal Indonesia bukan mm/dd/yyyy
  assert.equal(formatIndonesianDate('2026-12-26'), '26 Des 2026');
  assert.equal(formatIndonesianDate('2026-01-05T10:00:00Z'), '5 Jan 2026');

  // (e) Error 409 & 403
  assert.match(formatQuickEditErrorMessage({ status: 409, code: 'unit_has_customer_prices' }), /harga kontrak pelanggan/i);
  assert.match(formatQuickEditErrorMessage({ status: 409, code: 'product_in_active_opname' }), /opname aktif/i);
  assert.match(formatQuickEditErrorMessage({ status: 403, code: 'forbidden' }), /Owner atau Manager/i);

  // (b) source kontekstual & (d) openPhotoViewer dipanggil dari Lihat Nota
  const { apiClient: liveApi } = await import('../../web/static/js/api.js?v=20261230f');
  const app = createPosApp();
  const openedViewers = [];
  app.openPhotoViewer = (opts) => { openedViewers.push(opts); return true; };
  app.openDialog = () => {};
  app.closeDialog = () => {};
  app.$nextTick = () => {};
  app.pushToast = () => {};
  app.repriceCart = () => {};

  const prod = {
    id: 'prod-1',
    sku: 'SKU-1',
    name: 'Kacang Curah',
    base_unit: 'BAL',
    stock: 2,
    cost_price: 100000.5555,
    rack: 'RAK B1',
    is_active: true,
    has_receipt: true,
    last_supplier_name: 'PT Sumber Jaya',
    last_purchase_date: '2026-12-26',
    last_receipt_unit: 'BAL',
    last_receipt_unit_cost: 100000.5555,
    last_receipt_photo_url: '/media/nota-1.webp',
    units: [
      { unit: 'BAL', conversion: 1, retail_price: 120000 },
      { unit: 'KG', conversion: 0.1, retail_price: 13000 },
      { unit: 'HALF', conversion: 0.05, retail_price: 7000 },
    ],
  };
  app.products = [prod];
  app.openQuickCheckDialog(prod, 'beranda_tidy');
  assert.equal(app.quickCheck.source, 'beranda_tidy');
  assert.equal(app.quickCheck.cost_price, '100.000,5555');
  assert.match(app.quickCheckLastReceiptLabel, /PT Sumber Jaya · 26 Des 2026/);
  app.openQuickCheckReceiptViewer();
  assert.equal(openedViewers.length, 1);
  assert.equal(openedViewers[0].photos[0].photo_url, '/media/nota-1.webp');

  app.openQuickCheckDialog(prod, 'barang_quick_edit');
  assert.equal(app.quickCheck.source, 'barang_quick_edit');

  // (c) base_unit_conversion_factor & multi-satuan tanpa double-conversion + guard grosir
  app.openQuickCheckDialog(prod, 'pos_quick_edit');
  assert.equal(app.quickCheck.source, 'pos_quick_edit');
  // Pindah satuan dasar dari BAL ke KG (orig_conversion 0.1)
  app.setBaseUnitRow(app.quickCheck, 1);
  const meta = app.computeBaseUnitSwitchMeta(app.quickCheck);
  assert.equal(meta.converted, true);
  assert.equal(meta.factor, 0.1);
  assert.equal(meta.newBaseUnit, 'KG');

  // Guard wholesale_min_qty > 0 bila wholesale_price diisi
  const origQuickEdit = liveApi.quickEditProduct;
  let capturedPayload = null;
  let capturedSource = '';
  liveApi.quickEditProduct = async (id, payload, src) => {
    capturedPayload = payload;
    capturedSource = src;
    return { ...prod, id, base_unit: payload.base_unit, units: payload.units, cost_price: payload.cost_price };
  };
  try {
    app.quickCheck.units[1].wholesale_price = '12.500';
    app.quickCheck.units[1].wholesale_min_qty = '';
    await app.submitQuickCheck();
    assert.match(app.quickCheck.error, /Minimal beli grosir/i);
    assert.equal(capturedPayload, null);

    // Isi min_qty valid lalu submit
    app.quickCheck.units[1].wholesale_min_qty = '5';
    await app.submitQuickCheck();
    assert.equal(capturedSource, 'pos_quick_edit');
    assert.equal(capturedPayload.base_unit, 'KG');
    assert.equal(capturedPayload.base_unit_conversion_factor, 0.1);
    assert.equal(capturedPayload.cost_price, 100000.5555);
    assert.equal(capturedPayload.units.find((u) => u.unit === 'KG').conversion, 1);
    assert.equal(capturedPayload.units.find((u) => u.unit === 'BAL').conversion, 10);
    assert.equal(capturedPayload.units.find((u) => u.unit === 'HALF').conversion, 0.5);
  } finally {
    liveApi.quickEditProduct = origQuickEdit;
  }
});

test('Sesi F2b: addProductDialog & editProductDialog presisi HPP 4 desimal, bukti nota viewer F1, error 409/403 & invarian batch', async () => {
  const { readFileSync } = await import('node:fs');
  const html = fs.readFileSync(path.resolve(process.cwd(), 'web/prototype.html'), 'utf8');
  const apMatch = html.match(/<dialog x-ref="addProductDialog"[\s\S]*?<\/dialog>/);
  const epMatch = html.match(/<dialog x-ref="editProductDialog"[\s\S]*?<\/dialog>/);
  assert.ok(apMatch && epMatch, 'addProductDialog dan editProductDialog harus ada');
  const apHtml = apMatch[0];
  const epHtml = epMatch[0];

  assert.ok(html.includes('app.css?v=20261230f') && html.includes('app.js?v=20261230f'));
  assert.ok(apHtml.includes('inputmode="decimal"') && apHtml.includes('data-clarity-mask="true"'), 'ap-cost harus desimal & masked');
  assert.ok(apHtml.includes('productFormUnitMargin(addProductForm, u)'), 'addProductDialog harus reuse productFormUnitMargin');
  assert.ok(epHtml.includes('Bukti nota terakhir') && epHtml.includes('openEditProductReceiptViewer()'), 'editProductDialog harus punya strip Bukti nota terakhir + Lihat Nota');
  assert.ok(epHtml.includes('openBatchReceiptViewer(row.b, editProductForm.name)'), 'Tab Batch harus tetap memakai openBatchReceiptViewer');
  assert.ok(!/<a[^>]*target="_blank"/.test(epHtml), 'editProductDialog tidak boleh punya <a target="_blank">');
  assert.ok(epHtml.includes('data-clarity-mask="true"'), 'HPP/modal/nota editProductDialog harus di-mask');
  assert.ok(epHtml.includes('Batch habis'), 'Lipatan Batch habis harus tetap utuh');

  const { apiClient: liveApi } = await import('../../web/static/js/api.js?v=20261230f');
  const app = createPosApp();
  app.role = 'OWNER';
  app.dataSource = 'api';
  app.apiAuthenticated = true;
  app.openDialog = () => {};
  app.closeDialog = () => {};
  app.pushToast = () => {};
  app.repriceCart = () => {};
  app.dismissPriceAlert = () => {};
  let lastLockPromise = null;
  app.withSubmitLock = (fn) => {
    lastLockPromise = fn();
    return lastLockPromise;
  };
  const openedViewers = [];
  app.openPhotoViewer = (opts) => { openedViewers.push(opts); return true; };

  const prod = {
    id: 'p-f2b',
    sku: 'SKU-F2B',
    name: 'Tepung Curah',
    rack: 'RAK C1',
    base_unit: 'BAL',
    stock: 2,
    min_stock: 1,
    cost_price: 10210.3333,
    is_active: true,
    is_audited: true,
    track_expiry: false,
    has_receipt: true,
    last_supplier_name: 'PT Bogasari',
    last_purchase_date: '2026-12-26',
    last_receipt_photo_url: '/media/nota-f2b.webp',
    batches: [],
    units: [
      { unit: 'BAL', conversion: 1, retail_price: 12000 },
      { unit: 'KG', conversion: 0.25, retail_price: 3500 },
    ],
  };
  app.products = [prod];
  app.openEditProductDialog(prod);
  assert.equal(app.editProductForm.cost_price, '10.210,3333');
  assert.equal(app.editProductForm.cost_input_raw, '10.210,3333');
  assert.equal(app.editProductForm.change_reason, '');
  assert.equal(app.expandedEditBatchKey, null);
  assert.match(app.editProductLastReceiptLabel, /PT Bogasari · 26 Des 2026/);
  app.openEditProductReceiptViewer();
  assert.equal(openedViewers.length, 1);
  assert.equal(openedViewers[0].photos[0].photo_url, '/media/nota-f2b.webp');

  // Guard HPP 4 desimal via onCostRawInput & pindah satuan dasar tanpa double-conversion
  app.onCostRawInput(app.editProductForm, { target: { value: '10.210,3333' } });
  assert.equal(app.editProductForm.cost_price, '10.210,3333');
  app.setBaseUnitRow(app.editProductForm, 1);
  const meta = app.computeBaseUnitSwitchMeta(app.editProductForm);
  assert.equal(meta.converted, true);
  assert.equal(meta.factor, 0.25);

  // Guard error 409 inline di editProductDialog
  const origUpdate = liveApi.updateProduct;
  try {
    liveApi.updateProduct = async () => {
      const err = new Error('conflict');
      err.status = 409;
      err.code = 'unit_has_customer_prices';
      throw err;
    };
    await app.submitEditProduct();
    await lastLockPromise;
    assert.match(app.editProductForm.error, /harga kontrak pelanggan/i);

    liveApi.updateProduct = async () => {
      const err = new Error('conflict');
      err.status = 409;
      err.code = 'product_in_active_opname';
      throw err;
    };
    await app.submitEditProduct();
    await lastLockPromise;
    assert.match(app.editProductForm.error, /opname aktif/i);
  } finally {
    liveApi.updateProduct = origUpdate;
  }

  // Invarian penggabungan alasan '; '
  assert.equal(app.mergeChangeReason('Koreksi fisik', 'Hapus batch'), 'Koreksi fisik; Hapus batch');
});

test('Sesi F3a: daftar nota split button, kerangka Olah Nota 40:60, Info 1 baris tenang, bar estafet Nota 1/N & mode read-only COMPLETED', async () => {
  const { readFileSync } = await import('node:fs');
  const html = fs.readFileSync(path.resolve(process.cwd(), 'web/prototype.html'), 'utf8');
  const {
    formatSiblingRelayLabel,
    getNextSiblingPurchase,
    resolveDocumentPhotoIndex,
    formatOlahNotaInfoSummary,
    createAiReviewState,
    createReceiptCaptureMethods,
  } = await import('../../web/static/js/receiptCapture.js');

  // (a) Bar estafet Nota 1/N & loncat page_numbers
  const siblings = [
    { id: 'pur-1', index: 1, total: 3, supplier_name: 'PT Maju' },
    { id: 'pur-2', index: 2, total: 3, supplier_name: '' },
    { id: 'pur-3', index: 3, total: 3, supplier_name: 'CV Makmur' },
  ];
  assert.equal(formatSiblingRelayLabel(siblings[0]), 'Nota 1/3 · PT Maju');
  assert.equal(formatSiblingRelayLabel(siblings[1]), 'Nota 2/3 · Belum diisi');
  assert.equal(getNextSiblingPurchase(siblings, 'pur-1')?.id, 'pur-2');
  assert.equal(getNextSiblingPurchase(siblings, 'pur-3'), null);
  assert.equal(resolveDocumentPhotoIndex({ page_numbers: [2] }, [{ id: 'a', page_no: 1 }, { id: 'b', page_no: 2 }]), 1);
  assert.equal(resolveDocumentPhotoIndex({ page_numbers: [9] }, [{ id: 'a', page_no: 1 }]), 0);
  assert.equal(resolveDocumentPhotoIndex({}, [{ id: 'a' }]), 0);

  // (b) Info Nota 1 baris tenang (bahasa Indonesia polos, tanpa kode mentah)
  const summary = formatOlahNotaInfoSummary(
    { supplier_name: 'PT Jaya', purchase_date: '2026-12-26', sales_name: 'Budi' },
    'UNPAID',
    'EXCLUDED'
  );
  assert.equal(summary, 'PT Jaya · 26 Des 2026 · Tempo/Kredit · Budi · PPN');
  const summaryEmpty = formatOlahNotaInfoSummary({}, 'UNKNOWN', 'NONE');
  assert.equal(summaryEmpty, 'Supplier belum dipilih · Belum dicatat · Non-PPN');
  assert.ok(!summaryEmpty.includes('UNKNOWN') && !summaryEmpty.includes('NEEDS_SUPPLIER'));

  // (c) Mode read-only COMPLETED & guard dirty saat pindah sibling
  const methods = createReceiptCaptureMethods({
    apiClient: {},
    normalizeRotationDeg: (d) => d,
    compressImageFile: async () => ({}),
    toLocalDateKey: () => '2026-12-27',
  });
  const ctx = {
    aiReviewDlg: {
      ...createAiReviewState(),
      purchaseId: 'pur-1',
      purchaseStatus: 'COMPLETED',
      committedAt: '2026-12-26T10:00:00Z',
      siblings,
      dirty: true,
    },
  };
  Object.defineProperty(ctx, 'isOlahNotaReadOnly', {
    get: Object.getOwnPropertyDescriptor(methods, 'isOlahNotaReadOnly').get,
  });
  assert.equal(ctx.isOlahNotaReadOnly, true);
  ctx.openAiReviewSibling = methods.openAiReviewSibling.bind(ctx);
  const blocked = await ctx.openAiReviewSibling(siblings[1]);
  assert.equal(blocked, false, 'Pindah sibling harus ditahan saat dirty');
  assert.equal(ctx.aiReviewDlg.confirmDiscardOpen, true);

  // (d) & (e) Cek statis HTML: split button, 1 tombol pisah, Info 1 baris tenang, read-only, clarity mask
  assert.ok(html.includes('app.css?v=20261230f') && html.includes('app.js?v=20261230f'));
  assert.ok(html.includes('openManualOlahNota()'), 'Split button dropdown harus punya Catat Manual -> Olah Nota');
  assert.ok(html.includes('@click="openAiReviewForPurchase(p)"'), 'Klik baris nota harus langsung membuka Olah Nota');
  const aiMatch = html.match(/<dialog[\s\S]*?x-ref="aiReviewDialog"[\s\S]*?<\/dialog>/);
  assert.ok(aiMatch, 'aiReviewDialog harus ada');
  const aiHtml = aiMatch[0];
  assert.ok(aiHtml.includes('isOlahNotaReadOnly'), 'Olah Nota harus mendukung mode read-only COMPLETED');
  assert.ok(!aiHtml.includes('formatSiblingRelayLabel(sib, si, aiReviewDlg.siblings.length)'), 'Bar estafet Nota 1/N harus sudah dilepas (Issue #146)');
  assert.ok(aiHtml.includes('openAiReviewPhotoFullscreen()'), 'Foto kiri harus bisa membuka viewer F1');
  assert.ok(aiHtml.includes('olahNotaInfoSummary'), 'Info Nota 1 baris tenang harus ada');
  assert.ok(aiHtml.includes("aiReviewDlg.paymentStatus === 'UNPAID' || aiReviewDlg.paymentStatus === 'PARTIAL'"), 'Jatuh Tempo hanya tampil saat Tempo/Kredit');
  assert.ok(aiHtml.includes('aiReviewDlg.header.show_po_so'), 'No. PO/SO harus terlipat default');
  assert.ok(!aiHtml.includes('clearAiReviewSupplier()'), 'Teks merah Hapus × melayang harus dihapus');
  assert.equal((aiHtml.match(/splitAiReviewDocuments\(\)/g) || []).length, 1, 'Hanya boleh ada 1 tombol Pisah Jadi N Nota');
  assert.ok(aiHtml.includes('data-clarity-mask="true"'), 'Foto & Info Nota harus di-mask untuk Clarity');
});

test('Sesi F3b: Olah Nota atomik B2, combobox tanpa pil/+ Baru, multi-satuan, error 409, estafet Simpan & Lanjut, pensiun dialog kembar', async () => {
  const { readFileSync } = await import('node:fs');
  const html = fs.readFileSync(path.resolve(process.cwd(), 'web/prototype.html'), 'utf8');
  const {
    buildAiCommitPayload,
    formatAiCommitErrorMessage,
    createAiReviewState,
    createReceiptCaptureMethods,
  } = await import('../../web/static/js/receiptCapture.js');

  // (e) Pensiun dialog kembar & keutuhan Olah Nota
  assert.ok(!html.includes('x-ref="purchaseDialog"'), 'purchaseDialog harus sudah dihapus');
  assert.ok(!html.includes('x-ref="supplierTriageDialog"'), 'supplierTriageDialog harus sudah dihapus');
  const aiMatch = html.match(/<dialog[\s\S]*?x-ref="aiReviewDialog"[\s\S]*?<\/dialog>/);
  assert.ok(aiMatch, 'aiReviewDialog harus ada');
  const aiHtml = aiMatch[0];
  assert.ok(!aiHtml.includes('createAiProductFromRow'), 'Tombol + Baru non-atomik harus dihapus dari Olah Nota');
  assert.ok(!aiHtml.includes('row.match_suggestions'), 'Pil saran barang harus dihapus dari Olah Nota');
  assert.ok(aiHtml.includes('Nama Barang di Toko'), 'Combobox Nama Barang di Toko harus ada');
  assert.ok(!aiHtml.includes('Simpan &amp; Lanjut Nota '), 'Tombol estafet Simpan & Lanjut Nota X/N harus sudah dilepas (Issue #146)');
  assert.ok(createReceiptCaptureMethods({ apiClient: {} }).formatAiHardFlagLabel('dokumen_non_standar:SURAT_JALAN').includes('lampirkan foto ini di Faktur lalu hapus draft ini'), 'Banner SURAT_JALAN harus memberi arahan aksi yang jelas');
  assert.ok(aiHtml.includes('Total Bayar Baris (Rp)') && aiHtml.includes('Harga Satuan (Rp)'), '2 kotak sejajar Harga Satuan & Total Bayar Baris harus ada');
  assert.ok(/boleh kosong dulu — atur belakangan lewat filter Belum Dihargai/i.test(aiHtml), 'Keterangan Q1 retail_price=0 harus ada');
  assert.ok(aiHtml.includes('Arsip lama — stok &amp; HPP barang lama tetap aman'), 'Keterangan mode arsip lama harus ada');
  assert.ok(aiHtml.includes('data-clarity-mask="true"'), 'Total Bayar Baris/Modal harus di-mask');
  assert.ok(html.includes('app.css?v=20261230f') && html.includes('app.js?v=20261230f'));

  // (b) Payload commit atomik B2: barang baru inline + multi-satuan + HPP 4 desimal + retail_price=0
  const draft = {
    ...createAiReviewState(),
    purchaseId: 'pur-b2',
    intentMode: 'NEW',
    affectStock: true,
    header: { supplier_id: 'sup-1', invoice_no: 'INV-1', purchase_date: '2026-12-27' },
    items: [
      {
        _key: 'i1',
        raw_name: 'TEPUNG TERIGU BAL',
        product_id: '',
        product_query: 'Tepung Terigu Curah',
        base_unit: 'BAL',
        unit_name: 'BAL',
        rack_location: 'RAK C2',
        qty: 1,
        effective_hpp: 10210.3333,
        use_line_total_for_hpp: true,
        line_total: 10210,
        units: [
          { unit: 'BAL', conversion: '1', retail_price: '0' },
          { unit: 'KG', conversion: '0,25', retail_price: '3.500', wholesale_min_qty: '4', wholesale_price: '3.250' },
        ],
      },
    ],
  };
  const payload = buildAiCommitPayload(draft, '2026-12-27');
  assert.equal(payload.items[0].product_name, 'Tepung Terigu Curah');
  assert.equal(payload.items[0].base_unit, 'BAL');
  assert.equal(payload.items[0].rack_location, 'RAK C2');
  assert.equal(payload.items[0].unit_cost, 10210.3333);
  assert.equal(payload.items[0].use_line_total_for_hpp, true);
  assert.equal(payload.items[0].subtotal, 10210);
  assert.equal(payload.items[0].units[0].retail_price, 0, 'retail_price=0 diizinkan (Q1)');
  assert.equal(payload.items[0].units[1].conversion, 0.25);
  assert.equal(payload.items[0].units[1].wholesale_min_qty, 4);
  assert.equal(payload.items[0].units[1].wholesale_price, 3250);

  // (c) Error 409/403 Bahasa Indonesia
  assert.match(formatAiCommitErrorMessage({ status: 409, code: 'purchase_already_committed' }), /sudah disimpan/i);
  assert.match(formatAiCommitErrorMessage({ status: 409, code: 'unit_has_customer_prices' }), /harga kontrak pelanggan/i);
  assert.match(formatAiCommitErrorMessage({ status: 409, code: 'product_in_active_opname' }), /opname aktif/i);
  assert.match(formatAiCommitErrorMessage({ status: 403 }), /Owner atau Manager/i);

  // (d) Simpan & Lanjut Nota X/N + refresh katalog
  let catalogRefreshed = false;
  let openedNextId = '';
  const methods = createReceiptCaptureMethods({
    apiClient: {
      commitPurchase: async () => ({ purchase: { id: 'pur-1', status: 'COMPLETED' } }),
    },
    normalizeRotationDeg: (d) => d,
    compressImageFile: async () => ({}),
    toLocalDateKey: () => '2026-12-27',
  });
  const ctx = {
    dataSource: 'api',
    purchases: [{ id: 'pur-1', status: 'DRAFT' }],
    aiExtractionsByPurchaseId: {},
    _productsEtag: 'old-etag',
    aiReviewDlg: {
      ...draft,
      purchaseId: 'pur-1',
      siblings: [
        { id: 'pur-1', index: 1, total: 2, supplier_name: 'PT A' },
        { id: 'pur-2', index: 2, total: 2, supplier_name: 'PT B' },
      ],
    },
    _upsertPurchaseLocal() {},
    async syncApiCatalogAndCustomers() { catalogRefreshed = true; },
    async openAiReviewForPurchase(id) { openedNextId = id; },
    closeAiReview() {},
    pushToast() {},
  };
  Object.defineProperty(ctx, 'olahNotaNextSibling', {
    get: Object.getOwnPropertyDescriptor(methods, 'olahNotaNextSibling').get,
  });
  ctx.validateAiReview = methods.validateAiReview.bind(ctx);
  ctx.submitAiReviewCommit = methods.submitAiReviewCommit.bind(ctx);
  await ctx.submitAiReviewCommit({ continueNext: true });
  assert.equal(catalogRefreshed, true, 'Katalog harus di-refresh setelah commit sukses');
  assert.equal(ctx._productsEtag, '');
  assert.equal(openedNextId, 'pur-2', 'Simpan & Lanjut harus membuka sibling berikutnya');
});

test('Patch F3c Final: Daftar Nota, Olah Nota COMPLETED/Draft, 5 Guard UI Lapis 1, Cek Cepat & Edit Barang Desktop', async () => {
  const {
    computeAiReviewTotalDiff,
    countNewCatalogProductsInAiReview,
    findPotentialDuplicatePurchase,
    formatAiCommitErrorMessage,
    createReceiptCaptureMethods,
  } = await import('../../web/static/js/receiptCapture.js');
  const { groupPartyPurchasesByDate } = await import('../../web/static/js/app.js');

  const { readFileSync } = await import('node:fs');
  const html = fs.readFileSync(path.resolve(process.cwd(), 'web/prototype.html'), 'utf8');

  // 1. Daftar Nota Level 2: tanpa tombol Baca Nota (AI), pakai 'nota' bukan 'sesi', tanpa jam 16:00, subtotal harian
  const lvl2Start = html.indexOf('<!-- LEVEL 2: Daftar Nota');
  const lvl2Slice = lvl2Start >= 0 ? html.slice(lvl2Start, lvl2Start + 15000) : '';
  assert.ok(!lvl2Slice.includes('triggerPurchaseAiExtract'), 'Level 2 daftar nota tidak boleh punya tombol Baca Nota (AI)');
  assert.ok(!lvl2Slice.includes("' sesi"), 'Level 2 tidak boleh pakai istilah sesi');
  assert.ok(!lvl2Slice.includes('_timeLabel'), 'Level 2 tidak boleh menampilkan jam import palsu');
  assert.ok(lvl2Slice.includes('dg.totalAmount'), 'Header grup tanggal Level 2 harus menampilkan subtotal harian');

  const dateGroups = groupPartyPurchasesByDate([
    { id: 'p1', purchase_date: '2026-12-18', total_amount: 1450000, created_at: '2026-12-18T09:00:00Z' },
    { id: 'p2', purchase_date: '2026-12-18', total_amount: 395000, created_at: '2026-12-18T09:00:00Z' },
  ]);
  assert.equal(dateGroups.length, 1);
  assert.equal(dateGroups[0].totalAmount, 1845000);
  assert.equal(dateGroups[0].purchases[0]._timeLabel, '');

  // 2. Olah Nota COMPLETED: hidrasi total_amount & items, infoEditing=false, read-only polos, Tandai Lunas & Batalkan Lunas, due_date
  assert.ok(html.includes('Tandai Lunas'), 'Olah Nota COMPLETED belum lunas harus punya tombol Tandai Lunas');
  assert.ok(html.includes('Batalkan Lunas'), 'Olah Nota COMPLETED lunas harus punya Batalkan Lunas');
  assert.ok(html.includes('Catatan arsip tersimpan (rincian barang tidak dicatat)'), 'Empty state arsip COMPLETED harus polos');
  assert.ok(html.includes('Jatuh Tempo'), 'Ringkasan read-only COMPLETED harus menampilkan due_date bila ada');

  let patchedCalls = [];
  const methods = createReceiptCaptureMethods({
    apiClient: {
      updatePurchase: async (id, payload) => {
        patchedCalls.push({ id, payload });
        return { id, ...payload };
      },
      deletePurchasePhoto: async () => ({}),
      triggerPurchaseExtraction: async () => ({ extraction: { status: 'QUEUED' } }),
    },
    normalizeRotationDeg: (d) => d,
    compressImageFile: async () => ({}),
    toLocalDateKey: () => '2026-12-27',
  });

  const hydratedCompleted = methods._hydrateAiReviewFromExtraction.call(
    { suppliers: [], products: [] },
    {
      id: 'pur-done',
      status: 'COMPLETED',
      total_amount: 1450000,
      supplier_name: 'CV. Cahaya Gemilang',
      purchase_date: '2026-12-18',
      due_date: '2026-12-30',
      payment_status: 'UNPAID',
      notes: 'Tempo 14 hari',
      items: [{ product_id: 'prod-1', product_name: 'Gula Pasir', unit_name: 'KG', qty: 10, unit_cost: 15000 }],
    },
    {}
  );
  assert.equal(hydratedCompleted.header.grand_total, 1450000, 'Nominal COMPLETED tidak boleh Rp 0');
  assert.equal(hydratedCompleted.items.length, 1, 'Items COMPLETED harus terhidrasi dari purchase.items');
  assert.equal(hydratedCompleted.activeTab, 'items', 'tab awal harus items');
  assert.equal(hydratedCompleted.header.due_date, '2026-12-30');

  // Pelunasan & Batal Lunas
  const payCtx = {
    dataSource: 'api',
    purchases: [{ id: 'pur-done', payment_status: 'UNPAID', notes: '' }],
    aiReviewDlg: { ...hydratedCompleted, purchaseId: 'pur-done', paymentStatus: 'UNPAID', markPaidNote: 'Transfer BCA' },
    _upsertPurchaseLocal() {},
    pushToast() {},
  };
  await methods.submitAiReviewMarkPaid.call(payCtx);
  assert.equal(payCtx.aiReviewDlg.paymentStatus, 'PAID');
  assert.equal(patchedCalls[0].payload.payment_status, 'PAID');
  await methods.submitAiReviewMarkUnpaid.call(payCtx);
  assert.equal(payCtx.aiReviewDlg.paymentStatus, 'UNPAID');
  assert.equal(patchedCalls[1].payload.payment_status, 'UNPAID');

  // 3. Draft: + Tambah Foto & Hapus Foto + 5 Guard UI Lapis 1
  assert.ok(html.includes('+ Tambah Foto'), 'Draft panel foto harus punya + Tambah Foto');
  assert.ok(html.includes('Hapus Foto'), 'Draft panel foto harus punya Hapus Foto');
  assert.ok(html.includes('Ini foto terakhir — nota akan tersimpan tanpa bukti foto'), 'Peringatan hapus foto terakhir harus ada');

  const diffRes = computeAiReviewTotalDiff({ grand_total: 100000 }, [{ qty: 2, unit_price: 45000, line_discount: 0 }]);
  assert.equal(diffRes.diff, 10000);
  assert.equal(countNewCatalogProductsInAiReview([{ product_id: '' }, { product_id: 'p1' }, { product_id: '' }]), 2);

  const dup = findPotentialDuplicatePurchase(
    [{ id: 'p-old', supplier_id: 'sup-1', supplier_name: 'CV. Kantja', purchase_date: '2026-12-18', total_amount: 395000, invoice_no: '' }],
    { purchaseId: 'p-new', supplier_id: 'sup-1', supplier_name: 'CV. Kantja', purchase_date: '2026-12-18', total_amount: 395000 }
  );
  assert.ok(dup && dup.id === 'p-old', 'Harus mendeteksi nota kembar tanpa nomor');

  const extractCtx = {
    isOlahNotaReadOnly: false,
    isPurchaseAiBusy: () => false,
    aiReviewDlg: { purchaseId: 'p-new', items: [{ raw_name: 'Item 1' }], dirty: true, confirmExtractOpen: false, headerMenuOpen: false },
    confirmAiReviewExtract: () => { throw new Error('Should ask confirmation first'); },
  };
  methods.requestAiReviewExtract.call(extractCtx);
  assert.equal(extractCtx.aiReviewDlg.confirmExtractOpen, true, 'Baca Nota (AI) ulang harus minta konfirmasi bila sudah ada isian');

  assert.match(formatAiCommitErrorMessage({ status: 409 }), /admin lain/i, 'Error 409 harus memakai bahasa toko');

  // 4. quickCheckDialog (+ Grosir adalah <button type="button">) & editProductDialog desktop (productFormUnitMargin)
  const qcStart = html.indexOf('x-ref="quickCheckDialog"');
  const qcEnd = html.indexOf('</dialog>', qcStart);
  const qcSlice = html.slice(qcStart, qcEnd);
  assert.match(qcSlice, /<button[^>]*type="button"[^>]*>\s*<\/button>|<button[^>]*type="button"[^>]*grosir_open[^>]*>/i);

  const epStart = html.indexOf('x-ref="editProductDialog"');
  const epEnd = html.indexOf('</dialog>', epStart);
  const epSlice = html.slice(epStart, epEnd);
  assert.ok(epSlice.includes('productFormUnitMargin(editProductForm, u)'), 'editProductDialog desktop harus menampilkan Modal & Laba via productFormUnitMargin');
});

test('Patch F3c-4bug: judul baris raw_item_name & urutan, subtotal baris pojok kanan, mode Total Bayar Baris, & Total Nota kanan header', async () => {
  const { readFileSync } = await import('node:fs');
  const {
    computeAiRowLineSubtotal,
    computeAiRowEffectiveHpp,
    computeAiReviewTotalDiff,
    buildAiCommitPayload,
    createReceiptCaptureMethods,
  } = await import('../../web/static/js/receiptCapture.js?v=20261230f');
  const html = fs.readFileSync(path.resolve(process.cwd(), 'web/prototype.html'), 'utf8');

  // 1. Hidrasi nama asli nota (raw_item_name/raw_name) tidak jatuh ke 'Baris baru' & jaga urutan asli
  const methods = createReceiptCaptureMethods({
    apiClient: {},
    normalizeRotationDeg: (d) => d,
    compressImageFile: async () => ({}),
    toLocalDateKey: () => '2026-12-27',
  });
  const hydrated = methods._hydrateAiReviewFromExtraction.call(
    { suppliers: [], products: [] },
    {
      id: 'pur-ord',
      status: 'DRAFT',
      total_amount: 1083000,
      items: [
        { raw_item_name: 'Minyak Goreng 2L', unit_name: 'DOS', qty: 3, unit_cost: 165000, subtotal: 495000 },
        { raw_item_name: 'Gula Pasir 5KG', unit_name: 'PCS', qty: 4, unit_cost: 147000, subtotal: 588000 },
      ],
    },
    {}
  );
  assert.equal(hydrated.items.length, 2);
  assert.equal(hydrated.items[0].raw_name, 'Minyak Goreng 2L', 'raw_item_name harus mengisi raw_name agar tidak jadi Baris baru');
  assert.equal(hydrated.items[1].raw_name, 'Gula Pasir 5KG', 'Urutan asli nota harus terjaga');
  assert.equal(hydrated.items[0].line_total, 495000);
  assert.equal(hydrated.items[1].line_total, 588000);

  // 2. Subtotal baris di pojok kanan = qty * unit_cost (atau line_total saat mode total bayar aktif)
  assert.equal(computeAiRowLineSubtotal(hydrated.items[0]), 495000);
  assert.equal(computeAiRowLineSubtotal(hydrated.items[1]), 588000);
  assert.ok(html.includes('computeAiRowLineSubtotal(row)'), 'Pojok kanan baris harus menampilkan subtotal baris');
  assert.ok(html.includes("HPP Rp ' + formatCostInput(row.effective_hpp || 0)"), 'Sub-baris lipatan harus menampilkan HPP efektif polos');

  // 3. Input Total Bayar Baris & Harga Satuan sejajar tanpa checkbox
  assert.ok(html.includes('Total Bayar Baris (Rp)'), 'Harus ada input Total Bayar Baris');
  assert.ok(html.includes('Harga Satuan (Rp)'), 'Harus ada input Harga Satuan');
  assert.ok(html.includes('onAiRowLineTotalInput(row, $event.target.value, $event)'), 'Input Total Bayar Baris harus memanggil onAiRowLineTotalInput');

  const row = { ...hydrated.items[0], _hppDirty: true, use_line_total_for_hpp: false };
  const rowCtx = {
    aiReviewDlg: { header: { grand_total: 1083000, tax_mode: 'NONE' }, items: [row, hydrated.items[1]], dirty: false },
    markAiReviewDirty() { this.aiReviewDlg.dirty = true; },
  };
  rowCtx.recalcAllAiRowsHpp = methods.recalcAllAiRowsHpp.bind(rowCtx);
  rowCtx.onAiRowUseLineTotalToggle = methods.onAiRowUseLineTotalToggle.bind(rowCtx);
  rowCtx.onAiRowLineTotalInput = methods.onAiRowLineTotalInput.bind(rowCtx);
  row.use_line_total_for_hpp = true;
  rowCtx.onAiRowUseLineTotalToggle(row);
  rowCtx.onAiRowLineTotalInput(row, '500000');
  assert.equal(computeAiRowLineSubtotal(row), 500000);
  assert.equal(Math.round(computeAiRowEffectiveHpp(row, rowCtx.aiReviewDlg.header) * 100) / 100, 166666.67);
  assert.equal(computeAiReviewTotalDiff(rowCtx.aiReviewDlg.header, rowCtx.aiReviewDlg.items).itemsTotal, 1088000);
  const payload = buildAiCommitPayload({ ...rowCtx.aiReviewDlg, purchaseId: 'pur-ord', intentMode: 'NEW' }, '2026-12-27');
  assert.equal(payload.items[0].use_line_total_for_hpp, true);
  assert.equal(payload.items[0].subtotal, 500000);

  // 4. Total Nota jelas sejajar mata di panel kanan dekat Simpan & ringkasan bawah daftar barang
  const dlgStart = html.indexOf('x-ref="aiReviewDialog"');
  const dlgEnd = html.indexOf('</dialog>', dlgStart);
  const dlgSlice = html.slice(dlgStart, dlgEnd);
  assert.ok(dlgSlice.includes('>Total Nota</div>'), 'Header kanan dekat Simpan harus menampilkan Total Nota menonjol');
  assert.ok(dlgSlice.includes("'Total Nota: ' + formatRp(aiReviewDisplayTotal)"), 'Ringkasan bawah daftar barang harus menampilkan Total Nota');
  assert.ok(!dlgSlice.includes("+ ' · ' + formatRp(aiReviewDlg.header.grand_total || 0)"), 'Subjudul kiri atas tidak boleh mengulang nominal Total Nota');
  assert.ok(dlgSlice.includes('x-show="!isOlahNotaReadOnly" class="flex flex-wrap items-center justify-between gap-2"'), 'Bar chip filter draft harus tersembunyi saat isOlahNotaReadOnly');
  assert.ok(dlgSlice.includes('x-show="!isOlahNotaReadOnly && !row.product_id"'), 'Badge Belum tertaut harus tersembunyi saat isOlahNotaReadOnly');
  assert.ok(dlgSlice.includes('x-show="!isOlahNotaReadOnly && row.product_id && row.unit_conversion_required"'), 'Badge Isi konversi harus tersembunyi saat isOlahNotaReadOnly');
  assert.ok(dlgSlice.includes('x-show="!isOlahNotaReadOnly" class="text-xs text-[var(--text-muted)]" x-text="aiReviewDlg.activeItemKey === row._key'), 'Panah expand harus tersembunyi saat isOlahNotaReadOnly');
  assert.ok(dlgSlice.includes(':disabled="isOlahNotaReadOnly"'), 'Baris item harus disabled saat isOlahNotaReadOnly');
});

test('Sesi F3c-final: PPN terpisah + Nominal PPN + Hitung 11% & teaser multi-satuan katalog', async () => {
  const html = fs.readFileSync(new URL('../../web/prototype.html', import.meta.url), 'utf8');
  assert.ok(html.includes('app.css?v=20261230f') && html.includes('app.js?v=20261230f'), 'Cache-buster ?v=20261230f harus aktif');

  const {
    createReceiptCaptureMethods,
    computeAiReviewTotalDiff,
    buildAiCommitPayload,
    estimateCatalogUnitConversions,
  } = await import('../../web/static/js/receiptCapture.js?v=20261230f');

  // (A) Input Pajak / PPN sederhana tanpa dropdown 3 opsi + tarif bebas %
  const dlgStart = html.indexOf('x-ref="aiReviewDialog"');
  const dlgEnd = html.indexOf('</dialog>', dlgStart);
  const dlgSlice = html.slice(dlgStart, dlgEnd);
  assert.ok(!dlgSlice.includes('<option value="EXCLUDED">'), 'Dropdown 3 opsi PPN lama harus sudah diganti');
  assert.ok(dlgSlice.includes('Pajak / PPN (Rp)') && dlgSlice.includes('applyAiPpnByRate()'));
  assert.ok(dlgSlice.includes('ikut selisih nota') && dlgSlice.includes('Harga barang di nota sudah kena pajak'));

  const methods = createReceiptCaptureMethods({});
  const ppnCtx = {
    aiReviewDlg: {
      purchaseId: 'pur-ppn',
      intentMode: 'NEW',
      taxMode: 'NONE',
      dirty: false,
      header: {
        tax_mode: 'NONE',
        items_already_gross: false,
        ppn_amount: 0,
        ppn_amount_display: '',
        grand_total: 1110000,
        subtotal_ref: 1000000,
      },
      items: [
        { _key: 'r1', raw_name: 'GULA', product_id: 'p1', unit_name: 'SAK', qty: 1, unit_price: 1000000, line_discount: 0, effective_hpp: 1000000, _hppDirty: false },
      ],
    },
    markAiReviewDirty() { this.aiReviewDlg.dirty = true; },
  };
  ppnCtx.recalcAllAiRowsHpp = methods.recalcAllAiRowsHpp.bind(ppnCtx);
  ppnCtx.setAiTaxMode = methods.setAiTaxMode.bind(ppnCtx);
  ppnCtx.onAiPpnAmountInput = methods.onAiPpnAmountInput.bind(ppnCtx);
  ppnCtx.applyAiPpnByRate = methods.applyAiPpnByRate.bind(ppnCtx);
  ppnCtx.applyAiPpn11Percent = methods.applyAiPpn11Percent.bind(ppnCtx);

  ppnCtx.setAiTaxMode('EXCLUDED');
  ppnCtx.applyAiPpn11Percent();
  assert.equal(ppnCtx.aiReviewDlg.header.ppn_amount, 110000);
  assert.equal(ppnCtx.aiReviewDlg.items[0].effective_hpp, 1110000);

  // Anti selisih palsu: grand_total 1.110.000 == subtotal 1.000.000 + PPN 110.000
  const diffRes = computeAiReviewTotalDiff(ppnCtx.aiReviewDlg.header, ppnCtx.aiReviewDlg.items);
  assert.equal(diffRes.diff, 0);

  // R1/R2: unit_cost tetap 1.110.000 (anti-double-PPN); tax_mode & ppn_amount hanya disimpan ke extra_metadata di backend
  const commitPayload = buildAiCommitPayload(ppnCtx.aiReviewDlg, '2026-12-27');
  assert.equal(commitPayload.items[0].unit_cost, 1110000);
  assert.equal(commitPayload.tax_mode, 'EXCLUDED');
  assert.equal(commitPayload.ppn_amount, 110000);

  // (B) Produk tertaut multi-satuan (BUNGKUS + PAK isi 10)
  const prod = {
    id: 'prod-rokok',
    name: 'ROKOK A',
    base_unit: 'BUNGKUS',
    stock: 42,
    cost_price: 20000,
    units: [
      { unit_name: 'BUNGKUS', conversion_qty: 1, retail_price: 22000 },
      { unit_name: 'PAK', conversion_qty: 10, retail_price: 215000 },
    ],
  };

  const catCtx = {
    products: [prod],
    aiReviewDlg: { dirty: false },
    formatRupiahInput(v) { return Number(String(v).replace(/[^0-9]/g, '') || 0).toLocaleString('id-ID'); },
    formatCostInput(v) { return Number(v || 0).toLocaleString('id-ID'); },
    markAiReviewDirty() { this.aiReviewDlg.dirty = true; },
  };
  for (const fn of [
    '_buildAiUnitOptions',
    '_buildAiItemUnitsFromProduct',
    'selectAiRowProduct',
    'clearAiRowProduct',
    'getAiRowCatalogProduct',
    'getAiRowCatalogSummary',
    'getAiRowBuyConversion',
    'getAiRowBaseUnitHpp',
    'getAiRowUnitLiveModal',
    'getAiRowUnitLiveMargin',
    'formatAiRowConversionTeaser',
    'formatAiRowEffectiveHppSummary',
    'getAiRowOverpricedUnits',
  ]) {
    catCtx[fn] = methods[fn].bind(catCtx);
  }

  const row = {
    _key: 'r-cat',
    raw_name: 'ROKOK A SAK',
    product_id: '',
    product_query: '',
    unit_name: 'SAK',
    unit_options: [],
    units: [],
    unit_conversion: '',
    unit_conversion_required: false,
    unit_conversion_custom: false,
    effective_hpp: 1015000,
    unit_price: 1015000,
  };

  catCtx.selectAiRowProduct(row, { id: prod.id, name: prod.name, _raw: prod });
  assert.equal(row.units.length, 2, 'selectAiRowProduct harus menghidrasi semua satuan eksisting (BUNGKUS + PAK)');
  assert.equal(row.units[0].unit, 'BUNGKUS');
  assert.equal(row.units[1].unit, 'PAK');
  assert.equal(row.unit_conversion_required, true);
  assert.equal(row.unit_conversion, '', 'Tidak boleh auto-fill unit_conversion');

  const summary = catCtx.getAiRowCatalogSummary(row);
  assert.equal(summary.units.length, 2);
  assert.equal(summary.units[1].unit_name, 'PAK');
  assert.equal(summary.units[1].modal, 200000);

  // estimateCatalogUnitConversions (basis cost)
  const estCost = estimateCatalogUnitConversions(1015000, prod);
  assert.equal(estCost.basis, 'cost');
  assert.equal(estCost.entries.length, 2);
  assert.equal(estCost.entries[0].unit_name, 'BUNGKUS');
  assert.equal(estCost.entries[0].approx_qty, 50.8);
  assert.equal(estCost.entries[1].unit_name, 'PAK');
  assert.equal(estCost.entries[1].approx_qty, 5.1);

  const teaserCost = catCtx.formatAiRowConversionTeaser(row);
  assert.ok(teaserCost.includes('Acuan modal lama') && teaserCost.includes('BUNGKUS') && teaserCost.includes('PAK'));

  // Fallback saat cost_price === 0
  const prodNoCost = { ...prod, cost_price: 0 };
  const estRetail = estimateCatalogUnitConversions(1015000, prodNoCost);
  assert.equal(estRetail.basis, 'retail');
  assert.equal(estRetail.entries.length, 2);

  // Saat konversi diisi 50 -> HPP Efektif menampilkan padanan BUNGKUS & PAK
  row.unit_conversion = '50';
  row.unit_conversion_custom = true;
  const hppSummary = catCtx.formatAiRowEffectiveHppSummary(row);
  assert.ok(hppSummary.includes('HPP Efektif:') && hppSummary.includes('BUNGKUS'));
  assert.deepEqual(catCtx.getAiRowOverpricedUnits(row), []);

  // Jika konversi salah ketik jadi 40 (modal BUNGKUS 25.375 > jual 22.000, PAK 253.750 > jual 215.000)
  row.unit_conversion = '40';
  assert.deepEqual(catCtx.getAiRowOverpricedUnits(row), ['BUNGKUS', 'PAK']);

  // Lepas membersihkan referensi katalog & satuan
  catCtx.clearAiRowProduct(row);
  assert.equal(row.product_id, '');
  assert.equal(row.units.length, 0);
});

test('Global numeric sanitizer: sanitizeDecimalText, sanitizeIntegerText & audit prototype.html', async () => {
  const { sanitizeDecimalText, sanitizeIntegerText } = await import('../../web/static/js/app.js?v=20261230f');
  const html = fs.readFileSync(new URL('../../web/prototype.html', import.meta.url), 'utf8');

  // sanitizeDecimalText
  assert.equal(sanitizeDecimalText('350mmm'), '350');
  assert.equal(sanitizeDecimalText('12,5abc'), '12,5');
  assert.equal(sanitizeDecimalText('1.2.3'), '1.23');
  assert.equal(sanitizeDecimalText('-10e5'), '105');
  assert.equal(sanitizeDecimalText('0'), '0');
  assert.equal(sanitizeDecimalText('2,'), '2,');
  assert.equal(sanitizeDecimalText('0.5'), '0.5');

  // sanitizeIntegerText
  assert.equal(sanitizeIntegerText('12pcs'), '12');
  assert.equal(sanitizeIntegerText('2,5'), '25');
  assert.equal(sanitizeIntegerText('-99e+1'), '991');

  // Static check prototype.html
  assert.ok(!html.includes('type="number"'), 'Tidak boleh ada <input type="number"> liar pada form operasional');
  assert.ok(
    html.includes("@input=\"sanitizeDecimalField(row, 'unit_conversion', $event); onAiRowConvInput(row, row.unit_conversion)\""),
    'Input konversi satuan Olah Nota wajib memakai sanitizeDecimalField'
  );
  assert.ok(
    html.includes("@input=\"sanitizeDecimalField(opnameCounts[item.id], 'counted_qty', $event)\""),
    'Input blind count opname wajib memakai sanitizeDecimalField'
  );
});

test('Olah Nota F3c: deriveAiTaxMode, tarif pajak bebas satu-arah, Dasar HPP & mini fixes', async () => {
  const html = fs.readFileSync(new URL('../../web/prototype.html', import.meta.url), 'utf8');
  const {
    deriveAiTaxMode,
    formatAiRowTaxHppNotice,
    formatAiHppBasisSummary,
    createReceiptCaptureMethods,
  } = await import('../../web/static/js/receiptCapture.js?v=20261230f');

  // 1) deriveAiTaxMode
  assert.equal(deriveAiTaxMode(100000, 111000, 0, false), 'NONE');
  assert.equal(deriveAiTaxMode(100000, 100000, 11000, false), 'INCLUDED');
  assert.equal(deriveAiTaxMode(100000, 100004, 11000, false), 'INCLUDED');
  assert.equal(deriveAiTaxMode(100000, 111000, 11000, false), 'EXCLUDED');
  assert.equal(deriveAiTaxMode(100000, 0, 11000, false), 'EXCLUDED');
  assert.equal(deriveAiTaxMode(100000, 111000, 11000, true), 'INCLUDED');

  // 2) Kalkulator tarif bebas (12,4%) + satu-arah (tidak menimpa unit_price/line_total)
  const methods = createReceiptCaptureMethods({});
  const ctx = {
    aiReviewDlg: {
      taxMode: 'NONE',
      dirty: false,
      header: {
        tax_mode: 'NONE',
        items_already_gross: false,
        ppn_amount: 0,
        ppn_amount_display: '',
        ppn_rate_input: '12,4',
        ppn_included_override: false,
        grand_total: 112400,
        subtotal_ref: 100000,
      },
      items: [
        {
          _key: 'r1',
          unit_name: 'PCS',
          qty: 10,
          unit_price: 10000,
          line_total: 100000,
          line_discount: 0,
          effective_hpp: 10000,
          _hppDirty: false,
          units: [{ unit: 'PAK', is_base: true, conversion: '1', retail_price: '0' }],
        },
      ],
    },
    markAiReviewDirty() { this.aiReviewDlg.dirty = true; },
  };
  ctx.recalcAllAiRowsHpp = methods.recalcAllAiRowsHpp.bind(ctx);
  ctx.applyAiPpnByRate = methods.applyAiPpnByRate.bind(ctx);
  ctx.getAiRowBaseUnitName = methods.getAiRowBaseUnitName.bind(ctx);

  ctx.applyAiPpnByRate();
  assert.equal(ctx.aiReviewDlg.header.ppn_amount, 12400);
  assert.equal(ctx.aiReviewDlg.header.tax_mode, 'EXCLUDED');
  assert.equal(ctx.aiReviewDlg.items[0].effective_hpp, 11240);
  // Satu-arah: input user tidak ditimpa
  assert.equal(ctx.aiReviewDlg.items[0].unit_price, 10000);
  assert.equal(ctx.aiReviewDlg.items[0].line_total, 100000);

  // 3) Pemberitahuan HPP pajak & Dasar HPP
  const noticeExcl = formatAiRowTaxHppNotice(ctx.aiReviewDlg.items[0], ctx.aiReviewDlg.header);
  assert.ok(noticeExcl.includes('Setelah pajak jadi Rp 11.240 / PCS'));
  assert.ok(noticeExcl.includes('Rp 10.000 + pajak Rp 1.240'));

  const noticeIncl = formatAiRowTaxHppNotice(ctx.aiReviewDlg.items[0], { tax_mode: 'INCLUDED', ppn_amount: 12400 });
  assert.equal(noticeIncl, 'Sudah termasuk pajak.');

  assert.equal(
    formatAiHppBasisSummary({ tax_mode: 'EXCLUDED', ppn_amount: 12400 }),
    'Modal sudah termasuk pajak Rp 12.400.'
  );
  assert.equal(
    formatAiHppBasisSummary({ tax_mode: 'INCLUDED', ppn_amount: 12400 }),
    'Harga sudah termasuk pajak.'
  );
  assert.equal(
    formatAiHppBasisSummary({ tax_mode: 'NONE', ppn_amount: 0 }),
    'Harga belum termasuk pajak.'
  );

  // 4) Mini fix: label satuan dasar mengikuti radio (•) Dasar aktif
  assert.equal(ctx.getAiRowBaseUnitName(ctx.aiReviewDlg.items[0]), 'PAK');

  // 5) Static checks prototype.html: COMPLETED summary, Laba guard, teaser di atas input
  const dlgStart = html.indexOf('x-ref="aiReviewDialog"');
  const dlgEnd = html.indexOf('</dialog>', dlgStart);
  const dlgSlice = html.slice(dlgStart, dlgEnd);
  assert.ok(dlgSlice.includes("Subtotal ' + aiReviewDlg.items.length + ' baris:"));
  assert.ok(dlgSlice.includes('getAiHppBasisSummary()'));
  assert.ok(dlgSlice.includes("Number(String(u.retail_price ?? '0').replace(/[^0-9]/g, '') || 0) > 0 && getAiRowUnitLiveMargin(row, u) !== null"));
  assert.ok(dlgSlice.includes('getAiRowBaseUnitName(row)'));
  const teaserIdx = dlgSlice.indexOf('formatAiRowConversionTeaser(row)');
  const convInputIdx = dlgSlice.indexOf("sanitizeDecimalField(row, 'unit_conversion', $event)");
  assert.ok(teaserIdx > 0 && convInputIdx > teaserIdx, 'Teaser konversi harus berada di atas input');
});

test('reopen purchase R2: apiClient.reopenPurchase, tax_mode/ppn_amount payload & fallback, selisih jujur, dan alur submitReopenPurchase', async () => {
  const { apiClient: liveApi, ApiError } = await import('../../web/static/js/api.js?v=20261230f');
  const {
    buildAiCommitPayload,
    formatAiHppBasisSummary,
    createAiReviewState,
    createReceiptCaptureMethods,
  } = await import('../../web/static/js/receiptCapture.js?v=20261230f');

  const html = fs.readFileSync(path.resolve(process.cwd(), 'web/prototype.html'), 'utf8');
  assert.ok(html.includes('app.css?v=20261230f') && html.includes('app.js?v=20261230f'), 'Cache-buster ?v=20261230f harus aktif');
  assert.ok(html.includes('Buka Ulang') && html.includes('reopenConfirmOpen'), 'UI Buka Ulang inline harus ada di prototype.html');
  assert.ok(html.includes('Koreksi modal lewat Barang'), 'Petunjuk koreksi modal harus ada pada blok error batch terpakai');

  // 1) apiClient.reopenPurchase: POST + credentials same-origin + preserve code/details on 409
  const origFetch = globalThis.fetch;
  try {
    let seenUrl = '';
    let seenOpts = null;
    globalThis.fetch = async (url, opts) => {
      seenUrl = url;
      seenOpts = opts;
      return new Response(
        JSON.stringify({ purchase: { id: 'p-1', status: 'DRAFT' }, rolled_back_batches: 2, rolled_back_qty: 10 }),
        { status: 200, headers: { 'content-type': 'application/json' } }
      );
    };
    const okRes = await liveApi.reopenPurchase('p/1', 'Koreksi PPN');
    assert.equal(seenUrl, '/api/v1/purchases/p%2F1/reopen');
    assert.equal(seenOpts.method, 'POST');
    assert.equal(seenOpts.credentials, 'same-origin');
    assert.deepEqual(JSON.parse(seenOpts.body), { reason: 'Koreksi PPN' });
    assert.equal(okRes.rolled_back_batches, 2);

    const usedDetails = [
      { batch_id: 'b-1', batch_code: 'B01', product_id: 'pr-1', product_name: 'Minyak 1L', reason: 'terjual sebagian', initial_qty: 10, remaining_qty: 6 },
    ];
    globalThis.fetch = async () => new Response(
      JSON.stringify({ error: 'purchase_batch_already_used', message: 'Batch sudah terpakai', details: usedDetails }),
      { status: 409, headers: { 'content-type': 'application/json' } }
    );
    let caught = null;
    try {
      await liveApi.reopenPurchase('p-1', 'Koreksi PPN');
    } catch (e) {
      caught = e;
    }
    assert.ok(caught instanceof ApiError);
    assert.equal(caught.status, 409);
    assert.equal(caught.code, 'purchase_batch_already_used');
    assert.deepEqual(caught.details, usedDetails);

    // 2) buildAiCommitPayload mengirim tax_mode & ppn_amount
    const payload = buildAiCommitPayload({
      purchaseId: 'p-1',
      extractionId: 'ext-1',
      intentMode: 'NEW',
      header: {
        supplier_id: 'sup-1',
        invoice_no: '202612-SOK0165',
        purchase_date: '2026-12-20',
        tax_mode: 'EXCLUDED',
        ppn_amount: 148676,
      },
      items: [],
    }, '2026-12-27');
    assert.equal(payload.tax_mode, 'EXCLUDED');
    assert.equal(payload.ppn_amount, 148676);

    // 3) formatAiHppBasisSummary: selisih jujur saat COMPLETED tanpa pajak tapi grandTotal !== sumLines
    assert.equal(
      formatAiHppBasisSummary({ tax_mode: 'NONE', ppn_amount: 0, grand_total: 1500000 }, undefined, { sumLines: 1351324 }),
      'Beda Rp 148.676 dari Total Nota (belum jelas pajak/ongkir/diskon).'
    );
    assert.equal(
      formatAiHppBasisSummary({ tax_mode: 'NONE', ppn_amount: 0, grand_total: 100000 }, undefined, { sumLines: 100000 }),
      'Harga belum termasuk pajak.'
    );

    // 4) Hidrasi openAiReviewForPurchase fallback ke purchase.extra_metadata.tax_mode & ppn_amount saat ext kosong
    const methods = createReceiptCaptureMethods({
      apiClient: liveApi,
      toLocalDateKey: () => '2026-12-27',
    });
    const makeCtx = (overrides = {}) => {
      const ctx = {
        dataSource: 'api',
        role: 'OWNER',
        purchases: [],
        suppliers: [],
        products: [],
        aiExtractionsByPurchaseId: {},
        aiReviewDlg: createAiReviewState(),
        openDialog() {},
        closeDialog() {},
        _upsertPurchaseLocal(p) {
          const i = this.purchases.findIndex((r) => r && r.id === p.id);
          if (i >= 0) this.purchases[i] = p;
          else this.purchases.push(p);
        },
        pushToast(msg) { this._toasts.push(msg); },
        _toasts: [],
        _refreshedCatalog: 0,
        _productsEtag: 'etag-1',
        async syncApiCatalogAndCustomers() { this._refreshedCatalog += 1; },
        ...overrides,
      };
      for (const [k, desc] of Object.entries(Object.getOwnPropertyDescriptors(methods))) {
        Object.defineProperty(ctx, k, desc);
      }
      return ctx;
    };

    globalThis.fetch = async (url) => {
      if (String(url).includes('/extraction')) {
        return new Response(JSON.stringify({ extraction: null }), { status: 200, headers: { 'content-type': 'application/json' } });
      }
      if (String(url).endsWith('/purchases/p-legacy')) {
        return new Response(JSON.stringify({
          id: 'p-legacy',
          status: 'COMPLETED',
          committed_at: '2026-12-20T00:00:00Z',
          total_amount: 1500000,
          extra_metadata: { tax_mode: 'EXCLUDED', ppn_amount: 148676 },
          items: [],
          photos: [],
        }), { status: 200, headers: { 'content-type': 'application/json' } });
      }
      return new Response('{}', { status: 200, headers: { 'content-type': 'application/json' } });
    };

    const hydrateCtx = makeCtx({
      purchases: [{
        id: 'p-legacy',
        status: 'COMPLETED',
        committed_at: '2026-12-20T00:00:00Z',
        total_amount: 1500000,
        extra_metadata: { tax_mode: 'EXCLUDED', ppn_amount: 148676 },
        items: [],
        photos: [],
      }],
    });
    await hydrateCtx.openAiReviewForPurchase('p-legacy');
    assert.equal(hydrateCtx.aiReviewDlg.header.tax_mode, 'EXCLUDED');
    assert.equal(hydrateCtx.aiReviewDlg.header.ppn_amount, 148676);
    assert.equal(hydrateCtx.canReopenCurrentPurchase, true);

    hydrateCtx.role = 'STAFF';
    assert.equal(hydrateCtx.canReopenCurrentPurchase, false);

    // 5) submitReopenPurchase: tolak reason < 3
    const reopenCtx = makeCtx({
      role: 'MANAGER',
      purchases: [{ id: 'p-r', status: 'COMPLETED', committed_at: '2026-12-20T00:00:00Z', photos: [] }],
    });
    reopenCtx.aiReviewDlg = {
      ...createAiReviewState(),
      open: true,
      purchaseId: 'p-r',
      purchaseStatus: 'COMPLETED',
      committedAt: '2026-12-20T00:00:00Z',
    };
    reopenCtx.requestReopenPurchase();
    reopenCtx.aiReviewDlg.reopenReason = 'ab';
    await reopenCtx.submitReopenPurchase();
    assert.ok(reopenCtx.aiReviewDlg.reopenError.includes('minimal 3 karakter'));

    // 6) submitReopenPurchase: tampilkan details saat 409 purchase_batch_already_used
    globalThis.fetch = async () => new Response(
      JSON.stringify({ error: 'purchase_batch_already_used', message: 'Batch terpakai', details: usedDetails }),
      { status: 409, headers: { 'content-type': 'application/json' } }
    );
    reopenCtx.aiReviewDlg.reopenReason = 'Koreksi PPN Rp 148.676';
    await reopenCtx.submitReopenPurchase();
    assert.ok(reopenCtx.aiReviewDlg.reopenError.length > 0);
    assert.deepEqual(reopenCtx.aiReviewDlg.reopenUsedDetails, usedDetails);

    // 7) submitReopenPurchase: 200 OK dengan rolled_back_batches > 0 -> pindah Draft + refresh katalog
    globalThis.fetch = async (url, opts) => {
      if (String(url).endsWith('/reopen') && opts?.method === 'POST') {
        return new Response(JSON.stringify({
          purchase: { id: 'p-r', status: 'DRAFT', committed_at: null, payment_status: 'PAID', photos: [] },
          rolled_back_batches: 3,
          rolled_back_qty: 12,
        }), { status: 200, headers: { 'content-type': 'application/json' } });
      }
      if (String(url).includes('/extraction')) {
        return new Response(JSON.stringify({ extraction: null }), { status: 200, headers: { 'content-type': 'application/json' } });
      }
      return new Response(JSON.stringify({ id: 'p-r', status: 'DRAFT', committed_at: null, payment_status: 'PAID', photos: [] }), { status: 200, headers: { 'content-type': 'application/json' } });
    };
    await reopenCtx.submitReopenPurchase();
    assert.equal(reopenCtx.aiReviewDlg.purchaseStatus, 'DRAFT');
    assert.equal(reopenCtx.isOlahNotaReadOnly, false);
    assert.equal(reopenCtx.aiReviewDlg.reopenConfirmOpen, false);
    assert.equal(reopenCtx._refreshedCatalog, 1);
    assert.equal(reopenCtx._productsEtag, '');
    assert.ok(reopenCtx._toasts.some((t) => t.includes('3 batch')));
  } finally {
    globalThis.fetch = origFetch;
  }
});

test('patch pajak edit user: boyo 11%, SOK0165 reset 0%, INCLUDED toggle, applyAiPpnDiff & copy manusiawi', async () => {
  const {
    buildAiCommitPayload,
    createAiReviewState,
    createReceiptCaptureMethods,
  } = await import('../../web/static/js/receiptCapture.js?v=20261230f');

  const html = fs.readFileSync(path.resolve(process.cwd(), 'web/prototype.html'), 'utf8');
  const rcJs = fs.readFileSync(path.resolve(process.cwd(), 'web/static/js/receiptCapture.js'), 'utf8');
  assert.ok(!html.includes('modal tidak ditambah lagi') && !rcJs.includes('modal tidak ditambah lagi'));
  assert.ok(!html.includes('HPP tidak ditambah lagi') && !rcJs.includes('HPP tidak ditambah lagi'));
  assert.ok(!html.includes('Dasar HPP:') && !rcJs.includes('Dasar HPP:'));
  assert.ok(html.includes('Di kertas:') && html.includes('Total barang:'));

  const methods = createReceiptCaptureMethods({ apiClient: {}, toLocalDateKey: () => '2026-12-27' });
  const makeCtx = () => {
    const ctx = {
      dataSource: 'api',
      role: 'OWNER',
      aiReviewDlg: createAiReviewState(),
    };
    for (const [k, desc] of Object.entries(Object.getOwnPropertyDescriptors(methods))) {
      Object.defineProperty(ctx, k, desc);
    }
    return ctx;
  };

  // 1) Nota 2.098.000 (sumLines === paper_grand_total) + user klik Hitung 11% (230.780)
  const ctx = makeCtx();
  ctx.aiReviewDlg.open = true;
  ctx.aiReviewDlg.purchaseId = 'p-boyo';
  ctx.aiReviewDlg.header = {
    ...ctx.aiReviewDlg.header,
    supplier_id: 'sup-1',
    invoice_no: 'HT-001',
    purchase_date: '2026-12-27',
    grand_total: 2098000,
    paper_grand_total: 2098000,
    subtotal_ref: 2098000,
    items_already_gross: true,
    tax_mode: 'NONE',
    tax_user_edited: false,
    ppn_amount: 0,
    ppn_rate_input: '11',
    ppn_included_override: false,
  };
  ctx.aiReviewDlg.items = [
    { _key: 'i1', raw_name: 'boyo 1kg', qty: 1, unit_price: 1015000, line_discount: 0, effective_hpp: 1015000 },
    { _key: 'i2', raw_name: 'barang lain', qty: 1, unit_price: 1083000, line_discount: 0, effective_hpp: 1083000 },
  ];

  ctx.applyAiPpnByRate();
  assert.equal(ctx.aiReviewDlg.header.tax_user_edited, true);
  assert.equal(ctx.aiReviewDlg.header.ppn_amount, 230780);
  assert.equal(ctx.aiReviewDlg.header.tax_mode, 'EXCLUDED');
  assert.equal(ctx.aiReviewDisplayTotal, 2328780);
  assert.equal(ctx.aiReviewDlg.items[0].effective_hpp, 1126650);
  const commitPayload = buildAiCommitPayload(ctx.aiReviewDlg, '2026-12-27');
  assert.equal(commitPayload.grand_total, 2328780);
  assert.equal(commitPayload.total_amount, 2328780);

  // 2) User centang "Harga barang di nota sudah kena pajak" -> INCLUDED
  ctx.aiReviewDlg.header.ppn_included_override = true;
  ctx.onAiPpnIncludedToggle();
  assert.equal(ctx.aiReviewDlg.header.tax_mode, 'INCLUDED');
  assert.equal(ctx.aiReviewDisplayTotal, 2098000);
  assert.equal(ctx.aiReviewDlg.items[0].effective_hpp, 1015000);

  // 3) Nota 202612-SOK0165 + user ketik 0% & klik Hitung
  const sok = makeCtx();
  sok.aiReviewDlg.open = true;
  sok.aiReviewDlg.purchaseId = 'p-sok';
  sok.aiReviewDlg.header = {
    ...sok.aiReviewDlg.header,
    grand_total: 1500276,
    paper_grand_total: 1500276,
    subtotal_ref: 1351600,
    ppn_amount: 148676,
    ppn_included_override: true,
    tax_mode: 'INCLUDED',
    ppn_rate_input: '0',
    tax_user_edited: false,
  };
  sok.aiReviewDlg.items = [
    { _key: 's1', raw_name: 'item sok', qty: 1, unit_price: 1351600, line_discount: 0, effective_hpp: 1351600 },
  ];
  sok.applyAiPpnByRate();
  assert.equal(sok.aiReviewDlg.header.ppn_amount, 0);
  assert.equal(sok.aiReviewDlg.header.tax_mode, 'NONE');
  assert.equal(sok.aiReviewDlg.header.ppn_included_override, false);
  assert.equal(sok.aiReviewDisplayTotal, 1351600);

  // 4) applyAiPpnDiffFromGrandTotal membersihkan ppn_included_override dan hitung ulang HPP + total
  sok.aiReviewDlg.header.ppn_included_override = true;
  sok.applyAiPpnDiffFromGrandTotal();
  assert.equal(sok.aiReviewDlg.header.ppn_included_override, false);
  assert.equal(sok.aiReviewDlg.header.ppn_amount, 148676);
  assert.equal(sok.aiReviewDlg.header.tax_mode, 'EXCLUDED');
  assert.equal(sok.aiReviewDlg.items[0].effective_hpp, 1500276);
  assert.equal(sok.aiReviewDisplayTotal, 1500276);
});

test('patch 7-poin Olah Nota: rumus 26120532, Laba/Impas/Rugi, ribuan/desimal, combobox Satuan, checkbox PPN & 2 kotak sejajar', async () => {
  const html = fs.readFileSync(new URL('../../web/prototype.html', import.meta.url), 'utf8');
  const {
    resolveAiPurchaseUnitConversion,
    isAiPurchaseUnitRegistered,
    formatAiDecimalMoneyInput,
    computeAiDecimalMoneyInputState,
    parseAiNumericInput,
    buildAiCommitPayload,
    createAiReviewState,
    createReceiptCaptureMethods,
  } = await import('../../web/static/js/receiptCapture.js?v=20261230f');
  const receiptCaptureMethods = createReceiptCaptureMethods({ apiClient: {} });
  const { computeMoneyInputState, STORE_UNITS } = await import('../../web/static/js/app.js?v=20261230f');

  // 1. Kasus 26120532: beli 2 PAK total 580.000, Dasar PCS (1), PAK (10)
  const row2612 = {
    _key: 'r-2612',
    product_id: 'prod-2612',
    raw_name: 'KERTAS HVS A4',
    unit_name: 'PAK',
    base_unit: 'PCS',
    qty: 2,
    unit_price: 290000,
    line_total: 580000,
    line_subtotal: 580000,
    effective_hpp: 290000,
    use_line_total_for_hpp: true,
    units: [
      { unit: 'PCS', conversion: '1', is_base: true, retail_price: '32.000' },
      { unit: 'PAK', conversion: '10', is_base: false, retail_price: '320.000' },
      { unit: 'DUS', conversion: '100', is_base: false, retail_price: '' },
    ],
    unit_options: [{ unit_name: 'PCS', conversion: 1 }],
    unit_conversion: '',
    unit_conversion_required: false,
  };
  assert.equal(resolveAiPurchaseUnitConversion(row2612), 10);
  assert.equal(isAiPurchaseUnitRegistered(row2612), true);

  const ctx = {
    products: [],
    storeUnits: STORE_UNITS,
    comboOpen: {},
    comboFilter: {},
    aiReviewDlg: {
      ...createAiReviewState(),
      header: { ...createAiReviewState().header, tax_mode: 'NONE', ppn_amount: 0, grand_total: 580000 },
      items: [row2612],
    },
    markAiReviewDirty() { this.aiReviewDlg.dirty = true; },
    formatCostInput(v) { return Number(v || 0).toLocaleString('id-ID', { maximumFractionDigits: 4 }); },
  };
  for (const fn of [
    'getAiRowBuyConversion', 'getAiRowBaseUnitHpp', 'getAiRowUnitLiveModal', 'getAiRowUnitLiveMargin',
    'getAiRowBaseUnitName', 'formatAiRowEffectiveHppSummary', 'recalcAllAiRowsHpp',
    'onAiRowPriceInput', 'onAiRowLineTotalInput', 'onAiRowUnitChange', 'onAiItemUnitNameChange',
    'aiUnitComboOptions', 'shouldShowAiPpnIncludedOverride',
  ]) {
    ctx[fn] = receiptCaptureMethods[fn].bind(ctx);
  }

  assert.equal(ctx.getAiRowBaseUnitHpp(row2612), 29000);
  assert.equal(ctx.getAiRowUnitLiveModal(row2612, row2612.units[0]), 29000);
  assert.equal(ctx.getAiRowUnitLiveModal(row2612, row2612.units[1]), 290000);
  assert.equal(ctx.getAiRowUnitLiveModal(row2612, row2612.units[2]), 2900000);
  assert.equal(ctx.getAiRowUnitLiveMargin(row2612, row2612.units[0]), 3000);
  assert.equal(ctx.getAiRowUnitLiveMargin(row2612, row2612.units[1]), 30000);
  assert.equal(ctx.getAiRowUnitLiveMargin(row2612, row2612.units[2]), null);
  assert.equal(ctx.formatAiRowEffectiveHppSummary(row2612), 'HPP Efektif: Rp 290.000 / PAK (Rp 29.000 / PCS)');

  const payload = buildAiCommitPayload(ctx.aiReviewDlg, '2026-12-28');
  assert.equal(payload.items[0].unit_conversion, 10);
  assert.equal(payload.items[0].unit_cost, 290000);

  // Arah sebaliknya: beli PCS isi 0.1, dasar PAK isi 1
  const rowRev = {
    unit_name: 'PCS',
    base_unit: 'PAK',
    effective_hpp: 29000,
    units: [
      { unit: 'PAK', conversion: '1', is_base: true, retail_price: '320.000' },
      { unit: 'PCS', conversion: '0,1', is_base: false, retail_price: '32.000' },
    ],
  };
  assert.equal(resolveAiPurchaseUnitConversion(rowRev), 0.1);
  assert.equal(ctx.getAiRowBaseUnitHpp(rowRev), 290000);
  assert.equal(ctx.getAiRowUnitLiveModal(rowRev, rowRev.units[0]), 290000);
  assert.equal(ctx.getAiRowUnitLiveModal(rowRev, rowRev.units[1]), 29000);

  // 2. Laba / Impas / Rugi (termasuk minus) dan kosong/0
  assert.equal(ctx.getAiRowUnitLiveMargin(row2612, { conversion: '1', retail_price: '29.000' }), 0);
  assert.equal(ctx.getAiRowUnitLiveMargin(row2612, { conversion: '1', retail_price: '25.000' }), -4000);
  assert.equal(ctx.getAiRowUnitLiveMargin(row2612, { conversion: '1', retail_price: '0' }), null);
  assert.ok(html.includes('· Rugi: -Rp ') && html.includes('· Impas: Rp 0') && html.includes('· Laba: Rp '));

  // 3. Format ribuan & desimal Harga Satuan tidak merusak 24,48
  assert.equal(computeMoneyInputState('580000', 6, 'insertText').value, '580.000');
  assert.equal(computeMoneyInputState('32000', 5, 'insertText').value, '32.000');
  assert.equal(computeMoneyInputState('320000', 6, 'insertText').value, '320.000');
  assert.equal(formatAiDecimalMoneyInput('24,48'), '24,48');
  assert.equal(formatAiDecimalMoneyInput('290000'), '290.000');
  assert.equal(computeAiDecimalMoneyInputState('24,48', 5, 'insertText').value, '24,48');
  assert.equal(parseAiNumericInput('24,48'), 24.48);
  assert.equal(parseAiNumericInput('580.000'), 580000);
  assert.equal(parseAiNumericInput('32.000'), 32000);
  assert.equal(parseAiNumericInput('320.000'), 320000);

  // 4. Combobox Satuan Olah Nota: preset + katalog, filter, satuan baru, pilih PAK cocokkan PAK (10)
  const optsAll = ctx.aiUnitComboOptions('ai-unit-buy-r-2612', row2612);
  assert.equal(optsAll[0], 'PCS');
  assert.equal(optsAll[1], 'PAK');
  ctx.comboFilter['ai-unit-buy-r-2612'] = 'pak';
  assert.ok(ctx.aiUnitComboOptions('ai-unit-buy-r-2612', row2612).includes('PAK'));
  ctx.onAiRowUnitChange(row2612, 'BKS_BARU');
  assert.equal(row2612.unit_name, 'BKS_BARU');
  assert.equal(row2612.unit_conversion_required, true);
  ctx.onAiRowUnitChange(row2612, 'PAK');
  assert.equal(row2612.unit_conversion_required, false);
  assert.equal(resolveAiPurchaseUnitConversion(row2612), 10);

  // 5. Checkbox Harga barang di nota sudah kena pajak tetap tampil saat ppn_amount > 0 && tax_mode === 'INCLUDED'
  ctx.aiReviewDlg.header.ppn_amount = 58000;
  ctx.aiReviewDlg.header.tax_mode = 'INCLUDED';
  ctx.aiReviewDlg.header.grand_total = 580000;
  assert.equal(ctx.shouldShowAiPpnIncludedOverride(), true);

  // 6. Edit 2 arah Harga Satuan <-> Total Bayar Baris tanpa checkbox
  assert.ok(!html.includes('Hitung HPP dari Total Bayar Baris'), 'Checkbox Hitung HPP dari Total Bayar Baris harus dihapus');
  assert.ok(!html.includes('Jual (0=Cek)'), 'Placeholder Jual (0=Cek) harus diganti');
  ctx.onAiRowPriceInput(row2612, '300000', null);
  assert.equal(row2612.use_line_total_for_hpp, false);
  assert.equal(row2612.unit_price, 300000);
  assert.equal(row2612.line_total, 600000);
  assert.equal(row2612.line_total_display, '600.000');

  ctx.onAiRowLineTotalInput(row2612, '580000', null);
  assert.equal(row2612.use_line_total_for_hpp, true);
  assert.equal(row2612.line_total, 580000);
  assert.equal(row2612.line_total_display, '580.000');
  assert.equal(row2612.unit_price, 290000);
});

test('Paket A: mobile tab order, hapus Ubah info nota, Alpine syntax clean, computeClampedPan & computeMagnifierProjection', async () => {
  const {
    computeClampedPan,
    computeMagnifierProjection,
  } = await import('../../web/static/js/receiptCapture.js?v=20261230f');

  // 1. computeClampedPan: nota portrait tinggi pada zoom = 2 (0° dan 90°/270°), serta zoom = 1 -> pan 0
  const z1 = computeClampedPan(400, 600, 200, 600, 1, 0, 120, -180);
  assert.equal(z1.panX, 0);
  assert.equal(z1.panY, 0);
  assert.equal(z1.maxPanX, 0);
  assert.equal(z1.maxPanY, 0);

  const z2Portrait = computeClampedPan(400, 600, 200, 600, 2, 0, 999, 999);
  assert.equal(z2Portrait.maxPanX, 0);
  assert.equal(z2Portrait.maxPanY, 300);
  assert.equal(z2Portrait.panX, 0);
  assert.equal(z2Portrait.panY, 300);

  const z2PortraitTop = computeClampedPan(400, 600, 200, 600, 2, 0, -999, -999);
  assert.equal(z2PortraitTop.panY, -300);

  const z2Rot90 = computeClampedPan(400, 600, 133.33, 400, 2, 90, 999, 999);
  assert.equal(z2Rot90.maxPanX, 200);
  assert.equal(z2Rot90.maxPanY, 0);
  assert.equal(z2Rot90.panX, 200);
  assert.equal(z2Rot90.panY, 0);

  const z2Rot270 = computeClampedPan(400, 600, 133.33, 400, 2, 270, -999, 50);
  assert.equal(z2Rot270.panX, -200);
  assert.equal(z2Rot270.panY, 0);

  // 2. computeMagnifierProjection: 0°, 90°, 180°, 270° (center & tepi clamped tanpa ruang kosong)
  for (const deg of [0, 90, 180, 270]) {
    const center = computeMagnifierProjection({
      visW: 300,
      visH: 500,
      cursorX: 150,
      cursorY: 250,
      boxW: 340,
      boxH: 340,
      zoomFactor: 2.5,
      rotationDeg: deg,
    });
    assert.equal(center.rotationDeg, deg);
    assert.equal(center.rawW, deg === 90 || deg === 270 ? 500 : 300);
    assert.equal(center.rawH, deg === 90 || deg === 270 ? 300 : 500);
    assert.equal(center.tx, 340 / 2 - 150 * 2.5);
    assert.equal(center.ty, 340 / 2 - 250 * 2.5);

    const topLeft = computeMagnifierProjection({
      visW: 300,
      visH: 500,
      cursorX: 0,
      cursorY: 0,
      boxW: 340,
      boxH: 340,
      zoomFactor: 2.5,
      rotationDeg: deg,
    });
    assert.equal(topLeft.lensLeft, 0);
    assert.equal(topLeft.lensTop, 0);
    assert.equal(topLeft.tx, 0);
    assert.equal(topLeft.ty, 0);

    const bottomRight = computeMagnifierProjection({
      visW: 300,
      visH: 500,
      cursorX: 300,
      cursorY: 500,
      boxW: 340,
      boxH: 340,
      zoomFactor: 2.5,
      rotationDeg: deg,
    });
    assert.equal(bottomRight.tx, 340 - 300 * 2.5);
    assert.equal(bottomRight.ty, 340 - 500 * 2.5);
  }

  // 3. Cek statis web/prototype.html
  const html = fs.readFileSync(path.join(process.cwd(), 'web/prototype.html'), 'utf8');
  assert.ok(!html.includes('Ubah info nota'), 'Tombol Ubah info nota harus dihapus');
  assert.ok(!html.includes('Selesai ubah'), 'Tombol Selesai ubah harus dihapus');

  const dlgStart = html.indexOf('x-ref="aiReviewDialog"');
  const dlgEnd = html.indexOf('</dialog>', dlgStart);
  assert.ok(dlgStart > 0 && dlgEnd > dlgStart, 'Blok aiReviewDialog harus ditemukan');
  const dlgHtml = html.slice(dlgStart, dlgEnd);

  // Urutan mobile: panel kanan (berisi ringkasan + tab Barang | Info Nota | Foto) memiliki order-1, panel foto memiliki order-2
  assert.ok(dlgHtml.includes('order-2 relative min-h-0 flex-col'), 'Panel foto mobile harus order-2');
  assert.ok(dlgHtml.includes('order-1 flex min-h-0 flex-col lg:order-2'), 'Panel tab/form mobile harus order-1 di atas foto');

  // Tidak ada unescaped backslash-quote atau newline literal di atribut Alpine aiReviewDialog
  const attrRe = /\b(x-text|@click|:class)="([^"]*)"/g;
  let m;
  while ((m = attrRe.exec(dlgHtml)) !== null) {
    const val = m[2];
    assert.ok(!val.includes('\\"'), `Atribut ${m[1]} tidak boleh mengandung \\" mentah di HTML`);
    assert.ok(!/'[^']*\n/.test(val), `Atribut ${m[1]} tidak boleh mengandung newline di dalam string kutip tunggal`);
  }
});

test('Issue #132: auto-trigger AI Vision setelah Simpan foto baru & auto-refresh saat READY_REVIEW', async () => {
  const { createReceiptCaptureMethods, createReceiptViewerState, createAiReviewState } = await import('../../web/static/js/receiptCapture.js?v=20261230f');
  const html = fs.readFileSync(path.join(process.cwd(), 'web/prototype.html'), 'utf8');
  const appJs = fs.readFileSync(path.join(process.cwd(), 'web/static/js/app.js'), 'utf8');
  assert.ok(html.includes('app.js?v=20261230f'), 'Cache-buster app.js harus ?v=20261230f');
  assert.ok(appJs.includes('receiptCapture.js?v=20261230f'), 'Cache-buster receiptCapture.js harus ?v=20261230f');

  const triggeredIds = [];
  let loadListCalls = 0;
  let extFetchCount = 0;
  const toasts = [];
  const postSplitPurchase = {
    id: 'pur-132',
    status: 'DRAFT',
    payment_status: 'UNPAID',
    supplier_id: 'sup-srikandi',
    photos: [{ id: 'ph-1', photo_url: '/media/1.webp', page_order: 1, rotation_deg: 0 }],
    siblings: [
      { id: 'pur-132', index: 1, total: 2, supplier_name: 'PT. SRIKANDI' },
      { id: 'pur-133', index: 2, total: 2, supplier_name: 'PT. SRIKANDI' },
    ],
  };

  const methods = createReceiptCaptureMethods({
    apiClient: {
      createPurchase: async () => ({ id: 'pur-132', status: 'DRAFT', photos: [] }),
      addPurchasePhoto: async () => ({ id: 'ph-1', photo_url: '/media/1.webp', rotation_deg: 0 }),
      updatePurchasePhoto: async () => ({}),
      deletePurchasePhoto: async () => ({}),
      updatePurchase: async () => ({ id: 'pur-132', status: 'DRAFT' }),
      triggerPurchaseExtraction: async (id) => {
        triggeredIds.push(id);
        return { extraction: { id: 'ext-132', status: 'QUEUED' } };
      },
      getPurchase: async () => postSplitPurchase,
      getLatestPurchaseExtraction: async () => {
        extFetchCount += 1;
        return { extraction: { id: 'ext-132', status: 'READY_REVIEW', documents_json: [{ invoice_number: 'SKU1-1' }] } };
      },
    },
    compressImageToWebp: async (f) => ({ blob: f, label: 'nota.webp' }),
    revokeBlobUrl: () => {},
    normalizeRotationDeg: (d) => ((Number(d) || 0) % 360 + 360) % 360,
    clampViewerZoom: (z) => Math.max(1, Math.min(4, z)),
    computeReceiptFitScale: () => 1,
    buildPhotoPatchPayload: (p) => p,
    PURCHASE_DOC_TYPE_OPTIONS: [{ value: 'AUTO', label: 'Otomatis' }],
    MAX_RECEIPT_BYTES: 2_000_000,
    toLocalDateKey: () => '2026-12-28',
  });

  const ctx = {
    ...methods,
    dataSource: 'api',
    purchases: [],
    suppliers: [{ id: 'sup-srikandi', name: 'PT. SRIKANDI' }],
    aiExtractionsByPurchaseId: {},
    receiptStickyExpenseCategory: 'UNSET',
    receiptStickyAffectStock: true,
    receiptViewerDlg: {
      ...createReceiptViewerState(),
      open: true,
      mode: 'draft',
      supplierId: 'sup-srikandi',
      photos: [{ id: '', _localId: 'd1', _file: new Blob([new Uint8Array(16)], { type: 'image/webp' }), _isBlobUrl: false, photo_url: 'blob:1', rotation_deg: 0 }],
    },
    aiReviewDlg: {
      ...createAiReviewState(),
      open: true,
      purchaseId: 'pur-132',
      activeTab: 'photos',
      photos: [
        { id: 'ph-1', photo_url: '/1.webp' },
        { id: 'ph-2', photo_url: '/2.webp' },
        { id: 'ph-3', photo_url: '/3.webp' },
        { id: 'ph-4', photo_url: '/4.webp' },
      ],
    },
    openDialog: () => {},
    closeDialog: () => {},
    pushToast: (msg) => toasts.push(msg),
    _upsertPurchaseLocal: (p) => { ctx.purchases = [p]; },
    loadPurchasesModule: async (force) => { if (force) loadListCalls += 1; },
    _hydrateAiReviewFromExtraction: (purchase, ext) => ({
      ...createAiReviewState(),
      open: true,
      purchaseId: purchase.id,
      status: ext?.status || 'READY_REVIEW',
      photos: Array.isArray(purchase.photos) ? purchase.photos : [],
    }),
    $nextTick: (fn) => fn(),
  };

  // 1. Save with new photo -> auto-triggers AI Vision
  await ctx.saveReceiptViewerChanges();
  await new Promise((r) => setTimeout(r, 0));
  if (ctx._aiPollTimers?.['pur-132']) {
    clearTimeout(ctx._aiPollTimers['pur-132']);
    delete ctx._aiPollTimers['pur-132'];
  }
  assert.deepEqual(triggeredIds, ['pur-132'], 'Harus auto-trigger AI Vision setelah Simpan foto baru');

  // 2. Save metadata-only on existing photo -> must NOT re-trigger AI Vision
  ctx.receiptViewerDlg = {
    ...createReceiptViewerState(),
    open: true,
    mode: 'existing',
    purchaseId: 'pur-132',
    photos: [{ id: 'ph-1', _localId: 'e1', photo_url: '/media/1.webp', rotation_deg: 90, _dirtyMeta: true }],
  };
  await ctx.saveReceiptViewerChanges();
  assert.deepEqual(triggeredIds, ['pur-132'], 'Edit metadata saja tidak boleh memicu AI Vision ulang');

  // 3. Auto-refresh saat READY_REVIEW menurunkan Foto (4) -> Foto (1) & memuat siblings
  ctx.receiptViewerDlg = {
    ...createReceiptViewerState(),
    open: true,
    mode: 'existing',
    purchaseId: 'pur-132',
    photos: [
      { id: 'ph-1', photo_url: '/1.webp', rotation_deg: 0 },
      { id: 'ph-2', photo_url: '/2.webp', rotation_deg: 0 },
    ],
  };
  await ctx._refreshPurchaseAfterAiDone('pur-132', {
    id: 'ext-132',
    status: 'READY_REVIEW',
    documents_json: [{ invoice_number: 'A' }, { invoice_number: 'B' }],
  });
  assert.equal(loadListCalls, 1, 'Harus memanggil loadPurchasesModule(true)');
  assert.equal(extFetchCount, 1, 'Harus re-fetch extraction terbaru sesudah auto-split');
  assert.equal(ctx.aiReviewDlg.photos.length, 1, 'aiReviewDlg.photos harus langsung turun jadi 1');
  assert.equal(ctx.aiReviewDlg.activeTab, 'photos', 'Tab aktif user harus dipertahankan');
  assert.equal(ctx.aiReviewDlg.siblings.length, 2, 'Siblings hasil auto-split harus langsung tampil');
  assert.equal(ctx.receiptViewerDlg.photos.length, 1, 'receiptViewerDlg.photos harus ikut ter-refresh');
  assert.ok(toasts.some((t) => t.includes('terpisah jadi 2 nota')), 'Harus menampilkan toast hasil auto-split');
});

test('buildNotaQueue memfilter foto & non-COMPLETED, mengurutkan tanggal DESC, READY_REVIEW dulu, siblings berurutan, future paling bawah, dan skippedIds', () => {
  const todayIso = '2026-12-28';
  const purchases = [
    { id: 'done-1', status: 'COMPLETED', purchase_date: '2026-12-28', receipt_photo_url: '/done.webp', extraction_status: 'READY_REVIEW' },
    { id: 'no-photo', status: 'DRAFT', purchase_date: '2026-12-28', receipt_photo_url: '', photos: [], photo_count: 0 },
    { id: 'future-1', status: 'DRAFT', purchase_date: '2027-01-05', photo_count: 1, extraction_status: 'READY_REVIEW' },
    { id: 'empty-date', status: 'DRAFT', purchase_date: '', photos: [{ photo_url: '/e.webp' }], extraction_status: 'NONE' },
    { id: 'old-ai', status: 'DRAFT', purchase_date: '2026-12-20', receipt_photo_url: '/old.webp', extraction_status: 'READY_REVIEW' },
    { id: 'today-raw', status: 'NEEDS_SUPPLIER', purchase_date: '2026-12-28', receipt_photo_url: '/t-raw.webp', extraction_status: 'NONE' },
    { id: 'today-ai', status: 'DRAFT', purchase_date: '2026-12-28', receipt_photo_url: '/t-ai.webp', extraction_status: 'READY_REVIEW' },
    {
      id: 'sib-2',
      parent_purchase_id: 'sib-1',
      status: 'DRAFT',
      purchase_date: '2026-12-25',
      receipt_photo_url: '/s2.webp',
      extraction_status: 'NONE',
      siblings: [
        { id: 'sib-1', index: 1, total: 2 },
        { id: 'sib-2', index: 2, total: 2 },
      ],
    },
    {
      id: 'sib-1',
      status: 'DRAFT',
      purchase_date: '2026-12-25',
      receipt_photo_url: '/s1.webp',
      extraction_status: 'READY_REVIEW',
      siblings: [
        { id: 'sib-1', index: 1, total: 2 },
        { id: 'sib-2', index: 2, total: 2 },
      ],
    },
  ];

  const queue = buildNotaQueue(purchases, { todayIso, skippedIds: [] });
  assert.deepEqual(
    queue.map((p) => p.id),
    ['today-ai', 'today-raw', 'sib-1', 'sib-2', 'old-ai', 'empty-date', 'future-1'],
  );
  assert.equal(queue.find((p) => p.id === 'future-1').isFutureDate, true);
  assert.equal(queue.find((p) => p.id === 'today-ai').isFutureDate, false);

  // Skip nota teratas -> geser ke paling belakang, sisanya tetap terurut
  const afterSkip = buildNotaQueue(purchases, { todayIso, skippedIds: ['today-ai'] });
  assert.equal(afterSkip[0].id, 'today-raw');
  assert.equal(afterSkip[afterSkip.length - 1].id, 'today-ai');

  // Key per tenant & tanggal (otomatis reset beda tanggal)
  assert.equal(notaSkipStorageKey('toko-a', '2026-12-28'), 'serambi_nota_skip_toko-a_2026-12-28');
  assert.notEqual(notaSkipStorageKey('toko-a', '2026-12-28'), notaSkipStorageKey('toko-a', '2026-12-29'));

  // Label tanggal ringkas
  assert.equal(formatNotaQueueDate('2026-12-28', todayIso, false), 'Hari ini');
  assert.equal(formatNotaQueueDate('2026-12-27', todayIso, false), 'Kemarin');
  assert.equal(formatNotaQueueDate('2027-01-05', todayIso, true), 'Cek tgl');
});

test('web/prototype.html memiliki kartu Cicil Olah Nota sesuai spesifikasi default polos', async () => {
  const fs = await import('node:fs');
  const html = fs.readFileSync(new URL('../../web/prototype.html', import.meta.url), 'utf8');
  assert.ok(html.includes("role === 'OWNER' || role === 'MANAGER'"), 'Harus ada role guard OWNER / MANAGER');
  assert.ok(html.includes('data-cicil-olah-nota'), 'Harus ada kartu Cicil Olah Nota');
  assert.ok(html.includes('Semua nota berfoto sudah beres'), 'Harus ada empty state tenang');
  assert.ok(html.includes('Kerjakan') && html.includes('Lewati'), 'Harus ada tombol Kerjakan dan Lewati');
  assert.ok(html.includes('data-clarity-mask="true"'), 'Thumbnail/nominal wajib dimask');
  assert.ok(html.includes("aiReviewDlg.queueMode === 'beranda'"), 'Harus ada tombol Lewati mode estafet di Olah Nota');
  assert.ok(html.includes('?v=20261230f'), 'Cache-buster harus naik ke ?v=20261230f');
});

test('Issue #138 Tier 1: Reopen hydration, Catat tanpa foto, Unit Dasar/Hapus, Tambah/Hapus Foto, & Hapus Draft Nota', async () => {
  const {
    createReceiptCaptureMethods,
    createAiReviewState,
    buildAiCommitPayload,
  } = await import('../../web/static/js/receiptCapture.js?v=20261230f');
  const html = fs.readFileSync(path.join(process.cwd(), 'web/prototype.html'), 'utf8');
  assert.ok(html.includes('requestDeleteAiReviewDraft()'), 'Harus ada tombol Hapus Draft Nota di menu header');
  assert.ok(html.includes('confirmDeleteAiReviewDraft()'), 'Harus ada bar konfirmasi inline Hapus Draft Nota');
  assert.ok(html.includes('isOlahNotaReadOnly || Boolean(row.product_id)'), 'Radio Dasar harus dikunci pada produk katalog existing');

  let createCalls = 0;
  let commitCalls = 0;
  let uploadedFieldName = '';
  let clearedLegacyUrl = null;
  let deletedPurchaseId = '';
  const toasts = [];

  const methods = createReceiptCaptureMethods({
    apiClient: {
      createPurchase: async (p) => {
        createCalls += 1;
        return { id: 'pur-manual-1', status: 'DRAFT', ...p, photos: [], items: [] };
      },
      commitPurchase: async (id, payload) => {
        commitCalls += 1;
        return { purchase: { id, status: 'COMPLETED', items: payload.items || [] } };
      },
      addPurchasePhoto: async (_id, fd) => {
        uploadedFieldName = fd.has('file') ? 'file' : (fd.has('photo') ? 'photo' : '');
        return { id: 'ph-new', photo_url: '/media/new.webp', rotation_deg: 0 };
      },
      deletePurchasePhoto: async () => ({}),
      updatePurchase: async (_id, patch) => {
        if (patch && Object.prototype.hasOwnProperty.call(patch, 'receipt_photo_url')) {
          clearedLegacyUrl = patch.receipt_photo_url;
        }
        return { id: _id, ...patch };
      },
      deletePurchase: async (id) => {
        deletedPurchaseId = id;
        return null;
      },
    },
    compressImageToWebp: async (f) => ({ blob: f, label: 'nota.webp' }),
    revokeBlobUrl: () => {},
    normalizeRotationDeg: (d) => ((Number(d) || 0) % 360 + 360) % 360,
    clampViewerZoom: (z) => Math.max(1, Math.min(4, z)),
    computeReceiptFitScale: () => 1,
    buildPhotoPatchPayload: (p) => p,
    PURCHASE_DOC_TYPE_OPTIONS: [{ value: 'AUTO', label: 'Otomatis' }],
    MAX_RECEIPT_BYTES: 2_000_000,
    toLocalDateKey: () => '2026-12-28',
  });

  const ctx = {
    ...methods,
    dataSource: 'api',
    purchases: [],
    suppliers: [{ id: 'sup-1', name: 'PT Sumber', is_active: true }],
    products: [{ id: 'prod-1', name: 'Gula Pasir 1kg', base_unit: 'KG', cost_price: 14000, units: [{ unit_name: 'KG', conversion_qty: 1, retail_price: 16000 }, { unit_name: 'BAL', conversion_qty: 15, retail_price: 230000 }] }],
    aiExtractionsByPurchaseId: {},
    aiReviewDlg: createAiReviewState(),
    openDialog: () => {},
    closeDialog: () => {},
    pushToast: (m) => toasts.push(m),
    _upsertPurchaseLocal: (p) => { ctx.purchases = [p, ...ctx.purchases.filter((x) => x.id !== p.id)]; },
    syncApiCatalogAndCustomers: async () => {},
    $nextTick: (fn) => fn(),
  };

  // Bug #1: Reopen hydration harus memprioritaskan purchase.items & header DB, BUKAN mentahan OCR AI
  const hydrated = ctx._hydrateAiReviewFromExtraction(
    {
      id: 'pur-reopen',
      status: 'DRAFT',
      supplier_id: 'sup-1',
      invoice_no: 'INV-OWNER-FIXED',
      purchase_date: '2026-12-26',
      total_amount: 140000,
      items: [{ product_id: 'prod-1', raw_item_name: 'GULA PASIR OWNER', unit_name: 'KG', qty: 10, unit_cost: 14000, subtotal: 140000 }],
    },
    {
      id: 'ext-old',
      status: 'READY_REVIEW',
      grand_total: 999999,
      extracted_json: {
        invoice_number: 'INV-OCR-WRONG',
        purchase_date: '2026-12-01',
        items: [{ raw_name: 'SALAH BACA OCR', qty: 99, unit_price: 9999, line_subtotal: 989901 }],
      },
    }
  );
  assert.equal(hydrated.header.invoice_no, 'INV-OWNER-FIXED', 'Header reopen harus mempertahankan nomor faktur yang sudah diedit');
  assert.equal(hydrated.header.purchase_date, '2026-12-26', 'Tanggal reopen harus mempertahankan tanggal DB');
  assert.equal(hydrated.header.grand_total, 140000, 'Total reopen harus mempertahankan total DB');
  assert.equal(hydrated.items.length, 1);
  assert.equal(hydrated.items[0].raw_name, 'GULA PASIR OWNER', 'Item reopen tidak boleh ketimpa mentahan OCR AI');
  assert.equal(hydrated.items[0].product_id, 'prod-1');

  // Bug #2: Catat tanpa foto harus otomatis membuat draft lalu commit saat Simpan
  ctx.openManualOlahNota();
  assert.equal(ctx.aiReviewDlg.header.purchase_date, '2026-12-28', 'Catat tanpa foto harus prefill tanggal hari ini');
  ctx.aiReviewDlg.items = [{
    _key: 'r1', raw_name: 'Mentega 1kg', product_id: '', product_query: 'Mentega 1kg',
    unit_name: 'KG', base_unit: 'KG', qty: 2, unit_price: 20000, effective_hpp: 20000,
    units: [{ unit: 'KG', conversion: '1', retail_price: '25.000', is_base: true }],
  }];
  await ctx.submitAiReviewCommit();
  assert.equal(createCalls, 1, 'Catat tanpa foto harus memanggil createPurchase otomatis');
  assert.equal(commitCalls, 1, 'Catat tanpa foto harus lanjut memanggil commitPurchase');

  // Bug #4: Hapus satuan set replace_units=true, dan Dasar dikunci untuk produk existing
  const existingRow = {
    _key: 'u1', product_id: 'prod-1', unit_name: 'KG', base_unit: 'KG', qty: 1, unit_price: 14000, effective_hpp: 14000,
    units: [
      { unit: 'KG', conversion: '1', retail_price: '16.000', is_base: true },
      { unit: 'BAL', conversion: '15', retail_price: '230.000', is_base: false },
    ],
  };
  ctx.setAiItemBaseUnit(existingRow, 1);
  assert.equal(existingRow.units[0].is_base, true, 'Produk existing tidak boleh ganti satuan dasar di Olah Nota');
  ctx.removeAiItemUnitRow(existingRow, 0);
  assert.equal(existingRow.units.length, 2, 'Satuan dasar produk existing tidak boleh dihapus');
  ctx.removeAiItemUnitRow(existingRow, 1);
  assert.equal(existingRow.units.length, 1, 'Satuan non-dasar harus bisa dihapus');
  assert.equal(existingRow.replace_units, true, 'removeAiItemUnitRow wajib set replace_units=true');
  const newPayload = buildAiCommitPayload({
    purchaseId: 'pur-x', intentMode: 'NEW', header: { purchase_date: '2026-12-28' },
    items: [existingRow],
  }, '2026-12-28');
  assert.equal(newPayload.items[0].replace_units, true);
  assert.equal(newPayload.items[0].units[0].is_base, true);

  // Bug #5: + Tambah Foto kirim field 'file', Hapus Foto legacy clear receipt_photo_url, & Hapus Draft Nota
  ctx.aiReviewDlg = {
    ...createAiReviewState(),
    open: true,
    purchaseId: 'pur-photo-1',
    purchaseStatus: 'DRAFT',
    photos: [{ id: '', photo_url: '/media/legacy.webp', rotation_deg: 0 }],
    activePhotoIndex: 0,
  };
  ctx.purchases = [{ id: 'pur-photo-1', status: 'DRAFT', photos: ctx.aiReviewDlg.photos, receipt_photo_url: '/media/legacy.webp' }];
  await ctx.confirmDeleteAiReviewPhoto();
  assert.equal(clearedLegacyUrl, '', 'Hapus foto legacy tanpa id harus clear receipt_photo_url via PATCH');
  assert.equal(ctx.aiReviewDlg.photos.length, 0);

  await ctx.addPhotosToAiReview([new Blob([new Uint8Array(16)], { type: 'image/webp' })]);
  assert.equal(uploadedFieldName, 'file', 'addPhotosToAiReview wajib kirim field FormData "file"');
  assert.equal(ctx.aiReviewDlg.photos.length, 1);

  await ctx.confirmDeleteAiReviewDraft();
  assert.equal(deletedPurchaseId, 'pur-photo-1', 'confirmDeleteAiReviewDraft harus panggil apiClient.deletePurchase');
  assert.equal(ctx.purchases.some((p) => p.id === 'pur-photo-1'), false, 'Draft terhapus harus hilang dari state lokal');
});

test('Issue #140 Tier 2 + #137: preservasi TOTAL NOTA, feature flags, + Belanja, kamera AI-first & auto-prefill PT', async () => {
  const {
    buildAiCommitPayload,
    createAiReviewState,
    createReceiptCaptureMethods,
    createReceiptViewerState,
  } = await import('../../web/static/js/receiptCapture.js?v=20261230f');
  const html = fs.readFileSync(path.join(process.cwd(), 'web/prototype.html'), 'utf8');
  const appJs = fs.readFileSync(path.join(process.cwd(), 'web/static/js/app.js'), 'utf8');

  // 1. Feature flags default false & UI legacy ter-hide tanpa hapus dialog
  assert.ok(appJs.includes('showTidyGachaCard: false'), 'showTidyGachaCard harus default false');
  assert.ok(appJs.includes('showLegacyBarangIntake: false'), 'showLegacyBarangIntake harus default false');
  assert.ok(html.includes('x-if="showTidyGachaCard"'), 'Kartu Cicil Cek Data Barang harus dibungkus feature flag');
  assert.ok(html.includes('+ Belanja'), 'Halaman Barang harus memiliki tombol tunggal + Belanja');
  assert.ok(html.includes('x-ref="addProductDialog"') && html.includes('x-ref="stockInDialog"'), 'Dialog legacy tidak boleh dihapus');
  assert.ok(html.includes('triggerDirectReceiptCamera(\'draft\', selectedPurchasePartyGroup ? selectedPurchasePartyGroup.key : \'\')'), 'Halaman detail PT harus prefill supplierId saat buka kamera');

  // 2. Layar kamera AI-first bersih (tanpa menu ⋮ form manual, checkbox Arsip sticky, atau textarea permanen)
  const rvStart = html.indexOf('x-ref="receiptViewerDialog"');
  const rvEnd = html.indexOf('</dialog>', rvStart);
  const rvHtml = html.slice(rvStart, rvEnd);
  assert.ok(!rvHtml.includes('aria-label="Menu opsi nota"'), 'Menu manual ⋮ harus dihapus dari layar kamera');
  assert.ok(!rvHtml.includes('Catatan foto (opsional)...'), 'Textarea catatan permanen harus dihapus dari layar kamera');
  assert.ok(!rvHtml.includes('<span>Arsip</span>'), 'Checkbox Arsip sticky harus dihapus dari layar kamera');
  assert.ok(rvHtml.includes('receiptViewerSubmitLabel'), 'Tombol utama kamera harus memakai receiptViewerSubmitLabel');

  // 3. Bug #6: buildAiCommitPayload mempertahankan total_amount dari AI walau user tidak mengedit kotak PPN/Diskon
  const d = createAiReviewState();
  d.purchaseId = 'pur-disc';
  d.header.purchase_date = '2026-12-28';
  d.header.grand_total = 3756928;
  d.header.tax_user_edited = false;
  d.items = [{ raw_name: 'PE SAMPAH', product_id: 'p1', unit_name: 'PACK', qty: 120, unit_price: 9330, effective_hpp: 9330 }];
  const payload = buildAiCommitPayload(d, '2026-12-28');
  assert.equal(payload.total_amount, 3756928, 'total_amount harus tetap dikirim agar diskon/pembulatan AI tidak hilang');

  // 4. Auto-prefill PT dari halaman supplier & label tombol Proses AI
  const methods = createReceiptCaptureMethods({
    apiClient: {},
    revokeBlobUrl: () => {},
    normalizeRotationDeg: (deg) => deg,
    clampViewerZoom: (z) => z,
    computeReceiptFitScale: () => 1,
    buildPhotoPatchPayload: (p) => p,
    PURCHASE_DOC_TYPE_OPTIONS: [],
    MAX_RECEIPT_BYTES: 2_000_000,
    toLocalDateKey: () => '2026-12-29',
  });
  const ctx = {};
  Object.defineProperties(ctx, Object.getOwnPropertyDescriptors(methods));
  Object.assign(ctx, {
    dataSource: 'api',
    $refs: { receiptNativeCameraInput: { value: '', click() {} } },
    receiptViewerDlg: createReceiptViewerState(),
    _revokeReceiptDraftUrls() {},
    _resetReceiptGestureState() {},
    _bindReceiptViewerResize() {},
    _measureReceiptStage() {},
    openDialog() {},
    $nextTick: (fn) => fn(),
  });
  ctx.triggerDirectReceiptCamera('draft', 'sup-srikandi');
  ctx._openViewerWithDraftPhotos([
    { id: '', _localId: 'l1', _file: new Blob(['a']), photo_url: 'blob:1', rotation_deg: 0 },
    { id: '', _localId: 'l2', _file: new Blob(['b']), photo_url: 'blob:2', rotation_deg: 0 },
  ]);
  assert.equal(ctx.receiptViewerDlg.supplierId, 'sup-srikandi', 'Draft dari halaman PT harus auto-prefill supplierId');
  assert.equal(ctx.receiptViewerDlg.affectStock, true, 'Draft baru harus selalu mulai affectStock=true (tanpa sticky)');
  assert.equal(ctx.receiptViewerSubmitLabel, 'Proses AI (2 foto)');

  ctx.triggerDirectReceiptCamera('draft', '__UNSET__');
  ctx._openViewerWithDraftPhotos([{ id: '', _localId: 'l3', _file: new Blob(['c']), photo_url: 'blob:3', rotation_deg: 0 }]);
  assert.equal(ctx.receiptViewerDlg.supplierId, '', 'Draft dari __UNSET__ tidak boleh mengisi supplierId');
  assert.equal(ctx.receiptViewerSubmitLabel, 'Simpan & Baca AI');

  // 5. Tier 3 (#9): isStale tampil di HTML & terpasang saat foto berubah sesudah ekstraksi
  assert.ok(html.includes('aiReviewDlg.isStale'), 'Banner Foto berubah (isStale) harus ada di aiReviewDialog');
  const staleHydrated = ctx._hydrateAiReviewFromExtraction(
    { id: 'pur-s', status: 'DRAFT', photos: [{ id: 'p1', photo_url: '/1.webp' }] },
    { id: 'ext-s', status: 'READY_REVIEW', is_stale: true, extracted_json: { items: [] } }
  );
  assert.equal(staleHydrated.isStale, true, '_hydrateAiReviewFromExtraction harus memetakan ext.is_stale');

  // 6. Issue #142: pastikan apiClient.getPurchase benar-benar ada di web/static/js/api.js asli
  const { apiClient: realApi } = await import('../../web/static/js/api.js?v=20261230f');
  assert.equal(typeof realApi.getPurchase, 'function', 'apiClient.getPurchase wajib didefinisikan di api.js');
});

test('Issue #144: Filter Nota Pengeluaran (Bermasalah / Cek Foto) & opsi bersih', async () => {
  const {
    purchaseNeedsAttention,
    purchaseMatchesWorkStatus,
    groupPurchasesByParty,
    groupPartyPurchasesByDate,
  } = await import('../../web/static/js/app.js?v=20261230f');
  const html = fs.readFileSync(path.join(process.cwd(), 'web/prototype.html'), 'utf8');

  // 1. purchaseNeedsAttention menjaring extraction_has_issue, FAILED, STALE, dan nota berfoto READY_REVIEW total 0
  assert.equal(purchaseNeedsAttention({ id: '1', status: 'DRAFT', extraction_has_issue: true }), true);
  assert.equal(purchaseNeedsAttention({ id: '2', status: 'DRAFT', extraction_status: 'FAILED' }), true);
  assert.equal(purchaseNeedsAttention({ id: '3', status: 'DRAFT', extraction_status: 'STALE' }), true);
  assert.equal(
    purchaseNeedsAttention({ id: '4', status: 'DRAFT', extraction_status: 'READY_REVIEW', photo_count: 1, total_amount: 0 }),
    true
  );
  assert.equal(
    purchaseNeedsAttention({ id: '5', status: 'DRAFT', extraction_status: 'READY_REVIEW', photo_count: 1, total_amount: 150000, extraction_has_issue: false }),
    false
  );
  assert.equal(
    purchaseNeedsAttention({ id: '6', status: 'COMPLETED', extraction_has_issue: true, extraction_status: 'FAILED' }),
    false,
    'Nota COMPLETED tidak boleh masuk filter Bermasalah / Cek Foto'
  );

  // 2. purchaseMatchesWorkStatus + groupPurchasesByParty + groupPartyPurchasesByDate
  const sample = [
    { id: 'p-issue', status: 'DRAFT', supplier_id: 'sup-a', supplier_name: 'PT A', purchase_date: '2026-12-28', total_amount: 100000, extraction_status: 'READY_REVIEW', extraction_has_issue: true },
    { id: 'p-ok', status: 'DRAFT', supplier_id: 'sup-a', supplier_name: 'PT A', purchase_date: '2026-12-28', total_amount: 200000, extraction_status: 'READY_REVIEW', extraction_has_issue: false, photo_count: 1 },
    { id: 'p-nosup', status: 'NEEDS_SUPPLIER', supplier_id: '', supplier_name: '', purchase_date: '2026-12-27', total_amount: 0, extraction_status: 'READY_REVIEW', photo_count: 1 },
    { id: 'p-done', status: 'COMPLETED', supplier_id: 'sup-b', supplier_name: 'PT B', purchase_date: '2026-12-26', total_amount: 500000, extraction_status: 'READY_REVIEW' },
  ];

  assert.equal(purchaseMatchesWorkStatus(sample[0], 'NEEDS_ATTENTION'), true);
  assert.equal(purchaseMatchesWorkStatus(sample[1], 'NEEDS_ATTENTION'), false);
  assert.equal(purchaseMatchesWorkStatus(sample[2], 'NEEDS_SUPPLIER'), true);
  assert.equal(purchaseMatchesWorkStatus(sample[3], 'COMPLETED'), true);
  assert.equal(purchaseMatchesWorkStatus(sample[3], 'DRAFT'), false);

  const attnGroups = groupPurchasesByParty(sample, { workStatus: 'NEEDS_ATTENTION' });
  const attnIds = attnGroups.flatMap((g) => g.purchases.map((p) => p.id)).sort();
  assert.deepEqual(attnIds, ['p-issue', 'p-nosup']);

  const partyAttn = groupPartyPurchasesByDate(sample.filter((p) => p.supplier_id === 'sup-a'), { workStatus: 'NEEDS_ATTENTION' });
  const partyAttnIds = partyAttn.flatMap((d) => d.purchases.map((p) => p.id));
  assert.deepEqual(partyAttnIds, ['p-issue']);

  // 3. Static HTML check: filter popover Level 1 & Level 2 bersih tanpa Jenis nota / Keperluan
  assert.ok(html.includes('x-model="purchaseStatusFilter"'), 'Level 1 harus punya dropdown Status nota');
  assert.ok(html.includes('x-model="purchasePartyStatusFilter"'), 'Level 2 harus punya dropdown Status nota');
  assert.ok(html.includes('Bermasalah / Cek Foto'), 'Opsi Bermasalah / Cek Foto harus tampil');
  assert.ok(html.includes('Belum dicatat'), 'Label Belum final harus diganti Belum dicatat');
  assert.ok(!html.includes('x-model="purchaseDocTypeFilter"'), 'Dropdown Jenis nota lama harus dihapus dari filter Level 1');
  assert.ok(!html.includes('x-model="purchasePartyDocTypeFilter"'), 'Dropdown Jenis nota lama harus dihapus dari filter Level 2');
  assert.ok(!html.includes('x-model="purchaseExpenseFilter"'), 'Dropdown Keperluan lama harus dihapus dari filter Level 1');
});

test('Issue #148: saran gabung foto non-faktur, modal berdampingan, API contract & fix toast auto-split', async () => {
  const html = fs.readFileSync(path.resolve(process.cwd(), 'web/prototype.html'), 'utf8');
  const { apiClient } = await import('../../web/static/js/api.js');
  const {
    formatMergeDocKindLabel,
    shouldLoadMergeCandidates,
    createReceiptCaptureMethods,
  } = await import('../../web/static/js/receiptCapture.js');

  assert.equal(typeof apiClient.getPurchaseMergeCandidates, 'function');
  assert.equal(typeof apiClient.mergePurchasePhotoInto, 'function');

  assert.equal(formatMergeDocKindLabel('SURAT_JALAN'), 'Surat Jalan');
  assert.equal(formatMergeDocKindLabel('PELUNASAN'), 'Bukti Pelunasan / Surat Bayar');
  assert.equal(formatMergeDocKindLabel('LANJUTAN'), 'Halaman Lanjutan / Total');

  assert.equal(shouldLoadMergeCandidates(
    { id: '1', status: 'DRAFT', photo_count: 1, total_amount: 0 },
    { hard_flags: ['dokumen_non_standar:SURAT_JALAN'], extracted_json: { items: [{ raw_name: 'A' }] } },
  ), true);
  assert.equal(shouldLoadMergeCandidates(
    { id: '2', status: 'NEEDS_SUPPLIER', photo_count: 1, total_amount: 4507500 },
    { hard_flags: ['item_kosong'], extracted_json: { items: [] } },
  ), true);
  assert.equal(shouldLoadMergeCandidates(
    { id: '3', status: 'COMPLETED', photo_count: 1, total_amount: 690000 },
    { hard_flags: ['dokumen_non_standar:SURAT_JALAN'] },
  ), false);
  assert.equal(shouldLoadMergeCandidates(
    { id: '4', status: 'DRAFT', photo_count: 1, total_amount: 690000 },
    { hard_flags: [], extracted_json: { items: [{ raw_name: 'Frybest' }] } },
  ), false);
  // Invoice with price/items + attached SURAT_JALAN thumbnail MUST NOT trigger merge banner
  assert.equal(shouldLoadMergeCandidates(
    {
      id: '5',
      status: 'DRAFT',
      total_amount: 690000,
      photos: [{ id: 'p1', doc_type: 'AUTO' }, { id: 'p2', doc_type: 'SURAT_JALAN' }],
      items: [{ raw_name: 'Frybest' }],
    },
    { hard_flags: ['dokumen_non_standar:SURAT_JALAN'], extracted_json: { items: [{ raw_name: 'Frybest' }] } },
  ), false);

  // Toast bug fix: relasi sibling lama pada nota 1 foto tidak boleh bilang "terpisah jadi 2 nota"
  const toasts = [];
  const fakeApi = {
    getPurchase: async () => ({
      id: 'sj-1',
      status: 'DRAFT',
      photos: [{ id: 'ph-1', photo_url: '/a.webp' }],
      siblings: [{ id: 'sj-1' }, { id: 'gtf-1' }],
    }),
  };
  const methods = createReceiptCaptureMethods({ apiClient: fakeApi });
  const ctx = {
    aiExtractionsByPurchaseId: {},
    pushToast: (msg) => toasts.push(msg),
    _upsertPurchaseLocal: () => {},
    loadPurchasesModule: async () => {},
  };
  ctx._refreshPurchaseAfterAiDone = methods._refreshPurchaseAfterAiDone.bind(ctx);
  await ctx._refreshPurchaseAfterAiDone('sj-1', {
    status: 'READY_REVIEW',
    extracted_json: { items: [{ raw_name: 'Frybest' }] },
  });
  assert.deepEqual(toasts, ['AI selesai membaca nota']);

  // Static HTML checks: compact 1-row suggestion + side-by-side confirmation + anti-rage click + valid app.css classes
  assert.ok(html.includes('aiReviewDlg.mergeIsNonStandalone'), 'Panel saran gabung foto harus ada');
  assert.ok(html.includes('visibleAiHardFlags()'), 'Banner dokumen_non_standar harus dideduplikasi');
  assert.ok(html.includes('Pilih nota lain'), 'Fallback pencarian manual harus ada');
  assert.ok(html.includes('aiReviewDlg.mergeConfirmTarget'), 'Panel konfirmasi 2 foto berdampingan harus ada');
  assert.ok(html.includes('Ya, Gabungkan &amp; Hapus Draft Ini'), 'Tombol konfirmasi gabung harus jelas');
  assert.ok(html.includes('File foto <strong>tidak hilang</strong>'), 'Jaminan file foto tidak hilang harus tampil');
  assert.ok(!html.includes('h-24 w-full overflow-hidden rounded-xl'), 'Class h-24 yang tidak ada di app.css tidak boleh dipakai');
  assert.ok(html.includes('app.css?v=20261230f') && html.includes('app.js?v=20261230f'));
});


test('Issue #154: isOlderThanDays (>7 hari bebas jebakan ganti bulan), save_alias produk baru & perapian UI Nota Pengeluaran', async () => {
  const {
    isOlderThanDays,
    buildAiCommitPayload,
    createAiReviewState,
  } = await import('../../web/static/js/receiptCapture.js?v=20261230f');

  // 1) Anti-jebakan ganti bulan: nota 31 Jan difoto 1 Feb = 1 hari (<= 7 hari -> BUKAN Arsip Lama)
  const feb1 = new Date('2026-02-01T08:00:00');
  assert.equal(isOlderThanDays('2026-01-31', 7, feb1), false);
  assert.equal(isOlderThanDays('2026-01-25', 7, feb1), false); // tepat 7 hari
  assert.equal(isOlderThanDays('2026-01-24', 7, feb1), true);  // 8 hari -> Arsip Lama

  // 2) buildAiCommitPayload mengirim save_alias=true untuk barang baru pada mode NEW maupun ARCHIVE, false pada REFERENCE
  const archState = createAiReviewState();
  archState.purchaseId = 'pur-arch-154';
  archState.intentMode = 'ARCHIVE';
  archState.header.supplier_id = 'sup-gtf';
  archState.header.purchase_date = '2026-11-11';
  archState.items = [
    {
      raw_name: 'Frybest Frying Fat 15 Kg',
      product_id: '',
      product_query: 'FRYBEST MINYAK PADAT',
      base_unit: 'KG',
      unit_name: 'PCS',
      qty: 2,
      unit_price: 345000,
      effective_hpp: 345000,
      units: [
        { unit: 'KG', conversion: '1', retail_price: '0', is_base: true },
        { unit: 'PCS', conversion: '15', retail_price: '0', is_base: false },
      ],
    },
  ];
  const archPayload = buildAiCommitPayload(archState, '2026-12-29');
  assert.equal(archPayload.affect_stock, false);
  assert.equal(archPayload.accounting_role, 'PRIMARY');
  assert.equal(archPayload.items[0].product_name, 'FRYBEST MINYAK PADAT');
  assert.equal(archPayload.items[0].save_alias, true, 'Produk baru di ARCHIVE harus menyimpan kamus alias supplier');

  archState.intentMode = 'REFERENCE';
  const refPayload = buildAiCommitPayload(archState, '2026-12-29');
  assert.equal(refPayload.accounting_role, 'REFERENCE_ONLY');
  assert.equal(refPayload.items[0].save_alias, false, 'REFERENCE_ONLY tidak boleh menyimpan alias');

  // 3) Cek statis HTML: badge Lengkapi Sekarang dihapus, penghitung polos nota ada, Supplier belum diisi, switch mode & guard isPurchaseAiBusy
  const html = fs.readFileSync(path.resolve(process.cwd(), 'web/prototype.html'), 'utf8');
  assert.ok(!html.includes('<span>Lengkapi Sekarang</span>'), 'Tombol Lengkapi Sekarang (N) harus dihapus');
  assert.ok(html.includes("filteredPurchases.length + ' nota'"), 'Penghitung teks polos N nota harus tampil');
  assert.ok(html.includes("notaQueueTop.supplier_name || 'Supplier belum diisi'"), 'Label Beranda harus Supplier belum diisi');
  assert.ok(!html.includes('PT belum diisi'), 'Tidak boleh lagi ada label PT belum diisi');
  assert.ok(html.includes('Ubah ke Belanja Baru') && html.includes('Ubah ke Arsip Lama'), 'Switch mode 1-klik di tab Barang harus ada');
  assert.ok(html.includes('!isPurchaseAiBusy(aiReviewDlg.purchaseId) && aiReviewDlg.mergeIsNonStandalone'), 'Banner gabung harus disembunyikan saat AI sedang membaca');
});


test('Issue #156: Edit Barang V3 (tanpa cegatan Cek Cepat), Filter Belum Dihargai, & Saklar EXP di Review Nota', async () => {
  const { isProductUnpriced, createPosApp } = await import('../../web/static/js/app.js?v=20261230f');
  const { buildAiCommitPayload, createAiReviewState } = await import('../../web/static/js/receiptCapture.js?v=20261230f');
  const fs = await import('node:fs');
  const path = await import('node:path');

  // 1) isProductUnpriced mendeteksi barang aktif dengan retail_price <= 0 & abaikan arsip
  assert.equal(isProductUnpriced({ is_active: true, units: [{ unit: 'KG', retail_price: 0 }] }), true);
  assert.equal(isProductUnpriced({ is_active: true, units: [{ unit: 'KG', retail_price: 27000 }, { unit: 'PCS', retail_price: 0 }] }), true);
  assert.equal(isProductUnpriced({ is_active: true, units: [{ unit: 'KG', retail_price: 27000 }, { unit: 'PCS', retail_price: 385000 }] }), false);
  assert.equal(isProductUnpriced({ is_active: false, units: [{ unit: 'KG', retail_price: 0 }] }), false);

  // 2) openEditProductDialog tidak lagi dicegat holdForQuickCheck meskipun barang belum dicek (Rp 0)
  const app = createPosApp();
  app.role = 'OWNER';
  app.dataSource = 'local';
  let openedDialog = '';
  app.openDialog = (name) => { openedDialog = name; };
  app.holdForQuickCheck = () => { throw new Error('Tidak boleh mencegat Edit Barang ke Cek Cepat'); };
  const unpricedProd = {
    id: 'prod-fry-156',
    sku: 'PRD-FAF3980A',
    name: 'FRYBEST MINYAK PADAT',
    rack: 'RAK MINYAK',
    stock: 0,
    min_stock: 15,
    base_unit: 'KG',
    cost_price: 23000,
    is_active: true,
    is_audited: false,
    track_expiry: false,
    batches: [],
    units: [
      { unit: 'KG', conversion: 1, retail_price: 0 },
      { unit: 'PCS', conversion: 15, retail_price: 0 },
    ],
  };
  app.products = [unpricedProd];
  app.openEditProductDialog(unpricedProd);
  assert.equal(openedDialog, 'editProductDialog', 'Edit Barang harus langsung membuka layar penuh Edit Barang V3');
  assert.equal(app.stockStatusCounts.unpriced, 1);

  // 3) Harga manual satuan konversi > 1 (PCS = 15 KG) tidak dihapus saat validateEditProductDraft
  app.editProductForm.units[0].retail_price = '27.000';
  app.editProductForm.units[1].retail_price = '385.000';
  app.editProductForm.units[1]._retail_auto = false;
  app.editProductForm.track_expiry = true;
  const draft = app.validateEditProductDraft(app.editProductForm, unpricedProd);
  assert.ok(draft, 'validateEditProductDraft harus lolos');
  assert.equal(draft.nextTrackExpiry, true, 'Saklar track_expiry harus tersimpan saat tanpa batch');
  assert.equal(draft.parsedUnits.units.find((u) => u.unit === 'PCS').retail_price, 385000, 'Harga manual PCS tidak boleh ter-overwrite auto');

  // 4) buildAiCommitPayload mengirim track_expiry & expiry_date bila diaktifkan
  const rev = createAiReviewState();
  rev.purchaseId = 'pur-exp-156';
  rev.intentMode = 'ARCHIVE';
  rev.header.supplier_id = 'sup-marjan';
  rev.header.purchase_date = '2026-11-06';
  rev.items = [
    {
      raw_name: 'MARJAN COCOPANDAN SQUASH',
      product_id: '',
      product_query: 'MARJAN COCOPANDAN',
      unit_name: 'BTL',
      qty: 12,
      unit_price: 10377.17,
      effective_hpp: 10377.17,
      track_expiry: true,
      expiry_date: '2027-08-15',
    },
  ];
  const revPayload = buildAiCommitPayload(rev, '2026-12-29');
  assert.equal(revPayload.items[0].track_expiry, true);
  assert.equal(revPayload.items[0].expiry_date, '2027-08-15');

  // 5) Cek statis HTML: Edit Barang V3, filter Belum Dihargai, saklar EXP, Atur harga ->, dan tanpa Cek Barang button di list
  const html = fs.readFileSync(path.resolve(process.cwd(), 'web/prototype.html'), 'utf8');
  assert.ok(html.includes('Jejak Nota Kulakan & Batch'), 'Header Lapis 3 V3 harus ada');
  assert.ok(html.includes('Belum Dihargai ('), 'Filter Belum Dihargai harus ada di panel Filter Barang');
  assert.ok(html.includes('Punya Kadaluarsa (EXP)'), 'Saklar Punya Kadaluarsa (EXP) harus ada');
  assert.ok(html.includes('Atur harga →'), 'Tautan cepat Atur harga pada Nota Tersimpan harus ada');
  assert.ok(html.includes('saveHistoryNoteMeta()'), 'Simpan catatan nota histori harus ada');
});


test('Issue #158: Simpan sebagai Draft & diskon bertingkat (2+5 = 6,9%)', async () => {
  const {
    parseCompoundDiscountRate,
    createAiReviewState,
    createReceiptCaptureMethods,
  } = await import('../../web/static/js/receiptCapture.js?v=20261230f');
  const fs = await import('node:fs');
  const path = await import('node:path');

  // 1) Diskon bertingkat 2+5 pada faktur ASB4-00260 (60 * 2.092 = 125.520)
  const r25 = parseCompoundDiscountRate('2+5');
  assert.equal(r25.valid, true);
  assert.equal(r25.effectivePct, 6.9);
  assert.equal(Math.round(125520 * (1 - r25.factor)), 8661);
  assert.equal(Math.round(125520 * r25.factor), 116859);

  // Tunggal & spasi & koma Indonesia
  assert.equal(parseCompoundDiscountRate('6,9').effectivePct, 6.9);
  assert.equal(parseCompoundDiscountRate('5 + 3').valid, true);
  assert.equal(parseCompoundDiscountRate('0').valid, false);
  assert.equal(parseCompoundDiscountRate('120').valid, false);

  // 2) applyAiDiscountByRate('2+5') menghitung total diskon 8.661 & toast efektif 6,9%
  const toasts = [];
  let savedPayload = null;
  const methods = createReceiptCaptureMethods({
    apiClient: {
      updatePurchase: async (id, payload) => {
        savedPayload = { id, ...payload };
        return { id, status: payload.status, total_amount: payload.total_amount };
      },
    },
  });
  const d = createAiReviewState();
  d.purchaseId = 'pur-asb-158';
  d.header.supplier_id = 'sup-asb';
  d.header.invoice_no = 'ASB4-00260';
  d.header.purchase_date = '2026-10-29';
  d.header.discount_rate_input = '2+5';
  d.items = [{ _key: 'r1', qty: 60, unit_price: 2092, line_total: 125520, line_subtotal: 125520, effective_hpp: 2092 }];
  const ctx = {
    aiReviewDlg: d,
    isOlahNotaReadOnly: false,
    aiReviewDisplayTotal: 116859,
    recalcAllAiRowsHpp: () => {},
    markAiReviewDirty: () => { d.dirty = true; },
    _upsertPurchaseLocal: () => {},
    pushToast: (m) => toasts.push(m),
  };
  ctx.applyAiDiscountByRate = methods.applyAiDiscountByRate.bind(ctx);
  ctx.saveAiReviewAsDraft = methods.saveAiReviewAsDraft.bind(ctx);

  ctx.applyAiDiscountByRate();
  assert.equal(d.header.discount_total, 8661);
  assert.equal(d.header.discount_total_display, '8.661');
  assert.ok(toasts[0].includes('6,9%'));

  // 3) saveAiReviewAsDraft menjaga status DRAFT (bukan COMPLETED) agar tetap tampil di Beranda
  await ctx.saveAiReviewAsDraft();
  assert.equal(savedPayload.id, 'pur-asb-158');
  assert.equal(savedPayload.status, 'DRAFT');
  assert.equal(savedPayload.total_amount, 116859);
  assert.equal(d.dirty, false);

  // 4) Cek statis HTML: tombol Simpan sebagai Draft & input diskon text placeholder 2+5
  const html = fs.readFileSync(path.resolve(process.cwd(), 'web/prototype.html'), 'utf8');
  assert.ok(html.includes('Simpan sebagai Draft'), 'Opsi Simpan sebagai Draft harus ada di dropdown Review Nota');
  assert.ok(html.includes('placeholder="2+5"'), 'Placeholder diskon bertingkat 2+5 harus ada');
});


test('Issue #162: getAiRowUnitLiveModal snap pembulatan 724.999,9995 -> 725.000', async () => {
  const { createReceiptCaptureMethods } = await import('../../web/static/js/receiptCapture.js?v=20261230f');
  const methods = createReceiptCaptureMethods({ apiClient: {} });
  const ctx = {
    getAiRowBuyConversion: () => 15,
    getAiRowBaseUnitHpp: () => 48333.3333,
  };
  ctx.getAiRowUnitLiveModal = methods.getAiRowUnitLiveModal.bind(ctx);
  const row = { effective_hpp: 725000, unit_price: 725000 };
  assert.equal(ctx.getAiRowUnitLiveModal(row, { unit: 'BAL', conversion: '15' }), 725000);
  // Also snaps near-integer drift when buyConv differs
  ctx.getAiRowBuyConversion = () => 1;
  assert.equal(ctx.getAiRowUnitLiveModal({ effective_hpp: 48333.3333 }, { unit: 'BAL', conversion: '15' }), 725000);
});


test('Issue #164: _hydrateAiReviewFromExtraction preferExtraction menampilkan 13 item AI terbaru di atas 1 baris draft lama', async () => {
  const { createReceiptCaptureMethods } = await import('../../web/static/js/receiptCapture.js?v=20261230f');
  const methods = createReceiptCaptureMethods({ apiClient: {} });
  const ctx = { suppliers: [], products: [], _buildAiUnitOptions: () => [], _buildAiItemUnitsFromProduct: () => [] };
  ctx._hydrateAiReviewFromExtraction = methods._hydrateAiReviewFromExtraction.bind(ctx);

  const staleDraft = {
    id: 'pur-kaj-164',
    status: 'DRAFT',
    invoice_no: 'MJK-181226.006/KAJ',
    purchase_date: '2026-12-18',
    total_amount: 2799370,
    items: [{ raw_item_name: 'PEMUTIH R&W @1KG', unit_name: 'KG', qty: 15, unit_cost: 75091, subtotal: 1126365 }],
  };
  const freshExt = {
    id: 'ext-3d009072',
    status: 'READY_REVIEW',
    extracted_json: {
      invoice_number: 'MJK-181226.006/KAJ',
      items: Array.from({ length: 13 }, (_, i) => ({ raw_name: `ITEM ${i + 1}`, qty: 1, unit: 'PCS', unit_price: 10000, line_subtotal: 10000 })),
    },
  };

  const defaultHydrated = ctx._hydrateAiReviewFromExtraction(staleDraft, freshExt);
  assert.equal(defaultHydrated.items.length, 1, 'Default membuka draft lama tetap memakai saved items');

  const freshHydrated = ctx._hydrateAiReviewFromExtraction(staleDraft, freshExt, { preferExtraction: true });
  assert.equal(freshHydrated.items.length, 13, 'Pasca Baca Ulang AI wajib menampilkan seluruh 13 item segar');
});

test('Issue #166: buildAiReviewWaMessage memformat modal bersih & total baris sesuai template WA owner', async () => {
  const { buildAiReviewWaMessage } = await import('../../web/static/js/receiptCapture.js?v=20261230f');
  const msg = buildAiReviewWaMessage(
    {
      invoice_no: 'ASB2-28900',
      supplier_name: 'PT Adhitama',
      purchase_date: '2026-11-12',
    },
    [
      {
        raw_name: 'COLLINS DIP GLAZE MILK 1KG',
        qty: 1,
        unit_name: 'PCS',
        unit_price: 37755,
        effective_hpp: 36999.9,
      },
      {
        product_query: 'PLASTIK XX',
        raw_name: 'PLASTIK KG',
        qty: 15,
        unit_name: 'KG',
        unit_price: 30000,
        effective_hpp: 28000,
      },
    ]
  );

  assert.match(msg, /^\*Cek Barang — ASB2-28900\*/);
  assert.match(msg, /PT Adhitama \(12 Nov 2026\) · Modal sudah bersih dari diskon \/ pajak/);
  assert.match(msg, /1\. COLLINS DIP GLAZE MILK 1KG\n   Beli: 1 PCS · Modal: Rp 37\.000\/pcs \(Total Rp 37\.000\)/);
  assert.match(msg, /2\. PLASTIK XX\n   Beli: 15 KG · Modal: Rp 28\.000\/kg \(Total Rp 420\.000\)/);
  assert.match(msg, /Dijual eceran apa aja & isinya\?/);

  const fallbackMsg = buildAiReviewWaMessage({}, [
    { product_query: '   ', raw_name: 'GULA', qty: 2, unit_name: 'KG', unit_price: 15000 },
    { raw_name: 'BONUS PLASTIK', qty: 1, unit_name: 'PCS', unit_price: 10000, effective_hpp: 0 },
  ]);
  assert.match(fallbackMsg, /^\*Cek Barang — Tanpa Nomor\*/);
  assert.match(fallbackMsg, /Supplier · Modal sudah bersih dari diskon \/ pajak/);
  assert.match(fallbackMsg, /1\. GULA\n   Beli: 2 KG · Modal: Rp 15\.000\/kg \(Total Rp 30\.000\)/);
  assert.match(fallbackMsg, /2\. BONUS PLASTIK\n   Beli: 1 PCS · Modal: Rp 0\/pcs \(Total Rp 0\)/);
});

test('Issue #166: copyAiReviewForWa menyalin hasil filter aktif ke clipboard dan memicu toast', async () => {
  const { createReceiptCaptureMethods } = await import('../../web/static/js/receiptCapture.js?v=20261230f');
  const methods = createReceiptCaptureMethods({ apiClient: {} });
  const toasts = [];
  let copiedText = '';
  const prevNav = globalThis.navigator;
  const prevDoc = globalThis.document;
  Object.defineProperty(globalThis, 'navigator', {
    configurable: true,
    value: {
      clipboard: {
        writeText: async (txt) => {
          copiedText = txt;
        },
      },
    },
  });

  try {
    const ctx = {
      aiReviewDlg: {
        header: { invoice_no: 'INV-166', supplier_name: 'CV Maju', purchase_date: '2026-12-30' },
        itemFilter: 'unlinked',
        items: [
          { _key: 'a', product_id: 'p1', raw_name: 'TERTAUT', qty: 1, unit_name: 'PCS', effective_hpp: 10000 },
          { _key: 'b', product_id: '', raw_name: 'BELUM TERTAUT', qty: 2, unit_name: 'BAL', effective_hpp: 50000 },
        ],
      },
      isOlahNotaReadOnly: false,
      pushToast: (m) => toasts.push(m),
    };
    ctx.filteredAiReviewItems = methods.filteredAiReviewItems.bind(ctx);
    ctx.copyAiReviewForWa = methods.copyAiReviewForWa.bind(ctx);

    const ok = await ctx.copyAiReviewForWa();
    assert.equal(ok, true);
    assert.match(copiedText, /1\. BELUM TERTAUT/);
    assert.doesNotMatch(copiedText, /\d+\.\s+TERTAUT/);
    assert.deepEqual(toasts, ['Teks WA disalin (1 barang)']);
    assert.equal(createPosApp().showCopyWaOwnerPrompt, true);

    // Empty filtered list guard
    ctx.aiReviewDlg.items = [];
    const emptyOk = await ctx.copyAiReviewForWa();
    assert.equal(emptyOk, false);
    assert.equal(toasts[1], 'Tidak ada barang untuk disalin');

    // Fallback to document.execCommand('copy') when navigator.clipboard is unavailable
    ctx.aiReviewDlg.items = [{ _key: 'c', product_id: '', raw_name: 'FALLBACK', qty: 1, unit_name: 'PCS', effective_hpp: 5000 }];
    Object.defineProperty(globalThis, 'navigator', { configurable: true, value: {} });
    let fallbackVal = '';
    let selected = false;
    let removed = false;
    const fakeTa = {
      value: '',
      style: {},
      setAttribute() {},
      select() {
        selected = true;
        fallbackVal = this.value;
      },
    };
    Object.defineProperty(globalThis, 'document', {
      configurable: true,
      value: {
        createElement: () => fakeTa,
        body: {
          appendChild() {},
          removeChild() {
            removed = true;
          },
        },
        execCommand: (cmd) => cmd === 'copy' && selected,
      },
    });
    const fallbackOk = await ctx.copyAiReviewForWa();
    assert.equal(fallbackOk, true);
    assert.equal(removed, true);
    assert.match(fallbackVal, /1\. FALLBACK/);
    assert.equal(toasts[2], 'Teks WA disalin (1 barang)');
  } finally {
    if (prevNav === undefined) {
      delete globalThis.navigator;
    } else {
      Object.defineProperty(globalThis, 'navigator', { configurable: true, value: prevNav });
    }
    if (prevDoc === undefined) {
      delete globalThis.document;
    } else {
      Object.defineProperty(globalThis, 'document', { configurable: true, value: prevDoc });
    }
  }
});

test('Issue #168: buildAiReviewWaBatchMessage & antrean batch WA menggabungkan nota dengan nomor urut 1..M', async () => {
  const { buildAiReviewWaBatchMessage, createReceiptCaptureMethods } = await import('../../web/static/js/receiptCapture.js?v=20261230f');

  assert.equal(buildAiReviewWaBatchMessage([]), '');
  const batchText = buildAiReviewWaBatchMessage([
    {
      header: { invoice_no: 'ASB2-28900', supplier_name: 'PT Adhitama', purchase_date: '2026-11-12' },
      items: [
        { raw_name: 'COLLINS MILK', qty: 1, unit_name: 'PCS', effective_hpp: 37000 },
        { raw_name: 'COLLINS TARO', qty: 1, unit_name: 'PCS', effective_hpp: 35000 },
      ],
    },
    {
      header: { invoice_no: '', supplier_name: 'PT Srikandi', purchase_date: '2026-11-26' },
      items: [
        { raw_name: 'TEPUNG TEGU', qty: 1, unit_name: 'ZAK', effective_hpp: 219000 },
      ],
    },
  ]);

  assert.match(batchText, /^\*Cek Barang — 2 Nota\*/);
  assert.match(batchText, /\*\[1\] ASB2-28900 · PT Adhitama \(12 Nov 2026\)\*/);
  assert.match(batchText, /\*\[2\] Tanpa Nomor · PT Srikandi \(26 Nov 2026\)\*/);
  assert.match(batchText, /1\. COLLINS MILK/);
  assert.match(batchText, /2\. COLLINS TARO/);
  assert.match(batchText, /3\. TEPUNG TEGU/);
  assert.match(batchText, /Balas per nomor \(1–3\) ya:/);
  assert.equal((batchText.match(/Balas per nomor/g) || []).length, 1);

  const methods = createReceiptCaptureMethods({ apiClient: {} });
  const toasts = [];
  let copied = '';
  const prevNav = globalThis.navigator;
  Object.defineProperty(globalThis, 'navigator', {
    configurable: true,
    value: { clipboard: { writeText: async (t) => { copied = t; } } },
  });
  try {
    const ctx = {
      waBatchQueue: [],
      isOlahNotaReadOnly: false,
      aiReviewDlg: {
        purchaseId: 'p1',
        itemFilter: 'all',
        header: { invoice_no: 'N1', supplier_name: 'Sup A', purchase_date: '2026-12-30' },
        items: [{ _key: '1', raw_name: 'ITEM A', qty: 1, unit_name: 'PCS', effective_hpp: 10000 }],
      },
      pushToast: (m) => toasts.push(m),
    };
    ctx.filteredAiReviewItems = methods.filteredAiReviewItems.bind(ctx);
    ctx.addAiReviewToWaBatch = methods.addAiReviewToWaBatch.bind(ctx);
    ctx.copyAiReviewWaBatch = methods.copyAiReviewWaBatch.bind(ctx);
    ctx.clearAiReviewWaBatch = methods.clearAiReviewWaBatch.bind(ctx);

    assert.equal(ctx.addAiReviewToWaBatch(), true);
    assert.equal(ctx.addAiReviewToWaBatch(), true); // same key updates instead of duplicating
    assert.equal(ctx.waBatchQueue.length, 1);

    ctx.aiReviewDlg = {
      purchaseId: 'p2',
      itemFilter: 'all',
      header: { invoice_no: 'N2', supplier_name: 'Sup B', purchase_date: '2026-12-30' },
      items: [{ _key: '2', raw_name: 'ITEM B', qty: 2, unit_name: 'BAL', effective_hpp: 25000 }],
    };
    assert.equal(ctx.addAiReviewToWaBatch(), true);
    assert.equal(ctx.waBatchQueue.length, 2);

    assert.equal(await ctx.copyAiReviewWaBatch(), true);
    assert.equal(ctx.waBatchQueue.length, 0);
    assert.match(copied, /1\. ITEM A/);
    assert.match(copied, /2\. ITEM B/);
    assert.equal(toasts[toasts.length - 1], 'Batch WA disalin (2 nota)');

    ctx.clearAiReviewWaBatch();
    assert.equal(ctx.waBatchQueue.length, 0);
  } finally {
    if (prevNav === undefined) {
      delete globalThis.navigator;
    } else {
      Object.defineProperty(globalThis, 'navigator', { configurable: true, value: prevNav });
    }
  }
});

test('Issue #170: crop geometry clamping & edit manual Total Nota pada Olah Nota', async () => {
  const {
    createDefaultCropRect,
    updateCropRectDrag,
    computeCropPixelBounds,
    createReceiptCaptureMethods,
  } = await import('../../web/static/js/receiptCapture.js?v=20261230f');

  const def = createDefaultCropRect();
  assert.deepEqual(def, { x: 0, y: 0, w: 1, h: 1 });

  // Moving beyond boundaries clamps cleanly inside [0..1]
  const moved = updateCropRectDrag({ x: 0.05, y: 0.05, w: 0.9, h: 0.65 }, 'move', -0.5, 0.9);
  assert.equal(moved.x, 0);
  assert.equal(Math.round((moved.y + moved.h) * 1000) / 1000, 1);

  // Edge handles (top, bottom, left, right) shrink straight edges
  const pulledBottom = updateCropRectDrag(def, 's', 0, -0.4);
  assert.equal(pulledBottom.x, 0);
  assert.equal(pulledBottom.w, 1);
  assert.equal(Math.round(pulledBottom.h * 100), 60);
  const pulledTop = updateCropRectDrag(def, 'n', 0, 0.25);
  assert.equal(Math.round(pulledTop.y * 100), 25);
  assert.equal(Math.round(pulledTop.h * 100), 75);
  const pulledLeft = updateCropRectDrag(def, 'w', 0.2, 0);
  assert.equal(Math.round(pulledLeft.x * 100), 20);
  assert.equal(Math.round(pulledLeft.w * 100), 80);
  const pulledRight = updateCropRectDrag(def, 'e', -0.3, 0);
  assert.equal(Math.round(pulledRight.w * 100), 70);

  // Shrinking bottom-right past minSize stops at minSize (0.08)
  const shrunk = updateCropRectDrag({ x: 0.1, y: 0.1, w: 0.5, h: 0.5 }, 'se', -0.9, -0.9, 0.08);
  assert.equal(Math.round(shrunk.w * 100), 8);
  assert.equal(Math.round(shrunk.h * 100), 8);

  // Pixel bounds conversion
  const px = computeCropPixelBounds({ x: 0.1, y: 0.2, w: 0.5, h: 0.4 }, 1000, 2000);
  assert.deepEqual(px, { sx: 100, sy: 400, sw: 500, sh: 800 });

  // Manual Total Nota edit updates grand_total & clears tax_user_edited
  const methods = createReceiptCaptureMethods({ apiClient: {} });
  const ctx = {
    aiReviewDlg: {
      dirty: false,
      header: { grand_total: 5979000, paper_grand_total: 5979000, grand_total_display: '5.979.000', tax_user_edited: true },
    },
    markAiReviewDirty() { this.aiReviewDlg.dirty = true; },
  };
  ctx.onAiGrandTotalInput = methods.onAiGrandTotalInput.bind(ctx);
  ctx.onAiGrandTotalInput('1244000');
  assert.equal(ctx.aiReviewDlg.header.grand_total, 1244000);
  assert.equal(ctx.aiReviewDlg.header.paper_grand_total, 1244000);
  assert.equal(ctx.aiReviewDlg.header.grand_total_display, '1.244.000');
  assert.equal(ctx.aiReviewDlg.header.tax_user_edited, false);
  assert.equal(ctx.aiReviewDlg.dirty, true);
  assert.equal(createPosApp().showCropReceiptPhoto, true);
});

test('Issue #172: _refreshPurchaseAfterAiDone mempertahankan queueMode beranda agar tombol Lewati tetap tampil', async () => {
  const { createReceiptCaptureMethods } = await import('../../web/static/js/receiptCapture.js?v=20261230f');
  const { apiClient: liveApi } = await import('../../web/static/js/api.js?v=20261230f');
  const prevGetPurchase = liveApi.getPurchase;
  liveApi.getPurchase = async (id) => ({
    id,
    status: 'DRAFT',
    payment_status: 'UNKNOWN',
    invoice_no: 'SI.2026.11.02449',
    purchase_date: '2026-11-30',
    photos: [{ id: 'ph1', photo_url: '/media/1.webp', rotation_deg: 0 }],
    items: [],
  });
  try {
    const methods = createReceiptCaptureMethods({ apiClient: liveApi });
    const ctx = {
      dataSource: 'api',
      suppliers: [],
      products: [],
      purchases: [],
      aiExtractionsByPurchaseId: {},
      aiReviewDlg: {
        open: true,
        purchaseId: 'pur-172',
        queueMode: 'beranda',
        activeTab: 'items',
        itemFilter: 'all',
        activeItemKey: '',
        dirty: false,
        committing: false,
      },
      _hydrateAiReviewFromExtraction: methods._hydrateAiReviewFromExtraction,
      _buildAiUnitOptions: () => [],
      _buildAiItemUnitsFromProduct: () => [],
      _upsertPurchaseLocal() {},
      pushToast() {},
    };
    ctx._refreshPurchaseAfterAiDone = methods._refreshPurchaseAfterAiDone.bind(ctx);
    await ctx._refreshPurchaseAfterAiDone('pur-172', { id: 'ext-1', status: 'READY_REVIEW', extracted_json: { items: [] } });
    assert.equal(ctx.aiReviewDlg.queueMode, 'beranda');
  } finally {
    liveApi.getPurchase = prevGetPurchase;
  }
});

test('Issue #174: _hydrateAiReviewFromExtraction mengutamakan Netto hasil AI & menampilkan info diskon baris', async () => {
  const {
    createReceiptCaptureMethods,
    computeAiRowLineSubtotal,
    computeAiReviewTotalDiff,
    formatAiRowDiscountSummary,
  } = await import('../../web/static/js/receiptCapture.js?v=20261230f');
  const methods = createReceiptCaptureMethods({ apiClient: {} });
  const ctx = {
    suppliers: [],
    products: [],
    _buildAiUnitOptions: () => [],
    _buildAiItemUnitsFromProduct: () => [],
  };
  ctx._hydrateAiReviewFromExtraction = methods._hydrateAiReviewFromExtraction.bind(ctx);

  const hydrated = ctx._hydrateAiReviewFromExtraction(
    { id: 'pur-174', status: 'DRAFT', invoice_no: 'CDN/405/26/0020664', purchase_date: '2026-12-16', total_amount: 78257 },
    {
      id: 'ext-174',
      status: 'READY_REVIEW',
      extracted_json: {
        invoice_number: 'CDN/405/26/0020664',
        grand_total: 78257,
        items: [
          { raw_name: 'OVAL CLIP TOHO', qty: 3, unit: 'RENCENG', unit_price: 17716, line_discount: 0, line_subtotal: 53147 },
          { raw_name: 'NATAKU KELAPA', qty: 2, unit: 'PCS', unit_price: 5500, line_discount: 2000, discount_percent: '7', line_subtotal: 8370 },
          { raw_name: 'NATAKU MANGGA', qty: 2, unit: 'PCS', unit_price: 5500, line_discount: 2000, discount_percent: '7', line_subtotal: 8370 },
          { raw_name: 'NATAKU LECY', qty: 2, unit: 'PCS', unit_price: 5500, line_discount: 2000, discount_percent: '7', line_subtotal: 8370 },
        ],
      },
    }
  );

  assert.equal(hydrated.items[0].use_line_total_for_hpp, true);
  assert.equal(hydrated.items[1].use_line_total_for_hpp, true);
  assert.equal(computeAiRowLineSubtotal(hydrated.items[0]), 53147);
  assert.equal(computeAiRowLineSubtotal(hydrated.items[1]), 8370);

  const diff = computeAiReviewTotalDiff(hydrated.header, hydrated.items);
  assert.equal(diff.itemsTotal, 78257);
  assert.equal(diff.diff, 0);

  // 1-rupiah rounding difference should NOT claim a line discount
  assert.equal(formatAiRowDiscountSummary(hydrated.items[0]), '');
  // Real discount shows discount info clearly
  const discText = formatAiRowDiscountSummary(hydrated.items[1]);
  assert.match(discText, /Diskon baris: −Rp 2\.630/);
  assert.match(discText, /7%/);
});

test('Issue #176: filterWaItemsNeedingPrice melewati barang berharga & buildAiReviewWaBatchMessage deduplikasi lintas nota', async () => {
  const {
    filterWaItemsNeedingPrice,
    buildAiReviewWaBatchMessage,
    createReceiptCaptureMethods,
  } = await import('../../web/static/js/receiptCapture.js?v=20261230f');

  const catalog = [
    { id: 'prod-priced-unit', is_active: true, retail_price: 0, units: [{ unit_name: 'KG', retail_price: 15000 }] },
    { id: 'prod-unpriced', is_active: true, retail_price: 0, units: [{ unit_name: 'ZAK', retail_price: 0 }] },
    { id: 'prod-inactive', is_active: false, retail_price: 12000, units: [] },
  ];

  const filtered = filterWaItemsNeedingPrice([
    { raw_name: 'GULA DINGIN', product_id: 'prod-priced-unit', qty: 1, unit_name: 'ZAK', effective_hpp: 250000 },
    { raw_name: 'KANJI LUSHA', product_id: 'prod-unpriced', qty: 2, unit_name: 'ZAK', effective_hpp: 430000 },
    { raw_name: 'BARANG BARU', product_id: '', qty: 1, unit_name: 'PCS', effective_hpp: 10000 },
    { raw_name: 'NONAKTIF', product_id: 'prod-inactive', qty: 1, unit_name: 'PCS', effective_hpp: 9000 },
  ], catalog);

  assert.equal(filtered.skippedPriced, 1);
  assert.equal(filtered.items.length, 3);
  assert.deepEqual(filtered.items.map((r) => r.raw_name), ['KANJI LUSHA', 'BARANG BARU', 'NONAKTIF']);

  // Deduplikasi lintas nota pada Batch WA (case-insensitive & whitespace-normalized)
  const batchText = buildAiReviewWaBatchMessage([
    {
      header: { invoice_no: 'QA-001', supplier_name: 'Sup A', purchase_date: '2026-11-01' },
      items: [
        { raw_name: 'TEPUNG KETAN 500GR', qty: 2, unit_name: 'DUS', effective_hpp: 383000 },
        { raw_name: 'MARJAN MELON', qty: 12, unit_name: 'BTL', effective_hpp: 10377 },
      ],
    },
    {
      header: { invoice_no: 'QA-002', supplier_name: 'Sup A', purchase_date: '2026-11-10' },
      items: [
        { raw_name: '  tepung   ketan 500gr ', qty: 3, unit_name: 'DUS', effective_hpp: 383000 },
      ],
    },
    {
      header: { invoice_no: 'QA-003', supplier_name: 'Sup B', purchase_date: '2026-11-12' },
      items: [
        { raw_name: 'MYCHIZ KEJU', qty: 1, unit_name: 'PAK', effective_hpp: 81680 },
      ],
    },
  ]);

  // QA-002 seluruh itemnya duplikat sehingga bloknya tidak ditampilkan, total jadi 2 Nota & 3 barang
  assert.match(batchText, /^\*Cek Barang — 2 Nota\*/);
  assert.doesNotMatch(batchText, /QA-002/);
  assert.equal((batchText.match(/TEPUNG KETAN 500GR/gi) || []).length, 1);
  assert.match(batchText, /1\. TEPUNG KETAN 500GR/);
  assert.match(batchText, /2\. MARJAN MELON/);
  assert.match(batchText, /3\. MYCHIZ KEJU/);

  // Metode UI addAiReviewToWaBatch melewati semua barang yang sudah punya harga jual
  const methods = createReceiptCaptureMethods({ apiClient: {} });
  const toasts = [];
  const ctx = {
    products: catalog,
    waBatchQueue: [],
    isOlahNotaReadOnly: false,
    aiReviewDlg: {
      purchaseId: 'p-priced',
      itemFilter: 'all',
      header: { invoice_no: 'INV-1', supplier_name: 'Sup A' },
      items: [{ _key: '1', raw_name: 'GULA DINGIN', product_id: 'prod-priced-unit', qty: 1, unit_name: 'ZAK', effective_hpp: 250000 }],
    },
    pushToast: (m) => toasts.push(m),
  };
  ctx.filteredAiReviewItems = methods.filteredAiReviewItems.bind(ctx);
  ctx.addAiReviewToWaBatch = methods.addAiReviewToWaBatch.bind(ctx);

  assert.equal(ctx.addAiReviewToWaBatch(), false);
  assert.equal(ctx.waBatchQueue.length, 0);
  assert.equal(toasts[0], 'Semua barang (1) sudah punya harga jual');
});

