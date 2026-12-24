// Package safedial builds an HTTP transport that refuses to connect to
// internal network addresses, defending against SSRF.
//
// The check runs in the dialer's Control hook, which fires once per resolved
// address immediately before the socket connects. Because it inspects the
// actual IP being dialed — not the hostname — it also closes DNS-rebinding:
// a name that resolved to a public address at registration cannot later
// resolve to 127.0.0.1 or 169.254.169.254 and slip through.
package safedial

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"syscall"
	"time"
)

// blockedCIDRs are reserved/internal ranges not already covered by the net.IP
// classification helpers used in IsDisallowedIP.
var blockedCIDRs = func() []*net.IPNet {
	ranges := []string{
		"0.0.0.0/8",          // "this" network
		"100.64.0.0/10",      // carrier-grade NAT (RFC 6598)
		"192.0.0.0/24",       // IETF protocol assignments
		"192.0.2.0/24",       // TEST-NET-1
		"198.18.0.0/15",      // benchmarking
		"198.51.100.0/24",    // TEST-NET-2
		"203.0.113.0/24",     // TEST-NET-3
		"240.0.0.0/4",        // reserved (class E)
		"255.255.255.255/32", // limited broadcast
		"64:ff9b::/96",       // NAT64 (RFC 6052)
		"100::/64",           // discard-only (RFC 6666)
		"2001:db8::/32",      // documentation
	}
	out := make([]*net.IPNet, 0, len(ranges))
	for _, r := range ranges {
		_, n, err := net.ParseCIDR(r)
		if err != nil {
			panic("safedial: bad CIDR " + r)
		}
		out = append(out, n)
	}
	return out
}()

// IsDisallowedIP reports whether an IP must not be connected to: loopback,
// private, link-local (including the 169.254.169.254 cloud metadata address),
// multicast, unspecified, or one of the reserved ranges above. It evaluates
// IPv4-mapped IPv6 addresses as their underlying IPv4.
func IsDisallowedIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if v4 := ip.To4(); v4 != nil {
		ip = v4
	}
	switch {
	case ip.IsLoopback(),
		ip.IsPrivate(),
		ip.IsUnspecified(),
		ip.IsLinkLocalUnicast(),
		ip.IsLinkLocalMulticast(),
		ip.IsInterfaceLocalMulticast(),
		ip.IsMulticast():
		return true
	}
	for _, n := range blockedCIDRs {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

// control is the dialer hook: address is already host:port with host resolved
// to a literal IP, so a disallowed target is rejected before connecting.
func control(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return fmt.Errorf("safedial: bad address %q: %w", address, err)
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return fmt.Errorf("safedial: unresolved address %q", address)
	}
	if IsDisallowedIP(ip) {
		return fmt.Errorf("safedial: connection to internal address %s is not allowed", ip)
	}
	return nil
}

// NewTransport returns an *http.Transport whose dialer rejects internal
// addresses. dialTimeout bounds the TCP connect; the caller's http.Client
// Timeout still governs the overall request.
func NewTransport(dialTimeout time.Duration) *http.Transport {
	d := &net.Dialer{
		Timeout:   dialTimeout,
		KeepAlive: 30 * time.Second,
		Control:   control,
	}
	return &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			return d.DialContext(ctx, network, addr)
		},
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		MaxIdleConnsPerHost:   4,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: time.Second,
	}
}
