package proxyhost

import (
	"encoding/json"
	"net"
	"strings"
	"testing"
	"time"
)

func TestAllocatorPortAllocationReuseAndRelease(t *testing.T) {
	st := HostState{
		Config: HostConfig{
			PortStart: 28910,
			PortEnd:   28920,
		},
		Assignments: map[string]VMAssignment{},
	}

	// Hold 28910 temporarily to verify allocator skips busy loopback ports.
	busyLn, err := net.Listen("tcp", "127.0.0.1:28910")
	if err != nil {
		t.Fatalf("listen busy port: %v", err)
	}
	defer busyLn.Close()

	nodeUS := ProxyNode{ID: "n-us", Name: "US Node", Protocol: "ss", Server: "us.example.com", Port: 443, Country: "US"}
	nodeJP := ProxyNode{ID: "n-jp", Name: "JP Node", Protocol: "vless", Server: "jp.example.com", Port: 443, Country: "JP"}

	a1, err := AssignVM(&st, "Claude-VM-A", nodeUS, time.Now())
	if err != nil {
		t.Fatalf("AssignVM A: %v", err)
	}
	if a1.LocalPort == 28910 {
		t.Fatalf("allocator picked busy port 28910")
	}
	if a1.LocalPort < 28911 || a1.LocalPort > 28920 {
		t.Fatalf("unexpected allocated port: %d", a1.LocalPort)
	}

	a2, err := AssignVM(&st, "Claude-VM-B", nodeJP, time.Now())
	if err != nil {
		t.Fatalf("AssignVM B: %v", err)
	}
	if a2.LocalPort == a1.LocalPort {
		t.Fatalf("two VMs collided on port %d", a2.LocalPort)
	}

	// Reassigning VM A (even case-insensitively) must preserve its dedicated port.
	a1Updated, err := AssignVM(&st, "claude-vm-a", nodeJP, time.Now())
	if err != nil {
		t.Fatalf("reassign A: %v", err)
	}
	if a1Updated.LocalPort != a1.LocalPort || a1Updated.NodeID != nodeJP.ID {
		t.Fatalf("reassign changed port (%d -> %d) or failed node swap", a1.LocalPort, a1Updated.LocalPort)
	}

	if !UnassignVM(&st, "CLAUDE-VM-A") {
		t.Fatal("expected UnassignVM to remove VM A")
	}
	if UnassignVM(&st, "missing-vm") {
		t.Fatal("expected false for missing VM")
	}
}

