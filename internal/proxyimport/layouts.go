package proxyimport

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"
)

var flutterInternal = map[string]bool{
	"shared_preferences.json": true,
	"libcachedimagedata.json": true,
}

func scanLocation(loc Location, root string, key []byte) []Config {
	switch loc.Layout {
	case VortexCache:
		return scanVortex(loc, root, key)
	case SakuraCat:
		return scanSakuraCat(loc, root, key)
	case OixCloud:
		return scanOixCloud(loc, root, key)
	case Party:
		return scanParty(loc, root, key)
	case Verge:
		return scanVerge(loc, root, key)
	case Nyanpasu:
		return scanNyanpasu(loc, root, key)
	case FlClash:
		return scanFlClash(loc, root, key)
	case ClashMi:
		return scanClashMi(loc, root, key)
	case Surge:
		return scanSurge(loc, root, key)
	default:
		return scanPlain(loc, root, key)
	}
}

func scanVortex(loc Location, root string, key []byte) []Config {
	info, err := os.Lstat(filepath.Join(root, "config.yaml"))
	if err != nil || !info.Mode().IsRegular() {
		return nil
	}
	notice := Config{
		Client:         loc.Client,
		Name:           "本机配置",
		Error:          "检测到共享配置目录。私有缓存不能直接导入；请通过服务商提供的订阅链接或明文 YAML 导入。",
		MigrationGuide: true,
	}
	signConfig(&notice, filepath.Join(root, "config.yaml"), key)
	return []Config{notice}
}

func scanSakuraCat(loc Location, root string, key []byte) []Config {
	c, ok, _ := buildScannedConfig(loc, root, key, "config.json", "", "当前生效配置", "", true)
	if ok && c.Error == "" {
		return []Config{c}
	}
	var present []string
	for _, file := range []string{"config.json", "offline_cache.json"} {
		if info, err := os.Lstat(filepath.Join(root, file)); err == nil && info.Mode().IsRegular() {
			present = append(present, file)
		}
	}
	if len(present) == 0 {
		return nil
	}
	notice := Config{Client: loc.Client, Name: "私有格式配置", Error: sakuraCatConfigError}
	signConfig(&notice, root, key, present...)
	return []Config{notice}
}

func scanOixCloud(loc Location, root string, key []byte) []Config {
	var out, fallbackErrors []Config
	var encryptedFiles, flenFiles []string
	foundImportable := false
	for _, subdir := range []string{"", "profiles"} {
		files, err := listWithin(root, subdir)
		if err != nil {
			continue
		}
		count := 0
		for _, file := range files {
			if file.IsDir() {
				continue
			}
			ext := strings.ToLower(filepath.Ext(file.Name()))
			if (ext != ".yaml" && ext != ".yml" && ext != ".json" && ext != ".age") || flutterInternal[strings.ToLower(file.Name())] {
				continue
			}
			if count >= 32 {
				break
			}
			count++
			rel := file.Name()
			if subdir != "" {
				rel = filepath.Join(subdir, file.Name())
			}
			c, ok, encrypted := buildScannedConfig(loc, root, key, rel, "", file.Name(), "", subdir == "" && (file.Name() == "config.yaml" || file.Name() == "config.json"))
			if !ok {
				continue
			}
			if encrypted {
				if c.Error == flenConfigError {
					flenFiles = append(flenFiles, rel)
				} else {
					encryptedFiles = append(encryptedFiles, rel)
				}
				continue
			}
			if ext == ".age" {
				continue
			}
			if c.Error == "" {
				foundImportable = true
				out = append(out, c)
			} else {
				fallbackErrors = append(fallbackErrors, c)
			}
		}
	}
	if len(encryptedFiles) > 0 {
		sort.Strings(encryptedFiles)
		notice := Config{Client: loc.Client, Name: "加密配置", Error: encryptedConfigError}
		signConfig(&notice, filepath.Join(root, "profiles"), key, encryptedFiles...)
		out = append(out, notice)
	}
	if len(flenFiles) > 0 {
		sort.Strings(flenFiles)
		notice := Config{Client: loc.Client, Name: "私有格式配置", Error: flenConfigError}
		signConfig(&notice, root, key, flenFiles...)
		out = append(out, notice)
	}
	if len(encryptedFiles) == 0 && len(flenFiles) == 0 && !foundImportable {
		out = append(out, fallbackErrors...)
	}
	return out
}

