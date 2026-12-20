# CRITIQUE 04 — Forensik Performa `orenberkah.my.id` vs Lokal & Peta Bom Waktu Arsitektur

> **Auditor:** Worker 4 (`perf-arch`) — Principal Systems/Performance Engineer & Go/PostgreSQL/Frontend Architect  
> **Target Audit:** `serambi-pos` (`feat/issue-117-quick-check-split` @ `37ed800`, live `https://orenberkah.my.id/?mode=api`)  
> **Metode:** Inspeksi forensik kode aktual (*read-only*, berbasis bukti baris kode, ukuran byte riil `wc -c` / `gzip -5`, struktur indeks SQL, dan perhitungan RTT jaringan). Seluruh koordinat baris diverifikasi ulang terhadap `HEAD` (`37ed800`).

---

## Ringkasan Eksekutif: Mengapa Lokal Terasa Instan tetapi `orenberkah.my.id` Terasa Nge-Lag?

Kelambatan di `orenberkah.my.id` **bukan misteri tunggal**, melainkan efek perkalian berantai (*multiplicative amplification*) dari **6 faktor yang di lokal bernilai ~0, tetapi di produksi meledak serentak**:

| Faktor Pembeda | Di Lokal (`localhost` / Mode Demo) | Di Produksi (`orenberkah.my.id`) | Faktor Pengali Lag |
| :--- | :--- | :--- | :--- |
| **1. Jarak Jaringan HTTP (User → Server)** | Loopback `127.0.0.1` (**~0,2 ms RTT**) | Indonesia → Cloudflare `SIN` → Heroku Region **`us` (`us-east-1`, Virginia AS)** (**~250–350 ms RTT** per hop sekuensial) | **~1.400× lebih lambat per round-trip** |
| **2. Latensi Go → PostgreSQL × Query Berurutan** | Unix/localhost Docker (**~0,15 ms/query**) → 152 query = **~23 ms** | Dyno Heroku US → Heroku Postgres `essential-0` lintas VPC/AZ (**~3–7 ms/query**) → 152 query `ListShifts` = **~600–1.100 ms**; 75 query `CreateOrder` = **~300–550 ms** | **~30–45× amplifikasi SQL berurutan** |
| **3. Skala Data di Memori Alpine.js (`Proxy`)** | `mockData.js` hanya **32 SKU** & segelintir nota dummy | **1.288+ SKU riil** + ribuan satuan/batch + riwayat nota penuh tanpa `LIMIT` | **~40× beban iterasi & kloning `Proxy`** |
| **4. Re-Sync Penuh Pasca-Aksi Kasir** | Mutasi array di RAM (`0 ms` network) | Selesai **1 checkout / void / write-off**, frontend memanggil `syncApiCatalogAndCustomers()` → menembak ulang **6 endpoint penuh (~177 query SQL + unduh ulang >1,5 MB JSON)**! | **Badai jaringan & freeze UI tiap transaksi** |
| **5. Unmemoized Getter Alpine + Hidden DOM** | 32 SKU × 71 panggilan `ownerDashboard` = tak terasa | 1.288 SKU × **71 ikatan `ownerDashboard`** & **10 ikatan `searchResults`** (termasuk di dalam `<dialog>` tertutup!) dievaluasi ulang tanpa cache setiap *reactive tick* | **Puluhan ribu evaluasi `Proxy` per klik/ketik** |
| **6. Microsoft Clarity DOM `MutationObserver`** | **Mati total** (`location.hostname !== 'localhost'`, `prototype.html:19`) | **Aktif penuh** pada dokumen 5.636 baris, men-serialisasi ribuan mutasi node `x-for` di *main thread* | **Hanya membebani produksi (0% di lokal)** |

---

## Bagian 1 — Forensik Akar Masalah: Bedah Lapis demi Lapis (Jaringan hingga Browser)

### 1.A. Topologi Infrastruktur & Efek *Latency Amplification* (Lokal 0,2 ms vs Prod Lintas Benua)

Berdasarkan `docs/INFRASTRUCTURE.md:9-25, 54-67`, `cmd/serambi-pos/main.go:66-119`, dan `internal/db/pool.go:12-33`, jalur fisik setiap request produksi adalah:

```mermaid
flowchart LR
    U["Kasir / Owner di Indonesia\n(IndiHome / Seluler 4G)"]
    CF["Cloudflare Edge SIN\n(Singapura · Proxied)"]
    HR["Heroku Router + Basic Dyno\ntokoorenberkah-pos · Region: US (Virginia)\n512 MB RAM · Shared Fractional vCPU"]
    PG[("Heroku Postgres essential-0\npostgresql-sinuous-22577 · Region: US\nMax 20 Conns · Shared IOPS")]

    U -- "20–60 ms" --> CF
    CF -- "230–280 ms lintas Pasifik/Atlantik" --> HR
    HR -- "3–7 ms/query × N query SEKUENSIAL!" --> PG
```

#### Bukti Arsitektural & Konsekuensi Nyata:
1. **Salah Benua (`Region: us` untuk user 100% Indonesia — `docs/INFRASTRUCTURE.md:15`):**
   - Walaupun DNS `orenberkah.my.id` di-proxy Cloudflare edge Singapura (`SIN`, `docs/INFRASTRUCTURE.md:65`), Cloudflare **tidak meng-cache** dokumen `/` (`Cache-Control: no-store, max-age=0`, `internal/httpx/router.go:961`) maupun `/api/v1/*`.
   - Setiap request dinamis harus menyeberang dari Singapura ke Northern Virginia (`us-east-1`, ~15.000 km, batas fisika serat optik + routing = **230–280 ms RTT**; ditambah jaringan seluler/ISP Indonesia → Singapura **20–60 ms** = **250–340 ms base RTT** per 1 request HTTP, belum termasuk CPU & DB).
2. **Karakteristik Dyno `Basic` + Postgres `essential-0` (`docs/INFRASTRUCTURE.md:16, 22`):**
   - Dyno `Basic` ($7/bln, 512 MB RAM) **tidak tidur (no 30s Eco sleep)**, tetapi berjalan di atas *shared burstable/throttled vCPU* dan me-restart container minimal setiap ~24 jam (*daily cycling*).
   - Add-on `heroku-postgresql:essential-0` ($5/bln) berada pada instance AWS multi-tenant terpisah jaringan VPC dari dyno aplikasi (bukan memori bersama seperti Docker lokal). Setiap 1 eksekusi query SQL (`pool.Query` / `tx.QueryRow`) membayar **~3–7 ms network + scheduler overhead**, serta dibatasi keras maksimal **20 koneksi total**.
3. **Matematika *Latency Amplification* Berbasis Kode Aktual:**
   Ketika handler Go mengeksekusi puluhan/ratusan query SQL **secara sekuensial** (tanpa `JOIN` agregat dan tanpa `pgx.Batch`), latensi kecil antar-container di AS terakumulasi menjadi detik:

| Operasi Nyata di Aplikasi | Jumlah HTTP Stage × Query SQL Sekuensial (Bukti Kode) | Waktu di Lokal (`0,2ms` HTTP / `0,15ms` SQL) | Waktu di Prod `orenberkah.my.id` (`280ms` HTTP / `4,5ms` SQL + Serialisasi) |
| :--- | :--- | :--- | :--- |
| **Buka Halaman / Refresh (`initApiAuth` Owner)** | **4 tahap HTTP berurutan** (`HTML` → `JS modules` → `providers` → `me` → `staff` → `Promise.all` 6 API) + **~180 query SQL** (`app.js:3142-3209`) | **~35–50 ms** (terasa instan) | **~2.400 – 4.500 ms** (layar putih `x-cloak` + *"Memuat sesi..."*) |
| **`GET /api/v1/shifts` (`ListShifts`)** | 1 HTTP + `1 auth + 1 list + (50 shift × 3 query)` = **152 query SQL berurutan** (`internal/shifts/service.go:90-104, 434-456`) | **~23 ms** | **~950 – 1.450 ms** (1 koneksi DB tertahan >0,7 dtk!) |
| **Checkout 10 Barang (`POST /api/v1/orders`)** | 1 HTTP + **~65–80 query SQL berurutan di dalam 1 `BEGIN..COMMIT`** (`internal/orders/service.go:190-308`) | **~12–18 ms** | **~650 – 1.200 ms** (selama itu row `cash_shifts` & `tenant_counters` terkunci!) |
| **Efek Ekor Pasca-Checkout / Void / Write-Off** | Memicu `syncApiCatalogAndCustomers()` (`app.js:5486, 5882, 7309`) → **6 HTTP request + ~177 query SQL + >1,5 MB JSON** | **~30 ms** | **~1.800 – 3.500 ms** (pada `WriteOff`, tombol terkunci spinner sampai seluruh 6 API selesai!) |

