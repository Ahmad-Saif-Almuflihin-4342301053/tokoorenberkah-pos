# Kritik Arsitektur, Kontrol Kas, & Rancangan Keuangan Toko — Shift, Laci Kas, Saldo Awal, Pengeluaran, & Faktur Kulakan (`serambi-pos`)

**Tanggal Audit:** 20 Desember 2026  
**Target Kode (Read-Only):** `serambi-pos` (`HEAD` @ `37ed800`, pasca-rilis produksi `v30` `eb10087`)  
**Perspektif Reviewer:** Senior POS Product Manager · Principal Backend/Frontend Engineer · Retail Internal Auditor  
**Cakupan Kode Aktual:** `migrations/00001..00004_*.sql`, `internal/shifts/`, `internal/orders/`, `internal/catalog/`, `internal/reports/`, `internal/auth/`, `internal/storage/`, `internal/httpx/router.go`, `internal/db/queries/*.sql`, `web/prototype.html`, `web/static/js/app.js`, dan `web/static/js/api.js`.

---

## Ringkasan Eksekutif: 7 Dosa Struktural Kontrol Kas & Keuangan Saat Ini

Secara permukaan, `serambi-pos` terlihat sudah memiliki fitur Laci Kas (*Shift*), *Blind Count*, *Kas Keluar* dengan bukti foto WebP, *Stok Masuk*, dan *Laporan Laba Bersih*. Namun ketika dibedah baris demi baris sebagai **Internal Auditor Ritel**, sistem saat ini menyimpan **lubang kontrol kas dan distorsi laporan laba rugi yang sangat berbahaya** bagi toko kelontong/grosir beromzet harian tinggi seperti Toko Oren Berkah:

1. **Ilusi *Blind Count* (Bocor di API & UI):** Server menyembunyikan field `expected_cash`, tetapi mengirimkan `opening_cash`, `cash_in_sales`, dan `cash_out_total` mentah ke kasir `STAFF` (`internal/shifts/service.go:L515-L518`) serta mengizinkan kasir melihat seluruh nominal nota tunai hari itu di tab `Transaksi` (`web/prototype.html:L920-L969`). Kasir tinggal menjumlahkan tiga angka tersebut untuk mengetahui target setoran laci, sehingga *surplus* uang tunai (akibat transaksi tunai yang lupa diinput) bisa dikantongi tanpa jejak (`variance = Rp 0 PAS`).
2. **Penegakan Shift Bolong & Sengketa Kas Lintas Shift:** Kewajiban buka shift bergantung pada boolean `require_open_shift` kiriman JSON browser (`internal/orders/service.go:60, 250`), dikawinkan secara keliru dengan flag `feature_blind_cash_shift` (`:1457`), tidak berlaku bagi `OWNER`/`MANAGER`, dan tidak mengikat shift saat transaksi tunai `WAITING_APPROVAL` dibuat (`:1436`). Ketika Owner meng-approve nota tunai Kasir Pagi pada sore hari, saldo kasnya justru dibebankan ke laci Kasir Sore (`:462-498`).
3. **Lumpuhnya Toko 2-Shift vs Bebasnya *Zombie Shift*:** Di satu sisi, *zombie shift* kemarin yang lupa ditutup akan terus menelan uang penjualan hari ini tanpa peringatan (`internal/db/queries/orders.sql:184-189`). Di sisi lain, begitu Kasir Pagi menutup Shift 1 pada siang hari, computed getter `shiftLockedForStaffToday` (`web/static/js/app.js:3889-3895`) mengunci **seluruh akun `STAFF`** sehingga Kasir Sore tidak bisa membuka Shift 2 tanpa campur tangan Owner.
4. **Celah Kecurangan "Cuci Uang Tunai & Kasbon" via QRIS/Transfer:** Kasir `STAFF` dapat mengklaim penjualan `QRIS` langsung `PAID` (`internal/orders/service.go:1024-1028`) dan **melunasi piutang/kasbon pelanggan (`AddInstallment`) bernominal berapa pun via klaim `TRANSFER`/`QRIS` langsung `CONFIRMED` atas persetujuan dirinya sendiri** (`internal/orders/service.go:571-580`) — tanpa antrean cek mutasi Owner dan tanpa menambah *Expected Cash* laci.
5. **Skizofrenia Akuntansi Kas Keluar (`CASH_OUT` vs `CASH_DROP`):** Di produksi (`dataSource === 'api'`), seluruh pengeluaran operasional dari laci kasir **hilang total dari Laba Bersih** karena backend `internal/reports/service.go:257` mengabaikan `cash_movements` dan frontend `web/static/js/app.js:4301` men-hardcode `periodCashOut: 0`. Sebaliknya di fungsi kalkulasi lokal (`app.js:1174-1196`), `CASH_DROP` (setor uang ke brankas Owner) ikut dikurangkan sebagai biaya yang memotong Laba Bersih! Ditambah lagi, seluruh foto bukti `cash_movements` di produksi S3 **kedaluwarsa dalam 15 menit** karena sistem menyimpan *presigned URL* sementara ke kolom `proof_key` (`web/static/js/api.js:237-241`, `internal/storage/s3.go:18`).
6. **Nol Kontinuitas Saldo Antar-Shift:** Penutupan shift tidak memisahkan uang yang **disetor ke Owner** vs uang receh yang **ditinggal di laci untuk modal besok**, sedangkan pembukaan shift berikutnya selalu men-hardcode modal awal `Rp 200.000` dan PIC `'Karyawan 1'` (`web/static/js/app.js:7391-7395`). Kebocoran uang modal di sela pergantian shift sama sekali tidak terlacak.
7. **Ketiadaan Faktur Kulakan Supplier & Pemisahan Sumber Dana Biaya:** Restock masih dilakukan eceran 1 barang per dialog (`POST /api/v1/products/{id}/stock-in`) tanpa entitas Supplier, tanpa nomor/total nota untuk *cross-check*, tanpa dukungan utang dagang (tempo sales), tanpa koneksi ke pemotongan kas laci/rekening Owner, dan menimpa HPP produk non-batch secara langsung (*latest cost override*) tanpa rata-rata tertimbang.

---

## 1. Alur Buka / Tutup Shift & Penegakan Aturan (*Enforcement*)

### 1.1 Matriks Penegakan Shift pada Seluruh Titik Mutasi Uang & Barang

Audit terhadap seluruh endpoint transaksi menunjukkan bahwa aturan *"kasir wajib membuka shift laci sebelum bertransaksi"* tidak ditegakkan sebagai invarian domain di server, melainkan bocor di banyak jalur:

| Aksi / Endpoint | Perilaku Aktual Saat **TIDAK ADA Shift `OPEN`** | Bukti Kode Aktual | Risiko Operasional & Audit |
| :--- | :--- | :--- | :--- |
| **Checkout Tunai oleh `STAFF`** (`POST /api/v1/orders`, `CASH` <= limit) | Ditolak UI (`app.js:5428`), **TETAPI** di backend hanya ditolak jika client mengirim `"require_open_shift": true` **DAN** `app_settings.feature_blind_cash_shift = true`. | `internal/orders/service.go:60, 250, 1450-1458`<br>`web/static/js/app.js:3387` | Server memercayai field JSON `require_open_shift` dari client! Jika dikirim `false` via API (atau jika Owner mematikan *Blind Count*), uang tunai masuk dengan `cash_shift_id = NULL` (uang "gaib" di luar laci). |
| **Checkout Tunai Besar oleh `STAFF`** (`CASH > staff_cash_approval_limit` / mode `APPROVAL_ONLY`) | **LOLOS (`201 Created`)** menjadi `WAITING_APPROVAL` tanpa shift terbuka! | `web/static/js/app.js:5431` (`!this.staffCashExceedsLimit`)<br>`internal/orders/service.go:1436` (`paymentStatus != "CONFIRMED"`) | Justru untuk uang tunai raksasa (> Rp 500.000), kasir diizinkan menerima uang fisik pelanggan saat laci belum dibuka sama sekali! |
| **Checkout Tunai oleh `OWNER` / `MANAGER`** (`POST /api/v1/orders`, `CASH`) | **LOLOS (`201 Created`)** langsung `PAID` dengan `cash_shift_id = NULL`. | `internal/orders/service.go:1457` (`!isMgmt`)<br>`web/static/js/app.js:5430` (`this.role === 'STAFF'`) | Di toko kelontong, Owner/Kepala Toko sering bantu melayani pembeli di meja kasir yang sama saat pagi/ramai. Jika lupa buka shift, uang tunai fisik masuk ke laci tetapi **tidak tercatat di `expected_cash` shift mana pun**. |
| **Checkout `QRIS`, `TRANSFER`, atau `UNPAID` (Bon tanpa DP)** | **LOLOS (`201 Created`)** untuk semua role tanpa shift terbuka (`cash_shift_id = NULL`). | `internal/orders/service.go:1457` (`payMethod == "CASH"`)<br>`web/static/js/app.js:5429` | Kasir bisa mengeluarkan stok barang via kasbon/QRIS di luar jam kerja shift aktif, dan pembayaran QRIS/Transfer tersebut tidak terikat ke rekap shift kasir yang bertugas. |
| **Konfirmasi Antrean (`PATCH /api/v1/orders/{id}/confirm`)** | Hardcode `requireStaffCash = true` untuk `STAFF` + `CASH` lunas, tetapi tetap **LOLOS** untuk `OWNER`/`MANAGER`, `STAFF` `CASH > limit`, `QRIS`/`TRANSFER`, atau jika `FeatureBlindCashShift = false`. | `internal/orders/service.go:382, 1436, 1457` | Sama: kebocoran transaksi tunai manajemen, tunai di atas limit, dan non-tunai di luar shift. |
| **Terima Cicilan Piutang (`POST /api/v1/orders/{id}/installments`)** | Menolak `STAFF` + `CASH` jika laci tutup (bila `FeatureBlindCashShift = true`), tetapi **LOLOS** untuk `OWNER`/`MANAGER` (`CASH`) dan **LOLOS** untuk `STAFF` (`QRIS`/`TRANSFER`) dengan `cash_shift_id = NULL`. | `internal/orders/service.go:566, 1457`<br>`web/static/js/app.js:5797-5804` | Kasir bisa memproses pelunasan piutang kapan saja tanpa shift terbuka dengan memilih `QRIS`/`TRANSFER`. |
| **Void / Pembatalan Nota Tunai (`POST /api/v1/orders/{id}/void`)** | **LOLOS** walau tidak ada shift terbuka. Jika nota berasal dari shift kemarin yang sudah `CLOSED`, sistem **mengubah mundur (`UPDATE`) `expected_cash` & `variance` shift kemarin**! | `internal/orders/service.go:662-666, 702-756`<br>`internal/db/queries/shifts.sql:116-121` | **Kesalahan konsep fisik kas:** Uang refund ke pelanggan hari ini diambil dari laci hari ini (atau dompet Owner), bukan mesin waktu kembali ke laci kemarin yang uangnya sudah disetor! Shift kemarin yang tadinya `PAS (0)` mendadak berubah jadi surplus `+Rp 50.000`, sedangkan laci hari ini tekor `-Rp 50.000`! |
| **Catat Pengeluaran / Kas Keluar (`POST /api/v1/shifts/{id}/cash-movements`)** | **TERBLOKIR TOTAL** (`ErrShiftClosed` / butuh `shiftID` berstatus `OPEN`). | `internal/shifts/service.go:187-196`<br>`web/static/js/app.js:7515-7518` | Owner **tidak bisa** mencatat biaya toko (bayar listrik, beli plastik, gaji, ongkir ekspedisi) pada malam hari setelah laci kasir ditutup atau dari rekening pribadi Owner. |

