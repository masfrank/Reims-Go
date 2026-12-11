package managedproxy

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"
)

var (
	errShareLinkUnsupported = errors.New("分享链接的协议暂不支持；请改用 Clash/Mihomo YAML")
	errShareLinkMASQUE      = errors.New("MASQUE 分享链接暂不支持，请向服务商获取其他协议的节点")
	errShareLinkInvalid     = errors.New("分享链接格式无效，缺少服务器、端口或凭据")
	errShareLinkTransport   = errors.New("分享链接的传输方式暂不支持；请改用 Clash/Mihomo YAML")
	errVLESSEncryption      = errors.New("VLESS 分享链接的 encryption 暂不支持；请改用 Clash/Mihomo YAML")
	errVMessFormat          = errors.New("VMess 分享链接不是 v2rayN 格式；请改用 Clash/Mihomo YAML")
	errShadowrocketParam    = errors.New("Shadowrocket 分享链接含有暂不支持的参数；请改用 Clash/Mihomo YAML")
)

func shareLinkNodes(data []byte) (nodes []map[string]any, reasons []string, ok bool) {
	text, ok := shareLinkText(data)
	if !ok {
		return nil, nil, false
	}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		p, err := parseShareLink(line)
		if err != nil {
			p = map[string]any{"name": shareLinkName(line), "type": shareLinkScheme(line)}
			reasons = append(reasons, err.Error())
		} else {
			reasons = append(reasons, "")
		}
		nodes = append(nodes, p)
	}
	return nodes, reasons, len(nodes) > 0
}

func shareLinkText(data []byte) (string, bool) {
	text := strings.TrimPrefix(strings.ReplaceAll(string(data), "\r\n", "\n"), "\ufeff")
	if looksLikeLinks(text) {
		return text, true
	}
	compact := strings.Join(strings.Fields(text), "")
	if compact == "" || len(compact) > MaxImport*2 {
		return "", false
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		decoded, err := enc.DecodeString(compact)
		if err != nil || !utf8.Valid(decoded) {
			continue
		}
		if s := strings.ReplaceAll(string(decoded), "\r\n", "\n"); looksLikeLinks(s) {
			return s, true
		}
	}
	return "", false
}

func looksLikeLinks(text string) bool {
	found := false
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		scheme, rest, ok := strings.Cut(line, "://")
		if !ok || rest == "" || scheme == "" || strings.ContainsAny(scheme, " \t:/") {
			return false
		}
		found = true
	}
	return found
}

func shareLinkScheme(line string) string {
	scheme, _, _ := strings.Cut(line, "://")
	scheme = strings.ToLower(scheme)
	if len(scheme) > 16 {
		return ""
	}
	return scheme
}

func shareLinkName(line string) string {
	before, fragment, ok := strings.Cut(line, "#")
	if !ok {
		_, rawQuery, _ := strings.Cut(before, "?")
		name, _ := rawQueryValue(rawQuery, "remarks")
		return strings.TrimSpace(name)
	}
	if name, err := url.PathUnescape(fragment); err == nil {
		fragment = name
	}
	return strings.TrimSpace(fragment)
}

func parseShareLink(line string) (map[string]any, error) {
	switch shareLinkScheme(line) {
	case "trojan":
		return parseTrojanLink(line)
	case "vless":
		return parseVLESSLink(line)
	case "vmess":
		return parseVMessLink(line)
	case "ss":
		return parseShadowsocksLink(line)
	case "hysteria2", "hy2":
		return parseHysteria2Link(line)
	case "tuic":
		return parseTUICLink(line)
	case "anytls":
		return parseAnyTLSLink(line)
	case "socks", "socks5":
		return parseSimpleProxyLink(line, "socks5")
	case "http", "https":
		return parseSimpleProxyLink(line, "http")
	case "masque":
		return nil, errShareLinkMASQUE
	default:
		return nil, errShareLinkUnsupported
	}
}