---

### 1.B. Ukuran Payload JSON, Kompresi Gzip, & Kebocoran HTTP Caching

#### 1. Status Kompresi HTTP (`internal/httpx/router.go:70`):
- `r.Use(middleware.Compress(5))` dari `go-chi/chi/v5/middleware` **SUDAH terpasang** pada level 5 dan mencakup `application/json`, `text/html`, `text/css`, `text/javascript`, `application/javascript`, serta `text/csv`.
- **Namun**, kompresi gzip level 5 di atas CPU Heroku Basic tetap harus men-encode dan mengompresi payload raksasa *on-the-fly* (`json.NewEncoder(w).Encode(v)` di `internal/httpx/middleware.go:288`) setiap kali cache miss, sementara browser HP kasir harus men-dekompresi dan mem-parse JSON megabyte ke dalam objek reaktif Alpine.

#### 2. Audit Ukuran Riil Aset Statis (`wc -c` & `gzip -5`) & Bug Caching `embed.FS`:

| File Aset (`web/`) | Baris | Ukuran Raw | Ukuran Gzip-5 | Kebijakan `Cache-Control` & `ETag` (`internal/httpx/router.go:958-981`) | Masalah Kritis yang Ditemukan |
| :--- | ---: | ---: | ---: | :--- | :--- |
| `web/prototype.html` | 5.636 | **444.733 B (434,3 KB)** | 70.321 B (68,7 KB) | `no-store, max-age=0` · **TANPA ETag!** | **Diunduh penuh dari Virginia AS setiap refresh/buka tab**; Cloudflare dilarang cache oleh `no-store` (`router.go:961`). |
| `web/static/js/app.js` | 7.975 | **286.001 B (279,3 KB)** | 68.402 B (66,8 KB) | `public, max-age=600, stale-while-revalidate=86400` + `staticETag` | **Unminified**; `max-age` hanya **10 menit**; ETag cacat di `embed.FS` (lihat bawah). |
| `web/static/js/vendor/jsqr.js` | 10.101 | **256.885 B (250,9 KB)** | 58.227 B (56,9 KB) | `public, max-age=31536000, immutable` | **Unminified 251 KB** tanpa `?v=` hash (`prototype.html:29`); di-load di awal halaman padahal hanya dipakai sekali saat Owner upload foto QRIS statis! |
| `web/static/js/vendor/qrcode.js` | 2.297 | **56.694 B (55,4 KB)** | 12.078 B (11,8 KB) | `public, max-age=31536000, immutable` | **Unminified**; di-load di awal walau hanya untuk modal QRIS; tanpa `?v=` hash (`prototype.html:28`). |
| `web/static/js/vendor/alpine.min.js` | 21 | **55.969 B (54,7 KB)** | 20.034 B (19,6 KB) | `public, max-age=31536000, immutable` | Tanpa `?v=` hash di HTML (`prototype.html:31`); upgrade Alpine masa depan akan terjebak cache 1 tahun. |
| `web/static/css/app.css` | 1 | **50.961 B (49,8 KB)** | 10.126 B (9,9 KB) | `public, max-age=600, stale-while-revalidate=86400` | Render-blocking stylesheet (`?v=20261215c`, `prototype.html:27`). |
| `web/static/js/mockData.js` | 1.060 | **35.968 B (35,1 KB)** | 8.182 B (8,0 KB) | `public, max-age=600` | **Data dummy 32 SKU ikut diunduh di produksi (`?mode=api`)** tanpa `?v=` karena `import` statis di `app.js:1-10`! |
| `thermalPrinter.js` + `qrisEmvco.js` + `api.js` + `quickTypeParser.js` | 1.348 | **45.081 B (44,0 KB)** | **14.154 B (13,8 KB)** | `public, max-age=600` | 4 file ES module terpisah tanpa bundling & tanpa `<link rel="modulepreload">` (`thermalPrinter.js` punya `?v=20261215c` di `app.js:34`, sedangkan `quickTypeParser.js`, `qrisEmvco.js`, dan `api.js` di `app.js:11-21` **tidak punya `?v=`**!). |
| **TOTAL ASET AWAL** | **28.439** | **1.232.292 B (~1,20 MB)** | **261.524 B (255,4 KB)** | — | — |

- **Bug Validator `staticETag` pada `go:embed` (`internal/httpx/router.go:1060-1063` & `web/embed.go:7-8`):**
  ```go
  func staticETag(info fs.FileInfo) string {
      return fmt.Sprintf(`"%d-%d"`, info.ModTime().UnixNano(), info.Size())
  }
  ```
  Pada Go `embed.FS`, `info.ModTime()` **selalu mengembalikan `time.Time{}` (konstanta nol `-6795364578871345152` di setiap build)**. Artinya komponen pertama ETag mati fungsi: ETag aset statis murni bergantung pada panjang byte `info.Size()`. Jika ada hotfix `app.js` atau `api.js` yang panjang byte-nya kebetulan sama (mis. mengganti angka/string dengan panjang sama pada file tanpa `?v=`), browser & Cloudflare akan terus membalas `304 Not Modified` dengan file lama!

#### 3. Ledakan Payload JSON Tanpa Pagination & Tanpa Field Projection:
- **`GET /api/v1/products` (`internal/catalog/service.go:211-326`):**
  - Memuntahkan **seluruh 1.288+ SKU** (termasuk produk arsip `is_active = false`), seluruh `product_units`, dan **seluruh `product_batches` termasuk batch habis (`remaining_qty = 0`)** dalam satu array JSON.
  - Ukuran riil untuk 1.288 SKU (~900 byte/produk dengan satuan & batch): **~1,15 MB JSON mentah** (~180 KB gzip).
  - Karena setiap `StockIn` membuat kode batch unik baru `IN-YYYYMMDD-<6hex>` (`catalog/service.go:1060, 1711-1715`) dan `ListProductBatchesByTenant` (`internal/db/queries/catalog.sql:125-128`) **tidak menyaring `WHERE remaining_qty > 0`**, dalam 1 tahun ribuan batch mati akan membengkakkan endpoint ini menjadi **4–6 MB JSON**!
  - Lebih buruk: `ProductsETag` (`catalog/service.go:329-344`) memasukkan `StockSum` dan `MaxUpdatedAt`. Begitu kasir menjual **1 bungkus barang saja**, ETag seluruh katalog 1.288 barang langsung hangus (`200 OK`, bukan `304`), memaksa unduh ulang 1,15 MB penuh!
- **`GET /api/v1/orders` (`internal/orders/service.go:849-900` & `internal/db/queries/orders.sql:23-60`):**
  - **`SELECT * FROM orders WHERE tenant_id = $1 ORDER BY ordered_at DESC` — NOL `LIMIT`, NOL PAGINATION, NOL FILTER TANGGAL!**
  - Mengirimkan setiap nota beserta bersarang `items` dan `batch_allocations` sejak hari pertama toko berdiri (~1,4 KB/nota):
    - 1 bulan (3.000 nota): **~4,2 MB JSON** setiap kali ETag berubah.
    - 6 bulan (18.000 nota): **~25 MB JSON** → menembus batas timeout 30 detik router Heroku (`H12`) dan `WriteTimeout: 30 * time.Second` (`cmd/serambi-pos/main.go:116`), sekaligus melumpuhkan RAM browser HP kasir!

---

### 1.C. Audit Query Database, Pola N+1, Transaction Scope, Indexing, & `pgxpool`

