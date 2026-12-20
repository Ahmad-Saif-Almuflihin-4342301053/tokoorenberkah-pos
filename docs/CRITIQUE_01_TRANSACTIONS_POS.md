# CRITIQUE 01 — Transaksi, POS, Piutang, Thermal Print & Nota WhatsApp

**Ruang Lingkup:** `serambi-pos/` (Backend Go `internal/orders/`, SQL `migrations/` & `internal/db/queries/`, Frontend `web/static/js/app.js`, `web/static/js/api.js`, `web/static/js/thermalPrinter.js`, `web/prototype.html`, `web/src/input.css`).  
**Mode Audit:** *Read-only* (nol modifikasi `.go`, `.js`, `.html`, `.css`, `.sql`).  
**Sudut Pandang:** Senior POS Engineer & Financial/Inventory Systems Auditor.

---

## Ringkasan Eksekutif & Matriks Prioritas

Secara arsitektur inti, `serambi-pos` sudah memiliki fondasi yang jauh di atas POS UMKM rata-rata: perhitungan harga *server-side* (`internal/orders/service.go:L1190-L1358`), penguncian produk deterministik anti-deadlock (`sort.Strings(uniqueIDs)` di `internal/orders/service.go:L1123`), pengurangan FEFO per batch (`internal/orders/service.go:L1239-L1308`), dan pemisahan RBAC dasar `OWNER`/`MANAGER` vs `STAFF`.

Namun, pada jalur transaksi harian ditemukan **sejumlah cacat serius di titik temu UI–API–Skema–Akuntansi** yang berpotensi menyebabkan selisih kas, duplikasi antrean, salah klasifikasi metode pembayaran, hilangnya jejak diskon/pembayaran, hingga kegagalan kirim nota WhatsApp & cetak thermal di lapangan.

| Severity | Jumlah | Temuan Paling Mendesak |
| :--- | :---: | :--- |
| **CRITICAL** | 4 | (1) `AddInstallment` mem-bypass mode approval & limit kas STAFF serta tanpa idempotency key; (2) Tidak adanya opsi `TRANSFER` di UI checkout, DP, & cicilan (salah masuk `QRIS`); (3) `VoidOrder` tidak mengubah status `order_payments` & tanpa retur parsial/rekonsiliasi non-tunai; (4) `sendCartToQueue` saat edit pending memicu duplikasi order diam-diam untuk STAFF. |
| **HIGH** | 8 | Idempotency race condition (500 tanpa catch `23505`) & stale key saat keranjang berubah; `preferred_batch_code` & `discount_total` terpotong/hilang; fallback diam-diam ke `units[0]`; `ApproveOrder` mengikat kas ke shift aktif saat ini (bukan shift transaksi); `order_number` hardcoded `SRB-%04d`; `created_by` menampilkan UUID mentah & tanpa tanggal di detail order; `buildWhatsAppUrl` gagal untuk format `08xx`; markup `h-pengaturan` pecah & konflik default kertas 58mm vs 80mm. |
| **MEDIUM** | 8 | Tidak ada audit log `ORDER_APPROVED`; tidak ada `void_reason` min-10 di backend; `dp_method` tidak divalidasi sebelum Postgres CHECK; `cash_received <= 0` otomatis dianggap uang pas; tombol hapus keranjang tanpa konfirmasi & tombol submit cicilan tanpa `:disabled`; `lr()` ESC/POS overflow tanpa wrap; dead code `/api/print/thermal`; duplikasi template desktop vs mobile checkout. |
| **LOW** | 4 | Hardcoded `Toko Oren Berkah` / `Rp 500.000` di UI & struk; `baudRate: 9600` kaku & tanpa potong kertas/drawer kick; pemisah 32-dash statis pada `.print-only.print-80mm`; key `x-for` berpotensi tabrakan (`it.sku + it.unit`). |

---

## 1. Keranjang (`cart`), Perhitungan Harga & Alur Checkout

### 1.1 `HIGH` — `buildApiOrderPayload` Membuang `preferred_batch_code`, `discount_total`, `manual_price_override`, dan `channel`
- **Lokasi:** `web/static/js/app.js:L3376-L3394`, `web/static/js/app.js:L4858-L4863`, `web/static/js/app.js:L4938-L4944`, `internal/orders/service.go:L1247-L1251`, `internal/orders/service.go:L240-L242`.
- **Masalah:**
  - Frontend menyimpan `selected_batch_code` di keranjang (`app.js:L4863`) dan menyediakan `selectCartBatch()` (`app.js:L4938-L4944`), sementara backend sudah mendukung `it.PreferredBatchCode` (`internal/orders/service.go:L1247-L1251`). Namun `buildApiOrderPayload` (`app.js:L3388-L3392`) **tidak pernah mengirim field `preferred_batch_code`**. Pilihan batch oleh kasir/owner terbuang sia-sia di mode API.
  - Tidak ada field `discount_total`, `manual_price_override`, maupun `channel` di `buildApiOrderPayload` (`app.js:L3378-L3393`) dan tidak ada UI diskon di `txDialog` (`web/prototype.html:L3590-L3718`).
- **Dampak:** Fitur diskon & pemilihan batch di backend menjadi fitur mati / tidak sinkron dengan UI; di mode API, batch yang dikurangi selalu FEFO default meskipun kasir sudah memilih batch tertentu secara manual.
- **Rekomendasi:** Kirim `preferred_batch_code: c.selected_batch_code || ''` pada item payload di `buildApiOrderPayload`, dan hapus/sembunyikan `selectCartBatch` jika fitur pilih batch memang tidak diaktifkan di UI.

### 1.2 `HIGH` — Celah Diskon Backend: Tidak Persisten, Tanpa Alasan, dan Bisa 100% (`Rp 0`)
- **Lokasi:** `internal/orders/service.go:L240-L242`, `internal/orders/service.go:L372-L374`, `migrations/00001_init_core.sql:L229-L254`, `internal/db/queries/orders.sql:L65-L88`.
- **Masalah:**
  - Ketika `in.DiscountTotal > 0 && isMgmt`, server langsung memotong `grandTotal = maxInt64(0, grandTotal-in.DiscountTotal)`.
  - Tabel `orders` (`migrations/00001_init_core.sql:L229-L254`) **tidak memiliki kolom `subtotal_before_discount`, `discount_total`, maupun `discount_reason`**. Akibatnya setelah order tersimpan, baik `orderDetailDialog` maupun struk cetak (`thermalPrinter.js:L167-L173` mengharapkan `order.discount_total` dan `order.subtotal`) tidak akan pernah bisa menampilkan besaran diskon atau harga asli sebelum diskon.
  - `DiscountTotal` juga bisa melebihi `grandTotal` sehingga menghasilkan nota `Rp 0` tanpa peringatan atau pencatatan `activity_logs`.
- **Rekomendasi:** Tambahkan validasi `in.DiscountTotal < grandTotal` (atau tolak negatif & lebih besar dari subtotal), catat `discount_total` & `discount_reason` di metadata `activity_logs` (jangka pendek tanpa ubah skema) dan tambahkan kolom `discount_total` di migrasi berikutnya sebelum UI diskon dibuka.

### 1.3 `HIGH` — Idempotency Race Condition di Backend & Key Basi (*Stale*) Saat Keranjang Diedit di Frontend
- **Lokasi:** `internal/orders/service.go:L197-L208`, `internal/orders/service.go:L274-L296`, `web/static/js/app.js:L3366-L3374`, `web/static/js/app.js:L4833-L4910`, `web/static/js/app.js:L5216-L5235`, `web/static/js/api.js:L162-L166`.
- **Masalah:**
  - **Backend race:** `CreateOrder` mengecek `GetOrderByIdempotencyKey` *sebelum* `q.CreateOrder` (`service.go:L197-L208`). Dua request konkuren dengan `Idempotency-Key` yang sama dapat sama-sama menerima `pgx.ErrNoRows`, lalu request kedua gagal menabrak constraint `UNIQUE (tenant_id, idempotency_key)` (`migrations/00001_init_core.sql:L253`) dan memulangkan error 500 mentah alih-alih `Replayed: true`.
  - **Frontend stale key:** `_pendingIdemKey` hanya direset di `clearCart()` (`app.js:L5233`) dan setelah respons sukses (`app.js:L5335`, `L5480`). Jika checkout gagal akibat timeout jaringan (padahal server sudah terlanjur commit), lalu kasir mengubah isi keranjang (qty/satuan/pelanggan) dan menekan simpan lagi, frontend tetap mengirim `_pendingIdemKey` lama — server akan me-replay **order lama dengan item lama**.
  - **Tanpa Idempotency di `ConfirmPendingOrder`:** `apiClient.confirmOrder` (`api.js:L162-L166`) tidak mengirim header `Idempotency-Key`. Jika timeout terjadi pasca-commit, retry akan ditolak dengan pesan *"hanya antrean PENDING yang dapat dikonfirmasi"*, membuat kasir mengira pembayaran gagal.