> [!CAUTION]
> **Kesalahan Coupling Konfigurasi (`internal/orders/service.go:1456-1458`):**
> Fungsi `shouldRequireStaffCashShift` menulis `return payMethod == "CASH" && !isMgmt && requireStaffCash && settings.FeatureBlindCashShift`. Mengikat kewajiban buka shift pada `FeatureBlindCashShift` sangat berbahaya: *Mandatory Open Shift* (kewajiban semua kasir bertransaksi di dalam sesi shift aktif) dan *Blind Count* (menyembunyikan angka ekspektasi sistem saat tutup laci) adalah **dua kontrol internal yang berbeda**. Mematikan *Blind Count* tidak boleh pernah mematikan kewajiban buka shift!

### 1.2 Fenomena *Zombie Shift* (Shift Kemarin Lupa Ditutup Sampai Besok Pagi)

Di kode saat ini, `GetOpenShift` (`internal/db/queries/shifts.sql:1-5`) dan `LockOpenCashShiftByTenant` (`internal/db/queries/orders.sql:184-189`) hanya mengeksekusi:

```sql
SELECT * FROM cash_shifts
WHERE tenant_id = $1 AND status = 'OPEN'
ORDER BY opened_at DESC
LIMIT 1;
```

**Apa yang terjadi di lapangan jika Kasir Sore kemarin lupa menekan *Tutup Laci* lalu pulang?**
1. **Tidak ada *Stale/Zombie Shift Guard*:** Tidak ada batas umur shift (mis. > 14 jam atau melewati pergantian hari `00:00 WIB`), tidak ada banner peringatan merah di Beranda/Kasir, dan transaksi pagi ini **tidak diblokir**.
2. **Tercampurnya Uang Lintas Hari & Lintas Kasir:** Pagi harinya, Kasir Pagi login dengan PIN-nya sendiri dan langsung berjualan. Seluruh penjualan tunai hari ini otomatis masuk ke `cash_shifts` kemarin (yang `pic_name`-nya masih tercatat atas nama Kasir Kemarin!). Ketika sore hari ditemukan selisih tekor `-Rp 150.000`, **akuntabilitas runtuh total** — Kasir Kemarin menuduh Kasir Pagi, Kasir Pagi menuduh Kasir Kemarin.
3. **Pecahnya Angka Laci Kas di UI (`shiftBreakdown` Bug):** Fungsi `shiftBreakdown(sh)` di `web/static/js/app.js:4521-4545` memfilter transaksi menggunakan `isSameLocalDay(o.ordered_at, new Date(sh.opened_at))`! Artinya pada *zombie shift* yang dibuka kemarin:
   - Backend terus menambahkan penjualan tunai hari ini ke `shift.expected_cash` (`prototype.html:1138`).
   - Tetapi sub-metrik `Tunai Masuk` di kartu Laci Kas (`prototype.html:1146`) hanya menjumlahkan nota bertanggal **kemarin** (`sh.opened_at`)!
   - Akibatnya di layar Owner, `Modal Awal + Tunai Masuk − Kas Keluar` **tidak sama** dengan angka besar `Seharusnya di Laci` tepat di atasnya!

### 1.3 Relasi Shift: User Kasir vs Perangkat/Laci Fisik & Lumpuhnya Multi-Shift Harian

Pemeriksaan pada skema `cash_shifts` (`migrations/00001_init_core.sql:201-214`) dan logika frontend mengungkap tiga cacat desain struktural untuk toko dengan >1 kasir:

1. **Model 1-Tenant = 1-Laci Global Tanpa Identitas Laci & Tanpa Penutup Shift:**
   - Tabel `cash_shifts` memiliki `opened_by UUID` dan `pic_name TEXT`, tetapi **tidak memiliki kolom `closed_by UUID`** (siapa akun yang menutup shift tidak tercatat di tabel shift!) dan **tidak memiliki `register_id` / `drawer_name`** (belum siap jika toko membuka 2 meja kasir paralel saat puncak belanja Lebaran).
   - Sebaliknya, meskipun hanya ada 1 shift terbuka, shift tersebut **tidak dikunci ke `opened_by`**. Kasir B bisa login di tablet kedua dan menembak checkout `CASH` yang diam-diam menambah beban pertanggungjawaban laci Kasir A!
2. **Bug Desain Fatal yang Melumpuhkan Shift 2 (Kasir Sore) di Hari yang Sama:**
   Lihat kombinasi `applyApiShiftsPayload` (`web/static/js/app.js:3320-3326`) dan `shiftLockedForStaffToday` (`web/static/js/app.js:3889-3895`):
   ```javascript
   // app.js:3322-3323 — saat tidak ada active_shift, this.shift diisi shift CLOSED terakhir hari ini!
   } else if (history[0] && isSameLocalDay(history[0].closed_at, new Date())) {
     this.shift = history[0];
   }
   // app.js:3889-3895 — mengunci SEMUA STAFF jika ada 1 shift CLOSED hari ini!
   get shiftLockedForStaffToday() {
     return (
       this.role === 'STAFF' &&
       this.shift?.status === 'CLOSED' &&
       isSameLocalDay(this.shift.closed_at, new Date())
     );
   }
   ```
   **Dampak nyata di toko 2 shift (Shift Pagi 07:00–14:00 & Shift Sore 14:00–21:00):**
   Begitu Kasir Pagi (`STAFF` 1) menutup lacinya pukul 14:00 dan menyerahkan laci ke Kasir Sore (`STAFF` 2), Kasir Sore login memakai akun PIN-nya sendiri dan mendapati layar Laci Kas **TERKUNCI**: *"Laci hari ini sudah ditutup — Hanya Owner yang dapat membuka ulang laci di hari yang sama"* (`web/prototype.html:1270-1275`)! Karena checkout tunai `STAFF` mewajibkan shift `OPEN` (`app.js:5432`), **seluruh operasional penjualan tunai toko lumpuh di jam pergantian shift** jika Owner sedang tidak berada di tempat/sedang di luar kota! Ironisnya, penguncian ini hanya ada di JavaScript UI — backend `POST /api/v1/shifts/open` (`internal/shifts/service.go:117-165`) sama sekali tidak melarangnya.
3. **Tabrakan Angka Multi-Shift Sehari di UI & CSV Demo (`FIN-13` Masih Hidup di `HEAD`):**
   Seandainya Owner membukakan Shift Sore di hari yang sama, fungsi `shiftBreakdown(sh)` (`web/static/js/app.js:L4521-L4545`) dan `buildShiftCashCsv` (`web/static/js/app.js:L1511-L1523`) mengambil seluruh order di tanggal kalender yang sama (`isSameLocalDay(o.ordered_at, refDate)`) lalu **menimpa `sh.cash_in_sales` & `sh.qris_in_sales` dari server**! Akibatnya Shift Pagi dan Shift Sore menampilkan angka `Tunai Masuk` dan `QRIS Hari Ini` yang kembar (total gabungan seharian penuh).

### 1.4 Evaluasi `DeleteShift` (Hapus Shift Kosong)

Endpoint `DELETE /api/v1/shifts/{id}` (`internal/httpx/router.go:L882-L894`, `internal/shifts/service.go:L369-L414`, `web/static/js/app.js:L7461-L7489`, `web/prototype.html:L4137-L4158`) sudah menerapkan kontrol dasar yang baik: dibatasi khusus `OWNER`, hanya mengizinkan `status = 'OPEN'`, menolak penghapusan jika `shiftHasTransactions` bernilai `true` (`CountOrderPaymentsByCashShift` + `CountCashMovementsByShift`, `internal/shifts/service.go:L416-L432`), dan menulis audit `SHIFT_DELETED` (`internal/shifts/service.go:L404-L408`). Namun masih terdapat **4 celah**:
1. **Hard Delete Tanpa Alasan Wajib:** Query `DeleteShiftByID` (`internal/db/queries/shifts.sql:L112-L114`) menghapus fisik baris `cash_shifts` tanpa input `reason`. Meski saat ini terjaga oleh pengecekan aplikasi di dalam transaksi, FK `cash_movements.shift_id` menggunakan `ON DELETE CASCADE` (`migrations/00001_init_core.sql:L219`) — satu kelalaian guard di masa depan akan langsung memusnahkan seluruh histori kas keluar shift.
2. **Tidak Mengecek `orders.cash_shift_id` Secara Langsung:** `shiftHasTransactions` hanya menghitung `order_payments` dan `cash_movements` (`internal/db/queries/shifts.sql:L102-L110`), sementara `orders.cash_shift_id` memiliki `ON DELETE SET NULL` (`migrations/00001_init_core.sql:L245`). Selain itu `order_payments` belum memiliki index pada `(tenant_id, cash_shift_id)` (`migrations/00001_init_core.sql:L293-L298`), sehingga query `CountOrderPaymentsByCashShift`, `SumShiftCashSales`, dan `SumShiftQrisSales` berisiko *seq scan* saat tabel membesar.
3. **Bug Mode Demo/Lokal & State Pasca-Hapus:** Pada `submitDeleteShift()` (`web/static/js/app.js:L7468-L7489`), mode lokal tidak memverifikasi keberadaan transaksi/mutasi sebelum mengosongkan `this.shift = null`, sehingga Owner dapat menghapus shift aktif berisi transaksi di demo. Di mode API, setelah menghapus shift `OPEN`, state langsung di-set `this.shift = null` tanpa me-reload apakah ada shift `CLOSED` sebelumnya pada hari yang sama.
4. **Tombol Terlihat oleh `MANAGER`:** Karena `applyAuthenticatedUser` (`web/static/js/app.js:L3177`) memetakan `MANAGER` menjadi `this.role = 'OWNER'`, tombol `Hapus Shift` (`web/prototype.html:L1202-L1207`) tampil untuk `MANAGER`, lalu selalu gagal `403 Forbidden` saat diklik (`internal/httpx/router.go:L882`).

---

## 2. Saldo Awal (*Opening Cash* / Modal Laci)

### 2.1 Sumber Input Modal Awal & Bug Hardcode Identitas PIC

Saat tombol *Buka Laci Hari Ini* diklik (`openOpenShiftDialog`, `web/static/js/app.js:7386-7397`), form selalu di-reset ke angka statis:

```javascript
this.openShiftForm = {
  pic_name: this.role === 'OWNER' ? 'Owner' : 'Karyawan 1',
  opening_cash: formatRupiahValue(200000),
  error: '',
};
```

