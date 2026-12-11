package managedproxy

import (
	"bufio"
	"context"
	"encoding/json"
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

	"github.com/Nwflower/reims-go/internal/atomicfile"
)

const (
	coreReadyTimeout    = 15 * time.Second
	maxCoreLogLineBytes = 4096
	maxCoreLogRing      = 80
)

var secretPattern = regexp.MustCompile(`(?i)(Bearer\s+|token=|password=|secret=)[^\s"']+`)

type coreError struct {
	stage  string
	err    error
	status int
}

func (e *coreError) Error() string {
	msg := "内置代理核心操作失败（" + e.stage + "）"
	if e.err == nil {
		return msg
	}
	return msg + ": " + e.err.Error()
}

func (e *coreError) Unwrap() error { return e.err }

func unmarshalCoreRecord(raw []byte, dst any) error {
	if len(raw) > 8192 {
		return errors.New("process record too large")
	}
	return json.Unmarshal(raw, dst)
}

func coreEnvironment(dir string) []string {
	env := []string{"HOME=" + dir, "USERPROFILE=" + dir}
	for _, key := range []string{"SystemRoot", "WINDIR", "TEMP", "TMP", "PATH"} {
		if value := os.Getenv(key); value != "" {
			env = append(env, key+"="+value)
		}
	}
	return env
}

// ReserveMixedPort reserves a free loopback port for both TCP and UDP listeners.
func ReserveMixedPort(preferred int) (int, func(), error) {
	if preferred >= 1024 && preferred <= 65535 {
		tcp, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", preferred))
		if err == nil {
			if port, rel, err := reserveMixedUDP(tcp); err == nil {
				return port, rel, nil
			}
			_ = tcp.Close()
		}
	}
	for range 16 {
		tcp, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			return 0, nil, err
		}
		if port, rel, err := reserveMixedUDP(tcp); err == nil {
			return port, rel, nil
		}
		_ = tcp.Close()
	}
	return 0, nil, errors.New("无法分配可用本地代理端口")
}

func reserveMixedUDP(tcp net.Listener) (int, func(), error) {
	addr := tcp.Addr().(*net.TCPAddr)
	udp, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: addr.Port})
	if err != nil {
		return 0, nil, err
	}
	var once sync.Once
	return addr.Port, func() {
		once.Do(func() {
			_ = udp.Close()
			_ = tcp.Close()
		})
	}, nil
}

func reserveControllerAddr() (string, func(), error) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	return l.Addr().String(), func() { _ = l.Close() }, nil
}

// Validate checks Store's generated configuration against `mihomo -t` before commit.
func Validate(ctx context.Context, dataRoot string, s Store) error {
	b, err := s.Runtime("", "", "")
	if err != nil {
		return err
	}
	return validateConfigBytes(ctx, dataRoot, b)
}

func validateConfigBytes(ctx context.Context, dataRoot string, b []byte) error {
	core, err := CorePath(dataRoot)
	if err != nil {
		return err
	}
	dir := Dir(dataRoot)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "validate-*.yaml")
	if err != nil {
		return err
	}
	tempPath := f.Name()
	defer os.Remove(tempPath)
	if _, err := f.Write(b); err != nil {
		_ = f.Close()
		return err
	}
	_ = f.Close()
	runCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(runCtx, core, "-t", "-d", dir, "-f", tempPath)
	cmd.Env = coreEnvironment(dir)
	hideWindow(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		summary := sanitizeCoreLogLine(strings.TrimSpace(string(out)))
		if len(summary) > 220 {
			summary = summary[len(summary)-220:]
		}
		if summary != "" {
			return fmt.Errorf("内置 Mihomo 核心配置校验失败 (%s)；请核对节点参数", summary)
		}
		return errors.New("内置 Mihomo 核心未通过配置校验，请核对节点协议与参数")
	}
	return nil
}

// Manager supervises the single built-in Mihomo process and authenticated HTTP API.
type Manager struct {
	dataRoot string

	mu         sync.Mutex
	cmd        *exec.Cmd
	job        processJob
	waitDone   chan struct{}
	ctrlAddr   string
	ctrlSecret string
	bindIface  string
	revision   string
	running    bool
	lastError  string
	logs       []string
	onExit     func(error)
}

// NewManager constructs a lifecycle manager bound to dataRoot.
func NewManager(dataRoot string) *Manager {
	return &Manager{dataRoot: dataRoot}
}

