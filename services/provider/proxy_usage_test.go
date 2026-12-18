package provider

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestParseUsageReadsCachedTokensFromPromptDetails(t *testing.T) {
	body := []byte(`{"usage":{"prompt_tokens":2006,"completion_tokens":300,` +
		`"prompt_tokens_details":{"cached_tokens":1920}}}`)

	assert.Equal(t, meteringUsage{
		PromptTokens:     2006,
		CompletionTokens: 300,
		CachedTokens:     1920,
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

	assert.Equal(t, int64(0), parseUsage(body).CachedTokens)
}

func TestParseUsageMalformedBodyYieldsZeros(t *testing.T) {
	assert.Equal(t, meteringUsage{}, parseUsage([]byte(`not json`)))
	assert.Equal(t, meteringUsage{}, parseUsage([]byte(`{}`)))
}
