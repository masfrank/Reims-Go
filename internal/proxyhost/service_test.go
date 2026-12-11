package proxyhost

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestHelperMockProxyCore(t *testing.T) {
	if os.Getenv("REIMS_TEST_MOCK_PROXY_CORE") != "1" {
		return
	}
	cfgPath := os.Getenv("REIMS_TEST_MOCK_PROXY_CFG")
	if cfgPath == "" {
		fmt.Fprintln(os.Stderr, "REIMS_TEST_MOCK_PROXY_CFG missing")
		os.Exit(2)
	}
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "read cfg failed: %v\n", err)
		os.Exit(2)
	}

	var ports []int
	if strings.HasSuffix(cfgPath, ".json") {
		var doc struct {
			Inbounds []struct {
				ListenPort int `json:"listen_port"`
			} `json:"inbounds"`
		}
		if err := json.Unmarshal(raw, &doc); err == nil {
			for _, in := range doc.Inbounds {
				if in.ListenPort > 0 {
					ports = append(ports, in.ListenPort)
				}
			}
		}
	} else {
		rePort := regexp.MustCompile(`(?m)^\s*port:\s*(\d+)\s*$`)
		for _, m := range rePort.FindAllStringSubmatch(string(raw), -1) {
			if p, err := strconv.Atoi(m[1]); err == nil && p >= 1024 {
				ports = append(ports, p)
			}
		}
	}

	var listeners []net.Listener
	for _, p := range ports {
		ln, lErr := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", p))
		if lErr != nil {
			fmt.Fprintf(os.Stderr, "bind port %d failed: %v\n", p, lErr)
			os.Exit(3)
		}
		listeners = append(listeners, ln)
		go func(l net.Listener) {
			for {
				c, err := l.Accept()
				if err != nil {
					return
				}
				_ = c.Close()
			}
		}(ln)
	}
	defer func() {
		for _, l := range listeners {
			_ = l.Close()
		}
	}()
	if os.Getenv("REIMS_TEST_MOCK_LARGE_LOG") == "1" {
		fmt.Fprintln(os.Stderr, strings.Repeat("Z", 75*1024))
		fmt.Fprintln(os.Stderr, "AFTER-LONG-LINE")
	} else {
		fmt.Fprintln(os.Stderr, "mock-core ready password=super-secret-value")
	}
	if os.Getenv("REIMS_TEST_MOCK_CRASH_AFTER_READY") == "1" {
		time.Sleep(160 * time.Millisecond)
		os.Exit(1)
	}
	select {}
}

