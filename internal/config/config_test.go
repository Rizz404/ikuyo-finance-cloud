package config

import (
	"strings"
	"testing"
)

func env(overrides map[string]string) func(string) string {
	vars := map[string]string{
		"DATABASE_URL": "postgres://u:rahasia@127.0.0.1:5432/db",
		"SUPABASE_URL": "https://abc.supabase.co/",
	}
	for k, v := range overrides {
		vars[k] = v
	}
	return func(k string) string { return vars[k] }
}

func TestLoad(t *testing.T) {
	cfg, err := Load(env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Issuer != "https://abc.supabase.co/auth/v1" || cfg.HTTPAddr != "127.0.0.1:8080" {
		t.Fatalf("issuer=%q addr=%q", cfg.Issuer, cfg.HTTPAddr)
	}

	if _, err := Load(env(map[string]string{"SUPABASE_URL": "http://127.0.0.1:54321"})); err != nil {
		t.Fatalf("http lokal harus boleh: %v", err)
	}
}

func TestLoadRejects(t *testing.T) {
	cases := map[string]map[string]string{
		"tanpa database":       {"DATABASE_URL": ""},
		"database rusak":       {"DATABASE_URL": "postgres://u:rahasia@[salah"},
		"tanpa supabase":       {"SUPABASE_URL": ""},
		"supabase http publik": {"SUPABASE_URL": "http://abc.supabase.co"},
		"supabase berpath":     {"SUPABASE_URL": "https://abc.supabase.co/auth/v1"},
		"addr tanpa port":      {"HTTP_ADDR": "127.0.0.1"},
		"port bukan angka":     {"HTTP_ADDR": "127.0.0.1:abc"},
	}
	for name, vars := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Load(env(vars))
			if err == nil {
				t.Fatal("harus ditolak")
			}
			if strings.Contains(err.Error(), "rahasia") {
				t.Fatalf("password bocor di pesan error: %v", err)
			}
		})
	}
}