Ada **3 masalah langsung** pada implementasi ini:
1. **Hardcode `'Karyawan 1'` Mengabaikan Nama Akun Login (`apiUser.full_name`):** Di mode produksi (`dataSource === 'api'`), meskipun kasir sudah login dengan PIN atas nama `"Siti Aminah"`, input `Penanggung Jawab (PIC Laci)` otomatis terisi **`"Karyawan 1"`**! Jika kasir langsung menekan *Buka Laci Kasir*, histori shift dan CSV mencatat `"Karyawan 1"`, bahkan lebih buruk: input `open-pic` (`web/prototype.html:4042`) terbuka bebas untuk diketik nama orang lain! Padahal di backend (`internal/shifts/service.go:121-124`), `p.FullName` dari sesi autentikasi hanya dipakai jika `in.PICName` dikirim kosong (`""`).
2. **Hardcode `Rp 200.000` Memicu Kebiasaan "Klik Tanpa Hitung":** Menyodorkan angka default `200.000` membuat kasir malas menghitung ulang fisik uang receh di laci pagi hari dan langsung menekan tombol hijau *Buka Laci Kasir*.

### 2.2 Absennya *Continuity Check* (Pemeriksaan Kesinambungan Kas Antar-Shift)

Ini adalah *blind spot* klasik yang hampir selalu luput pada POS rakitan awal tetapi menjadi sumber kebocoran uang receh paling sering di toko kelontong:
- Saat **Tutup Shift** malam hari (`CloseShift`, `internal/shifts/service.go:241-315`), kasir menghitung total uang fisik di laci (`actual_cash`, mis. `Rp 1.850.000`). Di dunia nyata, kasir **tidak menyetor habis seluruh Rp 1.850.000** ke Owner — kasir menyisakan uang pecahan kecil/receh (mis. `Rp 250.000`) di dalam laci untuk modal kembalian besok pagi, lalu memasukkan sisanya (`Rp 1.600.000`) ke amplop setoran Owner.
- Saat ini `cash_shifts` (`migrations/00001_init_core.sql:201-213`) **tidak memiliki kolom `cash_remitted` (disetor ke Owner) vs `carry_over_cash` (ditinggal di laci)**.
- Akibatnya, saat **Buka Shift** besok pagi (`OpenShift`, `internal/shifts/service.go:117-165`), sistem **sama sekali tidak melakukan *Continuity Check*** antara uang yang ditinggal semalam (`Rp 250.000`) vs `opening_cash` yang diketik kasir pagi (`Rp 200.000` default!). Selisih **`Rp 50.000` menguap di celah antar-shift** tanpa pernah terdeteksi sebagai `variance` di Shift Malam maupun Shift Pagi!

### 2.3 Evaluasi Edit Modal Awal Saat Shift Berjalan & Ketidakadaan Hitung Pecahan

- **Edit Modal Awal (`PATCH /api/v1/shifts/{id}/opening-cash`, `internal/shifts/service.go:317-367`):**
  - Sudah baik dibatasi khusus `OWNER` dan dicatat ke `activity_logs` (`SHIFT_OPENING_CASH_UPDATED`) dengan penyesuaian delta `expected_cash = expected_cash + ($3 - opening_cash)` (`internal/db/queries/shifts.sql:95-100`).
  - **Namun terdapat 3 celah:**
    1. `UpdateOpeningCashInput` (`shifts/service.go:76-78`) **tidak mewajibkan `reason` (alasan perubahan)**, sehingga log audit hanya merekam angka berubah tanpa konteks *mengapa* modal diubah.
    2. Jika alasan Owner mengedit modal awal di siang hari adalah karena *"menambah uang receh Rp 100.000 ke laci karena kembalian habis"*, mengedit `opening_cash` adalah **praktik akuntansi yang salah** — seharusnya itu dicatat sebagai mutasi **`CASH_IN` (Tambah Modal/Receh Tengah Shift)** dengan jam presisi, bukan memalsukan saldo pagi hari!
    3. **Bug Role `MANAGER` di UI:** `applyAuthenticatedUser` (`web/static/js/app.js:3177`) menulis `this.role = user.role === 'STAFF' ? 'STAFF' : 'OWNER'`. Akibatnya user ber-role `MANAGER` ditampilkan tombol `Edit Modal` dan `Hapus Shift` (`web/prototype.html:1194-1209`), tetapi saat diklik langsung ditolak `403 Forbidden` oleh `RequireRole("OWNER")` (`internal/httpx/router.go:862, 882`)!
- **Tidak Ada Pencatatan Pecahan Uang Receh (*Denomination Helper*):**
  - Baik `openShiftDialog` (`prototype.html:4045-4047`) maupun `closeShiftDialog` (`:4103-4105`) hanya menyediakan satu input angka gelondongan. Di toko sembako/kelontong, modal laci terdiri dari koin Rp 500/Rp 1.000 dan segepok Rp 2.000/Rp 5.000/Rp 10.000/Rp 20.000. Ketiadaan kalkulator lipat pecahan opsional (`lembar × nominal`) memaksa kasir menjumlah manual di luar aplikasi dan meningkatkan risiko salah ketik digit nol.

---

## 3. *Blind Count* (Hitung Kas Buta) & Rekonsiliasi Tutup Shift

### 3.1 Bedah Forensik: Mengapa *Blind Count* Saat Ini Bocor Total

Komentar kode di `web/prototype.html:1157` mengklaim: `<!-- STAFF: Blind Count (Hanya Modal Awal + Aktivitas, Zero Bocoran Saldo Laci!) -->`, dan unit test `TestShiftLifecycleAndBlindCount` (`internal/shifts/shifts_test.go:106-114`) mengklaim payload `STAFF` aman karena tidak memuat kata `"expected_cash"`. **Klaim tersebut keliru secara teknis dan operasional karena 4 kebocoran nyata:**

1. **Bocoran Langsung di Payload API `GET /api/v1/shifts` (`internal/shifts/service.go:496-525`):**
   Pada `buildShiftView`, server hanya menyembunyikan pointer `ExpectedCash` dan `Variance`, tetapi **tetap mengirim ketiga komponen pembentuknya secara utuh ke `STAFF`**:
   ```go
   // internal/shifts/service.go:511-521
   return ShiftView{
       ...
       OpeningCash:  sh.OpeningCash,   // dikirim ke STAFF! (mis. 200000)
       CashInSales:  cashInSales,      // dikirim ke STAFF! (mis. 1450000)
       QrisInSales:  qrisInSales,      // dikirim ke STAFF!
       CashOutTotal: cashOutTotal,     // dikirim ke STAFF! (mis. 35000)
       ExpectedCash: expectedPtr,      // nil untuk STAFF, tapi = 200000 + 1450000 - 35000!
   ```
   Cukup 5 detik membuka DevTools Network (atau membaca objek memory Alpine), kasir tahu persis angka `ExpectedCash` sampai ke rupiah terakhir (`200.000 + 1.450.000 - 35.000 = Rp 1.615.000`).
2. **Bocoran Tanpa DevTools Lewat Tab `Transaksi` (`web/prototype.html:920-969`):**
   Selama shift berjalan, `STAFF` memiliki akses penuh ke daftar seluruh nota `Lunas (PAID)` dan `Piutang (UNPAID)` hari itu beserta metode bayar dan nominal rupiahnya, sementara `Modal Awal` (`prototype.html:1160`) dan `Kas Keluar` (`:1172`) terpampang di tab `Laci Kas`. Pada shift dengan 15–25 nota tunai, kasir dapat menjumlahkan nota tunai dengan kalkulator HP sebelum menekan *Tutup Laci*.
3. **Bocoran Eksplisit di Modal Tutup Shift untuk `MANAGER` & `OWNER` (`web/prototype.html:4100`):**
   Baris `4100` merender:
   `<span x-show="role === 'OWNER'">Perkiraan sistem: <strong x-text="formatRp(shift?.expected_cash || 0)"></strong>. Masukkan hasil hitung fisik uang di laci.</span>`
   Karena `MANAGER` (Kepala Toko / Kasir Senior) dipetakan menjadi `this.role = 'OWNER'` di frontend (`web/static/js/app.js:3177`), **setiap `MANAGER` melihat angka jawaban sistem tepat di atas kolom input *Blind Count***! Bahkan untuk Owner sendiri, menampilkan angka sistem sebelum menghitung fisik menciptakan *anchoring bias* (malas menghitung receh karena sudah melihat target angka).
4. **Flag `app_settings.feature_blind_cash_shift` Mati di Modul Shift & UI:**
   Kolom `feature_blind_cash_shift` ada di database (`migrations/00001_init_core.sql:79`) dan endpoint `PATCH /api/v1/settings` (`internal/auth/service.go:750`), tetapi **tidak pernah dibaca satu kali pun di `internal/shifts/service.go`** dan tidak memiliki tombol pengaturan di tab `Pengaturan` (`web/prototype.html:2680-2840`).

### 3.2 Mengapa Bocornya *Expected Cash* Sangat Fatal di Ritel Nyata?

Banyak pemilik toko mengira *Blind Count* hanya berguna untuk mencegah kasir menutupi **uang kurang (tekor)**. Padahal di ritel sembako/kelontong, bahaya terbesar justru terjadi saat laci mengalami **UANG LEBIH (SURPLUS)**:
- Di jam sibuk, kasir sering menyerahkan barang eceran (rokok, beras, gas, minuman) dan menerima uang tunai pelanggan Rp 75.000, tetapi **lupa menekan tombol simpan transaksi di POS** (atau sengaja tidak menginput transaksi barang yang stoknya belum sempat diaudit).
- Saat tutup toko, uang fisik di laci sebenarnya ada **Rp 1.690.000**, sedangkan *Expected Cash* sistem hanya mencatat **Rp 1.615.000** (surplus Rp 75.000).
- **Jika *Expected Cash* bocor terlihat Rp 1.615.000:** Kasir yang tidak jujur akan **mengambil Rp 75.000 dari laci masuk ke saku sendiri**, lalu mengetik `Uang Fisik di Laci = Rp 1.615.000`. Di layar Owner muncul laporan hijau **`PAS (Rp 0)`**! Owner mengira kasirnya sangat teliti, padahal toko baru saja kehilangan barang senilai Rp 75.000 dan uangnya dicuri mulus.
- **Jika *Strict Blind Count* rapat:** Kasir tidak tahu apakah Rp 1.690.000 itu kurang, pas, atau lebih. Jika ia jujur mengetik Rp 1.690.000, Owner melihat `Selisih +Rp 75.000` dan sadar ada barang yang keluar tanpa struk. Jika kasir nekat mencuri Rp 100.000, ia malah terjebak selisih `-Rp 25.000`!

### 3.3 Celah Fatal Lain Saat Tutup Shift (`CloseShift`) di Kode Saat Ini

