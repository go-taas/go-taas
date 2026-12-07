package auth

// Data-plane admission limits (organization / project / user / key).
//
// The three limits this file enforces are cross-request budgets, so they live
// in Redis rather than in the Wasm plugin:
//
//   - max concurrent requests is a lease per scope, released by the usage
//     event (or by its TTL when the request dies without one);
//   - max tokens per minute is a rolling-window reservation, sized from the
//     requested output cap plus the gateway's prompt-token estimate and
//     reconciled to the engine's actual usage at settlement;
//   - max input tokens is a per-request check against the gateway's prompt
//     estimate (the control plane never sees the body).
//
// Redis is authoritative: if it cannot answer and a limit is configured, the
// request is refused (`error` → the gateway fails closed). Billing's funds gate
// may fail open by design (AD4), but a quota cap that silently reads unlimited
// during an outage is not a cap.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	goredis "github.com/redis/go-redis/v9"

	apierrors "github.com/go-taas/go-taas/pkg/errors"
	"github.com/go-taas/go-taas/pkg/logger"
)

const (
	// limitKeyPrefix namespaces the admission counters.
	limitKeyPrefix = "taas:limit:v1:"
	// tokenWindowSeconds is the rolling window of the TPM budget.
	tokenWindowSeconds = 60
	// defaultOutputReserve is the output-token reservation when the body did
	// not carry max_tokens. It matches the billing funds default so the two
	// admissions size the same request the same way.
	defaultOutputReserve = 256
	// defaultLeaseTTL bounds an in-flight concurrency lease. It is longer
	// than the data-plane route timeout (600s) so a slow stream keeps its
	// slot; a request that dies without a usage event frees it at most this
	// many seconds later.
	defaultLeaseTTL = 900 * time.Second
)

// dataPlaneLimits are the resolved caps the admission controller enforces.
// Zero means unlimited for that dimension.
type dataPlaneLimits struct {
	MaxConcurrentRequests int64
	MaxTokensPerMinute    int64
	MaxInputTokens        int64
}

// admissionRequest is one request asking for a slot.
type admissionRequest struct {
	RequestID    string
	Organization string
	Project      string
	User         string
	Key          string
	KeyTPM       int64
	Limits       dataPlaneLimits
	InputTokens  int64 // gateway prompt-token estimate (conservative)
	MaxOutput    int64 // requested/clamped output cap
	LeaseTTL     time.Duration
}

// admissionDecision is the outcome of one admission.
type admissionDecision struct {
	Allowed bool
	Code    apierrors.Code
	Message string
}

// dataPlaneLimiter is the seam: the Redis implementation is the production
// one, tests substitute a fake. A nil limiter disables the feature (no limits
// configured anywhere).
type dataPlaneLimiter interface {
	Admit(ctx context.Context, req admissionRequest) (admissionDecision, error)
	Settle(ctx context.Context, requestID string, actualTokens int64) error
}

// desired reports whether any dimension would enforce something. When false no
// Redis round trip is made and the historical behaviour is preserved.
func (r admissionRequest) desired() bool {
	return r.Limits.MaxConcurrentRequests > 0 || r.Limits.MaxTokensPerMinute > 0 ||
		r.KeyTPM > 0 || r.Limits.MaxInputTokens > 0
}

// SetDataPlaneLimiter injects a limiter (tests, or a future non-Redis
// implementation). Production wiring leaves it nil so the Redis-backed
// limiter is built lazily from the shared components.
func (s *Service) SetDataPlaneLimiter(l dataPlaneLimiter) { s.limiter = l }

// dataPlaneLimiter lazily builds the Redis-backed limiter from the shared
// components. An absent Redis component is an error: if a limit is configured
// the request must fail closed rather than run unaccounted.
func (s *Service) dataPlaneLimiter() (dataPlaneLimiter, error) {
	if s.limiter != nil {
		return s.limiter, nil
	}
	if s.components == nil || s.components.Redis() == nil {
		return nil, apierrors.Newf(apierrors.CodeInternal, "auth: redis component unavailable for admission")
	}
	raw := s.components.Redis().Client()
	client, ok := raw.(*goredis.Client)
	if !ok {
		return nil, apierrors.Newf(apierrors.CodeInternal, "auth: unexpected redis handle type %T", raw)
	}
	s.limiter = newRedisLimiter(client)
	return s.limiter, nil
}

// reservedTokens sizes the TPM reservation: the prompt estimate plus the
// largest completion the request may produce. Actual usage replaces it at
// settlement, so the reservation only has to be an upper bound.
func (r admissionRequest) reservedTokens() int64 {
	out := r.MaxOutput
	if out <= 0 {
		out = defaultOutputReserve
	}
	return r.InputTokens + out
}

