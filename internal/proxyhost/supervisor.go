package proxyhost

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

const maxRecentCoreLogs = 40

// CmdFactory constructs the exec.Cmd used to run an external proxy core binary.
type CmdFactory func(ctx context.Context, exe string, args []string, workDir string) *exec.Cmd

// CoreSupervisor manages the lifecycle of one external proxy core subprocess (`mihomo` or `sing-box`).
type CoreSupervisor struct {
	mu         sync.Mutex
	cmdFactory CmdFactory
	cur        *coreProc
	lastStatus CoreStatus
}

type coreProc struct {
	cmd    *exec.Cmd
	cancel context.CancelFunc
	exited chan struct{}
	err    error
}

// NewCoreSupervisor creates an isolated external-core subprocess supervisor.
func NewCoreSupervisor() *CoreSupervisor {
	return &CoreSupervisor{
		lastStatus: CoreStatus{CoreType: CoreAuto},
	}
}

// SetCmdFactory installs an optional custom command constructor (primarily for unit tests).
func (s *CoreSupervisor) SetCmdFactory(fn CmdFactory) {
	s.mu.Lock()
	s.cmdFactory = fn
	s.mu.Unlock()
}

// StartOrReload replaces any running external proxy core with a new instance using configPath
// and waits until all expectedPorts accept loopback TCP connections (or fails on early exit/timeout).
func (s *CoreSupervisor) StartOrReload(
	ctx context.Context,
	corePath string,
	coreType CoreType,
	configPath string,
	expectedPorts []int,
) (CoreStatus, error) {
	cleanExe := strings.TrimSpace(corePath)
	if cleanExe == "" {
		return s.setErrorStatus(coreType, cleanExe, configPath, errors.New("external proxy core executable path is not configured"))
	}
	resolvedExe, err := resolveExecutablePath(cleanExe)
	if err != nil {
		return s.setErrorStatus(coreType, cleanExe, configPath, err)
	}
	resolvedType := DetectCoreType(resolvedExe, coreType)
	runtimeDir := filepath.Dir(configPath)

	s.Stop()

	s.mu.Lock()
	factory := s.cmdFactory
	s.lastStatus = CoreStatus{
		CoreType:    resolvedType,
		CorePath:    resolvedExe,
		ConfigPath:  configPath,
		ActivePorts: append([]int(nil), expectedPorts...),
	}
	s.mu.Unlock()

	args := buildCoreArgs(resolvedType, runtimeDir, configPath)
	procCtx, cancel := context.WithCancel(context.Background())
	var cmd *exec.Cmd
	if factory != nil {
		cmd = factory(procCtx, resolvedExe, args, runtimeDir)
	} else {
		cmd = exec.CommandContext(procCtx, resolvedExe, args...)
		cmd.Dir = runtimeDir
	}
	configureCoreCommand(cmd)

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return s.setErrorStatus(resolvedType, resolvedExe, configPath, err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		cancel()
		_ = stdout.Close()
		return s.setErrorStatus(resolvedType, resolvedExe, configPath, err)
	}
	if err := cmd.Start(); err != nil {
		cancel()
		_ = stdout.Close()
		_ = stderr.Close()
		return s.setErrorStatus(resolvedType, resolvedExe, configPath, fmt.Errorf("start %s: %w", resolvedType, err))
	}

	proc := &coreProc{
		cmd:    cmd,
		cancel: cancel,
		exited: make(chan struct{}),
	}
	pid := 0
	if cmd.Process != nil {
		pid = cmd.Process.Pid
	}

	var pipeWG sync.WaitGroup
	pipeWG.Add(2)
	go s.drainCorePipe(&pipeWG, stdout)
	go s.drainCorePipe(&pipeWG, stderr)

	go func() {
		pipeWG.Wait()
		waitErr := cmd.Wait()
		proc.err = waitErr
		close(proc.exited)
		s.onProcExited(proc, waitErr)
	}()

	s.mu.Lock()
	s.cur = proc
	s.lastStatus.Running = true
	s.lastStatus.PID = pid
	s.lastStatus.LastError = ""
	s.mu.Unlock()

	if err := waitCoreReady(ctx, expectedPorts, proc.exited); err != nil {
		s.Stop()
		s.mu.Lock()
		recent := append([]string(nil), s.lastStatus.RecentLogs...)
		s.mu.Unlock()
		if len(recent) > 0 {
			err = fmt.Errorf("%w (%s)", err, recent[len(recent)-1])
		}
		return s.setErrorStatus(resolvedType, resolvedExe, configPath, err)
	}
	return s.Status(), nil
}

