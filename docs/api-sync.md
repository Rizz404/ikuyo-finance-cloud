# Kontrak API dan sync

Dokumen ini menjelaskan perilaku sync. Bentuk request dan respons yang resmi ada di [`api/openapi.yaml`](../api/openapi.yaml).

## Autentikasi

Setiap request membawa `Authorization: Bearer <access token Supabase>`. Server memeriksa:

- tanda tangan `ES256` dengan kunci publik dari endpoint JWKS Supabase;
- `iss`, `aud`, dan `exp`;
- `sub` sebagai ID pengguna. ID pengguna dari body atau query tidak pernah dipakai.

Token dengan algoritma lain ditolak. Kunci publik disimpan sementara di memori, jadi server tidak menghubungi Supabase pada setiap request. Konsekuensinya, token yang sudah terbit tetap berlaku sampai kedaluwarsa walau pengguna sudah logout.

Baris `users` dibuat otomatis pada request pertama.

## Endpoint

| Endpoint | Fungsi |
|---|---|
| `GET /healthz` | Cek server dan database, tanpa login |
| `GET /v1/me` | Profil, mata uang utama, kuota, status penghapusan |
| `PATCH /v1/me` | Ubah mata uang utama |
| `POST /v1/me/deletion` | Minta hapus akun |
| `DELETE /v1/me/deletion` | Batalkan penghapusan akun |
| `GET /v1/me/export` | Unduh semua data sebagai JSON |
| `POST /v1/sync/push` | Kirim perubahan dari aplikasi atau dashboard |
| `GET /v1/sync/pull` | Ambil perubahan sejak revisi tertentu |
| `GET /v1/assets` | Daftar aset beserta saldo |
| `GET /v1/categories` | Daftar kategori |
| `GET /v1/transactions` | Daftar transaksi dengan filter dan halaman |
| `GET /v1/budgets` | Daftar anggaran beserta pemakaiannya |
| `GET /v1/recurring-groups` | Daftar transaksi otomatis beserta itemnya |
| `GET /v1/statistics` | Ringkasan per periode dan kategori |
| `GET /v1/exchange-rates` | Kurs terakhir yang disimpan server |

Endpoint baca di luar sync dipakai dashboard. Aplikasi menghitung dari ObjectBox supaya tetap berfungsi offline.

## Push

```http
POST /v1/sync/push
```

```json
{
  "sync_epoch": "3f6c1d2a-9b4e-4c7a-8d15-2e7b90a4c6f1",
  "mutations": [
    {
      "mutation_id": "0b0c2f0e-6a0e-4b57-9a3e-6c1f6f1f7f10",
      "entity": "transaction",
      "id": "01KD8V4T9M3C6X2R7YQZ5W1ABE",
      "operation": "upsert",
      "base_revision": 41,
      "data": {
        "kind": "expense",
        "asset_id": "01KD8V1N5S7H2J4K6M8P0Q3RTV",
        "amount_minor": 15000,
        "to_asset_id": null,
        "to_amount_minor": null,
        "category_id": null,
        "is_adjustment": false,
        "occurred_at": "2026-12-24T00:30:00+07:00",
        "occurred_on": "2026-12-24",
        "description": "Kopi",
        "recurring_item_id": null,
        "scheduled_for": null,
        "created_at": "2026-12-24T00:31:10+07:00"
      }
    }
  ]
}
```

- `base_revision` adalah revisi terakhir yang dikenal client. Data baru memakai `0`.
- `upsert` mengirim isi lengkap, bukan hanya kolom yang berubah. `delete` tidak membawa `data`.
- Satu request memuat maksimal 200 perubahan dan 1 MB.
- Urutan kirim: aset, kategori induk, kategori anak, grup otomatis, item otomatis, transaksi, anggaran. Penghapusan memakai urutan sebaliknya.

Server mengunci baris `users`, lalu memproses perubahan satu per satu dalam satu transaksi database. Kunci ini memastikan revisi tersimpan berurutan, sehingga `pull` tidak melewatkan data. Perubahan yang gagal tidak membatalkan perubahan lain.

### Hasil

