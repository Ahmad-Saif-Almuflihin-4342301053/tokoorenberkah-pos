/**
 * Thermal ESC/POS printer module for RPP02 (58mm/80mm) across Android & Desktop.
 * Supports Web Bluetooth (BLE), Web Serial (Bluetooth Classic SPP / COM),
 * Android RawBT Intent URI, and Browser Print fallback.
 */

export const PRINTER_PREFS_KEY = 'serambi_printer_prefs_v1';
export const SPP_SERVICE_UUID = '00001101-0000-1000-8000-00805f9b34fb';

export const BLE_CHUNK_SIZE = 20;
export const BLE_CHUNK_DELAY_MS = 15;
export const SERIAL_CHUNK_SIZE = 512;

export const KNOWN_BLE_PRINTER_SERVICES = Object.freeze([
  '000018f0-0000-1000-8000-00805f9b34fb', // RPP02N / generic thermal BLE
  'e7810a71-73ae-499d-8c15-faa9aef0c3f2',
  '49535343-fe7d-4ae5-8fa9-9fafd205e455',
  '0000ff00-0000-1000-8000-00805f9b34fb',
  '0000ae30-0000-1000-8000-00805f9b34fb',
  '0000ffe0-0000-1000-8000-00805f9b34fb',
  '6e400001-b5a3-f393-e0a9-e50e24dcca9e',
]);

export const KNOWN_BLE_WRITE_CHARACTERISTICS = Object.freeze([
  '00002af1-0000-1000-8000-00805f9b34fb',
  'bef8d6c9-9c21-4c9e-b632-bd58c1009f9f',
  '49535343-8841-43f4-a8d4-ecbe34729bb3',
  '0000ff02-0000-1000-8000-00805f9b34fb',
  '0000ae01-0000-1000-8000-00805f9b34fb',
  '0000ffe1-0000-1000-8000-00805f9b34fb',
  '6e400002-b5a3-f393-e0a9-e50e24dcca9e',
]);

const VALID_PRINTER_MODES = new Set(['bluetooth', 'serial', 'rawbt', 'browser']);

/** Detect browser capabilities for Web Bluetooth, Web Serial, and Android RawBT. */
export function detectPrinterCapabilities(
  nav = typeof navigator !== 'undefined' ? navigator : undefined,
  win = typeof window !== 'undefined' ? window : undefined
) {
  return {
    hasWebBluetooth: Boolean(nav?.bluetooth?.requestDevice),
    hasWebSerial: Boolean(nav?.serial?.requestPort),
    isAndroid: /Android/i.test(nav?.userAgent || ''),
    isSecureContext: typeof win === 'undefined' ? true : win.isSecureContext !== false,
  };
}

/** Pick sensible default mode per platform based on available browser APIs. */
export function defaultPrinterMode(caps = detectPrinterCapabilities()) {
  if (caps.isAndroid) {
    return caps.hasWebBluetooth ? 'bluetooth' : 'rawbt';
  }
  if (caps.hasWebSerial) return 'serial';
  if (caps.hasWebBluetooth) return 'bluetooth';
  return 'browser';
}

/** Load persisted printer mode and paper width (defaults to 58mm for RPP02). */
export function loadPrinterPrefs(storage, caps = detectPrinterCapabilities()) {
  const fallback = { mode: defaultPrinterMode(caps), paperMm: 58 };
  if (!storage || typeof storage.getItem !== 'function') return fallback;
  try {
    const raw = storage.getItem(PRINTER_PREFS_KEY);
    if (!raw) return fallback;
    const parsed = JSON.parse(raw);
    const mode = VALID_PRINTER_MODES.has(parsed?.mode) ? parsed.mode : fallback.mode;
    const paperMm = Number(parsed?.paperMm) === 80 ? 80 : 58;
    return { mode, paperMm };
  } catch {
    return fallback;
  }
}

