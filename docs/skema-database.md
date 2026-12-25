# Skema database

Skema ini diterapkan lewat migrasi di [`db/migrations`](../db/migrations). Kalau dokumen dan migrasi berbeda, migrasi yang berlaku.

## Aturan utama

- **Kepemilikan:** kunci utama berupa `(user_id, id)`. Relasi juga membawa `user_id`, jadi database menolak data yang menunjuk ke milik pengguna lain.
- **ID:** 26 karakter berformat ULID dan dibuat oleh client. Data bawaan dan transaksi otomatis memakai ID tetap hasil hash.
- **Nominal:** integer dalam satuan terkecil. Rp15.000 disimpan `15000`; $15,00 disimpan `1500`. Jumlah desimal mengikuti aplikasi: IDR, JPY, dan KRW memakai 0, lainnya 2.
- **Batas nominal:** 10^15, supaya tetap aman dibaca JavaScript.
- **Revisi:** `users.revision` naik satu untuk setiap perubahan yang diterima. Nilainya disalin ke baris yang berubah.
- **Hapus:** `deleted_at` diisi, barisnya tetap ada agar perangkat lain tahu. Teks bebas seperti deskripsi dan ikon dikosongkan. Nama aset, kategori, dan grup otomatis diganti `-` karena kolomnya tidak boleh kosong.
- **Saldo:** tidak disimpan, selalu dihitung.

## SQL