#### 1. Lima Pola N+1 & Redundansi Query Paling Merusak di Backend Go:
1. **N+1 Ekstrem `ListShifts` = 152 Query Sekuensial (`internal/shifts/service.go:89-115, 434-456`):**
   - `ListShifts` mengambil `LIMIT 50` baris `cash_shifts`, lalu di dalam loop Go `for _, row := range rows` memanggil `buildShiftView()` yang menembakkan **3 query terpisah per shift**: `SumShiftCashSales`, `SumShiftQrisSales`, dan `ListCashMovementsByShift`.
   - Total = `1 (session auth) + 1 (shifts) + (50 × 3) = 152 query berurutan` hanya untuk memuat ringkasan laci kas!
   - Pola identik juga ada di `ExportShiftsCSV` (`internal/reports/service.go:326-331`) tanpa batas 50 baris (1 tahun / 365 shift = **1.097 query berurutan**), dan baris `328-330` menelan error SQL secara diam-diam (`cashIn, _ := ...`).
   - Catatan tambahan di `buildShiftView` (`internal/shifts/service.go:478-479`): `ProofDataURL` diisi langsung dari `m.ProofKey` mentah tanpa dikonversi melalui `mediaStore.PublicURL()`.
2. **Transaksi Checkout Gemuk `CreateOrder` / `ConfirmPendingOrder` = ~65–80 Query Sekuensial dalam 1 Lock Scope (`internal/orders/service.go:190-310, 1074-1358, 1471-1564`):**
   Untuk keranjang wajar toko bahan kue berisi **10 item**:
   - Pra-loop: `GetSessionPrincipalByHash` (1) + `BEGIN` (1) + `GetOrderByIdempotencyKey` (1) + `GetAppSettingsByTenantID` (1) + `GetCustomerByID`/`ListCustomersByTenant` (1) + **`ListCustomerPricesByTenant` (1 — mengambil harga khusus SELURUH pelanggan se-toko di setiap checkout, `orders/service.go:1097`!)**.
   - Loop 1 (`lockAndLoadProducts`, `orders/service.go:1127-1134`): `10 × LockProductByID` + `10 × ListProductUnitsByProduct` = **20 query satu-per-satu** (bukan `WHERE id = ANY($1::uuid[])`).
   - Loop 2 (`priceAndDeductItems`, `orders/service.go:1205-1355`): per item menjalankan `LockSellableBatchesFEFO`, `UpdateProductBatchRemaining`, `InsertStockMovement`, `UpdateProductStockAndCost` = **20–35 query satu-per-satu**.
   - Lock global toko: `LockOpenCashShiftByTenant` (`FOR UPDATE` pada satu-satunya shift aktif, `orders/service.go:1440`) + `AddCashShiftExpectedCash` + `NextTenantCounter` (`UPDATE` pada 1 baris `order_number` toko, `orders/service.go:255`). **Selama sisa transaksi berjalan ke Virginia AS, kasir ke-2 yang checkout bersamaan akan terblokir menunggu row lock ini!**
   - Loop 3 (`persistOrderItemsAndPayments`, `orders/service.go:1483-1532`): `10 × CreateOrderItem` + `N × CreateOrderItemBatch` + `CreateOrderPayment` = **11–21 query satu-per-satu**.
   - Pasca-insert: `buildOrderView` (`orders/service.go:302, 1536-1564`) **men-query ulang ke DB** `ListOrderItemsByOrder` + `ListOrderItemBatchesForOrder` padahal datanya baru saja dihitung di memori Go! Lalu `COMMIT` (1).
3. **Full-Table Dump `order_items` & `order_item_batches` Tanpa Filter di `ListOrders` (`internal/orders/service.go:864-889` & `internal/db/queries/orders.sql:49-60`):**
   - Sekalipun dipanggil dengan `?status=PENDING` (misal hanya ada 2 antrean aktif!), baris `864` dan `877` tetap mengeksekusi `SELECT * FROM order_items WHERE tenant_id = $1` dan `SELECT * FROM order_item_batches WHERE tenant_id = $1` — menyedot **ratusan ribu baris item lama yang sudah `PAID`/`VOIDED`** dari Postgres ke Go hanya untuk dibuang di `map` memori!
4. **Komputasi `ETag` Ganda yang Dibuang (`internal/httpx/router.go:422, 432` & `660, 670`):**
   - Router memanggil `deps.Catalog.ProductsETag(...)` dulu. Saat cache miss, router memanggil `deps.Catalog.ListProducts(...)` yang di akhir fungsinya (`catalog/service.go:321`) **memanggil `s.ProductsETag(...)` untuk kedua kalinya**, lalu router membuang nilai balik keduanya (`items, _, err := ...`)!
   - Padahal 1 panggilan `GetCatalogFingerprintByTenant` (`catalog.sql:6-16`) mengeksekusi scan `products` + **4 correlated subquery terpisah** (men-scan `product_units` 2 kali dan `product_batches` 2 kali!). Pola duplikasi ETag yang sama persis terjadi di `OrdersETag` (`orders/service.go:896`).
5. **7 Query Sekuensial `GetSummary` & Pemborosan `ExportSalesCSV` (`internal/reports/service.go:128-307`):**
   - `GetSummary` menjalankan 7 query agregasi secara berurutan (bukan `pgx.Batch`). Saat user mengekspor CSV penjualan barang (`ExportSalesCSV`, baris `286`), kode memanggil `GetSummary` penuh (7 query) padahal CSV hanya memakai 1 hasil (`SalesMatrix`).
   - Selain itu, pada `CATALOG_STRANGLE_MODE=shadow|enforce`, setiap `CreateProduct` dan `UpdateProduct` (`internal/catalog/service.go:1878`) menarik seluruh 1.288 baris `ListProductsByTenant` ke Go hanya untuk memeriksa duplikat nama!

#### 2. Audit Indeks Skema SQL (`migrations/00001_init_core.sql`):

| Tabel & Lokasi Skema | Indeks Saat Ini | Query Aktual yang Bermasalah | Dampak Forensik |
| :--- | :--- | :--- | :--- |
| `order_payments` (`00001:286-299`) | Hanya `(tenant_id, order_id, paid_at DESC)` | `SumShiftCashSales`, `SumShiftQrisSales`, `CountOrderPaymentsByCashShift` (`shifts.sql:75-105`) memfilter `(tenant_id, cash_shift_id)` | **MISSING INDEX KRITIS:** 100 query di dalam loop `ListShifts` melakukan scan penuh seluruh `order_payments` milik tenant! |
| `order_payments` (`00001:298`) | `(tenant_id, order_id, paid_at DESC)` (`order_id` di tengah!) | `ReportPaymentBreakdown` (`reports.sql:17-27`) memfilter `WHERE tenant_id = $1 AND status = 'CONFIRMED' AND paid_at >= $2 AND paid_at < $3` | **MISSING INDEX:** Kolom `order_id` menghalangi B-Tree range scan pada `paid_at`; butuh `(tenant_id, status, paid_at DESC)`. |
| `stock_movements` (`00001:142-156`) | Hanya `(tenant_id, product_id, created_at DESC)` | `ReportWriteOffLoss` & `ReportWriteOffs` (`reports.sql:29-59`) memfilter `(tenant_id, movement_type, created_at)` tanpa `product_id` | **MISSING INDEX:** Laporan rugi barang rusak men-scan seluruh mutasi `SALE_OUT` kasir sepanjang masa! Butuh *partial/composite index* `(tenant_id, movement_type, created_at DESC)`. |
| `product_batches` (`00001:126-140`) | `UNIQUE (tenant_id, product_id, batch_code)` & partial `idx_product_batches_fefo ... WHERE remaining_qty > 0` | `ListProductBatchesByTenant` (`catalog.sql:125-128`) **tidak memakai `WHERE remaining_qty > 0`** | Partial index FEFO **tidak terpakai** saat load katalog, memaksa sort di memori + membawa ribuan batch mati (`remaining_qty = 0`). |
| `products` (`00001:107-110`) | `(tenant_id, is_active, rack_location)` + **2 indeks GIN `pg_trgm` (`name`, `alias`)** | **TIDAK ADA 1 PUN query SQL `ILIKE`/`%` di `internal/db/queries/*.sql`!** `ListProductsByTenant` mengurutkan `(tenant_id, created_at DESC, name ASC)` | **2 GIN Trigram Index Mati (*Write Amplification*):** Memperlambat penulisan/update tabel `products` dan memakan RAM cache `essential-0` dengan manfaat baca **0%**! |