- **Rekomendasi:**
  - Tangani Postgres SQLSTATE `23505` pada `CreateOrder` dengan me-rollback & me-query ulang `GetOrderByIdempotencyKey` untuk dikembalikan sebagai `Replayed: true`.
  - Reset `_pendingIdemKey` setiap kali *fingerprint* keranjang + pelanggan + metode bayar berubah (simpan `_pendingIdemSig = hash(payload)` di `nextOrderIdempotencyKey(payload)`).

### 1.4 `CRITICAL` — Metode Bayar `TRANSFER` Hilang di Seluruh UI Checkout (Mobile & Desktop)
- **Lokasi:** `web/prototype.html:L3046-L3049` (desktop), `web/prototype.html:L3735-L3740` (mobile `txDialog`), `web/prototype.html:L3145` & `L3835` (DP), `internal/orders/service.go:L994`, `internal/orders/service.go:L1025`.
- **Masalah:** Backend secara eksplisit membedakan `CASH`, `QRIS`, dan `TRANSFER` (termasuk aturan mode `HYBRID` di mana `TRANSFER` oleh `STAFF` **wajib** masuk `WAITING_APPROVAL` di `service.go:L1025`). Namun di UI:
  - Tombol pilih metode bayar utama hanya menampilkan `Tunai`, `QRIS Dinamis`, `Belum Bayar / DP`, dan `Pending / Antrean`. **Tidak ada tombol `Transfer Bank`.**
  - Tombol DP berlabel `"DP QRIS / Transfer"` (`prototype.html:L3145`, `L3835`) justru mengeset `dpMethod = 'QRIS'`.
- **Dampak:** Kasir terpaksa mencatat transfer bank sebagai `QRIS` (langsung `PAID` tanpa cek mutasi di mode `HYBRID`!) atau `CASH` (merusak `expected_cash` laci). Rekonsiliasi mutasi bank vs QRIS menjadi kacau total.
- **Rekomendasi:** Pisahkan tombol `Transfer` secara eksplisit di checkout utama, metode DP, dan dialog cicilan. Pastikan saat `STAFF` memilih `TRANSFER` di mode `HYBRID`, tombol CTA berubah menjadi *"Simpan ke Cek Mutasi Owner"*.

### 1.5 `HIGH` — Fallback Diam-Diam ke `units[0]` Saat Satuan Tidak Cocok & Validasi Harga Manual Lemah
- **Lokasi:** `internal/orders/service.go:L1222-L1227`, `internal/orders/service.go:L1360-L1363`, `internal/orders/service.go:L1413-L1415`.
- **Masalah:**
  - Pada `priceAndDeductItems` (`service.go:L1222-L1224`): jika `it.Unit` dari klien tidak ditemukan (mis. typo, satuan baru dihapus/diganti nama, atau payload basi), server **diam-diam mengganti satuan ke `units[0]`** alih-alih mengembalikan `ErrInvalidInput`. Risiko menjual `1 DUS` seharga `1 PCS` (atau sebaliknya) sangat nyata.
  - Pada `resolveServerUnitPrice` (`service.go:L1361-L1363`): `manualOverride != nil && *manualOverride > 0` diam-diam mengabaikan nilai `0` atau negatif tanpa error.
  - Pada `finalizeMoneyFields` (`service.go:L1413-L1415`): jika `in.CashReceived <= 0`, server diam-diam mengasumsikan `recv = grandTotal` (uang pas).
  - Pada `internal/orders/service.go:L1001-L1005`: `dpMeth` tidak divalidasi terhadap `CASH|QRIS|TRANSFER`; nilai tidak valid lolos ke Postgres CHECK constraint (`migrations/00001_init_core.sql:L290`) dan menjadi error 500.
- **Rekomendasi:** Hapus fallback `units[0]` (tolak dengan `ErrInvalidInput`), validasi `dpMeth` dan `manualOverride > 0`, serta wajibkan `in.CashReceived >= grandTotal` dari klien.

### 1.6 `MEDIUM` — Celah Pengalaman & Integritas di Keranjang (`app.js`)
- **Lokasi:** `web/static/js/app.js:L3629`, `L4833-L4880`, `L4845`, `L4846-L4848`, `L5229-L5235`, `internal/orders/service.go:L1282-L1321`, `web/prototype.html:L3550`, `L3566`, `L3778-L3782`.
- **Temuan:**
  1. **Auto-fill uang pas (`app.js:L3629`):** `enterPayStep()` langsung mengisi `cashReceivedInput = formatRupiahValue(this.cartTotal)`. Mempercepat demo, tetapi di kasir sibuk rawan kasir langsung tekan *Simpan* tanpa menghitung uang fisik atau salah input kembalian.
  2. **Tidak ada batas/peringatan stok saat tambah keranjang (`app.js:L4833-L4880`, `L5216-L5227`):** Kasir baru tahu stok kurang setelah selesai memilih metode bayar dan menekan *Submit* di Langkah 2.
  3. **Hapus semua tanpa konfirmasi (`app.js:L5229-L5235`, `prototype.html:L3550`):** Satu ketukan tidak sengaja pada `"Hapus semua"` langsung melenyapkan puluhan item di keranjang tanpa undo atau konfirmasi.
  4. **Strict equality `===` pada `product_id` (`app.js:L4847`, `L4896`):** Berbeda dari bagian lain yang memakai `String(...)`, perbandingan ketat berisiko membuat item duplikat jika tipe ID berbeda.
  5. **`cost_price` undefined untuk `STAFF` → `NaN` (`app.js:L4845`):** `Math.round(product.cost_price * selectedUnit.conversion)` menghasilkan `NaN` ketika HPP disensor backend; tidak berdampak ke DB tetapi merusak `cartTotalHpp` (`app.js:L3839-L3841`).
  6. **Teks batas tunai hardcoded (`prototype.html:L3778-L3782`):** Menampilkan *"Di atas batas tunai Rp 500.000"* secara statis alih-alih membaca `store.cashApprovalLimit`, dan getter `staffCashExceedsLimit` (`app.js:L3885-L3887`) mengabaikan `staff_payment_mode` serta kondisi `cashApprovalLimit === 0`.
  7. **`InsertStockMovement` tanpa `ReferenceID` & error dibuang (`internal/orders/service.go:L1282-L1291`, `L1313-L1321`):** Pergerakan `SALE_OUT` dicatat *sebelum* `ord` dibuat, sehingga tidak punya tautan `order_id` (`ReferenceID` kosong) untuk rekonsiliasi kartu stok; error insert pun diabaikan (`_, _ =`). Selain itu, saat `FeatureAllowNegativeStock` aktif dan batch habis (`service.go:L1302-L1304`), selisih `remNeed` tidak dicatat sebagai `stock_movements`.
  8. **Duplikasi template checkout (`prototype.html:L3046-L3340` vs `L3735-L3885`):** Form pembayaran diduplikasi penuh antara panel desktop dan `txDialog` mobile sehingga bug (seperti hilangnya tombol `TRANSFER`) muncul dua kali.

---

## 2. Format Kode Transaksi / Nomor Struk (`order_number`)

