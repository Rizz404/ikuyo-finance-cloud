// Package pgtest menjalankan cluster PostgreSQL sementara untuk test. Server
// PostgreSQL lain di mesin ini tidak disentuh.
package pgtest

import (
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
)

// Start membuat cluster baru yang hanya mendengar di 127.0.0.1 dengan port acak.
// stop mematikan server dan menghapus seluruh datanya.
func Start() (dsn string, stop func() error, err error) {
	bin := os.Getenv("PG_BIN")
	if bin == "" && runtime.GOOS == "windows" {
		bin = `C:\Program Files\PostgreSQL\17\bin`
	}
	command := func(name string, args ...string) *exec.Cmd {
		if bin != "" {
			name = filepath.Join(bin, name)
		}
		return exec.Command(name, args...)
	}

	dir, err := os.MkdirTemp("", "ikuyo-pgtest-*")
	if err != nil {
		return "", nil, err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.RemoveAll(dir))
		}
	}()

	password := rand.Text()
	passwordFile := filepath.Join(dir, "password")
	if err := os.WriteFile(passwordFile, []byte(password), 0o600); err != nil {
		return "", nil, err
	}
	data := filepath.Join(dir, "data")
	out, err := command("initdb", "-D", data, "-U", "postgres", "--pwfile", passwordFile,
		"--auth=scram-sha-256", "--encoding=UTF8", "--locale=C", "--no-sync").CombinedOutput()
	if err != nil {
		return "", nil, fmt.Errorf("initdb: %w: %s", err, out)
	}

	port, err := freePort()
	if err != nil {
		return "", nil, err
	}
	logFile := filepath.Join(dir, "postgres.log")
	options := fmt.Sprintf("-p %d -c listen_addresses=127.0.0.1 -c fsync=off", port)
	// Output tidak dialirkan lewat pipe: di Windows proses postgres ikut
	// memegangnya sehingga Run tidak pernah selesai.
	if err := command("pg_ctl", "start", "-w", "-D", data, "-l", logFile, "-o", options).Run(); err != nil {
		log, _ := os.ReadFile(logFile)
		return "", nil, fmt.Errorf("pg_ctl start: %w: %s", err, log)
	}

	stop = func() error {
		stopErr := command("pg_ctl", "stop", "-w", "-D", data, "-m", "fast").Run()
		return errors.Join(stopErr, os.RemoveAll(dir))
	}
	dsn = fmt.Sprintf("postgres://postgres:%s@127.0.0.1:%d/postgres?sslmode=disable", password, port)
	return dsn, stop, nil
}

// Migrator menjalankan file di db/migrations terhadap dsn.
func Migrator(dsn string) (*goose.Provider, *sql.DB, error) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		return nil, nil, errors.New("lokasi repo tidak diketahui")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return nil, nil, err
	}
	migrations := os.DirFS(filepath.Join(filepath.Dir(file), "..", "..", "db", "migrations"))
	provider, err := goose.NewProvider(goose.DialectPostgres, db, migrations)
	if err != nil {
		return nil, nil, errors.Join(err, db.Close())
	}
	return provider, db, nil
}

func freePort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	port := ln.Addr().(*net.TCPAddr).Port
	return port, ln.Close()
}
