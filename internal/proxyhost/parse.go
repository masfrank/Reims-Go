package proxyhost

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const maxSubscriptionBytes = 8 << 20 // 8 MiB limit for subscription downloads

// FetchSubscriptionURL downloads a subscription body over HTTP/HTTPS with bounded size
// and redacted URL errors.
func FetchSubscriptionURL(ctx context.Context, rawURL, httpProxy string) ([]byte, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, fmt.Errorf("subscription URL must be a valid http:// or https:// address")
	}
	tr := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
	}
	if strings.TrimSpace(httpProxy) != "" {
		pu, pErr := url.Parse(strings.TrimSpace(httpProxy))
		if pErr != nil || pu.Host == "" {
			return nil, fmt.Errorf("invalid subscription HTTP proxy URL")
		}
		tr.Proxy = http.ProxyURL(pu)
	}
	defer tr.CloseIdleConnections()

	client := &http.Client{
		Timeout:   20 * time.Second,
		Transport: tr,
	}
	reqCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("build subscription request (%s): invalid URL", SanitizeURLForLog(rawURL))
	}
	req.Header.Set("User-Agent", "Reims-ProxyHost/1.0 clash-meta")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch subscription %s failed", SanitizeURLForLog(rawURL))
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("subscription server returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxSubscriptionBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read subscription response failed")
	}
	if len(body) > maxSubscriptionBytes {
		return nil, fmt.Errorf("subscription payload exceeds 8 MiB limit")
	}
	return body, nil
}

// ParseSubscription detects Base64 URI lists, plain URI lists, Clash/Mihomo YAML, or sing-box JSON feeds.
func ParseSubscription(raw string) ([]ProxyNode, string, error) {
	trimmed := strings.TrimSpace(strings.TrimPrefix(raw, "\xef\xbb\xbf"))
	if trimmed == "" {
		return nil, "", errors.New("subscription content is empty")
	}

	if strings.HasPrefix(trimmed, "{") && strings.Contains(trimmed, `"outbounds"`) {
		nodes, err := parseSingBoxOutbounds(trimmed)
		if err != nil {
			return nil, "", err
		}
		if len(nodes) == 0 {
			return nil, "", errors.New("no supported proxy outbounds found in sing-box JSON")
		}
		assignStableIDs(nodes)
		return nodes, "sing-box-json", nil
	}

	if looksLikeClashYAML(trimmed) {
		nodes, err := parseClashYAML(trimmed)
		if err != nil {
			return nil, "", err
		}
		if len(nodes) == 0 {
			return nil, "", errors.New("no supported proxy entries found in Clash YAML")
		}
		assignStableIDs(nodes)
		return nodes, "clash-yaml", nil
	}

	if hasProxyURIScheme(trimmed) {
		nodes := parseURILines(trimmed)
		if len(nodes) == 0 {
			return nil, "", errors.New("no valid proxy URIs found in subscription")
		}
		assignStableIDs(nodes)
		return nodes, "uri-list", nil
	}

	if decoded, err := decodeBase64Flexible(trimmed); err == nil {
		text := strings.TrimSpace(string(decoded))
		if looksLikeClashYAML(text) {
			if nodes, err := parseClashYAML(text); err == nil && len(nodes) > 0 {
				assignStableIDs(nodes)
				return nodes, "clash-yaml", nil
			}
		}
		if hasProxyURIScheme(text) {
			nodes := parseURILines(text)
			if len(nodes) > 0 {
				assignStableIDs(nodes)
				return nodes, "base64-uri", nil
			}
		}
	}

	return nil, "", errors.New("unrecognized subscription format (supported: Base64/plain URIs, Clash YAML, sing-box JSON)")
}

