//go:build !windows

package managedproxy

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"

	"github.com/Nwflower/reims-go/internal/atomicfile"
)

type processJob struct{}

type unixCoreRecord struct {
	PID      uint32 `json:"pid"`
	CtrlAddr string `json:"ctrl_addr,omitempty"`
}

func coreRecordPath(dataRoot string) string {
	return filepath.Join(Dir(dataRoot), "managed-process.json")
}

func hideWindow(*exec.Cmd) {}

func attachProcessJob(int) (processJob, error) { return processJob{}, nil }

func (processJob) Close() {}

func recordStartedProcess(dataRoot string, pid int, ctrlAddr string) error {
	if pid <= 0 {
		return nil
	}
	return atomicfile.WriteJSON(coreRecordPath(dataRoot), unixCoreRecord{
		PID:      uint32(pid),
		CtrlAddr: ctrlAddr,
	}, 0o600)
}

func stopStaleRecordedCore(dataRoot string) error {
	path := coreRecordPath(dataRoot)
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var rec unixCoreRecord
	if err := unmarshalCoreRecord(raw, &rec); err == nil && rec.PID > 0 {
		if proc, err := os.FindProcess(int(rec.PID)); err == nil {
			_ = proc.Signal(syscall.SIGTERM)
		}
	}
	_ = os.Remove(path)
	return nil
}
