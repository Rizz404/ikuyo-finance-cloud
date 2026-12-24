package auth

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"time"
)

const (
	keyTTL     = 10 * time.Minute // sama dengan cache JWKS di edge Supabase
	minRefresh = 30 * time.Second // jarak minimal antarpengambilan JWKS
)

type keyCache struct {
	url    string
	client *http.Client
	logger *slog.Logger
	now    func() time.Time

	mu        sync.RWMutex // melindungi keys dan fetchedAt
	keys      map[string]*ecdsa.PublicKey
	fetchedAt time.Time

	refresh  sync.Mutex // satu fetch pada satu waktu; melindungi triedAt dan fetchErr
	triedAt  time.Time
	fetchErr error
}

func (c *keyCache) lookup(kid string) (key *ecdsa.PublicKey, fresh bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	key = c.keys[kid]
	return key, key != nil && c.now().Sub(c.fetchedAt) < keyTTL
}

func (c *keyCache) store(keys map[string]*ecdsa.PublicKey, at time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.keys, c.fetchedAt = keys, at
}

// Kunci yang masih segar dipakai tanpa menunggu fetch. Selebihnya menunggu satu
// fetch bersama, jadi request serentak tidak ditolak saat rotasi kunci. Kalau
// JWKS gagal diambil, kunci lama tetap dipakai.
func (c *keyCache) get(ctx context.Context, kid string) (*ecdsa.PublicKey, error) {
	if key, fresh := c.lookup(kid); fresh {
		return key, nil
	}

	c.refresh.Lock()
	defer c.refresh.Unlock()

	// Request lain mungkin sudah mengambilnya selagi menunggu.
	key, fresh := c.lookup(kid)
	if fresh {
		return key, nil
	}
	if now := c.now(); now.Sub(c.triedAt) >= minRefresh {
		c.triedAt = now
		// Client yang memutus request tidak boleh menggagalkan fetch bersama.
		keys, err := c.fetch(context.WithoutCancel(ctx))
		c.fetchErr = err
		switch {
		case err != nil:
			c.logger.Warn("jwks gagal diambil", "error", err.Error())
		case len(keys) == 0:
			c.logger.Warn("jwks tidak memuat kunci ES256")
			fallthrough
		default:
			c.store(keys, now)
		}
		key, _ = c.lookup(kid)
	}
	if key != nil {
		return key, nil
	}
	if c.fetchErr != nil {
		return nil, fmt.Errorf("%w: %w", ErrKeysUnavailable, c.fetchErr)
	}
	return nil, errors.New("kid tidak dikenal")
}

func (c *keyCache) fetch(ctx context.Context) (map[string]*ecdsa.PublicKey, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url, nil)
	if err != nil {
		return nil, err
	}
	res, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("jwks membalas status %d", res.StatusCode)
	}

	var set struct {
		Keys []struct {
			Kid, Kty, Crv, Alg, Use, X, Y string
		}
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&set); err != nil {
		return nil, fmt.Errorf("jwks tidak bisa dibaca: %w", err)
	}
	// Tanpa "keys" berarti bukan JWKS; [] berarti semua kunci memang dicabut.
	if set.Keys == nil {
		return nil, errors.New("respons jwks tidak memuat keys")
	}

	keys := make(map[string]*ecdsa.PublicKey, len(set.Keys))
	for _, k := range set.Keys {
		if k.Kid == "" || k.Kty != "EC" || k.Crv != "P-256" ||
			(k.Alg != "" && k.Alg != "ES256") || (k.Use != "" && k.Use != "sig") {
			continue
		}
		x, errX := base64.RawURLEncoding.DecodeString(k.X)
		y, errY := base64.RawURLEncoding.DecodeString(k.Y)
		if errX != nil || errY != nil || len(x) != 32 || len(y) != 32 {
			continue
		}
		point := append(append([]byte{4}, x...), y...)
		pub, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), point)
		if err != nil {
			continue
		}
		keys[k.Kid] = pub
	}
	return keys, nil
}