#### 3. Audit Konfigurasi `pgxpool` (`internal/db/pool.go:12-33`):
- `cfg.MaxConns = 10`, `cfg.MinConns = 2`, `cfg.MaxConnLifetime = 30 * time.Minute`.
- **Pool Contention pada Burst Frontend:** `syncApiCatalogAndCustomers()` menembakkan **6 request paralel** dari 1 browser (`app.js:3196`). Cukup **2 perangkat** (Owner + 1 Kasir) melakukan refresh atau selesai checkout bersamaan = **12 request serentak > `MaxConns = 10`**. Request ke-11 dan ke-12 tertahan mengantre di `puddle` pool sementara `GET /api/v1/shifts` memonopoli koneksi selama 152 RTT!
- Tidak ada `ConnectTimeout` eksplisit, tidak ada `statement_timeout` per-koneksi untuk mencegah query gantung menghabiskan kuota 20 koneksi `essential-0`, dan **nol penggunaan `pgx.Batch`** di seluruh repositori.

---

### 1.D. Waterfall Bootstrap, Polling, & Over-Fetching Frontend (`web/static/js/app.js`)

#### 1. Empat Tahap *Sequential Waterfall* Saat Halaman Pertama Dibuka (`app.js:3142-3209`):

```mermaid
sequenceDiagram
    participant B as Browser (Indonesia)
    participant H as Heroku US (serambi-pos)
    Note over B,H: Tahap 0 — HTML & Unbundled ES Modules (x-cloak = Layar Putih!)
    B->>H: 1. GET /?mode=api (prototype.html · 444 KB · no-store, tanpa ETag)
    H-->>B: 200 OK (~400-700 ms)
    B->>H: 2a. GET app.css (51 KB) + app.js (286 KB) + jsqr.js (257 KB) + qrcode.js (57 KB) + alpine.min.js (56 KB)
    H-->>B: 200/304
    Note over B,H: Baru setelah app.js terunduh, browser menemukan 5 child ES imports!
    B->>H: 2b. GET mockData.js (36 KB!) + api.js + qrisEmvco.js + quickTypeParser.js + thermalPrinter.js
    H-->>B: 200/304 -> Alpine mulai eksekusi init() ("Memuat sesi...")
    Note over B,H: Tahap 1, 2, 3 — 3 API Auth/Staff Sekuensial!
    B->>H: 3. GET /api/v1/auth/providers (await sekuensial #1 · app.js:3143)
    H-->>B: 200 OK (~300 ms)
    B->>H: 4. GET /api/v1/auth/me (await sekuensial #2 · app.js:3159)
    H-->>B: 200 OK (~300 ms)
    B->>H: 5. GET /api/v1/staff (await sekuensial #3 jika OWNER · app.js:3187 — memblokir katalog!)
    H-->>B: 200 OK (~300 ms)
    Note over B,H: Tahap 4 — Ledakan 6 Endpoint Berat Sekaligus (~177 Query SQL!)
    par Promise.all (app.js:3196-3209)
        B->>H: 6a. GET /api/v1/products (6 query · ~1,15 MB JSON)
        B->>H: 6b. GET /api/v1/customers (3 query)
        B->>H: 6c. GET /api/v1/orders (6 query OWNER/MANAGER · 5 query STAFF · seluruh histori nota & item!)
        B->>H: 6d. GET /api/v1/shifts (152 query berurutan!)
        B->>H: 6e. GET /api/v1/settings (2 query)
        B->>H: 6f. GET /api/v1/reports/summary (8 query · walau tab Laporan tidak dibuka!)
    end
```

#### 2. Badai *Full Reload* Pasca-Aksi & Polling 15 Detik yang Salah Sasaran:
- **Setiap selesai 1 transaksi kasir (`submitCheckout`, `app.js:5486`), 1 pembatalan nota (`submitVoid`, `app.js:5882`), atau 1 penarikan batch rusak (`submitWriteOff`, `app.js:7309`)**, kode memanggil `this.syncApiCatalogAndCustomers()` — padahal respons `POST /api/v1/orders` sudah mengembalikan objek `order` baru (`upsertOrderRecord(order)` di baris `5481` sudah dilakukan!) dan stok lokal dapat dikurangi langsung di klien.
- Karena 1 transaksi baru pasti mengubah `StockSum` produk dan `OrderCount` nota, panggilan `syncApiCatalogAndCustomers()` tersebut **dijamin 100% gagal `304` (selalu `200 OK`)** pada `/products` dan `/orders`, sehingga setiap nota lunas diikuti unduhan ulang seluruh 1.288 barang + seluruh histori transaksi + 152 query shift + 8 query laporan!
- Pada `submitWriteOff` (`app.js:7309`), panggilan `await this.syncApiCatalogAndCustomers()` berada **di dalam `withSubmitLock`**, membekukan dialog & tombol simpan selama 2–4 detik di produksi.
- **Polling 15 Detik Tanpa Filter (`startOrdersPolling`, `app.js:3340-3357`):** Dokumen arsitektur (`docs/ARCHITECTURE.md:71, 214`) merancang *"Polling 5 detik + ETag/304"* khusus untuk **antrean (`PENDING`)**. Implementasi aktual di `app.js:3350` menggunakan interval **15 detik** dan memanggil `apiClient.listOrders({ etag: this._ordersEtag })` **tanpa `status: 'PENDING'`**, sehingga menarik ulang seluruh histori transaksi seumur hidup toko setiap ada perubahan 1 nota apa pun!

---

### 1.E. Bottleneck Re-Render Alpine.js & Beban DOM Browser (`prototype.html` + `app.js`)

1. **Skala Monolit DOM & Reactive `Proxy`:**
   - `web/prototype.html` berukuran **5.636 baris** dengan **79 loop `x-for`**, **302 `<template x-if>`**, **116 direktif `x-show`**, dan **29 elemen `<dialog>`**.
   - Saat `this.products = prodRes.products` (`app.js:3226`) dijalankan pada 1.288 SKU (beserta ribuan objek `units` dan `batches` di dalamnya), Alpine.js membungkus puluhan ribu objek nested ke dalam JavaScript `Proxy` reaktif. Setiap penggantian referensi array pasca-checkout memicu pembungkusan `Proxy` ulang secara masif.
2. **Bom CPU #1: `get ownerDashboard()` Tanpa Memoization Dipanggil 71 Kali (`app.js:4174-4283`):**
   - **Alpine.js 3 TIDAK meng-cache JavaScript `get` getter** (berbeda dari `computed` Vue). Setiap ekspresi `ownerDashboard.xxx` di template HTML menjalankan ulang seluruh isi fungsi `get ownerDashboard()` dari nol!
   - Di `prototype.html`, `ownerDashboard` direferensikan **71 kali** pada 67 baris unik (**19×** di tab `beranda` `L576-L898`, **45×** di tab `laporan` `L1820-L2389`, serta **7×** di dalam `<dialog x-ref="reportDialog">` `L5160-L5219`).
   - Sekalipun `DATA_SOURCE === 'api'` dan `apiReportSummary` dari server sudah tersedia, `get ownerDashboard()` **tetap menghitung ulang seluruh agregasi di sisi klien terlebih dahulu** sebelum menimpanya dengan `apiPatch` di baris `4281-4282`:
     - Memfilter `this.orders` 6 kali + mem-parse `new Date(o.ordered_at)` ribuan kali;
     - Menjalankan `computeFinancialSummary(...)` atas seluruh order & 50 shift;
     - Menjalankan **`buildProductSalesReport(this.products, this.orders, ...)` (`app.js:1050-1108, 4203`)** yang meng-iterasi seluruh nota periode lalu memanggil `products.map((p) => ({ ...p, ... }))` (`app.js:1085-1107`) — **mengkloning 1.288 objek `Proxy` produk beserta kalkulasi modal batch**;
     - Mengkloning & mengurutkan `fastList`, `slowList`, `lowStockList`, dan `expiringList` atas 1.288 produk!
   - **Dampak di Tab Laporan / Beranda:** Dalam **1 kali *reactive tick*** di tab Laporan (~45 evaluasi × 1.288 produk), browser mengeksekusi **~57.960 kloning objek `Proxy`** dan ratusan ribu *Proxy `get` trap* di *main thread*! Di lokal dengan 32 SKU `mockData.js` hanya `45 × 32 = 1.440` objek (~2 ms); di produksi dengan 1.288 SKU + ratusan nota = **ratusan milidetik *main-thread freeze* setiap klik/ketik**!