// scopeKeys builds the per-scope admission keys for one request. Scopes with a
// zero limit are skipped: an unlimited tier must not create counters.
func (r admissionRequest) concurrencyKeys() ([]string, []int64) {
	var keys []string
	var limits []int64
	if r.Limits.MaxConcurrentRequests > 0 {
		for _, s := range []struct{ name, id string }{
			{"org", r.Organization}, {"project", r.Project}, {"user", r.User},
		} {
			if s.id != "" {
				keys = append(keys, limitKeyPrefix+"conc:"+s.name+":"+s.id)
				limits = append(limits, r.Limits.MaxConcurrentRequests)
			}
		}
	}
	return keys, limits
}

// tokenKeys builds the per-scope TPM keys: the tier budget and the key's own
// budget are separate counters, both of which the request must fit, so the
// effective limit is their minimum without weakening either one.
func (r admissionRequest) tokenKeys(now time.Time) ([]string, []int64) {
	var keys []string
	var limits []int64
	window := now.Unix() / tokenWindowSeconds
	add := func(scope, id string, limit int64) {
		if id == "" || limit <= 0 {
			return
		}
		keys = append(keys, fmt.Sprintf("%stpm:%s:%s:%d", limitKeyPrefix, scope, id, window))
		limits = append(limits, limit)
	}
	add("org", r.Organization, r.Limits.MaxTokensPerMinute)
	add("project", r.Project, r.Limits.MaxTokensPerMinute)
	add("user", r.User, r.Limits.MaxTokensPerMinute)
	add("key", r.Key, r.KeyTPM)
	return keys, limits
}

// admitScript is the atomic admission: it prunes expired leases, checks every
// concurrency scope and every token scope, and only then writes the lease and
// the reservations. A partial write would leak a slot on a denied request.
//
// KEYS: concurrency keys, then TPM keys, then the reservation key.
// ARGV: request id, now, lease ttl, concurrency count, tpm count,
//
//	concurrency limits..., tpm limits..., tpm reservations...,
//	concurrency keys csv, tpm key:reserve csv pairs.
var admitScript = goredis.NewScript(`
local req = ARGV[1]
local now = tonumber(ARGV[2])
local ttl = tonumber(ARGV[3])
local concN = tonumber(ARGV[4])
local tpmN = tonumber(ARGV[5])
for i = 1, concN do
  local key = KEYS[i]
  redis.call('ZREMRANGEBYSCORE', key, '-inf', now)
  local limit = tonumber(ARGV[5 + i])
  if redis.call('ZCARD', key) >= limit then
    return {0, i, 1}
  end
end
local tbase = 5 + concN
local rbase = tbase + tpmN
for i = 1, tpmN do
  local key = KEYS[concN + i]
  local limit = tonumber(ARGV[tbase + i])
  local reserve = tonumber(ARGV[rbase + i])
  local cur = tonumber(redis.call('GET', key) or '0')
  if cur + reserve > limit then
    return {0, concN + i, 2}
  end
end
local rk = KEYS[concN + tpmN + 1]
local specBase = rbase + tpmN
local concCSV = ARGV[specBase + 1]
local tpmCSV = ARGV[specBase + 2]
for i = 1, concN do
  local key = KEYS[i]
  redis.call('ZADD', key, now + ttl, req)
  redis.call('EXPIRE', key, ttl + 60)
end
for i = 1, tpmN do
  local key = KEYS[concN + i]
  local reserve = tonumber(ARGV[rbase + i])
  redis.call('INCRBY', key, reserve)
  redis.call('EXPIRE', key, 120)
end
redis.call('HSET', rk, 'conc', concCSV, 'tpm', tpmCSV)
redis.call('EXPIRE', rk, ttl + 60)
return {1, 0, 0}
`)

// settleScript releases the lease and reconciles the TPM reservations with the
// engine's actual usage. A negative delta gives back what the request did not
// use; a request whose window already expired has nothing to reconcile.
//
// KEYS: reservation key. ARGV: request id, actual tokens.
var settleScript = goredis.NewScript(`
local rk = KEYS[1]
local req = ARGV[1]
local actual = tonumber(ARGV[2])
local conc = redis.call('HGET', rk, 'conc')
local tpm = redis.call('HGET', rk, 'tpm')
if not conc then return 0 end
for key in string.gmatch(conc, '[^|]+') do
  redis.call('ZREM', key, req)
end
if tpm then
  local parts = {}
  for tok in string.gmatch(tpm, '[^|]+') do
    parts[#parts + 1] = tok
  end
  for i = 1, #parts, 2 do
    local key = parts[i]
    local reserved = tonumber(parts[i + 1]) or 0
    if redis.call('EXISTS', key) == 1 then
      redis.call('INCRBY', key, actual - reserved)
    end
  end
end
redis.call('DEL', rk)
return 1
`)

