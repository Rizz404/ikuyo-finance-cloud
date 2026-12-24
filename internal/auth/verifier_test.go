package auth

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"

	"github.com/Rizz404/ikuyo-finance-cloud/internal/authtest"
)

type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func setup(t *testing.T) (*authtest.Project, *Verifier, *clock) {
	t.Helper()
	p := authtest.New()
	t.Cleanup(p.Close)
	p.AddKey("k1")
	v := NewVerifier(p.Issuer, slog.New(slog.DiscardHandler))
	// Hanya cache kunci yang memakai jam palsu; exp tetap dinilai dengan jam asli.
	c := &clock{now: time.Now()}
	v.keys.now = c.Now
	return p, v, c
}

func verify(v *Verifier, token string) error {
	_, err := v.Verify(context.Background(), token)
	return err
}

func TestValidToken(t *testing.T) {
	p, v, _ := setup(t)
	sub := uuid.New()

	got, err := v.Verify(context.Background(), p.Token("k1", p.Claims(sub.String())))
	if err != nil {
		t.Fatal(err)
	}
	if got != sub {
		t.Fatalf("sub = %s, mau %s", got, sub)
	}

	claims := p.Claims(sub.String())
	claims["aud"] = []string{"lain", "authenticated"}
	if err := verify(v, p.Token("k1", claims)); err != nil {
		t.Fatalf("aud berupa daftar harus diterima: %v", err)
	}
}

func TestRejectedTokens(t *testing.T) {
	p, v, _ := setup(t)
	sub := uuid.NewString()
	with := func(key string, value any) string {
		claims := p.Claims(sub)
		if value == nil {
			delete(claims, key)
		} else {
			claims[key] = value
		}
		return p.Token("k1", claims)
	}

	valid := p.Token("k1", p.Claims(sub))
	parts := strings.Split(valid, ".")
	other := strings.Split(p.Token("k1", p.Claims(uuid.NewString())), ".")

	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	// Serangan klasik: HS256 memakai kunci publik sebagai secret.
	published, err := v.keys.get(context.Background(), "k1")
	if err != nil {
		t.Fatal(err)
	}
	publicDER, err := x509.MarshalPKIXPublicKey(published)
	if err != nil {
		t.Fatal(err)
	}

	cases := map[string]string{
		"tanda tangan kunci lain": authtest.Sign(jwt.SigningMethodES256, authtest.NewKey(), "k1", p.Claims(sub)),
		"payload diganti":         parts[0] + "." + other[1] + "." + parts[2],
		"tanda tangan dibuang":    parts[0] + "." + parts[1] + ".",
		"kedaluwarsa":             with("exp", time.Now().Add(-time.Minute).Unix()),
		"tanpa exp":               with("exp", nil),
		"iss salah":               with("iss", "https://lain.supabase.co/auth/v1"),
		"tanpa iss":               with("iss", nil),
		"aud salah":               with("aud", "anon"),
		"tanpa aud":               with("aud", nil),
		"tanpa sub":               with("sub", nil),
		"sub bukan uuid":          with("sub", "admin"),
		"sub uuid nol":            with("sub", uuid.Nil.String()),
		"alg HS256":               authtest.Sign(jwt.SigningMethodHS256, publicDER, "k1", p.Claims(sub)),
		"alg RS256":               authtest.Sign(jwt.SigningMethodRS256, rsaKey, "k1", p.Claims(sub)),
		"alg none":                base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none","kid":"k1"}`)) + "." + parts[1] + ".",
		"kid tidak dikenal":       authtest.Sign(jwt.SigningMethodES256, authtest.NewKey(), "asing", p.Claims(sub)),
		"tanpa kid":               authtest.Sign(jwt.SigningMethodES256, authtest.NewKey(), "", p.Claims(sub)),
		"bukan jwt":               "abc.def",
	}
	for name, token := range cases {
		t.Run(name, func(t *testing.T) {
			err := verify(v, token)
			if err == nil {
				t.Fatal("harus ditolak")
			}
			if errors.Is(err, ErrKeysUnavailable) {
				t.Fatalf("harus ditolak sebagai token tidak sah, bukan gangguan JWKS: %v", err)
			}
		})
	}
}

