package managedproxy

import (
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

const echConfigVersion = 0xfe0d

var (
	localInterfaceAddrs     = net.InterfaceAddrs
	errMalformedECHCfgList  = errors.New("ech-opts.config 不是有效的 ECHConfigList，请向服务商获取有效的 ECH 配置，或关闭该节点的 ech-opts")
)

type localServers struct {
	hostname  string
	addresses map[netip.Addr]bool
}

func newLocalServers() localServers {
	host, _ := os.Hostname()
	return localServers{hostname: strings.ToLower(strings.TrimSuffix(host, "."))}
}

func (local *localServers) contains(server string) bool {
	host := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(server), "."))
	if host == "" {
		return false
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") || host == "localhost.localdomain" || host == "ip6-localhost" || host == "ip6-loopback" {
		return true
	}
	if local.hostname != "" {
		short, _, _ := strings.Cut(local.hostname, ".")
		if host == local.hostname || host == short || host == short+".local" {
			return true
		}
	}
	ip, err := netip.ParseAddr(strings.TrimSuffix(strings.TrimPrefix(host, "["), "]"))
	if err != nil {
		ip = legacyIPv4(host)
		if !ip.IsValid() {
			return false
		}
	}
	ip = ip.WithZone("").Unmap()
	if ip.IsLoopback() || ip.IsUnspecified() {
		return true
	}
	if local.addresses == nil {
		local.addresses = make(map[netip.Addr]bool)
		addrs, _ := localInterfaceAddrs()
		for _, addr := range addrs {
			if prefix, err := netip.ParsePrefix(addr.String()); err == nil {
				local.addresses[prefix.Addr().Unmap()] = true
			}
		}
	}
	return local.addresses[ip]
}

func legacyIPv4(host string) netip.Addr {
	if len(host) == 0 || host[0] < '0' || host[0] > '9' {
		return netip.Addr{}
	}
	parts := strings.Split(host, ".")
	if len(parts) > 4 {
		return netip.Addr{}
	}
	var value uint32
	for i, part := range parts {
		bits := 8
		if i == len(parts)-1 {
			bits = 32 - i*8
		}
		octet, err := strconv.ParseUint(part, 0, bits)
		if err != nil || strings.ContainsAny(part, "_+") {
			return netip.Addr{}
		}
		if i == len(parts)-1 {
			value |= uint32(octet)
		} else {
			value |= uint32(octet) << (24 - 8*i)
		}
	}
	var raw [4]byte
	binary.BigEndian.PutUint32(raw[:], value)
	return netip.AddrFrom4(raw)
}

// BlockedNodes marks local listener nodes and any node/relay depending on them.
func (s Store) BlockedNodes() map[string]string {
	local := newLocalServers()
	blocked := map[string]string{}
	dependents := map[string][]string{}
	var queue []string
	for _, src := range s.Sources {
		for id, relay := range src.Relays {
			for _, member := range relay.NodeIDs {
				dependents[member] = append(dependents[member], id)
			}
		}
		for _, n := range src.Nodes {
			server, _ := n.Config["server"].(string)
			if local.contains(server) {
				blocked[n.ID] = ErrLocalProxyNode.Error()
				queue = append(queue, n.ID)
			}
			if via, _ := n.Config["dialer-proxy"].(string); via != "" {
				dependents[via] = append(dependents[via], n.ID)
			}
		}
	}
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		for _, child := range dependents[id] {
			if blocked[child] == "" {
				blocked[child] = "原代理链包含本机代理端口。请导入各跳的具体节点后重建代理链"
				queue = append(queue, child)
			}
		}
	}
	return blocked
}

func (s Store) checkRouteNodes(route []string, blocked map[string]string) ([]string, error) {
	for _, id := range route {
		if blocked[id] != "" {
			n, _ := s.Find(id)
			return route, fmt.Errorf("节点 %q 需要迁移：%w", n.Name, ErrLocalProxyNode)
		}
	}
	return route, nil
}

func unsafeOption(v any) bool {
	switch x := v.(type) {
	case map[string]any:
		for k, v := range x {
			if unsafeField(k, v) {
				return true
			}
		}
	case map[any]any:
		for k, v := range x {
			key, _ := k.(string)
			if unsafeField(key, v) {
				return true
			}
		}
	case []any:
		for _, v := range x {
			if unsafeOption(v) {
				return true
			}
		}
	}
	return false
}

func unsafeField(key string, value any) bool {
	key = optionKey(key)
	if strings.Contains(key, "path") && key != "path" {
		return true
	}
	switch key {
	case "ca", "certificate", "private-key", "interface-name", "routing-mark":
		return true
	}
	return unsafeOption(value)
}

func canonicalWireGuardPrivateKey(key string) bool {
	raw, err := base64.StdEncoding.DecodeString(key)
	if err != nil || len(raw) != 32 {
		return false
	}
	return base64.StdEncoding.EncodeToString(raw) == key
}