### 2.1 `HIGH` — Prefix Hardcoded `SRB-` untuk Semua Tenant & Tanpa Komponen Tanggal
- **Lokasi:** `internal/orders/service.go:L255-L262`, `internal/db/queries/orders.sql:L1-L6`, `migrations/00001_init_core.sql:L252`.
- **Implementasi saat ini:**
  ```go
  seq, err := q.NextTenantCounter(ctx, sqlc.NextTenantCounterParams{
      TenantID:   p.TenantID,
      CounterKey: "order_number",
  })
  orderNumber := fmt.Sprintf("SRB-%04d", seq)
  ```
- **Masalah:**
  1. **Tidak multi-tenant friendly:** Semua tenant (selain Toko Oren Berkah / Serambi) dipaksa memakai prefix `SRB-`.
  2. **Tanpa tanggal / reset harian/bulanan:** Pelanggan maupun owner tidak bisa langsung membaca kapan nota diterbitkan hanya dari nomor struk (mis. untuk pelacakan komplain lewat WhatsApp).
  3. **Panjang digit melebar setelah 9.999:** Dari `SRB-9999` melompat menjadi `SRB-10000`, membuat perataan kolom struk 32 kolom dan pembacaan lisan semakin repot.
  4. **Celah nomor urut (gaps) saat transaksi rollback:** `tenant_counters` memakai `ON CONFLICT DO UPDATE` di dalam transaksi Postgres (`orders.sql:L1-L6`). Ini **bagus** untuk menghindari duplikasi saat rollback (ikut rollback!), tetapi tetap mengunci satu baris counter per tenant sehingga pada lonjakan multi-kasir konkuren menjadi bottleneck kecil (masih sangat aman untuk skala UMKM).
  5. **Demo mode rawan tabrakan (`web/static/js/app.js:L5606-L5609`):** Menggunakan `this.orders.length + 101` dengan format `SRB-DEMO-0101` — tidak konsisten dengan backend (`SRB-0001`) dan bisa bentrok bila ada order terhapus/difilter.
- **Rekomendasi Format Ideal untuk Kasir & Pelanggan:**
  - Format: **`<PREFIX>-<YYMMDD>-<SEQ4>`** (contoh: `OB-261220-0042` atau `SRB-261220-0042`, di mana `<PREFIX>` diambil dari `tenant_settings.receipt_prefix` 2–4 huruf kapital, fallback slug).
  - Gunakan `counter_key = "order_number:261220"` (berdasar zona waktu `Asia/Jakarta`) agar nomor pendek mudah disebut di kasir (`"nota 42"`), **unik selamanya** karena `UNIQUE (tenant_id, order_number)` tetap terjaga oleh tanggal, dan otomatis mereset ke `0001` setiap pergantian hari.
  - Pertimbangkan **short display code** di layar antrean: tampilkan `#0042` besar di kartu antrean, dan kode lengkap `OB-261220-0042` pada struk & WA.

---

## 3. Detail Transaksi (`orderDetailDialog`)

### 3.1 `HIGH` — Nama Kasir Menampilkan UUID Mentah & Waktu Tanpa Tanggal
- **Lokasi:** `web/prototype.html:L3912-L3914`, `internal/orders/service.go:L1581`, `internal/orders/service.go:L1619`, `internal/orders/service.go:L1658`, `web/static/js/app.js:L3268-L3290`.
- **Masalah:**
  - `assembleOrderView` (`service.go:L1581`) mengisi `CreatedBy: o.CreatedBy.String()` yang berupa **UUID mentah** (mis. `8f3c2d10-...`), tanpa melakukan join/lookup nama kasir (`created_by_name`). Di UI (`prototype.html:L3913`), kasir dan owner membaca string UUID panjang yang tidak manusiawi.
  - Template `thermalPrinter.js:L154` dan `prototype.html:L5533` sudah mencari `created_by_name || cashier_name`, namun field tersebut **tidak pernah dikirim oleh backend**.
  - Waktu transaksi memakai `formatTimeHms(activeOrderDetail.ordered_at)` (`prototype.html:L3913`) yang hanya menampilkan jam `HH:MM:SS` **tanpa tanggal**. Untuk nota kemarin/minggu lalu, kasir tidak bisa membedakan tanggal transaksi dari modal detail.
- **Rekomendasi:** Sertakan `created_by_name`, `approved_by_name`, dan `voided_by_name` dari query `orders` (LEFT JOIN `users`), serta ubah tampilan ke format `20 Des 2026 · 14:32`.

### 3.2 `HIGH` — `voided_by` Hilang dari Response API & Tombol "Batalkan Nota" Muncul untuk STAFF
- **Lokasi:** `internal/orders/service.go:L1605-L1666`, `web/prototype.html:L3993`, `web/prototype.html:L4020-L4024`, `internal/orders/service.go:L629-L631`.
- **Masalah:**
  - `OrderOwnerView` dan `OrderPublicView` tidak mengembalikan field `voided_by`, sehingga baris audit di `prototype.html:L3993` (`"oleh " + activeOrderDetail.voided_by`) tampil **kosong** di mode API.
  - Tombol `"Batalkan Nota"` (`prototype.html:L4020-L4024`) **tidak dibatasi `role === 'OWNER'`**, padahal backend `VoidOrder` (`service.go:L629-L631`) langsung menolak `STAFF` dengan `403 Forbidden`. Ini menciptakan *dead-end UX* yang membingungkan kasir.
- **Rekomendasi:** Kembalikan `voided_by_name` di `assembleOrderView`, dan bungkus tombol `"Batalkan Nota"` dengan `role === 'OWNER'` (atau ganti dengan aksi *"Ajukan Batal"* jika memang diinginkan alur approval).

### 3.3 `MEDIUM` — Informasi Penting yang Kurang & Keterbacaan Enum Mentah
- **Lokasi:** `web/prototype.html:L3893-L4029`, `internal/orders/service.go:L1566-L1666`.
- **Daftar Kekurangan:**
  1. **Enum metode bayar mentah (`prototype.html:L3917`):** Menampilkan `CASH` / `QRIS` / `TRANSFER` alih-alih label Indonesia (`Tunai`, `QRIS`, `Transfer`).
  2. **Tidak ada riwayat cicilan / pembayaran (`payments[]`):** `assembleOrderView` tidak mengembalikan baris dari tabel `order_payments`. Untuk nota piutang yang dicicil 3 kali (mis. DP tunai, cicilan transfer, pelunasan QRIS), owner tidak bisa melihat siapa menerima tiap pembayaran, kapan, dan lewat metode apa.
  3. **Tidak ada `price_reason` di item detail (`prototype.html:L3931-L3936`):** Backend sudah menyimpan dan mengirim `price_reason` (`service.go:L1598`, `L1641`, mis. `"Grosir >= 10"` atau `"Harga Khusus"`), tetapi UI tidak menampilkannya — kasir/owner kebingungan saat harga jual berbeda dari rak.
  4. **Tidak ada `channel` (`POS` vs `WHATSAPP`), `queue_label`, `subtotal`/`discount_total`, `approved_by`, atau badge `cash_shift_id`:** Untuk transaksi WA atau yang disetujui Owner, tidak jelas siapa yang menyetujui dan masuk shift mana.
  5. **Nomor struk tidak *tap-to-copy*:** Pada `prototype.html:L3897`, `order_number` berukuran `text-xs` gabung status. Menambah tombol salin satu ketuk sangat membantu saat koordinasi di grup WA.
  6. **Potensi tabrakan `:key` (`prototype.html:L3929`):** `:key="it.sku + '-' + it.unit"` sebaiknya memakai `it.id || (it.product_id + '-' + it.unit + '-' + idx)`.

---

## 4. Void & Retur (`VoidOrder`)

