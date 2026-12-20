# CRITIQUE 03 — Audit Kritis UI/UX, Arsitektur Informasi, Pengaturan, & Dashboard Admin (`serambi-pos`)

> **Auditor:** Worker 3 (`ux-admin`) — Staff/Principal UX Architect & Senior POS Product Manager  
> **Tanggal Audit:** Desember 2026  
> **Target Repositori:** `serambi-pos` — `HEAD 37ed800` (Mode Audit: *Strict Read-Only Code Forensics*, Terverifikasi)  
> **Acuan Standar Desain:** `ANTI_SLOP_PLAYBOOK.md`, `docs/AUDIT_UI_CORE.md`, `docs/ARCHITECTURE.md`  
> **Cakupan Bukti Kode:** `web/prototype.html` (5.636 baris), `web/static/js/app.js` (7.975 baris), `web/src/input.css` (564 baris), `web/static/js/thermalPrinter.js` (452 baris), `web/static/js/qrisEmvco.js` (385 baris), `migrations/00001_init_core.sql`–`00004_product_check_flags.sql`, `internal/httpx/{router,middleware,dto}.go`, `internal/auth/service.go`, `internal/{orders,shifts,catalog}/service.go`.

---

## Ringkasan Eksekutif (7 Temuan Paling Krusial)

1. **[P0 — Kerusakan DOM Nyata pada `Pengaturan & QRIS` + `Akun Kasir`]** Hilangnya satu tag pembuka `<div data-tour="thermal-settings" class="space-y-2.5 py-3">` di `web/prototype.html:2710` sementara tag penutup `</div>` yatimnya tertinggal di `:2769` memicu reaksi berantai yang menghancurkan struktur 12-kolom halaman Pengaturan Desktop: kolom kiri `lg:col-span-6` tertutup prematur di `:2779`, melempar form **`Akun Kasir (PIN 6 Digit)`** (`:2783–2808`) menjadi anak langsung CSS Grid selebar **1 kolom (`col-span-1` ≈ 65px!)** dengan `grid-cols-2` di dalamnya yang hancur bertabrakan, lalu menutup grid di `:2810` sehingga kolom **`QRIS Statis Toko`** (`:2813–2847`) terlempar keluar dari grid ke bawah halaman dengan garis `lg:border-l` yatim. Di versi Mobile (`profileDialog` `:4517–4621`), fitur manajemen **`Akun Kasir` bahkan tidak ada sama sekali**.
2. **[P0 — Tutorial Interaktif `0/13` Adalah *UI Bloat* Berbahaya yang Merusak State Produksi]** Komponen tutorial bergaya game (`1.117 baris` di `app.js`, termasuk coupling `#wise-tour-root` di `app.js:L1947`, `109 baris` di `input.css:L420-L528`, `~100 baris` HTML + `aria-label` di `prototype.html:L560` + `94 atribut data-tour`) **aktif secara default di produksi (`dataSource === 'api'`)** (`app.js:L54-L62`). Lebih fatal: fungsi `createTourController.start()` (`app.js:L2370-L2416`) secara paksa **mengosongkan keranjang belanja aktif (`app.cart = []`)**, **mengubah state `app.role = 'OWNER'` pada sesi Kasir (`STAFF`)**, **menyuntikkan `DUMMY_INITIAL_SHIFT` palsu**, dan pada misi `pembayaran-struk` memandu kasir menembakkan transaksi nyata ke database produksi. Komponen ini wajib **dihapus total**.
3. **[P0 — Absennya Pemisahan Terminal Kasir (POS) vs Ruang Kerja Admin (Backoffice)]** Seluruh peran dicampur dalam satu kerangka navigasi tunggal (`Beranda`, `Transaksi`, `Laci Kas`, `Barang`, `Laporan`, `Pelanggan`, `Pengaturan`). Ironisnya, fitur inti **Kasir** justru tidak punya tempat tetap di Bottom Bar Mobile maupun item aktif di Sidebar Desktop—diperlakukan sekadar sebagai popup (`txDialog` `:3425`) atau tab sementara dengan tombol `← Beranda` (`:2859`). Saat Owner membantu di meja kasir, menu & angka sensitif (`Laba Kotor`, `HPP`, `Laporan`) terbuka lebar di hadapan pembeli.
4. **[P0 — Kebocoran RBAC Role Ke-3 (`MANAGER` / Kepala Toko) & Ketiadaan *PIN Override*]** Skema DB (`00001_init_core.sql:41`) dan backend Go sudah mengenal 3 role (`OWNER`, `MANAGER`, `STAFF`), tetapi: (a) UI form tambah staf (`prototype.html:2788–2793`) mengunci hardcode `role: 'STAFF'` tanpa pilihan `MANAGER` dan tanpa fitur reset PIN; (b) `applyAuthenticatedUser` di `app.js:3177` melebur `MANAGER` menjadi `this.role = 'OWNER'` di frontend; dan (c) backend Go (`router.go:310, 362, 899`, `dto.go:44`) memberikan `MANAGER` akses penuh ke **Laporan Laba Bersih Owner, Pengaturan QRIS Toko, dan Pencabutan Akun Staf**. Di sisi lain, layar Kasir tidak memiliki **PIN Override Kepala Toko** di tempat untuk void/koreksi harga, memaksa kasir *logout-login* bolak-balik.
5. **[P1 — Krisis Arsitektur Kontainer: Pukul Rata `100dvh` di Mobile, Tanpa Slide-Over Drawer di Desktop, & Form Berat dalam Modal Sempit]** Di `web/src/input.css:L135-L193`, baik `.wise-modal` maupun `.wise-sheet` memaksa `height: 100dvh` di mobile (membuat konfirmasi 1 tombol makan layar penuh), sementara di desktop tidak ada komponen *Right Slide-Over Drawer* sama sekali. Akibatnya developer menduplikasi **~1.593 baris HTML total (~765 baris blok kembar murni)** untuk 4 fitur kembar (Kasir, Detail Nota, Drilldown Laporan, Pengaturan QRIS), sedangkan form kompleks (`Tambah/Edit Barang` multi-satuan+multi-batch, `Stok Masuk` yang hanya 1 SKU per buka modal) tercekik di dalam modal sempit.
6. **[P1 — Pencampuran Gado-Gado `Beranda` & `Laporan`]** `Beranda` (`prototype.html:575–893`) mencampur kartu BI Owner (`Omzet` & `Laba Kotor` `:655–662`) dengan antrean kasir dan widget `Cicil Cek Data Barang` (`tidyGacha` `:854`), sementara `Laporan` (`:1819–2384`) mencampur analitik P&L dengan tugas operasional harian (`Perlu Cek Rak` & tombol `Cicil`). Belum ada pemisahan tegas antara **Beranda Operasional (Action Center Hari Ini)** untuk Kepala Toko vs **Dashboard Analitik Owner (Business Intelligence)**.
7. **[P1 — Copy Bahasa Robot, Hardcode `'Karyawan 1'` / `'Adik'`, & Pelanggaran Anti-Slop di Layar 360px]** Avatar dan label profil di **5 lokasi HTML mode API** (`prototype.html:L395/L399, L418/L422, L563, L2693/L2695, L4525/L4527`) dan **6 titik fallback JS** (`app.js:L2778, L5622, L5891, L7392, L7581, L7596`) meng-hardcode `'Karyawan 1'` / `'K1'` walau staf asli login via API; toast `switchRole` membocorkan copy internal `'Mode Owner/Adik aktif'` (`app.js:L3544`); puluhan pesan error/label memuntahkan istilah teknis (`WebP`, `EMVCo`, `TLV`, `CRC16`, `BLE Classic SPP`, `Blind Count`, `SKU`, `Void`); dan layar mobile 360px mengalami penyempitan ekstrem pada search bar kasir (sisa ruang ketik ~135px) serta 5 tab bawah selebar 68px.

---

## 1. Audit Arsitektur Informasi & Matriks Kontainer UI (Desktop & Mobile)

### 1.1 Inventarisasi Menyeluruh Layar & Modal Saat Ini (8 View + 27 `<dialog>`)

Saat ini `web/prototype.html` (5.636 baris) menumpuk **8 tampilan `activeTab`** dan **27 elemen `<dialog>`** (D1–D27) sekaligus di dalam satu dokumen monolitik. Tabel berikut memetakan kondisi aktual di kode beserta kritik arsitekturalnya:

| # | Komponen / Fitur | Bukti Kode (`prototype.html`) | Kelas Kontainer Saat Ini (`input.css`) | Perilaku Aktual (Desktop / Mobile) | Kritik Tajam UX & Kesalahan Kontainer |
| :- | :--- | :--- | :--- | :--- | :--- |
| **V1** | **Beranda** | `activeTab === 'beranda'` (`:575–893`) | `<main>` `max-w-[1140px]` | Full page 2 kolom (`7/5`) / 1 kolom | Gado-gado: mencampur kartu Laba Owner, antrean kasir, cek rak, dan widget "gacha" rapikan data. |
| **V2** | **Transaksi** | `activeTab === 'transaksi'` (`:898–1109`) | `<main>` split `7/5` | Master-detail permanen `5/12` di kanan / List + `orderDetailDialog` | Di desktop, panel kanan memakan 42% layar secara permanen walau belum ada nota dipilih (`:988` ruang kosong melompong), dan menduplikasi penuh isi `orderDetailDialog` (**259 baris total**: 122 panel desktop `:988–1109` + 137 dialog mobile `:3893–4029`). |
| **V3** | **Laci Kas** | `activeTab === 'laci'` (`:1114–1365`) | `<main>` split `7/5` | Hero laci + inline accordion histori (`:1317`) / `shiftDetailDialog` | Histori shift memakai *inline accordion* di desktop tapi modal penuh di mobile; aksi kasir harian bercampur dengan `Hapus Shift` / `Edit Modal` khusus Owner. |
| **V4** | **Barang (Katalog)** | `activeTab === 'barang'` (`:1370–1814`) | `<main>` tabel 12-kol / grid 4-kol | Inline accordion di tengah baris tabel (`:1691`) atau panel atas grid (`:1531`) / modal | Klik baris ke-15 di tabel desktop membentangkan panel detail besar **di tengah tabel**, menggeser baris lain (*layout shift*) dan menduplikasi panel detail di 3 tempat (`:1531`, `:1691`, `:4239`). |
| **V5** | **Laporan** | `activeTab === 'laporan'` (`:1819–2384`) | `<main>` 2 sub-tab | Inline drilldown mengganti seluruh isi halaman (`:1849`) / `reportDialog` | Drilldown laporan diduplikasi 2 kali (**299 baris total**: 144 baris `:1849–1992` + 155 baris `:5136–5290`). Mencampur BI keuangan dengan tugas cek rak harian. |
| **V6** | **Pelanggan & Harga** | `activeTab === 'pelanggan'` (`:2389–2675`) | `<main>` split `5/7` | Master-detail halaman penuh | Sudah tepat memakai *Full Page View*, namun tersembunyi di drawer sekunder pada mobile dan belum punya tab buku piutang per pelanggan. |
| **V7** | **Pengaturan & QRIS** | `activeTab === 'pengaturan'` (`:2680–2850`) | `<main>` grid `12-kol` (**RUSAK!**) | **Hanya bisa dibuka di Desktop** (`openSettingsPage` `app.js:3713`) | **DOM pecah total akibat tag `<div>` hilang di `:2710`**. Di mobile halaman ini bahkan tidak dipakai (diganti `profileDialog` yang fiturnya timpang!). |
| **V8** | **Kasir Desktop** | `activeTab === 'kasir'` (`:2855–3352`) | `<main>` split `7/5` di dalam shell Admin | Masih dikelilingi Sidebar Backoffice `252px` (`:223`) | Bukan workspace POS murni: sidebar admin tetap makan lebar layar, tidak punya state navigasi aktif, dan menduplikasi **962 baris total** (498 desktop `:2855–3352` + 464 `txDialog` mobile `:3425–3888`). |
| **D1** | **Menu Profil Mobile** | `<dialog id="mobileDrawer">` (`:410–543`) | `.wise-drawer` (`100dvw` kiri) | Full-screen horizontal scroll-snap drawer | Dipenuhi 13 baris misi tutorial game (`:505–539`) dan **tidak memiliki tombol Logout langsung** di mode API (harus masuk lagi ke `profileDialog`!). |
| **D2** | **Kasir Mobile (2-Step)** | `x-ref="txDialog"` (`:3425–3888`) | `.wise-modal` | `100dvh` di mobile (tidak dipakai di desktop) | Kasir adalah jantung aplikasi POS, tetapi di HP dijadikan `<dialog>` overlay yang harus dibuka-tutup dari tombol kecil, bukan layar kerja utama Kasir. |
| **D3** | **Detail Transaksi** | `x-ref="orderDetailDialog"` (`:3893–4029`) | `.wise-sheet` | Centered modal `34rem` (desktop dari Beranda!) / Full `100dvh` (mobile) | Saat diklik dari `Beranda` di desktop (`openOrderDetail` `app.js:5698`), muncul sebagai popup tengah; tapi di tab `Transaksi` muncul di kolom kanan. Inkonsisten! |
| **D4** | **Buka Laci Hari Ini** | `x-ref="openShiftDialog"` (`:4034–4050`) | `.wise-sheet` | Modal `34rem` / Full `100dvh` mobile | Hanya berisi **2 input** (`PIC` & `Modal Awal`), tapi di HP dipaksa memakan layar penuh `100dvh` dengan ruang kosong menganga di bawahnya. |
| **D5** | **Catat Kas Keluar** | `x-ref="cashOutDialog"` (`:4052–4090`) | `.wise-sheet` | Modal `34rem` / Full `100dvh` mobile | Hanya 2 input teks + 1 tombol kamera bukti nota; seharusnya Compact Modal / Short Bottom Sheet, bukan `100dvh`. |
| **D6** | **Tutup Laci** | `x-ref="closeShiftDialog"` (`:4092–4113`) | `.wise-sheet` | Modal `34rem` / Full `100dvh` mobile | Hanya **1 input angka** (`Uang Fisik di Laci`), tapi memakan `100dvh` penuh di mobile. |
| **D7** | **Edit Modal Awal** | `x-ref="editOpeningCashDialog"` (`:4115–4135`) | `.wise-sheet` | Modal `34rem` / Full `100dvh` mobile | Hanya **1 input angka**, dipaksa jadi `100dvh` di mobile. |
| **D8** | **Hapus Shift Kosong** | `x-ref="deleteShiftDialog"` (`:4137–4158`) | `.wise-sheet` | Modal `34rem` / Full `100dvh` mobile | **Pelanggaran kontainer paling ekstrem:** konfirmasi Ya/Batal 1 kalimat memakan `100% tinggi layar HP (100dvh)`! |
| **D9** | **Detail Histori Shift** | `x-ref="shiftDetailDialog"` (`:4161–4234`) | `.wise-sheet` | Modal `34rem` / Full `100dvh` mobile | Cocok sebagai **Drawer** agar user bisa membandingkan shift antar-tanggal tanpa buka-tutup modal tengah. |
| **D10** | **Detail Barang (Staff)** | `x-ref="productDetailDialog"` (`:4239–4308`) | `.wise-sheet` | Modal `34rem` / Full `100dvh` mobile | Menutup tabel katalog di belakangnya; seharusnya **Slide-Over Drawer** tunggal untuk semua role (dengan seksi HPP tersembunyi bagi Kasir). |
| **D11** | **Tambah Barang Baru** | `x-ref="addProductDialog"` (`:4313–4512`) | `.wise-sheet.wise-modal-wide` | Modal `48rem` (`768px`), `max-h: 88dvh` / `100dvh` | **Terlalu berat untuk modal!** Memuat foto, rak combobox, multi-batch FEFO dinamis, dan tabel multi-satuan bertingkat + harga grosir dalam ruang scroll sempit dengan dropdown bertumpuk (`z-40`). Wajib **Full Page**! |
| **D12** | **Akun & Pengaturan (Mobile)** | `x-ref="profileDialog"` (`:4517–4621`) | `.wise-modal` | `100dvh` mobile | Duplikat parsial dari tab `Pengaturan` desktop, **kehilangan fitur `Akun Kasir`**, dan menumpuk modal `qrisSettingsDialog` di atasnya. |
| **D13** | **Nota Digital** | `x-ref="receiptDialog"` (`:4628–4652`) | `.wise-sheet` | Modal `34rem` / Full `100dvh` mobile | Muncul terpisah setelah modal kasir tertutup; pratinjau struk `<pre>` & tombol Cetak/WA seharusnya menyatu di layar *Payment Success* pada Split Checkout Modal atau Drawer Detail Nota. |
| **D14** | **Batalkan Transaksi** | `x-ref="voidDialog"` (`:4655–4672`) | `.wise-sheet` | Modal `34rem` / Full `100dvh` mobile | Hanya 1 `<textarea>` alasan batal, tetapi di mobile mengambil alih `100dvh`. Seharusnya **Compact Modal**. |
| **D15** | **Catat Cicilan Piutang** | `x-ref="installmentDialog"` (`:4675–4695`) | `.wise-sheet` | Modal `34rem` / Full `100dvh` mobile | Hanya 1 nominal + 2 pilihan metode; memaksa `closeDialog('orderDetailDialog')` (`app.js:5778`) sehingga konteks rincian nota hilang saat input cicilan! |
| **D16** | **Edit Barang Lengkap** | `x-ref="editProductDialog"` (`:4698–4948`) | `.wise-sheet.wise-modal-wide` | Modal `48rem` / `100dvh` | Lebih sesak lagi dari `addProductDialog`: ditambah daftar `Riwayat Perubahan Barang` (`:4720–4735`) + tombol `Barang Rusak / Retur` yang membuka `writeOffDialog` **di atas modal Edit Barang** (modal-on-modal!). Wajib **Full Page**! |
| **D17** | **Stok Masuk Cepat** | `x-ref="stockInDialog"` (`:4951–5036`) | `.wise-sheet` | Modal `34rem` / `100dvh` | **Salah model mental bisnis:** kulakan toko datang dalam **1 faktur berisi belasan/puluhan item**, bukan 1 barang. Modal sempit 1-item ini memaksa 20–30× klik berulang untuk 1 nota supplier! |
| **D18** | **Cek Cepat Barang** | `x-ref="quickCheckDialog"` (`:5039–5133`) | `.wise-sheet` | Modal `34rem` / `100dvh` | Dipakai untuk antrean opname beruntun (`queue_index`/`queue_total`), tetapi user buta daftar barang berikutnya karena terkurung modal 1-item. Opname rak seharusnya **Full Page Table**, sedangkan modal kecil hanya untuk koreksi kilat 1 barang. |
| **D19** | **Drilldown Laporan** | `x-ref="reportDialog"` (`:5136–5290`) | `.wise-sheet` | Mobile `100dvh` | Duplikat 100% dari blok desktop `:1849–1992`. |
| **D20** | **Export Data CSV** | `x-ref="exportDialog"` (`:5293–5323`) | `.wise-sheet` | Mobile `100dvh` (Desktop pakai popover `:1827`) | Hanya **2 pilihan tombol unduh CSV**, tapi di mobile membuka sheet `100dvh` penuh! Cukup Compact Action Sheet / Popover tunggal untuk Desktop & Mobile. |
| **D21** | **Barang Rusak / Retur** | `x-ref="writeOffDialog"` (`:5326–5372`) | `.wise-sheet` | Modal `34rem` / `100dvh` | Sering terpanggil dari dalam `editProductDialog` (`:4836`), menciptakan tumpukan 2 modal berlapis backdrop gelap. |
| **D22** | **Lightbox Foto Barang** | `x-ref="photoLightboxDialog"` (`:5375–5403`) | `.wise-sheet` | Modal `34rem` / `100dvh` | Hanya menampilkan foto + tombol ke detail barang; cukup Compact Media Lightbox. |
| **D23** | **Pengaturan QRIS (Mobile)** | `x-ref="qrisSettingsDialog"` (`:5406–5443`) | `.wise-sheet` | Modal `34rem` / `100dvh` | Duplikat penuh dari form QRIS inline (`:2813–2847`, total 73 baris: 35 inline + 38 dialog)! |
| **D24** | **Kamera Scanner QRIS** | `x-ref="qrisScanDialog"` (`:5446–5461`) | `.wise-sheet` | Modal `34rem` / `100dvh` | Membuka modal ke-3 di atas `profileDialog` -> `qrisSettingsDialog` -> `qrisScanDialog`! Cocok sebagai Compact Camera Modal. |
| **D25** | **Simulasi Scan Barcode** | `x-ref="scanDialog"` (`:5464–5480`) | `.wise-sheet` | Modal `34rem` / `100dvh` | Hanya 3 tombol dummy barcode (`8990001000012` dst.) yang bahkan **ikut tampil di produksi (`dataSource === 'api'`)** saat kasir menekan tombol `Scan` (`:2918`, `:3484`)! **Blind spot fatal:** kasir toko mengira tombol `Scan` membuka kamera barcode sungguhan, ternyata muncul 3 barang dummy Cup Puding/Mika/Nugget! |
| **D26** | **Tambah Pelanggan Cepat** | `x-ref="customerDialog"` (`:5483–5508`) | `.wise-sheet` | Modal `34rem` / `100dvh` | Hanya 2 field (`Nama` & `No. WA`), dipaksa makan `100dvh` di mobile. |
| **D27** | **Daftar Misi Tutorial** | `x-ref="tutorialDialog"` (`:5599–5632`) | `.wise-modal.wise-modal-wide` | Modal `48rem` | *UI bloat* `0/13` — wajib dihapus total bersama seluruh mesin `createTourController`. |

> [!CAUTION]
> **Temuan Mengejutkan pada Tombol `Scan` di Kasir Produksi (`D25` — `prototype.html:2918, 3484, 5464–5480`):** Tombol `Scan` di sebelah kotak pencarian Kasir (baik Desktop maupun Mobile) memanggil `openDialog('scanDialog')` yang menampilkan **3 tombol hardcoded simulasi (`Cup Puding 120ml`, `Mika Kue 2C`, `Nugget Ayam Crispy`)** tanpa guard `x-show="dataSource === 'demo'"`! Di server produksi `orenberkah.my.id`, ketika kasir menekan `Scan` untuk memindai barcode barang pembeli dengan kamera HP, yang muncul justru popup simulasi dummy!

---

### 1.2 Matriks Arsitektur Kontainer Baku (Standar Baru Desktop & Mobile)

Untuk mengakhiri duplikasi **~1.593 baris HTML total (~765 baris blok kembar murni)** dan kekacauan modal-di-atas-modal, seluruh fitur `serambi-pos` wajib tunduk pada **4 kelas kontainer baku** berikut (1 markup komponen tunggal yang beradaptasi lewat CSS responsif, bukan 2 markup terpisah):

```mermaid
flowchart TD
    A["Kebutuhan Interaksi UI"] --> B{"Berapa banyak field &\nbutuh konteks latar?"}
    B -->|"1-3 input cepat /\nkonfirmasi kritis /\nPIN 6 digit"| C["1. COMPACT MODAL\nDesktop: Centered 420px\nMobile: Auto-height Bottom Sheet (<=65dvh)"]
    B -->|"Transaksi multi-metode\nRingkasan + Eksekusi Bayar"| D["2. SPLIT MODAL\nDesktop: Centered 2-Panel 840px\nMobile: Focused Checkout Sheet (92dvh)"]
    B -->|"Inspeksi rincian item\nsambil baca tabel utama"| E["3. SLIDE-OVER DRAWER\nDesktop: Panel Kanan 460px, 100dvh\nMobile: Swipeable Bottom Sheet (85dvh)"]
    B -->|"Kerja panjang, tabel,\nfaktur multi-baris,\nkonfigurasi sistem"| F["4. FULL PAGE VIEW\nDesktop & Mobile: Route/View Penuh\ndengan Sticky Action Bar"]
```

