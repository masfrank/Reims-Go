package archtest

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var forbiddenBinaryExts = map[string]bool{
	".dmg":   true,
	".ipsw":  true,
	".pkg":   true,
	".exe":   true,
	".dll":   true,
	".dylib": true,
	".so":    true,
}

// oskAllowlist contains the scanner that detects leaked Apple SMC keys in
// third-party plugins and unit tests verifying redaction/scanning behavior.
var oskAllowlist = map[string]bool{
	"internal/plugin/scanner.go":       true,
	"internal/app/diagnostics_test.go": true,
}

func TestRepositoryRedlines(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	skipDirs := map[string]bool{
		".git":         true,
		".debug":       true,
		".local":       true,
		"node_modules": true,
		"dist":         true,
		"build":        true,
	}
	// Assemble dynamically so this test file does not contain the literal token.
	osk := "ourhardworkbythesewords" + "guardedpleasedontsteal"
	textExts := map[string]bool{
		".go": true, ".ts": true, ".tsx": true, ".js": true, ".mjs": true,
		".json": true, ".md": true, ".yml": true, ".yaml": true, ".toml": true, ".ps1": true,
	}

	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		ext := strings.ToLower(filepath.Ext(d.Name()))
		if forbiddenBinaryExts[ext] {
			t.Errorf("%s: binary or Apple image extension %q must never be committed to the repository", rel, ext)
			return nil
		}
		if !textExts[ext] || oskAllowlist[rel] || strings.HasSuffix(rel, "_test.go") {
			return nil
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if strings.Contains(strings.ToLower(string(raw)), osk) {
			t.Errorf("%s: contains forbidden Apple SMC OSK literal", rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