func TestServiceLifecycleImportAssignResolveAndTeardown(t *testing.T) {
	exePath, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dataDir := t.TempDir()
	svc := NewService(dataDir)
	defer svc.Close()

	svc.SetCmdFactory(func(ctx context.Context, _ string, coreArgs []string, workDir string) *exec.Cmd {
		cfgPath := ""
		for i := 0; i < len(coreArgs)-1; i++ {
			if coreArgs[i] == "-f" || coreArgs[i] == "-c" {
				cfgPath = coreArgs[i+1]
				break
			}
		}
		cmd := exec.CommandContext(ctx, exePath, "-test.run=^TestHelperMockProxyCore$")
		cmd.Dir = workDir
		cmd.Env = append(os.Environ(), "REIMS_TEST_MOCK_PROXY_CORE=1", "REIMS_TEST_MOCK_PROXY_CFG="+cfgPath)
		return cmd
	})

	ctx := context.Background()
	if _, err := svc.HandleCommand(ctx, "configure", map[string]any{
		"core_path":  exePath,
		"core_type":  "mihomo",
		"port_start": 29110,
		"port_end":   29120,
		"auto_start": true,
	}); err != nil {
		t.Fatalf("configure: %v", err)
	}

	impOut, err := svc.HandleCommand(ctx, "import_subscription", map[string]any{
		"name": "Test Feed",
		"content": strings.Join([]string{
			"vless://uuid-us@us.example.com:443?security=tls&sni=us.example.com#🇺🇸 US West",
			"trojan://tr-pass@jp.example.com:443?sni=jp.example.com#🇯🇵 Japan",
			"trojan://cn-pass@cn.example.com:443?sni=cn.example.com#🇨🇳 China Direct",
		}, "\n"),
	})
	if err != nil {
		t.Fatalf("import_subscription: %v", err)
	}
	impMap := impOut.(map[string]any)
	allNodes := impMap["nodes"].([]RedactedNode)
	if len(allNodes) != 3 {
		t.Fatalf("expected 3 nodes, got %d", len(allNodes))
	}

	filteredOut, err := svc.HandleCommand(ctx, "list_nodes", map[string]any{"exclude_high_risk": true})
	if err != nil {
		t.Fatalf("list_nodes: %v", err)
	}
	filteredNodes := filteredOut.(map[string]any)["nodes"].([]RedactedNode)
	if len(filteredNodes) != 2 {
		t.Fatalf("expected 2 non-high-risk nodes, got %d", len(filteredNodes))
	}

	usID := filteredNodes[0].ID
	jpID := filteredNodes[1].ID

	// Assign VM-1 and VM-2 -> mock external core launches and binds both dedicated loopback ports!
	out1, err := svc.HandleCommand(ctx, "assign_vm", map[string]any{"vm": "VM-1", "node_id": usID})
	if err != nil {
		t.Fatalf("assign VM-1: %v", err)
	}
	a1 := out1.(map[string]any)["assignment"].(VMAssignment)

	out2, err := svc.HandleCommand(ctx, "assign_vm", map[string]any{"vm": "VM-2", "node_id": jpID})
	if err != nil {
		t.Fatalf("assign VM-2: %v", err)
	}
	a2 := out2.(map[string]any)["assignment"].(VMAssignment)
	if a1.LocalPort == a2.LocalPort {
		t.Fatalf("VM-1 and VM-2 received identical port %d", a1.LocalPort)
	}

	// Switch VM-1 to JP node -> port stays stable while core reloads!
	out1b, err := svc.HandleCommand(ctx, "assign_vm", map[string]any{"vm": "VM-1", "node_id": jpID})
	if err != nil {
		t.Fatalf("reassign VM-1: %v", err)
	}
	a1b := out1b.(map[string]any)["assignment"].(VMAssignment)
	if a1b.LocalPort != a1.LocalPort {
		t.Fatalf("port changed across node reassignment (%d -> %d)", a1.LocalPort, a1b.LocalPort)
	}

	// resolve_vm_proxy for assigned vs unassigned VMs.
	res1, err := svc.HandleCommand(ctx, "resolve_vm_proxy", map[string]any{"vm": "vm-1"})
	if err != nil {
		t.Fatalf("resolve_vm_proxy VM-1: %v", err)
	}
	rp1 := res1.(ResolvedVMProxy)
	if !rp1.Assigned || !rp1.CoreRunning || rp1.ProxyHost != "127.0.0.1" || rp1.ProxyPort != a1.LocalPort {
		t.Fatalf("unexpected resolved proxy: %+v", rp1)
	}

	// Confirm mock core opened real TCP listener on resolved port.
	conn, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", rp1.ProxyPort))
	if err != nil {
		t.Fatalf("failed dialing mock core listener %d: %v", rp1.ProxyPort, err)
	}
	_ = conn.Close()

	resUnassigned, err := svc.HandleCommand(ctx, "resolve_vm_proxy", map[string]any{"vm": "VM-Direct"})
	if err != nil {
		t.Fatalf("resolve_vm_proxy unassigned: %v", err)
	}
	if resUnassigned.(ResolvedVMProxy).Assigned {
		t.Fatal("unassigned VM reported assigned=true")
	}

	// Confirm stderr logs were captured and redacted.
	coreSt := svc.sup.Status()
	joinedLogs := strings.Join(coreSt.RecentLogs, "\n")
	if !strings.Contains(joinedLogs, "password=[REDACTED]") || strings.Contains(joinedLogs, "super-secret-value") {
		t.Fatalf("core stderr redaction failed: %q", joinedLogs)
	}

	// Unassigning both VMs cleanly stops the external core process.
	if _, err := svc.HandleCommand(ctx, "unassign_vm", map[string]any{"vm": "VM-1"}); err != nil {
		t.Fatalf("unassign VM-1: %v", err)
	}
	if _, err := svc.HandleCommand(ctx, "unassign_vm", map[string]any{"vm": "VM-2"}); err != nil {
		t.Fatalf("unassign VM-2: %v", err)
	}
	if svc.sup.Status().Running {
		t.Fatal("expected core stopped once zero VM assignments remain")
	}
}

