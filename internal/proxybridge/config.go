package proxybridge

import (
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"

	"github.com/Nwflower/reims-go/internal/networkmsg"
)

const (
	// DefaultGatewayMAC uses a locally administered non-QEMU unicast router MAC.
	DefaultGatewayMAC = "06:8a:4c:21:68:01"
	// DefaultMTU is the virtual Ethernet payload MTU advertised over DHCP.
	DefaultMTU = 1500
	// DefaultDoHURL is the default DNS-over-HTTPS resolver dialled through the proxy.
	DefaultDoHURL = "https://1.1.1.1/dns-query"
	// DefaultUpstreamDNS is the default TCP DNS resolver used in proxy_tcp mode.
	DefaultUpstreamDNS = "1.1.1.1:53"

	dnsModeDoH      = "doh"
	dnsModeProxyTCP = "proxy_tcp"
	dnsModeFakeIP   = "fake_ip"

	proxyTypeSOCKS5 = "socks5"
	proxyTypeHTTP   = "http"
)

var (
	GuestIP     = netip.MustParseAddr("192.168.68.100")
	GatewayIP   = netip.MustParseAddr("192.168.68.1")
	DNSIP       = netip.MustParseAddr("192.168.68.1")
	NetmaskIP   = netip.MustParseAddr("255.255.255.0")
	BroadcastIP = netip.MustParseAddr("192.168.68.255")
	GuestSubnet = netip.MustParsePrefix("192.168.68.0/24")
)

// RuntimeConfig configures the hot-swappable upstream proxy and DNS behavior.
type RuntimeConfig struct {
	ProxyType     string `json:"proxy_type"`
	Host          string `json:"proxy_host"`
	Port          int    `json:"proxy_port"`
	Username      string `json:"proxy_username,omitempty"`
	Password      string `json:"-"`
	DNSMode       string `json:"dns_mode"`
	DoHURL        string `json:"doh_url,omitempty"`
	UpstreamDNS   string `json:"upstream_dns,omitempty"`
	AllowLAN      bool   `json:"allow_lan,omitempty"`
	RelayType     string `json:"relay_type,omitempty"`
	RelayHost     string `json:"relay_host,omitempty"`
	RelayPort     int    `json:"relay_port,omitempty"`
	RelayUsername string `json:"relay_username,omitempty"`
	RelayPassword string `json:"-"`
}

// BridgeConfig configures a per-VM pure-Go L2 proxy gateway instance.
type BridgeConfig struct {
	SocketPath   string
	GuestMAC     string
	VMDir        string
	QEMUPath     string
	StartBlocked bool
	Runtime      RuntimeConfig
	OnLog        func(string)
}

// NormalizeRuntimeConfig applies canonical defaults and casing without mutating secrets.
func NormalizeRuntimeConfig(cfg RuntimeConfig) RuntimeConfig {
	cfg.ProxyType = strings.ToLower(strings.TrimSpace(cfg.ProxyType))
	if cfg.ProxyType == "" {
		cfg.ProxyType = proxyTypeSOCKS5
	}
	cfg.Host = strings.TrimSpace(cfg.Host)
	cfg.DNSMode = strings.ToLower(strings.TrimSpace(cfg.DNSMode))
	if cfg.DNSMode == "" {
		cfg.DNSMode = dnsModeDoH
	}
	cfg.DoHURL = strings.TrimSpace(cfg.DoHURL)
	if cfg.DoHURL == "" {
		cfg.DoHURL = DefaultDoHURL
	}
	cfg.UpstreamDNS = normalizeHostPort(cfg.UpstreamDNS, DefaultUpstreamDNS, "53")
	cfg.RelayType = strings.ToLower(strings.TrimSpace(cfg.RelayType))
	if cfg.RelayType == "none" {
		cfg.RelayType = ""
	}
	cfg.RelayHost = strings.TrimSpace(cfg.RelayHost)
	return cfg
}

