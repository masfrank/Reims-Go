package proxyhost

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
)

func decodeBase64Flexible(s string) ([]byte, error) {
	clean := strings.TrimSpace(s)
	clean = strings.ReplaceAll(clean, "\r", "")
	clean = strings.ReplaceAll(clean, "\n", "")
	for _, enc := range []*base64.Encoding{
		base64.StdEncoding,
		base64.RawStdEncoding,
		base64.URLEncoding,
		base64.RawURLEncoding,
	} {
		if b, err := enc.DecodeString(clean); err == nil {
			return b, nil
		}
	}
	return nil, fmt.Errorf("invalid base64 payload")
}

func parseFlexibleInt(v any) (int, bool) {
	switch x := v.(type) {
	case int:
		return x, true
	case int64:
		return int(x), true
	case float64:
		return int(x), true
	case json.Number:
		n, err := strconv.Atoi(x.String())
		return n, err == nil
	case string:
		n, err := strconv.Atoi(strings.TrimSpace(x))
		return n, err == nil
	default:
		return 0, false
	}
}

func parseFlexibleBool(v any) (bool, bool) {
	switch x := v.(type) {
	case bool:
		return x, true
	case int:
		return x != 0, true
	case float64:
		return x != 0, true
	case string:
		low := strings.ToLower(strings.TrimSpace(x))
		switch low {
		case "1", "true", "yes", "tls":
			return true, true
		case "0", "false", "no", "none", "":
			return false, true
		}
	}
	return false, false
}

func parseProxyURI(rawLine string) (ProxyNode, error) {
	line := strings.TrimSpace(rawLine)
	if line == "" {
		return ProxyNode{}, fmt.Errorf("empty proxy URI")
	}
	low := strings.ToLower(line)
	switch {
	case strings.HasPrefix(low, "ss://"):
		return parseSSURI(line)
	case strings.HasPrefix(low, "vmess://"):
		return parseVMessURI(line)
	case strings.HasPrefix(low, "vless://"):
		return parseVLESSURI(line)
	case strings.HasPrefix(low, "trojan://"):
		return parseTrojanURI(line)
	case strings.HasPrefix(low, "hysteria2://"), strings.HasPrefix(low, "hy2://"):
		return parseHysteria2URI(line)
	case strings.HasPrefix(low, "socks5://"), strings.HasPrefix(low, "socks://"):
		return parseBasicProxyURI(line, "socks5")
	case strings.HasPrefix(low, "http://"), strings.HasPrefix(low, "https://"):
		return parseBasicProxyURI(line, "http")
	default:
		return ProxyNode{}, fmt.Errorf("unsupported proxy URI scheme")
	}
}

func parseHostPortValue(hostPort string) (string, int, error) {
	h, pStr, err := net.SplitHostPort(strings.TrimSpace(hostPort))
	if err != nil {
		return "", 0, fmt.Errorf("invalid host:port %q: %w", hostPort, err)
	}
	port, err := strconv.Atoi(pStr)
	if err != nil || port < 1 || port > 65535 {
		return "", 0, fmt.Errorf("invalid port %q", pStr)
	}
	h = strings.TrimSpace(h)
	if h == "" {
		return "", 0, fmt.Errorf("empty server host")
	}
	return h, port, nil
}