3. **Bom CPU #2: `get searchResults()` Dieksekusi 10 Kali per Ketikan Kasir + `<dialog x-ref="txDialog">` Tertutup yang Ikut Merender (`prototype.html:2925-2977` & `3444-3543`):**
   - Dialog kasir mobile `<dialog x-ref="txDialog">` (`prototype.html:3425`) **selalu terpasang di DOM** (bukan di balik `x-if="txDialogOpen"`), dan di dalamnya terdapat `<template x-if="txStep === 1">` (`baris 3444`) yang **selalu bernilai `true`** secara default bahkan saat kasir bekerja di layar Desktop!
   - Selain itu, baik tampilan Desktop (`baris 2930` & `2955`) maupun dialog Mobile (`baris 3496` & `3521`) menggunakan **`x-show`** (bukan `x-if`) untuk memilih mode `list` vs `grid`.
   - Akibatnya, setiap kali kasir mengetik 1 kata di kotak pencarian (debounce 150 ms):
     1. `get searchResults()` (`app.js:3830`, memanggil `matchCatalog` atas 1.288 produk) dievaluasi **10 kali beruntun** (`10 × 1.288 = 12.880` skoring produk melewati Alpine `Proxy`);
     2. Alpine memutasi **4 daftar DOM `x-for` sekaligus** (List Desktop + Grid Desktop tersembunyi + List Mobile di dalam dialog tertutup + Grid Mobile di dalam dialog tertutup)!
4. **Duplikasi Render DOM `x-show` di Katalog Barang (`prototype.html:1591` vs `1761`):**
   - Tab `barang` me-render `<template x-for="(p, pIdx) in visibleProducts">` **dua kali sekaligus** di DOM: satu untuk tabel `list` (`baris 1602`) dan satu untuk kartu foto `grid` (`baris 1762`) karena keduanya hanya disembunyikan dengan `x-show`, menggandakan jumlah node DOM, watcher Alpine, dan evaluasi fungsi berat seperti `productNearestExpiryDays(p)` (**17 referensi statis**: 12 di tabel `list` `prototype.html:1630-1684` + 5 di kartu `grid` `prototype.html:1778-1782`!).

---

### 1.F. Skrip Pihak Ketiga & Render-Blocking Assets (`web/prototype.html:8-32`)

1. **Smoking Gun Eksklusif Produksi — Microsoft Clarity (`web/prototype.html:18-26`):**
   ```html
   <script type="text/javascript">
     if (location.hostname !== 'localhost' && location.hostname !== '127.0.0.1') {
       (function (c, l, a, r, i, t, y) {
         ...
         t.src = 'https://www.clarity.ms/tag/' + i;
       })(window, document, 'clarity', 'script', 'ztd0shw1or');
     }
   </script>
   ```
   - Skrip rekaman sesi Microsoft Clarity (`ztd0shw1or`) **sengaja dimatikan di `localhost` / `127.0.0.1` dan hanya menyala di domain produksi (`orenberkah.my.id`)**.
   - Cara kerja Clarity adalah memasang `MutationObserver` pada seluruh pohon DOM untuk merekam perubahan node dan mengirim batch payload ke `clarity.ms`. Pada aplikasi POS dengan 1 dokumen 5.636 baris, 29 `<dialog>` aktif di DOM, dan 4 pohon `x-for` yang berubah serentak setiap kasir mengetik pencarian barang, `MutationObserver` Clarity men-serialisasi ribuan node per interaksi tepat di *main thread* perangkat kasir!
2. **Audit Aset Eksternal vs Self-Hosted & Dampaknya pada FCP / TTI di Koneksi Indonesia:**
   - **Hal yang sudah baik:** Tidak memakai Tailwind CDN runtime (sudah dikompilasi ke `static/css/app.css` 51 KB), tidak memuat Google Fonts eksternal (`web/src/input.css:85` memakai `system-ui`), dan vendor JS di-host sendiri.
   - **Penghambat FCP & TTI nyata:**
     1. Seluruh `<div x-data="serambiPos()" x-cloak>` (`prototype.html:34`) disembunyikan total sampai: (a) HTML 444 KB selesai diunduh tanpa cache dari AS, (b) `app.css` (51 KB), `qrcode.js` (57 KB), `jsqr.js` (**257 KB**), `app.js` (**286 KB**), dan `alpine.min.js` (56 KB) selesai diunduh, **serta** (c) gelombang ke-2 *unbundled ES modules* (`mockData.js` 36 KB + 4 modul lain) selesai diunduh berantai!
     2. Memuat `jsqr.js` (257 KB) dan `qrcode.js` (57 KB) secara *eager* menambah >313 KB parsing JS di awal pada HP Android kasir, padahal `jsQR` praktis tidak pernah dipakai dalam operasional kasir harian.

---

## Bagian 2 — Peta Tech Debt Paling Berbahaya (Bom Waktu Arsitektur)

Jika 5 fitur besar berikutnya (**Faktur Kulakan Supplier**, **Nota Gambar WA**, **Pemisahan Admin vs Kasir**, **3 Role Sejati**, dan **Multi-Cabang**) langsung ditumpuk di atas kode saat ini, berikut adalah **6 bom waktu arsitektur** diurutkan dari yang paling destruktif:

### Peringkat 1 (KRITIS) — Ketidaksiapan Skema `tenant_id`-Only & Lock Tunggal terhadap Multi-Cabang / Multi-Laci
- **0 dari 20 tabel** di `migrations/00001_init_core.sql`–`00004_product_check_flags.sql` memiliki kolom `branch_id` atau `location_id`.
- **Stok & Rak Skalar Tunggal:** `products.current_stock` dan `products.rack_location` (`00001_init_core.sql:95, 98`) adalah 1 angka per produk per tenant. Mustahil memisahkan stok `Cabang A` vs `Cabang B` (maupun `TOKO UTAMA` vs `GUDANG 1` di `docs/ROADMAP.md:48`) tanpa tabel saldo stok per lokasi (`product_location_stocks`) dan kolom lokasi pada `product_batches` serta `stock_movements`.
- **Hard-Lock 1 Laci Kasir per Tenant (`internal/shifts/service.go:136` & `internal/orders/service.go:1440`):**
  - `OpenShift` menolak pembukaan shift baru jika sudah ada 1 shift `OPEN` pada `tenant_id` (`LockOpenCashShiftByTenant` → `ErrShiftAlreadyOpen`).
  - `CreateOrder` mengikat semua transaksi tunai ke `SELECT * FROM cash_shifts WHERE tenant_id = $1 AND status = 'OPEN' LIMIT 1 FOR UPDATE`.
  - **Dampak:** Jangankan Multi-Cabang — **2 meja kasir di 1 toko yang sama pun tidak bisa membuka laci kasir masing-masing secara bersamaan!**
- **Singleton `app_settings` (`00001_init_core.sql:63-84`):** Primary key adalah `tenant_id` (hanya 1 alamat struk, 1 nomor telepon, 1 QRIS statis/NMID, 1 IP Wi-Fi toko, dan 1 titik koordinat GPS untuk seluruh cabang).