```sql
CREATE DOMAIN entity_id AS text
  CHECK (VALUE ~ '^[0-9A-HJKMNP-TV-Z]{26}$');

CREATE DOMAIN currency_code AS text
  CHECK (VALUE IN ('USD','IDR','EUR','GBP','JPY','SGD','MYR','AUD','CNY','KRW'));

CREATE TABLE users (
  id                    uuid PRIMARY KEY,           -- "sub" dari Supabase
  revision              bigint NOT NULL DEFAULT 0,
  main_currency         currency_code NOT NULL DEFAULT 'IDR',
  deletion_requested_at timestamptz,
  created_at            timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE assets (
  user_id               uuid NOT NULL REFERENCES users (id),
  id                    entity_id NOT NULL,
  name                  text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 100),
  kind                  text NOT NULL
                        CHECK (kind IN ('cash','bank','e_wallet','stock','crypto')),
  currency              currency_code NOT NULL,
  opening_balance_minor bigint NOT NULL DEFAULT 0
                        CHECK (abs(opening_balance_minor) <= 1000000000000000),
  icon                  text CHECK (char_length(icon) <= 200),
  revision              bigint NOT NULL,
  created_at            timestamptz NOT NULL,
  updated_at            timestamptz NOT NULL DEFAULT now(),
  deleted_at            timestamptz,
  PRIMARY KEY (user_id, id)
);

CREATE TABLE categories (
  user_id    uuid NOT NULL REFERENCES users (id),
  id         entity_id NOT NULL,
  parent_id  entity_id,
  name       text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 100),
  kind       text NOT NULL CHECK (kind IN ('income','expense')),
  icon       text CHECK (char_length(icon) <= 200),
  color      text CHECK (color ~ '^#[0-9A-Fa-f]{6}$'),
  revision   bigint NOT NULL,
  created_at timestamptz NOT NULL,
  updated_at timestamptz NOT NULL DEFAULT now(),
  deleted_at timestamptz,
  PRIMARY KEY (user_id, id),
  FOREIGN KEY (user_id, parent_id) REFERENCES categories (user_id, id),
  CHECK (parent_id <> id)
);

CREATE TABLE recurring_groups (
  user_id          uuid NOT NULL REFERENCES users (id),
  id               entity_id NOT NULL,
  name             text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 100),
  description      text CHECK (char_length(description) <= 500),
  is_active        boolean NOT NULL DEFAULT true,
  is_paused        boolean NOT NULL DEFAULT false,
  pause_start_at   timestamptz,
  pause_end_at     timestamptz,
  frequency        text NOT NULL
                   CHECK (frequency IN ('daily','every_n_days','weekly','monthly','yearly')),
  schedule_time    time NOT NULL,                   -- waktu lokal perangkat
  day_of_week      smallint CHECK (day_of_week BETWEEN 1 AND 7),
  day_of_month     smallint CHECK (day_of_month BETWEEN 1 AND 31),
  month_of_year    smallint CHECK (month_of_year BETWEEN 1 AND 12),
  interval_days    smallint NOT NULL DEFAULT 1 CHECK (interval_days BETWEEN 1 AND 365),
  active_days_mask smallint NOT NULL DEFAULT 0 CHECK (active_days_mask BETWEEN 0 AND 127),
  start_on         date NOT NULL,
  end_on           date,
  effective_from   timestamp NOT NULL,              -- jadwal sebelum ini tidak dijalankan
  revision         bigint NOT NULL,
  created_at       timestamptz NOT NULL,
  updated_at       timestamptz NOT NULL DEFAULT now(),
  deleted_at       timestamptz,
  PRIMARY KEY (user_id, id),
  CHECK (end_on >= start_on)
);

CREATE TABLE recurring_items (
  user_id      uuid NOT NULL REFERENCES users (id),
  id           entity_id NOT NULL,
  group_id     entity_id NOT NULL,
  asset_id     entity_id NOT NULL,
  category_id  entity_id,
  kind         text NOT NULL CHECK (kind IN ('income','expense')),
  amount_minor bigint NOT NULL CHECK (amount_minor BETWEEN 1 AND 1000000000000000),
  description  text CHECK (char_length(description) <= 500),
  is_active    boolean NOT NULL DEFAULT true,
  sort_order   integer NOT NULL DEFAULT 0,
  revision     bigint NOT NULL,
  created_at   timestamptz NOT NULL,
  updated_at   timestamptz NOT NULL DEFAULT now(),
  deleted_at   timestamptz,
  PRIMARY KEY (user_id, id),
  FOREIGN KEY (user_id, group_id) REFERENCES recurring_groups (user_id, id),
  FOREIGN KEY (user_id, asset_id) REFERENCES assets (user_id, id),
  FOREIGN KEY (user_id, category_id) REFERENCES categories (user_id, id)
);

CREATE TABLE transactions (
  user_id           uuid NOT NULL REFERENCES users (id),
  id                entity_id NOT NULL,
  kind              text NOT NULL CHECK (kind IN ('income','expense','transfer')),
  asset_id          entity_id NOT NULL,
  amount_minor      bigint NOT NULL CHECK (amount_minor BETWEEN 1 AND 1000000000000000),
  to_asset_id       entity_id,
  to_amount_minor   bigint CHECK (to_amount_minor BETWEEN 1 AND 1000000000000000),
  category_id       entity_id,
  is_adjustment     boolean NOT NULL DEFAULT false, -- koreksi saldo, bukan statistik
  occurred_at       timestamptz NOT NULL,
  occurred_on       date NOT NULL,                  -- tanggal kalender saat dicatat
  description       text CHECK (char_length(description) <= 500),
  recurring_item_id entity_id,
  scheduled_for     timestamp,                      -- jadwal dalam waktu lokal
  revision          bigint NOT NULL,
  created_at        timestamptz NOT NULL,
  updated_at        timestamptz NOT NULL DEFAULT now(),
  deleted_at        timestamptz,
  PRIMARY KEY (user_id, id),
  FOREIGN KEY (user_id, asset_id) REFERENCES assets (user_id, id),
  FOREIGN KEY (user_id, to_asset_id) REFERENCES assets (user_id, id),
  FOREIGN KEY (user_id, category_id) REFERENCES categories (user_id, id),
  FOREIGN KEY (user_id, recurring_item_id) REFERENCES recurring_items (user_id, id),
  CHECK (
    (kind = 'transfer' AND to_asset_id IS NOT NULL AND to_amount_minor IS NOT NULL
      AND to_asset_id <> asset_id AND category_id IS NULL AND NOT is_adjustment)
    OR (kind <> 'transfer' AND to_asset_id IS NULL AND to_amount_minor IS NULL)
  ),
  CHECK ((recurring_item_id IS NULL) = (scheduled_for IS NULL)),
  UNIQUE (user_id, recurring_item_id, scheduled_for)
);

CREATE TABLE budgets (
  user_id      uuid NOT NULL REFERENCES users (id),
  id           entity_id NOT NULL,
  category_id  entity_id NOT NULL,
  currency     currency_code NOT NULL,
  amount_minor bigint NOT NULL CHECK (amount_minor BETWEEN 1 AND 1000000000000000),
  period       text NOT NULL CHECK (period IN ('monthly','weekly','yearly','custom')),
  start_on     date,
  end_on       date,
  revision     bigint NOT NULL,
  created_at   timestamptz NOT NULL,
  updated_at   timestamptz NOT NULL DEFAULT now(),
  deleted_at   timestamptz,
  PRIMARY KEY (user_id, id),
  FOREIGN KEY (user_id, category_id) REFERENCES categories (user_id, id),
  CHECK (period <> 'custom' OR (start_on IS NOT NULL AND end_on IS NOT NULL)),
  CHECK (end_on >= start_on)
);

-- Mencegah perubahan yang sama diterapkan dua kali saat pengiriman diulang.
CREATE TABLE applied_mutations (
  user_id      uuid NOT NULL REFERENCES users (id),
  mutation_id  uuid NOT NULL,
  request_hash bytea NOT NULL,
  revision     bigint NOT NULL,
  applied_at   timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (user_id, mutation_id)
);

CREATE UNIQUE INDEX assets_revision_idx ON assets (user_id, revision);
CREATE UNIQUE INDEX categories_revision_idx ON categories (user_id, revision);
CREATE UNIQUE INDEX recurring_groups_revision_idx ON recurring_groups (user_id, revision);
CREATE UNIQUE INDEX recurring_items_revision_idx ON recurring_items (user_id, revision);
CREATE UNIQUE INDEX transactions_revision_idx ON transactions (user_id, revision);
CREATE UNIQUE INDEX budgets_revision_idx ON budgets (user_id, revision);

CREATE INDEX transactions_date_idx
  ON transactions (user_id, occurred_on DESC, id) WHERE deleted_at IS NULL;
CREATE INDEX transactions_asset_idx ON transactions (user_id, asset_id);
CREATE INDEX transactions_to_asset_idx
  ON transactions (user_id, to_asset_id) WHERE to_asset_id IS NOT NULL;
CREATE INDEX transactions_category_idx ON transactions (user_id, category_id);
CREATE INDEX applied_mutations_age_idx ON applied_mutations (applied_at);

-- Satu baris. Diganti setiap kali database dipulihkan dari backup.
CREATE TABLE sync_epoch (
  singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
  id        uuid NOT NULL DEFAULT gen_random_uuid()
);
INSERT INTO sync_epoch DEFAULT VALUES;
```

