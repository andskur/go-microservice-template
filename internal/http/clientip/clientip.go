// Package clientip resolves the client IP address of an HTTP request behind
// trusted proxies (CDN, load balancer, ingress).
//
// The TCP peer address (RemoteAddr) is the default. A client IP header (e.g.
// Ali-Cdn-Real-Ip set by Alibaba Cloud CDN) and, as an explicit opt-in,
// X-Forwarded-For are honored only when the TCP peer is inside one of the
// trusted proxy prefixes. Requests from any other peer cannot choose their IP.
package clientip

import (
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// AlibabaCDNHeader is the client IP header set by Alibaba Cloud CDN. It is not
// a default: set it explicitly (http.rate_limit.client_ip_header) only when
// the trusted proxy overwrites it, or clients could pick their own IP.
const AlibabaCDNHeader = "Ali-Cdn-Real-Ip"

// Config configures a Resolver.
type Config struct {
	// Header names a request header holding the client IP (e.g. Ali-Cdn-Real-Ip).
	// Empty disables it. It is read only from trusted peers.
	Header string
	// TrustedProxies lists IPs or CIDR prefixes of the direct peers (proxies)
	// whose Header (and X-Forwarded-For, if enabled) is honored.
	TrustedProxies []string
	// TrustForwardedFor enables X-Forwarded-For from trusted peers (opt-in):
	// the client is the right-most hop that is not itself a trusted proxy.
	TrustForwardedFor bool
}

// Resolver returns the client IP of a request. The zero value (and a nil
// Resolver) always returns the TCP peer address.
type Resolver struct {
	header       string
	trusted      []netip.Prefix
	forwardedFor bool
}

// New builds a Resolver; it fails on invalid trusted proxy entries.
func New(cfg Config) (*Resolver, error) {
	trusted, err := ParsePrefixes(cfg.TrustedProxies)
	if err != nil {
		return nil, err
	}
	return &Resolver{
		header:       http.CanonicalHeaderKey(strings.TrimSpace(cfg.Header)),
		trusted:      trusted,
		forwardedFor: cfg.TrustForwardedFor,
	}, nil
}

// ClientIP returns the client IP address of r as a string. IPv4-mapped IPv6
// addresses are unmapped. If RemoteAddr is not an IP (unix socket), it is
// returned as is.
func (res *Resolver) ClientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr // no port (e.g. unix socket or tests)
	}

	peer, err := netip.ParseAddr(host)
	if err != nil {
		return host
	}
	peer = peer.Unmap().WithZone("")

	if res == nil || !res.isTrusted(peer) {
		return peer.String()
	}

	if res.header != "" {
		if addr, ok := headerAddr(r.Header.Values(res.header)); ok {
			return addr.String()
		}
	}

	if res.forwardedFor {
		return res.walkForwardedFor(r, peer).String()
	}

	return peer.String()
}

// IsTrusted reports whether addr is inside a trusted proxy prefix.
func (res *Resolver) IsTrusted(addr netip.Addr) bool {
	return res != nil && res.isTrusted(addr.Unmap())
}

func (res *Resolver) isTrusted(addr netip.Addr) bool {
	for _, p := range res.trusted {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

// walkForwardedFor walks X-Forwarded-For from the right and returns the first
// hop that is not a trusted proxy (left-most entries are client-controlled).
func (res *Resolver) walkForwardedFor(r *http.Request, peer netip.Addr) netip.Addr {
	hops := forwardedFor(r.Header.Values("X-Forwarded-For"))
	client := peer
	for i := len(hops) - 1; i >= 0; i-- {
		addr, err := netip.ParseAddr(hops[i])
		if err != nil {
			// Malformed entry appended by a trusted proxy: stop here and use
			// the last address we could trust.
			break
		}
		addr = addr.Unmap()
		client = addr
		if !res.isTrusted(addr) {
			break
		}
	}
	return client
}

// headerAddr parses a single-IP header. Repeated or comma-separated values are
// rejected: the trusted proxy sets exactly one address.
func headerAddr(values []string) (netip.Addr, bool) {
	if len(values) != 1 {
		return netip.Addr{}, false
	}
	v := strings.TrimSpace(values[0])
	if v == "" || strings.Contains(v, ",") {
		return netip.Addr{}, false
	}
	if addr, err := netip.ParseAddr(v); err == nil {
		return addr.Unmap().WithZone(""), true
	}
	if ap, err := netip.ParseAddrPort(v); err == nil {
		return ap.Addr().Unmap().WithZone(""), true
	}
	return netip.Addr{}, false
}

// forwardedFor flattens (possibly repeated) X-Forwarded-For headers.
func forwardedFor(values []string) []string {
	var hops []string
	for _, v := range values {
		for _, part := range strings.Split(v, ",") {
			if part = strings.TrimSpace(part); part != "" {
				hops = append(hops, part)
			}
		}
	}
	return hops
}

// ParsePrefixes parses IP addresses and CIDR prefixes (a bare IP becomes a
// single-address prefix). Empty entries are skipped.
func ParsePrefixes(values []string) ([]netip.Prefix, error) {
	prefixes := make([]netip.Prefix, 0, len(values))
	for _, v := range values {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		if strings.Contains(v, "/") {
			p, err := netip.ParsePrefix(v)
			if err != nil {
				return nil, fmt.Errorf("trusted proxies: invalid CIDR %q: %w", v, err)
			}
			if p.Addr().Is4In6() {
				// ::ffff:10.0.0.0/104 -> 10.0.0.0/8, since peers are unmapped.
				bits := p.Bits() - 96
				if bits < 0 {
					return nil, fmt.Errorf("trusted proxies: invalid IPv4-mapped CIDR %q", v)
				}
				p = netip.PrefixFrom(p.Addr().Unmap(), bits)
			}
			prefixes = append(prefixes, p.Masked())
			continue
		}
		addr, err := netip.ParseAddr(v)
		if err != nil {
			return nil, fmt.Errorf("trusted proxies: invalid IP %q: %w", v, err)
		}
		addr = addr.Unmap()
		prefixes = append(prefixes, netip.PrefixFrom(addr, addr.BitLen()))
	}
	return prefixes, nil
}
