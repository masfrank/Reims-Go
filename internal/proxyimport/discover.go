// Package proxyimport reads node configurations from known local client data
// directories without launching any client, executing scripts, or modifying files.
package proxyimport

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/Nwflower/reims-go/internal/managedproxy"
	"go.yaml.in/yaml/v3"
)

// Config exposes safe display metadata for one discovered client profile.
type Config struct {
	ID             string `json:"id"`
	SourceID       string `json:"-"`
	Client         string `json:"client"`
	Name           string `json:"name"`
	Current        bool   `json:"current"`
	Nodes          int    `json:"nodes"`
	Skipped        int    `json:"skipped"`
	Warning        string `json:"warning,omitempty"`
	Error          string `json:"error,omitempty"`
	Refreshable    bool   `json:"refreshable"`
	MigrationGuide bool   `json:"migration_guide,omitempty"`
	Data           []byte `json:"-"`
	URL            string `json:"-"`
}

// Layout selects how a client profile directory is inspected.
type Layout int

const (
	Plain Layout = iota
	Verge
	Party
	OixCloud
	Surge
	Nyanpasu
	SakuraCat
	FlClash
	ClashMi
	VortexCache
)

const (
	encryptedConfigError = "配置文件使用 age 加密，无法直接导入。请从原客户端或服务商导出明文 Clash/Mihomo YAML 后通过“添加来源”导入"
	flenConfigError      = "FlClash for oixCloud 的配置以私有加密格式保存，无法直接导入。请从服务商用户中心取得兼容的 Clash/Mihomo 订阅或 YAML 后导入"
	sakuraCatConfigError = "SakuraCat 的配置使用私有格式保存，不能把它的本机代理端口当作节点。请从服务商用户中心取得个人 Clash/Mihomo 订阅、YAML 或分享链接后导入"
)

// Location binds a proxy client name to its data directory and layout format.
type Location struct {
	Client    string
	Directory string
	Layout    Layout
	Selected  string
}

// Locations returns known client data paths for the target OS and user environment.
func Locations(platform, home, dataHome, configHome string) []Location {
	if configHome == "" {
		configHome = filepath.Join(home, ".config")
	}
	if dataHome == "" {
		switch platform {
		case "darwin":
			dataHome = filepath.Join(home, "Library", "Application Support")
		case "windows":
			dataHome = filepath.Join(home, "AppData", "Roaming")
		default:
			dataHome = filepath.Join(home, ".local", "share")
		}
	}
	partyHome := configHome
	if platform == "darwin" || platform == "windows" {
		partyHome = dataHome
	}
	nyanpasuHome := filepath.Join(configHome, "clash-nyanpasu")
	if platform == "darwin" || platform == "windows" {
		nyanpasuHome = filepath.Join(dataHome, "Clash Nyanpasu", "config")
	}
	out := []Location{
		{"FlClash", filepath.Join(dataHome, "com.follow.clash"), FlClash, ""},
		{"FlClash for oixCloud", filepath.Join(dataHome, "com.oixcloud.clash"), OixCloud, ""},
		{"Clash Verge Rev", filepath.Join(dataHome, "io.github.clash-verge-rev.clash-verge-rev"), Verge, ""},
		{"Clash Neo", filepath.Join(dataHome, "io.github.clash-neo"), Verge, ""},
		{"Clash Party", filepath.Join(partyHome, "mihomo-party"), Party, ""},
		{"Clash Nyanpasu", nyanpasuHome, Nyanpasu, ""},
		{"Clash Verge", filepath.Join(configHome, "clash-verge"), Verge, ""},
		{"Clash / ClashX", filepath.Join(configHome, "clash"), Plain, ""},
		{"Mihomo", filepath.Join(configHome, "mihomo"), Plain, ""},
		{"ShadowsocksR", filepath.Join(configHome, "shadowsocksr"), Plain, ""},
		{"Shadowsocks", filepath.Join(configHome, "shadowsocks"), Plain, ""},
	}
	if legacy := filepath.Join(home, ".config", "clash-nyanpasu"); legacy != nyanpasuHome {
		out = append(out, Location{"Clash Nyanpasu", legacy, Nyanpasu, ""})
	}
	if platform == "darwin" {
		out = append(out, Location{"ClashX Meta", filepath.Join(home, ".config", "clash.meta"), Plain, ""})
		if custom := filepath.Join(configHome, "clash.meta"); custom != filepath.Join(home, ".config", "clash.meta") {
			out = append(out, Location{"ClashX Meta", custom, Plain, ""})
		}
		out = append(out, Location{"ShadowsocksX-NG", filepath.Join(home, ".ShadowsocksX-NG"), Plain, ""})
		out = append(out, Location{"飞鸟加速", filepath.Join(dataHome, "com.fnjs.clash", "clash"), Plain, ""})
		out = append(out, Location{"Vortex (蓝天云 / SakuraCat)", filepath.Join(home, ".config", "com.vortex.helper"), VortexCache, ""})
		out = append(out, surgeProfileDirectories(home)...)
	}
	if platform == "windows" {
		out = append(out,
			Location{"FlClash", filepath.Join(dataHome, "com.follow", "FlClash"), FlClash, ""},
			Location{"FlClash", filepath.Join(dataHome, "com.follow", "clash"), FlClash, ""},
			Location{"FlClash for oixCloud", filepath.Join(dataHome, "com.oixcloud", "FlClash"), OixCloud, ""},
			Location{"FlClash for oixCloud", filepath.Join(dataHome, "com.follow", "FlClash for oixCloud"), OixCloud, ""},
			Location{"SakuraCat", filepath.Join(dataHome, "SakuraCat", "SakuraCat"), SakuraCat, ""},
			Location{"Clash Mi", filepath.Join(dataHome, "clashmi", "clashmi"), ClashMi, ""},
			Location{"Clash / Mihomo", filepath.Join(home, ".config", "clash"), Plain, ""},
			Location{"Clash Verge", filepath.Join(home, ".config", "clash-verge"), Verge, ""},
			Location{"ShadowsocksR", filepath.Join(dataHome, "ShadowsocksR"), Plain, ""},
		)
	}
	return out
}

