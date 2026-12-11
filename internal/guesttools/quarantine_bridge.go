package guesttools

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/Nwflower/reims-go/internal/mediascrub"
	"github.com/Nwflower/reims-go/internal/quarantine"
)

// QuarantineJob represents one host-approved cache quarantine or batch-restore command
// served to ReimsGuestTools via /v1/config.
type QuarantineJob struct {
	JobID      string
	Action     string // "quarantine" | "restore"
	BatchID    string
	Categories []string
}

func (s *Server) shouldScrubTransfer(vmKey string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	st := s.envGuard.stateFor(vmKey, false)
	return st != nil && st.policy.ProxyIsolated && st.policy.ScrubTransferMetadata
}

func (s *Server) scrubClipboardPayload(vmKey string, payload ClipPayload) (ClipPayload, bool) {
	if !s.shouldScrubTransfer(vmKey) {
		return payload, false
	}
	switch payload.Kind {
	case ClipPNG:
		cleaned, changed, err := mediascrub.ScrubPNG(payload.Data)
		if err == nil && changed {
			payload.Data = cleaned
			return payload, true
		}
	case ClipText:
		cleaned, changed := mediascrub.ScrubText(string(payload.Data))
		if changed {
			payload.Data = []byte(cleaned)
			return payload, true
		}
	}
	return payload, false
}

// SetQuarantineResultHandler registers an optional callback invoked when a guest posts /v1/quarantine-result.
func (s *Server) SetQuarantineResultHandler(fn func(vmKey, vmName string, rec quarantine.QuarantineReceipt)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.envGuard.onQuarantine = fn
}

// DispatchQuarantineJob queues a one-shot quarantine or restore job for vmKey and returns a receipt channel.
func (s *Server) DispatchQuarantineJob(vmKey string, job QuarantineJob) <-chan quarantine.QuarantineReceipt {
	waitCh := make(chan quarantine.QuarantineReceipt, 1)
	job.JobID = strings.TrimSpace(job.JobID)
	job.Action = strings.TrimSpace(job.Action)
	job.BatchID = strings.TrimSpace(job.BatchID)
	job.Categories = append([]string(nil), job.Categories...)

	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.envGuard.stateFor(vmKey, true)
	cp := job
	st.pendingJob = &cp
	if st.jobWaiters == nil {
		st.jobWaiters = make(map[string]chan quarantine.QuarantineReceipt)
	}
	if job.JobID != "" {
		st.jobWaiters[job.JobID] = waitCh
	}
	return waitCh
}

func (s *Server) handleQuarantineResult(w http.ResponseWriter, r *http.Request) {
	vm := s.authenticate(r)
	if vm == nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if r.Method != http.MethodPost && r.Method != http.MethodPut {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var raw quarantine.QuarantineReceipt
	if err := json.NewDecoder(io.LimitReader(r.Body, 64*1024)).Decode(&raw); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	clean := quarantine.SanitizeReceipt(raw, time.Now())

	s.mu.Lock()
	var fn func(string, string, quarantine.QuarantineReceipt)
	var waitCh chan quarantine.QuarantineReceipt
	if cur := s.vms[vm.key]; cur != nil && cur.token == vm.token {
		st := s.envGuard.stateFor(vm.key, true)
		if st.pendingJob != nil && st.pendingJob.JobID == clean.JobID {
			st.pendingJob = nil
		}
		if st.jobWaiters != nil && clean.JobID != "" {
			waitCh = st.jobWaiters[clean.JobID]
			delete(st.jobWaiters, clean.JobID)
		}
		fn = s.envGuard.onQuarantine
	}
	s.mu.Unlock()

	if waitCh != nil {
		select {
		case waitCh <- clean:
		default:
		}
		close(waitCh)
	}
	if fn != nil {
		go fn(vm.key, vm.name, clean)
	}
	w.WriteHeader(http.StatusOK)
}