// Stop terminates any running external proxy core process and waits briefly for cleanup.
func (s *CoreSupervisor) Stop() {
	s.mu.Lock()
	proc := s.cur
	s.cur = nil
	s.lastStatus.Running = false
	s.lastStatus.PID = 0
	s.lastStatus.ActivePorts = nil
	s.mu.Unlock()

	if proc == nil {
		return
	}
	proc.cancel()
	if proc.cmd != nil && proc.cmd.Process != nil {
		_ = proc.cmd.Process.Kill()
	}
	select {
	case <-proc.exited:
	case <-time.After(2 * time.Second):
	}
}

// Status returns a snapshot of the external core runtime state.
func (s *CoreSupervisor) Status() CoreStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.lastStatus
	if s.cur != nil {
		select {
		case <-s.cur.exited:
			out.Running = false
			out.PID = 0
		default:
			out.Running = true
		}
	} else {
		out.Running = false
		out.PID = 0
	}
	out.ActivePorts = append([]int(nil), s.lastStatus.ActivePorts...)
	out.RecentLogs = append([]string(nil), s.lastStatus.RecentLogs...)
	return out
}

func (s *CoreSupervisor) onProcExited(proc *coreProc, exitErr error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cur != proc {
		return
	}
	s.cur = nil
	s.lastStatus.Running = false
	s.lastStatus.PID = 0
	if exitErr != nil {
		s.lastStatus.LastError = redactLogLine(fmt.Sprintf("proxy core exited unexpectedly: %v", exitErr))
	} else {
		s.lastStatus.LastError = "proxy core exited"
	}
}

func (s *CoreSupervisor) setErrorStatus(coreType CoreType, corePath, configPath string, err error) (CoreStatus, error) {
	s.mu.Lock()
	s.lastStatus.Running = false
	s.lastStatus.PID = 0
	s.lastStatus.CoreType = coreType
	if corePath != "" {
		s.lastStatus.CorePath = corePath
	}
	if configPath != "" {
		s.lastStatus.ConfigPath = configPath
	}
	s.lastStatus.LastError = redactLogLine(err.Error())
	out := s.lastStatus
	out.RecentLogs = append([]string(nil), s.lastStatus.RecentLogs...)
	s.mu.Unlock()
	return out, err
}

func (s *CoreSupervisor) drainCorePipe(wg *sync.WaitGroup, r io.ReadCloser) {
	defer wg.Done()
	defer r.Close()
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 8*1024), 64*1024)
	for sc.Scan() {
		line := redactLogLine(strings.TrimSpace(sc.Text()))
		if line == "" {
			continue
		}
		s.mu.Lock()
		logs := append(s.lastStatus.RecentLogs, line)
		if len(logs) > maxRecentCoreLogs {
			logs = append([]string(nil), logs[len(logs)-maxRecentCoreLogs:]...)
		}
		s.lastStatus.RecentLogs = logs
		s.mu.Unlock()
	}
}

func buildCoreArgs(coreType CoreType, runtimeDir, configPath string) []string {
	if coreType == CoreSingBox {
		return []string{"run", "-c", configPath}
	}
	return []string{"-d", runtimeDir, "-f", configPath}
}

func resolveExecutablePath(raw string) (string, error) {
	if strings.ContainsAny(raw, "/\\") {
		abs, err := filepath.Abs(raw)
		if err != nil {
			return "", err
		}
		st, err := os.Stat(abs)
		if err != nil {
			return "", fmt.Errorf("external core not found at %q: %w", raw, err)
		}
		if st.IsDir() {
			return "", fmt.Errorf("external core path %q is a directory", raw)
		}
		return abs, nil
	}
	resolved, err := exec.LookPath(raw)
	if err != nil {
		return "", fmt.Errorf("external core %q not found on PATH: %w", raw, err)
	}
	return resolved, nil
}

func waitCoreReady(ctx context.Context, ports []int, exited <-chan struct{}) error {
	if len(ports) == 0 {
		select {
		case <-exited:
			return errors.New("external proxy core exited immediately")
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
			return nil
		}
	}
	deadline := time.Now().Add(4 * time.Second)
	for {
		select {
		case <-exited:
			return errors.New("external proxy core exited before opening loopback listeners")
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		if allPortsAccepting(ports) {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("timed out waiting for proxy core loopback ports %v", ports)
		}
		time.Sleep(40 * time.Millisecond)
	}
}

func allPortsAccepting(ports []int) bool {
	for _, port := range ports {
		conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 150*time.Millisecond)
		if err != nil {
			return false
		}
		_ = conn.Close()
	}
	return true
}

var (
	reSecretKV   = regexp.MustCompile(`(?i)\b(password|passwd|uuid|secret|token|public-key|short-id|obfs-password)\b\s*[:=]\s*("[^"]*"|'[^']*'|[^\s,;]+)`)
	reBearerAuth = regexp.MustCompile(`(?i)\bBearer\s+[A-Za-z0-9._-]+`)
)

func redactLogLine(line string) string {
	s := reSecretKV.ReplaceAllString(line, "$1=[REDACTED]")
	s = reBearerAuth.ReplaceAllString(s, "Bearer [REDACTED]")
	return s
}
