package webhook

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestIsPublicIP pins the destination classification: a webhook may reach a
// public unicast address only, never loopback, RFC1918, link-local (metadata),
// ULA, CGNAT or multicast.
func TestIsPublicIP(t *testing.T) {
	public := []string{"8.8.8.8", "1.1.1.1", "203.0.113.10", "2001:4860:4860::8888"}
	for _, raw := range public {
		assert.True(t, isPublicIP(net.ParseIP(raw)), raw)
	}
	private := []string{
		"127.0.0.1", "10.0.0.5", "172.16.3.4", "192.168.1.10",
		"169.254.169.254", "100.64.0.1", "0.0.0.0", "224.0.0.1",
		"::1", "fe80::1", "fc00::1", "ff02::1", "::",
	}
	for _, raw := range private {
		assert.False(t, isPublicIP(net.ParseIP(raw)), raw)
	}
	assert.False(t, isPublicIP(nil))
}

// TestValidateWebhookURLRejectsInternalDestinations covers the create/update
// guard: an internal literal address is refused with a clear config error
// instead of being stored and later dialed.
func TestValidateWebhookURLRejectsInternalDestinations(t *testing.T) {
	bad := []string{
		"http://127.0.0.1/hook",
		"http://169.254.169.254/latest/meta-data/",
		"http://10.0.0.5:8080/hook",
		"http://192.168.1.2/hook",
		"http://[::1]/hook",
		"https://user:pass@example.com/hook",
		"ftp://example.com/hook",
		"not-a-url",
	}
	for _, raw := range bad {
		assert.Error(t, validateWebhookURL(raw), raw)
	}
	for _, raw := range []string{"https://example.com/hook", "http://203.0.113.10/hook"} {
		assert.NoError(t, validateWebhookURL(raw), raw)
	}
}

// TestDelivererRefusesLoopbackAtDial proves the dial-time guard: even though a
// loopback URL passes syntax (a hostname could resolve there after DNS
// rebinding), the secure transport refuses to connect.
func TestDelivererRefusesLoopbackAtDial(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	d := NewDeliverer(2 * time.Second)
	res := d.Deliver(context.Background(), &Webhook{
		WebhookID: "wh-1", URL: srv.URL,
	}, "secret", &webhookEvent{ID: "evt-1", Type: EventDeploymentStatusChanged})
	require.Error(t, res.Err, "the secure deliverer must not reach a loopback sink")
	assert.Contains(t, res.Err.Error(), "not a public address")
}

// TestDelivererDoesNotFollowRedirects closes the redirect bypass: a public
// endpoint answering 302 toward an internal one must not be followed.
func TestDelivererDoesNotFollowRedirects(t *testing.T) {
	redirected := false
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		redirected = true
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	defer srv.Close()

	d := NewDelivererForTest(2 * time.Second)
	res := d.Deliver(context.Background(), &Webhook{WebhookID: "wh-2", URL: srv.URL},
		"secret", &webhookEvent{ID: "evt-2", Type: EventDeploymentStatusChanged})
	require.Error(t, res.Err)
	assert.False(t, redirected, "the redirect target must never be contacted")
	assert.Equal(t, 0, res.HTTPStatusCode)
}