### 4.1 `CRITICAL` — `VoidOrder` Tidak Memperbarui Status `order_payments` & Skema Tidak Mengenal `VOIDED`/`REFUNDED`
- **Lokasi:** `internal/orders/service.go:L628-L700`, `internal/db/queries/orders.sql:L215-L222`, `migrations/00001_init_core.sql:L292`.
- **Masalah:**
  - `MarkOrderVoided` (`orders.sql:L215-L222`) hanya mengubah `orders.status = 'VOIDED'`. Baris terkait di `order_payments` **tetap berstatus `CONFIRMED` atau `PENDING_APPROVAL` selamanya**.
  - Constraint `CHECK` pada `order_payments.status` (`migrations/00001_init_core.sql:L292`) hanya mengizinkan `('CONFIRMED', 'PENDING_APPROVAL', 'REJECTED')` — belum ada `'VOIDED'` atau `'REFUNDED'`.
  - Walaupun query laporan utama saat ini sudah memfilter `o.status IN ('PAID', 'UNPAID')` (`internal/db/queries/reports.sql:L24`) dan `o.status != 'VOIDED'` (`internal/db/queries/shifts.sql:L83`, `L93`), **query `CountOrderPaymentsByCashShift` (`shifts.sql:L102-L105`) masih menghitung pembayaran order yang sudah di-void**, dan setiap query/analitik baru di masa depan yang lupa melakukan JOIN ke `orders` akan langsung menggembungkan omzet/kas!
- **Rekomendasi:** Perluas CHECK constraint `order_payments.status` dengan `'VOIDED'` / `'REFUNDED'`, dan update seluruh baris `order_payments` menjadi `'VOIDED'` di dalam transaksi yang sama saat `VoidOrder` dijalankan.

### 4.2 `CRITICAL` — Tidak Ada Retur Parsial, Tukar Barang, Maupun Rekonsiliasi Refund Non-Tunai
- **Lokasi:** `internal/orders/service.go:L628-L700`, `internal/orders/service.go:L702-L756`, `internal/orders/service.go:L758-L846`.
- **Masalah:**
  1. **All-or-nothing Void:** Jika pembeli membeli 10 barang dan hanya mengembalikan 1 barang yang cacat/salah ukuran, kasir/owner **tidak bisa melakukan retur parsial atau tukar barang**. Mereka terpaksa membatalkan seluruh nota (mengganggu FEFO 9 barang lainnya!) dan membuat nota baru dari awal.
  2. **Refund QRIS/Transfer tidak tercatat:** `adjustShiftsOnVoid` (`service.go:L702-L756`) hanya melakukan query `SumOrderCashPaymentsByShift` (`payment_method = 'CASH'`, `orders.sql:L224-L232`). Ketika nota QRIS atau Transfer dibatalkan, tidak ada pencatatan status *"Perlu Refund ke Rekening Pembeli"* / `refund_method` / bukti transfer refund.
  3. **Void nota berumur lama bebas mengubah shift lampau yang sudah `CLOSED`:** `adjustShiftsOnVoid` (`service.go:L731-L753`) langsung menggeser `expected_cash` dan `variance` shift yang **sudah tutup** berhari-hari lalu tanpa batas waktu (void window) maupun jurnal *credit note* di hari pengembalian uang sebenarnya! Dalam praktik akuntansi POS, uang refund yang diambil dari laci **hari ini** seharusnya memotong shift **hari ini** (atau tercatat sebagai `cash_movement` bertipe `REFUND_OUT`), bukan memalsukan ulang histori variance shift kemarin.
  4. **Stok barang rusak ikut dikembalikan ke batch *sellable*:** `restoreOrderStockOnVoid` (`service.go:L758-L846`) selalu menambah balik `remaining_qty` ke batch asal (`RestoreProductBatchRemainingQty`). Tidak ada opsi *"Barang Rusak / Tidak Layak Jual"* saat membatalkan/retur barang yang sudah dibuka/rusak di tangan pembeli.
  5. **Error `InsertStockMovement` & `InsertActivityLog` diabaikan (`service.go:L683`, `L746`, `L784`, `L811`):** Jika penulisan log audit atau kartu stok gagal, void tetap ter-commit tanpa jejak.
- **Rekomendasi:**
  - Wajibkan pemeriksaan error pada `InsertStockMovement` & `InsertActivityLog` (gagal = rollback transaksi void).
  - Tambahkan alur `order_returns` (retur parsial per item + kondisi `RESTOCK` vs `DAMAGED` + pilihan sumber refund `CURRENT_SHIFT_CASH` / `TRANSFER_PENDING`).
  - Batasi `VoidOrder` hanya untuk nota *same-day* pada shift yang masih `OPEN`; untuk nota shift tertutup, arahkan ke alur Retur/Refund agar tutup buku shift historis bersifat *immutable*.

### 4.3 `MEDIUM` — Validasi Alasan & Otorisasi Void Tidak Konsisten Frontend–Backend
- **Lokasi:** `web/static/js/app.js:L5858-L5866`, `web/static/js/app.js:L5883-L5885`, `internal/orders/service.go:L629-L635`, `web/prototype.html:L4660-L4671`.
- **Masalah:**
  - Frontend memaksa `reason.length < 10`, sedangkan backend (`service.go:L633`) hanya menolak `cleanReason == ""` (1 karakter `"a"` lolos via API).
  - `VoidOrder` tidak meminta *step-up auth* (re-input PIN/password Owner) pada sesi yang dibiarkan terbuka di tablet kasir bersama.
  - Saat API mengembalikan error pada `submitVoid` (`app.js:L5883-L5885`), pesan hanya muncul di toast sementara modal tetap terbuka tanpa pesan `role="alert"` inline.
  - Pada `voidDialog` (`prototype.html:L4669`), tidak ada *visual disabled* (`opacity-50 pointer-events-none`) maupun teks `"Membatalkan..."` saat submit berjalan, serta tidak ada chip alasan cepat (*"Salah input qty"*, *"Salah metode bayar"*, *"Pembeli batal"*).

---

## 5. Antrean (`PENDING`) & Approval (`WAITING_APPROVAL`)

### 5.1 `CRITICAL` — Edit Antrean `PENDING` oleh Kasir (`STAFF`) Memicu Duplikasi Order Diam-Diam
- **Lokasi:** `web/static/js/app.js:L5329-L5342`, `internal/orders/service.go:L629-L631`.
- **Masalah:** Ketika user membuka order `PENDING` lalu menekan *"Simpan Antrean"* lagi (misalnya pembeli menambah barang sebelum bayar), `sendCartToQueue` melakukan:
  1. `apiClient.createOrder(payload)` → membuat **order `PENDING` baru**.
  2. `apiClient.voidOrder(prevId, { reason: 'Diperbarui ke antrean baru' })` dibungkus dalam **`catch {}` kosong**!
- **Dampak:** Karena `VoidOrder` **menolak `STAFF` dengan `403 Forbidden`** (`service.go:L629-L631`), setiap kali kasir memperbarui antrean, `prevId` **gagal di-void dan error-nya ditelan diam-diam**. Hasilnya: **2 order `PENDING` duplikat** menumpuk di antrean (atau bahkan saat jaringan Owner putus di tengah jalan). Selain itu, riwayat `VOIDED` Owner menjadi penuh sampah palsu *"Diperbarui ke antrean baru"*.
- **Rekomendasi:** Buat endpoint `PATCH /api/v1/orders/{id}` khusus untuk memperbarui isi order `PENDING` secara atomik (tanpa void-and-recreate!), dengan `LockOrderByID` dan cek `status == 'PENDING'`.

### 5.2 `HIGH` — `ApproveOrder` Mengikat Kas ke Shift Aktif *Saat Ini* (Salah Shift!) & Tanpa Activity Log
- **Lokasi:** `internal/orders/service.go:L434-L511`, `internal/db/queries/orders.sql:L108-L115`, `internal/db/queries/orders.sql:L168-L173`.
- **Masalah:**
  1. **Bug lintas shift:** Ketika `STAFF` menerima uang tunai di atas `cash_approval_limit` pada **Shift Pagi** (masuk `WAITING_APPROVAL` tanpa `cash_shift_id`), lalu Shift Pagi ditutup dan **Owner baru menekan Approve keesokan harinya saat Shift Besok sudah dibuka**, `ApproveOrder` (`service.go:L462-L469`) mengikat `cashShiftID` ke **Shift Besok** dan menambahkan `expected_cash` ke laci hari esok! Akibatnya: Shift Pagi surplus semu, Shift Besok minus semu.
  2. **Blocked saat laci tertutup:** Jika tidak ada shift terbuka saat Owner meng-approve nota tunai (`service.go:L466-L469`), approval gagal dengan `ErrShiftNotOpen` meskipun uang tunai sudah diterima lebih dulu oleh kasir atau sudah disetor langsung ke Owner!
  3. **Tidak ada tombol Tolak / *Reject* di `ApproveOrder`:** Jika mutasi Transfer/QRIS ternyata **tidak masuk**, Owner hanya punya opsi *"Batalkan Nota"* (`VoidOrder`) tanpa status `REJECTED` khusus.
  4. **Tidak ada `InsertActivityLog` di `ApproveOrder` (`service.go:L474-L509`):** Berbeda dari `AddInstallment` dan `VoidOrder`, aksi persetujuan uang bernilai besar tidak meninggalkan entri di `activity_logs`!
  5. **Tidak ada kolom `approved_at`:** Kita hanya punya `approved_by` (`migrations/00001_init_core.sql:L247`), tidak tahu kapan persetujuan dilakukan.
