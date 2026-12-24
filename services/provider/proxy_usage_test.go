package provider

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestParseUsageReadsCachedTokensFromPromptDetails(t *testing.T) {
	body := []byte(`{"usage":{"prompt_tokens":2006,"completion_tokens":300,` +
		`"prompt_tokens_details":{"cached_tokens":1920}}}`)

	// PromptTokens stays the gross prompt count; the cached subset is what
	// billing subtracts at pricing time, so the cache hit is billed once.
	assert.Equal(t, meteringUsage{
		PromptTokens:     2006,
		CompletionTokens: 300,
		CachedTokens:     1920,
	}, parseUsage(body))
}

func TestParseUsageNestedCachedTokensNeverExceedPrompt(t *testing.T) {
	body := []byte(`{"usage":{"prompt_tokens":5,"completion_tokens":1,` +
		`"prompt_tokens_details":{"cached_tokens":9}}}`)

	assert.Equal(t, meteringUsage{
		PromptTokens:     5,
		CompletionTokens: 1,
		CachedTokens:     5,
	}, parseUsage(body))
}

func TestParseUsageTopLevelCachedTokensNeverExceedPrompt(t *testing.T) {
	body := []byte(`{"usage":{"prompt_tokens":5,"completion_tokens":1,"cached_tokens":9}}`)

	assert.Equal(t, meteringUsage{
		PromptTokens:     5,
		CompletionTokens: 1,
		CachedTokens:     5,
	}, parseUsage(body))
}

func TestParseUsagePrefersTopLevelCachedTokens(t *testing.T) {
	body := []byte(`{"usage":{"prompt_tokens":10,"completion_tokens":5,"cached_tokens":4,` +
		`"reasoning_tokens":2,"prompt_tokens_details":{"cached_tokens":9}}}`)

	assert.Equal(t, meteringUsage{
		PromptTokens:     10,
		CompletionTokens: 5,
		CachedTokens:     4,
		ReasoningTokens:  2,
	}, parseUsage(body))
}

func TestParseUsageTopLevelZeroCachedTokensIsKept(t *testing.T) {
	body := []byte(`{"usage":{"prompt_tokens":10,"completion_tokens":5,"cached_tokens":0,` +
		`"prompt_tokens_details":{"cached_tokens":9}}}`)

	got := parseUsage(body)
	assert.Equal(t, int64(0), got.CachedTokens)
	assert.Equal(t, int64(10), got.PromptTokens)
}

func TestParseUsageTopLevelNullCachedTokensIsKept(t *testing.T) {
	// A present-but-null top-level key counts as zero cache hits, like the
	// gateway plugin: the nested count is not used and the prompt is untouched.
	body := []byte(`{"usage":{"prompt_tokens":10,"completion_tokens":5,"cached_tokens":null,` +
		`"prompt_tokens_details":{"cached_tokens":9}}}`)

	got := parseUsage(body)
	assert.Equal(t, int64(0), got.CachedTokens)
	assert.Equal(t, int64(10), got.PromptTokens)
	assert.Equal(t, int64(5), got.CompletionTokens)
}

func TestParseUsageInvalidPromptDetailsKeepTopLevelUsage(t *testing.T) {
	body := []byte(`{"usage":{"prompt_tokens":10,"completion_tokens":5,"cached_tokens":4,` +
		`"prompt_tokens_details":{"cached_tokens":"many"}}}`)

	assert.Equal(t, meteringUsage{
		PromptTokens:     10,
		CompletionTokens: 5,
		CachedTokens:     4,
	}, parseUsage(body))
}

func TestParseUsageInvalidPromptDetailsWithoutTopLevelAreIgnored(t *testing.T) {
	body := []byte(`{"usage":{"prompt_tokens":10,"completion_tokens":5,` +
		`"prompt_tokens_details":"n/a"}}`)

	assert.Equal(t, meteringUsage{
		PromptTokens:     10,
		CompletionTokens: 5,
	}, parseUsage(body))
}

func TestParseUsageMalformedBodyYieldsZeros(t *testing.T) {
	assert.Equal(t, meteringUsage{}, parseUsage([]byte(`not json`)))
	assert.Equal(t, meteringUsage{}, parseUsage([]byte(`{}`)))
}

func TestParseUsageWrongTypeTopLevelCachedTokensYieldsZeros(t *testing.T) {
	body := []byte(`{"usage":{"prompt_tokens":10,"completion_tokens":5,"cached_tokens":"many"}}`)

	// Before the details fallback a wrong-typed cached_tokens failed the
	// whole decode; it still must not produce a partial, chargeable usage.
	assert.Equal(t, meteringUsage{}, parseUsage(body))
}
