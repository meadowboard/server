// Package netguard keeps outgoing requests to addresses that users choose,
// such as push endpoints and client metadata documents, out of the
// server's own network.
package netguard

import (
	"errors"
	"net"
	"net/http"
	"net/netip"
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
// redirects.
func Client(timeout time.Duration) *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.DialContext = Dialer(timeout).DialContext
	return &http.Client{
		Transport: transport,
		Timeout:   timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}