| Kelas Kontainer | Spesifikasi Dimensi & Perilaku (Desktop `>=1024px` vs Mobile `<1024px`) | Daftar Fitur yang WAJIB Masuk Kontainer Ini | Apa yang DILARANG Masuk Sini |
| :--- | :--- | :--- | :--- |
| **1. Popup Kecil (Compact Modal)** | **Desktop:** Centered `<dialog>`, `max-width: 26rem` (`416px`), `height: auto`, `rounded-2xl`, `Esc` menutup.<br>**Mobile:** *Auto-height* Bottom Sheet (`margin-top: auto`, `height: auto`, `max-height: 68dvh`, `rounded-t-3xl` — **BUKAN `100dvh`**) atau Compact Centered Dialog (`max-w-[340px]`) untuk konfirmasi/PIN. | - **PIN Override Kepala Toko** (input 6 digit di layar Kasir untuk void/diskon/koreksi)<br>- **Buka Shift Laci** & **Tutup Shift Laci** (1–2 angka)<br>- **Kas Keluar Cepat** (nominal, keterangan, foto bukti)<br>- **Konfirmasi Kritis** (Batalkan Nota + alasan, Arsipkan Barang, Hapus Shift Kosong)<br>- **Tambah Pelanggan Kilat (`+ Baru`)** dari Kasir (Nama + No. WA wajib jika bon)<br>- **Catat Pembayaran Cicilan** & **Koreksi Stok/Rusak 1 Batch**<br>- **Kamera Pemindai Barcode / QRIS** & **Popover Pilihan Export CSV** | Form multi-bagian, daftar panjang (`x-for` > 5 baris), atau tabel multi-satuan. |
| **2. Popup Lebar / Split Modal** | **Desktop:** Centered `<dialog>`, `max-width: 52rem` (`832px`), grid 2 kolom (`5/12` Ringkasan Tagihan & Pelanggan di kiri · `7/12` Metode Bayar, Pecahan Uang Cepat / QRIS Dinamis / DP Piutang di kanan), transisi in-place ke layar **Pembayaran Berhasil + Cetak/WA Struk**.<br>**Mobile:** Focused Checkout Sheet (`max-height: 92dvh`, `rounded-t-3xl`) dengan ringkasan total kompak di header sticky + metode bayar di bawah. | - **Checkout Pembayaran POS** (Tunai, QRIS, Transfer, Piutang/DP) hingga langkah **Selesai: Cetak Struk / Kirim Nota Gambar WA / Transaksi Baru (`Enter`)** dalam **satu** modal yang sama (tanpa menutup modal kasir lalu melempar `receiptDialog` terpisah). | Mengedit katalog barang atau mengisi data produk yang belum diaudit di tengah antrean bayar. |
| **3. Drawer (Slide-over Kanan / Bottom Sheet)** | **Desktop:** Fixed kanan (`margin: 0 0 0 auto`, `width: 29rem` / `464px`, `height: 100dvh`, `border-left: 1px solid var(--border-subtle)`, animasi `translateX`), **tanpa memblokir struktur tabel kiri** (klik baris lain di tabel langsung mengganti isi Drawer tanpa *layout shift*!).<br>**Mobile:** Swipeable Bottom Sheet (`height: auto`, `max-height: 85dvh`, `rounded-t-3xl`) dengan drag handle. | - **Detail Transaksi & Nota** (rincian item, alokasi batch FEFO, riwayat cicilan, tombol Cetak/WA/Cicil/Void)<br>- **Detail Produk Cepat & Kartu Stok** (foto, semua satuan & harga, daftar batch FEFO, riwayat perubahan field, tombol cepat `+Rusak/Retur` atau `Buka Halaman Edit`)<br>- **Detail Piutang Pelanggan** (daftar seluruh nota bon aktif pelanggan tersebut + pelunasan)<br>- **Detail Histori Shift Laci** (rincian kas masuk, QRIS terpisah, bukti foto kas keluar) | Form tambah/edit master barang multi-satuan atau input faktur kulakan puluhan baris. |
| **4. Halaman Penuh (Full Page View)** | **Desktop & Mobile:** View utama di kanvas penuh (`<main>`) dengan URL/route jelas, breadcrumb kembali, dan *sticky footer bar* untuk form panjang. Zero nested modal. | - **Terminal Kasir POS** (Workspace fokus penuh terpisah dari Backoffice)<br>- **Master Katalog Barang** + **Halaman Tambah / Edit Barang & Harga Bertingkat**<br>- **Input Faktur Kulakan Supplier (Multi-Item)** (+ unggah foto nota supplier)<br>- **Opname & Cek Stok Rak Massal** (mode tabel/checklist per rak)<br>- **Pelanggan & Aturan Harga Khusus (B2B/SPPG)**<br>- **Beranda Operasional (Action Center)**<br>- **Dashboard Analitik Owner & Laporan**<br>- **Pengaturan Sistem & Manajemen Staf** | Aksi mikro 1-field (seperti input 1 angka tutup laci) yang membuat halaman terasa kosong melompong. |

---

## 2. Bongkar Tuntas Elemen UI yang Rusak & Melanggar Kaidah (Beserta Bukti Kode)

### 2.1 Forensik Layout `Pengaturan & QRIS` + `Akun Kasir` yang Pecah

#### A. Bukti Kerusakan DOM Baris-demi-Baris (`web/prototype.html:2689–2849`)

Bandingkan kode Printer Thermal di **`profileDialog` Mobile (`prototype.html:4548–4607`)** yang utuh dengan **`activeTab === 'pengaturan'` Desktop (`prototype.html:2706–2849`)** yang rusak:

- Di `profileDialog` (`:4548`), terdapat wrapper pembuka:
  ```html
  <!-- web/prototype.html:4548 (UTUH) -->
  <div data-tour="thermal-settings" class="space-y-2.5 py-3">
    <div class="flex items-center justify-between gap-2">
      ...
  </div> <!-- menutup thermal-settings di :4607 -->
  ```
- Namun di `activeTab === 'pengaturan'` (`:2710`), **baris pembuka `<div data-tour="thermal-settings" class="space-y-2.5 py-3">` terhapus**, sementara tag penutup `</div>`-nya **masih tertinggal di baris `:2769`**!

Akibat ketidakseimbangan 1 tag `<div>` tersebut, browser mem-parsing pohon DOM `activeTab === 'pengaturan'` secara cacat dengan efek domino berikut:

```text
[2681] <section class="space-y-6">
[2689]   <div class="grid grid-cols-1 gap-6 lg:grid-cols-12 lg:items-start lg:gap-8">
[2691]     <div class="space-y-5 lg:col-span-6">                  <-- KOLOM KIRI (6/12 = ~550px)
[2700]       <div class="divide-y ... border-y ... text-sm">      <-- LIST PENGATURAN
[2701]         <button>Laci Kas & Histori Shift</button>
[2706]         <button>Tema Tampilan</button>
[2710]         ⚠️ [HILANG: <div data-tour="thermal-settings" class="space-y-2.5 py-3">]
[2711..2768]   6 sub-elemen Printer Thermal menjadi anak langsung .divide-y tanpa padding (py-0),
               terbelah garis border-top di tiap sub-baris!
[2769]       </div>  <-- ❌ MENUTUP .divide-y (:2700) SECARA PREMATUR!
[2771]       <button>Reset Data Simulasi</button>                 <-- Terlempar keluar dari .divide-y
[2775]       <button>Keluar Akun / Ganti Kasir</button>           <-- Terlempar keluar dari .divide-y
[2779]     </div>    <-- ❌ MENUTUP KOLOM KIRI lg:col-span-6 (:2691) SECARA PREMATUR!

           <!-- AKIBAT 1: AKUN KASIR TERLEMPAR JADI ANAK LANGSUNG GRID 12-KOLOM TANPA col-span! -->
[2782]     <template x-if="dataSource === 'api' && role === 'OWNER'">
[2783]       <div class="space-y-3 border-t ... pt-4">            <-- ❌ DEFAULT KE col-span-1 (~65px!!)!
[2788]         <form class="grid grid-cols-2 gap-2 text-xs">      <-- ❌ 2 kolom @ ~28px di dalam ruang 65px!
                 Input "Nama lengkap kasir", "username", "PIN 6 digit",
                 dan tombol "+ Tambah Kasir" bertumpuk & meluber keluar kolom!
[2808]       </div>
[2809]     </template>
[2810]   </div>      <-- ❌ MENUTUP GRID 12-KOLOM (:2689) SECARA PREMATUR!

         <!-- AKIBAT 2: KOLOM KANAN QRIS TERLEMPAR KELUAR DARI GRID KE BAWAH HALAMAN! -->
[2813]   <div class="... lg:col-span-6 lg:border-l lg:pl-8">      <-- ❌ Berada di luar grid! Jatuh ke baris baru
           Inline QRIS Statis Toko (lebar 100%, garis border-l yatim menggantung di tepi kiri)
[2847]   </div>
[2848] </div>        <-- ❌ Menutup <section> (:2681); </section> di :2849 menjadi tag yatim!
```

#### B. Empat Cacat Arsitektural Lainnya pada Pengaturan Saat Ini

Selain bug DOM di atas, desain halaman Pengaturan saat ini memiliki 4 lubang produk yang serius:
1. **Owner di HP Tidak Bisa Mengelola Akun Kasir Sama Sekali:** Di mobile (`<1024px`), mengetuk `Pengaturan, QRIS & Tema` di `#mobileDrawer` (`prototype.html:493`) tidak membuka `activeTab = 'pengaturan'`, melainkan membuka `<dialog x-ref="profileDialog">` (`:4517–4621`). Di dalam `profileDialog`, seksi **`Akun Kasir (PIN 6 Digit)` tidak pernah ditulis!** Padahal mayoritas Owner UMKM memantau toko dari HP Android.
2. **Manajemen Staf Setengah Matang:** Form `submitCreateStaff()` (`prototype.html:2788–2793`, `app.js:2853, 3510–3525`) mengunci `staffForm.role = 'STAFF'` tanpa pilihan `Kepala Toko (MANAGER)`, tidak memiliki fitur **Ubah / Reset PIN** ketika kasir lupa PIN (padahal endpoint `PATCH /api/v1/staff/{id}` di `internal/auth/service.go:596–614` sudah mendukung perubahan `PIN`!), dan tidak memiliki konfirmasi saat menonaktifkan staf.
3. **15 Pengaturan Inti Toko di Database `app_settings` Yatim Tanpa UI:** Tabel `app_settings` (`migrations/00001_init_core.sql:L63-L84`) memiliki **16 kolom non-meta** dan baru 1 (`qris_static_payload` `L68`) yang punya UI. Endpoint `PATCH /api/v1/settings` (`internal/auth/service.go:L737-L754` `UpdateSettingsInput`, `L757-L858` `UpdateTenantSettings`) sudah menyimpan `store_name`, `store_address`, `store_phone` (yang dicetak di header struk thermal `prototype.html:L5514-L5516`!), `staff_payment_mode`, `staff_cash_approval_limit` (Rp 500.000), `cash_drop_limit` (Rp 1.500.000), `staff_access_policy` (`OFF`/`WIFI_ONLY`/`GPS_RADIUS`/`WIFI_OR_GPS`), `allowed_wifi_ip`, `store_lat`, `store_lng`, `store_gps_radius_meters`, serta toggle `feature_blind_cash_shift`, `feature_batch_expiry`, `feature_telegram_alert`, dan `feature_allow_negative_stock`. **Tidak satu pun dari ke-15 kolom ini punya form di UI!** Bahkan helper `saveApiSettings(patch)` di `app.js:L7952-L7963` menjadi *dead code* karena tidak ada form yang memanggilnya.
4. **Menu Operasional Nyasar di Pengaturan:** Tombol `Laci Kas & Histori Shift` (`prototype.html:2701–2704` & `:4533–4536`) ditaruh di urutan pertama menu Pengaturan, padahal Laci Kas sudah punya tab utama sendiri di Sidebar dan Bottom Nav.

#### C. Rancangan Baru Halaman `Pengaturan Sistem` (1 Halaman Penuh Responsif, 4 Kategori Bersih)

Hapus total duplikasi `profileDialog` dan `qrisSettingsDialog`. Satukan Pengaturan Desktop & Mobile ke dalam **1 Full Page View (`Pengaturan`)** di Ruang Admin dengan navigasi sub-seksi kiri (Desktop `3/12` nav + `9/12` konten) atau daftar seksi terstruktur (Mobile):

1. **Profil Toko & Struk:**
   - Input `Nama Toko`, `Alamat Lengkap Struk`, `Nomor Telepon / WhatsApp Toko` (langsung terhubung ke `PATCH /api/v1/settings` + live preview header struk 58mm/80mm).
   - Informasi `Kode Toko` (`tenant_slug`, mis. `orenberkah`) dengan tombol `Salin Kode Login Kasir`.
2. **Pembayaran, QRIS & Aturan Kasir:**
   - Status & Kartu Preview QRIS Toko (Nama Merchant, Kota, NMID, tombol `Unggah Gambar QRIS` / `Pindai Kamera` / `Hapus QRIS`).
   - Aturan Operasional Kasir: `Batas Tunai Langsung Kasir` (`staff_cash_approval_limit`), `Pengingat Setor Kas Laci` (`cash_drop_limit`), toggle `Sembunyikan Saldo Sistem Saat Tutup Laci` (`feature_blind_cash_shift`), toggle `Pelacakan Batch & Tanggal Kadaluarsa` (`feature_batch_expiry`), serta `Pembatasan Lokasi Kasir` (Bebas / Wi-Fi Toko / Radius GPS).