// Discover scans known local proxy client directories and signs each profile with key.
func Discover(key []byte) ([]Config, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, errors.New("无法读取当前用户的配置目录，请重新检测或手动导入文件")
	}
	dataHome := os.Getenv("XDG_DATA_HOME")
	if runtime.GOOS == "windows" {
		dataHome = os.Getenv("APPDATA")
	}
	if runtime.GOOS == "darwin" {
		dataHome = ""
	}
	return Scan(Locations(runtime.GOOS, home, dataHome, os.Getenv("XDG_CONFIG_HOME")), key), nil
}

// Scan inspects the supplied Locations and returns discovered profile candidates.
func Scan(locations []Location, key []byte) []Config {
	out := []Config{}
	seen := map[string]bool{}
	for _, loc := range locations {
		root, err := filepath.EvalSymlinks(loc.Directory)
		if err != nil || seen[root] {
			continue
		}
		seen[root] = true
		out = append(out, scanLocation(loc, root, key)...)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if (out[i].Error == "") != (out[j].Error == "") {
			return out[i].Error == ""
		}
		return out[i].Current && !out[j].Current
	})
	return out
}

func buildScannedConfig(loc Location, root string, key []byte, file, providers, name, remote string, current bool) (c Config, ok, encrypted bool) {
	data, err := readWithin(root, file)
	if os.IsNotExist(err) {
		return Config{}, false, false
	}
	c = Config{Client: loc.Client, Name: displayName(name), Current: current}
	identity := filepath.Join(root, file)
	switch {
	case err != nil:
		c.Error = "无法读取这份配置，请检查文件权限或改为手动导入"
	case loc.Layout == Surge:
		c.Data, c.Warning, err = surgeData(root, file)
		if err != nil {
			c.Error = err.Error()
		}
	case isAgeEncrypted(data):
		encrypted = true
		c.Error = encryptedConfigError
	case loc.Layout == OixCloud && isFlenContainer(data):
		encrypted = true
		c.Error = flenConfigError
	default:
		c.Data, c.Warning, err = nodeData(root, providers, data)
		if err != nil {
			c.Error = "这份配置没有可导入的节点，或格式暂不支持；请从原软件导出 Clash/Mihomo 配置"
		}
	}
	if c.Error == "" {
		var preview managedproxy.Store
		if _, err := preview.ImportWithPruned(c.Name, "", c.Data, "preview", 0, ""); err != nil && !errors.Is(err, managedproxy.ErrLocalProxyNode) {
			c.Error = "这份配置没有可导入的节点；请从原软件导出含节点的 Clash/Mihomo 配置"
			if loc.Layout == Surge {
				c.Error = err.Error()
			} else if errors.Is(err, managedproxy.ErrSourceNodeDNS) {
				c.Error = err.Error() + "。请在原软件中把节点 DNS 改为远程 HTTPS DoH 地址后重新导出"
			}
		} else if err != nil {
			c.Error = err.Error()
		} else {
			c.Nodes = len(preview.Sources[0].Nodes)
			c.Skipped = len(preview.Sources[0].Skipped)
		}
	}
	if u, err := url.Parse(remote); err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.Fragment == "" {
		c.URL = remote
		c.Refreshable = true
	}
	signConfig(&c, identity, key)
	return c, true, encrypted
}