func assignStableIDs(nodes []ProxyNode) {
	seen := make(map[string]int, len(nodes))
	for i := range nodes {
		n := &nodes[i]
		sum := sha256.Sum256([]byte(fmt.Sprintf("%s|%s|%d|%s", n.Protocol, n.Server, n.Port, n.Name)))
		base := "n-" + hex.EncodeToString(sum[:6])
		cnt := seen[base]
		seen[base] = cnt + 1
		if cnt > 0 {
			n.ID = fmt.Sprintf("%s-%d", base, cnt+1)
		} else {
			n.ID = base
		}
	}
}

func hasProxyURIScheme(s string) bool {
	for _, prefix := range []string{"ss://", "vmess://", "vless://", "trojan://", "hysteria2://", "hy2://", "socks5://", "socks://", "http://", "https://"} {
		if strings.Contains(strings.ToLower(s), prefix) {
			return true
		}
	}
	return false
}

func parseURILines(raw string) []ProxyNode {
	var out []ProxyNode
	for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if node, err := parseProxyURI(line); err == nil {
			out = append(out, node)
		}
	}
	return out
}

func looksLikeClashYAML(s string) bool {
	for _, line := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "proxies:") {
			return true
		}
	}
	return false
}

func parseSingBoxOutbounds(raw string) ([]ProxyNode, error) {
	var doc struct {
		Outbounds []map[string]any `json:"outbounds"`
	}
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		return nil, fmt.Errorf("parse sing-box JSON: %w", err)
	}
	var out []ProxyNode
	for _, item := range doc.Outbounds {
		if node, ok := mapToProxyNode(item, true); ok {
			out = append(out, node)
		}
	}
	return out, nil
}

func parseClashYAML(raw string) ([]ProxyNode, error) {
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	inProxies := false
	proxiesIndent := 0
	var items []map[string]any
	var cur map[string]any
	itemIndent := -1
	var nestedKey string
	nestedIndent := -1
	var listKey string

	flushCur := func() {
		if cur != nil {
			items = append(items, cur)
			cur = nil
		}
		itemIndent = -1
		nestedKey = ""
		nestedIndent = -1
		listKey = ""
	}

	for _, rawLine := range lines {
		clean := stripYAMLComment(rawLine)
		trimmed := strings.TrimSpace(clean)
		if trimmed == "" {
			continue
		}
		indent := countLeadingSpaces(clean)
		if !inProxies {
			if strings.HasPrefix(trimmed, "proxies:") {
				inProxies = true
				proxiesIndent = indent
				rest := strings.TrimSpace(strings.TrimPrefix(trimmed, "proxies:"))
				if rest == "[]" {
					return nil, nil
				}
			}
			continue
		}
		if indent <= proxiesIndent && !strings.HasPrefix(trimmed, "-") {
			break
		}
		if strings.HasPrefix(trimmed, "-") && (itemIndent == -1 || indent <= itemIndent) {
			afterDash := strings.TrimSpace(trimmed[1:])
			if listKey != "" && cur != nil && indent > itemIndent && !strings.Contains(afterDash, ":") && !strings.HasPrefix(afterDash, "{") {
				appendStringSliceField(cur, listKey, unquoteYAMLScalar(afterDash))
				continue
			}
			flushCur()
			itemIndent = indent
			if strings.HasPrefix(afterDash, "{") {
				if parsed, err := parseInlineYAMLMap(afterDash); err == nil {
					items = append(items, parsed)
				}
				itemIndent = -1
				continue
			}
			cur = map[string]any{}
			if afterDash != "" {
				if k, v, ok := splitYAMLKeyVal(afterDash); ok {
					assignYAMLField(cur, k, v)
				}
			}
			continue
		}
		if cur == nil {
			continue
		}
		if strings.HasPrefix(trimmed, "- ") && listKey != "" {
			appendStringSliceField(cur, listKey, unquoteYAMLScalar(strings.TrimSpace(trimmed[1:])))
			continue
		}
		if indent <= nestedIndent {
			nestedKey = ""
			nestedIndent = -1
		}
		k, v, ok := splitYAMLKeyVal(trimmed)
		if !ok {
			continue
		}
		listKey = ""
		if v == "" {
			if indent > itemIndent+2 && nestedKey != "" {
				sub := ensureSubMap(cur, nestedKey)
				sub[k] = map[string]any{}
			} else {
				nestedKey = k
				nestedIndent = indent
				listKey = k
				ensureSubMap(cur, k)
			}
			continue
		}
		if nestedKey != "" && indent > nestedIndent {
			sub := ensureSubMap(cur, nestedKey)
			if k == "Host" || k == "host" {
				sub["host"] = parseYAMLScalar(v)
			} else {
				sub[k] = parseYAMLScalar(v)
			}
			continue
		}
		assignYAMLField(cur, k, v)
	}
	flushCur()

	var nodes []ProxyNode
	for _, item := range items {
		if node, ok := mapToProxyNode(item, false); ok {
			nodes = append(nodes, node)
		}
	}
	return nodes, nil
}