```json
{
  "results": [
    {
      "mutation_id": "0b0c2f0e-6a0e-4b57-9a3e-6c1f6f1f7f10",
      "status": "conflict",
      "server": {
        "entity": "transaction",
        "id": "01KD8V4T9M3C6X2R7YQZ5W1ABE",
        "revision": 57,
        "deleted": false,
        "data": {}
      }
    }
  ]
}
```

`data` pada contoh ini dikosongkan supaya ringkas; respons asli berisi data lengkap.

| Status | Arti | Tindakan client |
|---|---|---|
| `applied` | Diterima; `revision` baru disertakan (kecuali aturan 6) | Simpan revisi kalau ada, hapus dari antrean |
| `already_exists` | Data yang sama sudah ada | Pakai versi server, hapus dari antrean |
| `conflict` | Server punya versi lebih baru | Tahan data ini, tampilkan pilihan |
| `rejected` | Melanggar aturan; `code` disertakan | Tahan dan tampilkan alasannya |

Kode penolakan awal: `invalid_data`, `missing_reference`, `deleted_reference`, `in_use`, `quota_exceeded`, `not_supported`, dan `mutation_reused`.

### Aturan pemrosesan

1. `mutation_id` sudah tercatat dan isinya sama: balas `applied` dengan revisi sebelumnya. Kalau isinya berbeda: `mutation_reused`.
2. `base_revision` sama dengan revisi server: periksa aturan, lalu terapkan.
3. `base_revision` 0 tetapi ID sudah ada:
   - transaksi otomatis dari jadwal yang sama: `already_exists`, termasuk kalau sudah dihapus;
   - isi sama (`created_at` tidak dibandingkan), atau `delete` pada data yang sudah dihapus: `already_exists`;
   - isi berbeda: `conflict`.
4. Revisi berbeda: `conflict`.
5. `base_revision` lebih dari 0 tetapi ID tidak ada: `rejected` dengan `invalid_data`. Baris tidak pernah dihapus permanen, jadi revisi itu tidak mungkin benar.
6. `delete` untuk ID yang tidak ada: `applied` tanpa `revision`, karena tujuannya sudah tercapai.

Hanya perubahan yang menaikkan revisi dicatat di `applied_mutations`, selama 90 hari. Pengiriman ulang setelah itu akan menjadi konflik, bukan perubahan ganda.

### Penolakan