1. **Sekali Klik Langsung Terkunci Tanpa Konfirmasi & Tanpa *1x Recount*:** Di `submitCloseShift` (`web/static/js/app.js:7612-7647`), begitu kasir salah ketik kurang satu angka nol (`72.500` padahal maksudnya `725.000`) lalu menekan Enter/Simpan, `POST /api/v1/shifts/{id}/close` langsung mengunci shift `CLOSED` dengan `variance = -Rp 652.500` tanpa dialog konfirmasi maupun kesempatan hitung ulang!
2. **Tidak Ada Wajib Alasan Selisih (`variance_reason` / `closing_notes`):** `CloseShiftInput` (`internal/shifts/service.go:72-74`) hanya punya `ActualCash *int64`. Saat terjadi selisih, sistem tidak meminta kasir menjelaskan penyebabnya selagi ingatan masih segar.
3. **Menutup Shift Tanpa Memeriksa Transaksi Menggantung:** `CloseShift` (`internal/shifts/service.go:241-315`) tidak menolak atau memperingatkan jika masih ada nota `WAITING_APPROVAL` (uang tunai besar yang sudah diterima di laci tapi belum di-approve Owner!) atau antrean `PENDING`.
4. **Absennya Cetak Struk Tutup Shift (*Z-Report* Thermal 58mm):** Padahal aplikasi sudah memiliki mesin cetak thermal 4-jalur yang matang (`web/static/js/thermalPrinter.js`), sama sekali tidak ada fitur cetak struk bukti setoran tutup shift untuk ditandatangani kasir dan dimasukkan ke dalam amplop uang fisik!

### 3.4 Rancangan Alur *Strict Blind Count* (Tegas, Manusiawi, & Anti-Salah Ketik)

```mermaid
flowchart TD
    A["Kasir Klik 'Tutup Laci'"] --> B{"Cek Pra-Syarat Server"}
    B -->|"Ada nota CASH WAITING_APPROVAL"| B1["Tahan: Minta Owner Approve/Void dulu agar kas shift tidak nyasar"]
    B -->|"Aman (atau hanya PENDING di-carry/batal)"| C["Langkah 1: Layar Hitung Fisik Buta (Zero Expected Cash untuk SEMUA Role)"]
    C --> D["Input Total Fisik (atau Kalkulator Pecahan Opsional) + Input Modal Receh Ditinggal di Laci"]
    D --> E["Dialog Konfirmasi Anti-Typo: 'Anda mengunci fisik Rp 1.690.000 (Disetor Amplop Rp 1.490.000, Tinggal Laci Rp 200.000). Yakin?'"]
    E -->|"Kirim Hitungan ke-1 ke Server"| F{"Variance melampaui toleransi (mis. != 0)?"}
    F -->|"Ya & Belum Pernah Recount"| G["Server simpan attempt_1 ke Audit Log & beri 1x Kesempatan Hitung Ulang TANPA membocorkan arah/angka selisih: 'Hitungan belum cocok dengan sistem. Cek ulang bawah laci & hitung sekali lagi.'"]
    G --> H["Kasir Submit Hitungan Final (attempt_2) -> Shift Terkunci CLOSED"]
    F -->|"Pas (Rp 0) atau Sudah Attempt ke-2"| H
    H --> I{"Ada Selisih Final?"}
    I -->|"Ya"| J["Wajib Isi Catatan/Alasan Kasir (min. 10 karakter) -> Tersimpan di closing_notes"]
    I -->|"PAS (Rp 0)"| K["Cetak Struk Thermal Z-Report 58mm (2 Rangkap: 1 Masuk Amplop Uang, 1 Arsip Kasir)"]
    J --> K
```

**Detail Kunci *Strict Blind Count* yang Wajib Diterapkan:**
1. **Redaksi Penuh di Backend API:** Untuk role `STAFF` (dan saat `feature_blind_cash_shift = true`), endpoint `GET /api/v1/shifts` **wajib mengenolkan/menyembunyikan** `cash_in_sales`, `qris_in_sales`, `cash_out_total`, `expected_cash`, dan `variance` (`omitempty` pointer `nil`), hanya mengirim `opening_cash`, `cash_tx_count`, dan daftar `movements` yang dibuat oleh kasir pada shift tersebut.
2. **Sembunyikan Contekan di Modal Tutup Shift untuk Semua Role:** Hapus kalimat `Perkiraan sistem: Rp ...` dari `closeShiftDialog` (`web/prototype.html:4100`). Bahkan Owner/Manager harus menghitung fisik dulu baru melihat rekonsiliasi setelah submit.
3. **1x *Blind Recount Gate* (Anti Salah Hitung Manusiawi Tanpa Bocor):** Jika hitungan pertama kasir meleset (mis. uang Rp 50.000 terselip di kolong tray laci atau salah ketik digit), server menyimpan `first_counted_cash` di log audit dan memberi tahu *"Hitungan belum sesuai catatan sistem, silakan hitung ulang 1 kali lagi"* **tanpa menyebut kurang atau lebih berapa rupiah**. Pada submit kedua, angka dikunci permanen. Kasir jujur yang salah hitung terselamatkan; kasir curang tetap tidak tahu angka target sistem!
4. **Struk Z-Report Thermal 58mm:** Begitu shift `CLOSED`, tawarkan cetak struk ringkas berisi: *Nama Toko, ID Shift, Nama Akun Kasir, Jam Buka–Tutup, Modal Awal, Fisik Dihitung, Uang Ditinggal di Laci, Uang Disetor di Amplop, Catatan Kasir, dan Garis Tanda Tangan Kasir & Penerima (Owner)*. (Untuk struk yang dicetak `STAFF`, baris *Expected Sistem & Variance* dapat disembunyikan atau dicetak sesuai kebijakan toko, sementara Owner menerima notifikasi penuh di HP).

---

## 4. Kas Masuk / Kas Keluar Laci (*Petty Cash* & *Cash Drop*)

### 4.1 Audit Kondisi Kode Aktual `cash_movements`

Pemeriksaan terhadap `migrations/00001_init_core.sql:72, 216-227`, `internal/shifts/service.go:167-239`, `web/prototype.html:4052-4090`, dan `web/static/js/app.js:7514-7569` menemukan **4 kepincangan besar**:

1. **Absen 100% Mekanisme `CASH_IN` (Kas Masuk Non-Penjualan / Tambah Receh Kembalian):**
   - Constraint SQL `migrations/00001_init_core.sql:220` mengunci `CHECK (movement_type IN ('CASH_OUT', 'CASH_DROP'))`.
   - Di operasional toko kelontong, kehabisan uang kembalian receh Rp 1.000–Rp 5.000 di siang hari adalah kejadian rutin. Ketika Owner menyuntikkan tambahan modal receh Rp 200.000 ke dalam laci (tanpa menarik lembar Rp 100.000 keluar), **tidak ada menu Kas Masuk**.
2. **`CASH_DROP` (Setor Tengah Hari ke Brankas/Owner) & `cash_drop_limit` Mati Suri:**
   - Walaupun database sudah memiliki enum `CASH_DROP` dan kolom `app_settings.cash_drop_limit` (`DEFAULT 1500000`), di UI `cashOutDialog` (`web/prototype.html:4052-4090`) **tidak ada pilihan tipe `Setor Tengah Hari (Cash Drop)`** — fungsi `submitCashMovement()` (`web/static/js/app.js:7538, 7553`) men-hardcode `type: 'CASH_OUT'`.
   - Kolom `cash_drop_limit` **tidak pernah dibaca di seluruh codebase**. Ketika uang tunai di laci kasir sudah menumpuk Rp 4.000.000 di siang hari (sangat rawan dijambret atau memancing godaan), tidak ada indikator peringatan *"Laci Penuh — Segera Setor Sebagian ke Owner (Cash Drop)"*.
   - UI `submitCashMovement()` (`app.js:7525-7528`) **memaksa upload foto nota untuk semua kas keluar** (`if (!this.movementForm.proof_data_url)`). Untuk beli es batu Rp 5.000 di warung sebelah atau iuran sampah RT yang tidak punya struk, kasir dipaksa memotret telapak tangan/meja asal-asalan. Sebaliknya untuk `CASH_DROP` Rp 1.500.000 ke Owner, yang dibutuhkan bukanlah foto nota belanja, melainkan **verifikasi PIN Owner** sebagai tanda terima uang tunai!
3. **Bug Fatal S3 Presigned URL 15 Menit pada Foto Bukti Kas Keluar:**
   - **Bukti Kode:** `internal/shifts/service.go:L462-L466, L478-L479` -> `web/static/js/app.js:L7533-L7541` -> `web/static/js/api.js:L231-L242` -> `internal/storage/s3.go:L18, L108-L124`:
   - Fungsi `apiClient.uploadDataUrlMedia` membuang `uploaded.key` dan mengembalikan `uploaded.url` (yang pada `S3Store` adalah **presigned GET URL berumur 15 menit**, `defaultPresignTTL = 15 * time.Minute`!).
   - String URL sementara tersebut disimpan mentah ke kolom database `cash_movements.proof_key`!
   - Karena `shifts.Service` tidak menyuntikkan `storage.Store` untuk me-resign object key saat `ListShifts`, **15 menit setelah kasir mengunggah foto nota kas keluar, gambar bukti tersebut mati permanen (`403 ExpiredRequest`) saat dibuka Owner malam harinya!**
4. **Kekacauan Dampak ke *Expected Cash* vs Laporan Laba Rugi (Kontradiksi Produksi vs Demo):**
   - **Di Produksi (`dataSource === 'api'`):** Backend `internal/reports/service.go:256-258` menghitung `netProfit := grossProfit - writeOffLoss` tanpa query sama sekali ke `cash_movements`! Di frontend, `apiReportDashboardPatch()` (`web/static/js/app.js:4301`) men-hardcode **`periodCashOut: 0`**. Akibatnya di tab `Laporan` Owner (`web/prototype.html:2150-2151`), baris `− Kas Keluar Operasional (Laci)` **selalu menampilkan `−Rp 0`**, sehingga Laba Bersih toko di server live **palsu/terlalu tinggi** karena tidak pernah dikurangi biaya operasional laci!
   - **Di Kalkulasi Lokal/Demo (`computeFinancialSummary`, `web/static/js/app.js:L1172-L1196`):** Kebalikannya! Semua `sh.movements` dijumlahkan tanpa memfilter `m.type !== 'CASH_DROP'`, lalu langsung memotong `netProfit`. Jika ada `CASH_DROP` (setor uang laci ke brankas Owner Rp 1.500.000) atau kas keluar untuk bayar sales kulakan barang dagang Rp 500.000, **keduanya langsung dianggap biaya hangus yang menghancurkan Laba Bersih**!
   - **Di Ekspor CSV Backend (`ExportShiftsCSV`, `internal/reports/service.go:L325-L360`):** Loop `for _, m := range mvs` menjumlahkan seluruh `cash_movements` (baik `CASH_OUT` maupun `CASH_DROP`) ke satu kolom CSV `"Kas Keluar"` tanpa pemisahan, sehingga Owner yang merekap CSV tidak dapat membedakan setoran uang ke brankas vs biaya operasional toko.

### 4.2 Matriks Taksonomi Mutasi Laci yang Benar (Standar Akuntansi Ritel)

Setiap uang yang keluar/masuk laci non-penjualan wajib diklasifikasikan ke dalam **4 tipe tegas** agar *Expected Cash* laci dan *Laporan Laba Rugi* sama-sama akurat 100%:

