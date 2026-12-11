package quarantine

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"
	"time"
)

var batchIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{4,64}$`)

var allowedRelPrefixes = []string{
	".claude/cache",
	".claude/statsig",
	".claude/todos",
	"Library/Application Support/Claude/Cache",
	"Library/Application Support/Claude/Code Cache",
	"Library/Application Support/Claude/GPUCache",
	"Library/Caches/com.anthropic.claudefordesktop",
	"Library/Caches/Google/Chrome",
	"Library/Caches/com.apple.Safari",
	"Library/Caches/company.thebrowser.Browser",
	"Library/Caches/Firefox",
	"Library/Caches/com.apple.nsurlsessiond",
	"Library/Caches/CloudKit",
	"Library/Caches/GeoServices",
	"Library/Caches/com.apple.networkserviceproxy",
}

var deniedSegments = []string{
	".git",
	"Documents",
	"Desktop",
	"Downloads",
	"Projects",
	"Workspace",
	"src",
	".ssh",
	".gnupg",
	".claude/projects",
	".claude/settings.json",
	".claude.json",
	"Library/Keychains",
	"Library/Cookies",
}

// ValidateCategories validates and deduplicates requested quarantine categories.
func ValidateCategories(cats []string) ([]string, error) {
	validSet := make(map[string]bool, len(allowedCategories))
	for _, c := range allowedCategories {
		validSet[c.ID] = true
	}
	seen := make(map[string]bool)
	var out []string
	for _, raw := range cats {
		c := strings.TrimSpace(raw)
		if c == "" {
			continue
		}
		if !validSet[c] {
			return nil, fmt.Errorf("unsupported quarantine category %q", c)
		}
		if !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("at least one quarantine category must be selected")
	}
	return out, nil
}

// IsSafeRelativeTarget ensures rel lies strictly inside an allowed user cache
// subtree and never aliases protected project, workspace, or credential paths.
func IsSafeRelativeTarget(rel string) bool {
	if rel == "" || strings.ContainsAny(rel, "\x00\r\n\\") || strings.HasPrefix(rel, "/") || strings.HasPrefix(rel, "~") {
		return false
	}
	cleaned := path.Clean(rel)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return false
	}
	for _, denied := range deniedSegments {
		if cleaned == denied || strings.HasPrefix(cleaned, denied+"/") || strings.Contains(cleaned, "/"+denied+"/") || strings.HasSuffix(cleaned, "/"+denied) {
			return false
		}
	}
	for _, allowed := range allowedRelPrefixes {
		if cleaned == allowed || strings.HasPrefix(cleaned, allowed+"/") {
			return true
		}
	}
	return false
}

// NewBatchID generates a collision-resistant reversible quarantine batch ID.
func NewBatchID(now time.Time) string {
	if now.IsZero() {
		now = time.Now()
	}
	var rnd [2]byte
	_, _ = rand.Read(rnd[:])
	return fmt.Sprintf("q-%s-%s", now.UTC().Format("20060102-150405"), hex.EncodeToString(rnd[:]))
}

// SanitizeReceipt normalizes an untrusted guest quarantine receipt against path allowlists.
func SanitizeReceipt(in QuarantineReceipt, now time.Time) QuarantineReceipt {
	if now.IsZero() {
		now = time.Now()
	}
	out := QuarantineReceipt{
		JobID:      cleanBounded(in.JobID, 64),
		BatchID:    cleanBounded(in.BatchID, 64),
		Error:      cleanBounded(in.Error, 200),
		ReportedAt: in.ReportedAt,
	}
	if !batchIDPattern.MatchString(out.BatchID) {
		out.BatchID = ""
	}
	if out.ReportedAt <= 0 {
		out.ReportedAt = now.UnixMilli()
	}
	switch strings.ToLower(strings.TrimSpace(in.Action)) {
	case "quarantine", "restore":
		out.Action = strings.ToLower(strings.TrimSpace(in.Action))
	default:
		out.Action = "quarantine"
	}
	switch strings.ToLower(strings.TrimSpace(in.Status)) {
	case "quarantined", "restored", "failed":
		out.Status = strings.ToLower(strings.TrimSpace(in.Status))
	default:
		if out.Action == "restore" {
			out.Status = "restored"
		} else {
			out.Status = "quarantined"
		}
	}
	validCats := make(map[string]bool, len(allowedCategories))
	for _, c := range allowedCategories {
		validCats[c.ID] = true
	}
	for _, item := range in.Items {
		if len(out.Items) >= 64 {
			break
		}
		if !validCats[item.Category] || !IsSafeRelativeTarget(item.RelPath) {
			continue
		}
		size := item.SizeBytes
		if size < 0 {
			size = 0
		}
		qPath := cleanBounded(item.QuarantinedPath, 240)
		out.Items = append(out.Items, QuarantineItem{
			Category:        item.Category,
			RelPath:         path.Clean(item.RelPath),
			QuarantinedPath: qPath,
			SizeBytes:       size,
			MovedAt:         item.MovedAt,
			Restored:        item.Restored || out.Status == "restored",
		})
	}
	return out
}

func cleanBounded(raw string, maxLen int) string {
	s := strings.TrimSpace(raw)
	if len(s) > maxLen {
		s = s[:maxLen]
	}
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
}