func normalizeHostPort(raw, fallback, defaultPort string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return fallback
	}
	if _, _, err := net.SplitHostPort(s); err == nil {
		return s
	}
	// Accept bare IPv4/hostname (or bracketed IPv6) by appending defaultPort.
	if addr, err := netip.ParseAddr(s); err == nil && addr.Is6() {
		return net.JoinHostPort(addr.String(), defaultPort)
	}
	return net.JoinHostPort(s, defaultPort)
}

// ValidateRuntimeConfig rejects malformed proxy, DNS, or optional relay settings.
func ValidateRuntimeConfig(cfg RuntimeConfig) error {
	n := NormalizeRuntimeConfig(cfg)
	if n.ProxyType != proxyTypeSOCKS5 && n.ProxyType != proxyTypeHTTP {
		return networkmsg.Error("proxy_config_invalid", fmt.Errorf("unsupported proxy_type %q", n.ProxyType))
	}
	if n.Host == "" {
		return networkmsg.Error("proxy_host_required", nil)
	}
	if err := ValidateTargetHost(n.Host); err != nil {
		return networkmsg.Error("proxy_config_invalid", err)
	}
	if n.Port < 1 || n.Port > 65535 {
		return networkmsg.Error("proxy_port_invalid", nil)
	}
	switch n.DNSMode {
	case dnsModeDoH:
		if err := validateDoHURL(n.DoHURL); err != nil {
			return networkmsg.Error("proxy_config_invalid", err)
		}
	case dnsModeProxyTCP:
		host, portStr, err := net.SplitHostPort(n.UpstreamDNS)
		if err != nil || host == "" {
			return networkmsg.Error("proxy_config_invalid", fmt.Errorf("invalid upstream_dns %q", n.UpstreamDNS))
		}
		if err := ValidateTargetHost(host); err != nil {
			return networkmsg.Error("proxy_config_invalid", err)
		}
		port, err := strconv.Atoi(portStr)
		if err != nil || port < 1 || port > 65535 {
			return networkmsg.Error("proxy_config_invalid", fmt.Errorf("invalid upstream_dns port %q", portStr))
		}
	case dnsModeFakeIP:
	default:
		return networkmsg.Error("proxy_config_invalid", fmt.Errorf("unsupported dns_mode %q", n.DNSMode))
	}
	if n.RelayType != "" {
		if n.RelayType != proxyTypeSOCKS5 && n.RelayType != proxyTypeHTTP {
			return networkmsg.Error("proxy_config_invalid", fmt.Errorf("unsupported relay_type %q", n.RelayType))
		}
		if n.RelayHost == "" || ValidateTargetHost(n.RelayHost) != nil || n.RelayPort < 1 || n.RelayPort > 65535 {
			return networkmsg.Error("proxy_config_invalid", fmt.Errorf("invalid relay endpoint %s:%d", n.RelayHost, n.RelayPort))
		}
	}
	return nil
}

func validateDoHURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("invalid doh_url: %w", err)
	}
	host := u.Hostname()
	if host == "" {
		return fmt.Errorf("doh_url missing host")
	}
	if err := ValidateTargetHost(host); err != nil {
		return err
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return nil
	case "http":
		// Permit plain HTTP DoH only for loopback test/local endpoints.
		if ip, err := netip.ParseAddr(host); err == nil && ip.IsLoopback() {
			return nil
		}
		if strings.EqualFold(host, "localhost") {
			return nil
		}
		return fmt.Errorf("doh_url requires https scheme")
	default:
		return fmt.Errorf("doh_url requires https scheme")
	}
}

// RuntimeConfigEqual compares two RuntimeConfigs after normalization so identical
// updates become harmless no-ops during live hot-reload.
func RuntimeConfigEqual(a, b RuntimeConfig) bool {
	na := NormalizeRuntimeConfig(a)
	nb := NormalizeRuntimeConfig(b)
	return na == nb
}
