package server

import (
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestRealClientIP(t *testing.T) {
	_, trusted, _ := net.ParseCIDR("10.0.0.0/8")
	isTrusted := func(ip net.IP) bool { return trusted.Contains(ip) }

	cases := []struct {
		name     string
		remote   string
		xff      []string
		expected string
	}{
		{"untrusted peer ignores XFF", "1.2.3.4:1234", []string{"8.8.8.8"}, "1.2.3.4"},
		{"trusted peer without XFF", "10.0.0.1:1234", nil, "10.0.0.1"},
		{"trusted peer with client", "10.0.0.1:1234", []string{"1.2.3.4"}, "1.2.3.4"},
		{"spoofed left-most entry is ignored", "10.0.0.1:1234", []string{"8.8.8.8, 1.2.3.4"}, "1.2.3.4"},
		{"chain of trusted proxies", "10.0.0.1:1234", []string{"8.8.8.8, 1.2.3.4, 10.0.0.2, 10.0.0.3"}, "1.2.3.4"},
		{"multiple header lines", "10.0.0.1:1234", []string{"8.8.8.8", "1.2.3.4, 10.0.0.2"}, "1.2.3.4"},
		{"all trusted returns left-most", "10.0.0.1:1234", []string{"10.0.0.5, 10.0.0.2"}, "10.0.0.5"},
		{"invalid entry stops the walk", "10.0.0.1:1234", []string{"1.2.3.4, garbage, 10.0.0.2"}, "10.0.0.2"},
		{"ipv6 client", "10.0.0.1:1234", []string{"2001:db8::1"}, "2001:db8::1"},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/", nil)
			r.RemoteAddr = c.remote
			for _, v := range c.xff {
				r.Header.Add("X-Forwarded-For", v)
			}

			ip := realClientIP(r, isTrusted)
			assert.Equal(t, c.expected, ip.String())
		})
	}

	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.RemoteAddr = "not-an-address"
	assert.Nil(t, realClientIP(r, isTrusted))
}

func TestWithTrustedProxies(t *testing.T) {
	var got net.IP

	srv, err := CreateWithOptions("", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = RealIPFromContext(r.Context())
	}), WithTrustedProxies([]string{"10.0.0.0/8"}))
	assert.NoError(t, err)

	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.RemoteAddr = "10.1.2.3:4444"
	r.Header.Set("X-Forwarded-For", "8.8.8.8, 1.2.3.4")

	srv.Handler.ServeHTTP(httptest.NewRecorder(), r)
	assert.Equal(t, "1.2.3.4", got.String())
}
