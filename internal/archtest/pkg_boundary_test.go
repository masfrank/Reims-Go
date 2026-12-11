package archtest

import (
	"strconv"
	"strings"
	"testing"
)

// zeroDepPrimitives lists public packages under pkg/ that must stay free of
// internal/* and domain dependencies. Packages present in the repository are
// checked strictly; optional entries apply as soon as those packages land.
var zeroDepPrimitives = map[string]struct {
	required        bool
	allowedPrefixes []string
}{
	"pkg/pluginproto": {required: true},
	"pkg/atomicfile":  {required: false, allowedPrefixes: []string{"golang.org/x/sys/"}},
}

func TestPublicPackagesNeverImportInternal(t *testing.T) {
	for _, s := range sources(t) {
		if s.isTest() || isGeneratedGoSource(s) {
			continue
		}
		if s.dir() != "pkg" && !strings.HasPrefix(s.dir(), "pkg/") {
			continue
		}
		for _, imp := range s.file.Imports {
			if imp.Path == nil {
				continue
			}
			p, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				continue
			}
			if strings.HasPrefix(p, modulePath+"/internal/") || p == modulePath+"/internal" {
				t.Errorf("%s imports private package %q: public pkg/* packages must never import internal/*", s.rel, p)
			}
		}
	}
}

func TestZeroDepPrimitivesBoundary(t *testing.T) {
	seen := map[string]bool{}
	for _, s := range sources(t) {
		if s.isTest() || isGeneratedGoSource(s) {
			continue
		}
		dir := s.dir()
		rule, tracked := zeroDepPrimitives[dir]
		if !tracked {
			continue
		}
		seen[dir] = true
		for _, imp := range s.file.Imports {
			if imp.Path == nil {
				continue
			}
			p, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				continue
			}
			if isStdlibImport(p) || hasAnyPrefix(p, rule.allowedPrefixes) {
				continue
			}
			t.Errorf("%s imports %q: zero-dep primitive %s may only import stdlib or %v", s.rel, p, dir, rule.allowedPrefixes)
		}
	}
	for dir, rule := range zeroDepPrimitives {
		if rule.required && !seen[dir] {
			t.Errorf("zeroDepPrimitives lists required package %s, which has no Go sources", dir)
		}
	}
}

func isStdlibImport(pkgPath string) bool {
	first := pkgPath
	if idx := strings.IndexByte(pkgPath, '/'); idx >= 0 {
		first = pkgPath[:idx]
	}
	return !strings.Contains(first, ".")
}

func hasAnyPrefix(s string, prefixes []string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}
