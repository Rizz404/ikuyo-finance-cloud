// Package config membaca konfigurasi server dari environment.
package config

import (
	"errors"
	"net"
	"net/url"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

type Config struct {
	HTTPAddr string
	Database *pgxpool.Config
	// Issuer adalah nilai "iss" token: <SUPABASE_URL>/auth/v1.
	Issuer string
}

// Load memvalidasi semua variabel sekaligus. Pesan error tidak memuat nilainya
// karena DATABASE_URL berisi password.
func Load(getenv func(string) string) (Config, error) {
	var cfg Config
	var errs []error

	cfg.HTTPAddr = getenv("HTTP_ADDR")
	if cfg.HTTPAddr == "" {
		cfg.HTTPAddr = "127.0.0.1:8080"
	}
	if _, port, err := net.SplitHostPort(cfg.HTTPAddr); err != nil {
		errs = append(errs, errors.New("HTTP_ADDR harus berbentuk host:port"))
	} else if _, err := strconv.ParseUint(port, 10, 16); err != nil {
		errs = append(errs, errors.New("HTTP_ADDR memakai port yang tidak valid"))
	}

	if dsn := getenv("DATABASE_URL"); dsn == "" {
		errs = append(errs, errors.New("DATABASE_URL wajib diisi"))
	} else if db, err := pgxpool.ParseConfig(dsn); err != nil {
		errs = append(errs, errors.New("DATABASE_URL tidak valid"))
	} else {
		cfg.Database = db
	}

	if raw := getenv("SUPABASE_URL"); raw == "" {
		errs = append(errs, errors.New("SUPABASE_URL wajib diisi"))
	} else if issuer, err := issuerFrom(raw); err != nil {
		errs = append(errs, err)
	} else {
		cfg.Issuer = issuer
	}

	return cfg, errors.Join(errs...)
}

func issuerFrom(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSuffix(raw, "/"))
	if err != nil || u.Host == "" || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return "", errors.New("SUPABASE_URL harus berupa URL project tanpa path, mis. https://abc.supabase.co")
	}
	local := u.Hostname() == "localhost" || net.ParseIP(u.Hostname()).IsLoopback()
	if u.Scheme != "https" && (u.Scheme != "http" || !local) {
		return "", errors.New("SUPABASE_URL wajib https, kecuali untuk localhost")
	}
	return u.Scheme + "://" + u.Host + "/auth/v1", nil
}
