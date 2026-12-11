package archtest

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var stringLiteral = regexp.MustCompile("[\"'`]([A-Za-z0-9_.-]+)(?:[\"'`]|[$]{|%s)")

// Every message costs a translation in every language pack, so one that no
// code shows must go. A key also counts as used when code builds it from a
// literal prefix, such as "cli.start." + step.
func TestCatalogHasNoUnusedMessages(t *testing.T) {
	literals := map[string]bool{}
	collect := func(text string) {
		for _, m := range stringLiteral.FindAllStringSubmatch(text, -1) {
			literals[m[1]] = true
		}
	}
	for _, s := range sources(t) {
		if !strings.HasSuffix(s.rel, "_gen.go") && !s.isTest() {
			collect(s.raw)
		}
	}
	err := filepath.WalkDir(filepath.Join("..", "..", "frontend", "src"), func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.Contains(p, ".gen.") {
			return err
		}
		raw, err := os.ReadFile(p)
		collect(string(raw))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	used := func(key string) bool {
		if literals[key] {
			return true
		}
		for i := range key {
			if (key[i] == '.' || key[i] == '_') && literals[key[:i+1]] {
				return true
			}
		}
		return false
	}
	catalogs, err := filepath.Glob(filepath.Join("..", "..", "locales", "en-US", "*.json"))
	if err != nil || len(catalogs) == 0 {
		t.Fatalf("no message catalogs: %v", err)
	}
	for _, path := range catalogs {
		if filepath.Base(path) == "macos-glossary.json" {
			continue // Apple's wording, looked up by the text it translates
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var messages map[string]json.RawMessage
		if err := json.Unmarshal(raw, &messages); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		for key := range messages {
			if !strings.HasPrefix(key, "$") && !used(key) {
				t.Errorf("%s: no code shows message %q", filepath.Base(path), key)
			}
		}
	}
}

var (
	devArtifactRe = regexp.MustCompile(`(?:docs/|AGENTS\.md|PR\s*#\d|internal/)`)
	bannedZhTerms = []string{"内核包", "驱动包", "内嵌工具", "正式分支", "主干版"}
	// legacyNinKeys is a shrink-only ratchet for existing zh-CN copy that still
	// uses "您". New keys must not use "您"; remove entries here once rewritten.
	legacyNinKeys = map[string]bool{
		"plugins.json:pluginRiskNative": true,
		"plugins.json:pluginRiskUi":     true,
	}
)

func extractLocaleMessage(raw json.RawMessage) (string, bool) {
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s, true
	}
	var obj struct {
		Message string `json:"message"`
	}
	if err := json.Unmarshal(raw, &obj); err == nil && obj.Message != "" {
		return obj.Message, true
	}
	return "", false
}

// TestLocaleCopyAndGlossaryHygiene enforces user-facing copy rules (no
// exclamation marks, no developer paths/PR refs, no "成功", shrink-only "您",
// and no banned glossary synonyms) across built-in locale catalogs.
func TestLocaleCopyAndGlossaryHygiene(t *testing.T) {
	seenNin := map[string]bool{}
	for _, locale := range []string{"zh-CN", "en-US"} {
		catalogs, err := filepath.Glob(filepath.Join("..", "..", "locales", locale, "*.json"))
		if err != nil || len(catalogs) == 0 {
			t.Fatalf("no message catalogs for %s: %v", locale, err)
		}
		for _, p := range catalogs {
			base := filepath.Base(p)
			if base == "macos-glossary.json" {
				continue
			}
			raw, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			var messages map[string]json.RawMessage
			if err := json.Unmarshal(raw, &messages); err != nil {
				t.Fatalf("%s/%s: %v", locale, base, err)
			}
			for key, val := range messages {
				if strings.HasPrefix(key, "$") {
					continue
				}
				msg, ok := extractLocaleMessage(val)
				if !ok {
					continue
				}
				if strings.ContainsAny(msg, "!！") {
					t.Errorf("%s/%s:%s contains exclamation mark: %q", locale, base, key, msg)
				}
				if devArtifactRe.MatchString(msg) {
					t.Errorf("%s/%s:%s exposes developer path or PR reference: %q", locale, base, key, msg)
				}
				if locale != "zh-CN" {
					continue
				}
				if strings.Contains(msg, "成功") {
					t.Errorf("%s/%s:%s uses forbidden copy word \"成功\": %q", locale, base, key, msg)
				}
				for _, term := range bannedZhTerms {
					if strings.Contains(msg, term) {
						t.Errorf("%s/%s:%s uses banned glossary synonym %q: %q", locale, base, key, term, msg)
					}
				}
				if strings.Contains(msg, "您") {
					id := base + ":" + key
					if legacyNinKeys[id] {
						seenNin[id] = true
					} else {
						t.Errorf("%s/%s:%s uses forbidden polite pronoun \"您\": %q", locale, base, key, msg)
					}
				}
			}
		}
	}
	for id := range legacyNinKeys {
		if !seenNin[id] {
			t.Errorf("legacyNinKeys contains stale entry %s; remove it to tighten the ratchet", id)
		}
	}
}
