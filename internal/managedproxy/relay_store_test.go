package managedproxy

import (
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

func TestStoreSaveLoadAndRuntimeMultiVMChains(t *testing.T) {
	dataRoot := t.TempDir()
	s := DefaultStore()
	srcYAML := `
proxies:
  - name: Transit-A
    type: ss
    server: 198.51.100.1
    port: 8388
    cipher: aes-128-gcm
    password: p1
  - name: Transit-B
    type: ss
    server: 198.51.100.2
    port: 8388
    cipher: aes-128-gcm
    password: p2
  - name: Exit-US
    type: socks5
    server: 203.0.113.10
    port: 1080
    username: u1
    password: p3
`
	if _, err := s.ImportWithPruned("Main", "https://example.com/sub", []byte(srcYAML), "srcA", 6, "upload=10; download=20; total=100"); err != nil {
		t.Fatalf("ImportWithPruned: %v", err)
	}
	nodes := s.Sources[0].Nodes
	transitA, transitB, exitUS := nodes[0].ID, nodes[1].ID, nodes[2].ID

	// Global chain: [Fallback(TransitA, TransitB) -> ExitUS]
	if err := s.SetRouteHops([]RouteHop{
		{Relay: &RelayGroup{Strategy: RelayStrategyFallback, NodeIDs: []string{transitA, transitB}}},
		{NodeID: exitUS},
	}); err != nil {
		t.Fatalf("SetRouteHops: %v", err)
	}
	// Dedicated per-VM chain on the SAME ExitUS but via TransitB directly.
	if err := s.SetVMRouteHops("macOS-Claude-1", []RouteHop{
		{NodeID: transitB},
		{NodeID: exitUS},
	}); err != nil {
		t.Fatalf("SetVMRouteHops: %v", err)
	}
	s.Active = true
	if err := s.Save(dataRoot); err != nil {
		t.Fatalf("Save: %v", err)
	}
	loaded, err := Load(dataRoot)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !loaded.HasVMRoute("macos-claude-1") {
		t.Fatal("expected normalized HasVMRoute=true")
	}

	rawYAML, err := loaded.Runtime("127.0.0.1:19999", "secret-token", "Ethernet")
	if err != nil {
		t.Fatalf("Runtime: %v", err)
	}
	var parsed map[string]any
	if err := yaml.Unmarshal(rawYAML, &parsed); err != nil {
		t.Fatalf("unmarshal generated YAML: %v", err)
	}
	if parsed["interface-name"] != "Ethernet" || parsed["unified-delay"] != true {
		t.Fatalf("unexpected runtime headers: iface=%v unified-delay=%v", parsed["interface-name"], parsed["unified-delay"])
	}
	rulesSlice, _ := parsed["rules"].([]any)
	var rules []string
	for _, r := range rulesSlice {
		rules = append(rules, r.(string))
	}
	if rules[len(rules)-1] != "MATCH,REJECT" {
		t.Fatalf("last rule = %q, want MATCH,REJECT", rules[len(rules)-1])
	}
	vmUser, _ := loaded.VMCredentials("macOS-Claude-1")
	if !slices.ContainsFunc(rules, func(r string) bool { return strings.HasPrefix(r, "IN-USER,"+vmUser+",") }) {
		t.Fatalf("missing VM IN-USER rule for %s in %v", vmUser, rules)
	}

	// Refresh dropping exitUS without confirmation must return RouteRemovedError and preserve store.
	shrunkYAML := strings.ReplaceAll(srcYAML, "Exit-US", "Other-UK")
	shrunkYAML = strings.ReplaceAll(shrunkYAML, "203.0.113.10", "203.0.113.20")
	if _, err := loaded.ImportWithPruned("Main", "https://example.com/sub", []byte(shrunkYAML), "srcA", 6, ""); err == nil {
		t.Fatal("expected RouteRemovedError when active exit removed")
	}
	if _, ok := loaded.Find(exitUS); !ok {
		t.Fatal("store mutated after failed refresh")
	}
}