3. **Printer Thermal & Tampilan Perangkat Ini:**
   - Berlabel jelas *"Tersimpan khusus di perangkat/browser ini"*: Mode Koneksi (`Bluetooth Langsung`, `Kabel USB / Serial Laptop`, `Aplikasi RawBT Android`, `Print Standar Browser`), Ukuran Kertas (`58mm — Lebar 32 Karakter` | `80mm — Lebar 48 Karakter`), toggle `Otomatis Cetak Struk Saat Lunas`, tombol `Cetak Struk Tes`, dan pilihan `Tema Tampilan` (`Otomatis Sistem` / `Terang` / `Gelap`).
4. **Manajemen Staf & Hak Akses (Desktop & Mobile):**
   - Daftar seluruh akun (`Owner`, `Kepala Toko`, `Kasir`) lengkap dengan badge peran, status aktif, tombol `+ Tambah Staf` (Compact Modal dengan pilihan peran `Kasir` atau `Kepala Toko` + validasi PIN 6 angka), tombol `Ganti PIN`, dan tombol `Nonaktifkan Akses` (mencabut seluruh sesi aktif seketika).

---

### 2.2 Tutorial Interaktif (`0/13`) yang Wajib Dihapus Total

#### A. Peta Jejak Kode & Beban Bloat (`~1.320+ Baris Kode` + `94 Atribut DOM`)

| Lapisan | Lokasi File & Rentang Baris | Detail Komponen yang Membebani Aplikasi | Volume Beban |
| :--- | :--- | :--- | :---: |
| **Data Misi & Kalkulasi Posisi** | `web/static/js/app.js:L51-L62`, `:L64-L647` | `TOUR_STORAGE_KEY`, `WELCOME_STORAGE_KEY`, `isInteractiveTutorialEnabled()`, `TUTORIAL_MISSIONS` (**13 misi**, 63 langkah), `TUTORIAL_GROUPS`, `computeTourCardPlacement()` | **596 baris JS** |
| **Mesin Spotlight & DOM Masking** | `web/static/js/app.js:L1890-L1900`, `:L1947`, `:L2002-L2423` | `findVisibleTourTarget()`, coupling `!e.target.closest?.('#wise-tour-root')` di `attachMobileDrawer()` (`L1947`), `createTourController()` (membuat `#wise-tour-root` dengan 4 `div` penutup klik layar, ring neon berdenyut, panah melompat, mutasi `popover` top-layer, & `setInterval` 180ms) | **434 baris JS** |
| **State Alpine & Dead Methods** | `web/static/js/app.js:L2813-L2818`, `:L2854`, `:L2860`, `:L2864-L2871`, `:L3089-L3095`, `:L3720-L3724`, `:L3734-L3792` | `tutorialEnabled`, `tutorialMissions`, `tutorialGroups`, `completedMissions`, `showWelcomePrompt`, `sidebarTourOpen` (*dead state*), `_tour`, `loadTourProgress()`, `startTutorialMission()`, `stopTutorial()` (*dead method*), dll. | **87 baris JS** *(total **1.117 baris JS**)* |
| **Animasi & Styling Spotlight** | `web/src/input.css:L420-L528` | `.wise-tour-host`, `.wise-tour-mask`, `.wise-tour-ring` (`box-shadow: 0 0 0 9999px`), `.wise-tour-pointer`, `.wise-tour-card`, `@keyframes wise-tour-pulse`, `wise-tour-nudge`, `wise-tour-bounce` (106 baris aturan CSS + 3 baris header komentar) | **109 baris CSS (19,3% file CSS!)** |
| **Markup Banner, Drawer & Modal** | `web/prototype.html:L43-L63`, `:L368-L376`, `:L400`, `:L504-L539`, `:L560`, `:L5598-L5632` + seluruh DOM | Floating welcome banner `z-30`, menu popover desktop `0/13`, **13 baris misi dirender langsung di dalam `#mobileDrawer`**, `aria-label` header mobile (`L560`: `"...dan tutorial"`), `<dialog x-ref="tutorialDialog">`, serta **94 atribut** (`80 data-tour=` + `14 :data-tour=`, di 94 baris) di seluruh elemen UI | **~100 baris HTML + 94 atribut DOM** |

#### B. Empat Alasan Mengapa Komponen Ini Harus Dihapus Total (Bukan Disembunyikan)

1. **Merusak State Produksi & Membocorkan Role (`app.js:2370–2417`):**
   `isInteractiveTutorialEnabled()` (`app.js:54–62`) bernilai **`true` di server produksi** kecuali URL diberi `?tutorial=0`. Di `#mobileDrawer` (`prototype.html:516`), ke-13 misi—termasuk 7 misi grup `Manajemen Owner` (`requiresOwner: true`)—ditampilkan tanpa filter ke akun `STAFF`. Saat Kasir mengetuk misi tersebut:
   - Baris `app.js:2370–2372` mengeksekusi `if (found.requiresOwner && app.role !== 'OWNER') { app.role = 'OWNER'; }` — **mengubah paksa state role frontend Kasir menjadi `'OWNER'` di sesi produksi!**
   - Baris `app.js:2378` mengeksekusi `app.cart = []` — **menghapus isi keranjang belanja pelanggan yang sedang mengantre!**
   - Baris `app.js:2390–2392` menimpa `app.shift = clone(DUMMY_INITIAL_SHIFT)` jika laci sedang tutup!
   - Baris `app.js:2413–2416` pada misi `pembayaran-struk` memasukkan `app.products[0]` ke keranjang nyata dan memandu kasir menekan tombol `Simpan & Buat Nota` (`app.js:213`), yang menembakkan `POST /api/v1/orders` sungguhan ke PostgreSQL!
2. **Rapuh terhadap Perubahan UI (Sudah Rusak Saat Ini):**
   Sistem spotlight bergantung pada 94 selector DOM `[data-tour="..."]`. Akibat tag `<div data-tour="thermal-settings">` hilang di `prototype.html:2710`, menjalankan misi #2 (`pengaturan-toko`, langkah ke-4 `app.js:126`) di desktop langsung gagal menemukan target dan memutus tutorial dengan toast error: `"Target langkah tidak tersedia saat ini — tutorial ditutup."` (`app.js:2290`). Setiap refactor UI di masa depan akan terus merusak puluhan langkah tutorial ini.
3. **Polusi Visual pada Menu Harian Kasir:**
   Aplikasi POS dipakai ratusan kali sehari oleh orang yang sama. Menanamkan angka progres `0/13` di menu profil desktop (`:374`), subtitle `Akun, Tutorial & Pengaturan` (`:400`), banner mengambang `Selamat datang... 13 misi singkat` (`:44–63`), dan 13 baris daftar misi di dalam menu akun HP (`:505–539`) membuat aplikasi kerja terasa seperti mainan demo hackathon.
4. **Solusi Pengganti yang Jauh Lebih Manusiawi: *Contextual Empty States* (0 Baris Engine JS):**
   Staf toko tidak belajar dari membaca 63 kartu spotlight; mereka belajar saat melihat layar kosong pertama kali dengan **1 kalimat petunjuk + 1 tombol aksi langsung**:
   - **Saat Katalog Masih 0 Barang (Toko Baru):** *"Belum ada barang di katalog. Tambahkan barang pertama atau impor daftar barang toko Anda."* -> `[+ Tambah Barang Pertama]`.
   - **Saat Keranjang Kasir Kosong:** Tampilkan petunjuk tenang di area keranjang: *"Scan barcode alat kasir, atau ketik cepat jumlah + satuan + nama (contoh: `2 dus cup` atau kode spidol `segitiga`) lalu tekan `Enter`."*
   - **Saat Laci Shift Belum Dibuka:** *"Laci kasir belum dibuka. Masukkan modal uang kembalian awal sebelum menerima pembayaran tunai."* -> `[Buka Shift Laci]`.
   - **Saat QRIS Belum Terdaftar:** *"Unggah foto cetakan QRIS toko Anda satu kali agar nominal belanja pembeli otomatis terkunci."* -> `[Atur QRIS Toko]`.

---

### 2.3 Audit Copy Bahasa Robot, Jargon Developer, & Ketidakkonsistenan Istilah

Hasil penyisiran menyeluruh terhadap `web/prototype.html`, `web/static/js/app.js`, `web/static/js/thermalPrinter.js`, dan `web/static/js/qrisEmvco.js` menemukan **24 copy bermasalah** yang harus dibersihkan:

| # | Lokasi Kode (`file:baris`) | Copy Aktual di Kode | Masalah UX Bagi Staf / Owner Toko | Copy Baru yang Natural & Jelas |
| :- | :--- | :--- | :--- | :--- |
| 1 | `prototype.html:354` vs `:2776, :4614` | `Ganti Kasir / Keluar Akun` vs `Keluar Akun / Ganti Kasir` | Urutan kata terbalik-balik di 3 tempat dan membingungkan kasir: apakah ini menutup shift laci uang atau sekadar keluar sesi login? | Pisahkan aksi atau perjelas: **`Ganti Kasir (Kunci PIN)`** di Terminal Kasir, dan **`Keluar dari Akun`** di profil Admin (dengan subteks *"Shift laci tetap terbuka"* bila shift belum ditutup). |
| 2 | `prototype.html:L395/L399, L418/L422, L563, L2693/L2695, L4525/L4527` & `app.js:L2778, L5622, L5891, L7392, L7581, L7596` | `Karyawan 1`, avatar `K1`, `Karyawan 1 (Kasir)`, `Owner (Manajemen)` | **Bug identitas kaku:** Saat kasir nyata (mis. `"Siti"`) atau Kepala Toko (`"Budi"`) login di mode API, **5 blok HTML mode API** (plus 6 fallback JS) tetap menampilkan hardcode **`Karyawan 1` / `K1`** karena tidak membaca `apiUser.full_name`! *(Catatan: `prototype.html:L322` di popover desktop sudah dinamis, sedangkan `L343, L462, L464` berada di dalam switcher `dataSource === 'demo'`.)* | Tampilkan nama & inisial asli pengguna aktif (`apiUser.full_name`, mis. **`Siti`** · badge **`Kasir`** atau **`Budi`** · badge **`Kepala Toko`**). |
| 3 | `app.js:L3544` | `'Mode Owner/Adik aktif'` | Membocorkan catatan internal keluarga (`"Adik"`) ke dalam toast aplikasi! | Hapus di produksi; di mode demo cukup: **`Beralih ke tampilan Owner`**. |
| 4 | `prototype.html:L858, L864-L865` *(state: `app.js:L2491`)* | `Reset antrean ›`, `Antrean rapikan habis`, `Semua kandidat sudah ditarik.` | Jargon mekanis terjemahan gacha (`kandidat ditarik`), dan kata **`antrean`** bertabrakan langsung dengan **`Antrean Siap Bayar`** (antrean pembeli!) tepat 50px di atasnya. | **`Semua data barang sudah lengkap`**, subteks **`Tidak ada lagi barang yang belum dicek harga/stoknya`**, tombol **`Ulangi Pengecekan`**. |
| 5 | `prototype.html:3049, 3159, 3330, 3739, 3849, 3870` | `Pending / Antrean` & `Simpan ke Pending` | Mencampur bahasa Inggris `Pending` dengan `Antrean`; terlebih `Tunda Pesanan` bukanlah "Metode Pembayaran" sejajar Tunai/QRIS (aneh memilih "Bayar pakai apa? -> Pending"). | Keluarkan dari pilihan metode bayar! Cukup 1 tombol sekunder yang konsisten di keranjang: **`Tunda Pesanan`** (label daftar: **`Pesanan Ditunda`**). |
| 6 | `prototype.html:3332, 3343, 3872, 3882` | `Sudah Bunyi / Lunas (QRIS)` & `Belum Bunyi / Gangguan? Simpan ke Cek Owner` | Mengasumsikan semua toko memakai speaker suara QRIS; teks tombol 7 kata terlalu panjang dan kaku di layar sempit. | Tombol utama: **`Pembayaran QRIS Diterima (Lunas)`**; Tombol sekunder: **`Belum Masuk? Tahan & Minta Cek`** |
| 7 | `prototype.html:2816, 5412, 5452` | `...poster QRIS toko (BRI Merchant, BCA, GoPay, dll.)` & `...layar HP/BRI Merchant.` | Menyebut spesifik merek aplikasi bank tertentu berulang kali sehingga pengguna bank lain ragu apakah QRIS mereka didukung. | **`Unggah foto atau pindai kode QRIS resmi toko Anda (mendukung semua bank & e-wallet).`** |
| 8 | `prototype.html:4094` | `Tutup Laci (Blind Count)` | Istilah audit Inggris `Blind Count` asing bagi kasir toko dan memberi kesan mencurigai pegawai secara terang-terangan. | **`Tutup Shift & Hitung Uang Laci`** |
| 9 | `prototype.html:4041` | `Penanggung Jawab (PIC Laci)` | Singkatan korporat `PIC` tidak akrab bagi penjaga toko UMKM. | **`Nama Kasir Bertugas`** (otomatis terisi dari nama akun yang login). |
| 10 | `prototype.html:1860, 2260, 5142` | `Transaksi Dibatalkan (Void)` | Jargon mesin EDC/akuntansi `Void` tidak perlu ditampilkan di judul laporan ketika sudah ada kata bahasa Indonesia yang jelas. | **`Nota Dibatalkan`** |
| 11 | `prototype.html:1861, 5143` vs `:5370` vs `app.js:7329` | `Penarikan Batch (Rusak & Retur)`, `Konfirmasi Tarik & Catat Kerugian`, `Gagal menarik batch.` | Sisa istilah ERP `Tarik Batch` (lihat `AUD-02` di `AUDIT_UI_CORE.md` yang belum tuntas di laporan & tombol submit `:5370`). | Judul laporan: **`Barang Rusak, Kadaluarsa & Retur`**; Tombol submit: **`Simpan Barang Rusak`** / **`Simpan Retur Supplier`**; Error: **`Gagal menyimpan catatan stok keluar.`** |
| 12 | `prototype.html:1832, 2286–2287, 2319, 5245, 5308` & `app.js:7738` | `1288 SKU (.CSV)`, `... SKU`, `Cari semua SKU ›`, `Semua SKU ›` | Pemilik warung/toko kelontong sehari-hari menyebut *"macam barang"* atau *"jenis barang"*, bukan akronim ritel modern `SKU`. | **`1.288 Jenis Barang (.CSV)`**, **`Lihat semua barang ›`**. |
| 13 | `prototype.html:2754–2755, 4592–4593` | `58mm (32)` dan `80mm (48)` | Angka `(32)` dan `(48)` tanpa satuan membingungkan (dikira 32mm atau 32 lembar). | **`58mm (Kecil)`** dan **`80mm (Lebar)`** |
| 14 | `prototype.html:2721–2723, 4559–4561` & `app.js:6111–6112` | `BT / Serial`, `RawBT`, `Bluetooth Langsung (BLE)` | Kasir tidak paham bedanya protokol `BLE` vs `Serial` vs `SPP`. Mereka hanya tahu perangkat apa yang sedang dipakai (HP Android vs Laptop/PC). | Beri label berbasis perangkat: **`Bluetooth Langsung`**, **`USB / Bluetooth Laptop`**, **`Aplikasi RawBT (Android)`**, **`Print Browser`**. |
| 15 | `thermalPrinter.js:284` | `'Layanan cetak BLE tidak ditemukan di perangkat ini (kemungkinan RPP02 tipe Bluetooth Classic SPP).'` | Pesan error sangat teknis bak log engineer hardware; kasir panik dan tidak tahu harus menekan apa. | **`Printer ini tidak mendukung koneksi langsung dari browser. Pilih mode "Aplikasi RawBT" (di HP Android) atau "USB / Bluetooth Laptop".`** |
| 16 | `app.js:6051, 6074` | `'Aplikasi jembatan printer belum aktif di komputer kasir'` & `'Bridge printer lokal tidak terjangkau.'` | Dead code sisa jembatan Python lokal; istilah `jembatan/bridge` membingungkan pengguna non-teknis. | Hapus dead code `sendThermalPrintPayload`, atau gunakan: **`Program penghubung printer di komputer kasir belum menyala.`** |
| 17 | `prototype.html:4067, 4079, 4319, 4748` & `app.js:7526, 7567` | `(otomatis dikompres WebP)`, `28 KB WebP — siap simpan`, `Kas keluar Rp 50.000 & foto WebP (28 KB) tercatat.` | Kasir sama sekali tidak peduli format kompresi gambar `WebP` maupun ukuran kilobyte file! Membocorkan detail implementasi developer ke UI pengguna. | Label: **`Foto Bukti Nota`**; Indikator: **`Foto siap disimpan ✓`**; Toast: **`Kas keluar Rp 50.000 berhasil dicatat.`** |
| 18 | `prototype.html:2832–2833, 5427–5428` | `000201010211... (bukan NMID/MID singkat)` | Memaparkan textarea kode mentah EMVCo secara mencolok membuat Owner takut salah ketik kode panjang. | Sembunyikan textarea kode mentah di balik akordeon kecil **`Masukkan kode teks manual (opsional)`**; utamakan tombol **`Unggah Foto QRIS`** & **`Pindai Kamera`**. |
| 19 | `qrisEmvco.js:44, 49, 74, 78, 84` | `'Struktur TLV QRIS terpotong pada posisi...'`, `'Tag 00 harus bernilai 01 (EMVCo).'`, `'Checksum CRC16 tidak cocok...'` | Error parser protokol EMVCo ditampilkan mentah ke `qrisSettingsError` di layar Owner! | Terjemahkan ke bahasa manusia: **`Kode QR yang dipindai bukan QRIS pembayaran resmi atau gambar kurang jelas. Coba foto ulang cetakan QRIS toko dari jarak dekat.`** |
| 20 | `prototype.html:5466` | `Simulasi Scan Barcode` | Muncul di aplikasi produksi saat tombol `Scan` diklik! | Ganti dengan fitur pemindai kamera nyata (`BarcodeDetector` / `jsQR`): **`Pindai Barcode Barang`**, atau sembunyikan tombol `Scan` kamera bila perangkat memakai scanner USB/Bluetooth fisik. |
| 21 | `prototype.html:581` | `Wi-Fi Toko · Aktif` (saat `role === 'STAFF'`) vs `Mode Manajemen` | Klaim palsu (*hallucinated status*): teks `'Wi-Fi Toko · Aktif'` di-hardcode tampil terus walau `staff_access_policy = 'OFF'` dan HP memakai kuota seluler di luar toko! | Tampilkan informasi nyata yang berguna: **`Shift Buka · Kasir: Siti`** atau **`Laci Belum Dibuka`**. |
| 22 | `prototype.html:2865, 3439` | `Harga Otomatis` / `Harga Langganan · Auto` | Badge statis di pojok atas layar kasir yang selalu muncul tanpa aksi; menambah *visual noise* ketika pelanggan masih `Pembeli Umum`. | Sembunyikan saat pelanggan normal (`Pembeli Umum`); tampilkan hanya saat pelanggan khusus aktif, mis. **`Pelanggan: SPPG Dapur Sehat (+10%)`**. |
| 23 | `app.js:3613, 7041` | `'...Minta Owner/Manager menyelesaikan Cek Cepat Barang terlebih dulu.'` | Campur bahasa Inggris `Owner/Manager` dan menghambat transaksi di depan pembeli tanpa tombol bantuan PIN di tempat. | **`Barang ini belum memiliki harga resmi. Minta Kepala Toko memasukkan PIN atau melengkapi harga barang.`** |
| 24 | `app.js:5185, 6828, 7726, 7928` | `'...disimpan ke server.'` / `'...diunduh dari server.'` | Kalimat robotik khas developer (`ke server` vs `lokal di browser`). Bagi staf toko, menyimpan data tentu saja tersimpan di sistem. | Cukup singkat & tegas: **`Harga khusus pelanggan disimpan.`**, **`Stok masuk berhasil dicatat.`**, **`QRIS toko berhasil diaktifkan.`** |

---

### 2.4 Kepadatan Navigasi Mobile (Layar 360px) & Pelanggaran `ANTI_SLOP_PLAYBOOK.md`

#### A. Bedah Ergonomi Layar Sempit Android (`360px × 760px`)

1. **Search Bar Kasir Mobile Tercekik (`prototype.html:3458–3487`):**
   Pada viewport `360px` dengan padding horizontal `px-5` (`20px × 2 = 40px`), lebar bersih kontainer adalah `320px`. Di dalam `<form class="flex items-center gap-1.5 ... p-1.5">`, dijejalkan 4 elemen sebaris:
   - `<input id="kasir-search">` + tombol Ikon Mikrofon (`w-10` = `40px`) + tombol `Scan` (`~52px`) + tombol `Tambah` (`~66px`) + 3 gap & padding (`~28px`).
   - **Sisa lebar bersih untuk mengetik di `<input>` hanya `~134px`!** Ketika kasir mengetik `"2 dus cup puding"`, teks langsung terpotong setelah 12 huruf, dan jarak antar-tombol Mic–Scan–Tambah sangat rapat sehingga ibu jari rawan salah pencet!
   - **Solusi:** Hapus tombol `Tambah` dari dalam kotak search (`Enter` pada keyboard HP dan tap langsung pada baris hasil pencarian *sudah* memasukkan barang!), dan satukan ikon Barcode/Mic secara bersih sehingga `<input>` mendapat lebar lega **`>230px`**.
2. **Bottom Navigation 5 Kolom Sesak & Kehilangan Tombol Kasir (`prototype.html:3360–3419`):**
   - Di mode Owner (`grid-cols-5` pada `360px`), tiap tab hanya selebar **`~69px`** dengan teks mikro `text-[10px]`.
   - Lebih krusial: **tidak ada tab/tombol `Kasir` di Bottom Navigation!** Jika kasir sedang berada di tab `Laci Kas` atau mengecek stok di tab `Barang` lalu pembeli datang ke meja, kasir tidak bisa langsung membuka Kasir—harus pindah dulu ke tab `Beranda` atau `Transaksi`, baru mencari tombol `+ Transaksi`.
3. **Baris Katalog Mobile Kepenuhan Elemen (`prototype.html:1606–1659`):**
   Dalam lebar `320px`, satu baris produk memuat: Foto `44px` + Nama Barang + 3 badge inline (`Cek`, `H-7`, `Arsip`) + panah `›` + tombol pil `Cek Barang` (`:1657`). Akibatnya nama barang seperti *"Mika Kue Brownies Sekat 20x10"* terpotong menjadi *"Mika Kue Bro..."* sehingga kasir sulit membedakan varian ukuran!
4. **Target Sentuh Stepper Keranjang di Bawah Standar Ergonomi (`prototype.html:3273–3280, 3591–3598`):**
   Tombol `−`, `+`, dan ikon pensil koreksi cepat di keranjang hanya berukuran `h-7 w-7` (`28×28px` di desktop) dan `h-8 w-8` (`32×32px` di mobile)—jauh di bawah standar minimum jari `40–44px`, sangat rawan salah tekan saat antrean ramai.

#### B. Daftar Pelanggaran Nyata terhadap `ANTI_SLOP_PLAYBOOK.md`

| Aturan `ANTI_SLOP_PLAYBOOK.md` | Bukti Pelanggaran Aktual di `serambi-pos` | Perbaikan Standar Anti-Slop |
| :--- | :--- | :--- |
| **§2.A.4 & §4.B — Larangan Kapsul Sosis (`rounded-full`) selain tombol ikon bulat tunggal / avatar** | Ratusan elemen memakai `rounded-full` secara serampangan: tombol submit lebar penuh (`w-full rounded-full` di `:163, 210, 2667, 3329, 3869, 4048`), tab switch 2–4 kolom (`:99, 1997, 2019`), dan 4 tombol metode bayar (`:3046–3049`). Membuat layar penuh "sosis hijau" bertumpuk. | Gunakan hierarki radius tegas sesuai Playbook §4.B: **`rounded-xl` (12px)** untuk tombol aksi utama, tab segmented, & input baris tunggal; **`rounded-2xl` (16px)** untuk composer pencarian & modal/drawer; **`rounded-full`** khusus avatar & ikon bulat tunggal. |
| **§2.A.2 — Larangan Eyebrow / All-Caps Kicker & §2.A.5 Hairline Rules Everywhere** | Kicker kapital `text-[11px] font-bold tracking-wide uppercase` dipakai di hampir setiap seksi (`:327, 438, 475, 508, 514, 940, 1425, 2466, 2482, 2983, 3224, 3549`) dikombinasikan dengan garis `border-y divide-y` berlapis-lapis. | Ganti kicker uppercase menjerit dengan subjudul sentence-case berbobot `text-sm font-semibold text-[var(--text-primary)]` dan gunakan *whitespace* vertikal (`space-y-6`) ketimbang garis `border-y` di setiap blok kecil. |
| **§2.B.1 & §3.1 — Zero Nested Cards (*Box-in-a-Box*)** | 1. `Laporan -> Keuangan` (`:2048`): kartu `rounded-[24px] border p-5` membungkus grafik + akordeon di dalamnya.<br>2. `addProductDialog` & `editProductDialog` (`:4322, 4738, 4715`): di dalam kotak modal berborder terdapat kotak upload foto berborder, kotak stok `rounded-2xl`, dan sub-form bertingkat.<br>3. `quickCheckDialog` (`:5102, 5116`): kotak di dalam kotak modal. | Biarkan konten di dalam halaman/modal mengalir di atas kanvas bersih (`Open Canvas`) hanya dengan pemisah spasi vertikal atau garis halus tunggal tanpa kartu pembungkus berlapis. |
| **§4.A — Disiplin Token CSS vs Hardcoded Hex & Inline Styles** | `prototype.html:79, 88–97, 106, 108` serta `app.js:2181–2254` menulis puluhan `style="..."` inline mentah; ratusan class Tailwind meng-hardcode `bg-[#163300]`, `bg-[#9FE870]`, `text-[#163300] dark:text-[#9FE870]` berulang-ulang alih-alih token semantik CSS. | Pindahkan warna brand/aksen ke variabel semantik di `input.css` (`--btn-primary-bg`, `--btn-primary-fg`, `--surface-active`) dan bersihkan seluruh inline `style="..."` statis. |

