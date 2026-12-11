package quarantine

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
	// StateFile persists reversible quarantine batches inside the VM directory.
	StateFile       = ".reims-go-quarantine.json"
	maxBatchHistory = 24
)

// LoadLedger reads per-VM quarantine history; missing state returns an initialized empty ledger.
func LoadLedger(vmDir string) (Ledger, error) {
	var l Ledger
	if strings.TrimSpace(vmDir) == "" {
		return Ledger{Version: 1}, nil
	}
	raw, err := os.ReadFile(filepath.Join(vmDir, StateFile))
	if errors.Is(err, os.ErrNotExist) {
		return Ledger{Version: 1}, nil
	}
	if err != nil {
		return l, err
	}
	if err := json.Unmarshal(raw, &l); err != nil {
		return l, err
	}
	if l.Version == 0 {
		l.Version = 1
	}
	return l, nil
}

// SaveLedger atomically persists per-VM quarantine history in vmDir.
func SaveLedger(vmDir string, l Ledger) error {
	if strings.TrimSpace(vmDir) == "" {
		return nil
	}
	if l.Version == 0 {
		l.Version = 1
	}
	return atomicfile.WriteJSON(filepath.Join(vmDir, StateFile), l, 0o600)
}

// UpsertBatch inserts or replaces a batch while preserving bounded history (newest first).
func UpsertBatch(l *Ledger, batch QuarantineBatch) {
	if l == nil || strings.TrimSpace(batch.BatchID) == "" {
		return
	}
	for i := range l.Batches {
		if l.Batches[i].BatchID == batch.BatchID {
			l.Batches[i] = batch
			return
		}
	}
	l.Batches = append([]QuarantineBatch{batch}, l.Batches...)
	if len(l.Batches) > maxBatchHistory {
		l.Batches = l.Batches[:maxBatchHistory]
	}
}

// ApplyReceipt reconciles a guest execution receipt onto the stored batch matching receipt.BatchID.
func ApplyReceipt(l *Ledger, receipt QuarantineReceipt, now time.Time) (QuarantineBatch, bool) {
	if l == nil || receipt.BatchID == "" {
		return QuarantineBatch{}, false
	}
	if now.IsZero() {
		now = time.Now()
	}
	clean := SanitizeReceipt(receipt, now)
	for i := range l.Batches {
		b := &l.Batches[i]
		if b.BatchID != clean.BatchID {
			continue
		}
		b.Status = clean.Status
		b.Error = clean.Error
		if clean.Action == "restore" && clean.Status == "restored" {
			b.RestoredAt = clean.ReportedAt
			for j := range b.Items {
				b.Items[j].Restored = true
			}
		} else {
			b.CompletedAt = clean.ReportedAt
			if len(clean.Items) > 0 || clean.Status != "failed" {
				b.Items = clean.Items
				b.ItemCount = len(clean.Items)
				var total int64
				for _, it := range clean.Items {
					total += it.SizeBytes
				}
				b.TotalBytes = total
			}
		}
		return *b, true
	}
	return QuarantineBatch{}, false
}