func splitALPN(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var out []string
	for _, p := range strings.Split(raw, ",") {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func finalizeNode(node ProxyNode) (ProxyNode, error) {
	node.Server = strings.TrimSpace(node.Server)
	node.Name = strings.TrimSpace(node.Name)
	if node.Server == "" {
		return ProxyNode{}, fmt.Errorf("proxy node missing server")
	}
	if node.Port < 1 || node.Port > 65535 {
		return ProxyNode{}, fmt.Errorf("proxy node %q has invalid port %d", node.Name, node.Port)
	}
	if node.Name == "" {
		node.Name = fmt.Sprintf("%s-%s:%d", node.Protocol, node.Server, node.Port)
	}
	node.Country, node.HighRisk = InferNodeRegion(node.Name, node.Server)
	return node, nil
}

func parseSSURI(line string) (ProxyNode, error) {
	body := line[len("ss://"):]
	name := ""
	if idx := strings.IndexByte(body, '#'); idx >= 0 {
		if decName, err := url.PathUnescape(body[idx+1:]); err == nil {
			name = decName
		} else {
			name = body[idx+1:]
		}
		body = body[:idx]
	}
	queryPart := ""
	if idx := strings.IndexByte(body, '?'); idx >= 0 {
		queryPart = body[idx+1:]
		body = body[:idx]
	}
	var q url.Values
	if queryPart != "" {
		q, _ = url.ParseQuery(queryPart)
	}

	var userInfo, hostPort string
	if atIdx := strings.LastIndexByte(body, '@'); atIdx >= 0 {
		left := body[:atIdx]
		hostPort = body[atIdx+1:]
		if dec, err := decodeBase64Flexible(left); err == nil && strings.Contains(string(dec), ":") {
			userInfo = string(dec)
		} else if unesc, err := url.PathUnescape(left); err == nil {
			userInfo = unesc
		} else {
			userInfo = left
		}
	} else {
		dec, err := decodeBase64Flexible(body)
		if err != nil && strings.HasSuffix(body, "/") {
			dec, err = decodeBase64Flexible(strings.TrimSuffix(body, "/"))
		}
		if err != nil {
			return ProxyNode{}, fmt.Errorf("invalid ss URI encoding")
		}
		full := string(dec)
		atIdx := strings.LastIndexByte(full, '@')
		if atIdx < 0 {
			return ProxyNode{}, fmt.Errorf("malformed ss URI payload")
		}
		userInfo = full[:atIdx]
		hostPort = full[atIdx+1:]
	}
	hostPort = strings.TrimSuffix(strings.TrimSpace(hostPort), "/")

	method, pass, ok := strings.Cut(userInfo, ":")
	if !ok || strings.TrimSpace(method) == "" {
		return ProxyNode{}, fmt.Errorf("ss URI missing cipher method or password")
	}
	host, port, err := parseHostPortValue(hostPort)
	if err != nil {
		return ProxyNode{}, err
	}
	node := ProxyNode{
		Name:     name,
		Protocol: "ss",
		Server:   host,
		Port:     port,
		Method:   strings.TrimSpace(method),
		Password: pass,
	}
	if plug := q.Get("plugin"); plug != "" {
		pName, pOpts, _ := strings.Cut(plug, ";")
		node.Plugin = strings.TrimSpace(pName)
		node.PluginOpts = strings.TrimSpace(pOpts)
	}
	return finalizeNode(node)
}

func parseVMessURI(line string) (ProxyNode, error) {
	payload := strings.TrimSpace(line[len("vmess://"):])
	if idx := strings.IndexByte(payload, '#'); idx >= 0 {
		payload = payload[:idx]
	}
	rawJSON, err := decodeBase64Flexible(payload)
	if err != nil {
		return ProxyNode{}, fmt.Errorf("invalid vmess base64: %w", err)
	}
	var m map[string]any
	if err := json.Unmarshal(rawJSON, &m); err != nil {
		return ProxyNode{}, fmt.Errorf("invalid vmess JSON: %w", err)
	}
	str := func(keys ...string) string {
		for _, k := range keys {
			if s, ok := m[k].(string); ok && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
		return ""
	}
	port, ok := parseFlexibleInt(m["port"])
	if !ok {
		return ProxyNode{}, fmt.Errorf("vmess missing port")
	}
	aid, _ := parseFlexibleInt(m["aid"])
	tlsOn, _ := parseFlexibleBool(m["tls"])
	skipVerify, _ := parseFlexibleBool(m["skip-cert-verify"])

	netKind := strings.ToLower(str("net"))
	if netKind == "" {
		netKind = "tcp"
	}
	node := ProxyNode{
		Name:           str("ps", "name"),
		Protocol:       "vmess",
		Server:         str("add", "server"),
		Port:           port,
		UUID:           str("id", "uuid"),
		AlterID:        aid,
		Method:         str("scy", "cipher"),
		Network:        netKind,
		TLS:            tlsOn,
		SNI:            str("sni", "servername"),
		SkipCertVerify: skipVerify,
		ALPN:           splitALPN(str("alpn")),
		Fingerprint:    str("fp"),
		WSPath:         str("path"),
		WSHost:         str("host"),
	}
	if netKind == "grpc" && node.WSPath != "" {
		node.GRPCServiceName = node.WSPath
	}
	if node.Method == "" {
		node.Method = "auto"
	}
	if node.UUID == "" {
		return ProxyNode{}, fmt.Errorf("vmess missing uuid")
	}
	return finalizeNode(node)
}

func parseVLESSURI(line string) (ProxyNode, error) {
	u, err := url.Parse(line)
	if err != nil {
		return ProxyNode{}, err
	}
	port, _ := strconv.Atoi(u.Port())
	q := u.Query()
	sec := strings.ToLower(q.Get("security"))
	netKind := strings.ToLower(q.Get("type"))
	if netKind == "" {
		netKind = "tcp"
	}
	skipVerify, _ := parseFlexibleBool(q.Get("allowInsecure"))
	node := ProxyNode{
		Name:             u.Fragment,
		Protocol:         "vless",
		Server:           u.Hostname(),
		Port:             port,
		UUID:             u.User.Username(),
		Flow:             q.Get("flow"),
		Network:          netKind,
		TLS:              sec == "tls" || sec == "reality",
		SNI:              q.Get("sni"),
		SkipCertVerify:   skipVerify,
		ALPN:             splitALPN(q.Get("alpn")),
		Fingerprint:      q.Get("fp"),
		WSPath:           q.Get("path"),
		WSHost:           q.Get("host"),
		GRPCServiceName:  q.Get("serviceName"),
		RealityPublicKey: q.Get("pbk"),
		RealityShortID:   q.Get("sid"),
	}
	if node.UUID == "" {
		return ProxyNode{}, fmt.Errorf("vless missing uuid")
	}
	return finalizeNode(node)
}

func parseTrojanURI(line string) (ProxyNode, error) {
	u, err := url.Parse(line)
	if err != nil {
		return ProxyNode{}, err
	}
	port, _ := strconv.Atoi(u.Port())
	q := u.Query()
	netKind := strings.ToLower(q.Get("type"))
	if netKind == "" {
		netKind = "tcp"
	}
	skipVerify, _ := parseFlexibleBool(q.Get("allowInsecure"))
	pass := u.User.Username()
	if p, has := u.User.Password(); has {
		pass = pass + ":" + p
	}
	node := ProxyNode{
		Name:            u.Fragment,
		Protocol:        "trojan",
		Server:          u.Hostname(),
		Port:            port,
		Password:        pass,
		Network:         netKind,
		TLS:             true,
		SNI:             q.Get("sni"),
		SkipCertVerify:  skipVerify,
		ALPN:            splitALPN(q.Get("alpn")),
		Fingerprint:     q.Get("fp"),
		WSPath:          q.Get("path"),
		WSHost:          q.Get("host"),
		GRPCServiceName: q.Get("serviceName"),
	}
	if node.Password == "" {
		return ProxyNode{}, fmt.Errorf("trojan missing password")
	}
	return finalizeNode(node)
}

func parseHysteria2URI(line string) (ProxyNode, error) {
	norm := line
	if strings.HasPrefix(strings.ToLower(norm), "hy2://") {
		norm = "hysteria2://" + norm[len("hy2://"):]
	}
	u, err := url.Parse(norm)
	if err != nil {
		return ProxyNode{}, err
	}
	port, _ := strconv.Atoi(u.Port())
	if port == 0 {
		port = 443
	}
	q := u.Query()
	skipVerify, _ := parseFlexibleBool(q.Get("insecure"))
	pass := u.User.Username()
	if p, has := u.User.Password(); has {
		pass = pass + ":" + p
	}
	node := ProxyNode{
		Name:           u.Fragment,
		Protocol:       "hysteria2",
		Server:         u.Hostname(),
		Port:           port,
		Password:       pass,
		TLS:            true,
		SNI:            q.Get("sni"),
		SkipCertVerify: skipVerify,
		ALPN:           splitALPN(q.Get("alpn")),
		Obfs:           q.Get("obfs"),
		ObfsPassword:   q.Get("obfs-password"),
	}
	if node.Password == "" {
		return ProxyNode{}, fmt.Errorf("hysteria2 missing auth password")
	}
	return finalizeNode(node)
}

func parseBasicProxyURI(line, proto string) (ProxyNode, error) {
	u, err := url.Parse(line)
	if err != nil {
		return ProxyNode{}, err
	}
	port, _ := strconv.Atoi(u.Port())
	if port == 0 {
		switch strings.ToLower(u.Scheme) {
		case "https":
			port = 443
		case "http":
			port = 8080
		case "socks5", "socks":
			port = 1080
		}
	}
	var user, pass string
	if u.User != nil {
		user = u.User.Username()
		pass, _ = u.User.Password()
	}
	return finalizeNode(ProxyNode{
		Name:     u.Fragment,
		Protocol: proto,
		Server:   u.Hostname(),
		Port:     port,
		Username: user,
		Password: pass,
		TLS:      strings.EqualFold(u.Scheme, "https"),
	})
}
