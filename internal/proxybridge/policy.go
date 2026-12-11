package proxybridge

import (
	"fmt"
	"net/netip"
	"strings"
)

var (
	fakeIPPrefix = netip.MustParsePrefix("198.18.0.0/15")

	blockedLANPrefixes = []netip.Prefix{
		netip.MustParsePrefix("0.0.0.0/8"),
		netip.MustParsePrefix("10.0.0.0/8"),
		netip.MustParsePrefix("100.64.0.0/10"),
		netip.MustParsePrefix("127.0.0.0/8"),
		netip.MustParsePrefix("169.254.0.0/16"),
		netip.MustParsePrefix("172.16.0.0/12"),
		netip.MustParsePrefix("192.168.0.0/16"),
		netip.MustParsePrefix("198.18.0.0/15"),
		netip.MustParsePrefix("224.0.0.0/4"),
		netip.MustParsePrefix("240.0.0.0/4"),
		netip.MustParsePrefix("::/128"),
		netip.MustParsePrefix("::1/128"),
		netip.MustParsePrefix("fc00::/7"),
		netip.MustParsePrefix("fe80::/10"),
		netip.MustParsePrefix("ff00::/8"),
	}
)

// ValidateDomain enforces strict RFC 1035 public domain syntax so fake_ip DNS
// rejects IP literals, local/mDNS/internal names, single labels, and control characters.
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
	if lower == "localhost" ||
		strings.HasSuffix(lower, ".localhost") ||
		strings.HasSuffix(lower, ".local") ||
		strings.HasSuffix(lower, ".internal") ||
		strings.HasSuffix(lower, ".home.arpa") {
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
			if !isDigit && !isLower && c != '-' {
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

// IsBlockedLANIP reports whether ip points to loopback, RFC1918, CGNAT, link-local,
// multicast, benchmark/fake-ip, or other non-public address ranges.
func IsBlockedLANIP(ip netip.Addr) bool {
	u := ip.Unmap()
	if !u.IsValid() || u.IsUnspecified() || u.IsLoopback() || u.IsLinkLocalUnicast() ||
		u.IsLinkLocalMulticast() || u.IsMulticast() || u.IsPrivate() {
		return true
	}
	for _, pfx := range blockedLANPrefixes {
		if pfx.Contains(u) {
			return true
		}
	}
	return false
}
