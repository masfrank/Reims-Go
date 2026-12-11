package proxyhost

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestParseSubscriptionFormatsAndSecretsRedaction(t *testing.T) {
	vmessJSON, _ := json.Marshal(map[string]any{
		"v":    "2",
		"ps":   "🇺🇸 US Los Angeles 01",
		"add":  "us1.example.com",
		"port": "443",
		"id":   "11111111-2222-3333-4444-555555555555",
		"aid":  0,
		"net":  "ws",
		"host": "cdn.example.com",
		"path": "/ws",
		"tls":  "tls",
	})
	ssCred := base64.RawURLEncoding.EncodeToString([]byte("aes-256-gcm:ss-pass-secret"))
	plainList := strings.Join([]string{
		"ss://" + ssCred + "@jp.example.com:8388#🇯🇵 Japan Tokyo 01",
		"vmess://" + base64.StdEncoding.EncodeToString(vmessJSON),
		"vless://aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee@sg.example.com:443?security=reality&pbk=pubKey123&sid=ab12&fp=chrome&sni=www.cloudflare.com&type=tcp&flow=xtls-rprx-vision#🇸🇬 Singapore Reality",
		"trojan://trojanPass@hk.example.com:443?sni=hk.example.com#🇭🇰 Hong Kong Direct",
		"hy2://hy2Pass@ru.example.com:8443?obfs=salamander&obfs-password=obfsSecret&sni=ru.example.com#Russia Moscow",
	}, "\n")

	t.Run("plain URI list", func(t *testing.T) {
		nodes, format, err := ParseSubscription(plainList)
		if err != nil {
			t.Fatalf("ParseSubscription(plain): %v", err)
		}
		if format != "uri-list" || len(nodes) != 5 {
			t.Fatalf("got format=%s len=%d, want uri-list/5", format, len(nodes))
		}
		if nodes[0].Protocol != "ss" || nodes[0].Country != "JP" || nodes[0].HighRisk {
			t.Fatalf("unexpected ss node: %+v", nodes[0])
		}
		if nodes[1].Protocol != "vmess" || nodes[1].Country != "US" || nodes[1].Network != "ws" || !nodes[1].TLS {
			t.Fatalf("unexpected vmess node: %+v", nodes[1])
		}
		if nodes[2].Protocol != "vless" || nodes[2].RealityPublicKey != "pubKey123" || nodes[2].Country != "SG" || nodes[2].HighRisk {
			t.Fatalf("unexpected vless node: %+v", nodes[2])
		}
		if nodes[3].Country != "HK" || !nodes[3].HighRisk {
			t.Fatalf("expected HK node flagged HighRisk, got %+v", nodes[3])
		}
		if nodes[4].Country != "RU" || !nodes[4].HighRisk || nodes[4].ObfsPassword != "obfsSecret" {
			t.Fatalf("expected RU node flagged HighRisk with obfsPassword, got %+v", nodes[4])
		}
		redRaw, _ := json.Marshal(nodes[2].Redacted())
		if strings.Contains(string(redRaw), "pubKey123") || strings.Contains(string(redRaw), "aaaaaaaa") {
			t.Fatalf("RedactedNode leaked secret fields: %s", redRaw)
		}
	})

	t.Run("base64 URI list", func(t *testing.T) {
		b64 := base64.StdEncoding.EncodeToString([]byte(plainList))
		nodes, format, err := ParseSubscription(b64)
		if err != nil {
			t.Fatalf("ParseSubscription(base64): %v", err)
		}
		if format != "base64-uri" || len(nodes) != 5 {
			t.Fatalf("got format=%s len=%d, want base64-uri/5", format, len(nodes))
		}
	})

	t.Run("clash YAML block and inline flow", func(t *testing.T) {
		yamlFeed := `
port: 7890
proxies:
  - name: "日本-东京-WS"
    type: vless
    server: nrt.example.org
    port: 443
    uuid: 12345678-1234-1234-1234-123456789012
    network: ws
    tls: true
    servername: nrt.example.org
    ws-opts:
      path: /ray
      headers:
        Host: nrt.example.org
    alpn:
      - h2
      - http/1.1
  - {name: "中国-上海-中转", type: ss, server: sh.example.org, port: 443, cipher: aes-128-gcm, password: "inline-secret-password"}
  - name: "SG-gRPC"
    type: trojan
    server: sg2.example.org
    port: 443
    password: tr-secret-password
    network: grpc
    grpc-opts:
      grpc-service-name: gun
proxy-groups:
  - name: Proxy
    type: select
`
		nodes, format, err := ParseSubscription(yamlFeed)
		if err != nil {
			t.Fatalf("ParseSubscription(yaml): %v", err)
		}
		if format != "clash-yaml" || len(nodes) != 3 {
			t.Fatalf("got format=%s len=%d, want clash-yaml/3", format, len(nodes))
		}
		if nodes[0].Country != "JP" || nodes[0].WSPath != "/ray" || nodes[0].WSHost != "nrt.example.org" || len(nodes[0].ALPN) != 2 {
			t.Fatalf("unexpected yaml block vless node: %+v", nodes[0])
		}
		if nodes[1].Country != "CN" || !nodes[1].HighRisk || nodes[1].Password != "inline-secret-password" {
			t.Fatalf("unexpected yaml inline ss node: %+v", nodes[1])
		}
		if nodes[2].Country != "SG" || nodes[2].GRPCServiceName != "gun" {
			t.Fatalf("unexpected yaml grpc trojan node: %+v", nodes[2])
		}
	})

	t.Run("sing-box JSON outbounds", func(t *testing.T) {
		sbFeed := `{
  "outbounds": [
    {"type": "direct", "tag": "direct"},
    {"type": "vless", "tag": "UK London Node", "server": "uk.example.com", "server_port": 443, "uuid": "u-1", "tls": {"enabled": true, "server_name": "uk.example.com"}}
  ]
}`
		nodes, format, err := ParseSubscription(sbFeed)
		if err != nil {
			t.Fatalf("ParseSubscription(sing-box): %v", err)
		}
		if format != "sing-box-json" || len(nodes) != 1 || nodes[0].Country != "GB" || !nodes[0].TLS {
			t.Fatalf("unexpected sing-box nodes: format=%s nodes=%+v", format, nodes)
		}
	})

	t.Run("invalid payloads fail cleanly", func(t *testing.T) {
		if _, _, err := ParseSubscription("not a valid subscription"); err == nil {
			t.Fatal("expected error for invalid subscription payload")
		}
	})
}