/** Persist printer preferences safely without throwing on storage quota/restrictions. */
export function savePrinterPrefs(storage, prefs = {}) {
  if (!storage || typeof storage.setItem !== 'function') return false;
  try {
    const mode = VALID_PRINTER_MODES.has(prefs.mode) ? prefs.mode : 'browser';
    const paperMm = Number(prefs.paperMm) === 80 ? 80 : 58;
    storage.setItem(PRINTER_PREFS_KEY, JSON.stringify({ mode, paperMm }));
    return true;
  } catch {
    return false;
  }
}

/** Build raw ESC/POS command string (ASCII + ESC/POS control bytes) for 32 or 48 columns. */
export function buildEscPosRaw({ store = {}, order = null, columns = 32, test = false } = {}) {
  const width = Number(columns) === 48 ? 48 : 32;
  const clean = (txt) =>
    String(txt ?? '')
      .replace(/[·•]/g, '-')
      .replace(/×/g, 'x')
      .replace(/[−—–]/g, '-')
      .replace(/[^\x20-\x7E]/g, ' ');
  const rp = (n) => `Rp ${Math.round(Number(n) || 0).toLocaleString('id-ID')}`;
  const lr = (left, right) => {
    const l = clean(left);
    const r = clean(right);
    const gap = Math.max(1, width - l.length - r.length);
    return `${l}${' '.repeat(gap)}${r}\n`;
  };
  const sep = `${'-'.repeat(width)}\n`;

  const ESC_INIT = '\x1B@';
  const ALIGN_CENTER = '\x1Ba\x01';
  const ALIGN_LEFT = '\x1Ba\x00';
  const BOLD_ON = '\x1BE\x01';
  const BOLD_OFF = '\x1BE\x00';
  const FEED_4_LINES = '\x1Bd\x04';

  let out =
    ESC_INIT +
    ALIGN_CENTER +
    BOLD_ON +
    clean(store.name || 'TOKO OREN BERKAH').toUpperCase() +
    '\n' +
    BOLD_OFF;
  if (store.address) out += clean(store.address) + '\n';
  if (store.phone) out += 'Telp: ' + clean(store.phone) + '\n';
  out += sep + ALIGN_LEFT;

  if (test || !order) {
    out += `TES PRINT THERMAL (${width} KOLOM)\n`;
    out += 'Printer Bluetooth siap dipakai.\n';
    out += `Waktu: ${new Date().toLocaleTimeString('id-ID')}\n`;
  } else {
    const statusText = {
      PAID: 'LUNAS',
      UNPAID: 'BELUM LUNAS',
      WAITING_APPROVAL: 'MENUNGGU KONFIRMASI',
      PENDING: 'ANTREAN',
      VOIDED: 'DIBATALKAN',
    }[order.status] || clean(order.status || '-');
    const fmtDate = (iso) => {
      const d = new Date(iso);
      if (!iso || Number.isNaN(d.getTime())) return '-';
      const fmt = new Intl.DateTimeFormat('id-ID', {
        timeZone: 'Asia/Jakarta',
        day: '2-digit',
        month: '2-digit',
        year: 'numeric',
        hour: '2-digit',
        minute: '2-digit',
        second: '2-digit',
        hour12: false,
      }).formatToParts(d);
      const part = (t) => fmt.find((p) => p.type === t)?.value || '';
      return `${part('day')}/${part('month')}/${part('year')}, ${part('hour')}.${part('minute')}.${part('second')}`;
    };
    out += lr('No', clean(order.order_number || '-'));
    out += lr('Tgl', fmtDate(order.ordered_at || order.created_at));
    const cashier = order.created_by_name || order.cashier_name;
    if (cashier) out += lr('Kasir', clean(cashier));
    out += lr('Plg', clean(order.customer_name || 'Pembeli Umum'));
    out += lr('Status', statusText);
    out += sep;
    for (const it of order.items || []) {
      out += clean(it.name || '') + '\n';
      const qtyLine = `${it.qty} ${it.unit || 'PCS'} x ${rp(it.unit_price)}`;
      const lineTotal =
        it.line_total != null ? Number(it.line_total) : Math.round((it.qty || 0) * (it.unit_price || 0));
      out += lr(qtyLine, rp(lineTotal));
    }
    out += sep;
    if (Number(order.discount_total || 0) > 0) {
      const subtotal =
        Number(order.subtotal) ||
        Number(order.grand_total || 0) + Number(order.discount_total || 0);
      out += lr('Subtotal', rp(subtotal));
      out += lr('Diskon', `-${rp(order.discount_total)}`);
    }
    out += BOLD_ON + lr('TOTAL', rp(order.grand_total)) + BOLD_OFF;
    if (order.status === 'UNPAID') {
      const paid = Number(order.paid_total || 0);
      const remaining = Math.max(0, Number(order.grand_total || 0) - paid);
      out += lr('DP / BAYAR', rp(paid));
      out += BOLD_ON + lr('SISA TAGIHAN', rp(remaining)) + BOLD_OFF;
    } else {
      const paid = Number(order.cash_received || order.paid_total || 0);
      const change =
        order.change_amount != null
          ? Number(order.change_amount)
          : Math.max(0, paid - Number(order.grand_total || 0));
      const method = { CASH: 'Tunai', QRIS: 'QRIS', TRANSFER: 'Transfer' }[order.payment_method] || 'Tunai';
      out += lr('Metode', method);
      out += lr(method === 'Tunai' ? 'Tunai' : 'Bayar', rp(paid));
      out += lr('Kembalian', rp(change));
    }
  }

  out += sep + ALIGN_CENTER + 'Terima kasih sudah berbelanja.\n' + FEED_4_LINES;
  return out;
}