| Tipe Mutasi Laci | Contoh Nyata di Toko Kelontong | Efek ke **Expected Cash Laci** | Efek ke **Laba Bersih (P&L)** | Efek ke **Arus Kas Toko** | Syarat Kontrol / Bukti |
| :--- | :--- | :---: | :---: | :---: | :--- |
| **`CASH_IN_FLOAT`** *(Tambah Modal / Receh)* | Owner menaruh tambahan uang receh Rp 200.000 ke laci siang hari | **Menambah (`+`)** | **Tidak Berdampak (`Rp 0`)** *(pindah kantong internal)* | Netral (atau Kas Masuk Modal jika dari luar toko) | Dicatat dengan PIN/konfirmasi Owner atau notif instan ke Owner |
| **`CASH_DROP`** *(Setor Tengah Hari)* | Laci sudah tebal Rp 2,5 juta; Owner menarik Rp 1,5 juta ke brankas | **Mengurangi (`−`)** | **Tidak Berdampak (`Rp 0`)** *(BUKAN biaya!)* | Netral *(pindah dari Laci ke Brankas Owner)* | **Wajib PIN Owner** di layar kasir (atau diinput oleh akun Owner) |
| **`EXPENSE_CASH`** *(Biaya Operasional Laci)* | Beli plastik kresek, bensin kurir galon, makan siang jaga toko, es batu | **Mengurangi (`−`)** | **Mengurangi Laba Bersih (`−`)** | **Kas Keluar Operasional (`−`)** | Pilih Kategori Biaya; foto nota wajib jika `> Rp 25.000`; simpan **object key** S3 (bukan presigned URL!) |
| **`PURCHASE_CASH`** *(Bayar Kulakan dari Laci)* | Bayar tunai sales roti/kerupuk keliling Rp 300.000 dari uang laci | **Mengurangi (`−`)** | **Tidak Mengurangi Laba Saat Beli (`Rp 0`)** *(masuk aset stok; jadi HPP saat barang terjual!)* | **Kas Keluar Kulakan (`−`)** | Otomatis tercipta dari **Faktur Kulakan** dengan sumber dana `Tunai Laci` |

---

## 5. Serah-Terima Shift (*Shift Handover*) & Peta Celah Kecurangan / *Human-Error*

Berdasarkan penelusuran kode aktual `internal/` dan `web/`, berikut adalah **9 celah kecurangan kasir (*fraud vectors*), sengketa serah-terima, dan *race condition*** yang saat ini terbuka lebar:

### 5.1 Celah #1 (KRITIS): Pencurian Tunai Lewat Klaim Pembayaran `QRIS` Langsung `PAID`
- **Bukti Kode:** `internal/orders/service.go:1024-1028` & `web/static/js/app.js:5514-5518`.
- **Mekanisme di Kode:** Pada mode default `staff_payment_mode = 'HYBRID'`, transaksi `STAFF` dengan metode `QRIS` dan `force_verify = false` langsung disimpan berstatus **`PAID` (`CONFIRMED`)** tanpa masuk ke `WAITING_APPROVAL`.
- **Skenario Kecurangan:** Pembeli belanja Rp 250.000, membayar **uang tunai** Rp 250.000, dan langsung pergi tanpa meminta struk. Kasir memasukkan uang Rp 250.000 ke saku celananya, lalu di layar kasir memilih metode bayar **`QRIS`** -> klik *Selesaikan Pembayaran*.
- **Kenapa Sulit Ketahuan:** Stok barang terpotong resmi (lolos stock opname!), `expected_cash` laci tidak bertambah (lolos *Blind Count* tutup shift `PAS Rp 0`!), dan nota **tidak muncul** di daftar *"Perlu Dicek Owner"* karena statusnya sudah `PAID`! Jika Owner tidak mencocokkan total QRIS aplikasi vs mutasi rekening BRI setiap malam, uang tersebut hilang selamanya.
- **Solusi Penutup:** Selama belum terintegrasi webhook QRIS Dinamis Payment Gateway otomatis, transaksi `QRIS` oleh `STAFF` (minimal di atas ambang tertentu mis. `> Rp 50.000`, atau seluruhnya lewat rekonsiliasi harian *Total QRIS POS vs Total Settlement Bank*) wajib memiliki kolom rekonsiliasi mutasi harian bagi Owner, atau mewajibkan input 4 digit akhir RRN/referensi / foto bukti layar sukses pelanggan untuk nominal besar.

### 5.2 Celah #2 (KRITIS): "Cuci Uang Kasbon" pada `AddInstallment` Tanpa Approval Owner
- **Bukti Kode:** `internal/httpx/router.go:753-771` & `internal/orders/service.go:525-600`.
- **Mekanisme di Kode:** Endpoint `POST /api/v1/orders/{id}/installments` bisa dipanggil oleh `STAFF`. Berbeda dengan `CreateOrder` yang menahan pembayaran `TRANSFER` ke `WAITING_APPROVAL`, fungsi `AddInstallment` **sama sekali tidak memeriksa `settings.StaffPaymentMode` maupun `settings.StaffCashApprovalLimit`**, melainkan langsung mengeksekusi:
  ```go
  // internal/orders/service.go:571-580
  q.CreateOrderPayment(ctx, sqlc.CreateOrderPaymentParams{
      ...
      PaymentMethod: pm,          // bisa "TRANSFER" atau "QRIS"!
      Amount:        in.Amount,   // bisa Rp 5.000.000!
      Status:        "CONFIRMED", // langsung CONFIRMED!
      RecordedBy:    p.UserID,
      ApprovedBy:    p.UserID,    // STAFF meng-approve dirinya sendiri!
  })
  ```
- **Skenario Kecurangan:** Pelanggan warung langganan datang membawa uang tunai Rp 1.500.000 untuk melunasi bon minggu lalu. Kasir menerima uang tunai Rp 1.500.000 tersebut, memasukkannya ke dompet pribadi, lalu membuka nota piutang di POS -> klik *Catat Cicilan / Pelunasan* -> pilih **`TRANSFER`** (atau **`QRIS`**) Rp 1.500.000. Nota berubah menjadi **`PAID`**, pelanggan mendapat pesan WA lunas, `expected_cash` laci kasir tetap Rp 0, dan Owner **tidak menerima notifikasi `WAITING_APPROVAL` sama sekali**!
- **Efek Samping Tambahan di Kode:** `UpdateOrderPaymentProgress` (`internal/db/queries/orders.sql:207-213`) juga **menimpa `orders.payment_method`** dengan metode cicilan terakhir! Jika bon Rp 600.000 awalnya punya DP `CASH` Rp 500.000 lalu dilunasi `QRIS` Rp 100.000, kolom `orders.payment_method` berubah total menjadi `'QRIS'`.
- **Solusi Penutup:** Terapkan aturan `StaffPaymentMode` & `StaffCashApprovalLimit` yang identik pada `AddInstallment`: cicilan `TRANSFER` (dan `QRIS`/`CASH > limit`) oleh `STAFF` wajib berstatus `PENDING_APPROVAL` sampai Owner mengonfirmasi mutasi rekening, serta jangan pernah menimpa metode pembayaran historis dengan satu kolom tunggal di `orders`.

### 5.3 Celah #3: Bypass Limit Tunai `STAFF` Rp 500.000 Lewat Modus `UNPAID` + DP Tunai
- **Bukti Kode:** `internal/orders/service.go:997-1006, 1047-1053, 1396-1404`.
- **Mekanisme di Kode:** `applyCashApprovalLimit` hanya memeriksa `payState.finalStatus == "PAID"`. Jika belanja pelanggan Rp 1.000.000 tunai (melebihi `staff_cash_approval_limit = 500000`), kasir dapat memilih `Belum Bayar (UNPAID)` dengan `dp_amount = 999000` (`CASH`) yang langsung lolos sebagai `CONFIRMED`, lalu melunasi sisa Rp 1.000 via `AddInstallment`! Selain itu `dp_method` tidak divalidasi enum-nya di `resolvePaymentOutcome` (`:1001-1005`) dan `finalizeMoneyFields` (`:1401`) salah mengisi `cash_received = dpAmount` meskipun `dp_method` adalah `QRIS`/`TRANSFER`.

### 5.4 Celah #4: Bom Waktu Sengketa Kas Lintas Shift pada `ApproveOrder` Tunai
- **Bukti Kode:** `internal/orders/service.go:250, 457-501, 1436`.
- **Skenario Nyata:** Pukul 13:30 (Shift Pagi — Kasir A), pembeli belanja tunai Rp 750.000 (`> 500.000`). Uang fisik Rp 750.000 masuk ke laci Kasir A, tetapi karena status order `WAITING_APPROVAL`, `bindPaymentToOpenShift` (`:1436`) melewati pengikatan shift (`cash_shift_id = NULL`). Pukul 14:00 Kasir A tutup shift (ia bisa mengambil Rp 750.000 itu karena belum masuk `expected_cash`!). Pukul 16:00 (Shift Sore — Kasir B), Owner menekan *Konfirmasi Lunas* (`ApproveOrder`). Baris `462-498` memanggil `LockOpenCashShiftByTenant` dan menambahkan `+Rp 750.000` ke **`expected_cash` milik Shift Sore (Kasir B)**! Malam harinya Kasir B dituduh tekor `-Rp 750.000` atas uang yang tidak pernah ia terima!
- **Solusi Penutup:** Ikat `cash_shift_id` **pada saat uang fisik diterima kasir** (`CreateOrder` / `ConfirmPendingOrder`), dan blokir `CloseShift` selama shift tersebut masih memiliki pembayaran tunai `PENDING_APPROVAL` yang belum diputuskan Owner!

### 5.5 Celah #5: Ketiadaan Protokol *Shift Handover* & Pemalsuan Nama `PICName`
- **Bukti Kode:** `migrations/00001_init_core.sql:201-213`, `internal/shifts/service.go:121-127`, `web/static/js/app.js:7392`.
- **Celah:** `pic_name` dapat diketik bebas oleh kasir saat buka shift (Kasir A login pakai PIN-nya tapi mengetik nama `"Budi"`), kolom `closed_by` tidak ada di tabel `cash_shifts`, kasir lain bisa ikut checkout tunai ke shift yang sedang dibuka rekannya, dan tidak ada serah-terima saldo fisik antar-kasir (*outgoing cashier* -> *incoming cashier*).
- **Solusi Penutup:** Kunci `pic_name` secara otomatis dari `p.FullName` akun yang login (`opened_by`), tambahkan `closed_by UUID`, tolak checkout tunai oleh akun `STAFF` berbeda kecuali mode *Shared Drawer* sengaja diizinkan Owner, dan wajibkan konfirmasi saldo awal terhadap `carry_over_cash` shift sebelumnya.