func scalarToString(v any) string {
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x)
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case float64:
		return strings.TrimSpace(strconv.FormatFloat(x, 'f', -1, 64))
	case json.Number:
		return strings.TrimSpace(x.String())
	default:
		return ""
	}
}

func mapToProxyNode(m map[string]any, singBox bool) (ProxyNode, bool) {
	str := func(keys ...string) string {
		for _, k := range keys {
			if s := scalarToString(m[k]); s != "" {
				return s
			}
		}
		return ""
	}
	proto := strings.ToLower(str("type"))
	switch proto {
	case "shadowsocks":
		proto = "ss"
	case "socks":
		proto = "socks5"
	case "hy2":
		proto = "hysteria2"
	}
	switch proto {
	case "ss", "vmess", "vless", "trojan", "hysteria2", "socks5", "http":
	default:
		return ProxyNode{}, false
	}
	port, _ := parseFlexibleInt(m["port"])
	if singBox && port == 0 {
		port, _ = parseFlexibleInt(m["server_port"])
	}
	aid, _ := parseFlexibleInt(m["alterId"])
	if aid == 0 {
		aid, _ = parseFlexibleInt(m["alter_id"])
	}
	tlsOn, _ := parseFlexibleBool(m["tls"])
	if subTLS, ok := m["tls"].(map[string]any); ok {
		if en, has := parseFlexibleBool(subTLS["enabled"]); has {
			tlsOn = en
		} else {
			tlsOn = true
		}
		if s, ok := subTLS["server_name"].(string); ok && s != "" {
			m["sni"] = s
		}
		if ins, ok := parseFlexibleBool(subTLS["insecure"]); ok {
			m["skip-cert-verify"] = ins
		}
		if realMap, ok := subTLS["reality"].(map[string]any); ok {
			m["reality-opts"] = realMap
		}
		if alpn := readStringSlice(subTLS["alpn"]); len(alpn) > 0 {
			m["alpn"] = alpn
		}
		if utlsMap, ok := subTLS["utls"].(map[string]any); ok {
			if fp, ok := utlsMap["fingerprint"].(string); ok {
				m["client-fingerprint"] = fp
			}
		}
	}
	if proto == "trojan" || proto == "hysteria2" {
		tlsOn = true
	}
	skipVerify, _ := parseFlexibleBool(m["skip-cert-verify"])
	node := ProxyNode{
		Name:           str("name", "tag"),
		Protocol:       proto,
		Server:         str("server"),
		Port:           port,
		Username:       str("username"),
		Password:       str("password"),
		UUID:           str("uuid"),
		Method:         str("cipher", "method"),
		AlterID:        aid,
		Flow:           str("flow"),
		Network:        strings.ToLower(str("network")),
		TLS:            tlsOn,
		SNI:            str("sni", "servername"),
		SkipCertVerify: skipVerify,
		Fingerprint:    str("client-fingerprint", "fingerprint", "fp"),
		Obfs:           str("obfs"),
		ObfsPassword:   str("obfs-password"),
		Plugin:         str("plugin"),
	}
	if alpnList := readStringSlice(m["alpn"]); len(alpnList) > 0 {
		node.ALPN = alpnList
	}
	if trMap, ok := m["transport"].(map[string]any); ok {
		if tType, ok := trMap["type"].(string); ok && node.Network == "" {
			node.Network = strings.ToLower(strings.TrimSpace(tType))
		}
		if p, ok := trMap["path"].(string); ok {
			node.WSPath = p
		}
		if svc, ok := trMap["service_name"].(string); ok {
			node.GRPCServiceName = svc
		}
		if hdr, ok := trMap["headers"].(map[string]any); ok {
			for hk, hv := range hdr {
				if strings.EqualFold(hk, "host") {
					if h := scalarToString(hv); h != "" {
						node.WSHost = h
						break
					}
				}
			}
		}
	}
	if wsOpts, ok := m["ws-opts"].(map[string]any); ok {
		if p, ok := wsOpts["path"].(string); ok {
			node.WSPath = p
		}
		if h, ok := wsOpts["host"].(string); ok && node.WSHost == "" {
			node.WSHost = h
		}
		if hdr, ok := wsOpts["headers"].(map[string]any); ok {
			for hk, hv := range hdr {
				if strings.EqualFold(hk, "host") {
					if h := scalarToString(hv); h != "" {
						node.WSHost = h
						break
					}
				}
			}
		}
	}
	if grpcOpts, ok := m["grpc-opts"].(map[string]any); ok {
		if svc, ok := grpcOpts["grpc-service-name"].(string); ok {
			node.GRPCServiceName = svc
		}
	}
	if rOpts, ok := m["reality-opts"].(map[string]any); ok {
		if pk := scalarToString(rOpts["public-key"]); pk != "" {
			node.RealityPublicKey = pk
		} else if pk := scalarToString(rOpts["public_key"]); pk != "" {
			node.RealityPublicKey = pk
		}
		if sid := scalarToString(rOpts["short-id"]); sid != "" {
			node.RealityShortID = sid
		} else if sid := scalarToString(rOpts["short_id"]); sid != "" {
			node.RealityShortID = sid
		}
		node.TLS = true
	}
	if obfsMap, ok := m["obfs"].(map[string]any); ok {
		if t, ok := obfsMap["type"].(string); ok {
			node.Obfs = t
		}
		if p := scalarToString(obfsMap["password"]); p != "" {
			node.ObfsPassword = p
		}
	}
	final, err := finalizeNode(node)
	if err != nil {
		return ProxyNode{}, false
	}
	return final, true
}

