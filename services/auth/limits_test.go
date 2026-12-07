package auth

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	goredis "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	apierrors "github.com/go-taas/go-taas/pkg/errors"
	"github.com/go-taas/go-taas/services/tenancy"
)

// newTestLimiter wires a redis limiter on a throwaway miniredis.
func newTestLimiter(t *testing.T) (*redisLimiter, *miniredis.Miniredis) {
	t.Helper()
	mr := miniredis.RunT(t)
	client := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	return newRedisLimiter(client), mr
}

func testAdmission(id string) admissionRequest {
	return admissionRequest{
		RequestID:    id,
		Organization: "org-a",
		Project:      "proj-a",
		User:         "user-a",
		Key:          "key-a",
		Limits: dataPlaneLimits{
			MaxConcurrentRequests: 2,
		},
		InputTokens: 30,
		MaxOutput:   30,
	}
}

// TestLimiterConcurrencyLease proves the in-flight cap: the N+1th request is
// denied, and settling one request frees exactly one slot.
func TestLimiterConcurrencyLease(t *testing.T) {
	limiter, _ := newTestLimiter(t)
	ctx := context.Background()

	for i := 0; i < 2; i++ {
		d, err := limiter.Admit(ctx, testAdmission("req-"+string(rune('1'+i))))
		require.NoError(t, err)
		require.True(t, d.Allowed, "request %d must be admitted", i)
	}
	d, err := limiter.Admit(ctx, testAdmission("req-3"))
	require.NoError(t, err)
	assert.False(t, d.Allowed)
	assert.Equal(t, apierrors.CodeQuotaConcurrencyExceeded, d.Code)

	require.NoError(t, limiter.Settle(ctx, "req-1", 0))
	d, err = limiter.Admit(ctx, testAdmission("req-4"))
	require.NoError(t, err)
	assert.True(t, d.Allowed, "the released slot must be reusable")
}

// TestLimiterTokenBudget proves the rolling-minute reservation: a second
// request that does not fit is denied, and reconciliation to the smaller
// actual usage gives the difference back.
func TestLimiterTokenBudget(t *testing.T) {
	limiter, _ := newTestLimiter(t)
	ctx := context.Background()
	req := testAdmission("req-1")
	req.Limits = dataPlaneLimits{MaxTokensPerMinute: 100}

	first := req
	first.RequestID = "req-1"
	d, err := limiter.Admit(ctx, first)
	require.NoError(t, err)
	require.True(t, d.Allowed)

	second := req
	second.RequestID = "req-2"
	d, err = limiter.Admit(ctx, second)
	require.NoError(t, err)
	assert.False(t, d.Allowed, "2 x 60 reserved tokens exceeds a 100 TPM budget")
	assert.Equal(t, apierrors.CodeRateLimitExceeded, d.Code)

	// The first request really used 40 tokens: give 20 back and the next
	// request fits.
	require.NoError(t, limiter.Settle(ctx, "req-1", 40))
	third := req
	third.RequestID = "req-3"
	d, err = limiter.Admit(ctx, third)
	require.NoError(t, err)
	assert.True(t, d.Allowed)
}

// TestLimiterKeyAndTierBothApply proves independent counters: the key's own
// TPM is not relaxed by a larger tier budget.
func TestLimiterKeyAndTierBothApply(t *testing.T) {
	limiter, _ := newTestLimiter(t)
	ctx := context.Background()
	req := testAdmission("req-1")
	req.Limits = dataPlaneLimits{MaxTokensPerMinute: 1000}
	req.KeyTPM = 70

	d, err := limiter.Admit(ctx, req)
	require.NoError(t, err)
	require.True(t, d.Allowed)
	req.RequestID = "req-2"
	req.KeyTPM = 70
	d, err = limiter.Admit(ctx, req)
	require.NoError(t, err)
	assert.False(t, d.Allowed, "the key's 70 TPM must deny a second 60-token request")
}

// TestLimiterInputTokenCap covers the per-request prompt cap: no Redis state is
// needed, the estimate is compared to the effective limit directly.
func TestLimiterInputTokenCap(t *testing.T) {
	limiter, _ := newTestLimiter(t)
	req := testAdmission("req-1")
	req.Limits = dataPlaneLimits{MaxInputTokens: 20}
	req.InputTokens = 21

	d, err := limiter.Admit(context.Background(), req)
	require.NoError(t, err)
	assert.False(t, d.Allowed)
	assert.Equal(t, apierrors.CodeQuotaInputTokensExceeded, d.Code)
}