---

## 3. Pemisahan Tegas: Mode Kasir (POS Workspace) vs Ruang Admin / Backoffice

### 3.1 Kritik Pencampuran Satu Shell Saat Ini

Arsitektur navigasi `serambi-pos` saat ini gagal membedakan **dua konteks ergonomis yang bertolak belakang**:
- **Konteks Meja Kasir (High-Frequency, Public-Facing, Sub-Second Muscle Memory):** Layar dilihat bersama pembeli, tangan kanan memegang scanner/mouse atau jempol di HP, fokus 100% pada *Scan/Cari -> Cek Keranjang -> Terima Uang/QRIS -> Cetak Struk -> Pelanggan Berikutnya*. Setiap piksel sidebar menu manajemen adalah pemborosan ruang dan risiko kebocoran privasi finansial toko.
- **Konteks Ruang Admin / Backoffice (Reflective, Private, Data-Dense):** Dilakukan oleh Kepala Toko di gudang/meja belakang saat barang supplier datang atau oleh Owner di rumah saat malam hari untuk mengecek laba, harga grosir pelanggan SPPG, stok opname, dan arus kas.

Saat ini keduanya dicampur: di desktop, membuka `Kasir` (`prototype.html:2855`) tetap menampilkan sidebar kiri `252px` berisi `Laporan` dan `Pelanggan & Harga`, bahkan menampilkan tombol `← Beranda` (`:2859`) seolah-olah kasir adalah halaman singgah sementara! Sebaliknya, Kasir (`STAFF`) yang login dengan PIN justru mendarat pertama kali di `Beranda` (`app.js:2460`) dan dijejali tab `Barang` (seluruh master katalog) serta menu `Pengaturan`.

### 3.2 Rancangan Arsitektur Navigasi 2 Dunia (Dual-Workspace Architecture)

```mermaid
flowchart LR
    LOGIN["Login Sesi\n(Google/Email Owner\natau PIN 6-Digit Staf)"] --> ROUTE{"Role Pengguna?"}
    ROUTE -->|"KASIR (STAFF)"| POS["DUNIA 1: MODE KASIR FOKUS TINGGI (/pos)\nFull-Viewport POS Terminal · Zero Sidebar Admin · Terkunci 1 Cabang"]
    ROUTE -->|"KEPALA TOKO (MANAGER)"| OPS["DUNIA 2: RUANG ADMIN (/admin/operasional)\nLanding: Beranda Operasional (Action Center)"]
    ROUTE -->|"OWNER"| BI["DUNIA 2: RUANG ADMIN (/admin/analitik)\nLanding: Dashboard Analitik Owner (atau Beranda Operasional)"]

    OPS <-->|"1-Klik Switch:\n[Buka Terminal Kasir]"| POS
    BI <-->|"1-Klik Switch:\n[Buka Terminal Kasir]"| POS
    POS -.->|"Kembali ke Admin:\nCek Sesi / PIN Manager-Owner"| OPS
```

#### A. Dunia 1: Mode Kasir Fokus Tinggi (`POS Workspace`)

1. **Tata Letak Desktop (`>=1024px`) — Full-Viewport Split `62% / 38%` Tanpa Scroll Halaman (`h-dvh overflow-hidden`):**
   - **Topbar Operasional Ramping (`48px`):**
     - Kiri: Nama Cabang Aktif (terkunci) + Indikator Status Laci (`● Shift Pagi · Siti` -> klik membuka Compact Modal `Kas Keluar / Info Shift / Tutup Shift`) + Indikator Printer (`🖨️ Terhubung` -> popover ringkas sambung Bluetooth).
     - Tengah/Kanan: Pill **`Pesanan Ditunda (2)`** (membuka Drawer daftar antrean siap panggil), **`Nota Shift Ini`** (membuka Drawer riwayat nota shift berjalan untuk cetak ulang struk / minta void via PIN Kepala Toko), **`Ganti Kasir (PIN)`**, dan khusus role `MANAGER`/`OWNER`: tombol **`Ruang Admin ↗`**.
   - **Panel Kiri (`62%` tinggi penuh):** Kotak pencarian pintar besar (`F2` atau `/`) dengan dukungan scanner barcode fisik otomatis + chip filter Rak/Kategori cepat + daftar/grid barang *scrollable* independen.
   - **Panel Kanan (`38%` tinggi penuh, terkunci di kanan):** Selector Pelanggan (`Pembeli Umum` / `Cari Langganan` / `+ Baru`) + daftar baris keranjang *scrollable* dengan stepper `40×40px` nyaman + tombol koreksi harga/diskon (memicu Compact Modal **PIN Kepala Toko** bila yang login adalah `Kasir`) + footer tetap berisi Total Besar, tombol **`Tunda (F4)`**, dan tombol utama **`Bayar Rp ... (F8 / Enter)`** yang membuka **Split Checkout Modal**.
2. **Tata Letak Mobile (`<1024px`) — Kasir Sebagai Layar Utama Default bagi `STAFF`:**
   - Begitu `Kasir` login dengan PIN, aplikasi **langsung membuka Mode Kasir** (bukan `Beranda`!).
   - Atas: Header kompak (`Shift Siti` | `Nota Hari Ini` | `Laci` | Avatar `Ganti PIN`).
   - Tengah: Search bar lega (`>230px` area teks + tombol kamera scan barcode nyata) + daftar hasil / pilih cepat.
   - Bawah: **Sticky Cart Summary Bar** di atas permukaan layar (`[ 4 Barang · Rp 185.000 ]  [ Bayar → ]`). Mengetuk ringkasan kiri mengangkat *Cart Sheet* untuk edit qty/satuan/pelanggan; mengetuk `Bayar →` langsung membuka *Checkout Sheet*.

#### B. Dunia 2: Ruang Admin / Backoffice (`Admin Workspace`)

Hanya dapat diakses oleh **`Owner`** dan **`Kepala Toko`** (dengan visibilitas modul mengikuti RBAC §5). Sidebar Desktop (`240px`) dan Navigasi Mobile Backoffice disusun berdasarkan pekerjaan manajemen yang jernih:

1. **Tombol Pintas Utama di Atas Sidebar:** **`[ Buka Terminal Kasir → ]`** (berpindah mulus ke Mode Kasir Fokus Tinggi tanpa kehilangan sesi).
2. **6 Menu Ruang Admin yang Bersih:**
   - **`Beranda Operasional`** *(Kepala Toko & Owner)* — Pusat tindakan harian toko.
   - **`Analitik Bisnis`** *(Khusus Owner)* — Laporan Laba Rugi, Arus Kas, & Intelijen Produk.
   - **`Katalog & Harga`** *(Kepala Toko & Owner; HPP dapat dibatasi sesuai kebijakan)* — Master Barang, Multi-Satuan, Pelanggan & Harga Khusus B2B/SPPG.
   - **`Kulakan & Stok`** *(Kepala Toko & Owner)* — Faktur Kulakan Multi-Item, Opname Stok Rak, Barang Rusak/Retur, Peringatan FEFO.
   - **`Transaksi & Piutang`** *(Kepala Toko & Owner)* — Semua Riwayat Nota, Konfirmasi Pembayaran, Buku Piutang & Pelunasan, Rekap Shift Laci.
   - **`Staf & Pengaturan`** *(Owner penuh; Kepala Toko hanya pengaturan printer perangkat)* — Profil Toko & Struk, QRIS & Pembayaran, Akun Staf & PIN.
3. **Pengaman Transisi Mode di Perangkat Bersama (Shared PC/Tablet Toko):**
   - Jika Owner/Kepala Toko masuk ke **Mode Kasir** di komputer meja kasir lalu menekan tombol **`Kunci ke Mode Kasir`** (atau otomatis setelah idle), tombol **`Ruang Admin ↗`** akan meminta **PIN Kepala Toko / Auth Owner** sebelum membuka kembali Backoffice. Dengan demikian Owner bisa membantu melayani pembeli tanpa takut kasir berikutnya mengklik balik ke halaman Laporan Laba!

---

## 4. Pemisahan Konsep `Beranda Operasional` vs `Dashboard Analitik Owner`

Salah satu kelemahan konseptual terbesar di `serambi-pos` saat ini adalah menyatukan kebutuhan *"mandor lapangan hari ini"* dengan *"evaluasi investor/pemilik modal bulanan"*. Di `prototype.html:652–674`, kartu utama `Beranda` menampilkan `Omzet Lunas Hari Ini` dan `Laba Kotor` (duplikasi dari `Laporan`), sementara di bawahnya berjejer antrean kasir dan widget gacha barang. Sebaliknya di `Laporan` (`:2300, 2349`), Owner yang sedang menganalisis margin bulanan malah disodori daftar operasional `Perlu Cek Rak`.

Keduanya WAJIB dipisahkan menjadi dua halaman dengan tujuan, metrik, dan audiens yang berbeda tajam:

### 4.1 Matriks Perbandingan Tajam

| Dimensi | `Beranda Operasional` *(Action Center Hari Ini)* | `Dashboard Analitik Owner` *(Business Intelligence)* |
| :--- | :--- | :--- |
| **Audiens Utama** | **Kepala Toko (`MANAGER`)** & **Owner** saat mengontrol operasional harian | **Eksklusif `OWNER`** (terkunci 100% dari Kasir & Kepala Toko di UI maupun API `/api/v1/reports/*`) |
| **Horison Waktu** | **Real-time & Hari Ini / H-7** (apa yang harus dikerjakan jam ini) | **Historis & Komparatif** (Hari Ini, 7 Hari, Bulan Ini, Bulan Lalu, Custom + `% vs periode sebelumnya`) |
| **Pertanyaan Inti** | *"Apakah toko berjalan lancar hari ini? Apa masalah stok, shift, atau tagihan yang harus segera saya bereskan?"* | *"Berapa laba bersih riil bisnis saya? Apakah margin naik atau bocor? Barang mana yang mencetak uang vs membekukan modal?"* |
| **Sifat Konten** | **Task-Driven (Inbox & To-Do):** Setiap baris memiliki tombol aksi penyelesaian; begitu selesai, item hilang (*Inbox Zero*). | **Insight-Driven (Tren, Rasio & Struktur Biaya):** Grafik perbandingan, P&L jujur, komposisi arus kas, Pareto produk, & ekspor CSV/Excel. |
| **Data Sensitif** | **Tidak menampilkan** Laba Bersih Toko, Margin Total, maupun Total Nilai Kekayaan Modal Gudang. | **Menampilkan penuh** Omzet Bersih, HPP Riil FEFO, Laba Kotor, Biaya Operasional, Kerugian Rusak/Expired, Laba Bersih, & Modal Tertahan. |

### 4.2 Struktur Modul `Beranda Operasional` (Action Center Hari Ini)

1. **Strip Status Toko & Laci Aktif:**
   - Menampilkan siapa kasir yang sedang bertugas, jam buka shift, jumlah nota selesai vs pesanan ditunda, serta peringatan *Cash Drop* bila uang tunai di laci sudah melampaui batas aman (mis. `> Rp 1.500.000` -> *"Segera amankan sebagian uang tunai dari laci"*).
2. **Kotak Masuk Persetujuan & Anomali Harga (Butuh Tindakan Segera):**
   - Daftar nota `Perlu Konfirmasi` (QRIS gangguan atau tunai di atas limit) -> klik membuka Drawer Detail Nota untuk `Konfirmasi Lunas` atau `Batalkan`.
   - Pengingat `HPP Kulakan Naik — Cek Harga Jual` (`priceAlerts`) ketika faktur stok masuk baru memiliki harga modal lebih tinggi sehingga margin jual tergerus.
