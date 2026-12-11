//go:build windows

package managedproxy

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"github.com/Nwflower/reims-go/internal/atomicfile"
	"golang.org/x/sys/windows"
)

type processJob struct {
	handle windows.Handle
}

type windowsCoreRecord struct {
	PID        uint32 `json:"pid"`
	Executable string `json:"executable"`
	Created    int64  `json:"created"`
	CtrlAddr   string `json:"ctrl_addr,omitempty"`
}

func coreRecordPath(dataRoot string) string {
	return filepath.Join(Dir(dataRoot), "managed-process.json")
}

func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | windows.CREATE_NO_WINDOW,
	}
}

func attachProcessJob(pid int) (processJob, error) {
	if pid <= 0 {
		return processJob{}, nil
	}
	proc, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		return processJob{}, err
	}
	defer windows.CloseHandle(proc)

	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return processJob{}, err
	}
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(
		job,
		windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)),
		uint32(unsafe.Sizeof(info)),
	); err != nil {
		_ = windows.CloseHandle(job)
		return processJob{}, err
	}
	if err := windows.AssignProcessToJobObject(job, proc); err != nil {
		_ = windows.CloseHandle(job)
		return processJob{}, err
	}
	return processJob{handle: job}, nil
}

func (j processJob) Close() {
	if j.handle != 0 {
		_ = windows.CloseHandle(j.handle)
	}
}

func identifyProcess(handle windows.Handle) (string, int64, error) {
	buf := make([]uint16, 32768)
	size := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(handle, 0, &buf[0], &size); err != nil {
		return "", 0, err
	}
	var created, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(handle, &created, &exited, &kernel, &user); err != nil {
		return "", 0, err
	}
	return windows.UTF16ToString(buf[:size]), created.Nanoseconds(), nil
}

func recordStartedProcess(dataRoot string, pid int, ctrlAddr string) error {
	if pid <= 0 {
		return nil
	}
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return err
	}
	defer windows.CloseHandle(handle)
	image, created, err := identifyProcess(handle)
	if err != nil {
		return err
	}
	return atomicfile.WriteJSON(coreRecordPath(dataRoot), windowsCoreRecord{
		PID:        uint32(pid),
		Executable: image,
		Created:    created,
		CtrlAddr:   ctrlAddr,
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
	var rec windowsCoreRecord
	if err := unmarshalCoreRecord(raw, &rec); err != nil || rec.PID == 0 || rec.Created == 0 {
		_ = os.Remove(path)
		return nil
	}
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, rec.PID)
	if errors.Is(err, windows.ERROR_INVALID_PARAMETER) || errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		_ = os.Remove(path)
		return nil
	}
	if err != nil {
		return err
	}
	defer windows.CloseHandle(handle)
	if exited, err := windows.WaitForSingleObject(handle, 0); err == nil && exited == windows.WAIT_OBJECT_0 {
		_ = os.Remove(path)
		return nil
	}
	image, created, err := identifyProcess(handle)
	if err == nil && created == rec.Created && strings.EqualFold(filepath.Clean(image), filepath.Clean(rec.Executable)) {
		var code uint32
		if windows.GetExitCodeProcess(handle, &code) == nil && code == 259 {
			if err := windows.TerminateProcess(handle, 0); err == nil {
				_, _ = windows.WaitForSingleObject(handle, uint32((5 * time.Second).Milliseconds()))
			}
		}
	}
	_ = os.Remove(path)
	return nil
}
