package managedproxy

import (
	"encoding/json"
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

func TestStoreDefaultsMigrationDirectHopAndVM3Hop(t *testing.T) {
	def := DefaultStore()
	if def.Version != 2 || def.BindPhysicalInterface {
		t.Fatalf("DefaultStore() = (Version=%d, BindPhysicalInterface=%v), want (2, false)", def.Version, def.BindPhysicalInterface)
	}
	v1Raw, _ := json.Marshal(map[string]any{
		"version":                 1,
		"port":                    17896,
		"auth":                    strings.Repeat("a", 48),
		"bind_physical_interface": true,
	})
	migrated, err := parseStore(v1Raw)
	if err != nil {
		t.Fatalf("parseStore(v1) error: %v", err)
	}
	if migrated.Version != 2 || migrated.BindPhysicalInterface {
		t.Fatalf("migrated store = (Version=%d, BindPhysicalInterface=%v), want (2, false)", migrated.Version, migrated.BindPhysicalInterface)
	}

	// Unresolved dialer-proxy node should work in direct single-hop mode and strip dialer-proxy.
	s := DefaultStore()
	directYAML := `
proxy-groups:
  - name: TransitPool
    type: select
    proxies:
      - Hop-A
      - Hop-B
proxies:
  - name: Home-ISP
    type: socks5
    server: 198.51.100.50
    port: 1080
    dialer-proxy: TransitPool
  - name: Hop-A
    type: socks5
    server: 198.51.100.51
    port: 1081
  - name: Hop-B
    type: socks5
    server: 198.51.100.52
    port: 1082
`
	if _, err := s.ImportWithPruned("ISP", "", []byte(directYAML), "", 0, ""); err != nil {
		t.Fatalf("ImportWithPruned: %v", err)
	}
	var homeID, hopAID, hopBID string
	for _, n := range s.Sources[0].Nodes {
		switch n.Name {
		case "Home-ISP":
			homeID = n.ID
		case "Hop-A":
			hopAID = n.ID
		case "Hop-B":
			hopBID = n.ID
		}
	}
	if homeID == "" || hopAID == "" || hopBID == "" {
		t.Fatalf("missing imported node IDs")
	}
	if err := s.SetRouteHops([]RouteHop{{NodeID: homeID, Direct: true}}); err != nil {
		t.Fatalf("SetRouteHops direct failed: %v", err)
	}
	if err := s.SetVMRouteHops("macOS-3Hop", []RouteHop{{NodeID: hopAID}, {NodeID: hopBID}, {NodeID: homeID, Direct: true}}); err != nil {
		t.Fatalf("SetVMRouteHops 3-hop failed: %v", err)
	}
	raw, err := s.Runtime("", "", "")
	if err != nil {
		t.Fatalf("Runtime 3-hop + direct failed: %v", err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("yaml.Unmarshal runtime: %v", err)
	}
	proxies, _ := doc["proxies"].([]any)
	foundStrippedDirect := false
	foundVMHopB := false
	for _, p := range proxies {
		m, _ := p.(map[string]any)
		if m["name"] == homeID {
			if _, hasDialer := m["dialer-proxy"]; hasDialer {
				t.Fatalf("expected direct exit %s to strip dialer-proxy, got %v", homeID, m["dialer-proxy"])
			}
			foundStrippedDirect = true
		}
		if name, _ := m["name"].(string); strings.HasPrefix(name, "vm-") && strings.HasSuffix(name, hopBID) {
			foundVMHopB = true
		}
	}
	if !foundStrippedDirect || !foundVMHopB {
		t.Fatalf("foundStrippedDirect=%v foundVMHopB=%v in %+v", foundStrippedDirect, foundVMHopB, proxies)
	}

	// coreNameservers omits #REIMS when global Selected is empty.
	s.Selected = ""
	for _, ns := range s.coreNameservers() {
		if strings.Contains(ns, "#") {
			t.Fatalf("expected plain DoH URL when global Selected is empty, got %q", ns)
		}
	}

	// relayGroupMatches recognizes Mihomo REST casing ("URLTest", "Fallback").
	if !relayGroupMatches("URLTest", []string{"a", "b"}, ResolvedHop{Relay: &RelayGroup{Strategy: RelayStrategyURLTest}, Candidates: []string{"a", "b"}}) {
		t.Fatal("relayGroupMatches rejected URLTest")
	}
	if !relayGroupMatches("Fallback", []string{"a", "b"}, ResolvedHop{Relay: &RelayGroup{Strategy: RelayStrategyFallback}, Candidates: []string{"a", "b"}}) {
		t.Fatal("relayGroupMatches rejected Fallback")
	}
}
