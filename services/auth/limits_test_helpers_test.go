package auth

import (
	"context"

	authv1 "github.com/go-taas/go-taas/proto/taas/auth/v1"

	"github.com/go-taas/go-taas/pkg/server"
)

func newCreateKeyRequest(name string) *authv1.CreateAPIKeyRequest {
	return &authv1.CreateAPIKeyRequest{Name: name}
}

// gatewayVerify builds the plugin-shaped verification request the data plane
// sends (digest, model, request id, output cap, prompt estimate).
func gatewayVerify(plaintext, model, requestID string) *server.GatewayVerifyRequest {
	return &server.GatewayVerifyRequest{
		KeyDigest:   KeyDigest(plaintext),
		Model:       model,
		RequestID:   requestID,
		MaxTokens:   30,
		InputTokens: 40,
	}
}

func usageFor(requestID string, prompt, completion int64) *server.GatewayUsageRequest {
	return &server.GatewayUsageRequest{
		RequestID: requestID,
		Usage:     server.GatewayTokenUsage{PromptTokens: prompt, CompletionTokens: completion},
	}
}

var _ = context.Background
