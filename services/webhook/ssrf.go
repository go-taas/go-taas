package webhook

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"syscall"
	"time"
)

// Webhook delivery is an outbound request to a tenant-supplied URL, so it is
// an SSRF sink unless the destination is constrained. The guard has two
// layers:
//
//   - validateWebhookURL rejects a URL that is obviously internal by syntax
//     (a literal loopback/private/link-local address, userinfo, a non-http
//     scheme).
//   - the dialer's Control hook checks the *resolved* IP on every connection,
//     which is what stops DNS rebinding and a hostname that later resolves to
//     an internal address. Redirects are not followed at all: a 3xx from a
//     public endpoint to an internal one is the classic bypass and webhook
//     receivers have no reason to redirect.

// errPrivateDestination is returned for a destination that is not publicly
// routable.
var errPrivateDestination = errors.New("webhook: destination is not a public address")

// validateWebhookURL rejects a URL that can never be a legitimate public
// webhook endpoint. Hostname resolution is deliberately not done here: DNS can
// change between create and delivery, so the dial-time guard is the one that
// must hold. Blocking literal internal addresses here still gives the operator
// an immediate, clear error at configuration time.
func validateWebhookURL(raw string) error {
	u, err := validateWebhookURLSyntax(raw)
	if err != nil {
		return err
	}
	host := u.Hostname()
	if ip := net.ParseIP(strings.Trim(host, "[]")); ip != nil && !isPublicIP(ip) {
		return fmt.Errorf("%w: %s", errPrivateDestination, ip)
	}
	return nil
}

// validateWebhookURLSyntax checks the shape only. It is used when private
// destinations are explicitly allowed (tests/on-prem); the default path adds
// the literal-IP restriction on top.
func validateWebhookURLSyntax(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return nil, fmt.Errorf("%w: url must be an absolute http(s) URL", errPrivateDestination)
	}
	if u.User != nil {
		return nil, fmt.Errorf("%w: credentials in the URL are not supported", errPrivateDestination)
	}
	if u.Hostname() == "" {
		return nil, fmt.Errorf("%w: url has no host", errPrivateDestination)
	}
	return u, nil
}

// isPublicIP reports whether an IP is a globally routable unicast address.
// The ranges below are the ones a webhook must never reach: loopback,
// RFC1918, link-local (including the cloud metadata address), ULA, CGNAT,
// multicast and the unspecified address.
func isPublicIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	if v4 := ip.To4(); v4 != nil {
		ip = v4
		switch {
		case v4[0] == 0, v4[0] == 10, v4[0] == 127:
			return false
		case v4[0] == 169 && v4[1] == 254:
			return false
		case v4[0] == 172 && v4[1] >= 16 && v4[1] <= 31:
			return false
		case v4[0] == 192 && v4[1] == 168:
			return false
		case v4[0] == 100 && v4[1] >= 64 && v4[1] <= 127:
			return false
		case v4[0] >= 224:
			return false
		}
		return true
	}
	switch {
	case ip.IsLoopback(), ip.IsLinkLocalUnicast(), ip.IsLinkLocalMulticast(),
		ip.IsMulticast(), ip.IsUnspecified():
		return false
	}
	// Unique local addresses fc00::/7.
	if len(ip) == net.IPv6len && ip[0]&0xfe == 0xfc {
		return false
	}
	return true
}

// verifyDialAddress enforces the destination rule on the address the dialer
// is about to connect to. By the time Control runs, the hostname has been
// resolved, so this is the check that survives DNS rebinding.
func verifyDialAddress(address string) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	ip := net.ParseIP(host)
	if ip == nil || !isPublicIP(ip) {
		return fmt.Errorf("%w: %s", errPrivateDestination, host)
	}
	return nil
}

// safeTransport builds the delivery transport. Proxy is nil on purpose: an
// environment proxy would move the connection to a host the guard cannot see.
func safeTransport(allowPrivate bool) *http.Transport {
	dialer := &net.Dialer{
		Timeout:   10 * time.Second,
		KeepAlive: 30 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			if allowPrivate {
				return nil
			}
			return verifyDialAddress(address)
		},
	}
	return &http.Transport{
		Proxy:                 nil,
		DialContext:           dialer.DialContext,
		ForceAttemptHTTP2:     false,
		MaxIdleConns:          16,
		IdleConnTimeout:       30 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}
}

// noRedirects refuses any redirect. Following one could move the request to a
// destination the caller-supplied URL did not describe.
func noRedirects(*http.Request, []*http.Request) error {
	return errors.New("webhook: redirects are not followed")
}
