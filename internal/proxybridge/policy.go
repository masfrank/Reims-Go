package proxybridge

import (
	"fmt"
	"net/netip"
	"strings"
)

var (
	fakeIPPrefix = netip.MustParsePrefix("198.18.0.0/15")

	alwaysBlockedPrefixes = []netip.Prefix{
		netip.MustParsePrefix("0.0.0.0/8"),
		netip.MustParsePrefix("127.0.0.0/8"),
		netip.MustParsePrefix("169.254.0.0/16"),
		GuestSubnet,
		netip.MustParsePrefix("198.18.0.0/15"),
		netip.MustParsePrefix("224.0.0.0/4"),
		netip.MustParsePrefix("240.0.0.0/4"),
		netip.MustParsePrefix("::/128"),
		netip.MustParsePrefix("::1/128"),
		netip.MustParsePrefix("fe80::/10"),
		netip.MustParsePrefix("ff00::/8"),
	}

	privateLANPrefixes = []netip.Prefix{
		netip.MustParsePrefix("10.0.0.0/8"),
		netip.MustParsePrefix("100.64.0.0/10"),
		netip.MustParsePrefix("172.16.0.0/12"),
		netip.MustParsePrefix("192.168.0.0/16"),
		netip.MustParsePrefix("fc00::/7"),
	}
)

// ValidateDomain enforces strict RFC 1035 public domain syntax (permitting SRV/DMARC
// underscores) so fake_ip DNS rejects IP literals, local/mDNS/internal names, single
// labels, and control characters.
func ValidateDomain(name string) (string, error) {
	s := strings.TrimSuffix(name, ".")
	if s == "" || len(s) > 253 {
		return "", fmt.Errorf("invalid domain length: %q", name)
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c <= 0x20 || c >= 0x7f {
			return "", fmt.Errorf("domain contains invalid byte: %q", name)
		}
	}
	lower := strings.ToLower(s)
	if _, err := netip.ParseAddr(lower); err == nil {
		return "", fmt.Errorf("domain cannot be IP literal: %q", name)
	}
	if isBlockedLocalQuery(lower) {
		return "", fmt.Errorf("reserved local domain rejected: %q", name)
	}
	labels := strings.Split(lower, ".")
	if len(labels) < 2 {
		return "", fmt.Errorf("single-label domain rejected: %q", name)
	}
	allNumeric := true
	for _, label := range labels {
		if len(label) == 0 || len(label) > 63 {
			return "", fmt.Errorf("invalid label length in %q", name)
		}
		if label[0] == '-' || label[len(label)-1] == '-' {
			return "", fmt.Errorf("label cannot start or end with hyphen in %q", name)
		}
		for i := 0; i < len(label); i++ {
			c := label[i]
			isDigit := c >= '0' && c <= '9'
			isLower := c >= 'a' && c <= 'z'
			if !isDigit && !isLower && c != '-' && c != '_' {
				return "", fmt.Errorf("invalid domain character %q in %q", c, name)
			}
			if !isDigit {
				allNumeric = false
			}
		}
	}
	if allNumeric {
		return "", fmt.Errorf("numeric domain rejected: %q", name)
	}
	return lower, nil
}

// ValidateTargetHost rejects whitespace, path separators, URL syntax delimiters,
// control characters, and DEL bytes before constructing CONNECT or SOCKS5 requests.
func ValidateTargetHost(host string) error {
	if host == "" || len(host) > 253 {
		return fmt.Errorf("invalid target host length")
	}
	for i := 0; i < len(host); i++ {
		c := host[i]
		if c <= 0x20 || c >= 0x7f {
			return fmt.Errorf("target host contains forbidden control/whitespace character")
		}
		switch c {
		case '/', '\\', '?', '#', '@':
			return fmt.Errorf("target host contains forbidden delimiter %q", c)
		}
	}
	return nil
}

// IsFakeIP reports whether ip falls within the reserved 198.18.0.0/15 FakeIP range.
func IsFakeIP(ip netip.Addr) bool {
	return fakeIPPrefix.Contains(ip.Unmap())
}

// IsAlwaysBlockedIP reports whether ip points to loopback, unspecified, link-local,
// multicast, benchmark/fake-ip, or guest bridge addresses that must stay blocked even if AllowLAN is enabled.
func IsAlwaysBlockedIP(ip netip.Addr) bool {
	u := ip.Unmap()
	if !u.IsValid() || u.IsUnspecified() || u.IsLoopback() || u.IsLinkLocalUnicast() ||
		u.IsLinkLocalMulticast() || u.IsMulticast() {
		return true
	}
	for _, pfx := range alwaysBlockedPrefixes {
		if pfx.Contains(u) {
			return true
		}
	}
	return false
}

// IsBlockedLANIP reports whether ip points to loopback, RFC1918, CGNAT, link-local,
// multicast, benchmark/fake-ip, or other non-public address ranges.
func IsBlockedLANIP(ip netip.Addr) bool {
	u := ip.Unmap()
	if IsAlwaysBlockedIP(u) || u.IsPrivate() {
		return true
	}
	for _, pfx := range privateLANPrefixes {
		if pfx.Contains(u) {
			return true
		}
	}
	return false
}

func isBlockedLocalQuery(name string) bool {
	s := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(name), "."))
	if s == "" || !strings.Contains(s, ".") {
		return true
	}
	for _, exact := range []string{
		"localhost", "local", "internal", "home.arpa", "_dns.resolver.arpa",
		"10.in-addr.arpa", "127.in-addr.arpa", "168.192.in-addr.arpa", "254.169.in-addr.arpa",
	} {
		if s == exact || strings.HasSuffix(s, "."+exact) {
			return true
		}
	}
	for _, suffix := range []string{".lan", ".localdomain", ".corp", ".home"} {
		if strings.HasSuffix(s, suffix) {
			return true
		}
	}
	if strings.HasSuffix(s, ".172.in-addr.arpa") {
		rest := strings.TrimSuffix(s, ".172.in-addr.arpa")
		parts := strings.Split(rest, ".")
		last := parts[len(parts)-1]
		if len(last) == 2 && last[0] >= '1' && last[0] <= '3' {
			if (last[0] == '1' && last[1] >= '6') || last[0] == '2' || (last[0] == '3' && last[1] <= '1') {
				return true
			}
		}
	}
	return false
}

func isRebindPrivateDomain(domain string) bool {
	d := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(domain), "."))
	if d == "localtest.me" || strings.HasSuffix(d, ".localtest.me") ||
		d == "lvh.me" || strings.HasSuffix(d, ".lvh.me") {
		return true
	}
	for _, zone := range []string{".nip.io", ".sslip.io", ".xip.io"} {
		if !strings.HasSuffix(d, zone) {
			continue
		}
		prefix := strings.TrimSuffix(d, zone)
		labels := strings.Split(prefix, ".")
		tail := labels[len(labels)-1]
		if ip := parseEncodedIPv4Label(tail); ip.IsValid() && IsBlockedLANIP(ip) {
			return true
		}
	}
	return false
}

func parseEncodedIPv4Label(label string) netip.Addr {
	for _, sep := range []string{"-", "."} {
		if strings.Contains(label, sep) {
			cand := strings.ReplaceAll(label, "-", ".")
			if ip, err := netip.ParseAddr(cand); err == nil && ip.Is4() {
				return ip
			}
		}
	}
	return netip.Addr{}
}