func scanParty(loc Location, root string, key []byte) []Config {
	var out []Config
	if c, ok, _ := buildScannedConfig(loc, root, key, filepath.Join("work", "config.yaml"), "work", "当前生效配置", "", true); ok {
		out = append(out, c)
	}
	data, err := readWithin(root, "profile.yaml")
	if err != nil {
		return out
	}
	var index struct {
		Current string `yaml:"current"`
		Items   []struct {
			ID   string `yaml:"id"`
			Name string `yaml:"name"`
			Type string `yaml:"type"`
			URL  string `yaml:"url"`
		} `yaml:"items"`
	}
	if yaml.Unmarshal(data, &index) != nil {
		return out
	}
	for i, item := range index.Items {
		if i >= 64 {
			break
		}
		if (item.Type != "remote" && item.Type != "local") || item.ID == "" || item.ID == "." || item.ID == ".." || filepath.Base(item.ID) != item.ID || strings.ContainsAny(item.ID, `/\`) {
			continue
		}
		name := item.Name
		if name == "" {
			name = "已保存的配置"
		}
		if c, ok, _ := buildScannedConfig(loc, root, key, filepath.Join("profiles", item.ID+".yaml"), "work", name, item.URL, item.ID == index.Current); ok {
			out = append(out, c)
		}
	}
	return out
}

func scanVerge(loc Location, root string, key []byte) []Config {
	var out []Config
	for _, file := range []string{"clash-verge.yaml", "config.yaml"} {
		if _, err := os.Stat(filepath.Join(root, file)); !os.IsNotExist(err) {
			if c, ok, _ := buildScannedConfig(loc, root, key, file, "", "当前生效配置", "", true); ok {
				out = append(out, c)
			}
			break
		}
	}
	data, err := readWithin(root, "profiles.yaml")
	if err != nil {
		return out
	}
	var index struct {
		Current string `yaml:"current"`
		Items   []struct {
			UID  string `yaml:"uid"`
			Name string `yaml:"name"`
			File string `yaml:"file"`
			Type string `yaml:"type"`
			URL  string `yaml:"url"`
		} `yaml:"items"`
	}
	if yaml.Unmarshal(data, &index) != nil {
		return out
	}
	for i, item := range index.Items {
		if i >= 64 {
			break
		}
		if (item.Type != "remote" && item.Type != "local") || item.File == "" || filepath.Base(item.File) != item.File || strings.ContainsAny(item.File, `/\`) {
			continue
		}
		name := item.Name
		if name == "" {
			name = "已保存的配置"
		}
		if c, ok, _ := buildScannedConfig(loc, root, key, filepath.Join("profiles", item.File), "", name, item.URL, item.UID == index.Current); ok {
			out = append(out, c)
		}
	}
	return out
}

func scanNyanpasu(loc Location, root string, key []byte) []Config {
	var out []Config
	var fallback *Config
	for _, file := range []string{filepath.Join("runtime", "clash-config.yaml"), "clash-config.yaml", "clash-verge.yaml"} {
		c, ok, _ := buildScannedConfig(loc, root, key, file, "", "当前生效配置", "", true)
		if !ok {
			continue
		}
		if c.Error == "" {
			out = append(out, c)
			fallback = nil
			break
		}
		if fallback == nil {
			fallback = &c
		}
	}
	if fallback != nil {
		out = append(out, *fallback)
	}
	data, err := readWithin(root, "profiles.yaml")
	if err != nil {
		return out
	}
	for _, p := range nyanpasuProfiles(data) {
		if c, ok, _ := buildScannedConfig(loc, root, key, filepath.Join("profiles", p.file), "", p.name, p.url, p.current); ok {
			out = append(out, c)
		}
	}
	return out
}

func scanFlClash(loc Location, root string, key []byte) []Config {
	var out []Config
	current := flclashCurrentProfile(root)
	for _, subdir := range []string{"", "profiles"} {
		files, err := listWithin(root, subdir)
		if err != nil {
			continue
		}
		count := 0
		for _, file := range files {
			name := file.Name()
			ext := strings.ToLower(filepath.Ext(name))
			if file.IsDir() || flutterInternal[strings.ToLower(name)] || (ext != ".yaml" && ext != ".yml" && ext != ".json") {
				continue
			}
			if count >= 32 {
				break
			}
			count++
			label := name
			isCurrent := subdir == "profiles" && current != "" && strings.TrimSuffix(name, filepath.Ext(name)) == current
			if subdir == "" && (name == "config.yaml" || name == "config.json" || name == "gui-config.json") {
				isCurrent = true
				if name == "config.yaml" {
					label = "当前生效配置"
				}
			}
			if c, ok, _ := buildScannedConfig(loc, root, key, filepath.Join(subdir, name), subdir, label, "", isCurrent); ok && (ext != ".json" || c.Error == "") {
				out = append(out, c)
			}
		}
	}
	return out
}

func scanClashMi(loc Location, root string, key []byte) []Config {
	data, err := readWithin(root, "profiles.json")
	if err != nil {
		return nil
	}
	var index struct {
		Current  string `json:"current_id"`
		Profiles []struct {
			ID     string `json:"id"`
			Remark string `json:"remark"`
			URL    string `json:"url"`
		} `json:"profiles"`
	}
	if json.Unmarshal(data, &index) != nil || len(index.Profiles) == 0 {
		return nil
	}
	for i, item := range index.Profiles {
		if item.ID == index.Current {
			copy(index.Profiles[1:i+1], index.Profiles[:i])
			index.Profiles[0] = item
			break
		}
	}
	var out []Config
	for i, item := range index.Profiles[:min(64, len(index.Profiles))] {
		ext := strings.ToLower(filepath.Ext(item.ID))
		if filepath.Base(item.ID) != item.ID || strings.ContainsAny(item.ID, `/\`) || (ext != ".yaml" && ext != ".yml") {
			continue
		}
		name := item.Remark
		if name == "" {
			name = "已保存的配置"
		}
		if c, ok, _ := buildScannedConfig(loc, root, key, filepath.Join("profiles", item.ID), "", name, item.URL, i == 0); ok {
			out = append(out, c)
		}
	}
	return out
}

func scanSurge(loc Location, root string, key []byte) []Config {
	files, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var out []Config
	count := 0
	for _, file := range files {
		if file.IsDir() || !strings.EqualFold(filepath.Ext(file.Name()), ".conf") {
			continue
		}
		if count >= 32 {
			break
		}
		count++
		title := strings.TrimSuffix(file.Name(), filepath.Ext(file.Name()))
		if c, ok, _ := buildScannedConfig(loc, root, key, file.Name(), "", title, "", file.Name() == loc.Selected); ok {
			out = append(out, c)
		}
	}
	return out
}

func scanPlain(loc Location, root string, key []byte) []Config {
	files, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var out []Config
	remaining := 32
	for _, current := range []bool{true, false} {
		for _, file := range files {
			if remaining == 0 {
				break
			}
			name := file.Name()
			if file.IsDir() || isCurrentPlainConfig(name) != current {
				continue
			}
			ext := strings.ToLower(filepath.Ext(name))
			if ext != ".yaml" && ext != ".yml" && ext != ".json" {
				continue
			}
			if c, ok, _ := buildScannedConfig(loc, root, key, name, "", name, "", current); ok {
				out = append(out, c)
			}
			remaining--
		}
	}
	return out
}

func isCurrentPlainConfig(name string) bool {
	if runtime.GOOS == "windows" {
		name = strings.ToLower(name)
	}
	return name == "config.yaml" || name == "config.json" || name == "gui-config.json"
}

func flclashCurrentProfile(root string) string {
	data, err := readWithin(root, "shared_preferences.json")
	if err != nil {
		return ""
	}
	var prefs struct {
		Config string `json:"flutter.config"`
	}
	if json.Unmarshal(data, &prefs) != nil || prefs.Config == "" {
		return ""
	}
	var config struct {
		Current json.RawMessage `json:"currentProfileId"`
	}
	if json.Unmarshal([]byte(prefs.Config), &config) != nil || len(config.Current) == 0 {
		return ""
	}
	var id string
	if json.Unmarshal(config.Current, &id) != nil {
		var n json.Number
		if json.Unmarshal(config.Current, &n) != nil {
			return ""
		}
		id = n.String()
	}
	return id
}

type nyanpasuProfile struct {
	file, name, url string
	current         bool
}

func nyanpasuProfiles(data []byte) []nyanpasuProfile {
	var index struct {
		Current yaml.Node   `yaml:"current"`
		Items   []yaml.Node `yaml:"items"`
	}
	if yaml.Unmarshal(data, &index) != nil {
		return nil
	}
	current := map[string]bool{}
	var one string
	var many []string
	if index.Current.Decode(&one) == nil {
		current[one] = one != ""
	} else if index.Current.Decode(&many) == nil {
		for _, uid := range many {
			current[uid] = uid != ""
		}
	}
	out := []nyanpasuProfile{}
	for i, node := range index.Items {
		if i >= 64 {
			break
		}
		var item struct {
			UID    string `yaml:"uid"`
			Name   string `yaml:"name"`
			Type   string `yaml:"type"`
			File   string `yaml:"file"`
			URL    string `yaml:"url"`
			Config struct {
				Type   string `yaml:"type"`
				Source struct {
					Type    string `yaml:"type"`
					File    string `yaml:"file"`
					URL     string `yaml:"url"`
					Binding struct {
						File string `yaml:"file"`
					} `yaml:"binding"`
				} `yaml:"source"`
			} `yaml:"config"`
		}
		if node.Decode(&item) != nil {
			continue
		}
		file, remote := "", ""
		switch {
		case item.Type == "remote":
			file, remote = item.File, item.URL
		case item.Type == "local":
			file = item.File
		case item.Type == "config" && item.Config.Type == "file" && item.Config.Source.Type == "remote":
			file, remote = item.Config.Source.File, item.Config.Source.URL
		case item.Type == "config" && item.Config.Type == "file" && item.Config.Source.Type == "local":
			file = item.Config.Source.Binding.File
		default:
			continue
		}
		if file == "" || filepath.Base(file) != file || strings.ContainsAny(file, `/\`) {
			continue
		}
		name := item.Name
		if name == "" {
			name = "已保存的配置"
		}
		out = append(out, nyanpasuProfile{file: file, name: name, url: remote, current: current[item.UID]})
	}
	return out
}

func providerPath(root, providers, p string) (string, bool) {
	if filepath.IsLocal(p) {
		return filepath.Join(providers, p), true
	}
	if !filepath.IsAbs(p) {
		return "", false
	}
	if rel, err := filepath.Rel(root, p); err == nil && filepath.IsLocal(rel) {
		return rel, true
	}
	dir, err := filepath.EvalSymlinks(filepath.Dir(p))
	if err != nil {
		return "", false
	}
	rel, err := filepath.Rel(root, filepath.Join(dir, filepath.Base(p)))
	return rel, err == nil && filepath.IsLocal(rel)
}
