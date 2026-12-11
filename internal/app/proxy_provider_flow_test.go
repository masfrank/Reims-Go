package app

import (
	"context"
	"strings"
	"testing"

	"github.com/Nwflower/reims-go/internal/driver"
	"github.com/Nwflower/reims-go/internal/plugin"
	"github.com/Nwflower/reims-go/internal/plugin/builtin"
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