### Peringkat 2 (KRITIS) — Monolit Frontend 13.611 Baris & Duplikasi Mesin Bisnis (UI-Business Tight Coupling)
- `web/prototype.html` (**5.636 baris**) + `web/static/js/app.js` (**7.975 baris**, >110 properti state global dalam satu objek `serambiPos()`, 33 fungsi dengan *Cyclomatic Complexity* > 10 sesuai `docs/ROADMAP.md:65`).
- **Dual Business Engine Drift:** Logika konversi harga, alokasi batch FEFO, kalkulasi shift, dan matriks laporan ditulis dua kali (di Go dan di `app.js` untuk mode demo) dan **sudah mengalami divergensi berbahaya**:
  - Contoh nyata bukti kode: di UI kasir terdapat fitur pilih batch manual (`selectCartBatch` mengisi `item.selected_batch_code` di `app.js:4938-4944`), input diskon, dan backend `orders/service.go:45-46, 61` sudah menerima `selected_batch_code`, `manual_price_override`, serta `discount_total` — **tetapi `buildApiOrderPayload()` di `app.js:3376-3394` lupa mengirimkan ketiga field tersebut ke API!** Fitur berjalan di mode demo lokal, namun diam-diam diabaikan di produksi!
- **Penghambat Pemisahan Admin vs Kasir:** Selama layar Kasir, Laporan Keuangan Owner, Manajemen Staf, Pelanggan B2B, Tutorial, dan 29 modal hidup dalam 1 file `prototype.html` (444 KB) dan 1 state `serambiPos()`, kasir di HP murah tetap mengunduh seluruh UI/JS Admin, dan setiap perubahan fitur Admin berisiko tinggi merusak alur checkout Kasir.

### Peringkat 3 (TINGGI) — Bom Waktu Media Storage Ephemeral & Bug Presigned URL 15 Menit (Menghantam Nota Gambar WA & Struk Kulakan)
1. **Kehilangan File Harian di Heroku + Drift Variabel Config (`R2_*` vs `S3_*`):**
   - `.env.example:9-12` dan `docs/INFRASTRUCTURE.md:44-47` mendokumentasikan `R2_BUCKET`, `R2_ENDPOINT`, `R2_ACCESS_KEY_ID`, `R2_SECRET_ACCESS_KEY`.
   - Tetapi `internal/config/config.go:50-54` justru membaca **`S3_ENDPOINT`, `S3_BUCKET`, `S3_REGION`, `S3_ACCESS_KEY_ID`, `S3_SECRET_ACCESS_KEY`** (dan `cmd/serambi-pos/main.go:78` mengabaikan `cfg.StorageDriver`)!
   - Saat ini di Heroku variabel tersebut kosong sehingga aplikasi menulis foto barang, foto struk HPP (`receipt_key`), dan foto bukti kas keluar (`proof_key`) ke folder lokal `storage/public` yang **terhapus permanen setiap kali dyno Heroku restart/redeploy (~24 jam sekali)**!
2. **Bug Fatal Presigned URL 15 Menit Saat S3/R2 Dinyalakan (`internal/storage/s3.go:18, 109-125` + `web/static/js/api.js:231-242`):**
   - `S3Store.PublicURL(key)` menghasilkan presigned URL dengan masa berlaku **`defaultPresignTTL = 15 * time.Minute`** (`s3.go:18`).
   - Saat upload gambar, `apiClient.uploadDataUrlMedia()` (`api.js:241`) mengembalikan **`uploaded?.url` (URL presigned 15 menit tersebut, BUKAN `uploaded?.key`!)**, lalu `app.js:6496-6505, 6637-6645, 7533-7539` menyimpannya langsung ke kolom database `products.photo_key` dan `cash_movements.proof_key`!
   - Ketika `ListProducts` membaca kembali URL tersebut, `s3.go:114` melihat prefix `https://` dan mengembalikannya apa adanya tanpa men-sign ulang → **15 menit setelah diunggah, seluruh foto produk dan bukti kas keluar di database mati permanen (`403 AccessDenied`)!**
   - Bahkan jika yang disimpan adalah `key`, men-generate 1.288 URL presigned 15 menit di dalam respons `GET /api/v1/products` yang di-cache menggunakan `ETag` (`304 Not Modified`) akan membuat gambar di browser mati setelah 15 menit selama katalog tidak berubah. Ini juga akan menggagalkan fitur **Nota Gambar WA** bila mengandalkan link media sementara.

### Peringkat 4 (TINGGI) — Celah Keamanan RBAC 3-Role, Kebocoran *Blind Count*, & Geofencing Rusak di Balik Cloudflare
1. **3-Role Semu (`OWNER`, `MANAGER`, `STAFF`):**
   - Di frontend `app.js:3177`, role direduksi menjadi biner: `this.role = user.role === 'STAFF' ? 'STAFF' : 'OWNER'`. Seluruh template `prototype.html` hanya mengenal `OWNER` vs `STAFF`.
   - Di backend `internal/httpx/router.go:310, 362`, `MANAGER` diizinkan mengakses `PATCH /api/v1/settings` (mengubah QRIS toko & limit kasir!) dan `POST/PATCH /api/v1/staff` (membuat/menonaktifkan akun `MANAGER` lain!), sementara endpoint `DELETE /shifts/{id}` dan `PATCH /shifts/{id}/opening-cash` menolak `MANAGER` (`RequireRole("OWNER")`) meskipun tombolnya muncul di UI karena `this.role === 'OWNER'`.
2. **Endpoint `POST /api/v1/products/{id}/quick-edit` Terbuka bagi `STAFF` Tanpa Guard Memadai (`internal/httpx/router.go:535-567`):**
   - Tidak dipasang `StaffAccessMiddleware` maupun `RequireRole`. Selama mengirim `mode: "stock_price"`, akun `STAFF` dapat memanggil API ini secara langsung untuk **mengubah stok fisik angka berapa pun**, **mengubah harga jual eceran (`retail_price`)**, dan **mengarsipkan produk (`is_active: false`)** di seluruh katalog toko!
3. **Kebocoran *Blind Cash Shift* di Payload JSON API (`internal/shifts/service.go:496-525`):**
   - Backend menyembunyikan `expected_cash` dan `variance` (`nil`) untuk `STAFF`, **tetapi tetap mengirimkan `opening_cash`, `cash_in_sales`, dan `cash_out_total` secara telanjang di JSON `GET /api/v1/shifts`!** Kasir cukup menghitung `opening_cash + cash_in_sales - cash_out_total` untuk mengetahui angka setoran yang seharusnya dirahasiakan, dan flag `app_settings.feature_blind_cash_shift` bahkan tidak dibaca oleh `shifts/service.go`.
4. **Penegakan Shift Kasir Dikontrol Request Body Client (`internal/orders/service.go:60, 250, 1456-1458`):**
   - `CreateOrder` memeriksa `in.RequireOpenShift` dari JSON yang dikirim browser; request API langsung dari `STAFF` dengan `"require_open_shift": false` melewati kewajiban buka laci kas.
5. **Bug `ExtractClientIP` di Belakang Proxy Cloudflare (`internal/httpx/middleware.go:175-185` + `internal/httpx/router.go:68`):**
   - `r.Use(middleware.RealIP)` terpasang di router (`router.go:68`), tetapi handler autentikasi/geofencing juga memanggil `ExtractClientIP` yang mengambil IP **paling kanan** dari `X-Forwarded-For`. Karena trafik `orenberkah.my.id` melewati Cloudflare (`Proxied`) sebelum menyentuh Heroku Router, Heroku menambahkan **IP Edge Cloudflare** di posisi paling kanan!
   - Akibatnya: (a) `LoginRateLimiter` mengelompokkan user berdasarkan IP Cloudflare; (b) begitu `FEATURE_GEOFENCING=true` dengan mode `WIFI_ONLY` diaktifkan, semua kasir di Wi-Fi toko akan **terkunci `403 staff_wifi_denied`** karena IP yang terbaca adalah IP Cloudflare; (c) mode `GPS_RADIUS` (`middleware.go:221-222`) membaca header `X-Client-Lat`/`X-Client-Lng` yang **tidak pernah dikirim oleh `api.js`** (100% kasir terkunci `403`) sekaligus mudah dipalsukan lewat `curl`.
