package guesttools

import (
	"crypto/sha256"
	"encoding/hex"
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

func (s *Server) scrubTextForVM(vmKey, text string) string {
	if text == "" || !s.shouldScrubTransfer(vmKey) {
		return text
	}
	cleaned, _ := mediascrub.ScrubText(text)
	return cleaned
}

func (s *Server) scrubClipboardPayload(vmKey string, payload ClipPayload) (ClipPayload, bool) {
	if !s.shouldScrubTransfer(vmKey) {
		return payload, false
	}
	sum := sha256.Sum256(payload.Data)
	rawHash := hex.EncodeToString(sum[:])

	s.mu.RLock()
	if st := s.envGuard.stateFor(vmKey, false); st != nil && st.lastScrubKind == payload.Kind && st.lastScrubHash == rawHash {
		cached := st.lastScrubPayload
		cached.Data = append([]byte(nil), cached.Data...)
		changed := st.lastScrubChanged
		s.mu.RUnlock()
		return cached, changed
	}
	s.mu.RUnlock()

	var result ClipPayload
	var changed bool
	switch payload.Kind {
	case ClipPNG:
		cleaned, c, err := mediascrub.ScrubPNG(payload.Data)
		if err == nil && c {
			payload.Data = cleaned
			changed = true
		}
		result = payload
	case ClipText:
		cleaned, c := mediascrub.ScrubText(string(payload.Data))
		if c {
			payload.Data = []byte(cleaned)
			changed = true
		}
		result = payload
	default:
		return payload, false
	}

	s.mu.Lock()
	if st := s.envGuard.stateFor(vmKey, true); st != nil {
		st.lastScrubKind = payload.Kind
		st.lastScrubHash = rawHash
		st.lastScrubChanged = changed
		cp := result
		cp.Data = append([]byte(nil), cp.Data...)
		st.lastScrubPayload = cp
	}
	s.mu.Unlock()
	return result, changed
}

// ClearQuarantineWaiter removes an expired jobWaiter channel to prevent leaks on timeout.
func (s *Server) ClearQuarantineWaiter(vmKey, jobID string) {
	jobID = strings.TrimSpace(jobID)
	if jobID == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if st := s.envGuard.stateFor(vmKey, false); st != nil && st.jobWaiters != nil {
		delete(st.jobWaiters, jobID)
	}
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
