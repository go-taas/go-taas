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

// The metering half of the plugin's contract.
//
// Usage comes from the engine's own `usage` object, never from a gateway
// tokenizer (architecture Section 3.4): a gateway that tokenizes on its own
// is affected by chat templates, tool-call framing and multimodal input, so
// its count drifts from what the engine actually computed. The gateway's job
// is to *find* the number and forward it.

import "strings"

// tokenUsage is the four-class breakdown the ledger prices separately.
type tokenUsage struct {
	prompt     int64
	completion int64
	cached     int64
	reasoning  int64
}

// empty reports whether nothing was measured.
func (u tokenUsage) empty() bool {
	return u.prompt == 0 && u.completion == 0 && u.cached == 0 && u.reasoning == 0
}

// usageReport is one request's completed measurement.
type usageReport struct {
	requestID      string
	organizationID string
	keyID          string
	ownerUserID    string
	projectID      string
	model          string
	usage          tokenUsage
	status         string
	errMessage     string
	completedAt    int64
	latencyMs      int64
	ttftMs         int64
	generationMs   int64
}

// extractUsage pulls the engine's usage out of a response body.
//
// Two shapes matter:
//
//   - a non-streaming JSON response, where `usage` is a top-level member;
//   - a streaming (SSE) response, which is a sequence of `data:` lines and
//     is not JSON at all.
//
// For the streaming case the final chunk carries `usage` (vLLM emits it on
// the last chunk before `[DONE]`), so scanning for the last balanced object
// reaches it. Some engines send usage in a separate final event; both land in
// the same place.
func extractUsage(body string) (tokenUsage, bool) {
	root, ok := lastJSONObject(body)
	if !ok {
		return tokenUsage{}, false
	}
	node := root.get("usage")
	if node == nil || node.kind != jsonObject {
		return tokenUsage{}, false
	}
	u := tokenUsage{
		prompt:     node.intOr("prompt_tokens"),
		completion: node.intOr("completion_tokens"),
		cached:     node.intOr("cached_tokens"),
		reasoning:  node.intOr("reasoning_tokens"),
	}
	if node.get("cached_tokens") == nil {
		// OpenAI-compatible engines report cache hits under details.
		if details := node.get("prompt_tokens_details"); details != nil {
			u.cached = details.intOr("cached_tokens")
		}
	}
	if u.empty() {
		return tokenUsage{}, false
	}
	return u, true
}

// requestIdentity pulls the model name and the requested max_tokens out of a
// request body.
//
// The model names what the platform authorizes; max_tokens is what it may
// have to clamp. Both are read from the same parse so the request is walked
// once.
func requestIdentity(body string) (model string, maxTokens int64, ok bool) {
	root, ok := parseJSON(body)
	if !ok || root.kind != jsonObject {
		return "", 0, false
	}
	return root.stringOr("model"), root.intOr("max_tokens"), true
}

// estimatePromptTokens sizes the token-per-minute reservation and the input
// cap from the request body. The gateway has no tokenizer (and adding one
// would drift from the engine's chat template), so it uses a conservative
// byte-based bound: for UTF-8 BPE tokenizers a token spans at least three
// bytes on average, so bytes/3 is at least the real count for normal prompts.
//
// The estimate only ever over-charges the caller's budget, never under-charges
// it, which is the safe direction for an admission control: the engine's own
// context limit remains the authoritative prompt-size check.
func estimatePromptTokens(body string) int64 {
	root, ok := parseJSON(body)
	if !ok || root.kind != jsonObject {
		return 0
	}
	bytes := 0
	if prompt := root.stringOr("prompt"); prompt != "" {
		bytes += len(prompt)
	}
	if messages := root.get("messages"); messages != nil {
		if messages.kind == jsonArray {
			for _, message := range messages.array {
				if message.kind != jsonObject {
					continue
				}
				bytes += contentBytes(message.get("content"))
			}
		}
	}
	if bytes == 0 {
		return 0
	}
	return int64((bytes + 2) / 3)
}

// contentBytes sums the UTF-8 bytes of message content: a plain string, or a
// multimodal array whose text parts count. Roles and type tags are framing, not
// prompt tokens, so they are deliberately excluded (the byte/3 bound already
// leaves headroom).
func contentBytes(v *jsonValue) int {
	if v == nil {
		return 0
	}
	switch v.kind {
	case jsonString:
		return len(v.str)
	case jsonArray:
		total := 0
		for _, item := range v.array {
			if item.kind == jsonObject {
				if text := item.get("text"); text != nil && text.kind == jsonString {
					total += len(text.str)
				}
				continue
			}
			total += contentBytes(item)
		}
		return total
	}
	return 0
}

// clampMaxTokens rewrites max_tokens down to cap, returning the new body.
//
// The cap is the organization's per-request output limit. Clamping rather
// than rejecting keeps a caller whose only mistake was asking for too much
// served, which is what the contract in VerifyAPIKeyResponse promises
// ("the gateway validates or clamps"). When the body cannot be rewritten
// safely, the caller is told instead of being silently ignored.
func clampMaxTokens(body string, capTokens int64) (string, bool, bool) {
	model, maxTokens, ok := requestIdentity(body)
	_ = model
	if !ok || maxTokens <= 0 || capTokens <= 0 || maxTokens <= capTokens {
		return body, false, ok
	}
	rewritten, ok := replaceJSONInt(body, "max_tokens", capTokens)
	if !ok {
		return body, false, false
	}
	return rewritten, true, true
}

