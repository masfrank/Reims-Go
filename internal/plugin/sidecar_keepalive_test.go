package plugin_test

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/Nwflower/reims-go/internal/host"
	"github.com/Nwflower/reims-go/internal/plugin"
	"github.com/Nwflower/reims-go/pkg/pluginsdk"
)

func TestHelperKeepAliveSidecar(t *testing.T) {
	if os.Getenv("REIMS_TEST_KEEPALIVE_SIDECAR") != "1" {
		return
	}
	srv := pluginsdk.New()
	if os.Getenv("REIMS_TEST_KEEPALIVE") == "1" {
		srv.SetCapability("keepAlive", true)
	}
	srv.Handle("command/invoke", func(_ context.Context, raw json.RawMessage) (any, error) {
		return map[string]any{"ok": true}, nil
	})
	_ = srv.Serve(context.Background())
	os.Exit(0)
}

func TestSidecarKeepAliveCapabilityAndIdleShutdown(t *testing.T) {
	exePath, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	runCase := func(t *testing.T, keepAlive bool) {
		t.Helper()
		dataRoot := t.TempDir()
		layout := plugin.NewPluginsLayout(dataRoot)
		reg := plugin.NewRegistry(nil)
		broker := plugin.NewBroker(layout, reg, host.RedactText)

		t.Setenv("REIMS_TEST_KEEPALIVE_SIDECAR", "1")
		if keepAlive {
			t.Setenv("REIMS_TEST_KEEPALIVE", "1")
		} else {
			t.Setenv("REIMS_TEST_KEEPALIVE", "0")
		}

		sup := plugin.NewSidecarSupervisor(plugin.SidecarOptions{
			PluginID:    "test.sidecar.keepalive",
			ExePath:     exePath,
			Args:        []string{"-test.run=^TestHelperKeepAliveSidecar$"},
			DataDir:     layout.DataDir("test.sidecar.keepalive"),
			Broker:      broker,
			Registry:    reg,
			IdleTimeout: 150 * time.Millisecond,
		})
		defer sup.Stop()

		if err := sup.EnsureStarted(context.Background()); err != nil {
			t.Fatalf("EnsureStarted(keepAlive=%v): %v", keepAlive, err)
		}
		if !sup.IsRunning() {
			t.Fatalf("expected sidecar running initially (keepAlive=%v)", keepAlive)
		}

		if keepAlive {
			time.Sleep(450 * time.Millisecond)
			if !sup.IsRunning() {
				t.Fatal("keepAlive sidecar was unexpectedly terminated by idle timeout")
			}
			sup.Stop()
			if sup.IsRunning() {
				t.Fatal("expected keepAlive sidecar stopped after Stop()")
			}
			return
		}

		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if !sup.IsRunning() {
				return
			}
			time.Sleep(40 * time.Millisecond)
		}
		t.Fatal("non-keepAlive sidecar did not shut down after IdleTimeout")
	}

	t.Run("keepAlive stays running past IdleTimeout", func(t *testing.T) {
		runCase(t, true)
	})
	t.Run("default sidecar shuts down after IdleTimeout", func(t *testing.T) {
		runCase(t, false)
	})
}
