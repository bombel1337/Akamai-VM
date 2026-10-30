package akm

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// apiKey is a caller's key as the request path sees it.
type apiKey struct {
	ID         int64
	Name       string
	RatePerMin int
	Revoked    bool
}

// keyStore holds every key in memory (looked up by the secret's hash on each request, no database call) and the
// per-minute counters of the rate limit.
type keyStore struct {
	pool   *pgxpool.Pool
	mu     sync.Mutex
	byHash map[string]apiKey
	// rate limit: calls in the current minute per key
	minute int64
	count  map[int64]int
	used   map[int64]time.Time // last use, flushed to the table every 30 s
}

func newKeyStore(pool *pgxpool.Pool) *keyStore {
	return &keyStore{pool: pool, byHash: map[string]apiKey{}, count: map[int64]int{}, used: map[int64]time.Time{}}
}

func hashSecret(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

func (k *keyStore) reload(ctx context.Context) error {
	rows, err := k.pool.Query(ctx, `SELECT id, name, hash, rate_per_min, revoked_at IS NOT NULL FROM api_keys`)
	if err != nil {
		return err
	}
	defer rows.Close()
	m := map[string]apiKey{}
	for rows.Next() {
		var a apiKey
		var h string
		if err := rows.Scan(&a.ID, &a.Name, &h, &a.RatePerMin, &a.Revoked); err != nil {
			return err
		}
		m[h] = a
	}
	if err := rows.Err(); err != nil {
		return err
	}
	k.mu.Lock()
	k.byHash = m
	k.mu.Unlock()
	return nil
}

// run reloads the keys every minute (a key edited in another process shows up) and writes last-use times.
func (k *keyStore) run(ctx context.Context) {
	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	n := 0
	for {
		select {
		case <-ctx.Done():
			k.flushUsed(context.Background())
			return
		case <-tick.C:
		}
		k.flushUsed(ctx)
		if n++; n%2 == 0 {
			_ = k.reload(ctx)
		}
	}
}

func (k *keyStore) flushUsed(ctx context.Context) {
	k.mu.Lock()
	used := k.used
	k.used = map[int64]time.Time{}
	k.mu.Unlock()
	for id, at := range used {
		k.pool.Exec(ctx, `UPDATE api_keys SET last_used_at=$2 WHERE id=$1`, id, at)
	}
}

// authStatus is why a request was refused.
type authStatus int

const (
	authOK authStatus = iota
	authMissing
	authBad
	authRevoked
	authLimited
)

// check authenticates a caller request. A nil key with authOK is a local call allowed without one. Only
// metered calls count against the key's rate limit (a report about a call must not be refused by it).
func (k *keyStore) check(r *http.Request, allowLocal, metered bool) (*apiKey, authStatus) {
	secret := strings.TrimSpace(r.Header.Get("X-Akm-Key"))
	if secret == "" {
		// the app's existing key, which it already sends to gofast
		secret = strings.TrimSpace(r.Header.Get("x-api-key"))
	}
	if secret == "" {
		if a := r.Header.Get("Authorization"); strings.HasPrefix(a, "Bearer ") {
			secret = strings.TrimSpace(strings.TrimPrefix(a, "Bearer "))
		}
	}
	if secret == "" {
		if allowLocal && isLocal(r) {
			return nil, authOK
		}
		return nil, authMissing
	}
	h := hashSecret(secret)
	now := time.Now()
	k.mu.Lock()
	defer k.mu.Unlock()
	a, ok := k.byHash[h]
	switch {
	case !ok:
		return nil, authBad
	case a.Revoked:
		return nil, authRevoked
	}
	k.used[a.ID] = now
	if !metered {
		return &a, authOK
	}
	if m := now.Unix() / 60; m != k.minute {
		k.minute, k.count = m, map[int64]int{}
	}
	if a.RatePerMin > 0 && k.count[a.ID] >= a.RatePerMin {
		return &a, authLimited
	}
	k.count[a.ID]++
	return &a, authOK
}

// isLocal is a request made on this machine itself, not through the reverse proxy (Caddy adds X-Forwarded-For).
func isLocal(r *http.Request) bool {
	if r.Header.Get("X-Forwarded-For") != "" {
		return false
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// clientIP is the caller's address as Caddy saw it.
func clientIP(r *http.Request) string {
	if f := r.Header.Get("X-Forwarded-For"); f != "" {
		ip, _, _ := strings.Cut(f, ",")
		return strings.TrimSpace(ip)
	}
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	return host
}

// newSecret makes a key's secret: "akm_" + 32 random bytes, URL-safe.
func newSecret() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return "akm_" + base64.RawURLEncoding.EncodeToString(b[:]), nil
}