// SetOnUnexpectedExit registers a callback invoked when Mihomo exits unexpectedly.
func (m *Manager) SetOnUnexpectedExit(fn func(error)) {
	m.mu.Lock()
	m.onExit = fn
	m.mu.Unlock()
}

// Start validates, renders, and launches Mihomo for s, reserving a free mixed
// port automatically when s.AutoPort is enabled.
func (m *Manager) Start(ctx context.Context, s *Store) error {
	if s.Selected != "" || len(s.VMRoutes) == 0 {
		if _, err := s.Route(); err != nil {
			return err
		}
	}
	core, err := CorePath(m.dataRoot)
	if err != nil {
		return err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	_ = m.stopLocked()
	_ = stopStaleRecordedCore(m.dataRoot)

	var releaseMixed func()
	if s.AutoPort {
		port, rel, err := ReserveMixedPort(s.Port)
		if err != nil {
			return fmt.Errorf("无法为内置代理分配独立端口：%w", err)
		}
		s.Port = port
		releaseMixed = rel
	} else {
		port, rel, err := ReserveMixedPort(s.Port)
		if err != nil || port != s.Port {
			if rel != nil {
				rel()
			}
			return errors.New("配置的本地代理端口已被占用，请更换端口或开启自动端口")
		}
		releaseMixed = rel
	}
	defer func() {
		if releaseMixed != nil {
			releaseMixed()
		}
	}()

	ctrlAddr, releaseCtrl, err := reserveControllerAddr()
	if err != nil {
		return err
	}
	defer func() {
		if releaseCtrl != nil {
			releaseCtrl()
		}
	}()
	ctrlSecret := Token()

	bindIface := ""
	if s.BindPhysicalInterface {
		bindIface = PhysicalInterface(ctx)
	}
	yamlBytes, err := s.Runtime(ctrlAddr, ctrlSecret, bindIface)
	if err != nil {
		return err
	}
	if err := validateConfigBytes(ctx, m.dataRoot, yamlBytes); err != nil {
		return err
	}
	configPath := filepath.Join(Dir(m.dataRoot), "config.yaml")
	if err := atomicfile.Write(configPath, yamlBytes, 0o600); err != nil {
		return err
	}

	releaseMixed()
	releaseMixed = nil
	releaseCtrl()
	releaseCtrl = nil

	cmd := exec.Command(core, "-d", Dir(m.dataRoot), "-f", configPath)
	cmd.Env = coreEnvironment(Dir(m.dataRoot))
	hideWindow(cmd)
	pr, pw := io.Pipe()
	cmd.Stdout, cmd.Stderr = pw, pw
	if err := cmd.Start(); err != nil {
		_ = pw.Close()
		_ = pr.Close()
		m.lastError = err.Error()
		return err
	}

	job, jobErr := attachProcessJob(cmd.Process.Pid)
	if jobErr != nil {
		m.appendLogLocked("warn: attach job object failed: " + jobErr.Error())
	}
	if err := recordStartedProcess(m.dataRoot, cmd.Process.Pid, ctrlAddr); err != nil {
		m.appendLogLocked("warn: write process record failed: " + err.Error())
	}

	waitDone := make(chan struct{})
	m.cmd = cmd
	m.job = job
	m.waitDone = waitDone
	m.ctrlAddr = ctrlAddr
	m.ctrlSecret = ctrlSecret
	m.bindIface = bindIface
	m.revision = s.Revision
	m.running = true
	m.lastError = ""
	m.appendLogLocked(fmt.Sprintf("starting mihomo on 127.0.0.1:%d (ctrl=%s, iface=%s)", s.Port, ctrlAddr, valueOrDefault(bindIface, "auto")))

	go m.consumeLogs(pr)
	go m.waitProcess(cmd, pw, waitDone)

	m.mu.Unlock()
	err = m.waitReady(ctx, ctrlAddr, ctrlSecret, *s)
	m.mu.Lock()
	if err != nil {
		m.lastError = err.Error()
		_ = m.stopLocked()
		return err
	}
	return nil
}

func valueOrDefault(v, fallback string) string {
	if strings.TrimSpace(v) == "" {
		return fallback
	}
	return v
}

func (m *Manager) waitProcess(cmd *exec.Cmd, pw *io.PipeWriter, done chan struct{}) {
	err := cmd.Wait()
	_ = pw.Close()
	close(done)

	m.mu.Lock()
	wasCurrent := m.cmd == cmd
	expectedStop := !m.running
	cb := m.onExit
	if wasCurrent {
		m.running = false
		m.cmd = nil
		m.job.Close()
		m.job = processJob{}
		_ = os.Remove(coreRecordPath(m.dataRoot))
		if err != nil && !expectedStop {
			m.lastError = "Mihomo 核心异常退出: " + err.Error()
			m.appendLogLocked(m.lastError)
		}
	}
	m.mu.Unlock()

	if wasCurrent && !expectedStop && cb != nil {
		cb(err)
	}
}

func (m *Manager) consumeLogs(r io.ReadCloser) {
	defer r.Close()
	reader := bufio.NewReader(r)
	for {
		line, isPrefix, err := reader.ReadLine()
		if len(line) > 0 {
			if len(line) > maxCoreLogLineBytes {
				line = line[:maxCoreLogLineBytes]
			}
			m.mu.Lock()
			m.appendLogLocked(sanitizeCoreLogLine(string(line)))
			m.mu.Unlock()
		}
		for isPrefix && err == nil {
			_, isPrefix, err = reader.ReadLine()
		}
		if err != nil {
			return
		}
	}
}

func sanitizeCoreLogLine(line string) string {
	cleaned := secretPattern.ReplaceAllString(line, "$1[REDACTED]")
	return strings.TrimSpace(cleaned)
}

func (m *Manager) appendLogLocked(line string) {
	if line == "" {
		return
	}
	m.logs = append(m.logs, line)
	if len(m.logs) > maxCoreLogRing {
		m.logs = append([]string(nil), m.logs[len(m.logs)-maxCoreLogRing:]...)
	}
}

// Stop terminates the managed Mihomo core cleanly.
func (m *Manager) Stop() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.stopLocked(); err != nil {
		return err
	}
	return stopStaleRecordedCore(m.dataRoot)
}

