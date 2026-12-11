package egressguard

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Nwflower/reims-go/internal/atomicfile"
)

const (
	// StateFile stores per-VM pinned exit identity and 48-hour drift observations.
	StateFile       = ".reims-go-egress.json"
	maxHistoryCount = 512
)

// LoadState reads per-VM egress guard state; a missing file returns empty state with nil error.
func LoadState(vmDir string) (VMState, error) {
	var st VMState
	if strings.TrimSpace(vmDir) == "" {
		return st, nil
	}
	raw, err := os.ReadFile(filepath.Join(vmDir, StateFile))
	if errors.Is(err, os.ErrNotExist) {
		return VMState{Version: 1}, nil
	}
	if err != nil {
		return st, err
	}
	if err := json.Unmarshal(raw, &st); err != nil {
		return st, err
	}
	if st.Version == 0 {
		st.Version = 1
	}
	return st, nil
}

// SaveState atomically persists per-VM egress guard state in vmDir.
func SaveState(vmDir string, st VMState) error {
	if strings.TrimSpace(vmDir) == "" {
		return nil
	}
	if st.Version == 0 {
		st.Version = 1
	}
	return atomicfile.WriteJSON(filepath.Join(vmDir, StateFile), st, 0o600)
}

// PruneHistory removes observations older than 48 hours and caps history length.
func PruneHistory(entries []HistoryEntry, now time.Time) []HistoryEntry {
	cutoff := now.Add(-driftWindow).UnixMilli()
	kept := make([]HistoryEntry, 0, len(entries))
	for _, e := range entries {
		if e.ObservedAt < cutoff || strings.TrimSpace(e.IP) == "" {
			continue
		}
		kept = append(kept, e)
	}
	if len(kept) > maxHistoryCount {
		kept = kept[len(kept)-maxHistoryCount:]
	}
	return kept
}

// RecordObservation updates persistent VMState after an audit pass.
func RecordObservation(st *VMState, snap *ExitSnapshot, policy ExitPolicy, overall Verdict, now time.Time) {
	if st == nil {
		return
	}
	policy = NormalizePolicy(policy)
	st.History = PruneHistory(st.History, now)
	if snap == nil || strings.TrimSpace(snap.IP) == "" {
		return
	}
	cp := *snap
	st.LastExit = &cp

	if overall == VerdictPass && policy.AutoPinFirstIP && strings.TrimSpace(policy.PinExitIP) == "" && strings.TrimSpace(st.PinnedIP) == "" {
		st.PinnedIP = snap.IP
	}

	if n := len(st.History); n > 0 {
		last := st.History[n-1]
		if last.IP == snap.IP && strings.EqualFold(last.Country, snap.Country) && last.Verdict == overall &&
			now.UnixMilli()-last.ObservedAt < 15*60*1000 {
			st.History[n-1].ObservedAt = now.UnixMilli()
			return
		}
	}
	st.History = PruneHistory(append(st.History, HistoryEntry{
		IP:         snap.IP,
		Country:    strings.ToUpper(strings.TrimSpace(snap.Country)),
		ObservedAt: now.UnixMilli(),
		Verdict:    overall,
	}), now)
}

// ApproveExit explicitly pins snap.IP and resets the 48-hour drift baseline so a
// manually verified exit switch takes effect immediately without re-tripping churn rules.
func ApproveExit(st *VMState, snap *ExitSnapshot, now time.Time) {
	if st == nil || snap == nil || strings.TrimSpace(snap.IP) == "" {
		return
	}
	nowMs := now.UnixMilli()
	st.PinnedIP = strings.TrimSpace(snap.IP)
	st.ApprovedAt = nowMs
	cp := *snap
	cp.ObservedAt = nowMs
	st.LastExit = &cp
	st.History = []HistoryEntry{{
		IP:         snap.IP,
		Country:    strings.ToUpper(strings.TrimSpace(snap.Country)),
		ObservedAt: nowMs,
		Verdict:    VerdictPass,
	}}
}
