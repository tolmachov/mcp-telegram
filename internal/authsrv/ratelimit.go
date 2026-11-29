package authsrv

import (
	"net"
	"net/http"
	"net/netip"
	"strings"

	"golang.org/x/time/rate"

	"github.com/tolmachov/mcp-telegram/internal/keyedlimit"
)

// Per-IP budget for auth endpoints. Generous for interactive use, tight
// enough to blunt token-grinding: sealed blobs are 256-bit AEAD, so this is
// defence in depth, not the security boundary. Cloud Armor is the answer to
// volumetric abuse.
const (
	rateLimitPerSecond = 5
	rateLimitBurst     = 20
)

// ipRateLimiter is a token-bucket limiter keyed by client IP.
type ipRateLimiter struct {
	limiter          *keyedlimit.Limiter[string]
	trustedProxyHops int
}

func newIPRateLimiter(rps rate.Limit, burst, trustedProxyHops int) *ipRateLimiter {
	return &ipRateLimiter{limiter: keyedlimit.New[string](rps, burst), trustedProxyHops: trustedProxyHops}
}

// wrap returns next guarded by the per-IP limiter.
func (l *ipRateLimiter) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !l.limiter.Allow(clientIP(r, l.trustedProxyHops)) {
			w.Header().Set("Retry-After", "1")
			http.Error(w, "rate limit exceeded", http.StatusTooManyRequests)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// clientIP extracts the caller's IP (or IPv6 /64 prefix) for rate-limit
// bucketing.
//
// Trust model: a zero trusted-hop count ignores forwarding headers completely.
// With N trusted hops, only the rightmost N entries across all
// X-Forwarded-For headers are parsed; client-supplied garbage to the left of
// the trusted proxies is ignored rather than forcing a fallback to the proxy's
// RemoteAddr. Missing or malformed trusted entries fall back to RemoteAddr.
// IPv6 addresses are bucketed by their /64 prefix so a single allocation
// cannot evade limits by rotating interface identifiers.
func clientIP(r *http.Request, trustedProxyHops int) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	remote, err := netip.ParseAddr(host)
	if err != nil {
		return host
	}
	remote = remote.Unmap()
	if trustedProxyHops == 0 {
		return bucketAddr(remote)
	}

	var tokens []string
	for _, header := range r.Header.Values("X-Forwarded-For") {
		for raw := range strings.SplitSeq(header, ",") {
			tokens = append(tokens, strings.TrimSpace(raw))
		}
	}
	if len(tokens) < trustedProxyHops {
		return bucketAddr(remote)
	}
	// Only the rightmost trustedProxyHops tokens were appended by trusted
	// proxies; verify each of them and select the leftmost trusted entry.
	start := len(tokens) - trustedProxyHops
	var selected netip.Addr
	for i := start; i < len(tokens); i++ {
		addr, parseErr := netip.ParseAddr(tokens[i])
		if parseErr != nil {
			return bucketAddr(remote)
		}
		if i == start {
			selected = addr.Unmap()
		}
	}
	return bucketAddr(selected)
}

func bucketAddr(addr netip.Addr) string {
	if addr.Is6() {
		return netip.PrefixFrom(addr, 64).Masked().String()
	}
	return addr.String()
}
