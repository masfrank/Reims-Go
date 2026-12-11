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

const (
	maxRecentCoreLogs      = 40
	maxCoreLogLineBytes    = 4096
	maxAutoRestarts        = 3
	defaultHealthyResetWin = 30 * time.Second
)

// CmdFactory constructs the exec.Cmd used to run an external proxy core binary.
type CmdFactory func(ctx context.Context, exe string, args []string, workDir string) *exec.Cmd

type coreLaunchSpec struct {
	corePath      string
	coreType      CoreType
	configPath    string
	expectedPorts []int
	valid         bool
}

// CoreSupervisor manages the lifecycle of one external proxy core subprocess (`mihomo` or `sing-box`).
type CoreSupervisor struct {
	mu                 sync.Mutex
	cmdFactory         CmdFactory
	cur                *coreProc
	lastStatus         CoreStatus
	stopGen            uint64
	restartCancel      context.CancelFunc
	restarting         bool
	restartAttempts    int
	lastStartedAt      time.Time
	launchSpec         coreLaunchSpec
	restartDelayFn     func(attempt int) time.Duration
	healthyResetWindow time.Duration
}

type coreProc struct {
	cmd          *exec.Cmd
	cancel       context.CancelFunc
	exited       chan struct{}
	err          error
	closeJob     func()
	closeJobOnce sync.Once
}

func (p *coreProc) cleanupJob() {
	if p == nil || p.closeJob == nil {
		return
	}
	p.closeJobOnce.Do(func() {
		p.closeJob()
	})
}

