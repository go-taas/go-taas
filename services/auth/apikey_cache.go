package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	goredis "github.com/redis/go-redis/v9"
)

// keyVerdict is the positive verification result cached in Redis, keyed
// by the key digest. It never contains the plaintext key.
type keyVerdict struct {
	OrganizationID string `json:"organization_id"`
	KeyID          string `json:"key_id"`
	Role           string `json:"role"`
	// RateLimitRPM/TPM are the key's rate limits (feature #11, AD1);
	// 0 = unlimited. Carried so the gateway gets them from the cache
	// without a DB hit per request.
	RateLimitRPM int64 `json:"rate_limit_rpm"`
	RateLimitTPM int64 `json:"rate_limit_tpm"`
	// MaxConcurrentRequests is the org's in-flight request cap; 0 =
	// unlimited (feature #51, design D3). Carried so the gateway
	// enforces it from the cache without a DB hit per request.
	MaxConcurrentRequests int64 `json:"max_concurrent_requests"`
	// MaxOutputTokensPerRequest is the org's per-request output token
	// cap; 0 = unlimited (feature #51, design D3).
	MaxOutputTokensPerRequest int64 `json:"max_output_tokens_per_request"`
	// MaxTokensPerMinute is the effective (minimum of the organization,
	// project, user and member tiers) rolling-minute token budget; 0 =
	// unlimited. Enforced by the Redis admission controller.
	MaxTokensPerMinute int64 `json:"max_tokens_per_minute"`
	// MaxInputTokens is the effective per-request prompt token cap; 0 =
	// unlimited.
	MaxInputTokens int64 `json:"max_input_tokens"`
	// Models is the key's model allow-list (feature #46, AD2): empty or
	// nil = all org-granted models. Carried so the data plane enforces
	// the scope from the cache without a DB hit per request, on both
	// the cache-hit and cache-miss paths.
	Models []string `json:"models,omitempty"`
	// OwnerUserID is the key's personal owner ("" for a shared key). It
	// rides the verdict so the data plane can attribute usage without a
	// database read per request.
	OwnerUserID string `json:"owner_user_id,omitempty"`
	// ProjectID is the key's project ("" when unassigned).
	ProjectID string `json:"project_id,omitempty"`
	// IsSystem marks the synthetic load-test credential, which skips the
	// funds gate: it exists to generate traffic, not to spend a tenant's
	// balance (feature #20, AD11).
	IsSystem bool `json:"is_system,omitempty"`
}

// cacheKeyPrefix namespaces the API-key verdict entries in Redis. The
// version suffix is bumped whenever the verdict gains a field a decision
// depends on: an entry written by an older build would otherwise decode
// with a zero value (e.g. is_system=false) and change behaviour. A fresh
// prefix makes the upgrade a cold cache instead of a misread.
const cacheKeyPrefix = "taas:auth:apikey:v4:"

// cacheKey returns the Redis key of a digest's verdict entry.
func cacheKey(digest string) string { return cacheKeyPrefix + digest }

// verdictCache is the positive cache consulted by VerifyAPIKey. Only
// positive verdicts are cached in v1; negative caching of unknown keys
// is deferred (see the architecture doc, Section 12).
type verdictCache interface {
	Get(ctx context.Context, digest string) (*keyVerdict, error)
	Set(ctx context.Context, digest string, v *keyVerdict, ttl time.Duration) error
	Delete(ctx context.Context, digest string) error
}

// redisVerdictCache implements verdictCache on Redis. A nil client fails
// closed: every operation errors so verification never silently
// succeeds.
type redisVerdictCache struct {
	client *goredis.Client
	ttl    time.Duration
}

// newRedisVerdictCache wraps the shared Redis client.
func newRedisVerdictCache(client *goredis.Client, ttl time.Duration) *redisVerdictCache {
	return &redisVerdictCache{client: client, ttl: ttl}
}

// Get returns the cached verdict, or nil on cache miss.
func (c *redisVerdictCache) Get(ctx context.Context, digest string) (*keyVerdict, error) {
	if c.client == nil {
		return nil, fmt.Errorf("auth: redis client unavailable")
	}
	raw, err := c.client.Get(ctx, cacheKey(digest)).Result()
	if err != nil {
		if errors.Is(err, goredis.Nil) {
			return nil, nil // cache miss
		}
		return nil, err
	}
	var v keyVerdict
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		return nil, err
	}
	return &v, nil
}

// Set caches a verdict with the configured TTL.
func (c *redisVerdictCache) Set(ctx context.Context, digest string, v *keyVerdict, _ time.Duration) error {
	if c.client == nil {
		return fmt.Errorf("auth: redis client unavailable")
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return c.client.Set(ctx, cacheKey(digest), raw, c.ttl).Err()
}

// Delete removes the verdict entry (revoke-time invalidation).
func (c *redisVerdictCache) Delete(ctx context.Context, digest string) error {
	if c.client == nil {
		return fmt.Errorf("auth: redis client unavailable")
	}
	return c.client.Del(ctx, cacheKey(digest)).Err()
}

// fakeVerdictCache is the in-memory verdict cache used by unit tests.
type fakeVerdictCache struct {
	mu      sync.Mutex
	entries map[string]fakeEntry
}

type fakeEntry struct {
	verdict  *keyVerdict
	deadline time.Time
}

func newFakeVerdictCache() *fakeVerdictCache {
	return &fakeVerdictCache{entries: map[string]fakeEntry{}}
}

// Get returns the cached verdict, or nil on miss or expiry.
func (c *fakeVerdictCache) Get(_ context.Context, digest string) (*keyVerdict, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[digest]
	if !ok || time.Now().After(e.deadline) {
		return nil, nil
	}
	return e.verdict, nil
}

// Set caches a verdict with the given TTL.
func (c *fakeVerdictCache) Set(_ context.Context, digest string, v *keyVerdict, ttl time.Duration) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries[digest] = fakeEntry{verdict: v, deadline: time.Now().Add(ttl)}
	return nil
}

// Delete removes the verdict entry.
func (c *fakeVerdictCache) Delete(_ context.Context, digest string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.entries, digest)
	return nil
}