/** Convert ESC/POS receipt string into raw byte array for Bluetooth/Serial transport. */
export function buildEscPosBytes(opts = {}) {
  const raw = buildEscPosRaw(opts);
  const bytes = new Uint8Array(raw.length);
  for (let i = 0; i < raw.length; i += 1) {
    bytes[i] = raw.charCodeAt(i) & 0xff;
  }
  return bytes;
}

/** Encode ESC/POS receipt into Base64 for RawBT intent payloads. */
export function buildEscPosReceiptBase64(opts = {}) {
  const out = buildEscPosRaw(opts);
  if (typeof btoa === 'function') {
    return btoa(out);
  }
  return Buffer.from(out, 'latin1').toString('base64');
}

/** Build RawBT launch URI using Android Intent URI on Android browsers. */
export function buildRawBtUrl(
  base64,
  { userAgent = typeof navigator !== 'undefined' ? navigator.userAgent : '' } = {}
) {
  if (/Android/i.test(userAgent || '')) {
    return `intent:base64,${base64}#Intent;scheme=rawbt;package=ru.a402d.rawbtprinter;end;`;
  }
  return `rawbt:base64,${base64}`;
}

const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

/** Fire-and-forget Bluetooth/Serial diagnostic log to backend stdout (visible in docker logs). */
export function sendPrinterLog(payload = {}) {
  try {
    if (typeof fetch !== 'function' || typeof window === 'undefined' || window.location?.protocol === 'file:') {
      return;
    }
    const body = JSON.stringify({
      event: String(payload.event || 'printer_event'),
      level: String(payload.level || 'info'),
      mode: String(payload.mode || ''),
      error_name: String(payload.error_name || ''),
      device: String(payload.device || ''),
      message: String(payload.message || ''),
      details: String(payload.details || ''),
      user_agent: typeof navigator !== 'undefined' ? String(navigator.userAgent || '') : '',
    });
    fetch('/api/v1/printer-logs', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body,
      keepalive: true,
    }).catch(() => {});
  } catch {
    // Logging must never break printing
  }
}