func TestFetchSubscriptionURLRedactsTokensOnError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("socks5://127.0.0.1:1080#US-Test\n"))
	}))
	defer srv.Close()

	body, err := FetchSubscriptionURL(context.Background(), srv.URL+"/sub?token=supersecret", "")
	if err != nil {
		t.Fatalf("FetchSubscriptionURL: %v", err)
	}
	if !strings.Contains(string(body), "US-Test") {
		t.Fatalf("unexpected body: %s", body)
	}

	srv.Close()
	_, err = FetchSubscriptionURL(context.Background(), srv.URL+"/sub?token=TOP_SECRET_TOKEN", "")
	if err == nil {
		t.Fatal("expected error for closed server")
	}
	if strings.Contains(err.Error(), "TOP_SECRET_TOKEN") {
		t.Fatalf("FetchSubscriptionURL leaked query secret in error: %v", err)
	}
}

func TestPhase6ParserEdgeCases(t *testing.T) {
	ssUserPass := base64.RawURLEncoding.EncodeToString([]byte("aes-256-gcm:p+w/d"))
	feed := strings.Join([]string{
		"ss://" + ssUserPass + "@ss.example.com:8388/?plugin=obfs-local%3Bobfs%3Dhttp#US+Plus%20Node",
		"trojan://user:pass%231@tr.example.com:443?sni=tr.example.com#TrojanColon",
		"hy2://hyPass@hy.example.com?sni=hy.example.com#HyDefaultPort",
	}, "\n")
	nodes, _, err := ParseSubscription(feed)
	if err != nil || len(nodes) != 3 {
		t.Fatalf("ParseSubscription URI edge cases = (len=%d, err=%v)", len(nodes), err)
	}
	if nodes[0].Name != "US+Plus Node" || nodes[0].Password != "p+w/d" || nodes[0].Plugin != "obfs-local" {
		t.Fatalf("SS edge case = %+v", nodes[0])
	}
	if nodes[1].Password != "user:pass#1" {
		t.Fatalf("Trojan colon password = %q, want user:pass#1", nodes[1].Password)
	}
	if nodes[2].Port != 443 {
		t.Fatalf("Hysteria2 default port = %d, want 443", nodes[2].Port)
	}

	yamlNumeric := `proxies:
  - name: "NumericFields"
    type: vless
    server: num.example.com
    port: 443
    uuid: 12345678
    reality-opts:
      public-key: 99887766
      short-id: 012345
    ws-opts:
      path: /ws
      headers:
        host: cdn.example.com
`
	ynodes, _, err := ParseSubscription(yamlNumeric)
	if err != nil || len(ynodes) != 1 {
		t.Fatalf("ParseSubscription YAML numeric = (len=%d, err=%v)", len(ynodes), err)
	}
	if ynodes[0].UUID != "12345678" || ynodes[0].RealityPublicKey != "99887766" || ynodes[0].RealityShortID != "012345" || ynodes[0].WSHost != "cdn.example.com" {
		t.Fatalf("YAML numeric/leading-zero/lower-host = %+v", ynodes[0])
	}

	sbALPN := `{"outbounds":[{"type":"vless","tag":"US-SB","server":"sb.example.com","server_port":443,"uuid":"u-sb","tls":{"enabled":true,"server_name":"sb.example.com","alpn":["h2","http/1.1"]},"transport":{"type":"ws","path":"/p","headers":{"host":"edge.example.com"}}}]}`
	snodes, _, err := ParseSubscription(sbALPN)
	if err != nil || len(snodes) != 1 {
		t.Fatalf("ParseSubscription sing-box ALPN = (len=%d, err=%v)", len(snodes), err)
	}
	if len(snodes[0].ALPN) != 2 || snodes[0].ALPN[0] != "h2" || snodes[0].WSHost != "edge.example.com" {
		t.Fatalf("sing-box ALPN/lower-host = %+v", snodes[0])
	}
}