func TestPhase6ServiceAutoStartImportReconcileAndCache(t *testing.T) {
	exePath, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(t.TempDir())
	defer svc.Close()

	var launchCount atomic.Int32
	svc.SetCmdFactory(func(ctx context.Context, _ string, coreArgs []string, workDir string) *exec.Cmd {
		launchCount.Add(1)
		cfgPath := ""
		for i := 0; i < len(coreArgs)-1; i++ {
			if coreArgs[i] == "-f" || coreArgs[i] == "-c" {
				cfgPath = coreArgs[i+1]
				break
			}
		}
		cmd := exec.CommandContext(ctx, exePath, "-test.run=^TestHelperMockProxyCore$")
		cmd.Dir = workDir
		cmd.Env = append(os.Environ(), "REIMS_TEST_MOCK_PROXY_CORE=1", "REIMS_TEST_MOCK_PROXY_CFG="+cfgPath)
		return cmd
	})

	ctx := context.Background()
	if _, err := svc.HandleCommand(ctx, "configure", map[string]any{
		"core_path":  exePath,
		"core_type":  "mihomo",
		"port_start": 29210,
		"port_end":   29220,
		"auto_start": true,
	}); err != nil {
		t.Fatal(err)
	}
	imp1, err := svc.HandleCommand(ctx, "import_subscription", map[string]any{
		"name":    "Sub One",
		"url":     "https://example.com/sub-replace.txt",
		"content": "vless://u1@us1.example.com:443?security=tls&sni=us1.example.com#US-Node-A\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	nodeA := imp1.(map[string]any)["nodes"].([]RedactedNode)[0].ID
	if _, err := svc.HandleCommand(ctx, "assign_vm", map[string]any{"vm": "VM-Reconcile", "node_id": nodeA}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.HandleCommand(ctx, "stop_core", nil); err != nil {
		t.Fatal(err)
	}
	beforeCalls := launchCount.Load()

	// allow_auto_start=false must NOT spawn a stopped core.
	resNoAuto, err := svc.HandleCommand(ctx, "resolve_vm_proxy", map[string]any{"vm": "VM-Reconcile", "allow_auto_start": false})
	if err != nil {
		t.Fatal(err)
	}
	rp := resNoAuto.(ResolvedVMProxy)
	if !rp.Assigned || rp.CoreRunning || launchCount.Load() != beforeCalls {
		t.Fatalf("resolve_vm_proxy allow_auto_start=false launched core unexpectedly: %+v (%d -> %d)", rp, beforeCalls, launchCount.Load())
	}

	// Start core, then replace subscription via import_subscription -> reconciles/drops stale node & stops core cleanly.
	if _, err := svc.HandleCommand(ctx, "start_core", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.HandleCommand(ctx, "import_subscription", map[string]any{
		"name":    "Sub One",
		"url":     "https://example.com/sub-replace.txt",
		"content": "vless://u2@de1.example.com:443?security=tls&sni=de1.example.com#DE-Node-B\n",
	}); err != nil {
		t.Fatal(err)
	}
	if svc.sup.Status().Running {
		t.Fatal("expected core stopped after replacing subscription removed only bound node")
	}
	stMap := func() map[string]any {
		out, err := svc.HandleCommand(ctx, "status", nil)
		if err != nil {
			t.Fatal(err)
		}
		return out.(map[string]any)
	}()
	if assigns := stMap["assignments"].([]VMAssignment); len(assigns) != 0 {
		t.Fatalf("expected stale assignment removed cleanly from cached state, got %+v", assigns)
	}
}

func TestSupervisorLargeLogsAndBoundedAutoRestart(t *testing.T) {
	exePath, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "mihomo-config.yaml")

	t.Run("drains >64KB log lines without halting subsequent logs", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		port := ln.Addr().(*net.TCPAddr).Port
		_ = ln.Close()
		cfg := fmt.Sprintf("listeners:\n  - name: in\n    type: socks\n    listen: \"127.0.0.1\"\n    port: %d\n    proxy: out\n", port)
		if err := os.WriteFile(cfgPath, []byte(cfg), 0o600); err != nil {
			t.Fatal(err)
		}
		sup := NewCoreSupervisor()
		defer sup.Stop()
		sup.SetCmdFactory(func(ctx context.Context, _ string, _ []string, workDir string) *exec.Cmd {
			cmd := exec.CommandContext(ctx, exePath, "-test.run=^TestHelperMockProxyCore$")
			cmd.Dir = workDir
			cmd.Env = append(os.Environ(),
				"REIMS_TEST_MOCK_PROXY_CORE=1",
				"REIMS_TEST_MOCK_LARGE_LOG=1",
				"REIMS_TEST_MOCK_PROXY_CFG="+cfgPath,
			)
			return cmd
		})
		if _, err := sup.StartOrReload(context.Background(), exePath, CoreMihomo, cfgPath, []int{port}); err != nil {
			t.Fatalf("StartOrReload: %v", err)
		}
		deadline := time.Now().Add(2 * time.Second)
		foundAfter := false
		for time.Now().Before(deadline) {
			joined := strings.Join(sup.Status().RecentLogs, "\n")
			if strings.Contains(joined, "AFTER-LONG-LINE") && strings.Contains(joined, "...[truncated]") {
				foundAfter = true
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		if !foundAfter {
			t.Fatalf("expected truncated >64KB line AND AFTER-LONG-LINE, got logs: %v", sup.Status().RecentLogs)
		}
	})

	t.Run("auto-restarts crashed core with bounded limit", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		port := ln.Addr().(*net.TCPAddr).Port
		_ = ln.Close()
		cfg := fmt.Sprintf("listeners:\n  - name: in\n    type: socks\n    listen: \"127.0.0.1\"\n    port: %d\n    proxy: out\n", port)
		if err := os.WriteFile(cfgPath, []byte(cfg), 0o600); err != nil {
			t.Fatal(err)
		}
		sup := NewCoreSupervisor()
		defer sup.Stop()
		sup.restartDelayFn = func(int) time.Duration { return 15 * time.Millisecond }
		var starts atomic.Int32
		sup.SetCmdFactory(func(ctx context.Context, _ string, _ []string, workDir string) *exec.Cmd {
			starts.Add(1)
			cmd := exec.CommandContext(ctx, exePath, "-test.run=^TestHelperMockProxyCore$")
			cmd.Dir = workDir
			cmd.Env = append(os.Environ(),
				"REIMS_TEST_MOCK_PROXY_CORE=1",
				"REIMS_TEST_MOCK_CRASH_AFTER_READY=1",
				"REIMS_TEST_MOCK_PROXY_CFG="+cfgPath,
			)
			return cmd
		})
		if _, err := sup.StartOrReload(context.Background(), exePath, CoreMihomo, cfgPath, []int{port}); err != nil {
			t.Fatalf("StartOrReload: %v", err)
		}
		deadline := time.Now().Add(8 * time.Second)
		for time.Now().Before(deadline) {
			st := sup.Status()
			if !st.Running && strings.Contains(st.LastError, "auto-restart limit reached") {
				if got := starts.Load(); got != 1+maxAutoRestarts {
					t.Fatalf("starts = %d, want %d", got, 1+maxAutoRestarts)
				}
				return
			}
			time.Sleep(30 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for auto-restart cap; starts=%d status=%+v", starts.Load(), sup.Status())
	})
}