/** Discover a writable GATT characteristic from known or primary BLE printer services. */
export async function findWritableBleCharacteristic(server) {
  const services = [];
  const seenServiceUuids = new Set();

  const pushService = (svc) => {
    if (!svc) return;
    const id = String(svc.uuid || '').toLowerCase();
    if (id && seenServiceUuids.has(id)) return;
    if (id) seenServiceUuids.add(id);
    services.push(svc);
  };

  if (typeof server?.getPrimaryServices === 'function') {
    try {
      const discovered = await server.getPrimaryServices();
      for (const svc of discovered || []) pushService(svc);
    } catch {
      // Fallback to probing known UUIDs individually below
    }
  }

  if (typeof server?.getPrimaryService === 'function') {
    for (const uuid of KNOWN_BLE_PRINTER_SERVICES) {
      if (seenServiceUuids.has(uuid)) continue;
      try {
        const svc = await server.getPrimaryService(uuid);
        pushService(svc);
      } catch {
        // Service UUID not exposed on this printer
      }
    }
  }

  const preferred = new Set(KNOWN_BLE_WRITE_CHARACTERISTICS);
  let fallbackWritable = null;

  for (const svc of services) {
    if (typeof svc.getCharacteristics !== 'function') continue;
    let chars = [];
    try {
      chars = (await svc.getCharacteristics()) || [];
    } catch {
      continue;
    }
    for (const ch of chars) {
      const canWrite = Boolean(ch?.properties?.writeWithoutResponse || ch?.properties?.write);
      if (!canWrite) continue;
      const uuid = String(ch.uuid || '').toLowerCase();
      if (preferred.has(uuid)) return ch;
      if (!fallbackWritable) fallbackWritable = ch;
    }
  }

  if (fallbackWritable) return fallbackWritable;
  sendPrinterLog({
    event: 'ble_service_not_found',
    level: 'warn',
    mode: 'bluetooth',
    message: 'Layanan cetak BLE tidak ditemukan',
    details: `services=${services.map((s) => s?.uuid || '').filter(Boolean).join(',') || 'none'}`,
  });
  throw new Error('Layanan cetak BLE tidak ditemukan di perangkat ini (kemungkinan RPP02 tipe Bluetooth Classic SPP).');
}

/** Write ESC/POS bytes to a BLE GATT characteristic in small MTU-safe chunks. */
export async function writeBleBytes(
  device,
  characteristic,
  bytes,
  { chunkSize = BLE_CHUNK_SIZE, delayMs = BLE_CHUNK_DELAY_MS } = {}
) {
  let activeChar = characteristic;
  if (!device?.gatt?.connected) {
    const server = await device.gatt.connect();
    if (!activeChar) {
      activeChar = await findWritableBleCharacteristic(server);
    }
  }
  if (!activeChar) {
    throw new Error('Karakteristik tulis Bluetooth tidak tersedia.');
  }

  const size = Math.max(1, Number(chunkSize) || BLE_CHUNK_SIZE);
  for (let offset = 0; offset < bytes.length; offset += size) {
    const chunk = bytes.slice(offset, offset + size);
    if (activeChar.properties?.writeWithoutResponse && typeof activeChar.writeValueWithoutResponse === 'function') {
      await activeChar.writeValueWithoutResponse(chunk);
    } else if (typeof activeChar.writeValueWithResponse === 'function') {
      await activeChar.writeValueWithResponse(chunk);
    } else {
      await activeChar.writeValue(chunk);
    }
    if (delayMs > 0 && offset + size < bytes.length) {
      await sleep(delayMs);
    }
  }
  return activeChar;
}

/** Connect to a BLE thermal printer (e.g., RPP02N) via Web Bluetooth API. */
export async function connectBluetoothBlePrinter(
  nav = typeof navigator !== 'undefined' ? navigator : undefined
) {
  if (!nav?.bluetooth?.requestDevice) {
    throw new Error('Browser ini belum mendukung Web Bluetooth.');
  }
  const device = await nav.bluetooth.requestDevice({
    acceptAllDevices: true,
    optionalServices: [...KNOWN_BLE_PRINTER_SERVICES],
  });
  const server = await device.gatt.connect();
  let characteristic = await findWritableBleCharacteristic(server);

  return {
    type: 'ble',
    name: device.name || 'Printer Bluetooth',
    device,
    isConnected: () => Boolean(device.gatt?.connected),
    write: async (bytes) => {
      if (!device.gatt?.connected) {
        const reconnected = await device.gatt.connect();
        characteristic = await findWritableBleCharacteristic(reconnected);
      }
      characteristic = await writeBleBytes(device, characteristic, bytes);
    },
    disconnect: () => {
      try {
        device.gatt?.disconnect();
      } catch {
        // Ignore disconnect cleanup error
      }
    },
  };
}

