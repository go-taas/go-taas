package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/tetratelabs/proxy-wasm-go-sdk/proxywasm/types"
)

// TestEstimatePromptTokens pins the conservative byte-based prompt estimate the
// token-per-minute reservation and the input cap are sized from.
func TestEstimatePromptTokens(t *testing.T) {
	cases := []struct {
		name string
		body string
		want int64
	}{
		{"empty", ``, 0},
		{"no prompt", `{"model":"m"}`, 0},
		{"messages", `{"messages":[{"role":"user","content":"hello"}]}`, 2},
		{"system and user", `{"messages":[{"role":"system","content":"be brief"},{"role":"user","content":"hello"}]}`, 5},
		{"multimodal array", `{"messages":[{"role":"user","content":[{"type":"text","text":"hello"}]}]}`, 2},
		{"completion prompt", `{"prompt":"hello world"}`, 4},
	}
	for _, tc := range cases {
		assert.Equal(t, tc.want, estimatePromptTokens(tc.body), tc.name)
	}
}

// TestVerifyPayloadCarriesInputEstimate proves the control plane receives the
// prompt estimate: without it the input-token cap and the TPM reservation
// would be sized from nothing.
func TestVerifyPayloadCarriesInputEstimate(t *testing.T) {
	host, reset := newHost(t, pluginConfigJSON(""))
	defer reset()
	id := host.InitializeHttpContext()

	body := `{"model":"m","messages":[{"role":"user","content":"hello hello hello"}]}`
	host.CallOnRequestHeaders(id, requestHeaders("/v1/chat/completions", "Bearer "+testKey), false)
	host.CallOnRequestBody(id, []byte(body), true)
	callouts := host.GetCalloutAttributesFromContext(id)
	require.Len(t, callouts, 1)
	payload := string(callouts[0].Body)
	assert.Contains(t, payload, `"input_tokens":6`, "17 content bytes => 6 estimated tokens")
}

// TestRejectionMapsQuotaCodes keeps the caller-facing statuses right: quota
// denials must not look like platform outages (503).
func TestRejectionMapsQuotaCodes(t *testing.T) {
	for _, tc := range []struct {
		code    int
		status  int
		errCode string
	}{
		{codeRateLimitExceeded, 429, "rate_limit_exceeded"},
		{codeQuotaConcurrencyLimit, 429, "concurrency_limit_exceeded"},
		{codeQuotaInputTokensLimit, 400, "input_tokens_exceeded"},
		{codeQuotaOutputTokensLimit, 400, "max_tokens_exceeded"},
	} {
		status, _, errCode := rejection(tc.code, "quota")
		assert.Equal(t, tc.status, status, "code %d", tc.code)
		assert.Equal(t, tc.errCode, errCode, "code %d", tc.code)
	}
}

var _ = types.ActionContinue