// replaceJSONInt replaces the numeric value of a top-level "key" member,
// preserving every other byte of the body.
//
// Re-serializing the whole body would need a full JSON writer and would
// reorder or reformat the caller's request; a targeted byte splice leaves
// everything the engine needs intact.
func replaceJSONInt(body, key string, value int64) (string, bool) {
	needle := `"` + key + `"`
	idx := strings.Index(body, needle)
	if idx < 0 {
		return body, false
	}
	i := idx + len(needle)
	for i < len(body) && (body[i] == ' ' || body[i] == '\t' || body[i] == '\n' || body[i] == '\r') {
		i++
	}
	if i >= len(body) || body[i] != ':' {
		return body, false
	}
	i++
	for i < len(body) && (body[i] == ' ' || body[i] == '\t' || body[i] == '\n' || body[i] == '\r') {
		i++
	}
	start := i
	for i < len(body) && (body[i] == '-' || (body[i] >= '0' && body[i] <= '9')) {
		i++
	}
	if start == i {
		return body, false
	}
	tail := body[i:]
	head := body[:start]
	return head + formatInt(value) + tail, true
}

// formatInt renders a non-negative int64 without strconv.
func formatInt(v int64) string {
	if v == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	return string(buf[i:])
}

// usageBody renders the /internal/gateway/usage payload.
func usageBody(rep *usageReport) []byte {
	var b strings.Builder
	b.WriteString(`{"request_id":"`)
	b.WriteString(jsonEscape(rep.requestID))
	b.WriteString(`","organization_id":"`)
	b.WriteString(jsonEscape(rep.organizationID))
	b.WriteString(`","api_key_id":"`)
	b.WriteString(jsonEscape(rep.keyID))
	b.WriteString(`","owner_user_id":"`)
	b.WriteString(jsonEscape(rep.ownerUserID))
	b.WriteString(`","project_id":"`)
	b.WriteString(jsonEscape(rep.projectID))
	b.WriteString(`","model":"`)
	b.WriteString(jsonEscape(rep.model))
	b.WriteString(`","usage":{"prompt_tokens":`)
	b.WriteString(formatInt(rep.usage.prompt))
	b.WriteString(`,"completion_tokens":`)
	b.WriteString(formatInt(rep.usage.completion))
	b.WriteString(`,"cached_tokens":`)
	b.WriteString(formatInt(rep.usage.cached))
	b.WriteString(`,"reasoning_tokens":`)
	b.WriteString(formatInt(rep.usage.reasoning))
	b.WriteString(`},"completed_at":`)
	b.WriteString(formatInt(rep.completedAt))
	b.WriteString(`,"latency_ms":`)
	b.WriteString(formatInt(rep.latencyMs))
	b.WriteString(`,"ttft_ms":`)
	b.WriteString(formatInt(rep.ttftMs))
	b.WriteString(`,"generation_ms":`)
	b.WriteString(formatInt(rep.generationMs))
	b.WriteString(`,"status":"`)
	b.WriteString(jsonEscape(rep.status))
	b.WriteString(`","error":"`)
	b.WriteString(jsonEscape(rep.errMessage))
	b.WriteString(`"}`)
	return []byte(b.String())
}

// ensureStreamUsage completes a streamed request so the engine reports its
// token usage in the final chunk.
//
// OpenAI-compatible engines emit usage on a stream only when the request asks
// with stream_options.include_usage, so a streamed body without the field gets
// it appended. An explicit `include_usage: false` is a different case: the
// caller is asking the gateway not to meter the call. Completing it would mean
// overriding the caller's contract, and honouring it would silently bill zero
// tokens. The caller is rejected instead (streamUsageDisabled), which keeps the
// choice with the caller: omit the field or set it true.
func ensureStreamUsage(body string) (string, bool) {
	root, ok := parseJSON(body)
	if !ok || root.kind != jsonObject {
		return body, false
	}
	if !root.boolOr("stream") {
		return body, false
	}
	if root.get("stream_options") != nil {
		return body, false
	}
	return appendStreamUsage(body)
}

// streamUsageDisabled reports whether a streamed body explicitly disabled the
// usage report. It is a rejection reason, not a rewrite: a caller who asks not
// to be metered cannot be metered by changing their request without their
// consent.
func streamUsageDisabled(body string) bool {
	root, ok := parseJSON(body)
	if !ok || root.kind != jsonObject || !root.boolOr("stream") {
		return false
	}
	options := root.get("stream_options")
	if options == nil || options.kind != jsonObject {
		return false
	}
	node := options.get("include_usage")
	return node != nil && node.kind == jsonBool && node.str == "false"
}

// appendStreamUsage adds stream_options to a streamed body that has none.
func appendStreamUsage(body string) (string, bool) {
	trimmed := strings.TrimRight(body, " \t\r\n")
	if len(trimmed) < 2 || trimmed[len(trimmed)-1] != '}' {
		return body, false
	}
	inner := strings.TrimRight(trimmed[:len(trimmed)-1], " \t\r\n")
	var b strings.Builder
	b.WriteString(inner)
	if !strings.HasSuffix(inner, "{") {
		b.WriteString(",")
	}
	b.WriteString(`"stream_options":{"include_usage":true}}`)
	return b.String(), true
}

// wantsStream reports whether the request asked for a streamed response.
func wantsStream(body string) bool {
	root, ok := parseJSON(body)
	if !ok || root.kind != jsonObject {
		return false
	}
	return root.boolOr("stream")
}