func stripYAMLComment(line string) string {
	inSingle, inDouble := false, false
	for i := 0; i < len(line); i++ {
		c := line[i]
		if c == '\\' && inDouble && i+1 < len(line) {
			i++
			continue
		}
		if c == '\'' && !inDouble {
			inSingle = !inSingle
		} else if c == '"' && !inSingle {
			inDouble = !inDouble
		} else if c == '#' && !inSingle && !inDouble {
			if i == 0 || line[i-1] == ' ' || line[i-1] == '\t' {
				return line[:i]
			}
		}
	}
	return line
}

func countLeadingSpaces(s string) int {
	n := 0
	for i := 0; i < len(s); i++ {
		if s[i] == ' ' {
			n++
		} else if s[i] == '\t' {
			n += 2
		} else {
			break
		}
	}
	return n
}

func splitYAMLKeyVal(s string) (string, string, bool) {
	inSingle, inDouble := false, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '\'' && !inDouble {
			inSingle = !inSingle
		} else if c == '"' && !inSingle {
			inDouble = !inDouble
		} else if c == ':' && !inSingle && !inDouble {
			if i+1 == len(s) || s[i+1] == ' ' || s[i+1] == '\t' {
				k := unquoteYAMLScalar(strings.TrimSpace(s[:i]))
				v := strings.TrimSpace(s[i+1:])
				return k, v, k != ""
			}
		}
	}
	return "", "", false
}