// TestLimiterFailsClosed: an unreachable Redis with a configured limit must be
// an error, never an implicit allow.
func TestLimiterFailsClosed(t *testing.T) {
	limiter, mr := newTestLimiter(t)
	ctx := context.Background()
	mr.Close()
	_, err := limiter.Admit(ctx, testAdmission("req-1"))
	require.Error(t, err)
}

// TestSettleUnknownRequestIsNoop keeps a duplicated or lost usage event cheap.
func TestSettleUnknownRequestIsNoop(t *testing.T) {
	limiter, _ := newTestLimiter(t)
	assert.NoError(t, limiter.Settle(context.Background(), "never-admitted", 42))
}

// fakeLimiter records admissions and decides by a fixed answer.
type fakeLimiter struct {
	decision admissionDecision
	err      error
	requests []admissionRequest
	settled  []string
}

func (f *fakeLimiter) Admit(_ context.Context, req admissionRequest) (admissionDecision, error) {
	f.requests = append(f.requests, req)
	return f.decision, f.err
}

func (f *fakeLimiter) Settle(_ context.Context, requestID string, _ int64) error {
	f.settled = append(f.settled, requestID)
	return nil
}

// fakeLimitsResolver returns fixed effective limits.
type fakeLimitsResolver struct{ limits dataPlaneLimits }

func (f fakeLimitsResolver) EffectiveQuota(context.Context, string, string, string) (tenancy.EffectiveQuota, error) {
	return tenancy.EffectiveQuota{
		MaxConcurrentRequests: f.limits.MaxConcurrentRequests,
		MaxTokensPerMinute:    f.limits.MaxTokensPerMinute,
		MaxInputTokens:        f.limits.MaxInputTokens,
	}, nil
}

// TestVerifyGatewayKeyAdmission covers the wiring: the resolved limits reach
// the limiter with the request identity and prompt estimate, a denial becomes
// an allowed=false verdict with the quota code, and a per-request reservation
// disables the plugin's local verdict cache.
func TestVerifyGatewayKeyAdmission(t *testing.T) {
	env := newTestService(t)
	env.svc.SetQuotaResolver(fakeLimitsResolver{limits: dataPlaneLimits{
		MaxConcurrentRequests: 2, MaxTokensPerMinute: 500, MaxInputTokens: 64,
	}})
	limiter := &fakeLimiter{decision: admissionDecision{Allowed: true}}
	env.svc.SetDataPlaneLimiter(limiter)
	created, err := env.svc.CreateAPIKey(orgCtx("org-a"), newCreateKeyRequest("admission"))
	require.NoError(t, err)

	resp, err := env.svc.VerifyGatewayKey(context.Background(), gatewayVerify(created.GetApiKey(), "qwen", "req-1"))
	require.NoError(t, err)
	require.True(t, resp.Allowed)
	require.Len(t, limiter.requests, 1)
	got := limiter.requests[0]
	assert.Equal(t, "req-1", got.RequestID)
	assert.EqualValues(t, 64, got.Limits.MaxInputTokens)
	assert.EqualValues(t, 500, got.Limits.MaxTokensPerMinute)
	assert.EqualValues(t, 2, got.Limits.MaxConcurrentRequests)
	assert.EqualValues(t, 40, got.InputTokens, "the gateway estimate reaches the limiter")
	assert.True(t, resp.Reserve, "a limited request must not be cached")

	limiter.decision = admissionDecision{Allowed: false,
		Code: apierrors.CodeQuotaConcurrencyExceeded, Message: "too many"}
	resp, err = env.svc.VerifyGatewayKey(context.Background(), gatewayVerify(created.GetApiKey(), "qwen", "req-2"))
	require.NoError(t, err)
	assert.False(t, resp.Allowed)
	assert.Equal(t, int(apierrors.CodeQuotaConcurrencyExceeded), resp.Code)

	// A limiter error is a platform failure: fail closed with an error, not a
	// verdict the caller could "fix".
	limiter.err = errors.New("redis down")
	_, err = env.svc.VerifyGatewayKey(context.Background(), gatewayVerify(created.GetApiKey(), "qwen", "req-3"))
	require.Error(t, err)

	// Settlement releases the lease by request id.
	require.NoError(t, env.svc.SettleGatewayUsage(context.Background(), usageFor("req-1", 10, 20)))
	assert.Equal(t, []string{"req-1"}, limiter.settled)
}

// TestDataPlaneLeaseTTL is a guard on the documented bound: the lease must
// outlive the longest data-plane request (route timeout 600s).
func TestDataPlaneLeaseTTL(t *testing.T) {
	assert.Greater(t, defaultLeaseTTL, 600*time.Second)
}
