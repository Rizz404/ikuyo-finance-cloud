-- +goose Up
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

-- +goose Down
DROP TABLE applied_mutations;
DROP TABLE budgets;
DROP TABLE transactions;
DROP TABLE recurring_items;
DROP TABLE recurring_groups;
DROP TABLE categories;
DROP TABLE assets;
DROP TABLE users;
DROP DOMAIN currency_code;
DROP DOMAIN entity_id;