func signConfig(c *Config, identity string, key []byte, extra ...string) {
	h := sha256.Sum256([]byte(identity))
	c.SourceID = "local-" + hex.EncodeToString(h[:12])
	mac := hmac.New(sha256.New, key)
	for _, value := range []string{identity, c.Client, c.Name, c.URL, c.Warning, c.Error, fmt.Sprint(c.Current), string(c.Data)} {
		mac.Write([]byte(value))
		mac.Write([]byte{0})
	}
	for _, value := range extra {
		mac.Write([]byte(value))
		mac.Write([]byte{0})
	}
	c.ID = hex.EncodeToString(mac.Sum(nil))
}

func isAgeEncrypted(data []byte) bool {
	trimmed := bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	if bytes.HasPrefix(trimmed, []byte("age-encryption.org/v1\n")) ||
		bytes.HasPrefix(trimmed, []byte("age-encryption.org/v1\r\n")) {
		return true
	}
	trimmed = bytes.TrimLeft(trimmed, " \t\r\n")
	return bytes.HasPrefix(trimmed, []byte("-----BEGIN AGE ENCRYPTED FILE-----\n")) ||
		bytes.HasPrefix(trimmed, []byte("-----BEGIN AGE ENCRYPTED FILE-----\r\n"))
}

func isFlenContainer(data []byte) bool {
	return bytes.HasPrefix(data, []byte("FLEN"))
}

func listWithin(root, subdir string) ([]os.DirEntry, error) {
	if subdir == "" {
		return os.ReadDir(root)
	}
	if !filepath.IsLocal(subdir) {
		return nil, errors.New("配置路径不受支持")
	}
	dir, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	f, err := dir.Open(subdir)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.IsDir() {
		return nil, errors.New("配置目录不可读取")
	}
	entries, err := f.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	return entries, nil
}

func displayName(name string) string {
	name = strings.TrimSpace(name)
	for len(name) > 60 {
		r := []rune(name)
		name = string(r[:len(r)-1])
	}
	if name == "" {
		return "本机配置"
	}
	return name
}

func readWithin(root, relative string) ([]byte, error) {
	if !filepath.IsLocal(relative) {
		return nil, errors.New("配置路径不受支持")
	}
	dir, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	f, err := dir.Open(relative)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > managedproxy.MaxImport {
		return nil, errors.New("配置文件不可读取或超过 8 MiB")
	}
	data, err := io.ReadAll(io.LimitReader(f, managedproxy.MaxImport+1))
	if err != nil || len(data) > managedproxy.MaxImport {
		return nil, errors.New("无法完整读取配置文件")
	}
	return data, nil
}

func nodeData(root, providers string, data []byte) ([]byte, string, error) {
	var input struct {
		DNS         yaml.Node        `yaml:"dns"`
		Proxies     []map[string]any `yaml:"proxies"`
		Payload     []map[string]any `yaml:"payload"`
		ProxyGroups []map[string]any `yaml:"proxy-groups"`
		Providers   map[string]struct {
			Type    string           `yaml:"type"`
			Path    string           `yaml:"path"`
			Payload []map[string]any `yaml:"payload"`
		} `yaml:"proxy-providers"`
	}
	if yaml.Unmarshal(bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF}), &input) != nil {
		return nil, "", errors.New("配置格式无效")
	}
	var nodeDNS []string
	if input.DNS.Kind == yaml.MappingNode {
		var dnsCfg struct {
			Servers []string `yaml:"proxy-server-nameserver"`
		}
		if input.DNS.Decode(&dnsCfg) == nil {
			nodeDNS = managedproxy.FilterNodeDNS(dnsCfg.Servers)
		}
	}
	if len(input.Proxies) == 0 {
		input.Proxies = input.Payload
	}
	missing := loadLocalProviders(root, providers, len(data), input.Providers, &input.Proxies)
	if len(input.Proxies) == 0 {
		var err error
		input.Proxies, err = shadowsocksNodes(data)
		if err != nil {
			return nil, "", err
		}
	}
	seen := map[string]bool{}
	unique := make([]map[string]any, 0, len(input.Proxies))
	for _, n := range input.Proxies {
		b, err := json.Marshal(n)
		if err != nil {
			return nil, "", err
		}
		if !seen[string(b)] {
			seen[string(b)] = true
			unique = append(unique, n)
		}
	}
	output := map[string]any{"proxies": unique}
	if len(input.ProxyGroups) > 0 {
		output["proxy-groups"] = input.ProxyGroups
	}
	if len(nodeDNS) > 0 {
		output["dns"] = map[string]any{"proxy-server-nameserver": nodeDNS}
	}
	result, err := json.Marshal(output)
	warning := ""
	if missing > 0 {
		warning = fmt.Sprintf("有 %d 份节点列表未能从本机缓存读取，这些节点不会导入。可先在原软件中更新配置，再重新检测。", missing)
	}
	return result, warning, err
}

