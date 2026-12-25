# Keputusan

Terakhir diperbarui: 24 Desember 2026.

## Sudah disepakati

| Topik | Keputusan |
|---|---|
| Tujuan | Sync antarperangkat, cadangan cloud, web dashboard |
| Pengguna | Publik, gratis dengan batas awal 50.000 transaksi aktif per akun |
| Backend | Go, Echo, sqlc, goose, PostgreSQL |
| Hosting | VPS sendiri |
| Dashboard | Vue + Vite, satu repo dengan backend, kelola penuh, Indonesia dan Inggris |
| Repo | `ikuyo-finance-cloud`, publik |
| Auth | Supabase Auth: email dan password, Google, magic link/OTP email |
| Login | Opsional; aplikasi tetap bisa dipakai tanpa akun |
| Privasi | Server boleh membaca data; koneksi, disk, dan backup dienkripsi |
| Mata uang | Per aset; total memakai mata uang utama dan ditandai sebagai perkiraan |
| Konflik | Pengguna memilih; hanya data yang konflik yang ditahan |
| Login pertama | Kalau lokal dan cloud sama-sama berisi, pengguna memilih gabungkan atau pakai cloud |
| Waktu sync | Saat aplikasi dibuka, setelah perubahan, saat internet kembali, dan tombol manual |
| Transaksi otomatis | Dijalankan aplikasi, bukan server |
| Saldo lama | Angkanya dipertahankan saat migrasi |
| Transfer antar-aset | Skema disiapkan, fitur menyusul |
| Hapus akun | Masa tunggu 7 hari, bisa dibatalkan |
| Template transaksi otomatis | Dipisah dari transaksi sungguhan |
| Log transaksi otomatis | Tetap lokal di tiap perangkat |
| Anggaran beda mata uang | Dikonversi dan ditandai sebagai perkiraan |
| Backup | Backblaze B2, disimpan 30 hari |
| Supabase | Paket gratis selama pengembangan |
| Lisensi | AGPL-3.0 |

## Ditunda

- CI/CD dan staging. Fokus sekarang adalah pengembangan lokal.
- Unggah ikon kustom, realtime, berbagi keuangan, dan UI transfer.

## Detail rancangan

Nomor 2 sampai 4 dan 10 sampai 14 sudah disetujui. Nomor 1 dan 5 sampai 9 adalah pilihan teknis yang mengikuti keputusan lain.

1. **Satu jalur tulis.** Aplikasi dan dashboard sama-sama menulis lewat `POST /v1/sync/push`. Validasi, revisi, dan konflik cukup dibuat sekali.
2. **Template transaksi otomatis berdiri sendiri.** Sekarang item otomatis menunjuk ke transaksi sungguhan, sehingga mengubah transaksi itu ikut mengubah template. Di skema baru, item menyimpan nominal, aset, dan kategorinya sendiri.
3. **Jadwal berikutnya tidak disinkronkan.** `nextExecutedAt`, `lastExecutedAt`, dan log eksekusi tetap lokal. Kalau ikut disinkronkan, dua perangkat akan konflik setiap kali jadwal berjalan.
4. **Anggaran punya mata uang.** Pengeluaran dari aset bermata uang lain dikonversi dengan kurs terbaru dan ditandai sebagai perkiraan.
5. **Tanggal kalender disimpan terpisah dari waktu.** Transaksi pukul 00.30 tidak berpindah hari saat dibuka dari zona waktu lain.
6. **Client Dart ditulis tangan.** Kode server Go dan tipe TypeScript dibuat dari OpenAPI. Generator Dart (`dart-dio` 7.28.0) salah membaca data campuran di `push`/`pull` dan hasilnya gagal dikompilasi. Aplikasi hanya memakai endpoint akun dan sync, jadi client kecil dengan `dio` sudah cukup, dan diuji dengan contoh JSON yang sama dengan server.
7. **Mata uang utama tidak ikut `revision`.** Aplikasi mengambilnya lewat `GET /v1/me` setiap kali sync. `revision` khusus untuk data keuangan.
8. **Isi `push` divalidasi per perubahan** terhadap skema di `openapi.yaml` memakai `kin-openapi`. Satu data yang salah hanya menghasilkan `rejected`, bukan menggagalkan semua kiriman. Aturan bisnis tetap ditulis di Go. Cara ini dicoba dulu pada aset sebelum dipakai untuk data lain.
9. **Tabel kurs menyusul** bersama endpoint dashboard yang membutuhkannya. `push`/`pull` tidak memakai kurs.
10. **Penanda versi database (`sync_epoch`).** `push` dan `pull` menolak penanda lama dengan `409`, supaya revisi yang terpakai ulang setelah pemulihan backup tidak menimpa data. Disetujui.
11. **Yang masih dipakai tidak bisa diubah artinya.** Jenis kategori yang masih dipakai, serta mata uang aset yang punya transaksi atau item otomatis, ditolak dengan `in_use`. Disetujui.
12. **Aturan transaksi otomatis dan kuota.** Grup yang masih punya item yang belum dihapus, termasuk yang nonaktif (`is_active` false), tidak bisa dihapus; item boleh dihapus, dan transaksi dari perangkat offline tetap diterima; jadwal yang sama dianggap `already_exists`; kuota hanya menolak transaksi baru atau yang dipulihkan. Rinciannya di [kontrak API](api-sync.md). Disetujui.
13. **ID berhuruf besar.** Aplikasi mengubah ID lamanya, yang berhuruf kecil, menjadi huruf besar saat migrasi data. Server tetap hanya menerima huruf besar. Disetujui.
14. **Anggaran hanya untuk kategori pengeluaran.** Selain itu ditolak dengan `invalid_data`. Disetujui.

## Layanan luar

Harga dan batas dicek pada 24 Desember 2026; cek ulang sebelum rilis.

### Backup database

| Layanan | Gratis | Catatan |
|---|---|---|
| Backblaze B2 | 10 GB | Unduhan gratis sampai 3x rata-rata data tersimpan; panggilan API standar gratis |
| Cloudflare R2 | 10 GB per bulan | Unduhan gratis; 1 juta operasi tulis dan 10 juta operasi baca per bulan |

**Pilihan: Backblaze B2.** Pendaftarannya tidak meminta kartu kredit. Layanan ini kompatibel dengan S3, jadi mudah ditukar. Backup dienkripsi sebelum diunggah. Ini baru dibutuhkan sebelum ada data pengguna sungguhan.

Sumber: [Backblaze B2](https://www.backblaze.com/cloud-storage/pricing), [Cloudflare R2](https://developers.cloudflare.com/r2/pricing/).

### Supabase

- Paket gratis: 50.000 pengguna aktif bulanan dan maksimal 2 project aktif.
- Project gratis **dijeda setelah 1 minggu tidak aktif**. Saat dijeda, pengguna tidak bisa login atau memperbarui sesi.
- Paket Pro mulai dari $25 per bulan dan tidak dijeda.

Paket gratis cukup untuk pengembangan. Sebelum rilis publik, pilih Pro, jalankan Supabase Auth sendiri, atau terima risiko jeda tersebut.

Sumber: [harga Supabase](https://supabase.com/pricing).

## Pertanyaan terbuka

1. Paket Supabase apa yang dipakai saat rilis publik? Wajib diputuskan sebelum tahap 7.

Data akun yang dihapus masih ada di backup sampai 30 hari. Ini harus disebut di kebijakan privasi.
