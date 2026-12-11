package clientip

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
)

func request(remote string, headers map[string][]string) *http.Request {
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil)
	req.RemoteAddr = remote
	for k, v := range headers {
		req.Header[http.CanonicalHeaderKey(k)] = v
	}
	return req
}

func TestResolver_ClientIP(t *testing.T) {
	cdnOnly, err := New(Config{
		Header:         AlibabaCDNHeader,
		TrustedProxies: []string{"10.0.0.0/8", "fd00::/8", "192.0.2.10"},
	})
	if err != nil {
		t.Fatal(err)
	}
	withXFF, err := New(Config{
		Header:            AlibabaCDNHeader,
		TrustedProxies:    []string{"10.0.0.1", "10.1.0.0/16"},
		TrustForwardedFor: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	noTrust, err := New(Config{Header: AlibabaCDNHeader})
	if err != nil {
		t.Fatal(err)
	}

	const cdn, xff = "Ali-Cdn-Real-Ip", "X-Forwarded-For"
	tests := []struct {
		res     *Resolver
		headers map[string][]string
		name    string
		remote  string
		want    string
	}{
		// Remote address only.
		{name: "ipv4 peer", res: cdnOnly, remote: "203.0.113.7:5555", want: "203.0.113.7"},
		{name: "no port", res: cdnOnly, remote: "203.0.113.7", want: "203.0.113.7"},
		{name: "ipv6 peer", res: cdnOnly, remote: "[2001:db8::7]:5555", want: "2001:db8::7"},
		{name: "ipv4-mapped peer", res: cdnOnly, remote: "[::ffff:203.0.113.7]:1", want: "203.0.113.7"},
		{name: "unix socket", res: cdnOnly, remote: "@", want: "@"},
		{name: "nil resolver", res: nil, remote: "203.0.113.7:1", headers: map[string][]string{cdn: {"1.2.3.4"}},
			want: "203.0.113.7"},

		// Header from trusted peers.
		{name: "trusted ipv4 peer, ipv4 client", res: cdnOnly, remote: "10.2.3.4:1",
			headers: map[string][]string{cdn: {"198.51.100.1"}}, want: "198.51.100.1"},
		{name: "trusted ipv4 peer, ipv6 client", res: cdnOnly, remote: "10.2.3.4:1",
			headers: map[string][]string{cdn: {"2001:db8::1"}}, want: "2001:db8::1"},
		{name: "trusted ipv6 peer", res: cdnOnly, remote: "[fd00::1]:1",
			headers: map[string][]string{cdn: {"198.51.100.1"}}, want: "198.51.100.1"},
		{name: "trusted single ip peer", res: cdnOnly, remote: "192.0.2.10:1",
			headers: map[string][]string{cdn: {"198.51.100.1"}}, want: "198.51.100.1"},
		{name: "trusted ipv4-mapped peer", res: cdnOnly, remote: "[::ffff:10.2.3.4]:1",
			headers: map[string][]string{cdn: {"198.51.100.1"}}, want: "198.51.100.1"},
		{name: "header with port", res: cdnOnly, remote: "10.2.3.4:1",
			headers: map[string][]string{cdn: {"198.51.100.1:443"}}, want: "198.51.100.1"},
		{name: "header mapped ipv4", res: cdnOnly, remote: "10.2.3.4:1",
			headers: map[string][]string{cdn: {"::ffff:198.51.100.1"}}, want: "198.51.100.1"},
		{name: "header lowercase name", res: cdnOnly, remote: "10.2.3.4:1",
			headers: map[string][]string{"ali-cdn-real-ip": {" 198.51.100.1 "}}, want: "198.51.100.1"},
		{name: "trusted peer without header", res: cdnOnly, remote: "10.2.3.4:1", want: "10.2.3.4"},
		{name: "garbage header", res: cdnOnly, remote: "10.2.3.4:1",
			headers: map[string][]string{cdn: {"not-an-ip"}}, want: "10.2.3.4"},
		{name: "list in header", res: cdnOnly, remote: "10.2.3.4:1",
			headers: map[string][]string{cdn: {"198.51.100.1, 198.51.100.2"}}, want: "10.2.3.4"},
		{name: "repeated header", res: cdnOnly, remote: "10.2.3.4:1",
			headers: map[string][]string{cdn: {"198.51.100.1", "198.51.100.2"}}, want: "10.2.3.4"},

		// Spoofing from untrusted peers is ignored.
		{name: "spoofed header from untrusted ipv4", res: cdnOnly, remote: "203.0.113.7:1",
			headers: map[string][]string{cdn: {"198.51.100.1"}}, want: "203.0.113.7"},
		{name: "spoofed header from untrusted ipv6", res: cdnOnly, remote: "[2001:db8::7]:1",
			headers: map[string][]string{cdn: {"198.51.100.1"}}, want: "2001:db8::7"},
		{name: "no trusted proxies configured", res: noTrust, remote: "10.2.3.4:1",
			headers: map[string][]string{cdn: {"198.51.100.1"}}, want: "10.2.3.4"},

		// X-Forwarded-For is never read unless opted in.
		{name: "xff ignored without opt-in", res: cdnOnly, remote: "10.2.3.4:1",
			headers: map[string][]string{xff: {"198.51.100.1"}}, want: "10.2.3.4"},
		{name: "xff opt-in, untrusted peer", res: withXFF, remote: "203.0.113.7:1",
			headers: map[string][]string{xff: {"198.51.100.1"}}, want: "203.0.113.7"},
		{name: "xff opt-in, single hop", res: withXFF, remote: "10.0.0.1:1",
			headers: map[string][]string{xff: {"198.51.100.1"}}, want: "198.51.100.1"},
		{name: "xff opt-in, right-most untrusted", res: withXFF, remote: "10.0.0.1:1",
			headers: map[string][]string{xff: {"1.1.1.1, 198.51.100.1, 10.1.2.3"}}, want: "198.51.100.1"},
		{name: "xff opt-in, all hops trusted", res: withXFF, remote: "10.0.0.1:1",
			headers: map[string][]string{xff: {"10.1.2.3, 10.1.2.4"}}, want: "10.1.2.3"},
		{name: "xff opt-in, malformed hop", res: withXFF, remote: "10.0.0.1:1",
			headers: map[string][]string{xff: {"198.51.100.1, garbage"}}, want: "10.0.0.1"},
		{name: "xff opt-in, ipv6 client", res: withXFF, remote: "10.0.0.1:1",
			headers: map[string][]string{xff: {"2001:db8::1"}}, want: "2001:db8::1"},
		{name: "header wins over xff", res: withXFF, remote: "10.0.0.1:1",
			headers: map[string][]string{cdn: {"198.51.100.9"}, xff: {"198.51.100.1"}}, want: "198.51.100.9"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.res.ClientIP(request(tt.remote, tt.headers)); got != tt.want {
				t.Fatalf("ClientIP = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestNew_InvalidTrustedProxies(t *testing.T) {
	for _, bad := range []string{"not-an-ip", "10.0.0.0/99", "::ffff:0.0.0.0/64"} {
		if _, err := New(Config{TrustedProxies: []string{bad}}); err == nil {
			t.Errorf("%q: expected error", bad)
		}
	}
}

func TestParsePrefixes(t *testing.T) {
	got, err := ParsePrefixes([]string{" 10.1.2.3/8 ", "", "192.0.2.1", "::ffff:10.0.0.0/104", "2001:db8::/32"})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"10.0.0.0/8", "192.0.2.1/32", "10.0.0.0/8", "2001:db8::/32"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i].String() != want[i] {
			t.Fatalf("prefix %d = %s, want %s", i, got[i], want[i])
		}
	}

	res, err := New(Config{TrustedProxies: []string{"10.0.0.0/8"}})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsTrusted(netip.MustParseAddr("::ffff:10.1.1.1")) || res.IsTrusted(netip.MustParseAddr("11.0.0.1")) {
		t.Fatal("IsTrusted mismatch")
	}
}
