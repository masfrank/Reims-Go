package app

import (
	"context"
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/Nwflower/reims-go/internal/driver"
	"github.com/Nwflower/reims-go/internal/plugin"
	"github.com/Nwflower/reims-go/internal/plugin/builtin"
	"github.com/miekg/dns"
)

func registerMockProxyProviderPlugin(t *testing.T, mgr *plugin.Manager, handler func(cmd string, args map[string]any) (any, error)) {
	t.Helper()
	err := mgr.Registry().Register(plugin.PluginDef{
		Manifest: plugin.Manifest{
			Schema:   1,
			ID:       "community.proxy.provider",
			Version:  "1.0.0",
			Name:     plugin.LocalizedText{EnUS: "Mock Proxy Provider"},
			Provides: []plugin.ServiceProvision{{Service: serviceProxyProvider, Version: "1.0.0"}},
		},
		Source:  plugin.SourceLocal,
		Trust:   plugin.TrustVerified,
		Desired: true,
		Activate: func(_ context.Context, sc *plugin.Scope) error {
			sc.Provide(serviceProxyProvider, "1.0.0", "community.proxy.provider")
			sc.Registry().RegisterCommand(sc, plugin.CommandContribution{
				ID:    "resolve_vm_proxy",
				Title: plugin.LocalizedText{EnUS: "Resolve"},
			}, func(_ context.Context, args map[string]any) (any, error) {
				return handler("resolve_vm_proxy", args)
			})
			sc.Registry().RegisterCommand(sc, plugin.CommandContribution{
				ID:    "stop_core",
				Title: plugin.LocalizedText{EnUS: "Stop"},
			}, func(_ context.Context, args map[string]any) (any, error) {
				return handler("stop_core", args)
			})
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	mgr.Registry().Reconcile(t.Context())
}

func TestResolveProxyRuntimeConfigWithExternalProxyProvider(t *testing.T) {
	t.Run("no provider preserves direct global proxy config", func(t *testing.T) {
		app, mgr := newTestProxyPluginApp(t)
		if err := mgr.SetSettings(builtin.IDProxyBridge, "", map[string]any{
			"proxy_type": "socks5",
			"proxy_host": "127.0.0.1",
			"proxy_port": 7890,
		}); err != nil {
			t.Fatal(err)
		}
		cfg, err := app.resolveProxyRuntimeConfig("vm-default")
		if err != nil {
			t.Fatalf("resolve without provider: %v", err)
		}
		if cfg.Host != "127.0.0.1" || cfg.Port != 7890 {
			t.Fatalf("unexpected direct cfg: %+v", cfg)
		}
	})

	t.Run("assigned running loopback port overrides global proxy and clears global credentials", func(t *testing.T) {
		app, mgr := newTestProxyPluginApp(t)
		if err := mgr.SetSettings(builtin.IDProxyBridge, "", map[string]any{
			"proxy_type":     "http",
			"proxy_host":     "127.0.0.1",
			"proxy_port":     7890,
			"proxy_username": "guser",
			"proxy_password": "gpass",
			"dns_mode":       "doh",
		}); err != nil {
			t.Fatal(err)
		}
		registerMockProxyProviderPlugin(t, mgr, func(_ string, args map[string]any) (any, error) {
			if args["vm"] == "vm-hosted" {
				return map[string]any{
					"assigned":     true,
					"vm":           "vm-hosted",
					"proxy_type":   "socks5",
					"proxy_host":   "127.0.0.1",
					"proxy_port":   17895,
					"node_name":    "US West 01",
					"core_running": true,
				}, nil
			}
			return map[string]any{"assigned": false, "vm": args["vm"]}, nil
		})

		cfg, err := app.resolveProxyRuntimeConfig("vm-hosted")
		if err != nil {
			t.Fatalf("resolve hosted VM: %v", err)
		}
		if cfg.ProxyType != "socks5" || cfg.Host != "127.0.0.1" || cfg.Port != 17895 {
			t.Fatalf("hosted override not applied: %+v", cfg)
		}
		if cfg.Username != "" || cfg.Password != "" {
			t.Fatalf("global credentials leaked into hosted endpoint: user=%q pass=%q", cfg.Username, cfg.Password)
		}
		if cfg.DNSMode != "doh" {
			t.Fatalf("expected DNS settings preserved, got %q", cfg.DNSMode)
		}

		// Unassigned sibling VM continues using direct global config unchanged.
		cfgDirect, err := app.resolveProxyRuntimeConfig("vm-unassigned")
		if err != nil {
			t.Fatalf("resolve unassigned VM: %v", err)
		}
		if cfgDirect.ProxyType != "http" || cfgDirect.Port != 7890 || cfgDirect.Password != "gpass" {
			t.Fatalf("unassigned VM affected by provider: %+v", cfgDirect)
		}
	})

	t.Run("explicit per-VM manual override wins over provider", func(t *testing.T) {
		app, mgr := newTestProxyPluginApp(t)
		vmName := "vm-manual"
		vmKey := driver.NewVMRef(driver.BuiltinReimsMacOSDriverID, vmName).Key()
		if err := mgr.SetSettings(builtin.IDProxyBridge, "", map[string]any{
			"proxy_host": "127.0.0.1",
			"proxy_port": 7890,
		}); err != nil {
			t.Fatal(err)
		}
		if err := mgr.SetSettings(builtin.IDProxyBridge, vmKey, map[string]any{
			"override_enabled": true,
			"proxy_type":       "http",
			"proxy_host":       "127.0.0.1",
			"proxy_port":       8888,
		}); err != nil {
			t.Fatal(err)
		}
		registerMockProxyProviderPlugin(t, mgr, func(_ string, _ map[string]any) (any, error) {
			t.Fatal("provider should not override explicit manual VM settings")
			return nil, nil
		})
		cfg, err := app.resolveProxyRuntimeConfig(vmName)
		if err != nil {
			t.Fatalf("resolve manual VM override: %v", err)
		}
		if cfg.ProxyType != "http" || cfg.Port != 8888 {
			t.Fatalf("manual override did not win: %+v", cfg)
		}
	})

	t.Run("stopped external core fails closed and never falls back", func(t *testing.T) {
		app, mgr := newTestProxyPluginApp(t)
		if err := mgr.SetSettings(builtin.IDProxyBridge, "", map[string]any{
			"proxy_host": "127.0.0.1",
			"proxy_port": 7890,
		}); err != nil {
			t.Fatal(err)
		}
		registerMockProxyProviderPlugin(t, mgr, func(_ string, _ map[string]any) (any, error) {
			return map[string]any{
				"assigned":     true,
				"vm":           "vm-stopped-core",
				"proxy_type":   "socks5",
				"proxy_host":   "127.0.0.1",
				"proxy_port":   17891,
				"node_name":    "JP Node",
				"core_running": false,
				"core_error":   "mihomo executable missing",
			}, nil
		})
		if _, err := app.resolveProxyRuntimeConfig("vm-stopped-core"); err == nil || !strings.Contains(err.Error(), "not running") {
			t.Fatalf("expected fail-closed error when external core stopped, got %v", err)
		}
	})

	t.Run("non-loopback host returned by provider is rejected", func(t *testing.T) {
		app, mgr := newTestProxyPluginApp(t)
		registerMockProxyProviderPlugin(t, mgr, func(_ string, _ map[string]any) (any, error) {
			return map[string]any{
				"assigned":     true,
				"vm":           "vm-remote",
				"proxy_type":   "socks5",
				"proxy_host":   "203.0.113.10",
				"proxy_port":   1080,
				"core_running": true,
			}, nil
		})
		if _, err := app.resolveProxyRuntimeConfig("vm-remote"); err == nil || !strings.Contains(err.Error(), "non-loopback") {
			t.Fatalf("expected non-loopback rejection, got %v", err)
		}
	})
}

func startAppMockSOCKS5(t *testing.T) (string, int) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(src net.Conn) {
				defer src.Close()
				var h [2]byte
				if _, err := io.ReadFull(src, h[:]); err != nil || h[0] != 0x05 {
					return
				}
				m := make([]byte, h[1])
				_, _ = io.ReadFull(src, m)
				_, _ = src.Write([]byte{0x05, 0x00})
				var req [4]byte
				if _, err := io.ReadFull(src, req[:]); err != nil {
					return
				}
				var host string
				switch req[3] {
				case 0x01:
					var b [4]byte
					_, _ = io.ReadFull(src, b[:])
					host = netip.AddrFrom4(b).String()
				case 0x03:
					var l [1]byte
					_, _ = io.ReadFull(src, l[:])
					db := make([]byte, l[0])
					_, _ = io.ReadFull(src, db)
					host = string(db)
				default:
					return
				}
				var pb [2]byte
				_, _ = io.ReadFull(src, pb[:])
				port := binary.BigEndian.Uint16(pb[:])
				dst, err := net.Dial("tcp", net.JoinHostPort(host, strconv.Itoa(int(port))))
				if err != nil {
					return
				}
				defer dst.Close()
				_, _ = src.Write([]byte{0x05, 0x00, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
				var p sync.WaitGroup
				p.Add(2)
				go func() { defer p.Done(); _, _ = io.Copy(dst, src); _ = dst.Close() }()
				go func() { defer p.Done(); _, _ = io.Copy(src, dst); _ = src.Close() }()
				p.Wait()
			}(c)
		}
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		wg.Wait()
	})
	h, pStr, _ := net.SplitHostPort(ln.Addr().String())
	p, _ := strconv.Atoi(pStr)
	return h, p
}

func TestStopCoreAndApproveVMProxyExitHardening(t *testing.T) {
	t.Run("stop_core stops provider-bound bridge without respawning core", func(t *testing.T) {
		app, mgr := newTestProxyPluginApp(t)
		_ = mgr.SetSettings(builtin.IDProxyBridge, "", map[string]any{
			"egress_gate_mode": "off",
			"proxy_host":       "127.0.0.1",
			"proxy_port":       7890,
		})
		var coreRunning atomic.Bool
		coreRunning.Store(true)
		var autoStarts atomic.Int32
		registerMockProxyProviderPlugin(t, mgr, func(cmd string, args map[string]any) (any, error) {
			if cmd == "stop_core" {
				coreRunning.Store(false)
				return map[string]any{"running": false}, nil
			}
			if allow, _ := args["allow_auto_start"].(bool); allow && !coreRunning.Load() {
				autoStarts.Add(1)
			}
			return map[string]any{
				"assigned":     true,
				"vm":           args["vm"],
				"proxy_type":   "socks5",
				"proxy_host":   "127.0.0.1",
				"proxy_port":   17899,
				"core_running": coreRunning.Load(),
			}, nil
		})
		vmName := "vm-stop-core"
		cfg, err := app.resolveProxyRuntimeConfig(vmName)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := app.ensureProxyBridgeWithOptions(vmName, "", "", "06:8a:4c:22:33:44", shortProxySockPath(t), cfg, false); err != nil {
			t.Fatal(err)
		}
		if _, err := app.invokePluginCommandWithSync(mgr, "community.proxy.provider", "stop_core", nil); err != nil {
			t.Fatal(err)
		}
		app.proxyMu.Lock()
		bridgeAfter := app.proxyBridges[normalizeVMMapKey(vmName)]
		app.proxyMu.Unlock()
		if bridgeAfter == nil {
			t.Fatal("expected provider-bound bridge to remain registered with revoked gate")
		}
		if blocked, reason := bridgeAfter.GateStatus(); !blocked || reason != "external_proxy_stopped" {
			t.Fatalf("expected bridge gate blocked after stop_core, got (%v, %q)", blocked, reason)
		}
		if autoStarts.Load() != 0 {
			t.Fatalf("stop_core triggered %d unwanted core auto-starts", autoStarts.Load())
		}
	})

	t.Run("ApproveVMProxyExit rejects failed DNS and manual pin mismatch", func(t *testing.T) {
		app, mgr := newTestProxyPluginApp(t)
		sh, sp := startAppMockSOCKS5(t)

		var failDNS atomic.Bool
		failDNS.Store(true)
		dnsLn, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = dnsLn.Close() })
		go func() {
			for {
				c, err := dnsLn.Accept()
				if err != nil {
					return
				}
				go func(conn net.Conn) {
					defer conn.Close()
					var lb [2]byte
					if _, err := io.ReadFull(conn, lb[:]); err != nil {
						return
					}
					qb := make([]byte, binary.BigEndian.Uint16(lb[:]))
					if _, err := io.ReadFull(conn, qb); err != nil {
						return
					}
					var q dns.Msg
					_ = q.Unpack(qb)
					resp := new(dns.Msg)
					resp.SetReply(&q)
					if failDNS.Load() {
						resp.Rcode = dns.RcodeServerFailure
					} else {
						resp.Answer = []dns.RR{&dns.A{Hdr: dns.RR_Header{Name: q.Question[0].Name, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 60}, A: net.ParseIP("198.51.100.44")}}
					}
					wire, _ := resp.Pack()
					out := make([]byte, 2+len(wire))
					binary.BigEndian.PutUint16(out[:2], uint16(len(wire)))
					copy(out[2:], wire)
					_, _ = conn.Write(out)
				}(c)
			}
		}()

		geoSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"ip":"198.51.100.44","country_code":"US","timezone":{"id":"America/Los_Angeles"}}`)
		}))
		t.Cleanup(geoSrv.Close)

		vmName := "vm-approve"
		app.rememberProxyVMDir(vmName, t.TempDir())
		app.egressProbeEndpoints = []string{geoSrv.URL}
		_ = mgr.SetSettings(builtin.IDProxyBridge, "", map[string]any{
			"proxy_type":       "socks5",
			"proxy_host":       sh,
			"proxy_port":       sp,
			"dns_mode":         "proxy_tcp",
			"upstream_dns":     dnsLn.Addr().String(),
			"egress_gate_mode": "enforce",
		})
		if _, err := app.ApproveVMProxyExit(vmName); err == nil {
			t.Fatal("expected ApproveVMProxyExit to fail when DNS probe fails")
		}

		failDNS.Store(false)
		_ = mgr.SetSettings(builtin.IDProxyBridge, "", map[string]any{
			"egress_pin_ip": "203.0.113.99",
		})
		if _, err := app.ApproveVMProxyExit(vmName); err == nil {
			t.Fatal("expected ApproveVMProxyExit to fail when manual egress_pin_ip mismatches exit IP")
		}
	})
}