## Menghitung saldo

```text
saldo = saldo awal
      + pemasukan
      - pengeluaran
      - transfer keluar (amount_minor)
      + transfer masuk  (to_amount_minor)
```

Hanya transaksi dengan `deleted_at IS NULL` yang dihitung. Transfer dan `is_adjustment` tidak masuk statistik pemasukan atau pengeluaran.

## Aturan yang dijaga service

Database tidak bisa menjaga semuanya sendiri:

- Data baru tidak boleh menunjuk ke data yang sudah dihapus.
- Aset atau kategori yang masih dipakai tidak bisa dihapus.
- Kategori hanya boleh bertingkat satu, dan jenisnya harus sama dengan induknya.
- Jenis kategori yang masih dipakai tidak bisa diubah.
- Jenis transaksi dan item otomatis harus sama dengan jenis kategorinya.
- Anggaran hanya boleh menunjuk kategori pengeluaran.
- Grup otomatis tidak bisa dihapus selama masih punya item yang belum dihapus, termasuk item yang dinonaktifkan (`is_active` false).
- Item otomatis boleh dihapus walau sudah menghasilkan transaksi.
- Mata uang aset tidak bisa diubah setelah aset punya transaksi atau item otomatis, termasuk yang sudah dihapus.
- Transfer ditolak sampai fiturnya dirilis.
- Batas 50.000 menghitung transaksi yang tidak dihapus, dan hanya menolak transaksi baru atau yang dipulihkan.
- ID transaksi otomatis harus sesuai [rumus hash](api-sync.md#rumus-id-transaksi-otomatis), dan `recurring_item_id` serta `scheduled_for` tidak bisa diubah.

## Migrasi data aplikasi lama

1. Buat backup lokal otomatis.
2. Ubah nominal `double` menjadi integer sesuai mata uang di `CurrencyMarker`.
3. Isi `currency` semua aset dan anggaran dengan mata uang tersebut.
4. Hitung `saldo awal = saldo sekarang - pengaruh semua transaksi`.
5. Ubah transaksi lama tanpa tanggal agar memakai `createdAt`.
6. Salin isi transaksi template ke item transaksi otomatis.
7. Ubah semua ID menjadi huruf besar, termasuk yang dipakai untuk menunjuk data lain. Aplikasi lama membuat ID berhuruf kecil, sedangkan server hanya menerima huruf besar. ID baru juga harus huruf besar.
8. Cocokkan saldo tiap aset sebelum dan sesudah migrasi. Kalau berbeda, batalkan semuanya.

Nominal lama yang nol atau negatif tidak memenuhi aturan baru. Migrasi harus mendeteksinya dan menampilkannya, bukan menghapusnya diam-diam.

## Penghapusan akun

Akun Supabase dihapus lebih dulu, lalu datanya setelah token terakhir pasti kedaluwarsa. Alasannya ada di [kontrak API](api-sync.md#hapus-akun). Penanda bahwa penghapusan sudah dimulai perlu kolom tambahan, yang dibuat bersama fitur ini.

Data dihapus dari tabel paling bawah: `applied_mutations`, `transactions`, `recurring_items`, `recurring_groups`, `budgets`, `categories`, `assets`, lalu `users`. Proses ini harus aman diulang kalau berhenti di tengah.