Bentuk request yang rusak membalas `400 invalid_request` untuk seluruh request: bukan JSON, tidak ada `sync_epoch` atau `mutations`, jumlahnya 0 atau lebih dari 200, atau ada perubahan tanpa `mutation_id`, `entity`, `id`, `operation`, dan `base_revision` yang sah. Lebih dari 1 MB membalas `413 payload_too_large`. `sync_epoch` yang sudah diganti membalas `409 sync_epoch_mismatch` (lihat [Setelah database dipulihkan](#setelah-database-dipulihkan)).

Kesalahan pada satu perubahan hanya menolak perubahan itu:

| Kasus | `code` |
|---|---|
| `data` tidak sesuai skema, atau `delete` membawa `data` | `invalid_data` |
| Transaksi berjenis `transfer` | `not_supported` |
| Anggaran `custom` tanpa `start_on` atau `end_on` | `invalid_data` |
| Anggaran menunjuk kategori yang tidak ada | `missing_reference` |
| Anggaran menunjuk kategori yang sudah dihapus | `deleted_reference` |
| Anggaran menunjuk kategori pemasukan | `invalid_data` |
| Transaksi: `to_asset_id` atau `to_amount_minor` terisi, atau hanya salah satu dari `recurring_item_id` dan `scheduled_for` | `invalid_data` |
| Transaksi otomatis dengan ID yang tidak sesuai rumus, atau `recurring_item_id` atau `scheduled_for` diubah | `invalid_data` |
| Transaksi menunjuk aset, kategori, atau item yang tidak ada | `missing_reference` |
| Transaksi menunjuk aset atau kategori yang sudah dihapus | `deleted_reference` |
| Jenis transaksi berbeda dengan jenis kategorinya | `invalid_data` |
| Transaksi baru atau yang dipulihkan saat kuota penuh | `quota_exceeded` |
| Tanggal atau jam tidak nyata, atau `end_on` sebelum `start_on` | `invalid_data` |
| Menghapus grup otomatis yang masih punya item | `in_use` |
| Item menunjuk grup, aset, atau kategori yang tidak ada | `missing_reference` |
| Item menunjuk grup, aset, atau kategori yang sudah dihapus | `deleted_reference` |
| Jenis item berbeda dengan jenis kategorinya | `invalid_data` |
| Induk kategori tidak ada | `missing_reference` |
| Induk kategori sudah dihapus | `deleted_reference` |
| Induk adalah dirinya sendiri, sudah menjadi anak, atau berbeda jenis | `invalid_data` |
| Kategori yang punya anak diganti jenisnya atau diberi induk | `in_use` |
| Menghapus aset atau kategori yang masih dipakai, termasuk kategori yang punya anak | `in_use` |
| Mengganti jenis kategori yang masih dipakai transaksi, item otomatis, atau anggaran | `in_use` |
| Mengganti mata uang aset yang pernah punya transaksi atau item otomatis, termasuk yang sudah dihapus | `in_use` |

Error database yang tidak terduga membatalkan seluruh request, jadi client mengirim ulang semuanya.

## Pull

```http
GET /v1/sync/pull?after=41&limit=500&sync_epoch=3f6c1d2a-9b4e-4c7a-8d15-2e7b90a4c6f1
```

```json
{
  "sync_epoch": "3f6c1d2a-9b4e-4c7a-8d15-2e7b90a4c6f1",
  "changes": [
    {
      "entity": "category",
      "id": "01KD8V2B4D6F8H0J2K4M6N8P0Q",
      "revision": 42,
      "deleted": true
    }
  ],
  "next_after": 42,
  "has_more": false
}
```

- Hasil diurutkan berdasarkan revisi, dan tiap data hanya muncul dalam versi terbarunya.
- Data bisa menunjuk ke data yang baru muncul di halaman berikutnya. Client mengumpulkan semua halaman, lalu menerapkannya dalam satu transaksi lokal sesuai urutan relasi.
- Posisi `after` dan `sync_epoch` disimpan dalam transaksi lokal yang sama. Kalau aplikasi berhenti di tengah, `pull` cukup diulang.
- `sync_epoch` wajib dikirim kalau `after` lebih dari 0. Client yang belum punya memulai dari `after=0` tanpa `sync_epoch`, jadi `pull` selalu mendahului `push` pertama.
- Data yang masih punya perubahan lokal belum terkirim tidak ditimpa. Kalau revisinya berbeda, data itu ditandai konflik.

## Setelah database dipulihkan

Database yang dipulihkan dari backup kembali ke revisi lama, lalu memakai ulang nomor yang sama. Tanpa penanda, `push` dengan revisi lama bisa menimpa data tanpa konflik, dan `pull` bisa melewatkan perubahan. `sync_epoch` menandai versi database untuk mencegahnya.

### Mengganti penanda

Wajib dilakukan setiap kali database dipulihkan, sebelum server menerima request lagi:

1. Hentikan server.
2. Pulihkan database dan jalankan migrasi.
3. Ganti penandanya, lewat `psql` ke database yang baru dipulihkan:

   ```sql
   UPDATE sync_epoch SET id = gen_random_uuid();
   ```

4. Jalankan server.

### Sync ulang di client

Saat menerima `409 sync_epoch_mismatch`, server belum memproses apa pun. Client:

1. Menghentikan sync. Antrean dan data lokal **tidak** dibuang.
2. Melupakan `after`, `sync_epoch`, dan semua revisi server yang tersimpan.
3. Menarik ulang dari `after=0` tanpa `sync_epoch`. Halaman berikutnya memakai `sync_epoch` dari halaman pertama. Semua halaman dikumpulkan dulu.
4. Membandingkan **seluruh** data lokal dengan hasilnya, bukan hanya isi antrean, karena perubahan yang sudah terkirim setelah backup juga hilang di server:

   | Lokal dibanding server | Tindakan |
   |---|---|
   | Sama | Simpan revisi server, keluarkan dari antrean |
   | Ada di lokal, tidak ada di server | Antrekan `upsert` dengan `base_revision` 0 |
   | Ada di server, tidak ada di lokal | Ambil dari server |
   | Berbeda, termasuk salah satunya sudah dihapus | Konflik; pengguna memilih |
   | Antrean `delete` untuk data yang tidak ada di server | Keluarkan dari antrean |

5. Memberi `mutation_id` baru pada semua yang dikirim ulang. ID lama mungkin masih tercatat di server dengan isi berbeda, sehingga dibalas `mutation_reused`.

Penghapusan yang sudah terkirim setelah backup, dan barisnya sudah tidak disimpan di perangkat mana pun, akan muncul lagi.

## Alur di aplikasi

1. Setiap perubahan data dan antreannya ditulis dalam satu transaksi ObjectBox.
2. Beberapa perubahan pada data yang sama digabung, kecuali yang sedang dikirim.
3. Saat sync: `pull`, `push`, lalu `pull` lagi kalau ada yang diterima.
4. Hanya satu sync yang berjalan pada satu waktu.
5. Kegagalan jaringan dicoba lagi dengan jeda yang makin panjang. `mutation_id` tidak diganti.

## Konflik

Pengguna melihat kedua versi, lalu memilih:

- **Pakai versi perangkat ini:** kirim ulang dengan `mutation_id` baru dan `base_revision` dari server.
- **Pakai versi cloud:** simpan versi server dan buang perubahan lokal.

Kalau salah satu versi sudah dihapus, pilihannya menjadi "tetap hapus" atau "pulihkan". Perubahan lain yang bergantung pada data konflik ikut menunggu; sisanya tetap berjalan.

Dashboard memakai aturan yang sama, tetapi konflik langsung ditampilkan di formulir.

## Transaksi otomatis

- ID transaksi dibuat dari hash ID item dan jadwal lokal, misalnya `2026-12-24T08:00`. Dua perangkat menghasilkan ID yang sama walau zona waktunya berbeda. Server menolak ID yang tidak sesuai dengan `invalid_data`; rumusnya di bawah.
- `recurring_item_id` dan `scheduled_for` tidak bisa diubah setelah transaksi dibuat (`invalid_data`).
- Jadwal yang sama yang dikirim dengan `base_revision` 0 dibalas `already_exists`, walau isinya berbeda atau transaksinya sudah dihapus.
- Item otomatis boleh dihapus walau sudah menghasilkan transaksi. Transaksi dari perangkat offline tetap diterima walau item asalnya sudah dihapus, selama aset dan kategorinya masih ada.
- Item yang sudah menghasilkan transaksi harus tetap dikirim, walau dibuat lalu dihapus sebelum sempat tersinkron. Kalau antreannya digabung menjadi kosong, transaksinya ditolak `missing_reference`.
- `effective_from` diperbarui saat grup dibuat, jadwalnya diubah, atau jeda berakhir.
- Perangkat memeriksa jadwal mulai dari waktu paling akhir antara `effective_from`, tanggal mulai, dan 7 hari ke belakang.
- Kalau sedang online, perangkat melakukan `pull` sebelum menjalankan jadwal.
- Kalau template diubah sementara perangkat lain offline, transaksi yang lebih dulu sampai ke server yang dipakai.

### Rumus ID transaksi otomatis

1. Susun teks `ikuyo-recurring-v1:<recurring_item_id>:<scheduled_for>`. ID item ditulis dengan huruf besar, dan jadwal persis seperti di `data`: `YYYY-MM-DDTHH:MM`, tanpa detik dan zona waktu.
2. Hitung SHA-256 dari byte UTF-8 teks itu.
3. Ambil 16 byte pertama sebagai satu bilangan 128 bit, byte pertama paling berbobot.
4. Tulis sebagai 26 karakter Crockford base32 (`0123456789ABCDEFGHJKMNPQRSTVWXYZ`), 5 bit per karakter, dengan nol di depan. Bentuknya sama dengan ULID, dan karakter pertamanya selalu `0` sampai `7`.

| `recurring_item_id` | `scheduled_for` | ID transaksi |
|---|---|---|
| `01KD8V4T9M3C6X2R7YQZ5W1ABE` | `2026-12-24T08:00` | `5VM98JDD6MA1J2V5YHM9VS10K7` |
| `01KD8V4T9M3C6X2R7YQZ5W1ABE` | `2026-12-25T08:00` | `5EZT2M8XFHDE6B96NAMTDGJ9HV` |
| `01KD8V1N5S7H2J4K6M8P0Q3RTV` | `2026-12-24T08:00` | `40XYBW534G9PMXA449XQ60GPHE` |
| `00000000000000000000000000` | `2028-02-29T23:59` | `4PD8FY9C6Q0SD8X3PG9ZR3CRDZ` |

Contoh di Dart, dengan paket `crypto`:

```dart
String recurringTransactionId(String itemId, String scheduledFor) {
  const alphabet = '0123456789ABCDEFGHJKMNPQRSTVWXYZ';
  final digest = sha256
      .convert(utf8.encode('ikuyo-recurring-v1:$itemId:$scheduledFor'))
      .bytes;
  var value = BigInt.zero;
  for (final byte in digest.take(16)) {
    value = (value << 8) | BigInt.from(byte);
  }
  final chars = List.filled(26, '0');
  for (var i = 25; i >= 0; i--) {
    chars[i] = alphabet[(value & BigInt.from(31)).toInt()];
    value >>= 5;
  }
  return chars.join();
}
```

`int` di Dart web hanya 53 bit, jadi contoh ini memakai `BigInt`.

## Kuota

Satu akun memuat maksimal 50.000 transaksi yang belum dihapus. Saat penuh, hanya transaksi baru dan transaksi yang dipulihkan yang ditolak dengan `quota_exceeded`; mengubah dan menghapus tetap boleh. Penghapusan dalam satu `push` langsung membuka tempat untuk perubahan setelahnya, jadi client sebaiknya mengirim penghapusan transaksi lebih dulu daripada transaksi baru.

## Login pertama

Data tanpa akun dan data tiap akun disimpan di database ObjectBox yang berbeda.

| Lokal | Cloud | Tindakan |
|---|---|---|
| Kosong atau hanya bawaan | Berisi | Pakai cloud |
| Berisi | Kosong | Unggah data lokal |
| Berisi | Berisi | Backup lokal, lalu tanya: gabungkan atau pakai cloud |

Saat menggabungkan:

- Data dengan ID yang sama mengikuti aturan konflik.
- Kategori dengan jenis, nama, dan induk yang sama disatukan. Ini perlu karena kategori bawaan di instalasi lama memakai ID acak.
- Aset bernama sama **tidak** disatukan otomatis karena saldonya bisa berbeda. Pengguna yang memutuskan.
- Transaksi yang mirip tidak dihapus otomatis.

Logout menyembunyikan database akun, bukan menghapusnya. Kalau masih ada perubahan yang belum terkirim, pengguna diperingatkan.

## Hapus akun

Selama masa tunggu 7 hari, data hanya bisa dibaca. `push` dan `PATCH /v1/me` membalas `403 account_pending_deletion`. Pengguna bisa membatalkannya.

Setelah masa tunggu berakhir, urutannya:

1. Tandai penghapusan sudah dimulai, sehingga tidak bisa dibatalkan lagi.
2. Hapus akun Supabase supaya sesi tidak bisa diperpanjang.
3. Tunggu sampai token terakhir pasti kedaluwarsa. Akun tetap terkunci selama itu.
4. Hapus data dan baris `users`.

Kalau baris `users` dihapus lebih awal, token lama yang masih berlaku akan membuat akun kosong baru.

## Format error

Error untuk seluruh request memakai `application/problem+json`:

```json
{
  "type": "about:blank",
  "title": "Terlalu banyak permintaan",
  "status": 429,
  "code": "rate_limited"
}
```

Client menerjemahkan `code`; pesan dari server tidak ditampilkan langsung. Log tidak boleh memuat token, nominal, deskripsi, atau isi request.
