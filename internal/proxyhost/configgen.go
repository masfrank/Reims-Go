package proxyhost

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// DetectCoreType resolves the external proxy kernel flavor from explicit settings or binary name.
func DetectCoreType(corePath string, configured CoreType) CoreType {
	if configured == CoreMihomo || configured == CoreSingBox {
		return configured
	}
	base := strings.ToLower(filepath.Base(strings.TrimSpace(corePath)))
	if strings.Contains(base, "sing-box") || strings.Contains(base, "singbox") {
		return CoreSingBox
	}
	return CoreMihomo
}

// GenerateCoreConfig builds a loopback-only external core config containing only assigned VMs.
func GenerateCoreConfig(coreType CoreType, assignments []VMAssignment, nodes map[string]ProxyNode, redact bool) (string, []byte, error) {
	resolved := coreType
	if resolved != CoreSingBox {
		resolved = CoreMihomo
	}
	sorted := append([]VMAssignment(nil), assignments...)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].LocalPort != sorted[j].LocalPort {
			return sorted[i].LocalPort < sorted[j].LocalPort
		}
		return sorted[i].VMName < sorted[j].VMName
	})
	for _, a := range sorted {
		if _, ok := nodes[a.NodeID]; !ok {
			return "", nil, fmt.Errorf("VM %q references missing node %q", a.VMName, a.NodeID)
		}
	}
	if resolved == CoreSingBox {
		data, err := generateSingBoxConfig(sorted, nodes, redact)
		return "singbox-config.json", data, err
	}
	return "mihomo-config.yaml", generateMihomoConfig(sorted, nodes, redact), nil
}

func redactNodeForPreview(n ProxyNode) ProxyNode {
	out := n
	if out.Password != "" {
		out.Password = "[REDACTED]"
	}
	if out.UUID != "" {
		out.UUID = "[REDACTED]"
	}
	if out.Username != "" {
		out.Username = "[REDACTED]"
	}
	if out.ObfsPassword != "" {
		out.ObfsPassword = "[REDACTED]"
	}
	if out.RealityPublicKey != "" {
		out.RealityPublicKey = "[REDACTED]"
	}
	if out.RealityShortID != "" {
		out.RealityShortID = "[REDACTED]"
	}
	return out
}

func generateMihomoConfig(assignments []VMAssignment, nodes map[string]ProxyNode, redact bool) []byte {
	var b bytes.Buffer
	b.WriteString("allow-lan: false\n")
	b.WriteString("bind-address: \"127.0.0.1\"\n")
	b.WriteString("ipv6: false\n")
	b.WriteString("mode: rule\n")
	b.WriteString("log-level: warning\n")

	if len(assignments) == 0 {
		b.WriteString("listeners: []\n")
		b.WriteString("proxies: []\n")
		b.WriteString("rules:\n  - \"MATCH,REJECT\"\n")
		return b.Bytes()
	}

	b.WriteString("listeners:\n")
	for i, a := range assignments {
		inName := fmt.Sprintf("vm-in-%d-%d", i+1, a.LocalPort)
		outName := fmt.Sprintf("vm-out-%d-%d", i+1, a.LocalPort)
		fmt.Fprintf(&b, "  - name: %s\n", strconv.Quote(inName))
		b.WriteString("    type: socks\n")
		b.WriteString("    listen: \"127.0.0.1\"\n")
		fmt.Fprintf(&b, "    port: %d\n", a.LocalPort)
		fmt.Fprintf(&b, "    proxy: %s\n", strconv.Quote(outName))
	}

	b.WriteString("proxies:\n")
	for i, a := range assignments {
		n := nodes[a.NodeID]
		if redact {
			n = redactNodeForPreview(n)
		}
		outName := fmt.Sprintf("vm-out-%d-%d", i+1, a.LocalPort)
		writeMihomoProxy(&b, outName, n)
	}
	b.WriteString("rules:\n")
	b.WriteString("  - \"MATCH,REJECT\"\n")
	return b.Bytes()
}