### 5.6 Celah #6: Void Fiktif oleh Role `MANAGER` & Ketiadaan *Partial Return*
- **Bukti Kode:** `internal/httpx/router.go:773`, `internal/orders/service.go:628-756`.
- **Celah:** Role `MANAGER` dapat membatalkan (`VOID`) nota tunai yang sudah `PAID` berjam-jam atau berhari-hari lalu tanpa batas waktu (*time-window*) dan tanpa persetujuan Owner. Jika pelanggan pagi tadi tidak mengambil struk, oknum `MANAGER` sore harinya bisa me-void nota Rp 300.000 tersebut (`expected_cash` turun Rp 300.000) lalu mengantongi uang tunai Rp 300.000 dari laci. Selain itu tidak ada fitur **Retur Sebagian (*Partial Return*)**, sehingga retur 1 barang kecil memaksa pembatalan seluruh nota besar.

### 5.7 Celah #7: *Dead-End* Salah Ketik `CASH_OUT` vs Bebasnya Mark-Up Pengeluaran Kasir
- **Bukti Kode:** `internal/shifts/service.go:167-239`, `internal/httpx/router.go:822-840`.
- **Celah Dua Sisi:**
  1. **Human-Error Tanpa Jalan Keluar:** Tidak ada endpoint pembatalan/koreksi (`VOID` mutasi kas) jika kasir salah mengetik pengeluaran `Rp 15.000` menjadi `Rp 150.000`.
  2. **Fraud Mark-Up:** Tidak ada batas nominal maksimal `CASH_OUT` yang boleh dikeluarkan `STAFF` tanpa PIN/approval Owner, dan tidak ada status `verified_by_owner` pada daftar kas keluar saat rekonsiliasi shift.

### 5.8 Celah #8: Jejak Audit (`activity_logs`) "Tulis Tapi Buta" & Menelan Error DB
- **Bukti Kode:** `internal/shifts/service.go:537-550`, `internal/orders/service.go:434-511, 608, 683, 746`, `internal/catalog/service.go:968, 1155`, `internal/httpx/router.go`.
- **Temuan:**
  1. Seluruh pemanggilan `q.InsertActivityLog` membuang error dengan `_, _ =`! Jika penulisan audit gagal, mutasi finansial tetap di-commit tanpa jejak.
  2. `ApproveOrder`, `StockIn`, dan `WriteOff` tidak menulis ke `activity_logs`.
  3. **Tidak ada satu pun endpoint `GET /api/v1/activity-logs` atau tampilan UI Log Aktivitas** di aplikasi! Owner sama sekali tidak bisa mengaudit riwayat edit modal awal, hapus shift, cicilan, atau void kecuali membuka database PostgreSQL secara langsung.

### 5.9 Celah #9: *Race Condition* Dual `OpenShift` & Checkout Tunai Owner Saat `CloseShift`
- **Bukti Kode:** `migrations/00001_init_core.sql:201-214`, `internal/shifts/service.go:136-150, 254`, `internal/orders/service.go:1440-1453`.
- **Analisis Concurrency:**
  1. **Dual `OpenShift` Paralel:** Saat belum ada baris `status = 'OPEN'`, `LockOpenCashShiftByTenant` (`SELECT ... FOR UPDATE`) mengembalikan `0 rows` tanpa mengunci apa pun. Dua request `POST /api/v1/shifts/open` yang masuk bersamaan dari dua perangkat keduanya lolos cek `pgx.ErrNoRows` dan sukses meng-insert **2 shift `OPEN` aktif sekaligus** karena tabel `cash_shifts` belum memiliki *partial unique index*:
     `CREATE UNIQUE INDEX idx_cash_shifts_one_open_per_tenant ON cash_shifts (tenant_id) WHERE status = 'OPEN';`
  2. **Checkout Tunai Manajemen Berpapasan dengan `CloseShift`:** Saat `CloseShift` mengunci baris shift `FOR UPDATE` dan mengubahnya ke `'CLOSED'`, request `CreateOrder` (`CASH`) oleh `OWNER`/`MANAGER` yang sedang mengantre lock tepat di belakangnya akan mendapati `pgx.ErrNoRows` pada `LockOpenCashShiftByTenant`, lalu karena `isMgmt == true` (`orders/service.go:1457`), transaksi tunai tersebut **tetap commit tanpa terikat ke shift lama maupun shift baru**!

---

## 6. Rancangan Terpadu: Pencatatan Pengeluaran Operasional & Faktur Kulakan Supplier

### 6.1 Kritik Tajam Kondisi Kode Saat Ini untuk Restock, HPP, & Biaya Toko

Saat ini, alur kulakan barang dan biaya operasional di `serambi-pos` masih bermental **"kalkulator stok eceran"**, belum bermental **"operasional toko kelontong/grosir sesungguhnya"**:

1. **Restock Eceran 1-Barang-1-Modal (`POST /api/v1/products/{id}/stock-in`, `internal/catalog/service.go:968-1152`, `web/prototype.html:4951-5036`):**
   - Ketika sales distributor menurunkan 1 nota kertas berisi 30 item barang, Owner dipaksa membuka-tutup dialog `Stok Masuk Cepat` **30 kali satu per satu**. Tidak ada ringkasan keranjang beli dan **tidak ada angka Total Faktur** untuk dicocokkan dengan angka tagihan sales — jika salah ketik 1 item, Owner baru sadar saat stok/HPP sudah berantakan.
2. **Foto Struk Kulakan Salah Tempat di Tabel `products.receipt_key` (`migrations/00004_product_check_flags.sql:6`, `internal/db/queries/catalog.sql:221`):**
   - Menyimpan `receipt_key` sebagai 1 kolom di master `products` membuat 1 struk kulakan berisi 25 barang tidak bisa dibagikan ke 25 produk tanpa upload berulang, dan saat minggu depan barang tersebut kulakan lagi, foto struk lama **tertimpa hilang**! Foto nota seharusnya milik **Faktur Kulakan**, bukan milik master produk.
3. **Nol Data Supplier & Nol Utang Dagang (*Tempo Sales*):**
   - Tidak ada pencatatan nama supplier/sales, nomor nota fisik, maupun **pembelian tempo (utang dagang jatuh tempo 7/14/30 hari)**. Padahal di toko grosir/sembako, menjaga jatuh tempo tagihan sales sama pentingnya dengan menagih piutang pelanggan.
4. **Distorsi HPP Akibat *Blind Latest-Cost Override* & Ketiadaan Diskon/Bonus/Ongkir:**
   - Pada produk non-batch (`track_expiry = false`, mayoritas SKU toko), `StockIn` langsung menimpa `products.cost_price = newUnitCost` (`internal/catalog/service.go:1084`, `web/static/js/app.js:6859-6862`). Jika sisa stok lama masih 100 PCS @ Rp 10.000 dan masuk stok baru 5 PCS @ Rp 13.000, seluruh 105 PCS langsung dianggap bermodal Rp 13.000!
   - Mengisi `sell_price` di `StockIn` (`catalog/service.go:1092-1112`) mengalikan harga jual secara linear ke semua satuan besar (`SellPrice * uConv`), merusak harga grosir/paket satuan `PAK`/`DUS`!
   - Tabel `price_alerts` diisi saat HPP naik (`catalog/service.go:1138-1146`), tetapi **tidak memiliki endpoint HTTP sama sekali di `internal/httpx/router.go`**, sehingga peringatan harga naik di Beranda (`web/prototype.html:769`, `app.js:2486`) **mati total (`[]`) di produksi**!
5. **Putusnya Hubungan Kulakan & Biaya dengan Kas Laci / Kas Owner:**
   - `StockIn` tidak pernah mencatat dari mana uang pembayarannya berasal. Jika kasir mengambil uang laci Rp 400.000 untuk membayar sales roti, kasir harus menginput dua kali (`Stok Masuk` + `Kas Keluar`), yang berisiko *double-counting* biaya jika `Kas Keluar` dianggap beban operasional. Sebaliknya, biaya toko besar yang dibayar Owner via transfer (listrik, gaji, sewa, plastik bal) sama sekali tidak punya tempat pencatatan di aplikasi.

---

### 6.2 Prinsip Rancangan Baru (Filosofi *Ponytail*: Sederhana untuk Pemilik Warung, Presisi secara Akuntansi)

> [!IMPORTANT]
> **Aturan Emas UX Ponytail untuk Toko Kelontong:**
> Pemilik toko kelontong **bukan akuntan korporat**. Jangan pernah memunculkan istilah *Chart of Accounts (COA)*, *Jurnal Debit/Kredit*, *Purchase Order -> Goods Receipt -> 3-Way Matching*. Pemilik toko hanya memegang **nota kertas dari sales** atau **bukti bayar listrik/plastik**, lalu menjawab 3 pertanyaan manusiawi: **(1) Beli apa & berapa? (2) Totalnya berapa? (3) Bayarnya pakai uang Laci Kasir, Uang Owner, atau Tempo (Utang dulu)?** Seluruh pemisahan aset stok, HPP, kas laci, dan laba rugi dikerjakan otomatis oleh mesin di balik layar!

---

### 6.3 Rancangan (A): Faktur Kulakan Supplier (*Purchase Invoice*)

#### Struktur Form & Skema Ringkas (3 Tabel Ramping: `suppliers`, `purchase_invoices`, `purchase_invoice_items` + `supplier_payments`)

1. **Header Faktur (1 Baris Padat di Atas):**
   - **Tanggal Nota (`invoice_date`):** Default hari ini (`Asia/Jakarta`), bisa dipilih mundur bila Owner baru merekap nota kemarin.
   - **Nama Supplier (`supplier_id` / Combobox *Searchable + Auto-Create*):** Memakai komponen combobox 1-klik yang sama dengan Pelanggan/Rak (`web/static/js/app.js:3997`). Ketik `"Indofood"` atau `"Sales Pak Budi"` -> jika belum ada, klik `+ Buat Supplier "Sales Pak Budi"` langsung di tempat (opsional tambah No. WA sales belakangan).
   - **Nomor Nota Supplier (`supplier_invoice_no`, opsional) & Foto Nota Fisik (`receipt_key`, opsional):** Kompres otomatis ke WebP -> simpan **object key** S3 (`tenants/<tid>/...webp`) di level faktur, diakses lewat presigned URL segar saat diklik. Satu foto nota otomatis terhubung ke seluruh item & batch di faktur tersebut!

2. **Daftar Item Kulakan (Tabel Input Cepat Multi-Satuan):**
   Setiap baris item mendukung pencarian nama/kode spidol/scan barcode (ditambah tombol kecil `+ Barang Baru Cepat` jika ada barang yang belum pernah terdaftar):
   - **Produk & Satuan Beli (`unit_name`, `conversion_qty`):** Pilih satuan beli sesuai kertas nota sales (mis. `DUS (40)`, `SAK (25)`, `PAK (12)`, atau `PCS (1)`).
   - **Qty Beli (`qty`) + Qty Bonus Gratis (`bonus_qty`, opsional):** Menangani kasus nyata grosir *"Beli 10 Dus Gratis 1 Dus"* -> total fisik masuk stok = `(10 + 1) × konversi`, uang dibayar tetap `10 × harga`.
   - **Harga Beli per Satuan Beli (`unit_buy_price`) ATAU Subtotal Baris (`line_subtotal`):** Dua arah! Jika nota grosir menulis `3 Dus = Rp 355.000`, Owner cukup mengetik Subtotal `355.000` tanpa pusing membagi pecahan `118.333,33` di kalkulator; sistem otomatis menghitung HPP satuan dasarnya (`NUMERIC(14,4)`).
   - **Diskon Baris (`line_discount`, opsional)** & **Tanggal Kedaluwarsa (`expiry_date`, wajib hanya jika `track_expiry = true`)**: Otomatis melahirkan batch FEFO dengan kode unik tertaut faktur (`PUR-YYYYMMDD-<6hex>`).
   - **Preview Konversi & Indikator Margin Langsung di Bawah Baris:**
     Menampilkan `+120 PCS · HPP Baru Rp 2.958/PCS (sebelumnya Rp 2.750)`. Jika HPP baru membuat margin ecer/grosir tipis (`< 5%`) atau **negatif (jual rugi!)**, baris langsung menyala kuning/merah dengan tombol inline **`Ubah Harga Jual`** per satuan (`PCS`, `PAK`, `DUS`) secara mandiri tanpa merusak harga paket satuan lain!

