// Package netguard keeps outgoing requests to addresses that users choose,
// such as push endpoints and client metadata documents, out of the
// server's own network.
package netguard

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"syscall"
	"time"
)

// ErrPrivateAddress is the dial error for an address that is not public.
var ErrPrivateAddress = errors.New("netguard: the address is not public")

var (
	sharedAddressSpace = netip.MustParsePrefix("100.64.0.0/10")
	uniqueLocal        = netip.MustParsePrefix("fc00::/7")
)

// Public reports whether a is a public unicast address: not loopback,
// private, link-local, shared (RFC 6598) or unique local.
func Public(a netip.Addr) bool {
	a = a.Unmap()
	return a.IsGlobalUnicast() && !a.IsPrivate() && !a.IsLoopback() && !a.IsLinkLocalUnicast() &&
		!sharedAddressSpace.Contains(a) && !uniqueLocal.Contains(a)
}

// Dialer returns a dialer that connects only to public addresses. The
// check runs on the resolved address, so a host name that resolves to a
// private address is refused too.
func Dialer(timeout time.Duration) *net.Dialer {
	return &net.Dialer{Timeout: timeout, Control: func(_, address string, _ syscall.RawConn) error {
		ap, err := netip.ParseAddrPort(address)
		if err != nil || !Public(ap.Addr()) {
			return ErrPrivateAddress
		}
		return nil
	}}
}

// Client returns an HTTP client that connects only to public addresses,
// ignores proxy settings (a proxy would connect for it) and follows no
// redirects. It may still connect to trusted hosts at any address: host
// names (or IP addresses) that the operator has said are on a network they
// trust, matched case-insensitively against the URL's host.
func Client(timeout time.Duration, trusted ...string) *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.DialContext = dialContext(timeout, trusted)
	return &http.Client{
		Transport: transport,
		Timeout:   timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func dialContext(timeout time.Duration, trusted []string) func(ctx context.Context, network, address string) (net.Conn, error) {
	guarded := Dialer(timeout)
	if len(trusted) == 0 {
		return guarded.DialContext
	}
	open := &net.Dialer{Timeout: timeout}
	hosts := make(map[string]bool, len(trusted))
	for _, h := range trusted {
		hosts[strings.ToLower(strings.Trim(h, "[]"))] = true
	}
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		if host, _, err := net.SplitHostPort(address); err == nil && hosts[strings.ToLower(host)] {
			return open.DialContext(ctx, network, address)
		}
		return guarded.DialContext(ctx, network, address)
	}
}