// NewCoreSupervisor creates an isolated external-core subprocess supervisor.
func NewCoreSupervisor() *CoreSupervisor {
	return &CoreSupervisor{
		lastStatus:         CoreStatus{CoreType: CoreAuto},
		healthyResetWindow: defaultHealthyResetWin,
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

	s.Stop()

	spec := coreLaunchSpec{
		corePath:      resolvedExe,
		coreType:      resolvedType,
		configPath:    configPath,
		expectedPorts: append([]int(nil), expectedPorts...),
		valid:         true,
	}

	s.mu.Lock()
	gen := s.stopGen
	s.lastStatus = CoreStatus{
		CoreType:    resolvedType,
		CorePath:    resolvedExe,
		ConfigPath:  configPath,
		ActivePorts: append([]int(nil), expectedPorts...),
	}
	s.mu.Unlock()

	return s.launchCore(ctx, spec, gen, false)
}

func (s *CoreSupervisor) launchCore(
	ctx context.Context,
	spec coreLaunchSpec,
	gen uint64,
	isRestart bool,
) (CoreStatus, error) {
	runtimeDir := filepath.Dir(spec.configPath)

	s.mu.Lock()
	if s.stopGen != gen {
		s.mu.Unlock()
		return s.setErrorStatus(spec.coreType, spec.corePath, spec.configPath, errors.New("proxy core launch cancelled by stop"))
	}
	factory := s.cmdFactory
	s.lastStatus.CoreType = spec.coreType
	s.lastStatus.CorePath = spec.corePath
	s.lastStatus.ConfigPath = spec.configPath
	s.lastStatus.ActivePorts = append([]int(nil), spec.expectedPorts...)
	s.mu.Unlock()

	args := buildCoreArgs(spec.coreType, runtimeDir, spec.configPath)
	procCtx, cancel := context.WithCancel(context.Background())
	var cmd *exec.Cmd
	if factory != nil {
		cmd = factory(procCtx, spec.corePath, args, runtimeDir)
	} else {
		cmd = exec.CommandContext(procCtx, spec.corePath, args...)
		cmd.Dir = runtimeDir
	}
	configureCoreCommand(cmd)

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return s.setErrorStatus(spec.coreType, spec.corePath, spec.configPath, err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		cancel()
		_ = stdout.Close()
		return s.setErrorStatus(spec.coreType, spec.corePath, spec.configPath, err)
	}
	if err := cmd.Start(); err != nil {
		cancel()
		_ = stdout.Close()
		_ = stderr.Close()
		return s.setErrorStatus(spec.coreType, spec.corePath, spec.configPath, fmt.Errorf("start %s: %w", spec.coreType, err))
	}

	proc := &coreProc{
		cmd:      cmd,
		cancel:   cancel,
		exited:   make(chan struct{}),
		closeJob: attachCoreJob(cmd),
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
		proc.cleanupJob()
		close(proc.exited)
		s.onProcExited(proc, waitErr)
	}()

	s.mu.Lock()
	if s.stopGen != gen || ctx.Err() != nil {
		s.mu.Unlock()
		terminateCoreProc(proc)
		err := ctx.Err()
		if err == nil {
			err = errors.New("proxy core launch cancelled by stop")
		}
		return s.setErrorStatus(spec.coreType, spec.corePath, spec.configPath, err)
	}
	s.cur = proc
	s.lastStatus.Running = true
	s.lastStatus.PID = pid
	s.lastStatus.LastError = ""
	s.mu.Unlock()

	if err := waitCoreReady(ctx, spec.expectedPorts, proc.exited); err != nil {
		// Detach cur before killing so onProcExited never schedules a duplicate auto-restart.
		s.mu.Lock()
		if s.cur == proc {
			s.cur = nil
			s.lastStatus.Running = false
			s.lastStatus.PID = 0
		}
		recent := append([]string(nil), s.lastStatus.RecentLogs...)
		s.mu.Unlock()

		terminateCoreProc(proc)
		if len(recent) > 0 {
			err = fmt.Errorf("%w (%s)", err, recent[len(recent)-1])
		}
		return s.setErrorStatus(spec.coreType, spec.corePath, spec.configPath, err)
	}

	s.mu.Lock()
	if s.stopGen != gen || ctx.Err() != nil {
		if s.cur == proc {
			s.cur = nil
			s.lastStatus.Running = false
			s.lastStatus.PID = 0
		}
		s.mu.Unlock()
		terminateCoreProc(proc)
		err := ctx.Err()
		if err == nil {
			err = errors.New("proxy core launch cancelled by stop")
		}
		return s.setErrorStatus(spec.coreType, spec.corePath, spec.configPath, err)
	}
	if s.cur == proc {
		s.launchSpec = spec
		s.lastStartedAt = time.Now()
		s.lastStatus.LastError = ""
		if !isRestart {
			s.restartAttempts = 0
		}
		s.restarting = false
	}
	s.mu.Unlock()

	return s.Status(), nil
}

func terminateCoreProc(proc *coreProc) {
	if proc == nil {
		return
	}
	proc.cancel()
	if proc.cmd != nil && proc.cmd.Process != nil {
		_ = proc.cmd.Process.Kill()
	}
	proc.cleanupJob()
	select {
	case <-proc.exited:
	case <-time.After(2 * time.Second):
	}
}

// Stop terminates any running external proxy core process and cancels pending auto-restarts.
func (s *CoreSupervisor) Stop() {
	s.mu.Lock()
	s.stopGen++
	if s.restartCancel != nil {
		s.restartCancel()
		s.restartCancel = nil
	}
	s.restarting = false
	s.launchSpec.valid = false
	s.restartAttempts = 0
	proc := s.cur
	s.cur = nil
	s.lastStatus.Running = false
	s.lastStatus.PID = 0
	s.lastStatus.ActivePorts = nil
	s.mu.Unlock()

	terminateCoreProc(proc)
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
	if !s.launchSpec.valid || s.restarting {
		return
	}
	win := s.healthyResetWindow
	if win <= 0 {
		win = defaultHealthyResetWin
	}
	if !s.lastStartedAt.IsZero() && time.Since(s.lastStartedAt) >= win {
		s.restartAttempts = 0
	}
	if s.restartAttempts >= maxAutoRestarts {
		s.launchSpec.valid = false
		s.lastStatus.LastError += " (auto-restart limit reached)"
		return
	}
	s.restarting = true
	rCtx, rCancel := context.WithCancel(context.Background())
	s.restartCancel = rCancel
	gen := s.stopGen
	spec := s.launchSpec
	go s.runAutoRestart(rCtx, gen, spec)
}

func (s *CoreSupervisor) runAutoRestart(rCtx context.Context, gen uint64, spec coreLaunchSpec) {
	for {
		s.mu.Lock()
		if rCtx.Err() != nil || s.stopGen != gen || !s.launchSpec.valid || s.cur != nil {
			if s.stopGen == gen {
				s.restarting = false
				s.restartCancel = nil
			}
			s.mu.Unlock()
			return
		}
		if s.restartAttempts >= maxAutoRestarts {
			s.launchSpec.valid = false
			if s.lastStatus.LastError != "" && !strings.Contains(s.lastStatus.LastError, "auto-restart limit reached") {
				s.lastStatus.LastError += " (auto-restart limit reached)"
			}
			s.restarting = false
			s.restartCancel = nil
			s.mu.Unlock()
			return
		}
		s.restartAttempts++
		attempt := s.restartAttempts
		delayFn := s.restartDelayFn
		s.mu.Unlock()

		delay := time.Second << (attempt - 1)
		if delayFn != nil {
			delay = delayFn(attempt)
		}
		if delay > 0 {
			timer := time.NewTimer(delay)
			select {
			case <-rCtx.Done():
				timer.Stop()
				s.mu.Lock()
				if s.stopGen == gen {
					s.restarting = false
					s.restartCancel = nil
				}
				s.mu.Unlock()
				return
			case <-timer.C:
			}
		}

		_, err := s.launchCore(rCtx, spec, gen, true)
		if err == nil {
			s.mu.Lock()
			if s.stopGen != gen || !s.restarting {
				if s.stopGen == gen {
					s.restartCancel = nil
				}
				s.mu.Unlock()
				return
			}
			// launchCore leaves s.restarting=true only if proc exited right after readiness; loop to retry.
			s.mu.Unlock()
			continue
		}
		if rCtx.Err() != nil {
			s.mu.Lock()
			if s.stopGen == gen {
				s.restarting = false
				s.restartCancel = nil
			}
			s.mu.Unlock()
			return
		}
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

func (s *CoreSupervisor) appendRecentLog(raw string) {
	line := redactLogLine(strings.TrimSpace(raw))
	if line == "" {
		return
	}
	s.mu.Lock()
	logs := append(s.lastStatus.RecentLogs, line)
	if len(logs) > maxRecentCoreLogs {
		logs = append([]string(nil), logs[len(logs)-maxRecentCoreLogs:]...)
	}
	s.lastStatus.RecentLogs = logs
	s.mu.Unlock()
}

func (s *CoreSupervisor) drainCorePipe(wg *sync.WaitGroup, r io.ReadCloser) {
	defer wg.Done()
	defer r.Close()
	br := bufio.NewReaderSize(r, 8*1024)
	var lineBuf []byte
	truncated := false
	for {
		frag, isPrefix, err := br.ReadLine()
		if len(frag) > 0 && !truncated {
			rem := maxCoreLogLineBytes - len(lineBuf)
			if len(frag) > rem {
				lineBuf = append(lineBuf, frag[:rem]...)
				truncated = true
			} else {
				lineBuf = append(lineBuf, frag...)
			}
		}
		if !isPrefix && (len(lineBuf) > 0 || err == nil) {
			if truncated {
				lineBuf = append(lineBuf, "...[truncated]"...)
			}
			s.appendRecentLog(string(lineBuf))
			lineBuf = lineBuf[:0]
			truncated = false
		}
		if err != nil {
			if len(lineBuf) > 0 {
				if truncated {
					lineBuf = append(lineBuf, "...[truncated]"...)
				}
				s.appendRecentLog(string(lineBuf))
			}
			return
		}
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