func loadLocalProviders(
	root, providers string,
	total int,
	defs map[string]struct {
		Type    string           `yaml:"type"`
		Path    string           `yaml:"path"`
		Payload []map[string]any `yaml:"payload"`
	},
	dest *[]map[string]any,
) int {
	names := make([]string, 0, len(defs))
	for name := range defs {
		names = append(names, name)
	}
	sort.Strings(names)
	missing := 0
	for i, name := range names {
		if i >= 32 {
			missing++
			continue
		}
		def := defs[name]
		if strings.EqualFold(strings.TrimSpace(def.Type), "inline") && len(def.Payload) > 0 {
			*dest = append(*dest, def.Payload...)
			continue
		}
		p, ok := providerPath(root, providers, def.Path)
		if !ok {
			missing++
			continue
		}
		cached, err := readWithin(root, p)
		total += len(cached)
		if err != nil || total > managedproxy.MaxImport {
			missing++
			continue
		}
		var nodes struct {
			Proxies []map[string]any `yaml:"proxies"`
			Payload []map[string]any `yaml:"payload"`
		}
		if yaml.Unmarshal(cached, &nodes) != nil {
			missing++
			continue
		}
		if len(nodes.Proxies) == 0 {
			nodes.Proxies = nodes.Payload
		}
		if len(nodes.Proxies) == 0 {
			missing++
			continue
		}
		*dest = append(*dest, nodes.Proxies...)
	}
	return missing
}

func shadowsocksNodes(data []byte) ([]map[string]any, error) {
	type server struct {
		Server           string `json:"server"`
		Port             int    `json:"server_port"`
		Password         string `json:"password"`
		Method           string `json:"method"`
		Protocol         string `json:"protocol"`
		ProtocolParam    string `json:"protocolparam"`
		ProtocolParamAlt string `json:"protocol_param"`
		Obfs             string `json:"obfs"`
		ObfsParam        string `json:"obfsparam"`
		ObfsParamAlt     string `json:"obfs_param"`
		Remarks          string `json:"remarks"`
		RemarksBase64    string `json:"remarks_base64"`
		Plugin           string `json:"plugin"`
	}
	var config struct {
		Configs []server `json:"configs"`
	}
	if json.Unmarshal(data, &config) != nil {
		return nil, errors.New("不是受支持的节点配置")
	}
	if len(config.Configs) == 0 {
		var single server
		if json.Unmarshal(data, &single) != nil || single.Server == "" {
			return nil, errors.New("没有节点")
		}
		config.Configs = []server{single}
	}
	if len(config.Configs) > 3000 {
		return nil, errors.New("节点过多")
	}
	out := []map[string]any{}
	names := map[string]int{}
	for i, n := range config.Configs {
		if n.Server == "" || n.Port < 1 || n.Port > 65535 || n.Method == "" || n.Plugin != "" {
			return nil, errors.New("节点不完整或插件暂不支持")
		}
		name := n.Remarks
		if name == "" && n.RemarksBase64 != "" {
			if raw, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(n.RemarksBase64, "=")); err == nil {
				name = string(raw)
			}
		}
		if name == "" {
			name = fmt.Sprintf("节点 %d", i+1)
		}
		names[name]++
		if names[name] > 1 {
			name = fmt.Sprintf("%s (%d)", name, names[name])
		}
		node := map[string]any{"name": name, "type": "ss", "server": n.Server, "port": n.Port, "cipher": n.Method, "password": n.Password}
		if n.Protocol != "" {
			if n.Obfs == "" {
				return nil, errors.New("SSR 混淆字段缺失")
			}
			node["type"], node["protocol"], node["obfs"] = "ssr", n.Protocol, n.Obfs
			if n.ProtocolParam == "" {
				n.ProtocolParam = n.ProtocolParamAlt
			}
			if n.ObfsParam == "" {
				n.ObfsParam = n.ObfsParamAlt
			}
			node["protocol-param"], node["obfs-param"] = n.ProtocolParam, n.ObfsParam
		}
		out = append(out, node)
	}
	return out, nil
}
