package proxyhost

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"testing"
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
	fmt.Fprintln(os.Stderr, "mock-core ready password=super-secret-value")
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
