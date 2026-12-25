# Tahapan kerja

Setiap tahap selesai kalau syaratnya sudah terbukti lewat test.

## 1. Kunci rancangan

- Putuskan usulan di [keputusan](keputusan.md).
- Tulis [`api/openapi.yaml`](../api/openapi.yaml) dari [kontrak API](api-sync.md).

**Selesai kalau:** semua usulan sudah diputuskan dan file OpenAPI lolos validasi.

## 2. Fondasi backend

- Konfigurasi, Echo, PostgreSQL lokal, goose, sqlc, dan log.
- Verifikasi token Supabase dan pembuatan pengguna otomatis.

**Selesai kalau:** token palsu, kedaluwarsa, atau dari project lain ditolak, dan migrasi berjalan dari database kosong.

## 3. Sync di server

- `push`, `pull`, konflik, pengiriman ulang, dan kuota.
- Mulai dari aset dan kategori, lalu data lainnya.

**Selesai kalau** test dengan PostgreSQL sungguhan membuktikan:

- pengiriman ulang tidak menggandakan data;
- dua perangkat yang mengubah data yang sama menghasilkan konflik;
- `pull` tidak melewatkan data saat ada `push` bersamaan;
- pengguna tidak bisa membaca atau menunjuk ke data pengguna lain.

## 4. Persiapan aplikasi

Dikerjakan di repo `ikuyo_finance`, setelah `main` lokal diperbarui ke v1.1.1.

- Model data baru, migrasi data lama, dan ID tetap.
- Saldo dihitung dari transaksi, mata uang per aset.
- Format backup baru yang tetap bisa membaca backup lama.

**Selesai kalau:** migrasi salinan data nyata menghasilkan saldo yang sama untuk setiap aset. Tahap ini bisa dirilis tanpa fitur cloud.

## 5. Sync di aplikasi

- Login, database per akun, antrean, `push`/`pull`, dan layar konflik.
- Alur login pertama.

**Selesai kalau:** dua perangkat mencapai data yang sama setelah offline, aplikasi ditutup paksa, dan jaringan terputus. Mode tanpa akun tetap berfungsi seperti sebelumnya.

## 6. Dashboard

- Login, daftar data, formulir, statistik, serta bahasa Indonesia dan Inggris.

**Selesai kalau:** perubahan dari web muncul di aplikasi, dan konflik formulir ditangani.

## 7. Persiapan rilis publik

- CI/CD dan staging.
- Backup terenkripsi di luar VPS, termasuk uji pemulihan.
- Rate limit, hapus akun, ekspor data, dan kebijakan privasi.
- SMTP, Google OAuth, dan paket Supabase untuk produksi.

Syarat rilis dari tahap 3:

- Pembersihan `applied_mutations` yang lebih tua dari 90 hari. Saat ini belum ada, jadi tabelnya terus tumbuh.
- Pembatasan `push` serentak per pengguna. Tiap `push` memegang satu koneksi database selama menunggu kunci, sehingga satu pengguna bisa menghabiskan semuanya.
- Penggantian `sync_epoch` masuk ke prosedur pemulihan backup.

**Selesai kalau:** pemulihan backup berhasil diuji dan semua alur akun sudah dicoba di luar lingkungan lokal.

## Risiko terbesar

| Risiko | Pencegahan |
|---|---|
| Migrasi data lama mengubah saldo | Backup otomatis, pencocokan saldo, batalkan kalau berbeda |
| Data hilang karena sync | Tidak ada penimpaan diam-diam; konflik ditahan |
| Kategori atau aset ganda saat digabung | Pencocokan kategori, konfirmasi untuk aset |
| Project Supabase gratis dijeda | Putuskan paket sebelum rilis |
| Rahasia masuk ke repo publik | Hanya `.env.example` di Git; pemindaian rahasia di CI |