- **Rekomendasi:**
  - Simpan `created_shift_id` saat order `WAITING_APPROVAL` dibuat, atau saat approval tampilkan pilihan eksplisit kepada Owner (*"Masuk ke laci shift aktif sekarang"* vs *"Diterima langsung di luar laci / rekening"*).
  - Tambahkan `InsertActivityLog` untuk action `ORDER_APPROVED` dengan metadata `{order_number, amount, payment_method, shift_id}`.
  - Gunakan `ConfirmOrderPaymentsByOrder` (`orders.sql:L168-L173`) bersama `approved_at` dan pastikan ada check `rowsAffected > 0` agar tidak pernah terjadi konfirmasi kosong.

### 5.3 `HIGH` — Risiko *Race Condition* & Overselling pada `PENDING` serta Kebijakan `WAITING_APPROVAL`
- **Lokasi:** `internal/orders/service.go:L233-L235`, `internal/orders/service.go:L361-L367`, `internal/orders/service.go:L1047-L1053`, `internal/orders/service.go:L1669-L1685`.
- **Masalah:**
  - Order `PENDING` tidak memotong/mengunci stok (`payState.finalStatus != "PENDING"` di `service.go:L234`). Itu tepat untuk mencegah stok tertahan permanen oleh pembeli yang menghilang, **tetapi** `ConfirmPendingOrder` (`service.go:L361-L367`) dapat gagal bila stok habis oleh kasir lain dan **UI tidak menampilkan peringatan selisih harga atau stok real-time** saat `loadPendingToCheckout` (`app.js:L5704-L5731`) dibuka (sekaligus diam-diam mengubah harga lama ke harga live tanpa menandai item mana yang berubah!).
  - **`ShouldRequireOwnerApproval` (`service.go:L1669-L1685`) duplikat dengan `resolvePaymentOutcome` + `applyCashApprovalLimit` (`service.go:L985-L1053`)** dan sudah mulai *drift*: `ShouldRequireOwnerApproval` tidak mengecek `settings.StaffPaymentMode == "HYBRID"` pada cabang default (sebenarnya masih identik secara switch, tapi rawan meleset saat ada mode ke-4) dan **tidak pernah dipakai** di `CreateOrder`/`ConfirmPendingOrder` — berisiko menyesatkan saat membaca kode atau menulis tes.
  - **Batas nominal tunai (`StaffCashApprovalLimit`) bisa di-bypass dengan pecah nota (smurfing):** Jika batas Rp 500.000, kasir dapat memecah transaksi Rp 1.000.000 menjadi 2 nota Rp 500.000 berurutan (`grandTotal > limit`, bukan `>=`) tanpa pemicu deteksi.
  - **`PENDING` tanpa TTL / auto-expire:** Antrean yang ditinggal pembeli berbulan-bulan akan menumpuk selamanya di tab Antrean.
- **Rekomendasi:** Pada `loadPendingToCheckout`, tampilkan banner bila ada item yang harga/stoknya berubah sejak masuk antrean. Konsolidasikan logika approval ke satu fungsi tunggal yang dipanggil produksi dan unit test.

---

## 6. Cicilan / Kasbon / Piutang (`AddInstallment`)

### 6.1 `CRITICAL` — `AddInstallment` Mem-bypass `StaffPaymentMode` & `StaffCashApprovalLimit`, serta Tanpa Idempotency Key
- **Lokasi:** `internal/orders/service.go:L525-L625`, `web/static/js/app.js:L5787-L5848`, `web/static/js/api.js:L171-L175`, `web/prototype.html:L4693`.
- **Masalah:**
  1. **Bypass penuh kebijakan approval (`service.go:L571-L582`):** Siapa pun termasuk `STAFF` dapat mencatat cicilan/pelunasan **nominal berapa pun** dengan metode `CASH`, `QRIS`, maupun `TRANSFER`, dan server langsung menyimpannya sebagai `Status: "CONFIRMED"` dengan **`ApprovedBy: p.UserID` (STAFF meng-approve dirinya sendiri!)**. Aturan `APPROVAL_ONLY`, `HYBRID` (transfer wajib cek Owner), dan `StaffCashApprovalLimit` **sama sekali tidak dijalankan**.
  2. **Bypass shift bila `FeatureBlindCashShift` false (`service.go:L566` + `L1457`):** Pembayaran cicilan tunai oleh `STAFF` tidak wajib terikat ke shift terbuka bila flag blind shift dimatikan.
  3. **Tanpa Idempotency Key & tombol tanpa `:disabled`:** `apiClient.addInstallment` (`api.js:L171-L175`) tidak memakai `Idempotency-Key`, dan tombol submit `"Simpan Pembayaran"` di `prototype.html:L4693` **tidak memiliki `:disabled="isSubmitting"`**! Jika kasir/jaringan double-tap cicilan Rp 100.000 pada sisa piutang Rp 300.000, dua pembayaran Rp 100.000 akan masuk dan `expected_cash` menggelembung 2× lipat!
- **Rekomendasi:**
  - Wajibkan `Idempotency-Key` pada `POST /api/v1/orders/{id}/installments` dan tambahkan `:disabled="isSubmitting"` + spinner pada `prototype.html:L4693`.
  - Terapkan `resolvePaymentOutcome` / `applyCashApprovalLimit` pada cicilan yang diinput oleh `STAFF` (khususnya `TRANSFER` dan `CASH > limit`), sehingga cicilan tersebut berstatus `PENDING_APPROVAL` dan tidak mengurangi sisa piutang/menambah laci sebelum dikonfirmasi Owner.

### 6.2 `CRITICAL` — `orders.payment_method` Tertimpa & Tombol Cicilan `TRANSFER` Tidak Ada
- **Lokasi:** `internal/orders/service.go:L590-L596`, `internal/db/queries/orders.sql:L207-L213`, `web/prototype.html:L4686-L4689`, `web/static/js/app.js:L5830-L5842`.
- **Masalah:**
  - Setiap cicilan baru menjalankan `UpdateOrderPaymentProgress` (`orders.sql:L207-L213`) yang **menimpa kolom `orders.payment_method`** dengan metode cicilan terakhir. Jika DP Rp 200rb dibayar `CASH`, lalu pelunasan Rp 300rb dibayar `QRIS`, order header kini menyatakan seluruh transaksi Rp 500rb adalah `QRIS`! (Untungnya `order_payments` tetap menyimpan riwayat terpisah, namun `orders` header dan tampilan UI jadi menyesatkan serta tidak sinkron dengan mode demo `app.js:L5830-L5842` yang tidak menimpa `order.payment_method`).
  - Sama seperti checkout utama, `installmentDialog` (`prototype.html:L4686-L4689`) hanya punya tombol `Tunai` dan `"QRIS / Transfer"` (yang mengirim `'QRIS'`), sehingga pelunasan lewat transfer bank salah tercatat sebagai `QRIS`.
- **Rekomendasi:** Jangan timpa `orders.payment_method` bila sudah pernah ada pembayaran sebelumnya dengan metode berbeda (atau biarkan UI membaca `payments[]` untuk rincian multi-metode), dan pisahkan tombol `QRIS` vs `Transfer` di `installmentDialog`.

