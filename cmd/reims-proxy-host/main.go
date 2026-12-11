package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/signal"
	"sync"
	"syscall"

	"github.com/Nwflower/reims-go/internal/plugin"
	"github.com/Nwflower/reims-go/internal/proxyhost"
	"github.com/Nwflower/reims-go/pkg/pluginsdk"
)

func main() {
	os.Exit(run())
}

func run() int {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	srv := pluginsdk.New()
	srv.SetCapability("keepAlive", true)
	srv.SetCapability("network.proxy.provider", "1.0.0")

	var (
		svcMu sync.Mutex
		svc   *proxyhost.Service
	)
	getService := func() (*proxyhost.Service, error) {
		svcMu.Lock()
		defer svcMu.Unlock()
		if svc != nil {
			return svc, nil
		}
		dataDir := srv.InitInfo().DataDir
		if dataDir == "" {
			return nil, errors.New("plugin dataDir is not initialized")
		}
		svc = proxyhost.NewService(dataDir)
		return svc, nil
	}
	defer func() {
		svcMu.Lock()
		cur := svc
		svc = nil
		svcMu.Unlock()
		if cur != nil {
			cur.Close()
		}
	}()

	srv.Handle("command/invoke", func(callCtx context.Context, raw json.RawMessage) (any, error) {
		var req struct {
			Command string         `json:"command"`
			Args    map[string]any `json:"args"`
		}
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, err
		}
		service, err := getService()
		if err != nil {
			return nil, err
		}
		return service.HandleCommand(callCtx, req.Command, req.Args)
	})

	srv.Handle("diagnostics/collect", func(_ context.Context, raw json.RawMessage) (any, error) {
		var req struct {
			ID     string `json:"id"`
			VMName string `json:"vm_name"`
		}
		_ = json.Unmarshal(raw, &req)
		service, err := getService()
		if err != nil {
			return plugin.DiagnosticsEntry{
				PluginID: srv.InitInfo().PluginID,
				Title:    "Proxy Host",
				Text:     "unavailable: " + err.Error(),
			}, nil
		}
		return plugin.DiagnosticsEntry{
			PluginID: srv.InitInfo().PluginID,
			Title:    "Proxy Host",
			Text:     service.Diagnostics(req.VMName),
		}, nil
	})

	if err := srv.Serve(ctx); err != nil && !errors.Is(err, context.Canceled) {
		return 1
	}
	return 0
}