func normalizeWireGuardPrivateKey(typ string, p map[string]any) error {
	if typ != "wireguard" {
		return nil
	}
	if err := normalizeImportKeys(p, "private-key"); err != nil {
		return err
	}
	key, ok := p["private-key"].(string)
	if !ok || !canonicalWireGuardPrivateKey(key) {
		return errors.New("WireGuard 节点的 private-key 必须是内联的 32 字节标准 Base64，不能引用本机文件")
	}
	return nil
}

func sshPrivateKeyPath(p map[string]any) bool {
	if normalizeImportKeys(p, "private-key") != nil {
		return true
	}
	raw, exists := p["private-key"]
	if !exists {
		return false
	}
	key, ok := raw.(string)
	return !ok || !strings.Contains(key, "PRIVATE KEY")
}

func withoutProtocolPrivateKey(typ string, p map[string]any) map[string]any {
	if typ != "ssh" && typ != "wireguard" {
		return p
	}
	if _, exists := p["private-key"]; !exists {
		return p
	}
	clone := maps.Clone(p)
	delete(clone, "private-key")
	return clone
}

func checkECHOptions(p map[string]any) error {
	if err := normalizeImportKeys(p, "ech-opts"); err != nil {
		return err
	}
	raw, exists := p["ech-opts"]
	if !exists || raw == nil {
		return nil
	}
	opts, ok := raw.(map[string]any)
	if !ok {
		return errors.New("节点字段 ech-opts 必须是映射")
	}
	if err := normalizeImportKeys(opts, "enable", "config"); err != nil {
		return err
	}
	if enabled, _ := opts["enable"].(bool); !enabled {
		return nil
	}
	config, _ := opts["config"].(string)
	if strings.TrimSpace(config) == "" {
		return nil
	}
	list, err := base64.StdEncoding.DecodeString(config)
	if err != nil {
		return errors.New("ech-opts.config 不是有效的 Base64 编码，请向服务商获取有效的 ECH 配置，或关闭该节点的 ech-opts")
	}
	usable, err := usableECHConfigs(list)
	if err != nil {
		return err
	}
	if usable == 0 {
		return errors.New("ech-opts.config 中没有可用的 ECH 配置，握手必然失败；请向服务商获取有效的 ECH 配置，或关闭该节点的 ech-opts")
	}
	return nil
}

func usableECHConfigs(list []byte) (int, error) {
	if len(list) < 2 || int(binary.BigEndian.Uint16(list)) != len(list)-2 {
		return 0, errMalformedECHCfgList
	}
	rest := echReader(list[2:])
	usable := 0
	for len(rest) > 0 {
		version, ok := rest.uint16()
		if !ok {
			return 0, errMalformedECHCfgList
		}
		body, ok := rest.prefixed16()
		if !ok {
			return 0, errMalformedECHCfgList
		}
		if version != echConfigVersion {
			continue
		}
		valid, ok := usableECHConfig(body)
		if !ok {
			return 0, errMalformedECHCfgList
		}
		if valid {
			usable++
		}
	}
	return usable, nil
}

func usableECHConfig(body echReader) (valid, ok bool) {
	var publicName, extensions echReader
	if _, ok = body.take(1); !ok {
		return false, false
	}
	if _, ok = body.uint16(); !ok {
		return false, false
	}
	if _, ok = body.prefixed16(); !ok {
		return false, false
	}
	suites, ok := body.prefixed16()
	if !ok || len(suites)%4 != 0 {
		return false, false
	}
	if _, ok = body.take(1); !ok {
		return false, false
	}
	if publicName, ok = body.prefixed8(); !ok {
		return false, false
	}
	if extensions, ok = body.prefixed16(); !ok {
		return false, false
	}
	valid = validECHPublicName(string(publicName))
	for len(extensions) > 0 {
		kind, ok := extensions.uint16()
		if !ok {
			return false, false
		}
		if _, ok = extensions.prefixed16(); !ok {
			return false, false
		}
		if kind&0x8000 != 0 {
			valid = false
		}
	}
	return valid, true
}

