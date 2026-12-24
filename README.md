# Ikuyo Finance Cloud

Backend sinkronisasi dan web dashboard untuk [Ikuyo Finance](https://github.com/Rizz404/ikuyo_finance).

**Status: sync sebagian.** Yang sudah jalan: `GET /healthz`, `GET` dan `PATCH /v1/me`, serta `push` dan `pull` untuk aset, kategori, transaksi otomatis (grup dan item), dan transaksi, termasuk kuotanya. Endpoint lain masih membalas `501 not_implemented`, dan `push` untuk data lain ditolak dengan `not_supported`.

## Dokumen

| Dokumen | Isi |
|---|---|
| [Keputusan](docs/keputusan.md) | Apa yang sudah disepakati, usulan, dan pertanyaan terbuka |
| [Skema database](docs/skema-database.md) | Tabel PostgreSQL dan aturan datanya |
| [Kontrak API dan sync](docs/api-sync.md) | Endpoint, `push`/`pull`, konflik, dan login pertama |
| [OpenAPI](api/openapi.yaml) | Bentuk resmi request dan respons |
| [Tahapan kerja](docs/tahapan.md) | Urutan pengerjaan dan syarat selesai tiap tahap |

## Gambaran sistem

```text
Flutter + ObjectBox ── push/pull ──┐
                                   ├─ Echo ─ service ─ sqlc ─ PostgreSQL
Vue + Vite ─────── baca/push ──────┘
        (login keduanya lewat Supabase Auth)
```

Aplikasi tetap offline-first: ObjectBox adalah sumber data untuk UI, sedangkan server menyelaraskan data antarperangkat.

## Menjalankan di Windows

Perlu Go 1.26.5 atau lebih baru dan PostgreSQL 17. Docker tidak dipakai. Semua perintah dijalankan di PowerShell dari folder repo.

### 1. Buat user dan database (sekali saja)

```powershell
$pg = 'C:\Program Files\PostgreSQL\17\bin'
& "$pg\createuser.exe" -h 127.0.0.1 -U postgres --pwprompt ikuyo
& "$pg\createdb.exe" -h 127.0.0.1 -U postgres -O ikuyo ikuyo_dev
```

`createuser` meminta password baru untuk `ikuyo` (dua kali), lalu password `postgres`. `createdb` meminta password `postgres`.

### 2. Isi konfigurasi

```powershell
Copy-Item .env.example .env
notepad .env
```

Ganti `GANTI_PASSWORD` dengan password `ikuyo`. Server membaca konfigurasi dari environment; `dev.ps1` memuatnya dari `.env`.

### 3. Migrasi dan jalankan

```powershell
.\dev.ps1 migrate
.\dev.ps1 run
```

Cek dari jendela lain:

```powershell
Invoke-RestMethod http://127.0.0.1:8080/healthz
```

Hentikan server dengan Ctrl+C.

### Perintah lain

| Perintah | Fungsi |
|---|---|
| `.\dev.ps1 test` | `go vet`, `go build`, dan `go test`; memakai `-race` kalau `gcc` ada |
| `.\dev.ps1 generate` | Buat ulang kode dari `api/openapi.yaml` dan `db/queries/` |
| `.\dev.ps1 migrate status` | Lihat status migrasi |
| `.\dev.ps1 migrate down` | Batalkan satu migrasi terakhir. Untuk `00001` berarti semua tabel dan datanya terhapus |

Test membuat cluster PostgreSQL sementara di `127.0.0.1` dengan port acak, lalu menghapusnya. PostgreSQL yang sudah terpasang tidak disentuh. Kalau binernya bukan di `C:\Program Files\PostgreSQL\17\bin`, isi `$env:PG_BIN`.

Versi generator dikunci di baris `go:generate` (oapi-codegen 2.9.0, sqlc 1.31.1) dan di `dev.ps1` (goose 3.30.2). Pemakaian pertama mengunduh dan mengompilasi alat itu, jadi bisa lama.

### Project Supabase

Saat project dibuat, isi `SUPABASE_URL` di `.env`, lalu pastikan:

- kunci penandatangan JWT yang aktif adalah **ECC P-256 (ES256)**; token `HS256` selalu ditolak;
- login anonim tetap nonaktif.

## Rencana struktur

```text
api/openapi.yaml     kontrak API, sumber kode server dan tipe dashboard
cmd/server/          program utama
internal/            auth, sync, laporan, akses database
db/migrations/       migrasi goose
db/queries/          query sqlc
web/                 dashboard Vue + Vite
docs/                dokumen rancangan
```

## Lisensi

[AGPL-3.0](LICENSE)