3. **Footer Faktur & Cross-Check Anti-Salah Ketik:**
   - **Diskon Faktur Global (`−Rp`, opsional)** dan **Ongkos Kirim / Kuli Bongkar (`+Rp`, opsional)**.
   - **Total Faktur (`grand_total`):** Angka besar yang wajib cocok dengan angka bawah di nota kertas sales sebelum disimpan.

4. **Sumber Pembayaran (`payment_source` — 3 Pilihan Tegas):**
   - **Pilihan 1: `Tunai dari Laci Kasir Shift Ini` (`DRAWER_CASH`)**
     - Hanya bisa dipilih jika sedang ada shift `OPEN`.
     - Otomatis mencatat baris `cash_movements` bertipe `PURCHASE_CASH` (`reference_id = purchase_invoice.id`) dan memotong `cash_shifts.expected_cash` dalam **1 transaksi DB atomik**! Kasir/Owner **tidak perlu** input ulang di menu Laci Kas.
   - **Pilihan 2: `Kas / Transfer Rekening Owner (Di Luar Laci)` (`OWNER_FUNDS` — Default)**
     - Bisa diinput kapan saja (termasuk malam hari saat laci sudah tutup).
     - **Sama sekali tidak menyentuh `expected_cash` laci kasir**, tetapi tercatat bersih di **Arus Kas Keluar (Kulakan)**.
   - **Pilihan 3: `Tempo / Utang Dagang ke Supplier` (`SUPPLIER_CREDIT`)**
     - Pilihan mengisi **DP Hari Ini** (opsional, dari Laci atau Uang Owner) dan **Tanggal Jatuh Tempo (`due_date`)** (chip cepat: `+7 Hari`, `+14 Hari`, `+30 Hari`).
     - Masuk ke daftar **Utang Sales Jatuh Tempo** di Beranda/Laporan Owner. Saat sales datang menagih minggu depan, Owner/Kasir menekan *Bayar Tagihan Supplier* dan memilih sumber uang saat pelunasan (`Tunai Laci Shift Ini` vs `Transfer Owner`).

> [!TIP]
> **Menjaga Kecepatan "Stok Masuk 10 Detik":** Tombol `+ Stok Masuk` pada kartu barang (`web/prototype.html:1701`) **tetap dipertahankan** untuk restock kilat 1 macam barang (mis. beli 2 pak gula darurat), tetapi di backend ia cukup memanggil mesin `CreatePurchaseInvoice` 1-item dengan tambahan 1 pilihan radio *Sumber Dana* (`Uang Owner` / `Tunai Laci` / `Tanpa Catat Kas - Koreksi Stok`). Satu mesin kebenaran (*Single Source of Truth*), zero duplikasi kode!

---

### 6.4 Rancangan (B): Pencatatan Pengeluaran Operasional Non-Barang Dagang (`store_expenses`)

Pisahkan secara tegas **Biaya Operasional Toko** dari **Belanja Barang Dagang (Kulakan)** dan dari **Setoran Laci (`CASH_DROP`)**:

1. **Form Ringkas 4 Field (Selesai < 10 Detik):**
   - **Tanggal & Jam** (default sekarang).
   - **Kategori Biaya (5 Pilihan Membumi):**
     1. `Kemasan & Perlengkapan` *(plastik kresek, sedotan, kertas thermal, lakban)*
     2. `Listrik, Air, & Internet` *(token PLN, PDAM, Wi-Fi, pulsa toko)*
     3. `Gaji, Makan, & Operasional Staf` *(gaji bulanan, uang makan/kopi jaga, THR/bonus)*
     4. `Transport & Pengiriman` *(bensin motor antar pesanan, ongkir non-kulakan, parkir)*
     5. `Operasional Lainnya` *(kebersihan/sampah, keamanan, servis alat/kulkas)*
   - **Nominal (`amount`) & Keterangan Singkat (`notes`)** + **Foto Bukti WebP (opsional untuk nominal kecil, wajib untuk `STAFF` di atas batas mis. `Rp 25.000`)**.
   - **Sumber Dana (`funding_source`):**
     - `Ambil dari Laci Kasir Shift Ini` (`DRAWER_CASH` — terbuka untuk `STAFF` & `OWNER` saat shift `OPEN`; otomatis membuat `cash_movements` bertipe `EXPENSE_CASH` yang memotong `expected_cash` laci).
     - `Uang / Rekening Owner di Luar Laci` (`OWNER_FUNDS` — khusus `OWNER`/`MANAGER`, bisa dicatat kapan pun walau shift tutup; tidak menyentuh laci kasir).
2. **Koreksi / Pembatalan Manusiawi Berjejak Audit:**
   - Sediakan aksi **`Batalkan Catatan Biaya (Void)`** khusus `OWNER` dengan wajib alasan (`void_reason`), bukan `DELETE` baris fisik! Jika biaya berasal dari `DRAWER_CASH` pada shift yang masih `OPEN`, pembatalan otomatis mengembalikan `expected_cash` laci dan terekam di `activity_logs`.

---

### 6.5 Rancangan (C): Penyatuan Otomatis & Bersih ke 3 Pilar Toko

```mermaid
flowchart LR
    subgraph Input["Input Harian Toko"]
        POS["Penjualan Kasir (POS)"]
        PUR["Faktur Kulakan Supplier"]
        EXP["Pengeluaran Operasional"]
        DRP["Cash Drop / Tambah Receh"]
    end

    subgraph Pilar1["Pilar 1: Stok & HPP"]
        FEFO["Batch FEFO + Moving Avg HPP"]
        ALT["Alert HPP Naik & Margin Tipis"]
    end

    subgraph Pilar2["Pilar 2: Laci Kas Shift"]
        LACI["Expected Cash Laci Fisik"]
    end

    subgraph Pilar3["Pilar 3: Laporan Keuangan"]
        GP["1. Laba Kotor (Omzet - HPP Terjual)"]
        NP["2. Laba Bersih (Laba Kotor - Biaya Ops - Rusak)"]
        CF["3. Arus Kas Riil + Posisi Piutang & Utang Tempo"]
    end

    PUR -->|"Tambah Stok + Alokasi Diskon/Ongkir/Bonus"| FEFO
    FEFO -->|"HPP Naik / Margin < Batas"| ALT
    POS -->|"Potong Stok & Snapshot HPP saat laku"| FEFO
    POS -->|"Omzet Bersih & HPP Terjual"| GP

    POS -->|"HANYA Tunai Masuk Shift"| LACI
    PUR -->|"HANYA jika Sumber = Tunai Laci"| LACI
    EXP -->|"HANYA jika Sumber = Tunai Laci"| LACI
    DRP -->|"Setor Owner (-) / Tambah Receh (+)"| LACI

    GP --> NP
    EXP -->|"Semua Biaya Ops (Laci + Owner)"| NP
    POS -->|"Uang Riil Diterima (paid_at)"| CF
    PUR -->|"Bayar Tunai/Transfer & Pelunasan Tempo"| CF
    EXP -->|"Uang Riil Keluar"| CF
```

#### 1. Pilar Stok & HPP (Akurat Tanpa Merusak Margin Historis)
- **Rumus HPP Efektif Faktur:** Diskon faktur global dan ongkos kirim dialokasikan proporsional ke nilai tiap baris, lalu dibagi total kuantitas satuan dasar yang benar-benar masuk (termasuk `bonus_qty`):
  $$\text{HPP Beli Efektif per Base Unit} = \frac{\text{Subtotal Baris} - \text{Proporsi Diskon} + \text{Proporsi Ongkir}}{(\text{Qty Beli} + \text{Qty Bonus}) \times \text{Konversi}}$$
- **Pembaruan HPP Tanpa Merusak Margin Historis:**
  - Transaksi penjualan masa lalu **100% kebal perubahan HPP** karena `order_items.unit_hpp` dan `orders.total_hpp` telah di-snapshot saat kejadian.
  - Untuk barang **Non-Batch (`track_expiry = false`)**, hentikan *latest cost override* mentah! Gunakan **Moving Weighted Average Cost (Rata-Rata Tertimbang Bergerak)**:
    $$\text{HPP Baru} = \frac{(\max(0, \text{Stok Lama}) \times \text{HPP Lama}) + (\text{Qty Base Masuk} \times \text{HPP Beli Efektif})}{\max(0, \text{Stok Lama}) + \text{Qty Base Masuk}}$$
    Hanya 4 baris kode Go, tanpa tabel baru, dan menjaga akurasi margin ketika stok lama yang murah masih tersisa di rak!
  - Untuk barang **Ber-Batch (`track_expiry = true`)**, setiap batch menyimpan `unit_cost = HPP Beli Efektif` masing-masing sehingga pemotongan FEFO (`internal/orders/service.go:1278-1307`) mengambil biaya batch yang benar-benar keluar, sementara `products.cost_price` disinkronkan ke rata-rata tertimbang batch aktif (atau batch FEFO terdepan).
- **Hidupkan Radar Kenaikan Harga (`price_alerts`):** Saat `HPP Beli Efektif > HPP Lama`, selain menampilkan peringatan langsung di layar input faktur, ekspos `GET /api/v1/price-alerts` dan `POST /api/v1/price-alerts/{id}/resolve` agar kartu *"Cek Harga Jual Baru"* di Beranda Owner (`web/prototype.html:769`) langsung aktif menyelamatkan toko dari jual rugi.

#### 2. Pilar Laci Kas Shift (Isolasi Ketat Fisik Uang Tunai)
- Laci kasir adalah **wadah fisik uang kertas & logam di meja depan**, bukan rekening korporat toko.
- *Expected Cash* laci **HANYA** bertambah dari: `Modal Awal` + `Penjualan/DP/Cicilan Tunai Shift Ini` + `CASH_IN_FLOAT (Tambah Receh)`.
- *Expected Cash* laci **HANYA** berkurang dari: `Refund Void/Retur Tunai yang Diambil dari Laci Shift Ini` + `EXPENSE_CASH (Biaya dari Laci)` + `PURCHASE_CASH (Kulakan Tunai dari Laci)` + `CASH_DROP (Setor Tengah Hari ke Owner)`.
- Belanja kulakan via transfer BCA/BRI Owner, belanja tempo sales, maupun bayar listrik dari m-banking Owner memiliki dampak **`Rp 0`** terhadap laci kasir.