6. **Hardcoded Email R&D, Register Tanpa Rate-Limit, & Trial `READ_ONLY` Tidak Ditegakkan:**
   - `internal/auth/service.go:39-45` menanam 4 email Gmail pribadi (`rndOwnerEmails`) di binary produksi yang otomatis mengambil alih role `OWNER` pada tenant `"Toko Oren Berkah"` (`AttachUserToTenantAsOwner`).
   - `POST /api/v1/auth/register` (`router.go:195`) tidak dilindungi rate limiter, padahal setiap request menjalankan Argon2id **19 MB RAM** (`internal/auth/password.go:15`) tanpa semaphore konkurensi (30 request paralel = **570 MB RAM** → crash OOM `R14/R15` pada dyno 512 MB!).
   - `ResolveSubscriptionStatus` (`internal/auth/subscription.go:9-40`) menghitung status `READ_ONLY` / `SUSPENDED`, namun **tidak ada satu pun middleware di `internal/httpx/` yang menolak mutasi `POST`/`PATCH`/`DELETE` ketika status langganan `READ_ONLY` atau `SUSPENDED`!**

### Peringkat 5 (TINGGI) — "God Services", Kopling Tabel Lintas Domain, & Inkonsistensi Kalkulasi HPP / Faktur Kulakan
- **Batas Domain Bocor (`internal/catalog/service.go` 1.958 baris & `internal/orders/service.go` 1.701 baris):**
  - `orders.Service` tidak memanggil kontrak `catalog` atau `shifts`, melainkan langsung mengunci dan memutasi tabel `products`, `product_batches`, `stock_movements`, `customers`, `customer_prices`, dan `cash_shifts` lewat `sqlc.Queries` bersama. Aturan bisnis mutasi stok tersebar ganda di `catalog` dan `orders`.
- **Ketidakpresisian Tipe Uang/HPP & Ketidaksiapan Faktur Kulakan Supplier:**
  - Seluruh nilai `NUMERIC(12,3)` dan `NUMERIC(14,4)` dari Postgres dikonversi ke `float64` biner IEEE-754 melalui `db.FloatFromNumeric` (`internal/db/num.go:24-42`).
  - Pada checkout (`orders/service.go:1234, 1341`), `unitHPP` dibulatkan dulu ke `int64` Rupiah per satuan (`math.Round(baseCost * conv)`), baru dikalikan `qty` (`math.Round(qty * float64(unitHPP))`) — menimbulkan drift HPP kumulatif pada penjualan partai besar/pecahan.
  - `DiscountTotal` (`orders/service.go:240-242`) memotong `orders.grand_total` di level header tanpa mendistribusikannya ke `order_items.line_total`, sehingga total omzet di `ReportSalesMatrix` (`SUM(oi.line_total)`, `reports.sql:67`) **lebih besar dan tidak pernah cocok** dengan `ReportOrderTotals` (`SUM(o.grand_total)`, `reports.sql:3`) setiap kali ada diskon nota!
  - Kolom `product_batches.custom_sell_price` (`00001_init_core.sql:135`) disimpan saat `StockIn`, tetapi **diabaikan sama sekali** oleh mesin harga server `resolveServerUnitPrice` (`orders/service.go:1360-1388`).
  - `StockIn` saat ini (`catalog/service.go:968-1152`) hanya memproses **1 SKU per transaksi HTTP**, langsung **menimpa `products.cost_price` lama dengan harga beli terbaru** (merusak valuasi stok lama non-batch), dan jika `SellPrice > 0` diisi, baris `1092-1112` **menimpa paksa `retail_price` seluruh satuan secara proporsional lurus (`SellPrice * uConv`)**, menghancurkan struktur margin bertingkat eceran (`1/4 KG`) vs grosir (`SAK`)! Membangun **Faktur Kulakan Supplier** (multi-item, nomor faktur supplier, jatuh tempo hutang dagang/AP, diskon faktur, ongkir/PPN, retur beli per faktur) di atas `StockIn` saat ini akan merusak HPP dan harga jual toko.

### Peringkat 6 (MENENGAH-TINGGI) — Kebutaan Observability (Zero Request/SQL Latency & 500-Error Logging)
- `log/slog` JSON diinisialisasi di `cmd/serambi-pos/main.go:28-29`, tetapi **`internal/httpx/router.go` dan `middleware.go` sama sekali tidak memiliki HTTP access/duration logger maupun error logger!**
- Pada seluruh **16 titik** `http.StatusInternalServerError` di `router.go` (`baris 120, 170, 244, 275, 304, 323, 367, 424, 434, 593, 608, 662, 672, 801, 911, 943`), objek `err` asli dari PostgreSQL/service **dibuang diam-diam** dan hanya mengembalikan pesan generik ke browser tanpa satu baris pun tercatat di `heroku logs`!

---

## Bagian 3 — Rencana Penyembuhan Terukur & Pengelompokan Akhir untuk Roadmap

### Estimasi Dampak Terukur Setiap Intervensi

| Intervensi Teknis | Metrik Sebelum (`37ed800`) | Metrik Sesudah | Penghematan Nyata di Prod |
| :--- | :--- | :--- | :--- |
| **1. Eliminasi N+1 `ListShifts` (1 SQL `LEFT JOIN` agregat + indeks `order_payments(tenant_id, cash_shift_id)`)** | **152 query SQL** (~950–1.450 ms) | **2 query SQL** (~285 ms termasuk RTT, atau <15 ms waktu DB) | **-98,7% query SQL · ~700–1.100 ms lebih cepat** |
| **2. Hentikan `syncApiCatalogAndCustomers()` pasca-checkout/void/write-off (patch state lokal dari respons mutasi)** | **6 HTTP call + ~177 query SQL + >1,5 MB JSON** setiap selesai 1 nota | **0 HTTP call tambahan** (mutasi `products` & `orders` lokal dari respons `201/200`) | **Memangkas 100% badai jaringan & freeze UI pasca-bayar (hemat 2–3,5 detik)** |
| **3. Paginasi & proyeksi `GET /api/v1/orders` (`LIMIT 50` + filter `order_items` `WHERE order_id = ANY($1)`) + polling khusus `status=PENDING,WAITING_APPROVAL`** | Scan 100% `orders` + 100% `order_items` sepanjang sejarah (4–25 MB JSON) | Maks 50 header nota terbaru (~30 KB JSON); polling antrean <2 KB (`304`) | **-99% ukuran payload transaksi & mencegah bom timeout `H12`** |
| **4. Gabung Bootstrap `/api/v1/bootstrap` + `ETag` pada `prototype.html` (`Cache-Control: no-cache`) + bundle/lazy-load `jsqr.js` & `mockData.js`** | 4 tahap waterfall HTTP (9 request, ~1,20 MB raw, ~180 query SQL) | 1 revalidasi HTML (`304`) + 1 bundle JS (~95 KB gzip) + **1 call `/api/v1/bootstrap`** | **Waktu buka awal turun dari ~2,5–4,5 dtk menjadi ~0,5–0,9 dtk** |
| **5. Batching SQL Checkout (`WHERE id = ANY($1)` + multi-row `UNNEST` insert / `pgx.Batch` + buang re-query `buildOrderView`)** | **~65–80 query SQL berurutan** dalam 1 transaksi terkunci (nota 10 item) | **~8–10 round-trip SQL** dalam transaksi singkat | **Durasi lock DB turun ~85% · checkout ~400–700 ms lebih cepat** |
| **6. Memoization state turunan Alpine (`ownerDashboard`, `searchResults`) + tutup render `txDialog` di Desktop + ganti `x-show` List/Grid ke `x-if` + matikan/sampling Clarity di Kasir** | 71× evaluasi `ownerDashboard` (~58.000 kloning Proxy) & 10× `searchResults` + Clarity observer | **1× kalkulasi ter-cache** saat sumber data berubah + **-50% node DOM aktif** | **Ketikan kasir & pindah tab kembali instan (<16 ms / 60 fps) di HP murah** |
| **7. Migrasi Runtime & DB ke Region Asia Tenggara (mis. Singapura `ap-southeast-1` — Fly.io SIN / Railway SIN / VPS SG/ID / Cloud Run SG)** | Base RTT **~250–340 ms** per request ke Virginia AS | Base RTT **~15–45 ms** per request dari Indonesia | **Memangkas ~230–280 ms latensi mati di setiap klik API** |

---

### Pengelompokan Tegas untuk Peta Jalan (Roadmap)

