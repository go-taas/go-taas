// Copyright 2025 The go-taas Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Usage extraction keeps the gross prompt count and reports cache hits as a
// subset. Billing subtracts that subset at pricing time, so the gateway and
// the provider proxy must emit the same shape.
func TestExtractUsageKeepsGrossPromptForNestedCacheHits(t *testing.T) {
	usage, ok := extractUsage(`{"usage":{"prompt_tokens":2006,"completion_tokens":300,` +
		`"prompt_tokens_details":{"cached_tokens":1920}}}`)

	require.True(t, ok)
	assert.Equal(t, int64(2006), usage.prompt)
	assert.Equal(t, int64(1920), usage.cached)
	assert.Equal(t, int64(300), usage.completion)
}

func TestExtractUsageKeepsGrossPromptForTopLevelCacheHits(t *testing.T) {
	usage, ok := extractUsage(`{"usage":{"prompt_tokens":10,"completion_tokens":5,"cached_tokens":4}}`)

	require.True(t, ok)
	assert.Equal(t, int64(10), usage.prompt)
	assert.Equal(t, int64(4), usage.cached)
	assert.Equal(t, int64(5), usage.completion)
}
