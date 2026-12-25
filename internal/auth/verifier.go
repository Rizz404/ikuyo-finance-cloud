// Package auth memverifikasi access token Supabase.
package auth

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

const audience = "authenticated"

// ErrKeysUnavailable berarti kunci publik tidak bisa diambil, sehingga token
// belum bisa dinilai sah atau tidak.
var ErrKeysUnavailable = errors.New("jwks tidak bisa diambil")

type Verifier struct {
	keys   *keyCache
	parser *jwt.Parser
}

func NewVerifier(issuer string, logger *slog.Logger) *Verifier {
	return &Verifier{
		keys: &keyCache{
			url:    issuer + "/.well-known/jwks.json",
			logger: logger,
			client: &http.Client{
				Timeout: 5 * time.Second,
				CheckRedirect: func(*http.Request, []*http.Request) error {
					return http.ErrUseLastResponse
				},
			},
			now: time.Now,
		},
		parser: jwt.NewParser(
			jwt.WithValidMethods([]string{jwt.SigningMethodES256.Alg()}),
			jwt.WithIssuer(issuer),
			jwt.WithAudience(audience),
			jwt.WithExpirationRequired(),
		),
	}
}

// Verify mengembalikan ID pengguna dari "sub".
func (v *Verifier) Verify(ctx context.Context, token string) (uuid.UUID, error) {
	var claims jwt.RegisteredClaims
	_, err := v.parser.ParseWithClaims(token, &claims, func(t *jwt.Token) (any, error) {
		kid, _ := t.Header["kid"].(string)
		if kid == "" {
			return nil, errors.New("token tanpa kid")
		}
		return v.keys.get(ctx, kid)
	})
	if err != nil {
		return uuid.Nil, err
	}
	id, err := uuid.Parse(claims.Subject)
	if err != nil || id == uuid.Nil {
		return uuid.Nil, errors.New("sub bukan uuid")
	}
	return id, nil
}