3. **Kesehatan Rak & Peringatan FEFO:**
   - **Stok Habis & Menipis (`<= min_stock`):** dikelompokkan rapi dengan tombol `[+ Buat Daftar Kulakan]`.
   - **Batch Mendekati / Melewati Kadaluarsa (FEFO):** dipisah tegas antara `Sudah Lewat EXP (Tarik dari Rak Sekarang!)` berwarna merah vs `Mendekati EXP (H-7 / H-30 — Prioritaskan Jual Duluan)` berwarna kuning.
4. **Tagihan Piutang Perlu Ditagih:**
   - Daftar pelanggan bon yang sudah melewati batas hari / nominal terbesar, dilengkapi tombol 1-klik **`[Kirim Pengingat WA]`** dan **`[Catat Cicilan]`**.
5. **Progres Kelengkapan Data & Opname Rak (Pengganti manusiawi "Gacha"):**
   - Mengganti istilah game *"Gacha"* dengan indikator progres terukur: *"Kelengkapan Data & Cek Fisik Rak: 1.140 / 1.288 barang terverifikasi (88%)"* dengan filter per Rak (`Rak A1`, `Rak B2`) dan tombol **`[Lanjut Cek Rak Belum Lengkap]`** yang membuka halaman penuh Opname Rak.

### 4.3 Struktur Modul `Dashboard Analitik Owner` (Business Intelligence)

1. **Bar Kontrol Konteks (Sticky Top):**
   - Filter Cabang *(siap ekspansi multi-cabang)*: `[Semua Cabang ▾]` + Filter Periode (`Hari Ini` | `7 Hari` | `Bulan Ini` | `Bulan Lalu` | `Pilih Tanggal`) + Toggle `Bandingkan periode sebelumnya` + Tombol `Unduh Laporan CSV`.
2. **Kartu P&L Jujur & Ringkas (4 Pilar Utama + Delta `%`):**
   - **Omzet Penjualan Bersih** (setelah dikurangi void/retur, dengan indikator `▲ +14% vs bulan lalu` & rata-rata nilai belanja per nota / *basket size*).
   - **HPP Riil & Laba Kotor** (`Omzet − HPP Batch FEFO` beserta **`Margin Kotor %`**).
   - **Pengeluaran & Penyusutan** (`Kas Keluar Operasional Laci` + `Kerugian Barang Rusak/Expired`).
   - **Estimasi Laba Bersih Operasional** (`Laba Kotor − Pengeluaran − Kerugian` beserta **`Margin Bersih %`**).
3. **Kesehatan Arus Kas Riil (Cashflow vs Piutang Tertahan):**
   - Membedakan *omzet di atas kertas* dari *uang nyata yang masuk*: berapa `Tunai Masuk Laci`, berapa `QRIS/Transfer Masuk Rekening`, berapa `Pelunasan Piutang Lama Masuk`, dan berapa **`Piutang Baru yang Belum Dibayar`** pada periode tersebut.
4. **Intelijen Portofolio Produk & Audit Staf:**
   - **Top Penyumbang Laba vs Top Volume:** Membedakan barang yang ramai terjual tapi untung tipis vs barang penyumbang rupiah laba terbesar.
   - **Dead Stock & Modal Tertahan:** Barang dengan `0 penjualan` dalam 30/60 hari terakhir diurutkan berdasarkan **`Nilai Modal Mengendap (Stok × HPP)`** terbesar agar Owner tahu barang mana yang harus diobral/dihentikan kulakannya.
   - **Audit Disiplin Operasional:** Rekap selisih kas per shift (`variance`) dan daftar nota yang di-*void* beserta siapa yang mengotorisasi dan alasannya.

---

## 5. Arsitektur Siap Ekspansi: 3 Role (`Owner`, `Kepala Toko`, `Kasir`) & Filter Multi-Cabang

### 5.1 Temuan Audit Implementasi Role & `tenant_id` Saat Ini

Berdasarkan pemeriksaan `migrations/00001_init_core.sql`, `migrations/00002_hybrid_auth.sql`, `internal/httpx/{router,middleware,dto}.go`, `internal/auth/service.go`, dan `web/static/js/app.js`:

1. **Fondasi yang Sudah Baik:**
   - Kolom `users.role` di PostgreSQL sudah memiliki constraint 3 peran: `CHECK (role IN ('OWNER', 'MANAGER', 'STAFF'))` (`00001_init_core.sql:41`).
   - Hybrid Auth sudah berjalan: `OWNER` login memakai Google OAuth / Email+Argon2id, sedangkan `STAFF` & `MANAGER` login memakai `tenant_slug` + `username` + `PIN 6 digit` (`00002_hybrid_auth.sql:1–24`, `internal/auth/service.go:501–542`).
   - Redaksi HPP berbasis tipe DTO di Go (`internal/httpx/dto.go:8–48`) memastikan payload JSON untuk `STAFF` tidak pernah menyertakan `cost_price` atau `total_hpp` sejak level serialisasi server.
2. **Tiga Celah Serius yang Harus Diperbaiki:**
   - **Celah 1 (`app.js:3177`):** `this.role = user.role === 'STAFF' ? 'STAFF' : 'OWNER';` menghapus eksistensi `MANAGER` di seluruh state frontend! Akibatnya Kepala Toko melihat tombol khusus Owner (`Edit Modal`, `Hapus Shift`, `Lihat Struk`) yang memicu error `403` saat diklik.
   - **Celah 2 (`router.go:310, 362, 899` & `dto.go:44`):** Backend saat ini menyamakan `MANAGER` dengan `OWNER` hampir di semua endpoint sensitif: Kepala Toko bisa membuka `/api/v1/reports/summary` (melihat seluruh laba bersih toko!), mengubah `/api/v1/settings` (mengganti QRIS statis toko!), dan mengakses `/api/v1/staff` (menonaktifkan rekan kerja atau membuat akun manager baru!).
   - **Celah 3 (Absennya *Supervisor PIN Override*):** Saat `Kasir` salah input nota atau pembeli batal beli setelah nota tersimpan, `POST /api/v1/orders/{id}/void` (`router.go:773`) menolak `STAFF` mentah-mentah tanpa jalur otorisasi PIN di tempat.

### 5.2 Matriks Hak Akses (RBAC) Praktis 3 Role + Mekanisme *PIN Override*

State frontend `this.role` wajib mempertahankan nilai asli `'OWNER' | 'MANAGER' | 'STAFF'` (dengan computed getter `isOwner`, `isManagerOrOwner`, `isCashier`), dan backend Go wajib menertibkan batas `MANAGER` sesuai matriks berikut:

| Domain & Aksi Spesifik | `Owner` (`OWNER`) | `Kepala Toko` (`MANAGER`) | `Kasir` (`STAFF`) | Mekanisme di Terminal Kasir |
| :--- | :---: | :---: | :---: | :--- |
| **Terminal Kasir POS:** Buat transaksi, scan/cari, tunda pesanan, terima Tunai / QRIS / Piutang pelanggan terdaftar | ✅ Penuh | ✅ Penuh | ✅ Penuh | Langsung oleh akun aktif |
| **Diskon Manual / Koreksi Harga Satuan Insidental di Keranjang** | ✅ Langsung | ✅ Langsung | 🔒 **Via PIN Override** | Popup kecil **PIN Kepala Toko/Owner (6 digit)**; mencatat `approved_by` di `order_items` / `activity_logs` |
| **Batalkan Nota (`Void`) / Batalkan Pesanan Ditunda** | ✅ Langsung | ✅ Langsung | 🔒 **Via PIN Override** | Kasir isi alasan batal + Kepala Toko ketik PIN 6 digit di modal yang sama (tanpa logout sesi kasir!) |
| **Konfirmasi Nota `Perlu Dicek` (QRIS gangguan / Tunai > Limit)** | ✅ Penuh | ✅ Penuh *(sampai batas plafon)* | ❌ Hanya lihat status | Dari Drawer Detail Nota / PIN Override di tempat |
| **Laci Kas:** Buka Shift, Kas Keluar + Foto Nota, Tutup Shift (Hitung Fisik) | ✅ (Lihat selisih) | ✅ (Lihat selisih shift cabang) | ✅ (*Blind count*: tanpa bocoran saldo sistem) | Terikat shift aktif cabang |
| **Laci Kas Sensitif:** Koreksi Modal Awal Shift Terbuka & Hapus Shift Kosong | ✅ Penuh | 🔒 Opsional / Log Audit Ketat | ❌ Ditolak | Khusus Ruang Admin |
| **Katalog & Harga:** Lihat barang, satuan, rak, & batch FEFO | ✅ (+ HPP & Margin) | ✅ (+ HPP Beli Satuan saat Kulakan, tanpa Laba Total Toko) | ✅ (Hanya Harga Jual & Stok, **Zero HPP**) | Read-only cepat di POS; kelola di Admin |
| **Katalog & Stok:** Tambah/Edit Barang, Input Faktur Kulakan, Opname Rak, Catat Barang Rusak/Retur | ✅ Penuh | ✅ Penuh | ❌ Ditolak (kecuali input hitung fisik opname tanpa HPP bila ditugaskan) | Halaman Penuh Ruang Admin |
| **Pelanggan:** Tambah pelanggan biasa (`Nama + WA`) | ✅ Penuh | ✅ Penuh | ✅ Dari Kasir (`+ Baru`) | Compact Modal |
| **Pelanggan B2B/SPPG:** Atur diskon `-%`, markup `+%`, & harga khusus per barang | ✅ Penuh | ✅ (Dengan batas tidak di bawah HPP) | ❌ Hanya otomatis terpakai saat pilih pelanggan | Halaman Penuh Ruang Admin |
| **`Beranda Operasional` (Action Center Hari Ini)** | ✅ Penuh | ✅ **Landing Utama** | ❌ (Kasir langsung mendarat di Terminal POS) | Ruang Admin |
| **`Dashboard Analitik Owner` (Laba Bersih, Margin Total, Modal Tertahan, Export CSV Keuangan)** | ✅ **Eksklusif Owner** | ❌ **DITOLAK (`403`)** | ❌ **DITOLAK (`403`)** | Endpoint `/api/v1/reports/*` dikunci `RequireRole("OWNER")`! |
| **Pengaturan QRIS Statis Toko, Profil Bisnis, & Manajemen Akun/PIN Staf** | ✅ **Eksklusif Owner** | ❌ **DITOLAK (`403`)** | ❌ **DITOLAK (`403`)** | Endpoint `PATCH /settings` & `/staff` dikunci `RequireRole("OWNER")`! |
| **Pengaturan Perangkat Lokal (Sambung Printer Bluetooth & Tema Layar)** | ✅ Lokal browser | ✅ Lokal browser | ✅ Popover ringkas di Topbar POS | `localStorage` per perangkat |

> [!TIP]
> **Desain Endpoint *Supervisor PIN Override* yang Sangat Ringan (Ponytail):** Cukup 1 endpoint stateless `POST /api/v1/auth/authorize-action` (atau field opsional `supervisor_username` + `supervisor_pin` langsung pada payload `POST /api/v1/orders/{id}/void`). Server memverifikasi Argon2id PIN milik user `MANAGER`/`OWNER` di `tenant_id` (dan cabang) yang sama, mengeksekusi aksi dalam 1 request atomik, mengisi kolom `voided_by` / `approved_by` dengan ID supervisor tersebut, tanpa pernah menimpa cookie sesi `Kasir` yang sedang login!

---

### 5.3 Kerangka Arsitektur Multi-Cabang Ringan (Future-Proof Tanpa ERP Berlebihan)

Saat ini skema `00001_init_core.sql` mengasumsikan **`1 tenant = 1 toko fisik`** (`app_settings` berelasi `1:1` dengan `tenants`, dan `products` menggabungkan identitas katalog dengan `current_stock` serta `rack_location`). Agar `serambi-pos` siap ketika Owner membuka **Cabang ke-2** tanpa perlu membongkar ulang UI maupun terjebak kompleksitas ERP raksasa, berikut kerangka arsitektur *Ponytail*-nya:

#### A. Pemisahan Konseptual `tenant_id` (Bisnis Owner) vs `branch_id` (Cabang Fisik)

