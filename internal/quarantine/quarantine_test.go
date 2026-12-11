package quarantine

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestValidateCategoriesAndSafeTargets(t *testing.T) {
	cats, err := ValidateCategories([]string{"claude_cli_cache", "browser_cache", "claude_cli_cache"})
	if err != nil || len(cats) != 2 {
		t.Fatalf("ValidateCategories = (%v, %v)", cats, err)
	}
	if _, err := ValidateCategories([]string{"claude_projects"}); err == nil {
		t.Fatal("expected unknown category error")
	}
	if _, err := ValidateCategories(nil); err == nil {
		t.Fatal("expected empty category error")
	}

	safe := []string{
		".claude/cache",
		"Library/Caches/com.anthropic.claudefordesktop",
		"Library/Caches/Google/Chrome",
	}
	for _, p := range safe {
		if !IsSafeRelativeTarget(p) {
			t.Fatalf("expected %q to be safe", p)
		}
	}

	unsafe := []string{
		"",
		"../secret",
		"/etc/passwd",
		"~/.ssh",
		".git",
		"Projects/myapp",
		"Documents/notes.txt",
		".claude/projects/repo",
		".claude/cache/../../.git/config",
		"Library/Keychains/login.keychain-db",
	}
	for _, p := range unsafe {
		if IsSafeRelativeTarget(p) {
			t.Fatalf("expected %q to be rejected", p)
		}
	}
}

func TestLedgerQuarantineAndRestoreLifecycle(t *testing.T) {
	dir := t.TempDir()
	now := time.Unix(1_700_000_000, 0)
	batchID := NewBatchID(now)

	l, err := LoadLedger(dir)
	if err != nil || len(l.Batches) != 0 {
		t.Fatalf("LoadLedger empty = (%+v, %v)", l, err)
	}
	UpsertBatch(&l, QuarantineBatch{
		BatchID:     batchID,
		Status:      "pending",
		Categories:  []string{"claude_cli_cache"},
		RequestedAt: now.UnixMilli(),
	})

	updated, ok := ApplyReceipt(&l, QuarantineReceipt{
		JobID:   "job-1",
		Action:  "quarantine",
		BatchID: batchID,
		Status:  "quarantined",
		Items: []QuarantineItem{
			{Category: "claude_cli_cache", RelPath: ".claude/cache", QuarantinedPath: ".reims-quarantine/" + batchID + "/claude_cli_cache/cache", SizeBytes: 4096},
			{Category: "claude_cli_cache", RelPath: ".claude/projects/should-drop", SizeBytes: 999},
		},
	}, now.Add(time.Second))
	if !ok || updated.Status != "quarantined" || updated.ItemCount != 1 || updated.TotalBytes != 4096 {
		t.Fatalf("ApplyReceipt(quarantine) = (%+v, %v)", updated, ok)
	}

	restored, ok := ApplyReceipt(&l, QuarantineReceipt{
		JobID:   "job-2",
		Action:  "restore",
		BatchID: batchID,
		Status:  "restored",
	}, now.Add(2*time.Second))
	if !ok || restored.Status != "restored" || len(restored.Items) != 1 || !restored.Items[0].Restored {
		t.Fatalf("ApplyReceipt(restore) = (%+v, %v)", restored, ok)
	}

	if err := SaveLedger(dir, l); err != nil {
		t.Fatal(err)
	}
	reloaded, err := LoadLedger(dir)
	if err != nil || len(reloaded.Batches) != 1 || reloaded.Batches[0].Status != "restored" {
		t.Fatalf("LoadLedger after Save = (%+v, %v)", reloaded, err)
	}
}

func TestPhase6TargetAllowlistAndRuneSafeBounds(t *testing.T) {
	if IsSafeRelativeTarget(".claude/todos") || IsSafeRelativeTarget(".claude/todos/sub") {
		t.Fatal("~/.claude/todos must be excluded from quarantine allowlist")
	}
	for _, okPath := range []string{
		".claude/statsig",
		"Library/Caches/com.apple.Safari",
		"Library/Containers/com.apple.Safari/Data/Library/Caches",
		"Library/Caches/com.microsoft.edgemac",
		"Library/Caches/com.brave.Browser",
	} {
		if !IsSafeRelativeTarget(okPath) {
			t.Fatalf("expected %q to be in safe quarantine allowlist", okPath)
		}
	}
	rec := SanitizeReceipt(QuarantineReceipt{
		JobID:   "job-utf8",
		BatchID: "q-20261211-0001",
		Status:  "failed",
		Error:   strings.Repeat("中", 210),
	}, time.Now())
	if !utf8.ValidString(rec.Error) || len([]rune(rec.Error)) != 200 {
		t.Fatalf("SanitizeReceipt truncated UTF-8 unsafely: runes=%d valid=%v", len([]rune(rec.Error)), utf8.ValidString(rec.Error))
	}
}
