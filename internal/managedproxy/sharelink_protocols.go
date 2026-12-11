package managedproxy

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

var shadowrocketParams = map[string]bool{
	"remarks": true, "obfs": true, "obfsParam": true, "path": true, "tls": true, "peer": true,
	"allowInsecure": true, "alpn": true, "fp": true, "udp": true, "tfo": true, "mux": true, "xtls": true,
}

type shadowrocketLink struct {
	method, id string
	p          map[string]any
	q          url.Values
}

func parseShadowrocketLink(line, typ string, extra ...string) (*shadowrocketLink, bool, error) {
	_, rest, _ := strings.Cut(line, "://")
	rest, fragment, _ := strings.Cut(rest, "#")
	encoded, rawQuery, _ := strings.Cut(rest, "?")
	decoded, ok := decodeBase64(strings.TrimSuffix(encoded, "/"))
	if !ok {
		return nil, false, nil
	}
	at := strings.LastIndexByte(decoded, '@')
	if at < 0 {
		return nil, false, nil
	}
	method, id, ok := strings.Cut(decoded[:at], ":")
	if !ok {
		return nil, false, nil
	}
	host, portText, err := net.SplitHostPort(decoded[at+1:])
	port, portErr := strconv.Atoi(portText)
	if err != nil || portErr != nil || port < 1 || port > 65535 || method == "" || id == "" || host == "" ||
		strings.ContainsAny(id, ":@/?# \t\r\n") || strings.ContainsAny(host, "@/?# \t\r\n") {
		return nil, true, errShareLinkInvalid
	}
	q, err := url.ParseQuery(rawQuery)
	if err != nil {
		return nil, true, errShareLinkInvalid
	}
	for k, v := range q {
		if len(v) != 1 || !(shadowrocketParams[k] || slices.Contains(extra, k)) {
			return nil, true, errShadowrocketParam
		}
	}
	name := ""
	if n, err := url.PathUnescape(fragment); err == nil {
		name = strings.TrimSpace(n)
	}
	if name == "" {
		name = strings.TrimSpace(q.Get("remarks"))
	}
	if name == "" {
		name = typ + " " + net.JoinHostPort(host, strconv.Itoa(port))
	}
	p := map[string]any{"name": name, "type": typ, "server": host, "port": port}
	return &shadowrocketLink{method: method, id: id, p: p, q: q}, true, nil
}

func shadowrocketBool(v string) (bool, bool) {
	switch strings.ToLower(v) {
	case "", "0", "false":
		return false, true
	case "1", "true":
		return true, true
	}
	return false, false
}

func (l *shadowrocketLink) apply(allowHTTP bool) error {
	flags := map[string]bool{}
	for _, k := range []string{"tls", "allowInsecure", "udp", "tfo", "mux"} {
		v, ok := shadowrocketBool(l.q.Get(k))
		if !ok {
			return errShadowrocketParam
		}
		flags[k] = v
	}
	if flags["mux"] {
		return errShadowrocketParam
	}
	p, q := l.p, l.q
	switch q.Get("xtls") {
	case "", "0", "false":
	case "2":
		if p["type"] != "vless" || !flags["tls"] {
			return errShadowrocketParam
		}
		p["flow"] = "xtls-rprx-vision"
	default:
		return errShadowrocketParam
	}
	if (q.Has("pbk") || q.Has("sid")) && !flags["tls"] {
		return errShadowrocketParam
	}
	if flags["tls"] {
		p["tls"] = true
		setString(p, "servername", q.Get("peer"))
		if flags["allowInsecure"] {
			p["skip-cert-verify"] = true
		}
		if alpn := commaList(q.Get("alpn")); len(alpn) > 0 {
			p["alpn"] = alpn
		}
		setString(p, "client-fingerprint", q.Get("fp"))
		if q.Has("pbk") || q.Has("sid") {
			if err := applyReality(p, q.Get("pbk"), q.Get("sid")); err != nil {
				return err
			}
		}
	}
	if flags["tfo"] {
		p["tfo"] = true
	}
	pathVal, host := q.Get("path"), q.Get("obfsParam")
	if strings.ContainsAny(host, "{}\"' \t") {
		return errShadowrocketParam
	}
	switch q.Get("obfs") {
	case "", "none", "tcp":
		return nil
	case "websocket", "ws":
		return applyTransport(p, "ws", pathVal, host, "", "")
	case "grpc":
		return applyTransport(p, "grpc", "", "", pathVal, "")
	case "h2":
		return applyTransport(p, "h2", pathVal, host, "", "")
	case "http":
		if !allowHTTP {
			break
		}
		if pathVal == "" {
			pathVal = "/"
		}
		opts := map[string]any{"path": []string{pathVal}}
		if hosts := commaList(host); len(hosts) > 0 {
			opts["headers"] = map[string]any{"Host": hosts}
		}
		p["network"], p["http-opts"] = "http", opts
		return nil
	}
	return errShareLinkTransport
}