```mermaid
erDiagram
    tenants ||--|{ branches : "memiliki 1..N cabang (default: Cabang Utama)"
    tenants ||--o{ products : "katalog & satuan bersama"
    tenants ||--o{ customers : "pelanggan & aturan harga B2B bersama"
    tenants ||--o{ users : "OWNER (branch_id NULL = semua cabang)"
    branches ||--o{ users : "MANAGER & STAFF (terikat branch_id)"
    branches ||--o{ branch_stocks : "stok, min_stock & lokasi rak per cabang"
    branches ||--o{ product_batches : "batch FEFO per cabang"
    branches ||--o{ cash_shifts : "laci kas per cabang"
    branches ||--o{ orders : "nota & nomor urut per cabang"
```

1. **Zero-Friction bagi Toko Tunggal (95% UMKM Awal):**
   - Saat Owner mendaftar toko baru, sistem otomatis membuat 1 baris default di `branches` (`is_main = true`, mis. `"Toko Utama"`).
   - **Aturan Emas UI Anti-Clutter:** Selama `branches.length === 1`, **seluruh komponen pemilih cabang (*Branch Switcher*) disembunyikan otomatis (`x-show="branches.length > 1"`)**. Toko 1 cabang tidak pernah melihat istilah "Cabang" sama sekali!
2. **Batas Entitas yang Bersih:**
   - **Level Tenant (`tenant_id` saja — Dibagi Bersama Antar-Cabang):** Identitas barang (`products`: SKU, nama, foto, kode spidol) & konversi satuan (`product_units`: barcode, harga jual standar), serta `customers` & `customer_prices` (pelanggan SPPG/grosir tetap dikenali di cabang mana pun).
   - **Level Cabang (`tenant_id` + `branch_id` — Terisolasi Fisik):** Pengaturan cabang (alamat struk, telepon struk, `qris_static_payload` cabang, Wi-Fi/GPS cabang), stok fisik & lokasi rak (`branch_stocks` + `product_batches` + `stock_movements`), `cash_shifts` & `cash_movements`, serta `orders` & `tenant_counters` (penomoran struk per kode cabang, mis. `OB-CB1-0001`).

#### B. Arsitektur State & Posisi UI *Branch Context Switcher*

| Ruang Kerja | Perilaku Konteks Cabang (`activeBranchId`) | Posisi & Desain UI |
| :--- | :--- | :--- |
| **Mode Kasir (`POS Workspace`)** | **TERKUNCI KERAS ke 1 `branch_id` spesifik** (diambil dari `user.branch_id` milik Kasir/Kepala Toko, atau dipilih 1× oleh Owner saat menekan `Buka Terminal Kasir` dan dikunci selama shift terbuka). | **TIDAK ADA dropdown ganti cabang di layar Kasir!** Hanya badge teks statis di topbar (`📍 Cabang Pasar Baru`) untuk mencegah bencana kasir salah memotong stok Cabang 1 saat melayani pembeli di Cabang 2. |
| **Dashboard Analitik Owner & Daftar Transaksi** | Mendukung opsi agregat **`ALL` (`Semua Cabang`)** maupun filter 1 cabang (`branch_id = X`). Query SQL cukup memakai pola ringan: `WHERE tenant_id = $1 AND ($2::uuid IS NULL OR branch_id = $2)`. | **Branch Context Switcher** di Topbar kanan atas halaman Admin: pill dropdown bersih `[ 📍 Semua Cabang (2) ▾ ]` -> `Semua Cabang (Gabungan)` / `Cabang Utama` / `Cabang 2`. Saat `Semua Cabang` dipilih, Dashboard Analitik menampilkan kartu mini perbandingan omzet & laba per cabang. |
| **Halaman Mutasi Fisik Admin (`Faktur Kulakan`, `Opname Rak`, `Laci Kas`, `Pengaturan Struk/QRIS`)** | **Wajib 1 cabang spesifik** (jika sebelumnya Owner berada di `Semua Cabang`, otomatis memilih cabang terakhir/utama dan menampilkan banner jelas `"Menginput stok untuk: Cabang Utama [Ganti]"`). | Selector cabang aktif menyatu di header halaman kerja agar tidak pernah terjadi input faktur kulakan tanpa cabang tujuan yang jelas. |

> [!NOTE]
> **Batas Anti-Overengineering (Apa yang SENGAJA Tidak Dibangun Dulu):** Sesuai prinsip *Ponytail & YAGNI*, **jangan** membangun modul ERP Surat Jalan Transfer Antar-Gudang multi-status (`Draft -> In-Transit -> Received`), katalog harga berbeda-beda tiap cabang, atau konsolidasi akuntansi buku besar ganda saat ini. Jika suatu saat Owner memindahkan 5 dus barang dari Cabang 1 ke Cabang 2, cukup gunakan mutasi `Stok Keluar` & `Stok Masuk` biasa dengan catatan sampai volume bisnis benar-benar membutuhkannya.

---

## 6. Pengelompokan Akhir untuk Roadmap Eksekusi

Seluruh temuan audit dan rancangan arsitektur di atas dikelompokkan ke dalam 3 prioritas eksekusi yang tegas:

### (A) Blind Spot Terbesar *(Risiko Kritis yang Saat Ini Tidak Disadari)*

1. **Halaman `Pengaturan & QRIS` Desktop Rusak Secara Struktural & Hilang di Mobile:** Hilangnya 1 tag `<div>` di `web/prototype.html:L2710` menghancurkan layout `Akun Kasir` menjadi kolom ~65px dan melempar `QRIS Statis Toko` keluar dari grid, sementara di HP (`profileDialog`) manajemen `Akun Kasir` bahkan absen total dan **15 kolom** `app_settings` tidak punya UI.
2. **Tutorial `0/13` Aktif di Produksi & Mengacak-Acak Data/Role Aktif:** `createTourController.start()` (`app.js:2370–2417`) dapat dipicu oleh Kasir di server produksi, mengubah `app.role` menjadi `'OWNER'`, menghapus isi keranjang pelanggan (`app.cart = []`), menyuntikkan shift dummy, dan memicu pembuatan order nyata ke DB.
3. **Tombol `Scan` di Kasir Produksi Membuka Popup 3 Barang Dummy (`prototype.html:2918, 3484, 5464`):** Tanpa guard `dataSource === 'demo'`, kasir toko sungguhan yang menekan `Scan` malah disuguhi simulasi barcode `Cup Puding / Mika Kue / Nugget`.
4. **Kebocoran Hak Akses `MANAGER` (Kepala Toko) di Frontend & Backend:** Frontend melebur `MANAGER` menjadi `OWNER` (`app.js:3177`), sedangkan backend Go memberikan `MANAGER` akses ke Laporan Laba Bersih Owner (`/reports`), perubahan QRIS toko (`/settings`), dan pencabutan akun staf (`/staff`).
5. **Model Input Kulakan 1-Barang-per-Modal (`stockInDialog`):** Tidak sesuai realitas operasional toko yang menerima faktur kertas supplier berisi puluhan item sekaligus, sementara kasir di meja depan tidak punya mekanisme *PIN Override Kepala Toko* untuk batal nota/koreksi tanpa logout.

---

### (B) Quick Wins *(Dampak Instan, Risiko Rendah, Diff Kode Kecil)*

1. **Pulihkan Tag Pembuka `<div class="space-y-2.5 py-3">` yang Hilang di `web/prototype.html:2710`** untuk seketika menyembuhkan layout 12-kolom `Pengaturan & QRIS` + `Akun Kasir` di desktop, serta tampilkan bagian manajemen staf di tampilan mobile.
2. **Hapus Total Seluruh Kode Tutorial Interaktif `0/13`:** Buang **`1.117 baris` JS** di `app.js` (termasuk coupling `#wise-tour-root` di `L1947`), **`109 baris` CSS** `.wise-tour-*` di `input.css:L420-L528`, banner sapaan + daftar 13 misi di `#mobileDrawer` + `aria-label` header mobile (`prototype.html:L560`) + `tutorialDialog` + seluruh **`94 atribut data-tour`** (`80 data-tour=` + `14 :data-tour=`) di `prototype.html`. Ukuran aset langsung menyusut tajam, menu profil menjadi bersih, dan celah korupsi state produksi tertutup 100%.
3. **Bersihkan Hardcode Identitas & Copy Bahasa Robot (24 Item Tabel §2.3):**
   - Ganti seluruh hardcode `'Karyawan 1'` / `'K1'` di **5 blok HTML mode API** (plus 6 fallback JS) dengan nama & inisial asli `apiUser.full_name` + label peran yang benar.
   - Hapus toast `'Mode Owner/Adik aktif'`, sembunyikan/ganti `scanDialog` dummy di mode API, ganti istilah teknis (`WebP`, `EMVCo/TLV/CRC16`, `BLE Classic SPP`, `Blind Count`, `Void`, `SKU`, `Tarik Batch`, `Pending`) dengan bahasa toko yang natural.
4. **Lengkapi Form Manajemen Staf yang Sudah Didukung Backend:** Tambahkan pilihan role (`Kasir` vs `Kepala Toko`) pada `staffForm` (`prototype.html:2788`) dan tombol `Ganti PIN` yang memanggil `PATCH /api/v1/staff/{id}` (`internal/auth/service.go:596`), plus tombol `Keluar Akun` langsung di `#mobileDrawer`.
5. **Legakan Ergonomi Mobile 360px & Perbaiki Tinggi Modal Kecil:**
   - Hapus tombol `Tambah` redundant dari dalam kotak search kasir mobile (`:3486`) agar ruang ketik `<input>` melebar dari `~134px` ke `>230px`, dan perbesar tombol stepper keranjang ke minimal `40×40px`.
   - Ubah CSS `.wise-sheet` di mobile (`input.css:177–193`) dari pukul rata `height: 100dvh` menjadi `height: auto; max-height: 85dvh; margin-top: auto; border-radius: 1.5rem 1.5rem 0 0` agar dialog kecil (`Hapus Shift`, `Tutup Laci`, `Void`, `Export CSV`) tampil sebagai *short bottom sheet* proporsional, bukan layar penuh.

---

### (C) Perbaikan Struktural *(Fondasi Produk POS Kelas Industri & Siap Ekspansi)*

1. **Pisahkan Arsitektur 2 Dunia: `Mode Kasir Fokus Tinggi` vs `Ruang Admin / Backoffice`:**
   - Keluarkan Terminal Kasir dari kungkungan sidebar Admin menjadi *Full-Viewport Distraction-Free POS Workspace* (dan jadikan landing default untuk `Kasir`), lengkap dengan pengaman PIN saat berpindah kembali ke Ruang Admin di perangkat bersama.
2. **Unifikasi 4 Kontainer UI Baku & Eliminasi ~1.593 Baris Duplikasi Markup Desktop-Mobile (~765 baris blok kembar murni):**
   - Bangun komponen kontainer responsif tunggal (**Compact Modal**, **Split Checkout Modal**, **Right Slide-Over Drawer / Mobile Bottom Sheet**, dan **Full Page View**).
   - Ubah `Tambah/Edit Barang` menjadi **Full Page View**; bangun halaman penuh **Input Faktur Kulakan Supplier (Multi-Item)** dan **Opname Stok Rak Massal**; ubah `Detail Transaksi`, `Detail Barang & Batch`, serta `Detail Shift` menjadi **Slide-Over Drawer** kanan di desktop.
3. **Pisahkan `Beranda Operasional (Action Center)` dari `Dashboard Analitik Owner (BI)`:**
   - Jadikan `Beranda Operasional` sebagai pusat kerja harian Kepala Toko (inbox approval, stok menipis, FEFO mendekati expired, tagihan jatuh tempo, progres cek rak).
   - Jadikan `Dashboard Analitik Owner` sebagai ruang BI eksklusif Owner (P&L bersih dengan perbandingan periode `%`, arus kas riil vs piutang baru, serta analisis *Top Profit Contributors* vs *Dead Stock Modal Tertahan*).
4. **Penertiban Penuh RBAC 3-Role + *Supervisor PIN Override* di Kasir:**
   - Pisahkan state `MANAGER` dari `OWNER` di frontend; kunci ketat `/api/v1/reports/*`, `PATCH /api/v1/settings`, dan `/api/v1/staff` hanya untuk `OWNER`; serta sediakan Compact Modal **PIN Kepala Toko (6 Digit)** di layar Kasir untuk otorisasi *void* dan koreksi harga tanpa logout.
5. **Fondasi Skema & UI Multi-Cabang Ringan (`tenant_id` + `branch_id`):**
   - Siapkan pemisahan tabel master level tenant vs tabel operasional level cabang (`branches`, `branch_stocks`) dengan 1 cabang default otomatis (UI *Branch Context Switcher* di Topbar Admin otomatis tersembunyi untuk toko 1 cabang, sementara Mode Kasir selalu terkunci ke 1 cabang fisik).