/** Connect to a Bluetooth Classic SPP (RFCOMM) or USB/COM printer via Web Serial API. */
export async function connectSerialPrinter(
  nav = typeof navigator !== 'undefined' ? navigator : undefined
) {
  if (!nav?.serial?.requestPort) {
    throw new Error('Browser ini belum mendukung Web Serial.');
  }

  let port;
  try {
    port = await nav.serial.requestPort({
      allowedBluetoothServiceClassIds: [SPP_SERVICE_UUID],
    });
  } catch (err) {
    if (err?.name === 'TypeError') {
      port = await nav.serial.requestPort();
    } else {
      throw err;
    }
  }

  if (!port.writable) {
    await port.open({ baudRate: 9600 });
  }

  const info = typeof port.getInfo === 'function' ? port.getInfo() || {} : {};
  let name = 'Bluetooth/Serial Port';
  if (info.bluetoothServiceClassId) {
    name = 'Printer Bluetooth (SPP)';
  } else if (info.usbVendorId != null) {
    name = `Printer Serial (USB ${Number(info.usbVendorId).toString(16)})`;
  }

  return {
    type: 'serial',
    name,
    port,
    isConnected: () => Boolean(port.writable),
    write: async (bytes) => {
      if (!port.writable) {
        await port.open({ baudRate: 9600 });
      }
      const writer = port.writable.getWriter();
      try {
        for (let offset = 0; offset < bytes.length; offset += SERIAL_CHUNK_SIZE) {
          await writer.write(bytes.slice(offset, offset + SERIAL_CHUNK_SIZE));
        }
      } finally {
        writer.releaseLock();
      }
    },
    disconnect: async () => {
      try {
        await port.close();
      } catch {
        // Ignore close cleanup error
      }
    },
  };
}

/** Convert Bluetooth/Serial errors into actionable Indonesian hints for cashiers. */
export function formatPrinterError(err, mode, caps = detectPrinterCapabilities()) {
  sendPrinterLog({
    event: 'print_error',
    level: 'error',
    mode: mode || '',
    error_name: err?.name || '',
    message: String(err?.message || '').trim() || 'Unknown printer error',
    details: `isAndroid=${caps.isAndroid} hasBLE=${caps.hasWebBluetooth} hasSerial=${caps.hasWebSerial} secure=${caps.isSecureContext}`,
  });

  if (err?.name === 'NotFoundError') {
    if (mode === 'bluetooth') {
      return caps.isAndroid
        ? 'Pemilihan printer dibatalkan atau perangkat tidak ditemukan. Jika RPP02 tidak muncul di Bluetooth browser, gunakan mode RawBT.'
        : 'Pemilihan printer dibatalkan atau perangkat tidak ditemukan. Untuk RPP02 Bluetooth Classic di laptop, pair di OS lalu coba mode BT / Serial.';
    }
    if (mode === 'serial') {
      return 'Port printer tidak dipilih atau tidak ditemukan. Pastikan RPP02 sudah di-pair di Bluetooth laptop (COM / RFCOMM).';
    }
    return 'Pemilihan printer dibatalkan atau perangkat tidak ditemukan.';
  }

  if (err?.name === 'SecurityError' || caps.isSecureContext === false) {
    return 'Akses Bluetooth/Serial butuh HTTPS dan klik langsung dari pengguna.';
  }

  const msg = String(err?.message || '').trim();
  if (/Bluetooth Classic SPP/i.test(msg)) {
    return caps.isAndroid
      ? `${msg} Di HP Android, pindah ke mode RawBT.`
      : `${msg} Di Laptop Chrome/Edge, pindah ke mode BT / Serial atau Browser.`;
  }

  if (msg) {
    const fallbackHint = caps.isAndroid
      ? 'Coba mode RawBT atau Browser jika printer belum merespons.'
      : 'Coba mode BT / Serial atau Browser jika printer belum merespons.';
    return `${msg} ${fallbackHint}`;
  }

  return 'Gagal terhubung ke printer thermal. Coba periksa daya printer atau gunakan mode RawBT / Browser.';
}