func parseShadowrocketVLESS(line string) (map[string]any, error) {
	l, ok, err := parseShadowrocketLink(line, "vless", "pbk", "sid")
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errShareLinkInvalid
	}
	if l.method != "auto" && l.method != "none" {
		return nil, errVLESSEncryption
	}
	l.p["uuid"] = l.id
	if err := l.apply(false); err != nil {
		return nil, err
	}
	return l.p, nil
}

var vmessCiphers = map[string]bool{"auto": true, "none": true, "zero": true, "aes-128-gcm": true, "chacha20-poly1305": true}

func parseShadowrocketVMess(line string) (map[string]any, error) {
	l, ok, err := parseShadowrocketLink(line, "vmess", "alterId")
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errVMessFormat
	}
	if !vmessCiphers[l.method] {
		return nil, errShadowrocketParam
	}
	aid := 0
	if v := l.q.Get("alterId"); v != "" {
		if aid, err = strconv.Atoi(v); err != nil || aid < 0 || aid > 65535 {
			return nil, errShareLinkInvalid
		}
	}
	l.p["uuid"], l.p["alterId"], l.p["cipher"] = l.id, aid, l.method
	if err := l.apply(true); err != nil {
		return nil, err
	}
	return l.p, nil
}

func jsonInt(raw json.RawMessage) (int, error) {
	if len(raw) == 0 {
		return 0, nil
	}
	var n int
	if json.Unmarshal(raw, &n) == nil {
		return n, nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return 0, err
	}
	if s == "" {
		return 0, nil
	}
	return strconv.Atoi(s)
}

func parseShadowsocksLink(line string) (map[string]any, error) {
	body := line[len("ss://"):]
	fragment := ""
	if i := strings.IndexByte(body, '#'); i >= 0 {
		body, fragment = body[:i], body[i:]
	}
	if !strings.Contains(body, "@") {
		query := ""
		if i := strings.IndexAny(body, "/?"); i >= 0 {
			body, query = body[:i], body[i:]
		}
		decoded, ok := decodeBase64(body)
		if !ok {
			return nil, errShareLinkInvalid
		}
		at := strings.LastIndexByte(decoded, '@')
		if at < 0 {
			return nil, errShareLinkInvalid
		}
		body = url.PathEscape(decoded[:at]) + "@" + decoded[at+1:] + query
	}
	u, p, err := linkBase("ss://"+body+fragment, "ss")
	if err != nil {
		return nil, err
	}
	method, password := "", ""
	if pass, hasPassword := u.User.Password(); hasPassword {
		method, password = u.User.Username(), pass
	} else if decoded, ok := decodeBase64(u.User.Username()); ok {
		method, password, _ = strings.Cut(decoded, ":")
	} else {
		method, password, _ = strings.Cut(u.User.Username(), ":")
	}
	if method == "" || password == "" {
		return nil, errShareLinkInvalid
	}
	p["cipher"], p["password"] = method, password
	plugin, err := rawQueryValue(u.RawQuery, "plugin")
	if err != nil {
		return nil, errors.New("Shadowsocks 分享链接的插件参数无效")
	}
	if plugin != "" {
		fields := strings.Split(plugin, ";")
		opts := map[string]string{}
		for _, field := range fields[1:] {
			k, v, _ := strings.Cut(field, "=")
			opts[k] = v
		}
		switch fields[0] {
		case "obfs-local", "simple-obfs":
			mode := opts["obfs"]
			if mode != "http" && mode != "tls" {
				return nil, errors.New("Shadowsocks 分享链接的 obfs 模式无效")
			}
			pluginOpts := map[string]any{"mode": mode}
			setString(pluginOpts, "host", opts["obfs-host"])
			p["plugin"], p["plugin-opts"] = "obfs", pluginOpts
		default:
			return nil, errors.New("Shadowsocks 分享链接的插件暂不支持；请改用 Clash/Mihomo YAML")
		}
	}
	return p, nil
}

func rawQueryValue(rawQuery, key string) (string, error) {
	for _, pair := range strings.Split(rawQuery, "&") {
		k, v, _ := strings.Cut(pair, "=")
		if k, err := url.QueryUnescape(k); err != nil || k != key {
			continue
		}
		return url.QueryUnescape(v)
	}
	return "", nil
}