#### (A) BLIND SPOT TERBESAR (Akar Masalah Tersembunyi yang Selama Ini Luput Disadari)
1. **Ilusi 32 SKU Lokal vs 1.288 SKU Produksi + Microsoft Clarity Eksklusif Produksi (`prototype.html:19`, `mockData.js`):** Pengujian lokal selalu terasa mulus karena hanya memutar 32 SKU tanpa Clarity `MutationObserver` dan dengan RTT `0,15 ms`. Di `orenberkah.my.id`, kombinasi **1.288 SKU `Proxy` × 71 panggilan getter `ownerDashboard` tak ter-cache × Clarity DOM observer × `<dialog x-ref="txDialog">` tertutup yang tetap merender `searchResults`** mencekik *main thread* browser kasir.
2. **152 Query Sekuensial Tanpa Indeks di `GET /api/v1/shifts` (`internal/shifts/service.go:102-104`) & Scan Penuh `order_items` Seumur Hidup di `GET /api/v1/orders` (`internal/orders/service.go:864-889`):** Keduanya tidak terlihat di log karena **tidak ada middleware logging durasi request maupun log error 500** di `internal/httpx/`.
3. **Badai Re-Sync 6 Endpoint Penuh Setiap Selesai 1 Transaksi (`app.js:5486, 5882, 7309`):** Alih-alih memperbarui 1 nota dan stok item yang terjual di memori, aplikasi mengunduh ulang seluruh isi database toko dari Virginia AS setiap kali kasir menekan bayar.
4. **Bom Waktu Kehilangan Media & Presigned URL 15 Menit (`config.go:50` vs `.env.example:9`, `s3.go:18`, `api.js:241`) + `ExtractClientIP` Membaca IP Cloudflare (`middleware.go:176`):** Dua jebakan produksi yang akan langsung merusak foto struk/nota WA dan mengunci seluruh kasir begitu fitur S3/R2 atau Geofencing Wi-Fi dinyalakan.
5. **Divergensi Payload Demo vs API (`app.js:3376-3394`):** `selected_batch_code`, `manual_price_override`, dan `discount_total` bekerja di simulasi lokal tetapi tidak pernah dikirim oleh `buildApiOrderPayload()` ke server Go.

#### (B) QUICK WINS (Dampak Instan Memangkas Lag `orenberkah.my.id` dalam 1–3 Hari Kerja, Risiko Rendah)
1. **Tambah 3 Indeks SQL yang Hilang + Hapus 2 GIN Trigram Mati:** Tambahkan indeks `(tenant_id, cash_shift_id)` dan `(tenant_id, status, paid_at DESC)` pada `order_payments`, serta `(tenant_id, movement_type, created_at DESC)` pada `stock_movements`; drop `idx_products_name_trgm` & `idx_products_alias_trgm` jika pencarian tetap di klien.
2. **Tulis Ulang `ListShifts` Menjadi 2 Query Bulk & Hapus Panggilan `ProductsETag`/`OrdersETag` Ganda:** Ganti loop 50×3 query di `shifts/service.go` dengan 1 query agregat `GROUP BY cash_shift_id` + 1 query `cash_movements WHERE shift_id = ANY($1)`, serta teruskan ETag yang sudah dihitung di router tanpa menghitung ulang di `ListProducts`/`ListOrders`.
3. **Hapus `syncApiCatalogAndCustomers()` dari `submitCheckout`, `submitVoid`, dan `submitWriteOff`:** Kurangi/kembalikan stok SKU terkait langsung di array `this.products` lokal dari item transaksi dan cukup perbarui `shift` aktif secara ringan.
4. **Batasi `ListOrders` (`LIMIT 100` + ambil `order_items` hanya untuk `order_id = ANY($1)`) & Ubah Polling 15 Detik Hanya Meminta `?status=PENDING` (atau `WAITING_APPROVAL`):** Hentikan penarikan seluruh `order_items` historis dan saring `remaining_qty > 0` pada `ListProductBatchesByTenant` untuk katalog kasir.
5. **Pasang `ETag` Berbasis SHA-256 Konten Sekali Hitung saat Startup untuk `embed.FS` (termasuk `/` `prototype.html` dengan `Cache-Control: no-cache`):** Mengizinkan browser membalas `304 Not Modified` (~0 KB) pada dokumen HTML 444 KB setiap refresh, sekaligus memperbaiki cacat `ModTime()` nol pada `staticETag`.
6. **Lazy-Load `jsqr.js` (257 KB) & `mockData.js` (36 KB) dengan Dynamic `import()`, Matikan Microsoft Clarity pada Jalur Kasir (atau sampling 10%), Ganti `x-show` List/Grid Menjadi `<template x-if>`, Gate Isi `txDialog` Saat Tertutup, dan Cache `ownerDashboard` / `searchResults`:** Langsung menghilangkan ~300 KB beban JS awal dan membebaskan CPU HP kasir dari puluhan ribu evaluasi `Proxy` berulang.
7. **Pasang Middleware `slog` Request Latency + Error 500 + Query Counter:** Catat setiap request >300 ms dan semua error `5xx` agar tim tidak pernah lagi buta terhadap performa produksi.

#### (C) PERBAIKAN STRUKTURAL (Wajib Diselesaikan Sebelum Menumpuk Fitur Besar Berikutnya)
1. **Pindah Hosting Aplikasi + PostgreSQL ke Region Singapura / Jakarta (`SIN` / `CGK`):** Selama server dan DB berada di Virginia AS (`us-east-1`), hukum fisika menetapkan lantai latensi ~250–300 ms per RTT. Memindahkan runtime Go + Postgres ke Singapura memangkas RTT jaringan menjadi **~20–40 ms** (setara responsivitas aplikasi lokal).
2. **Pecah Monolit Frontend Menjadi 2 Entrypoint Terpisah (Kasir POS Ringan vs Backoffice Admin/Owner) + Bundling Vite/esbuild:** Pisahkan bundle Kasir (<40 KB JS, fokus kecepatan transaksi, struk thermal, laci kas) dari bundle Admin/Owner (Laporan, Master Katalog Lengkap, Faktur Kulakan, Manajemen Staf, Pengaturan) dan hapus duplikasi logika bisnis demo dari jalur produksi.
3. **Refactoring Transaksi Checkout Batch (`pgx.Batch` / Bulk `ANY($1)` & `UNNEST`) + Dekomposisi Service Domain (`internal/inventory`, `internal/pricing`, `internal/pos`, `internal/accounting`):** Pangkas 75 query checkout menjadi <10 round-trip, gunakan aritmetika desimal *fixed-point* (`int64` miligrama / basis poin Rupiah, bukan `float64`) termasuk alokasi diskon proporsional per baris item, dan satukan mutasi stok di satu domain service.
4. **Evolusi Skema `branch_id` / `location_id` & Multi-Drawer `cash_shifts`:** Sebelum menulis fitur Multi-Cabang atau Multi-Lokasi (`TOKO UTAMA` vs `GUDANG`), pisahkan `product_location_stocks`, tambahkan `location_id`/`branch_id` pada `product_batches`, `stock_movements`, `orders`, `cash_shifts` (izinkan >1 laci kasir per toko/cabang via `register_id`/`opened_by`), dan pecah `app_settings` per cabang.
5. **Desain Tabel `suppliers` + `purchase_invoices` + `purchase_invoice_items` untuk Faktur Kulakan:** Jangan menumpuk fitur kulakan di atas `POST /products/{id}/stock-in` yang menimpa `cost_price` dan merusak harga jual multi-satuan; bangun entitas faktur pembelian atomik dengan HPP batch/rata-rata tertimbang yang terisolasi dari `retail_price`.
6. **Arsitektur Media Permanen (R2/S3 Key-Only di DB + Proxy/CDN Signed Cookie atau Public Random Key) & Hardening RBAC 3-Role + Cloudflare Real-IP:** Simpan hanya object `key` di DB (perbaiki `api.js:241` & variabel `R2_*`/`S3_*`), baca `CF-Connecting-IP` hanya dari rentang IP resmi Cloudflare, tegakkan `RequireOpenShift` & redaksi *Blind Count* penuh di server, batasi `quick-edit` bagi `STAFF`, pasang semaphore + rate-limit pada Argon2id `/auth/register`, hapus hardcoded `rndOwnerEmails`, dan aktifkan middleware blokir mutasi untuk tenant `READ_ONLY`/`SUSPENDED`.