func TestGenerateCoreConfigMihomoSingBoxAndRedaction(t *testing.T) {
	nodes := map[string]ProxyNode{
		"n1": {
			ID:               "n1",
			Name:             "US Reality",
			Protocol:         "vless",
			Server:           "us.example.com",
			Port:             443,
			UUID:             "secret-uuid-999",
			Flow:             "xtls-rprx-vision",
			TLS:              true,
			SNI:              "cdn.example.com",
			RealityPublicKey: "secret-pbk-777",
			RealityShortID:   "aa11",
			Country:          "US",
		},
		"n2": {
			ID:       "n2",
			Name:     "JP SS",
			Protocol: "ss",
			Server:   "jp.example.com",
			Port:     8388,
			Method:   "aes-256-gcm",
			Password: "secret-ss-password",
			Country:  "JP",
		},
	}
	assignments := []VMAssignment{
		{VMName: "VM-One", LocalPort: 17891, NodeID: "n1", NodeName: "US Reality"},
		{VMName: "VM-Two", LocalPort: 17892, NodeID: "n2", NodeName: "JP SS"},
	}

	fileM, rawM, err := GenerateCoreConfig(CoreMihomo, assignments, nodes, false)
	if err != nil {
		t.Fatalf("GenerateCoreConfig(mihomo): %v", err)
	}
	if fileM != "mihomo-config.yaml" {
		t.Fatalf("filename = %s, want mihomo-config.yaml", fileM)
	}
	txtM := string(rawM)
	for _, want := range []string{"allow-lan: false", "ipv6: false", "127.0.0.1", "port: 17891", "port: 17892", "secret-uuid-999", "secret-pbk-777", "secret-ss-password", "MATCH,REJECT"} {
		if !strings.Contains(txtM, want) {
			t.Fatalf("mihomo config missing %q:\n%s", want, txtM)
		}
	}

	_, redactedM, err := GenerateCoreConfig(CoreMihomo, assignments, nodes, true)
	if err != nil {
		t.Fatalf("GenerateCoreConfig(mihomo redacted): %v", err)
	}
	if strings.Contains(string(redactedM), "secret-uuid-999") || strings.Contains(string(redactedM), "secret-pbk-777") || strings.Contains(string(redactedM), "secret-ss-password") {
		t.Fatalf("redacted mihomo preview leaked credentials:\n%s", redactedM)
	}

	fileS, rawS, err := GenerateCoreConfig(CoreSingBox, assignments, nodes, false)
	if err != nil {
		t.Fatalf("GenerateCoreConfig(sing-box): %v", err)
	}
	if fileS != "singbox-config.json" {
		t.Fatalf("filename = %s, want singbox-config.json", fileS)
	}
	var doc struct {
		Inbounds  []map[string]any `json:"inbounds"`
		Outbounds []map[string]any `json:"outbounds"`
		Route     struct {
			Rules []map[string]any `json:"rules"`
			Final string           `json:"final"`
		} `json:"route"`
	}
	if err := json.Unmarshal(rawS, &doc); err != nil {
		t.Fatalf("invalid sing-box JSON: %v", err)
	}
	if len(doc.Inbounds) != 2 || len(doc.Outbounds) != 2 || len(doc.Route.Rules) != 3 || doc.Route.Final != "" {
		t.Fatalf("unexpected sing-box 1.11+ structure: %+v", doc)
	}
	if doc.Route.Rules[0]["action"] != "route" || doc.Route.Rules[2]["action"] != "reject" {
		t.Fatalf("expected sing-box route/reject actions, got %+v", doc.Route.Rules)
	}
	vlessTLS, _ := doc.Outbounds[0]["tls"].(map[string]any)
	utlsMap, _ := vlessTLS["utls"].(map[string]any)
	if utlsMap["enabled"] != true || utlsMap["fingerprint"] != "chrome" {
		t.Fatalf("expected Reality outbound to default uTLS fingerprint to chrome, got %+v", vlessTLS)
	}
	if _, hasTLS := doc.Outbounds[1]["tls"]; hasTLS {
		t.Fatalf("expected shadowsocks outbound to omit tls block, got %+v", doc.Outbounds[1])
	}
	if DetectCoreType("C:\\tools\\sing-box.exe", CoreAuto) != CoreSingBox {
		t.Fatal("DetectCoreType failed to detect sing-box")
	}
	if DetectCoreType("C:\\tools\\mihomo.exe", CoreAuto) != CoreMihomo {
		t.Fatal("DetectCoreType failed to detect mihomo")
	}

	if !strings.Contains(txtM, `client-fingerprint: "chrome"`) {
		t.Fatalf("expected Mihomo Reality outbound with empty Fingerprint to default client-fingerprint to chrome:\n%s", txtM)
	}
	nodesForceTLS := map[string]ProxyNode{
		"ss-tls":    {ID: "ss-tls", Name: "SS", Protocol: "ss", Server: "s.example.com", Port: 443, Method: "aes-256-gcm", Password: "p", TLS: true},
		"socks-tls": {ID: "socks-tls", Name: "Socks", Protocol: "socks5", Server: "k.example.com", Port: 1080, TLS: true},
	}
	_, rawBadTLS, err := GenerateCoreConfig(CoreSingBox, []VMAssignment{
		{VMName: "A", LocalPort: 18001, NodeID: "ss-tls"},
		{VMName: "B", LocalPort: 18002, NodeID: "socks-tls"},
	}, nodesForceTLS, false)
	if err != nil {
		t.Fatalf("GenerateCoreConfig(sing-box ss/socks): %v", err)
	}
	var doc2 struct {
		Outbounds []map[string]any `json:"outbounds"`
	}
	if err := json.Unmarshal(rawBadTLS, &doc2); err != nil {
		t.Fatal(err)
	}
	for _, ob := range doc2.Outbounds {
		if _, has := ob["tls"]; has {
			t.Fatalf("ss/socks5 sing-box outbound must omit tls object: %+v", ob)
		}
	}
}