func decodeBase64(s string) (string, bool) {
	if unescaped, err := url.PathUnescape(s); err == nil {
		s = unescaped
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if decoded, err := enc.DecodeString(s); err == nil && utf8.Valid(decoded) {
			return string(decoded), true
		}
	}
	return "", false
}

func parseHysteria2Link(line string) (map[string]any, error) {
	if strings.HasPrefix(strings.ToLower(line), "hy2://") {
		line = "hysteria2://" + line[len("hy2://"):]
	}
	line, ports, err := hysteria2LinkPorts(line)
	if err != nil {
		return nil, err
	}
	u, p, err := linkBase(line, "hysteria2")
	if err != nil {
		return nil, err
	}
	if ports != "" {
		p["ports"] = ports
	}
	password := u.User.Username()
	if pass, ok := u.User.Password(); ok {
		password += ":" + pass
	}
	if password == "" {
		return nil, errShareLinkInvalid
	}
	q := u.Query()
	p["password"] = password
	setString(p, "sni", q.Get("sni"))
	if truthy(q.Get("insecure")) {
		p["skip-cert-verify"] = true
	}
	switch obfs := q.Get("obfs"); obfs {
	case "":
	case "salamander":
		p["obfs"] = obfs
		setString(p, "obfs-password", q.Get("obfs-password"))
	default:
		return nil, errors.New("Hysteria2 分享链接的混淆方式暂不支持")
	}
	setString(p, "mport", q.Get("mport"))
	setString(p, "pinSHA256", q.Get("pinSHA256"))
	return p, nil
}

func hysteria2LinkPorts(line string) (string, string, error) {
	scheme, rest, ok := strings.Cut(line, "://")
	if !ok {
		return line, "", errShareLinkInvalid
	}
	end := strings.IndexAny(rest, "/?#")
	if end < 0 {
		end = len(rest)
	}
	authority, tail := rest[:end], rest[end:]
	at := strings.LastIndexByte(authority, '@')
	userinfo, hostport := authority[:at+1], authority[at+1:]
	host, spec := hostport, ""
	if strings.HasPrefix(hostport, "[") {
		closing := strings.IndexByte(hostport, ']')
		if closing < 0 {
			return line, "", errShareLinkInvalid
		}
		host, spec = hostport[:closing+1], hostport[closing+1:]
		if spec != "" && !strings.HasPrefix(spec, ":") {
			return line, "", errShareLinkInvalid
		}
		spec = strings.TrimPrefix(spec, ":")
	} else if i := strings.IndexByte(hostport, ':'); i >= 0 {
		host, spec = hostport[:i], hostport[i+1:]
	}
	if spec == "" {
		return scheme + "://" + userinfo + host + ":443" + tail, "", nil
	}
	if !strings.ContainsAny(spec, ",-") {
		return line, "", nil
	}
	ports, err := hysteria2Ports(spec)
	if err != nil {
		return line, "", errShareLinkInvalid
	}
	first, _, _ := strings.Cut(ports, ",")
	first, _, _ = strings.Cut(first, "-")
	return scheme + "://" + userinfo + host + ":" + first + tail, ports, nil
}

func parseTUICLink(line string) (map[string]any, error) {
	u, p, err := linkBase(line, "tuic")
	if err != nil {
		return nil, err
	}
	password, ok := u.User.Password()
	if u.User.Username() == "" || !ok || password == "" {
		return nil, errors.New("TUIC 分享链接需要 uuid:password；TUIC v4 token 链接暂不支持")
	}
	q := u.Query()
	p["uuid"], p["password"] = u.User.Username(), password
	setString(p, "congestion-controller", q.Get("congestion_control"))
	setString(p, "udp-relay-mode", q.Get("udp_relay_mode"))
	setString(p, "sni", q.Get("sni"))
	if alpn := commaList(q.Get("alpn")); len(alpn) > 0 {
		p["alpn"] = alpn
	}
	if truthy(q.Get("allow_insecure")) || truthy(q.Get("insecure")) {
		p["skip-cert-verify"] = true
	}
	return p, nil
}

func parseAnyTLSLink(line string) (map[string]any, error) {
	u, p, err := linkBase(line, "anytls")
	if err != nil {
		return nil, err
	}
	password := u.User.Username()
	if password == "" {
		return nil, errShareLinkInvalid
	}
	q := u.Query()
	p["password"] = password
	setString(p, "sni", q.Get("sni"))
	setString(p, "client-fingerprint", q.Get("fp"))
	if alpn := commaList(q.Get("alpn")); len(alpn) > 0 {
		p["alpn"] = alpn
	}
	if truthy(q.Get("insecure")) || truthy(q.Get("allowInsecure")) {
		p["skip-cert-verify"] = true
	}
	return p, nil
}