func TestKeysAreCached(t *testing.T) {
	p, v, c := setup(t)
	token := p.Token("k1", p.Claims(uuid.NewString()))

	for range 5 {
		if err := verify(v, token); err != nil {
			t.Fatal(err)
		}
	}
	if n := p.Fetches(); n != 1 {
		t.Fatalf("fetch = %d, mau 1", n)
	}

	// kid acak tidak boleh membuat server membanjiri JWKS.
	c.Advance(minRefresh)
	forged := authtest.Sign(jwt.SigningMethodES256, authtest.NewKey(), "asing", p.Claims(uuid.NewString()))
	for range 20 {
		if verify(v, forged) == nil {
			t.Fatal("harus ditolak")
		}
	}
	if n := p.Fetches(); n != 2 {
		t.Fatalf("fetch = %d, mau 2", n)
	}
}

func TestKeyRotation(t *testing.T) {
	p, v, c := setup(t)
	old := p.Token("k1", p.Claims(uuid.NewString()))
	if err := verify(v, old); err != nil {
		t.Fatal(err)
	}

	p.AddKey("k2")
	current := p.Token("k2", p.Claims(uuid.NewString()))
	c.Advance(minRefresh)

	// Semua request yang bersamaan harus diterima dengan satu pengambilan JWKS.
	var wg sync.WaitGroup
	errs := make(chan error, 20)
	for range 20 {
		wg.Go(func() { errs <- verify(v, current) })
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("token kunci baru ditolak: %v", err)
		}
	}
	if n := p.Fetches(); n != 2 {
		t.Fatalf("fetch = %d, mau 2", n)
	}
	if err := verify(v, old); err != nil {
		t.Fatalf("kunci lama masih diterbitkan, harus diterima: %v", err)
	}

	p.RemoveKey("k1")
	c.Advance(keyTTL)
	if verify(v, old) == nil {
		t.Fatal("kunci yang dicabut harus ditolak setelah TTL")
	}
	if err := verify(v, current); err != nil {
		t.Fatal(err)
	}
}

func TestNonJWKSResponseKeepsKeys(t *testing.T) {
	p, v, c := setup(t)
	token := p.Token("k1", p.Claims(uuid.NewString()))
	if err := verify(v, token); err != nil {
		t.Fatal(err)
	}

	wrong := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"message":"bukan jwks"}`))
	}))
	t.Cleanup(wrong.Close)
	v.keys.url = wrong.URL
	c.Advance(keyTTL)

	if err := verify(v, token); err != nil {
		t.Fatalf("kunci lama harus tetap dipakai: %v", err)
	}
}

func TestSlowFetchDoesNotBlockKnownKeys(t *testing.T) {
	p, v, c := setup(t)
	token := p.Token("k1", p.Claims(uuid.NewString()))
	if err := verify(v, token); err != nil {
		t.Fatal(err)
	}

	entered, release := make(chan struct{}), make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(entered)
		<-release
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(slow.Close)
	v.keys.url = slow.URL
	c.Advance(minRefresh)

	done := make(chan error)
	go func() {
		done <- verify(v, authtest.Sign(jwt.SigningMethodES256, authtest.NewKey(), "asing", p.Claims(uuid.NewString())))
	}()
	<-entered

	valid := make(chan error, 1)
	go func() { valid <- verify(v, token) }()
	select {
	case err := <-valid:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("token sah ikut menunggu fetch")
	}

	close(release)
	if err := <-done; err == nil {
		t.Fatal("kid asing harus ditolak")
	}
}

func TestJWKSDown(t *testing.T) {
	p, v, c := setup(t)
	token := p.Token("k1", p.Claims(uuid.NewString()))

	p.SetFailing(true)
	if err := verify(v, token); !errors.Is(err, ErrKeysUnavailable) {
		t.Fatalf("err = %v, mau ErrKeysUnavailable", err)
	}

	p.SetFailing(false)
	c.Advance(minRefresh)
	if err := verify(v, token); err != nil {
		t.Fatalf("harus pulih: %v", err)
	}

	p.SetFailing(true)
	c.Advance(keyTTL)
	if err := verify(v, token); err != nil {
		t.Fatalf("kunci lama harus tetap dipakai saat JWKS gagal: %v", err)
	}
}
