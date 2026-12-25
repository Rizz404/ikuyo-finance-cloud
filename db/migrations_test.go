package db_test

import (
	"context"
	"database/sql"
	"testing"

	"github.com/Rizz404/ikuyo-finance-cloud/internal/pgtest"
)

func TestMigrationsUpDownUp(t *testing.T) {
	dsn, stop, err := pgtest.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := stop(); err != nil {
			t.Error(err)
		}
	})

	migrator, db, err := pgtest.Migrator(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()

	if got := objects(t, db); got != (counts{}) {
		t.Fatalf("database harus kosong: %+v", got)
	}
	full := counts{Tables: 9, Domains: 2}

	if _, err := migrator.Up(ctx); err != nil {
		t.Fatalf("up: %v", err)
	}
	if got := objects(t, db); got != full {
		t.Fatalf("setelah up: %+v", got)
	}

	if _, err := migrator.DownTo(ctx, 0); err != nil {
		t.Fatalf("down: %v", err)
	}
	if got := objects(t, db); got != (counts{}) {
		t.Fatalf("down menyisakan objek: %+v", got)
	}

	if _, err := migrator.Up(ctx); err != nil {
		t.Fatalf("up kedua: %v", err)
	}
	if got := objects(t, db); got != full {
		t.Fatalf("setelah up kedua: %+v", got)
	}
}

type counts struct{ Tables, Domains int }

func objects(t *testing.T, db *sql.DB) counts {
	t.Helper()
	var c counts
	err := db.QueryRow(`
		SELECT
		  (SELECT count(*) FROM pg_tables
		    WHERE schemaname = 'public' AND tablename <> 'goose_db_version'),
		  (SELECT count(*) FROM pg_type t JOIN pg_namespace n ON n.oid = t.typnamespace
		    WHERE n.nspname = 'public' AND t.typtype = 'd')`).Scan(&c.Tables, &c.Domains)
	if err != nil {
		t.Fatal(err)
	}
	return c
}