func parseSimpleProxyLink(line, typ string) (map[string]any, error) {
	u, err := url.Parse(line)
	if err != nil || u.Hostname() == "" {
		return nil, errShareLinkInvalid
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil || port < 1 || port > 65535 {
		return nil, errShareLinkInvalid
	}
	name := strings.TrimSpace(u.Fragment)
	if name == "" {
		name = typ + " " + net.JoinHostPort(u.Hostname(), u.Port())
	}
	p := map[string]any{"name": name, "type": typ, "server": u.Hostname(), "port": port}
	if strings.EqualFold(u.Scheme, "https") {
		p["tls"] = true
	}
	if u.User != nil {
		setString(p, "username", u.User.Username())
		if pass, ok := u.User.Password(); ok {
			setString(p, "password", pass)
		}
	}
	return p, nil
}

func linkBase(line, typ string) (*url.URL, map[string]any, error) {
	u, err := url.Parse(line)
	if err != nil || u.Hostname() == "" || u.User == nil {
		return nil, nil, errShareLinkInvalid
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil || port < 1 || port > 65535 {
		return nil, nil, errShareLinkInvalid
	}
	name := strings.TrimSpace(u.Fragment)
	if name == "" {
		name = typ + " " + net.JoinHostPort(u.Hostname(), u.Port())
	}
	return u, map[string]any{"name": name, "type": typ, "server": u.Hostname(), "port": port}, nil
}

func truthy(v string) bool {
	switch strings.ToLower(v) {
	case "1", "true", "yes":
		return true
	}
	return false
}

func setString(p map[string]any, key, value string) {
	if value != "" {
		p[key] = value
	}
}

func commaList(v string) []string {
	var out []string
	for _, item := range strings.Split(v, ",") {
		if item = strings.TrimSpace(item); item != "" {
			out = append(out, item)
		}
	}
	return out
}

func applyTransport(p map[string]any, network, pathVal, host, service, header string) error {
	if header != "" && header != "none" {
		return errors.New("分享链接的伪装头类型暂不支持；请改用 Clash/Mihomo YAML")
	}
	switch network {
	case "", "tcp":
	case "ws":
		p["network"] = "ws"
		opts := map[string]any{}
		setString(opts, "path", pathVal)
		if host != "" {
			opts["headers"] = map[string]any{"Host": host}
		}
		p["ws-opts"] = opts
	case "grpc":
		p["network"] = "grpc"
		opts := map[string]any{}
		setString(opts, "grpc-service-name", service)
		p["grpc-opts"] = opts
	case "h2", "http":
		p["network"] = "h2"
		opts := map[string]any{}
		setString(opts, "path", pathVal)
		if hosts := commaList(host); len(hosts) > 0 {
			opts["host"] = hosts
		}
		p["h2-opts"] = opts
	default:
		return errShareLinkTransport
	}
	return nil
}

func parseTrojanLink(line string) (map[string]any, error) {
	u, p, err := linkBase(line, "trojan")
	if err != nil {
		return nil, err
	}
	password := u.User.Username()
	if pass, ok := u.User.Password(); ok && pass != "" {
		password += ":" + pass
	}
	if password == "" {
		return nil, errShareLinkInvalid
	}
	q := u.Query()
	p["password"] = password
	sni := q.Get("sni")
	if sni == "" {
		sni = q.Get("peer")
	}
	setString(p, "sni", sni)
	if truthy(q.Get("allowInsecure")) || truthy(q.Get("insecure")) {
		p["skip-cert-verify"] = true
	}
	if alpn := commaList(q.Get("alpn")); len(alpn) > 0 {
		p["alpn"] = alpn
	}
	setString(p, "client-fingerprint", q.Get("fp"))
	if security := q.Get("security"); security != "" && security != "tls" {
		return nil, errors.New("Trojan 分享链接的安全层暂不支持；请改用 Clash/Mihomo YAML")
	}
	if err := applyTransport(p, q.Get("type"), q.Get("path"), q.Get("host"), q.Get("serviceName"), q.Get("headerType")); err != nil {
		return nil, err
	}
	return p, nil
}

func parseVLESSLink(line string) (map[string]any, error) {
	_, rest, _ := strings.Cut(line, "://")
	if i := strings.IndexAny(rest, "?#"); i >= 0 {
		rest = rest[:i]
	}
	authority, _, _ := strings.Cut(rest, "/")
	if !strings.Contains(authority, "@") {
		return parseShadowrocketVLESS(line)
	}
	u, p, err := linkBase(line, "vless")
	if err != nil {
		return nil, err
	}
	uuid := u.User.Username()
	if uuid == "" {
		return nil, errShareLinkInvalid
	}
	q := u.Query()
	if enc := q.Get("encryption"); enc != "" && enc != "none" {
		return nil, errVLESSEncryption
	}
	p["uuid"] = uuid
	setString(p, "flow", q.Get("flow"))
	switch q.Get("security") {
	case "", "none":
	case "tls":
		p["tls"] = true
	case "reality":
		p["tls"] = true
		if err := applyReality(p, q.Get("pbk"), q.Get("sid")); err != nil {
			return nil, err
		}
	default:
		return nil, errors.New("VLESS 分享链接的安全层暂不支持；请改用 Clash/Mihomo YAML")
	}
	setString(p, "servername", q.Get("sni"))
	setString(p, "client-fingerprint", q.Get("fp"))
	if alpn := commaList(q.Get("alpn")); len(alpn) > 0 {
		p["alpn"] = alpn
	}
	if truthy(q.Get("allowInsecure")) || truthy(q.Get("insecure")) {
		p["skip-cert-verify"] = true
	}
	if err := applyTransport(p, q.Get("type"), q.Get("path"), q.Get("host"), q.Get("serviceName"), q.Get("headerType")); err != nil {
		return nil, err
	}
	return p, nil
}

func applyReality(p map[string]any, publicKey, shortID string) error {
	if publicKey == "" {
		return errors.New("VLESS Reality 分享链接缺少公钥")
	}
	opts := map[string]any{"public-key": publicKey}
	setString(opts, "short-id", shortID)
	p["reality-opts"] = opts
	return nil
}

func parseVMessLink(line string) (map[string]any, error) {
	encoded := strings.TrimSpace(line[len("vmess://"):])
	var raw []byte
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if decoded, err := enc.DecodeString(encoded); err == nil {
			raw = decoded
			break
		}
	}
	if raw == nil {
		return parseShadowrocketVMess(line)
	}
	var v struct {
		PS, Add, ID, Scy, Net, Type, Host, Path, TLS, SNI, ALPN, FP string
		Port, AID                                                   json.RawMessage
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	if decoder.Decode(&v) != nil {
		return parseShadowrocketVMess(line)
	}
	port, portErr := jsonInt(v.Port)
	aid, aidErr := jsonInt(v.AID)
	if v.Add == "" || v.ID == "" || portErr != nil || port < 1 || port > 65535 || (len(v.AID) > 0 && aidErr != nil) {
		return nil, errShareLinkInvalid
	}
	name := strings.TrimSpace(v.PS)
	if name == "" {
		name = "vmess " + net.JoinHostPort(v.Add, strconv.Itoa(port))
	}
	cipher := v.Scy
	if cipher == "" {
		cipher = "auto"
	}
	p := map[string]any{"name": name, "type": "vmess", "server": v.Add, "port": port, "uuid": v.ID, "alterId": aid, "cipher": cipher}
	switch v.TLS {
	case "", "none":
	case "tls":
		p["tls"] = true
		setString(p, "servername", v.SNI)
		setString(p, "client-fingerprint", v.FP)
		if alpn := commaList(v.ALPN); len(alpn) > 0 {
			p["alpn"] = alpn
		}
	default:
		return nil, errors.New("VMess 分享链接的安全层暂不支持；请改用 Clash/Mihomo YAML")
	}
	service, header := "", v.Type
	if v.Net == "grpc" {
		service = v.Path
		if header == "gun" || header == "multi" {
			header = ""
		}
	}
	if err := applyTransport(p, v.Net, v.Path, v.Host, service, header); err != nil {
		return nil, err
	}
	return p, nil
}