### 6.3 `HIGH` — Celah Validasi Pelanggan, Tanpa Limit Kredit, & Tanpa Tanggal Jatuh Tempo
- **Lokasi:** `internal/orders/service.go:L1057-L1072`, `web/static/js/app.js:L5444-L5456`, `migrations/00001_init_core.sql:L229-L254`.
- **Masalah:**
  - `validateDebtCustomer` (`service.go:L1057-L1072`) sudah baik karena mewajibkan pelanggan non-default dengan ≥10 digit nomor WA. Namun pengecekan hanya menghitung jumlah digit (nomor dummy seperti `0000000000` atau `1234567890` tetap lolos, tanpa validasi prefix `08`/`628` dan batas maksimum 15 digit).
  - Tidak ada **plafon piutang per pelanggan (*credit limit*)**, tidak ada **tanggal jatuh tempo (*due_date*)**, dan tidak ada **catatan/nomor referensi bukti transfer** saat mencatat DP/cicilan.
  - Tidak ada fitur **pembayaran gabungan / FIFO lintas nota**: jika satu pelanggan langganan (mis. `Dapur Melati`) punya 5 nota piutang dan membayar lump sum Rp 1.000.000, kasir harus menebak dan membagi nominal manual ke tiap nota.
  - Tidak ada **pengecekan status pelanggan aktif/diblokir** untuk mencegah pelanggan menunggak terus menambah bon baru.
- **Rekomendasi:** Tambahkan validasi regex nomor HP Indonesia (`^(08|628|8)\d{7,12}$`) di backend & frontend. Pertimbangkan kolom opsional `due_date` pada `orders` (saat `UNPAID`) dan `reference_note` pada `order_payments` (no. referensi transfer/nama pengirim) untuk memudahkan rekonsiliasi piutang.

---

## 7. Cetak Thermal (`thermalPrinter.js` & UI Pengaturan)

### 7.1 `HIGH` — Markup HTML `h-pengaturan` Rusak & Konflik Default Lebar Kertas `58mm` vs `80mm`
- **Lokasi:** `web/prototype.html:L2709-L2779`, `web/static/js/thermalPrinter.js:L59-L73`, `web/static/js/app.js:L2982`, `web/static/js/app.js:L2990-L2992`, `web/prototype.html:L4548-L4607`.
- **Masalah:**
  1. **HTML rusak di tab Pengaturan (`prototype.html:L2709-L2779`):** Tag pembuka `<div data-tour="thermal-settings" class="space-y-2.5 py-3">` **hilang** setelah `</button>` di `L2709`, sementara tag penutup `</div>` di `L2769` masih ada! Akibatnya `L2769` menutup `<div class="divide-y ...">` (`L2700`) lebih awal, membuat tombol Reset/Keluar (`L2771-L2778`) keluar dari container `divide-y` dan meninggalkan `</div>` yatim di `L2779` — serta selector tur interaktif `[data-tour="thermal-settings"]` (`app.js:L126`) hanya cocok di `profileDialog`, bukan di halaman Pengaturan desktop!
  2. **Default 58mm tersembunyi & tidak konsisten:** `thermalPrinter.js:L60-L61` secara diam-diam mengunci fallback default **`paperMm: 58`** (dengan komentar khusus perangkat *"for RPP02"*), padahal di `loadState()` (`app.js:L2982`) fallback legacy ditulis `Number(s.printerPaperMm) === 58 ? 58 : 80` (**default 80mm**!). Lebih buruk lagi, pada `receiptDialog` (`prototype.html:L4628-L4652`), tombol `"Cetak Struk"` **tidak menampilkan indikator ukuran kertas atau mode printer aktif** (mis. `"Cetak 58mm · BLE"`), sehingga kasir dengan printer 80mm kaget saat struk keluar sempit 32 kolom.
- **Rekomendasi:** Perbaiki tag pembuka `<div data-tour="thermal-settings">` di `prototype.html:L2710`. Satukan sumber default lebar kertas di satu tempat (`DEFAULT_PAPER_MM = 58` atau `80` eksplisit) dan tampilkan badge ringkas di tombol cetak `receiptDialog` (mis. `Cetak 58mm` / `Cetak 80mm` + ikon mode & tautan kecil ke pengaturan).

### 7.2 `MEDIUM` — `buildEscPosRaw`: Tidak Ada Word-Wrap, Overflow Kolom, Hardcoded Store & Status Salah
- **Lokasi:** `web/static/js/thermalPrinter.js:L89-L195`.
- **Masalah:**
  1. **`lr(left, right)` overflow (`thermalPrinter.js:L98-L103`):** `Math.max(1, width - l.length - r.length)` — bila panjang kiri + kanan melebihi 32 karakter (contoh: `"12.5 KG x Rp 145.000"` + `"Rp 1.812.500"` = 33+ karakter), baris tidak dipotong/dibungkus rapi dan memaksa printer membungkus harga di tengah angka ke baris berikutnya.
  2. **Nama barang & alamat tidak di-wrap per kata (`thermalPrinter.js:L120`, `L160`):** Terpotong di tengah kata pada kertas 32 kolom.
  3. **Hardcoded `'TOKO OREN BERKAH'` (`thermalPrinter.js:L117`):** Tidak cocok untuk multi-tenant bila `store.name` belum termuat.
  4. **Metode & kembalian salah untuk `WAITING_APPROVAL` & `VOIDED` (`thermalPrinter.js:L180-L190`):** Semua status selain `UNPAID` jatuh ke blok `else`:
     - Bila `order.payment_method` null/kosong, fallback hardcoded ke **`'Tunai'`** (`L186`).
     - Untuk nota `VOIDED`, tidak ada keterangan alasan batal atau penanda besar `*** DIBATALKAN ***`.
     - Untuk nota `WAITING_APPROVAL`, tetap mencetak `"Tunai / Kembalian: Rp 0"` padahal pembayaran belum terkonfirmasi.
     - Untuk `UNPAID`, hanya mencetak total `paid_total` tanpa `Metode DP` dan tidak mencetak nomor WA toko / jatuh tempo.
  5. **Tidak ada dukungan *auto-cutter* (`GS V`) & *cash drawer kick* (`ESC p`):** Di `thermalPrinter.js:L111` & `L193`, hanya ada `FEED_4_LINES` (`\x1Bd\x04`). Printer kasir 80mm meja umumnya butuh perintah potong kertas opsional dan tendang laci RJ11 untuk pembayaran tunai.
  6. **Tanpa preview WYSIWYG di `receiptDialog` (`prototype.html:L4636`):** Preview memakai `buildWhatsAppText(order).replace(/\*/g, '')`, bukan hasil `buildEscPosRaw` / tampilan lebar 32 vs 48 kolom sebenarnya.
- **Rekomendasi:** Implementasikan helper `wrapText(str, width)` dan `lrWrap(left, right, width)` di `thermalPrinter.js`. Gunakan teks/mode yang sama untuk preview `receiptDialog` agar *"what you see is what prints"*. Tambahkan toggle opsional `autoCut` dan `kickDrawer` untuk mode BLE/Serial.