func validECHPublicName(name string) bool {
	if len(name) > 253 {
		return false
	}
	labels := strings.Split(name, ".")
	if len(labels) <= 1 {
		return false
	}
	for _, label := range labels {
		if label == "" {
			return false
		}
		for i, r := range label {
			if r == '-' && (i == 0 || i == len(label)-1) {
				return false
			}
			if (r < '0' || r > '9') && (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && r != '-' {
				return false
			}
		}
	}
	return true
}

type echReader []byte

func (r *echReader) take(n int) (echReader, bool) {
	if len(*r) < n {
		return nil, false
	}
	out := (*r)[:n]
	*r = (*r)[n:]
	return out, true
}

func (r *echReader) uint16() (uint16, bool) {
	b, ok := r.take(2)
	if !ok {
		return 0, false
	}
	return binary.BigEndian.Uint16(b), true
}

func (r *echReader) prefixed8() (echReader, bool) {
	n, ok := r.take(1)
	if !ok {
		return nil, false
	}
	return r.take(int(n[0]))
}

func (r *echReader) prefixed16() (echReader, bool) {
	n, ok := r.uint16()
	if !ok {
		return nil, false
	}
	return r.take(int(n))
}

func subscriptionNodeDNS(data []byte) ([]string, error) {
	var input struct {
		DNS yaml.Node `yaml:"dns"`
	}
	if yaml.Unmarshal(stripUTF8BOM(data), &input) != nil || input.DNS.Kind != yaml.MappingNode {
		return nil, nil
	}
	var dns struct {
		Servers []string `yaml:"proxy-server-nameserver"`
	}
	if input.DNS.Decode(&dns) != nil {
		return nil, nil
	}
	return FilterNodeDNS(dns.Servers), nil
}

// FilterNodeDNS extracts up to 4 unique, safe remote HTTPS DoH resolvers from a profile.
func FilterNodeDNS(servers []string) []string {
	var out []string
	local := newLocalServers()
	for _, raw := range servers {
		raw = strings.TrimSpace(raw)
		if base, fragment, ok := strings.Cut(raw, "#"); ok && fragment == "DIRECT" {
			raw = base
		}
		if !isSafeSourceDNS(raw, local) {
			continue
		}
		if !slices.Contains(out, raw) {
			out = append(out, raw)
			if len(out) == 4 {
				break
			}
		}
	}
	return out
}

func privateDNSHost(host string) bool {
	addr, err := netip.ParseAddr(strings.Trim(host, "[]"))
	if err != nil {
		return false
	}
	addr = addr.Unmap()
	return addr.IsPrivate() || addr.IsLinkLocalUnicast() || netip.MustParsePrefix("100.64.0.0/10").Contains(addr)
}

func isSafeSourceDNS(raw string, local localServers) bool {
	if raw == "" || len(raw) > 2048 {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" || local.contains(u.Hostname()) || privateDNSHost(u.Hostname()) {
		return false
	}
	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return false
		}
	}
	return true
}

func validateSourceDNS(servers []string) ([]string, error) {
	if len(servers) > 4 {
		return nil, fmt.Errorf("%w: 最多支持 4 个 HTTPS DoH 地址", ErrSourceNodeDNS)
	}
	var out []string
	local := newLocalServers()
	for i, raw := range servers {
		raw = strings.TrimSpace(raw)
		u, err := url.Parse(raw)
		if err == nil && privateDNSHost(u.Hostname()) {
			continue
		}
		if err != nil || len(raw) > 2048 || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" || local.contains(u.Hostname()) {
			return nil, fmt.Errorf("%w: 第 %d 个节点 DNS 需要远程 HTTPS DoH 地址", ErrSourceNodeDNS, i+1)
		}
		if port := u.Port(); port != "" {
			n, err := strconv.Atoi(port)
			if err != nil || n < 1 || n > 65535 {
				return nil, fmt.Errorf("%w: 第 %d 个节点 DNS 端口无效", ErrSourceNodeDNS, i+1)
			}
		}
		if !slices.Contains(out, raw) {
			out = append(out, raw)
		}
	}
	return out, nil
}

func (s Store) sourceDNSPolicies(blocked map[string]string) (map[string][]string, error) {
	policies := map[string][]string{}
	owners := map[string][]string{}
	sameServers := func(a, b []string) bool {
		a, b = slices.Clone(a), slices.Clone(b)
		slices.Sort(a)
		slices.Sort(b)
		return slices.Equal(a, b)
	}
	for _, src := range s.Sources {
		servers, err := validateSourceDNS(src.NodeDNS)
		if err != nil {
			return nil, err
		}
		custom := len(servers) > 0
		if !custom {
			servers = s.NodeResolvers()
		}
		for _, node := range src.Nodes {
			if blocked[node.ID] != "" {
				continue
			}
			host, _ := node.Config["server"].(string)
			host = strings.ToLower(strings.TrimSuffix(host, "."))
			if _, err := netip.ParseAddr(strings.Trim(host, "[]")); err == nil {
				continue
			}
			if previous, ok := owners[host]; ok && !sameServers(previous, servers) {
				return nil, errors.New("多个来源对同一节点域名指定了不同 DNS，无法隔离解析；请统一节点 DNS 或移除冲突来源")
			}
			owners[host] = servers
			if custom {
				if !exactDNSHost(host) {
					return nil, errors.New("使用订阅节点 DNS 时，节点服务器必须是具体域名或 IP，不能包含通配符")
				}
				policies[host] = servers
			}
		}
	}
	return policies, nil
}

func exactDNSHost(host string) bool {
	if host == "" || len(host) > 253 {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if label == "" || len(label) > 63 {
			return false
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
				return false
			}
		}
	}
	return true
}