func assignYAMLField(dst map[string]any, key, rawVal string) {
	if strings.HasPrefix(rawVal, "{") {
		if sub, err := parseInlineYAMLMap(rawVal); err == nil {
			dst[key] = sub
			return
		}
	}
	if strings.HasPrefix(rawVal, "[") && strings.HasSuffix(rawVal, "]") {
		inner := strings.TrimSpace(rawVal[1 : len(rawVal)-1])
		var items []string
		for _, tok := range splitTopLevel(inner, ',') {
			tok = unquoteYAMLScalar(strings.TrimSpace(tok))
			if tok != "" {
				items = append(items, tok)
			}
		}
		dst[key] = items
		return
	}
	dst[key] = parseYAMLScalar(rawVal)
}

func parseInlineYAMLMap(raw string) (map[string]any, error) {
	s := strings.TrimSpace(raw)
	if !strings.HasPrefix(s, "{") || !strings.HasSuffix(s, "}") {
		return nil, errors.New("not an inline YAML map")
	}
	out := map[string]any{}
	inner := strings.TrimSpace(s[1 : len(s)-1])
	for _, pair := range splitTopLevel(inner, ',') {
		k, v, ok := splitYAMLKeyVal(strings.TrimSpace(pair))
		if ok {
			assignYAMLField(out, k, v)
		}
	}
	return out, nil
}

func splitTopLevel(s string, sep byte) []string {
	var out []string
	depthBrace, depthBracket := 0, 0
	inSingle, inDouble := false, false
	start := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '\\' && inDouble && i+1 < len(s) {
			i++
			continue
		}
		switch c {
		case '\'':
			if !inDouble {
				inSingle = !inSingle
			}
		case '"':
			if !inSingle {
				inDouble = !inDouble
			}
		case '{':
			if !inSingle && !inDouble {
				depthBrace++
			}
		case '}':
			if !inSingle && !inDouble && depthBrace > 0 {
				depthBrace--
			}
		case '[':
			if !inSingle && !inDouble {
				depthBracket++
			}
		case ']':
			if !inSingle && !inDouble && depthBracket > 0 {
				depthBracket--
			}
		default:
			if c == sep && !inSingle && !inDouble && depthBrace == 0 && depthBracket == 0 {
				out = append(out, s[start:i])
				start = i + 1
			}
		}
	}
	if start <= len(s) {
		out = append(out, s[start:])
	}
	return out
}

func parseYAMLScalar(raw string) any {
	s := strings.TrimSpace(raw)
	if strings.HasPrefix(s, "\"") || strings.HasPrefix(s, "'") {
		return unquoteYAMLScalar(s)
	}
	if s == "true" {
		return true
	}
	if s == "false" {
		return false
	}
	if len(s) == 1 || !strings.HasPrefix(s, "0") {
		if n, err := strconv.Atoi(s); err == nil {
			return n
		}
	}
	return s
}

func unquoteYAMLScalar(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		if unq, err := strconv.Unquote(s); err == nil {
			return unq
		}
		return s[1 : len(s)-1]
	}
	if len(s) >= 2 && s[0] == '\'' && s[len(s)-1] == '\'' {
		return strings.ReplaceAll(s[1:len(s)-1], "''", "'")
	}
	return s
}

func ensureSubMap(parent map[string]any, key string) map[string]any {
	if m, ok := parent[key].(map[string]any); ok {
		return m
	}
	m := map[string]any{}
	parent[key] = m
	return m
}

func appendStringSliceField(m map[string]any, key, val string) {
	if val == "" {
		return
	}
	existing := readStringSlice(m[key])
	existing = append(existing, val)
	m[key] = existing
}

func readStringSlice(v any) []string {
	switch x := v.(type) {
	case []string:
		return append([]string(nil), x...)
	case []any:
		var out []string
		for _, item := range x {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, strings.TrimSpace(s))
			}
		}
		return out
	default:
		return nil
	}
}