### 7.3 `MEDIUM` — BLE, Web Serial, RawBT & Browser Fallback: Celah Lapangan & Dead Code
- **Lokasi:** `web/static/js/thermalPrinter.js:L217-L225`, `L288-L356`, `L359-L417`, `web/static/js/app.js:L5978-L6080`, `web/static/js/app.js:L6206-L6305`, `web/prototype.html:L5510-L5596`, `web/src/input.css:L530-L564`.
- **Masalah:**
  1. **Web Bluetooth `acceptAllDevices: true` (`thermalPrinter.js:L330`):** Menampilkan seluruh perangkat BLE sekitar (TWS, smartwatch, TV) kepada kasir. Selain membingungkan, ini memperlambat pairing ulang.
  2. **BLE throttling kaku (`thermalPrinter.js:L10-L11`, `L306-L318`):** `BLE_CHUNK_SIZE = 20` dan `BLE_CHUNK_DELAY_MS = 15`. Pada struk panjang 25 item (~1.800 byte), pengiriman memakan ~1,4 detik (atau lebih bila memakai `writeWithResponse`), sementara timeout di `app.js:L6238` dipatok 10 detik. Jika printer di-disconnect di tengah chunk, `write()` gagal parsial dan meninggalkan kertas setengah tercetak tanpa tombol *Cetak Ulang*.
  3. **Web Serial `baudRate: 9600` hardcoded (`thermalPrinter.js:L380`, `L398`):** Banyak printer thermal USB/serial 80mm menggunakan `19200` atau `115200` baud; baud salah menghasilkan karakter acak (garbage) tanpa pesan error.
  4. **RawBT tanpa deteksi kegagalan (`thermalPrinter.js:L217-L225`, `app.js:L6266-L6272`):** Mengarahkan `window.location.href = intent:...` — bila aplikasi RawBT belum terpasang di Android atau dibuka di iOS, pengalaman kasir terputus tanpa fallback otomatis.
  5. **Browser Print (`prototype.html:L5517`, `L5530`, `L5538`, `L5548`, `L5539` & `input.css:L536-L563`):**
     - Pemisah `--------------------------------` hardcoded **32 dash** bahkan ketika `printerPaperMm === 80` (`print-80mm`, lebar `76mm` / 48 kolom).
     - `:key="it.sku + it.unit"` (`prototype.html:L5539`) rawan tabrakan bila tidak ada delimiter `-`.
     - `@page { size: auto; margin: 2mm; }` (`input.css:L536-L539`) tidak membedakan ukuran halaman sehingga di Chrome Desktop banyak kasir masih harus mengatur margin/header-footer manual.
  6. **Dead code bridge `/api/print/status` & `/api/print/thermal` (`app.js:L5978-L6080`):** Memanggil endpoint `/api/print/status` dan `/api/print/thermal` yang **tidak ada** di backend Go `internal/` (zero hits), lengkap dengan hardcode `/dev/rfcomm0` dan pesan `"printer 58mm"`. Ini hanya menambah kebingungan pemeliharaan.
- **Rekomendasi:** Hapus dead code `checkThermalPrinterStatus` / `sendThermalPrintPayload` (atau pindahkan ke plugin bridge terpisah bila memang masih dipakai di deployment tertentu), buat garis pemisah dinamis sesuai `printerColumns`, dan sediakan opsi `baudRate` (`9600` / `19200` / `38400` / `115200`) hanya saat mode `serial` dipilih.

---

## 8. Rancangan Teknis Konkret: Kirim Nota WhatsApp (Gambar PNG / PDF, Zero Dependency Bloat)

### 8.1 Audit Masalah Kirim Nota WA Saat Ini
- **Lokasi:** `web/static/js/app.js:L5924-L5967`, `web/prototype.html:L4638`.
- **Cacat saat ini:**
  1. **Bug kritis nomor `08xx` (`app.js:L5964-L5966`):** `phone = cust?.phone_wa || ''` dimasukkan mentah ke `https://wa.me/${phone}?text=...`. WhatsApp **menolak format lokal `0812...`** (wajib format internasional tanpa `+` atau `0` depan: `62812...`).
  2. **Strict `===` pada `customer_id` (`app.js:L5963`):** `c.id === order?.customer_id` bisa gagal mencocokkan bila tipe ID berbeda; seharusnya `String(c.id) === String(order?.customer_id)`.
  3. **Teks polos mudah diedit pembeli & rapuh di grup WA:** Teks tanpa formatting visual mudah diubah angkanya saat diteruskan, tidak menyertakan metode bayar (QRIS/Transfer), tidak mencantumkan alasan void/status pending, dan mencetak `Telp: ` kosong bila data toko belum lengkap (`app.js:L5928-L5929`).
  4. **Zona waktu tidak eksplisit (`app.js:L5932`):** `new Date(order.ordered_at).toLocaleString('id-ID')` memakai timezone perangkat, bukan `Asia/Jakarta` seperti di `thermalPrinter.js:L140`.

### 8.2 Arsitektur Zero-Dependency (HTML5 Canvas + Web Share API + Fallback)

Tanpa menambahkan `html2canvas`, `jspdf`, atau library berat lain ke repo, gunakan **HTML5 Canvas 2D API native** yang sudah tersedia di semua browser modern (Chrome Android, Safari iOS, Desktop Edge/Chrome) — sama prinsipnya dengan renderer QR pada `web/static/js/qrisEmvco.js:L198` (`renderQrToCanvas`).

```mermaid
flowchart LR
    A["activeReceiptOrder + store"] --> B["renderReceiptToCanvas(order, store, opts)"]
    B --> C["Pass 1: Hitung Tinggi Dinamis (px)"]
    C --> D["Pass 2: Draw PNG @2x Retina (58mm/80mm)"]
    D --> E{"navigator.canShare({ files })?"}
    E -- "Ya (Mobile Android/iOS)" --> F["navigator.share({ files: [pngFile], text })"]
    E -- "Tidak (Desktop / Browser Lama)" --> G["Auto-download PNG + Clipboard Copy Image"]
    G --> H["Buka wa.me/628... dengan caption ringkas"]
    D --> I["Opsional: Cetak / Simpan PDF via window.print()"]
```

### 8.3 Spesifikasi Modul Baru: `web/static/js/receiptCanvas.js` (~220 baris ESM murni)

1. **Normalisasi Nomor WA Indonesia (`normalizeWaPhone(raw)`):**
   - Buang semua non-digit: `const d = String(raw || '').replace(/\D/g, '');`
   - Jika kosong → `''`
   - Jika diawali `08` → `'62' + d.slice(1)`
   - Jika diawali `8` → `'62' + d`
   - Jika diawali `62` → `d`
   - Validasi panjang `10 <= d.length <= 15`; selain itu return `''` agar tidak menghasilkan link rusak.

2. **Profil Lebar & DPI (`RECEIPT_LAYOUTS`):**
   | Ukuran | Lebar Logis CSS | Skala HiDPI (`dpr`) | Output PNG | Margin Horizontal | Font Utama |
   | :--- | :---: | :---: | :---: | :---: | :--- |
   | **58mm** (kompak WA) | `384 px` | `2` | `768 px` | `24 px` | `13px ui-monospace, monospace` + sans untuk judul |
   | **80mm** (detail B2B/SPPG) | `576 px` | `2` | `1152 px` | `32 px` | `14px ui-monospace, monospace` + sans untuk judul |

3. **Algoritma 2-Pass Render (`renderReceiptToCanvas({ store, order, paperMm = 58 })`):**
   - **Pass 1 (Measure Only):** Jalankan perintah layout *dry-run* dengan helper `wrapLines(ctx, text, maxWidth)` untuk menghitung tinggi total yang presisi (`totalHeight`) termasuk:
     - Header toko (opsional logo bila sudah ter-cache & same-origin agar tidak kena *tainted canvas* CORS), nama toko tebal, alamat ter-wrap, nomor telepon (hanya jika ada).
     - Badge/Watermark status visual (di sudut atas atau diagonal transparan 8%): `LUNAS` (hijau `#166534`), `BELUM LUNAS / PIUTANG` (merah `#991B1B`), `MENUNGGU KONFIRMASI` (amber `#92400E`), atau `DIBATALKAN` (merah + alasan void).
     - Meta nota: `No`, `Tanggal (WIB)`, `Kasir` (`created_by_name`), `Pelanggan`, `Antrean/Channel`.
     - Daftar item: nama barang ter-wrap + baris kanan-kiri `qty unit × harga` dan `line_total` + catatan tipis `price_reason` bila ada (mis. *Grosir ≥ 10*).
     - Ringkasan uang: `Subtotal`, `Diskon` (jika `> 0`), `TOTAL` besar & tegas, lalu blok kondisi (`UNPAID`: DP/Cicilan + Sisa Tagihan + riwayat `payments[]` bila tersedia; `PAID`: Metode + Tunai/Bayar + Kembalian).
     - Footer: *"Terima kasih sudah berbelanja"* + catatan kecil *"Struk digital sah diterbitkan oleh <store.name>"*.
     - Opsional QR kode pelunasan/referensi order via `renderQrToCanvas()` yang sudah ada di repo (zero dependency baru!).
   - **Pass 2 (Draw):** Set `canvas.width = width * dpr`, `canvas.height = totalHeight * dpr`, `ctx.scale(dpr, dpr)`. Isi background `#FFFFFF` solid (agar kontras tajam baik di WhatsApp Light maupun Dark mode!). Render semua elemen dengan `ctx.textBaseline = 'top'`, garis putus-putus `ctx.setLineDash([4, 4])`, dan `tabular` alignment (`textAlign = 'right'` untuk semua nominal).