func writeMihomoProxy(b *bytes.Buffer, outName string, n ProxyNode) {
	fmt.Fprintf(b, "  - name: %s\n", strconv.Quote(outName))
	pType := n.Protocol
	if pType == "socks5" {
		pType = "socks5"
	}
	fmt.Fprintf(b, "    type: %s\n", strconv.Quote(pType))
	fmt.Fprintf(b, "    server: %s\n", strconv.Quote(n.Server))
	fmt.Fprintf(b, "    port: %d\n", n.Port)

	switch n.Protocol {
	case "ss":
		method := n.Method
		if method == "" {
			method = "aes-256-gcm"
		}
		fmt.Fprintf(b, "    cipher: %s\n", strconv.Quote(method))
		fmt.Fprintf(b, "    password: %s\n", strconv.Quote(n.Password))
		if n.Plugin != "" {
			fmt.Fprintf(b, "    plugin: %s\n", strconv.Quote(n.Plugin))
		}
	case "vmess":
		fmt.Fprintf(b, "    uuid: %s\n", strconv.Quote(n.UUID))
		fmt.Fprintf(b, "    alterId: %d\n", n.AlterID)
		cipher := n.Method
		if cipher == "" {
			cipher = "auto"
		}
		fmt.Fprintf(b, "    cipher: %s\n", strconv.Quote(cipher))
	case "vless":
		fmt.Fprintf(b, "    uuid: %s\n", strconv.Quote(n.UUID))
		if n.Flow != "" {
			fmt.Fprintf(b, "    flow: %s\n", strconv.Quote(n.Flow))
		}
	case "trojan", "hysteria2":
		fmt.Fprintf(b, "    password: %s\n", strconv.Quote(n.Password))
		if n.Protocol == "hysteria2" && n.Obfs != "" {
			fmt.Fprintf(b, "    obfs: %s\n", strconv.Quote(n.Obfs))
			if n.ObfsPassword != "" {
				fmt.Fprintf(b, "    obfs-password: %s\n", strconv.Quote(n.ObfsPassword))
			}
		}
	case "socks5", "http":
		if n.Username != "" {
			fmt.Fprintf(b, "    username: %s\n", strconv.Quote(n.Username))
		}
		if n.Password != "" {
			fmt.Fprintf(b, "    password: %s\n", strconv.Quote(n.Password))
		}
	}

	if n.TLS {
		b.WriteString("    tls: true\n")
	}
	if n.SNI != "" {
		fmt.Fprintf(b, "    servername: %s\n", strconv.Quote(n.SNI))
		if n.Protocol == "trojan" || n.Protocol == "hysteria2" {
			fmt.Fprintf(b, "    sni: %s\n", strconv.Quote(n.SNI))
		}
	}
	if n.SkipCertVerify {
		b.WriteString("    skip-cert-verify: true\n")
	}
	fp := strings.TrimSpace(n.Fingerprint)
	if fp == "" && n.RealityPublicKey != "" {
		fp = "chrome"
	}
	if fp != "" {
		fmt.Fprintf(b, "    client-fingerprint: %s\n", strconv.Quote(fp))
	}
	if len(n.ALPN) > 0 {
		b.WriteString("    alpn:\n")
		for _, a := range n.ALPN {
			fmt.Fprintf(b, "      - %s\n", strconv.Quote(a))
		}
	}
	if n.Network != "" && n.Network != "tcp" {
		fmt.Fprintf(b, "    network: %s\n", strconv.Quote(n.Network))
	}
	if n.Network == "ws" && (n.WSPath != "" || n.WSHost != "") {
		b.WriteString("    ws-opts:\n")
		if n.WSPath != "" {
			fmt.Fprintf(b, "      path: %s\n", strconv.Quote(n.WSPath))
		}
		if n.WSHost != "" {
			b.WriteString("      headers:\n")
			fmt.Fprintf(b, "        Host: %s\n", strconv.Quote(n.WSHost))
		}
	}
	if n.Network == "grpc" && n.GRPCServiceName != "" {
		b.WriteString("    grpc-opts:\n")
		fmt.Fprintf(b, "      grpc-service-name: %s\n", strconv.Quote(n.GRPCServiceName))
	}
	if n.RealityPublicKey != "" {
		b.WriteString("    reality-opts:\n")
		fmt.Fprintf(b, "      public-key: %s\n", strconv.Quote(n.RealityPublicKey))
		if n.RealityShortID != "" {
			fmt.Fprintf(b, "      short-id: %s\n", strconv.Quote(n.RealityShortID))
		}
	}
}