#### 3. Pilar Laporan Keuangan Toko (3 Angka Jernih — Anti "Rugi Semu Habis Kulakan"!)
Inilah pemisahan paling krusial di tab `Laporan` (`internal/reports/service.go` & `web/prototype.html:2118-2162`) agar pemilik toko tidak salah mengambil keputusan bisnis:

1. **Laba Kotor (`Gross Profit`):**
   $$\text{Laba Kotor} = \text{Penjualan Bersih (setelah Diskon \& Retur)} - \text{HPP Barang yang Terjual}$$
   - **Prinsip Mutlak:** Belanja kulakan stok Rp 25.000.000 hari ini **TIDAK BOLEH** mengurangi Laba Kotor hari ini! Kulakan hanyalah konversi aset *Uang Kas* menjadi aset *Stok Barang Dagang di Rak*. Ia baru menjadi pengurang laba (sebagai HPP) sedikit demi sedikit saat barangnya laku dibeli pelanggan. Dengan ini, laporan harian toko **tidak akan pernah terlihat "Rugi Rp 24 Juta" secara semu sehabis kulakan besar**!
2. **Laba Bersih Operasional Sederhana (`Operating Net Profit`):**
   $$\text{Laba Bersih} = \text{Laba Kotor} - \text{Pengeluaran Operasional (Laci + Uang Owner)} - \text{Kerugian Barang Rusak/Expired}$$
   - Sambungkan query agregasi `store_expenses` ke `GET /api/v1/reports/summary` (hapus hardcode `periodCashOut: 0` di `web/static/js/app.js:4301`!), dan **kecualikan secara mutlak** `CASH_DROP` serta `PURCHASE_CASH` dari pengurang Laba Bersih!
3. **Arus Kas Riil (`Real Cashflow`) & Posisi Modal Kerja:**
   Tambahkan 1 kartu/panel ringkas berdampingan dengan Laba Bersih untuk menjawab *"Ke mana larinya uang tunai saya?"*:
   - **Uang Riil Masuk (`Cash In`):** Seluruh pembayaran tunai + QRIS + transfer + cicilan piutang yang benar-benar diterima pada periode tersebut (`op.paid_at`).
   - **Uang Riil Keluar (`Cash Out`):** Pembayaran kulakan tunai/transfer + pelunasan utang supplier + pengeluaran operasional tunai/transfer.
   - **Selisih Arus Kas (`Net Cashflow`):** `Uang Riil Masuk − Uang Riil Keluar`, didampingi 3 indikator posisi: **Nilai Aset Stok di Rak (`SUM(current_stock * cost_price)`)**, **Sisa Piutang Pelanggan (`Receivables`)**, dan **Sisa Utang Tempo Supplier (`Payables`)**.

---

## 7. Pengelompokan Akhir untuk Roadmap Eksekusi

Seluruh temuan audit dan rancangan di atas dikelompokkan ke dalam 3 kategori prioritas yang tegas dan terukur:

### (A) Blind Spot Terbesar *(Risiko Kebocoran Uang & Salah Keputusan Bisnis Paling Mematikan)*
1. **Ilusi *Blind Count* Bocor di API & UI (`internal/shifts/service.go:L515-L518`, `web/prototype.html:L920-L969, L4100`):** Kasir `STAFF` dapat mengetahui *Expected Cash* sebelum tutup laci (baik dari payload JSON `cash_in_sales`/`cash_out_total` maupun daftar transaksi), membuka jalan pencurian uang *surplus* transaksi tunai yang tidak diinput.
2. **Celah "Cuci Uang Kasbon & Tunai" oleh `STAFF` (`internal/orders/service.go:571-580, 1024-1028, 1048`):** Pelunasan piutang (`AddInstallment`) via klaim `TRANSFER`/`QRIS` oleh `STAFF` langsung `CONFIRMED` tanpa verifikasi/approval Owner, ditambah penjualan `QRIS` langsung `PAID` dan bypass limit tunai lewat `UNPAID` + DP Tunai besar.
3. **Laba Bersih Produksi Palsu & Foto Bukti Kas Keluar Mati 15 Menit (`internal/reports/service.go:257`, `web/static/js/app.js:4301`, `web/static/js/api.js:237-241`):** Di mode API produksi, seluruh pengeluaran operasional laci bernilai `Rp 0` di Laporan Laba Bersih, sementara seluruh foto bukti nota `cash_movements` kedaluwarsa `403` setelah 15 menit karena menyimpan *presigned URL* S3, bukan *object key*.
4. **Sengketa Kas Lintas Shift pada Approval Tunai & Void Shift Tutup (`internal/orders/service.go:462-498, 731-738`):** Uang fisik masuk di Shift Pagi tapi `expected_cash` dibebankan ke Shift Sore saat di-approve; serta void nota kemarin mengubah `variance` shift kemarin secara retroaktif.
5. **Nol Kontinuitas Kas Antar-Shift & Ketiadaan Pemisahan Kulakan vs Biaya vs Cash Drop:** Tidak ada pelacakan uang modal receh yang ditinggal semalam vs modal buka pagi, serta belum adanya wadah Faktur Kulakan & Biaya Non-Laci yang membuat arus kas riil toko gelap bagi Owner.

### (B) Quick Wins *(Perbaikan Cepat 1–3 Hari, Diff Kecil, Langsung Menutup Bocor Produksi)*
1. **Tutup Bocor API *Blind Count* & Contekan Modal Tutup Shift:** Redaksi `cash_in_sales`, `qris_in_sales`, dan `cash_out_total` untuk role `STAFF` di `buildShiftView` (`internal/shifts/service.go:511-525`), hormati `app_settings.feature_blind_cash_shift`, dan hapus teks `Perkiraan sistem: Rp ...` di `closeShiftDialog` (`web/prototype.html:4100`).
2. **Perbaiki Penyimpanan Foto `cash_movements` ke Object Key S3:** Ubah alur upload bukti kas keluar (`web/static/js/app.js:7533`, `api.js:231`) agar menyimpan `uploaded.key` (bukan `uploaded.url` 15 menit!) ke `cash_movements.proof_key`, dan *presign* segar melalui `storage.Store` saat `ListShifts` dipanggil.
3. **Tutup Celah Fraud `AddInstallment` & DP Tunai > Limit:** Wajibkan status `PENDING_APPROVAL` saat `STAFF` mencatat cicilan `TRANSFER` (atau `CASH > limit` / mode `APPROVAL_ONLY`) di `internal/orders/service.go:525-600`, validasi enum `dp_method`, dan terapkan `applyCashApprovalLimit` pada `DPAmount` tunai.
4. **Buka Kunci Multi-Shift Harian & Pasang Partial Unique Index Shift:** Hapus pemblokiran `shiftLockedForStaffToday` (`web/static/js/app.js:3889-3895`) agar Kasir Sore bisa membuka Shift 2 setelah Shift 1 tutup; kunci `pic_name` otomatis ke `apiUser.full_name`; perbaiki `shiftBreakdown()` (`app.js:4521`) agar menggunakan angka per-shift server (bukan `isSameLocalDay`); serta tambahkan `CREATE UNIQUE INDEX ... ON cash_shifts (tenant_id) WHERE status = 'OPEN'`.
5. **Pisahkan `FeatureBlindCashShift` dari Kewajiban Buka Shift & Tegakkan di Server:** Jangan baca `require_open_shift` dari JSON client (`orders/service.go:250, 1457`); wajibkan shift `OPEN` di server untuk seluruh penerimaan/pengeluaran uang tunai fisik dan ikat `cash_shift_id` sejak order `WAITING_APPROVAL` tunai dibuat.
6. **Aktifkan `CASH_DROP` & `CASH_IN` di UI + Sambungkan `EXPENSE_CASH` ke Laporan & CSV Server:** Buka pilihan `Biaya Operasional` vs `Setor ke Owner (Cash Drop)` vs `Tambah Receh (Cash In)` di modal Laci Kas, tampilkan alarm saat `expected_cash >= cash_drop_limit`, hitung hanya `EXPENSE_CASH` sebagai pengurang `NetProfit` di `internal/reports/service.go:L256-L258` & `web/static/js/app.js:L4301`, pisahkan kolom `CASH_OUT` vs `CASH_DROP` pada `ExportShiftsCSV` (`internal/reports/service.go:L325-L360`), serta tambahkan index `order_payments (tenant_id, cash_shift_id)` untuk mempercepat agregasi shift.
7. **Hidupkan Endpoint `price_alerts` & Pengaturan Kontrol Kas di UI:** Tambahkan `GET/PATCH /api/v1/price-alerts` di `router.go` agar warning kenaikan HPP muncul di Beranda Owner, dan tampilkan pengaturan `staff_payment_mode`, `staff_cash_approval_limit`, `cash_drop_limit`, serta `feature_blind_cash_shift` di tab `Pengaturan`.

### (C) Perbaikan Struktural *(Pondasi Jangka Menengah — 1 hingga 2 Sprint Terstruktur)*
1. **Modul *Strict Blind Count*, *Continuity Handover*, & Struk Z-Report Thermal 58mm:**
   - Tambahkan kolom `closed_by`, `cash_remitted`, `carry_over_cash`, `first_counted_cash`, dan `closing_notes` pada `cash_shifts`.
   - Bangun alur *1x Blind Recount*, kalkulator pecahan uang receh opsional, deteksi otomatis selisih modal antar-shift (*inter-shift continuity alert*), penjaga *Zombie Shift* lintas hari, serta cetak struk Z-Report thermal 58mm untuk amplop setoran.
2. **Modul Faktur Kulakan Supplier & Utang Dagang Ringan (`suppliers`, `purchase_invoices`, `purchase_invoice_items`, `supplier_payments`):**
   - Form kulakan multi-item 1 layar dengan combobox supplier *auto-create*, konversi satuan otomatis, bonus barang, alokasi diskon/ongkir, cross-check Total Faktur, 1 foto struk WebP per faktur, **Moving Weighted Average HPP** untuk barang non-batch, inline editor kenaikan harga jual per satuan, dan integrasi otomatis 3 sumber dana (`Tunai Laci`, `Kas/Transfer Owner`, `Tempo Supplier`).
3. **Modul Pengeluaran Operasional Toko (`store_expenses`) & Pemisahan 3 Pilar Laporan Keuangan:**
   - Pencatatan biaya operasional 5 kategori dengan 2 sumber dana (`Laci Kasir` vs `Uang/Rekening Owner` 24 jam) + mekanisme *Void Biaya* berjejak audit.
   - Pembaruan tab `Laporan` menjadi 3 panel jernih tanpa distorsi: **(1) Laba Kotor Penjualan**, **(2) Laba Bersih Operasional**, dan **(3) Arus Kas Riil + Posisi Nilai Stok, Piutang Pelanggan, & Utang Tempo Supplier**, dilengkapi layar pembaca `Log Aktivitas Audit` bagi Owner.
