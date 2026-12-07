package netguard

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"
)

func TestPublic(t *testing.T) {
	for addr, want := range map[string]bool{
		"127.0.0.1": false, "10.1.2.3": false, "192.168.0.1": false, "169.254.169.254": false, "100.64.0.1": false,
		"::1": false, "fd00::1": false, "fe80::1": false, "::ffff:127.0.0.1": false, "0.0.0.0": false,
		"203.0.113.9": true, "2001:db8::1": true, "8.8.8.8": true,
	} {
		if got := Public(netip.MustParseAddr(addr)); got != want {
			t.Errorf("Public(%s) = %v, want %v", addr, got, want)
		}
	}
}

func TestClient_RefusesLoopback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()
	resp, err := Client(time.Second).Get(srv.URL)
	if err == nil {
		_ = resp.Body.Close()
		t.Fatal("Get on a loopback address succeeded")
	}
	if !errors.Is(err, ErrPrivateAddress) {
		t.Fatalf("Get = %v, want ErrPrivateAddress", err)
	}
}

func TestClient_TrustedHosts(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()
	for _, tc := range []struct {
		name    string
		trusted []string
		ok      bool
	}{
		{"no trusted hosts", nil, false},
		{"another host", []string{"app.internal", "10.0.0.1"}, false},
		{"the host", []string{"app.internal", "127.0.0.1"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp, err := Client(time.Second, tc.trusted...).Get(srv.URL)
			if err == nil {
				_ = resp.Body.Close()
			}
			if tc.ok && err != nil {
				t.Fatalf("Get = %v, want success", err)
			}
			if !tc.ok && !errors.Is(err, ErrPrivateAddress) {
				t.Fatalf("Get = %v, want ErrPrivateAddress", err)
			}
		})
	}
}