// redisLimiter implements dataPlaneLimiter on the shared Redis client.
type redisLimiter struct {
	client   *goredis.Client
	leaseTTL time.Duration
}

func newRedisLimiter(client *goredis.Client) *redisLimiter {
	return &redisLimiter{client: client, leaseTTL: defaultLeaseTTL}
}

// Admit enforces every configured scope atomically.
func (l *redisLimiter) Admit(ctx context.Context, req admissionRequest) (admissionDecision, error) {
	if !req.desired() {
		return admissionDecision{Allowed: true}, nil
	}
	if req.RequestID == "" {
		req.RequestID = newRequestID()
	}
	ttl := req.LeaseTTL
	if ttl <= 0 {
		ttl = l.leaseTTL
	}
	// The input-token check needs no Redis state: it is a per-request bound.
	if req.Limits.MaxInputTokens > 0 && req.InputTokens > req.Limits.MaxInputTokens {
		return admissionDecision{
			Allowed: false,
			Code:    apierrors.CodeQuotaInputTokensExceeded,
			Message: fmt.Sprintf("prompt exceeds the %d-token input limit", req.Limits.MaxInputTokens),
		}, nil
	}
	concKeys, concLimits := req.concurrencyKeys()
	tpmKeys, tpmLimits := req.tokenKeys(time.Now())
	args := make([]any, 0, 8+len(concLimits)+2*len(tpmLimits)+2)
	args = append(args, req.RequestID, time.Now().Unix(), int64(ttl.Seconds()),
		len(concKeys), len(tpmKeys))
	for _, v := range concLimits {
		args = append(args, v)
	}
	for _, v := range tpmLimits {
		args = append(args, v)
	}
	reserve := req.reservedTokens()
	for range tpmLimits {
		args = append(args, reserve)
	}
	concCSV := strings.Join(concKeys, "|")
	tpmCSV := make([]string, 0, 2*len(tpmKeys))
	for i, key := range tpmKeys {
		tpmCSV = append(tpmCSV, key, fmt.Sprintf("%d", reserve))
		_ = i
	}
	args = append(args, concCSV, strings.Join(tpmCSV, "|"))
	keys := append(append(append([]string{}, concKeys...), tpmKeys...), limitKeyPrefix+"req:"+req.RequestID)
	res, err := admitScript.Run(ctx, l.client, keys, args...).Int64Slice()
	if err != nil {
		return admissionDecision{}, err
	}
	if len(res) >= 2 && res[0] == 1 {
		return admissionDecision{Allowed: true}, nil
	}
	kind := int64(0)
	if len(res) >= 3 {
		kind = res[2]
	}
	switch kind {
	case 2:
		return admissionDecision{
			Allowed: false,
			Code:    apierrors.CodeRateLimitExceeded,
			Message: "token-per-minute limit exceeded",
		}, nil
	default:
		return admissionDecision{
			Allowed: false,
			Code:    apierrors.CodeQuotaConcurrencyExceeded,
			Message: "concurrent request limit exceeded",
		}, nil
	}
}

// Settle releases the request's lease and reconciles its token reservation.
func (l *redisLimiter) Settle(ctx context.Context, requestID string, actualTokens int64) error {
	if requestID == "" {
		return nil
	}
	_, err := settleScript.Run(ctx, l.client, []string{limitKeyPrefix + "req:" + requestID},
		requestID, actualTokens).Result()
	return err
}

// newRequestID returns a random uuid-shaped id for the rare request that
// reaches admission without one (the gateway always sends one).
func newRequestID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("req-%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}

// adjudicate runs the limiter and maps its outcome. A limiter error is a
// platform failure: the caller fails closed rather than admitting an
// unaccounted request.
func (s *Service) adjudicate(ctx context.Context, req admissionRequest) (admissionDecision, error) {
	limiter, err := s.dataPlaneLimiter()
	if err != nil {
		return admissionDecision{}, err
	}
	if limiter == nil {
		return admissionDecision{Allowed: true}, nil
	}
	decision, err := limiter.Admit(ctx, req)
	if err != nil {
		logger.S().Errorw("auth: data-plane admission failed", "request_id", req.RequestID,
			"org", req.Organization, "err", err)
		return admissionDecision{}, apierrors.Wrap(apierrors.CodeInternal, err,
			"auth: admission unavailable")
	}
	return decision, nil
}

// settleUsage is the usage-event half of admission. Best effort: the lease TTL
// is the safety net, so a settlement failure is logged and never fails the
// usage report.
func (s *Service) settleUsage(ctx context.Context, requestID string, tokens int64) {
	limiter, err := s.dataPlaneLimiter()
	if err != nil || limiter == nil {
		return
	}
	if err := limiter.Settle(ctx, requestID, tokens); err != nil {
		logger.S().Warnw("auth: data-plane lease settlement failed", "request_id", requestID, "err", err)
	}
}
