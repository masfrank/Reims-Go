package managedproxy

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestParseClashYAMLWithAnchorsInlineProviderAndSecurityGuards(t *testing.T) {
	yamlData := "\ufeff" + `
dns:
  proxy-server-nameserver:
    - https://223.5.5.5/dns-query#DIRECT
    - http://127.0.0.1/insecure
    - https://1.12.12.12/dns-query
proxies:
  - name: "剩余流量: 99 GB"
    type: ss
    server: 8.8.8.8
    port: 8
    cipher: aes-128-gcm
    password: secret
  - name: LocalPort
    type: socks5
    server: 127.1
    port: 7890
  - name: Relay-HK
    type: vless
    server: hk.example.com
    port: 443
    uid: 11111111-1111-1111-1111-111111111111
    tls: true
    network: ws
    ws-path: /ws
    ws-headers:
      host: hk.cdn.example.com
    reality-opts:
      public-key: pubkey123
      short-id: abcd
  - name: Exit-US
    type: hysteria2
    server: us.example.com
    port: 443
    password: hy-pw
    mport: 4000-4010/5000
    pinSHA256: aa:bb:cc:dd:ee:ff:00:11:22:33:44:55:66:77:88:99:aa:bb:cc:dd:ee:ff:00:11:22:33:44:55:66:77:88:99
    dialer-proxy: AutoRelayGroup
proxy-groups:
  - name: AutoRelayGroup
    type: fallback
    proxies:
      - Relay-HK
      - Backup-SG
proxy-providers:
  inline_nodes:
    type: inline
    payload:
      - name: Backup-SG
        type: trojan
        server: sg.example.com
        port: 443
        password: tp
`
	relays := map[string]*RelayGroup{}
	nodes, skipped, err := ParseSourceNodes([]byte(yamlData), "src1", relays)
	if err != nil {
		t.Fatalf("ParseSourceNodes: %v", err)
	}
	if len(nodes) != 3 {
		t.Fatalf("got %d usable nodes, want 3 (skipped=%+v)", len(nodes), skipped)
	}
	if len(skipped) != 2 {
		t.Fatalf("got %d skipped nodes, want 2: %+v", len(skipped), skipped)
	}
	byName := map[string]Node{}
	for _, n := range nodes {
		byName[n.Name] = n
	}
	hk := byName["Relay-HK"]
	if hk.Config["uuid"] != "11111111-1111-1111-1111-111111111111" {
		t.Fatalf("uid not normalized to uuid: %+v", hk.Config)
	}
	if hk.Config["client-fingerprint"] != "chrome" {
		t.Fatalf("reality default fingerprint = %v, want chrome", hk.Config["client-fingerprint"])
	}
	wsOpts, _ := hk.Config["ws-opts"].(map[string]any)
	if wsOpts["path"] != "/ws" {
		t.Fatalf("legacy ws-path not normalized: %+v", hk.Config)
	}
	us := byName["Exit-US"]
	if us.Config["ports"] != "4000-4010,5000" {
		t.Fatalf("hysteria2 mport = %v", us.Config["ports"])
	}
	dialerID, _ := us.Config["dialer-proxy"].(string)
	if !strings.HasPrefix(dialerID, "relay-") || us.NeedsRelay() || len(relays) != 1 || relays[dialerID] == nil {
		t.Fatalf("expected Exit-US dialer-proxy to point to resolved imported relay group, dialer=%q relays=%+v", dialerID, relays)
	}

	dnsList, err := subscriptionNodeDNS([]byte(yamlData))
	if err != nil {
		t.Fatalf("subscriptionNodeDNS: %v", err)
	}
	if len(dnsList) != 2 || dnsList[0] != "https://223.5.5.5/dns-query" {
		t.Fatalf("unexpected filtered node DNS: %v", dnsList)
	}
}

func TestParseShareLinksBase64AndMultiProtocol(t *testing.T) {
	vmessJSON := `{"v":"2","ps":"JP-VMess","add":"jp.example.com","port":"443","id":"22222222-2222-2222-2222-222222222222","aid":"0","scy":"aes-128-gcm","net":"ws","host":"ws.jp.example.com","path":"/vm","tls":"tls","sni":"ws.jp.example.com"}`
	links := strings.Join([]string{
		"trojan://pass%3Aword@tr.example.com:443?sni=tr.example.com&type=ws&path=%2Ftr&host=cdn.tr.example.com#HK-Trojan",
		"vless://33333333-3333-3333-3333-333333333333@rl.example.com:443?security=reality&pbk=pubkey&sid=01ab&sni=www.apple.com&fp=firefox#US-Reality",
		"vmess://" + base64.StdEncoding.EncodeToString([]byte(vmessJSON)),
		"ss://" + base64.RawURLEncoding.EncodeToString([]byte("aes-256-gcm:pass+123")) + "@ss.example.com:8388?plugin=obfs-local%3Bobfs%3Dtls%3Bobfs-host%3Dcdn.example.com#SG-SS",
		"hy2://pw@hy.example.com:443,5000-5005?sni=hy.example.com#US-HY2",
		"tuic://44444444-4444-4444-4444-444444444444:secret@tu.example.com:8443?congestion_control=bbr#CA-TUIC",
		"anytls://atpw@at.example.com:443?sni=at.example.com#DE-AnyTLS",
		"socks5://user:pw@198.51.100.10:1080#US-Socks5",
	}, "\n")
	encoded := base64.StdEncoding.EncodeToString([]byte(links))
	relays := map[string]*RelayGroup{}
	nodes, skipped, err := ParseSourceNodes([]byte(encoded), "sub1", relays)
	if err != nil {
		t.Fatalf("ParseSourceNodes(base64): %v (skipped=%+v)", err, skipped)
	}
	if len(nodes) != 8 || len(skipped) != 0 {
		t.Fatalf("nodes=%d skipped=%d (%+v)", len(nodes), len(skipped), skipped)
	}
	if nodes[3].Config["password"] != "pass+123" {
		t.Fatalf("SS password + preservation failed: %v", nodes[3].Config["password"])
	}
	if nodes[4].Config["ports"] != "443,5000-5005" {
		t.Fatalf("hy2 multi-port = %v", nodes[4].Config["ports"])
	}
}

func TestImportRejectsUnsafeLocalPaths(t *testing.T) {
	badYAML := `
proxies:
  - name: BadSSH
    type: ssh
    server: 198.51.100.2
    port: 22
    username: root
    private-key: C:\Users\victim\.ssh\id_rsa
`
	if _, _, err := ParseSourceNodes([]byte(badYAML), "s", map[string]*RelayGroup{}); err == nil {
		t.Fatal("expected SSH file-path private-key to be rejected")
	}
}
