package api

import (
	"net/netip"
	"testing"
)

func TestClientAddr(t *testing.T) {
	trusted := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("fd00::/8")}
	tests := []struct {
		name    string
		remote  string
		xff     []string
		trusted []netip.Prefix
		want    string
	}{
		{"no proxies configured", "203.0.113.9:4000", []string{"198.51.100.1"}, nil, "203.0.113.9"},
		{"untrusted peer is the client even with a header", "203.0.113.9:4000", []string{"198.51.100.1"}, trusted, "203.0.113.9"},
		{"trusted peer, one hop", "10.0.0.2:4000", []string{"198.51.100.1"}, trusted, "198.51.100.1"},
		{"spoofed entries left of the real client are ignored", "10.0.0.2:4000", []string{"1.2.3.4, 198.51.100.1"}, trusted, "198.51.100.1"},
		{"chain of trusted proxies", "10.0.0.2:4000", []string{"198.51.100.1, 10.1.1.1", "10.2.2.2"}, trusted, "198.51.100.1"},
		{"all hops trusted", "10.0.0.2:4000", []string{"10.9.9.9, 10.1.1.1"}, trusted, "10.9.9.9"},
		{"trusted peer without header", "10.0.0.2:4000", nil, trusted, "10.0.0.2"},
		{"garbage entry stops the walk", "10.0.0.2:4000", []string{"198.51.100.1, unknown, 10.1.1.1"}, trusted, "10.1.1.1"},
		{"ipv6 peer and client", "[fd00::1]:4000", []string{"2001:db8::7"}, trusted, "2001:db8::7"},
		{"ipv4-mapped peer", "[::ffff:10.0.0.2]:4000", []string{"198.51.100.1"}, trusted, "198.51.100.1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := clientAddr(tt.remote, tt.xff, tt.trusted); got != tt.want {
				t.Fatalf("clientAddr = %q, want %q", got, tt.want)
			}
		})
	}
}
