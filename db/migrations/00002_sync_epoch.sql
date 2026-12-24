-- +goose Up
-- Penanda versi database. Diganti setiap kali database dipulihkan dari backup,
-- karena nomor revisi setelah itu bisa terpakai ulang.
CREATE TABLE sync_epoch (
  singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
  id        uuid NOT NULL DEFAULT gen_random_uuid()
);

INSERT INTO sync_epoch DEFAULT VALUES;

-- +goose Down
DROP TABLE sync_epoch;