func (m *Manager) stopLocked() error {
	cmd := m.cmd
	done := m.waitDone
	job := m.job
	m.running = false
	m.cmd = nil
	m.waitDone = nil
	m.job = processJob{}
	m.ctrlAddr = ""
	m.ctrlSecret = ""

	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
	job.Close()
	if done != nil {
		m.mu.Unlock()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
		}
		m.mu.Lock()
	}
	_ = os.Remove(coreRecordPath(m.dataRoot))
	return nil
}

// IsRunning reports whether a managed Mihomo child process is currently alive.
func (m *Manager) IsRunning() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.running
}

// Logs returns up to 80 sanitized recent log lines.
func (m *Manager) Logs() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.logs...)
}

// BoundInterface returns the physical interface name bound at the last start.
func (m *Manager) BoundInterface() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.bindIface
}

// LastError returns the most recent core startup or runtime error.
func (m *Manager) LastError() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.lastError
}

func (m *Manager) controller() (addr, secret string, ok bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.running || m.ctrlAddr == "" {
		return "", "", false
	}
	return m.ctrlAddr, m.ctrlSecret, true
}

func (m *Manager) controllerWithRevision() (string, string, string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.running || m.ctrlAddr == "" || m.ctrlSecret == "" {
		return "", "", "", false
	}
	return m.ctrlAddr, m.ctrlSecret, m.revision, true
}

// Running verifies live controller readiness against Store's port and route.
func (m *Manager) Running(ctx context.Context, s Store) (bool, string) {
	addr, secret, rev, ok := m.controllerWithRevision()
	if !ok {
		return false, "stopped"
	}
	if s.Revision != "" && rev != s.Revision {
		return false, "revision.stale"
	}
	if err := checkControllerReady(ctx, addr, secret, s); err != nil {
		var ce *coreError
		if errors.As(err, &ce) && ce.stage != "" {
			return false, ce.stage
		}
		return false, "unready"
	}
	return true, ""
}

func (m *Manager) waitReady(ctx context.Context, addr, secret string, s Store) error {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.NewTimer(coreReadyTimeout)
	defer deadline.Stop()
	var lastErr error
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline.C:
			if lastErr != nil {
				return fmt.Errorf("内置代理核心启动超时: %w", lastErr)
			}
			return errors.New("内置代理核心启动超时，请查看诊断日志")
		case <-ticker.C:
			if !m.IsRunning() {
				return errors.New("内置代理核心启动后立即退出，请检查节点配置或诊断日志")
			}
			if err := checkControllerReady(ctx, addr, secret, s); err == nil {
				return nil
			} else {
				lastErr = err
			}
		}
	}
}
