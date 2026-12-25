// Package authtest meniru project Supabase untuk test: kunci ES256 dan server JWKS.
package authtest

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

type Project struct {
	// URL setara dengan SUPABASE_URL.
	URL    string
	Issuer string

	server  *httptest.Server
	mu      sync.Mutex
	keys    map[string]*ecdsa.PrivateKey
	failing bool
	fetches int
}

func New() *Project {
	p := &Project{keys: map[string]*ecdsa.PrivateKey{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /auth/v1/.well-known/jwks.json", p.serveJWKS)
	p.server = httptest.NewServer(mux)
	p.URL = p.server.URL
	p.Issuer = p.URL + "/auth/v1"
	return p
}

func (p *Project) Close() { p.server.Close() }

// AddKey membuat kunci baru dan menerbitkannya di JWKS.
func (p *Project) AddKey(kid string) *ecdsa.PrivateKey {
	key := NewKey()
	p.mu.Lock()
	defer p.mu.Unlock()
	p.keys[kid] = key
	return key
}

func (p *Project) RemoveKey(kid string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.keys, kid)
}

func (p *Project) SetFailing(failing bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.failing = failing
}

func (p *Project) Fetches() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.fetches
}

// Claims berisi klaim sah untuk sub; test mengubahnya sesuai kasus.
func (p *Project) Claims(sub string) jwt.MapClaims {
	return jwt.MapClaims{
		"iss": p.Issuer,
		"aud": "authenticated",
		"sub": sub,
		"exp": time.Now().Add(time.Hour).Unix(),
	}
}

// Token menandatangani klaim dengan kunci terbitan bernama kid.
func (p *Project) Token(kid string, claims jwt.MapClaims) string {
	p.mu.Lock()
	key := p.keys[kid]
	p.mu.Unlock()
	return Sign(jwt.SigningMethodES256, key, kid, claims)
}

func NewKey() *ecdsa.PrivateKey {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		panic(err)
	}
	return key
}

func Sign(method jwt.SigningMethod, key any, kid string, claims jwt.MapClaims) string {
	token := jwt.NewWithClaims(method, claims)
	if kid != "" {
		token.Header["kid"] = kid
	}
	signed, err := token.SignedString(key)
	if err != nil {
		panic(err)
	}
	return signed
}

func (p *Project) serveJWKS(w http.ResponseWriter, _ *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.fetches++
	if p.failing {
		http.Error(w, "gagal", http.StatusInternalServerError)
		return
	}

	keys := []map[string]string{}
	for kid, key := range p.keys {
		point, err := key.PublicKey.Bytes()
		if err != nil {
			panic(err)
		}
		keys = append(keys, map[string]string{
			"kid": kid, "kty": "EC", "crv": "P-256", "alg": "ES256", "use": "sig",
			"x": base64.RawURLEncoding.EncodeToString(point[1:33]),
			"y": base64.RawURLEncoding.EncodeToString(point[33:]),
		})
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"keys": keys})
}
