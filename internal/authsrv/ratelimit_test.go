package authsrv

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestIPRateLimiterBurstThen429(t *testing.T) {
	l := newIPRateLimiter(1, 3, 0)
	handler := l.wrap(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	do := func(remoteAddr, xff string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/token", nil)
		req.RemoteAddr = remoteAddr
		if xff != "" {
			req.Header.Set("X-Forwarded-For", xff)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	for i := range 3 {
		assert.Equalf(t, http.StatusOK, do("10.0.0.1:1234", "").Code, "request %d within burst", i)
	}
	rec := do("10.0.0.1:1234", "")
	assert.Equal(t, http.StatusTooManyRequests, rec.Code)
	assert.Equal(t, "1", rec.Header().Get("Retry-After"))

	// A different client IP gets its own bucket.
	assert.Equal(t, http.StatusOK, do("10.0.0.2:1234", "").Code)
}

func TestIPRateLimiterUsesConfiguredProxyHop(t *testing.T) {
	l := newIPRateLimiter(1, 1, 0)

	// The rightmost entry is what the trusted proxy appended; everything the
	// client sent itself must not create fresh buckets.
	assert.True(t, l.limiter.Allow(clientIPFromXFF("203.0.113.1, 198.51.100.7")))
	assert.False(t, l.limiter.Allow(clientIPFromXFF("203.0.113.2, 198.51.100.7")),
		"rotating the client-supplied XFF prefix must not evade the limit")
	assert.True(t, l.limiter.Allow(clientIPFromXFF("203.0.113.3, 198.51.100.8")))
}

func clientIPFromXFF(xff string) string {
	req := httptest.NewRequest(http.MethodPost, "/token", nil)
	req.RemoteAddr = "127.0.0.1:9"
	req.Header.Set("X-Forwarded-For", xff)
	return clientIP(req, 1)
}

func TestClientIPIgnoresForwardedHeaderByDefault(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/token", nil)
	req.RemoteAddr = "192.0.2.9:4433"
	req.Header.Set("X-Forwarded-For", "198.51.100.1")
	assert.Equal(t, "192.0.2.9", clientIP(req, 0))
}

func TestClientIPFallsBackToRemoteAddr(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/token", nil)
	req.RemoteAddr = "192.0.2.9:4433"
	assert.Equal(t, "192.0.2.9", clientIP(req, 0))
}

func TestClientIPXFFHardening(t *testing.T) {
	t.Run("garbage left prefix does not fall back to proxy RemoteAddr", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/token", nil)
		req.RemoteAddr = "127.0.0.1:9"
		req.Header.Set("X-Forwarded-For", "garbage-spoof, 198.51.100.7")
		assert.Equal(t, "198.51.100.7", clientIP(req, 1))
	})
	t.Run("multiple X-Forwarded-For headers are combined", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/token", nil)
		req.RemoteAddr = "127.0.0.1:9"
		req.Header.Add("X-Forwarded-For", "203.0.113.1")
		req.Header.Add("X-Forwarded-For", "198.51.100.9")
		assert.Equal(t, "198.51.100.9", clientIP(req, 1))
	})
	t.Run("ipv6 addresses bucket by /64 prefix", func(t *testing.T) {
		req1 := httptest.NewRequest(http.MethodPost, "/token", nil)
		req1.RemoteAddr = "127.0.0.1:9"
		req1.Header.Set("X-Forwarded-For", "2001:db8:abcd:0012::1")

		req2 := httptest.NewRequest(http.MethodPost, "/token", nil)
		req2.RemoteAddr = "127.0.0.1:9"
		req2.Header.Set("X-Forwarded-For", "2001:db8:abcd:0012::ffff")

		assert.Equal(t, "2001:db8:abcd:12::/64", clientIP(req1, 1))
		assert.Equal(t, clientIP(req1, 1), clientIP(req2, 1))
	})
	t.Run("malformed trusted hop falls back to RemoteAddr", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/token", nil)
		req.RemoteAddr = "127.0.0.1:9"
		req.Header.Set("X-Forwarded-For", "203.0.113.1, not-an-ip")
		assert.Equal(t, "127.0.0.1", clientIP(req, 1))
	})
}