4. **Export ke File PNG (`receiptCanvasToFile(canvas, orderNumber)`):**
   ```js
   export function canvasToPngFile(canvas, orderNumber = 'nota') {
     return new Promise((resolve, reject) => {
       const safeNo = String(orderNumber).replace(/[^A-Za-z0-9_-]/g, '_');
       canvas.toBlob((blob) => {
         if (!blob) return reject(new Error('Gagal membuat gambar nota.'));
         resolve(new File([blob], `Nota-${safeNo}.png`, { type: 'image/png' }));
       }, 'image/png', 1.0);
     });
   }
   ```
   - Estimasi ukuran file PNG 2× retina untuk struk 10 item: **~40–90 KB** — sangat cepat bahkan di sinyal 3G toko.

5. **Strategi Pengiriman Multi-Platform (`shareReceiptViaWhatsApp(order)`):**
   - **Jalur 1 — HP Android/iOS (Web Share API Level 2):**
     Cek `navigator.share && navigator.canShare?.({ files: [pngFile] })`. Panggil:
     ```js
     await navigator.share({
       files: [pngFile],
       title: `Nota ${order.order_number}`,
       text: `Nota ${order.order_number} · ${this.formatRp(order.grand_total)} — ${this.store.name}`,
     });
     ```
     *Catatan penting:* Harus dipanggil langsung dari handler klik user (*user gesture*); **jangan** didahului `fetch()` async agar tidak memicu `NotAllowedError` di Safari iOS. (Solusi: render PNG dari data `activeReceiptOrder` yang sudah ada di memori, selesai <15 ms.)
   - **Jalur 2 — Laptop/Desktop (Fallback Aman tanpa Error):**
     1. Jika browser mendukung `ClipboardItem`, coba `navigator.clipboard.write([new ClipboardItem({ 'image/png': blob })])` sehingga kasir cukup **Ctrl+V** di WhatsApp Web!
     2. Sekaligus picu download otomatis `Nota-<order_number>.png` (melalui `<a download>` + `URL.revokeObjectURL`).
     3. Tawarkan / buka tab `https://wa.me/<normalizedPhone>?text=<captionRingkas>` (atau `wa.me/?text=...` bila pelanggan belum punya nomor WA).
     4. Tampilkan toast jelas: *"Gambar nota diunduh & disalin — tinggal tempel (Ctrl+V) di WhatsApp."*
   - **Jalur 3 — Opsi PDF Tanpa Library:**
     Tambahkan tombol `"Simpan PDF"` yang membuka `window.print()` dengan `@media print` yang sudah ada (diperbaiki `width` dinamis 58mm/80mm + pemisah sesuai `printerColumns`). Di Android Chrome & Desktop Chrome/Edge, *"Save as PDF"* di dialog print sudah menghasilkan PDF vektor tajam tanpa bundle size tambahan 1 byte pun.

6. **Perubahan Minimal di `receiptDialog` (`web/prototype.html:L4628-L4652`):**
   - Ganti `<pre>` teks polos dengan `<canvas>` preview WYSIWYG (atau toggle **Gambar** / **Teks**).
   - Pisahkan aksi menjadi jelas dan anti-rage-click:
     - Tombol utama hijau: **`Kirim Gambar WA`** (memanggil `shareReceiptImageWa(activeReceiptOrder)` dengan `:disabled="isGeneratingReceipt"`).
     - Tombol sekunder: **`Unduh PNG`** & **`Cetak (58mm/80mm)`**.
     - Tautan kecil teks di bawah: *"Kirim sebagai teks WA"* (memakai `normalizeWaPhone` yang sudah diperbaiki) + *"Salin Teks"*.
     - Bila pelanggan (`order.customer_id`) belum punya nomor WA valid, tampilkan hint kecil *"Nomor WA pelanggan belum diisi — pilih kontak manual di WhatsApp"* (tanpa memblokir pengiriman).

7. **Keamanan & Privasi:**
   - **DILARANG** menggambar data internal (`total_hpp`, `unit_hpp`, `batch_code` harga modal, margin laba) ke dalam Canvas PNG nota pelanggan.
   - Bila menyertakan logo toko, pastikan URL same-origin atau dimuat dengan `crossOrigin = 'anonymous'`, dengan *graceful fallback* ke monogram/nama teks bila gagal muat agar `toBlob()` tidak melempar `SecurityError`.

---

## Checklist Perbaikan Berurutan (Rekomendasi Eksekusi)

1. **Patch Cepat (Hari 1, nol ubah skema):**
   - [ ] Tambah tombol **`TRANSFER`** terpisah di `txDialog`, desktop checkout, DP, & `installmentDialog`.
   - [ ] Perbaiki tag `<div data-tour="thermal-settings">` hilang di `prototype.html:L2710` & satukan default `printerPaperMm`.
   - [ ] Tambahkan `:disabled="isSubmitting"` di tombol submit `installmentDialog` (`prototype.html:L4693`) & tampilkan error inline di `voidDialog` (`prototype.html:L4660`).
   - [ ] Normalisasi nomor WA (`08xx → 628xx`) & ubah perbandingan `customer_id` menjadi `String(...)` di `buildWhatsAppUrl`.
   - [ ] Sembunyikan tombol `"Batalkan Nota"` untuk `STAFF` di `orderDetailDialog` (`prototype.html:L4020`).
   - [ ] Kirim `preferred_batch_code` pada `buildApiOrderPayload` & hapus fallback diam-diam `units[0]` + validasi `dpMeth` di `internal/orders/service.go`.
   - [ ] Tangani Postgres `23505` pada `CreateOrder` untuk replay idempotency aman; reset `_pendingIdemKey` saat isi keranjang/pelanggan berubah.
   - [ ] Perbaiki `buildEscPosRaw` (word-wrap, fallback `'Tunai'`, status `VOIDED`/`WAITING_APPROVAL`) & pemisah dinamis 32/48 dash di `.print-only`.
   - [ ] Hapus dead code `/api/print/status` dan `/api/print/thermal` di `app.js:L5978-L6080`.
2. **Patch Integritas Keuangan & Operasional (Minggu 1–2):**
   - [ ] Tegakkan `StaffPaymentMode` & `StaffCashApprovalLimit` serta `Idempotency-Key` pada `AddInstallment`.
   - [ ] Buat endpoint `PATCH /api/v1/orders/{id}` untuk edit antrean `PENDING` (hapus pola `create + silent void`).
   - [ ] Tambah `InsertActivityLog` pada `ApproveOrder`, cek error pada `InsertStockMovement`/`InsertActivityLog` di `VoidOrder`, & perbaiki binding shift approval lintas hari.
   - [ ] Kembalikan `created_by_name`, `approved_by_name`, `voided_by_name`, `payments[]`, dan tampilkan `price_reason` + tanggal penuh di `orderDetailDialog`.
   - [ ] Tambah skema `'VOIDED'`/`'REFUNDED'` di `order_payments.status`, kolom `discount_total`/`discount_reason`, `approved_at`, serta format `order_number` multi-tenant bertanggal (`<PREFIX>-<YYMMDD>-<SEQ4>`).
   - [ ] Rilis modul `web/static/js/receiptCanvas.js` untuk **Kirim Nota WA PNG** (Canvas 2× + Web Share API + Clipboard/Download fallback).
3. **Fitur Tahap Lanjut (Backlog):**
   - [ ] Modul **Retur Parsial & Tukar Barang** (`order_returns` + pilihan `RESTOCK` vs `DAMAGED` + refund di shift aktif saat ini).
   - [ ] Plafon kredit, tanggal jatuh tempo (`due_date`), dan pelunasan FIFO lintas nota piutang.
   - [ ] Opsi auto-cutter (`GS V`), cash drawer kick (`ESC p`), dan baud rate Serial yang dapat dikonfigurasi.
