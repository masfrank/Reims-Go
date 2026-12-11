package egressguard

import (
	"testing"
	"time"
)

func TestStorePersistenceAutoPinPruneAndApprove(t *testing.T) {
	dir := t.TempDir()
	now := time.Unix(1_700_100_000, 0)

	st, err := LoadState(dir)
	if err != nil || st.Version != 1 {
		t.Fatalf("empty LoadState = (%+v, %v)", st, err)
	}

	policy := NormalizePolicy(ExitPolicy{AutoPinFirstIP: true})
	RecordObservation(&st, &ExitSnapshot{IP: "198.51.100.1", Country: "US", ObservedAt: now.Add(-49 * time.Hour).UnixMilli()}, policy, VerdictPass, now.Add(-49*time.Hour))
	RecordObservation(&st, &ExitSnapshot{IP: "198.51.100.2", Country: "US", ObservedAt: now.UnixMilli()}, policy, VerdictPass, now)

	// Old entry (>48h) pruned, first pass auto-pinned.
	if len(st.History) != 1 || st.History[0].IP != "198.51.100.2" {
		t.Fatalf("pruned History = %+v", st.History)
	}
	if st.PinnedIP != "198.51.100.1" {
		t.Fatalf("PinnedIP = %q, want 198.51.100.1", st.PinnedIP)
	}

	ApproveExit(&st, &ExitSnapshot{IP: "203.0.113.99", Country: "JP"}, now)
	if err := SaveState(dir, st); err != nil {
		t.Fatalf("SaveState: %v", err)
	}
	loaded, err := LoadState(dir)
	if err != nil {
		t.Fatalf("LoadState: %v", err)
	}
	if loaded.PinnedIP != "203.0.113.99" || loaded.ApprovedAt != now.UnixMilli() || len(loaded.History) != 1 {
		t.Fatalf("reloaded state = %+v", loaded)
	}
}