func generateSingBoxConfig(assignments []VMAssignment, nodes map[string]ProxyNode, redact bool) ([]byte, error) {
	inbounds := make([]map[string]any, 0, len(assignments))
	outbounds := make([]map[string]any, 0, len(assignments))
	rules := make([]map[string]any, 0, len(assignments)+1)

	for i, a := range assignments {
		inTag := fmt.Sprintf("in-vm-%d", i+1)
		outTag := fmt.Sprintf("out-vm-%d", i+1)
		inbounds = append(inbounds, map[string]any{
			"type":        "socks",
			"tag":         inTag,
			"listen":      "127.0.0.1",
			"listen_port": a.LocalPort,
		})
		n := nodes[a.NodeID]
		if redact {
			n = redactNodeForPreview(n)
		}
		outbounds = append(outbounds, buildSingBoxOutbound(outTag, n))
		rules = append(rules, map[string]any{
			"inbound":  []string{inTag},
			"action":   "route",
			"outbound": outTag,
		})
	}
	rules = append(rules, map[string]any{
		"network": []string{"tcp", "udp"},
		"action":  "reject",
	})

	doc := map[string]any{
		"log":       map[string]any{"level": "warn"},
		"inbounds":  inbounds,
		"outbounds": outbounds,
		"route": map[string]any{
			"rules": rules,
		},
	}
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(raw, '\n'), nil
}

func buildSingBoxOutbound(tag string, n ProxyNode) map[string]any {
	out := map[string]any{
		"tag":         tag,
		"server":      n.Server,
		"server_port": n.Port,
	}
	switch n.Protocol {
	case "ss":
		method := n.Method
		if method == "" {
			method = "aes-256-gcm"
		}
		out["type"] = "shadowsocks"
		out["method"] = method
		out["password"] = n.Password
		if n.Plugin != "" {
			out["plugin"] = n.Plugin
		}
	case "vmess":
		cipher := n.Method
		if cipher == "" {
			cipher = "auto"
		}
		out["type"] = "vmess"
		out["uuid"] = n.UUID
		out["security"] = cipher
		out["alter_id"] = n.AlterID
	case "vless":
		out["type"] = "vless"
		out["uuid"] = n.UUID
		if n.Flow != "" {
			out["flow"] = n.Flow
		}
	case "trojan":
		out["type"] = "trojan"
		out["password"] = n.Password
	case "hysteria2":
		out["type"] = "hysteria2"
		out["password"] = n.Password
		if n.Obfs != "" {
			out["obfs"] = map[string]any{
				"type":     n.Obfs,
				"password": n.ObfsPassword,
			}
		}
	case "socks5":
		out["type"] = "socks"
		if n.Username != "" {
			out["username"] = n.Username
		}
		if n.Password != "" {
			out["password"] = n.Password
		}
	default:
		out["type"] = "http"
		if n.Username != "" {
			out["username"] = n.Username
		}
		if n.Password != "" {
			out["password"] = n.Password
		}
	}

	supportsTLS := n.Protocol != "ss" && n.Protocol != "socks5"
	if supportsTLS && (n.TLS || n.RealityPublicKey != "") {
		tlsObj := map[string]any{"enabled": true}
		if n.SNI != "" {
			tlsObj["server_name"] = n.SNI
		}
		if n.SkipCertVerify {
			tlsObj["insecure"] = true
		}
		if len(n.ALPN) > 0 {
			tlsObj["alpn"] = n.ALPN
		}
		fp := strings.TrimSpace(n.Fingerprint)
		if fp == "" && n.RealityPublicKey != "" {
			fp = "chrome"
		}
		if fp != "" {
			tlsObj["utls"] = map[string]any{
				"enabled":     true,
				"fingerprint": fp,
			}
		}
		if n.RealityPublicKey != "" {
			tlsObj["reality"] = map[string]any{
				"enabled":    true,
				"public_key": n.RealityPublicKey,
				"short_id":   n.RealityShortID,
			}
		}
		out["tls"] = tlsObj
	}

	switch n.Network {
	case "ws":
		ws := map[string]any{"type": "ws"}
		if n.WSPath != "" {
			ws["path"] = n.WSPath
		}
		if n.WSHost != "" {
			ws["headers"] = map[string]any{"Host": n.WSHost}
		}
		out["transport"] = ws
	case "grpc":
		grpc := map[string]any{"type": "grpc"}
		if n.GRPCServiceName != "" {
			grpc["service_name"] = n.GRPCServiceName
		}
		out["transport"] = grpc
	}
	return out
}
