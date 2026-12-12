package server

import (
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
)

// A forwarding header whose value is not an IP address is skipped, so the
// next source answers instead of a placeholder or junk landing in the audit
// record's ip_address.
func TestClientIPFromRequestSkipsNonIPValues(t *testing.T) {
	tests := []struct {
		name       string
		forwarded  string
		realIP     string
		remoteAddr string
		wantIP     string
	}{
		{name: "unknown forwarded falls back to real-ip", forwarded: "unknown",
			realIP: "198.51.100.6", remoteAddr: "10.0.0.9:1234", wantIP: "198.51.100.6"},
		{name: "obfuscated forwarded falls back to peer", forwarded: "_hidden, 10.0.0.1",
			remoteAddr: "10.0.0.9:1234", wantIP: "10.0.0.9"},
		{name: "junk real-ip falls back to peer", realIP: "not-an-ip",
			remoteAddr: "10.0.0.9:1234", wantIP: "10.0.0.9"},
		{name: "non-ip peer is empty", remoteAddr: "pipe", wantIP: ""},
		{name: "forwarded with port", forwarded: "198.51.100.4:5555",
			remoteAddr: "10.0.0.9:1234", wantIP: "198.51.100.4"},
		{name: "bracketed ipv6 forwarded", forwarded: "[2001:db8::2]",
			remoteAddr: "10.0.0.9:1234", wantIP: "2001:db8::2"},
		{name: "ipv6 peer", remoteAddr: "[2001:db8::1]:443", wantIP: "2001:db8::1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest("POST", "/api/v1/auth/login", nil)
			r.RemoteAddr = tt.remoteAddr
			if tt.forwarded != "" {
				r.Header.Set("X-Forwarded-For", tt.forwarded)
			}
			if tt.realIP != "" {
				r.Header.Set("X-Real-IP", tt.realIP)
			}
			assert.Equal(t, tt.wantIP, ClientIPFromRequest(r))
		})
	}
}
