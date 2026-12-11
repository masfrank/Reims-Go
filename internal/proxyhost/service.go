package proxyhost

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Nwflower/reims-go/internal/atomicfile"
)

// Service orchestrates subscription storage, per-VM port assignment, config
// generation, and external proxy core supervision for the proxy-host sidecar.
type Service struct {
	mu     sync.Mutex
	store  *Store
	sup    *CoreSupervisor
	cached bool
	state  HostState
}

// NewService constructs a Service storing state and generated runtime configs under dataDir.
func NewService(dataDir string) *Service {
	return &Service{
		store: NewStore(dataDir),
		sup:   NewCoreSupervisor(),
	}
}

// SetCmdFactory configures an optional command launcher override (primarily for tests).
func (s *Service) SetCmdFactory(fn CmdFactory) {
	s.sup.SetCmdFactory(fn)
}

// Close shuts down the managed external proxy core process cleanly.
func (s *Service) Close() {
	if s == nil {
		return
	}
	s.sup.Stop()
}

// HandleCommand executes one declarative plugin command from command/invoke.
func (s *Service) HandleCommand(ctx context.Context, command string, args map[string]any) (any, error) {
	if args == nil {
		args = map[string]any{}
	}
	switch strings.TrimSpace(command) {
	case "status":
		return s.cmdStatus()
	case "configure":
		return s.cmdConfigure(ctx, args)
	case "import_subscription":
		return s.cmdImportSubscription(ctx, args)
	case "refresh_subscription":
		return s.cmdRefreshSubscription(ctx, args)
	case "remove_subscription":
		return s.cmdRemoveSubscription(ctx, args)
	case "list_nodes":
		return s.cmdListNodes(args)
	case "assign_vm":
		return s.cmdAssignVM(ctx, args)
	case "unassign_vm":
		return s.cmdUnassignVM(ctx, args)
	case "resolve_vm_proxy":
		return s.cmdResolveVMProxy(ctx, args)
	case "start_core":
		return s.cmdStartOrReloadCore(ctx)
	case "stop_core":
		return s.cmdStopCore()
	case "reload_core":
		return s.cmdStartOrReloadCore(ctx)
	case "preview_config":
		return s.cmdPreviewConfig()
	default:
		return nil, fmt.Errorf("unknown proxy-host command %q", command)
	}
}

// Diagnostics renders a redacted plain-text summary for Reims-Go diagnostics bundles.
func (s *Service) Diagnostics(vmName string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.loadStateLocked()
	if err != nil {
		return fmt.Sprintf("proxy-host state error: %v", err)
	}
	core := s.sup.Status()
	var b strings.Builder
	fmt.Fprintf(&b, "core=%s running=%v pid=%d ports=%v subscriptions=%d assignments=%d",
		DetectCoreType(st.Config.CorePath, st.Config.CoreType),
		core.Running, core.PID, core.ActivePorts,
		len(st.Subscriptions), len(st.Assignments))
	if core.LastError != "" {
		fmt.Fprintf(&b, " last_error=%q", core.LastError)
	}
	if strings.TrimSpace(vmName) != "" {
		if a, ok := st.Assignments[NormalizeVMKey(vmName)]; ok {
			fmt.Fprintf(&b, " vm=%q port=127.0.0.1:%d node=%q country=%q",
				a.VMName, a.LocalPort, a.NodeName, a.Country)
		}
	}
	return b.String()
}

func (s *Service) cmdStatus() (map[string]any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.loadStateLocked()
	if err != nil {
		return nil, err
	}
	core := s.sup.Status()
	core.CoreType = DetectCoreType(st.Config.CorePath, st.Config.CoreType)
	if core.CorePath == "" {
		core.CorePath = st.Config.CorePath
	}
	return map[string]any{
		"config":        st.Config,
		"core":          core,
		"subscriptions": summarizeSubscriptions(st.Subscriptions),
		"assignments":   SortedAssignments(st),
		"node_count":    len(NodeIndex(st.Subscriptions)),
	}, nil
}

func (s *Service) cmdConfigure(ctx context.Context, args map[string]any) (map[string]any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.loadStateLocked()
	if err != nil {
		return nil, err
	}
	cfg := st.Config
	if raw, ok := argString(args, "core_path"); ok {
		cfg.CorePath = strings.TrimSpace(raw)
	}
	if raw, ok := argString(args, "core_type"); ok {
		switch CoreType(strings.TrimSpace(raw)) {
		case CoreAuto, CoreMihomo, CoreSingBox:
			cfg.CoreType = CoreType(strings.TrimSpace(raw))
		default:
			return nil, fmt.Errorf("unsupported core_type %q (expected auto, mihomo, or sing-box)", raw)
		}
	}
	if v, ok := argInt(args, "port_start"); ok {
		if v < MinAllowedPort || v > MaxAllowedPort {
			return nil, fmt.Errorf("port_start must be between %d and %d", MinAllowedPort, MaxAllowedPort)
		}
		cfg.PortStart = v
	}
	if v, ok := argInt(args, "port_end"); ok {
		if v < MinAllowedPort || v > MaxAllowedPort {
			return nil, fmt.Errorf("port_end must be between %d and %d", MinAllowedPort, MaxAllowedPort)
		}
		cfg.PortEnd = v
	}
	if cfg.PortEnd < cfg.PortStart {
		return nil, fmt.Errorf("port_end (%d) must be >= port_start (%d)", cfg.PortEnd, cfg.PortStart)
	}
	if v, ok := argBool(args, "auto_start"); ok {
		cfg.AutoStart = v
	}
	if raw, ok := argString(args, "http_proxy"); ok {
		cfg.HTTPProxy = strings.TrimSpace(raw)
	}
	st.Config = NormalizeConfig(cfg)
	if err := s.saveStateLocked(st); err != nil {
		return nil, err
	}
	if s.sup.Status().Running && len(st.Assignments) > 0 && st.Config.CorePath != "" {
		if _, err := s.applyRuntimeLocked(ctx, st, true); err != nil {
			return nil, err
		}
	}
	return map[string]any{"config": st.Config, "core": s.sup.Status()}, nil
}

func (s *Service) cmdListNodes(args map[string]any) (map[string]any, error) {
	query, _ := argString(args, "query")
	proto, _ := argString(args, "protocol")
	subID, _ := argString(args, "subscription_id")
	excludeHighRisk, _ := argBool(args, "exclude_high_risk")
	lowQuery := strings.ToLower(strings.TrimSpace(query))
	lowProto := strings.ToLower(strings.TrimSpace(proto))

	s.mu.Lock()
	st, err := s.loadStateLocked()
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}

	var out []RedactedNode
	for _, sub := range st.Subscriptions {
		if subID != "" && sub.ID != subID {
			continue
		}
		for _, n := range sub.Nodes {
			if excludeHighRisk && n.HighRisk {
				continue
			}
			if lowProto != "" && strings.ToLower(n.Protocol) != lowProto {
				continue
			}
			if lowQuery != "" {
				hay := strings.ToLower(n.Name + " " + n.Server + " " + n.Country + " " + n.Protocol)
				if !strings.Contains(hay, lowQuery) {
					continue
				}
			}
			if n.SubscriptionID == "" {
				n.SubscriptionID = sub.ID
			}
			out = append(out, n.Redacted())
		}
	}
	return map[string]any{"nodes": out, "total": len(out)}, nil
}

func (s *Service) cmdAssignVM(ctx context.Context, args map[string]any) (map[string]any, error) {
	vmName, ok := argString(args, "vm")
	if !ok || strings.TrimSpace(vmName) == "" {
		return nil, errors.New("vm is required")
	}
	nodeID, ok := argString(args, "node_id")
	if !ok || strings.TrimSpace(nodeID) == "" {
		return nil, errors.New("node_id is required")
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.loadStateLocked()
	if err != nil {
		return nil, err
	}
	idx := NodeIndex(st.Subscriptions)
	node, exists := idx[nodeID]
	if !exists {
		return nil, fmt.Errorf("node %q not found in subscriptions", nodeID)
	}
	assign, err := AssignVM(&st, vmName, node, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	if err := s.saveStateLocked(st); err != nil {
		return nil, err
	}

	coreStatus, err := s.applyRuntimeLocked(ctx, st, st.Config.AutoStart && st.Config.CorePath != "")
	if err != nil {
		return map[string]any{
			"assignment": assign,
			"core":       coreStatus,
			"warning":    err.Error(),
		}, nil
	}
	return map[string]any{
		"assignment": assign,
		"core":       coreStatus,
	}, nil
}

func (s *Service) cmdUnassignVM(ctx context.Context, args map[string]any) (map[string]any, error) {
	vmName, ok := argString(args, "vm")
	if !ok || strings.TrimSpace(vmName) == "" {
		return nil, errors.New("vm is required")
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.loadStateLocked()
	if err != nil {
		return nil, err
	}
	removed := UnassignVM(&st, vmName)
	if removed {
		if err := s.saveStateLocked(st); err != nil {
			return nil, err
		}
	}
	if s.sup.Status().Running {
		if len(st.Assignments) == 0 {
			s.sup.Stop()
		} else if st.Config.CorePath != "" {
			if _, err := s.applyRuntimeLocked(ctx, st, true); err != nil {
				return nil, err
			}
		}
	} else if _, err := s.writeRuntimeConfigLocked(st); err != nil {
		return nil, err
	}
	return map[string]any{
		"removed":     removed,
		"vm":          strings.TrimSpace(vmName),
		"assignments": SortedAssignments(st),
		"core":        s.sup.Status(),
	}, nil
}

func (s *Service) cmdResolveVMProxy(ctx context.Context, args map[string]any) (ResolvedVMProxy, error) {
	vmName, ok := argString(args, "vm")
	if !ok || strings.TrimSpace(vmName) == "" {
		return ResolvedVMProxy{}, errors.New("vm is required")
	}
	allowAutoStart := true
	if v, has := argBool(args, "allow_auto_start"); has {
		allowAutoStart = v
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.loadStateLocked()
	if err != nil {
		return ResolvedVMProxy{}, err
	}
	assign, exists := st.Assignments[NormalizeVMKey(vmName)]
	if !exists {
		return ResolvedVMProxy{
			Assigned: false,
			VM:       strings.TrimSpace(vmName),
		}, nil
	}

	core := s.sup.Status()
	coreErr := ""
	if allowAutoStart && !core.Running && st.Config.AutoStart && st.Config.CorePath != "" {
		started, startErr := s.applyRuntimeLocked(ctx, st, true)
		core = started
		if startErr != nil {
			coreErr = startErr.Error()
		}
	} else if !core.Running {
		coreErr = core.LastError
		if coreErr == "" && st.Config.CorePath == "" {
			coreErr = "external proxy core path is not configured"
		}
	}

	return ResolvedVMProxy{
		Assigned:    true,
		VM:          assign.VMName,
		ProxyType:   "socks5",
		ProxyHost:   "127.0.0.1",
		ProxyPort:   assign.LocalPort,
		NodeID:      assign.NodeID,
		NodeName:    assign.NodeName,
		Country:     assign.Country,
		HighRisk:    assign.HighRisk,
		CoreRunning: core.Running,
		CoreError:   coreErr,
	}, nil
}

func (s *Service) cmdStartOrReloadCore(ctx context.Context) (CoreStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.loadStateLocked()
	if err != nil {
		return CoreStatus{}, err
	}
	return s.applyRuntimeLocked(ctx, st, true)
}

func (s *Service) cmdStopCore() (CoreStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sup.Stop()
	return s.sup.Status(), nil
}

func (s *Service) cmdPreviewConfig() (map[string]any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.loadStateLocked()
	if err != nil {
		return nil, err
	}
	coreType := DetectCoreType(st.Config.CorePath, st.Config.CoreType)
	filename, content, err := GenerateCoreConfig(coreType, SortedAssignments(st), NodeIndex(st.Subscriptions), true)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"core_type": coreType,
		"filename":  filename,
		"content":   string(content),
	}, nil
}

func (s *Service) applyRuntimeLocked(ctx context.Context, st HostState, startCore bool) (CoreStatus, error) {
	cfgPath, err := s.writeRuntimeConfigLocked(st)
	if err != nil {
		return s.sup.Status(), err
	}
	if !startCore {
		return s.sup.Status(), nil
	}
	assignments := SortedAssignments(st)
	if len(assignments) == 0 {
		s.sup.Stop()
		return s.sup.Status(), nil
	}
	ports := make([]int, 0, len(assignments))
	for _, a := range assignments {
		ports = append(ports, a.LocalPort)
	}
	return s.sup.StartOrReload(ctx, st.Config.CorePath, st.Config.CoreType, cfgPath, ports)
}

func (s *Service) writeRuntimeConfigLocked(st HostState) (string, error) {
	if err := os.MkdirAll(s.store.RuntimeDir(), 0o755); err != nil {
		return "", err
	}
	coreType := DetectCoreType(st.Config.CorePath, st.Config.CoreType)
	filename, content, err := GenerateCoreConfig(coreType, SortedAssignments(st), NodeIndex(st.Subscriptions), false)
	if err != nil {
		return "", err
	}
	cfgPath := filepath.Join(s.store.RuntimeDir(), filename)
	if err := atomicfile.Write(cfgPath, content, 0o600); err != nil {
		return "", err
	}
	return cfgPath, nil
}

func (s *Service) loadStateLocked() (HostState, error) {
	if !s.cached {
		loaded, err := s.store.Load()
		if err != nil {
			return HostState{}, err
		}
		s.state = cloneHostState(loaded)
		s.cached = true
	}
	return cloneHostState(s.state), nil
}

func (s *Service) saveStateLocked(st HostState) error {
	st.Config = NormalizeConfig(st.Config)
	if st.Assignments == nil {
		st.Assignments = map[string]VMAssignment{}
	}
	if err := s.store.Save(st); err != nil {
		s.cached = false
		return err
	}
	s.state = cloneHostState(st)
	s.cached = true
	return nil
}

func cloneHostState(in HostState) HostState {
	out := in
	out.Config = NormalizeConfig(in.Config)
	if in.Subscriptions != nil {
		subs := make([]Subscription, len(in.Subscriptions))
		for i, sub := range in.Subscriptions {
			if sub.Nodes != nil {
				nodes := make([]ProxyNode, len(sub.Nodes))
				for j, n := range sub.Nodes {
					if n.ALPN != nil {
						n.ALPN = append([]string(nil), n.ALPN...)
					}
					nodes[j] = n
				}
				sub.Nodes = nodes
			}
			subs[i] = sub
		}
		out.Subscriptions = subs
	}
	assigns := make(map[string]VMAssignment, len(in.Assignments))
	for k, a := range in.Assignments {
		assigns[k] = a
	}
	out.Assignments = assigns
	return out
}

func argString(m map[string]any, key string) (string, bool) {
	v, ok := m[key]
	if !ok || v == nil {
		return "", false
	}
	s, ok := v.(string)
	return s, ok
}

func argBool(m map[string]any, key string) (bool, bool) {
	v, ok := m[key]
	if !ok || v == nil {
		return false, false
	}
	return parseFlexibleBool(v)
}

func argInt(m map[string]any, key string) (int, bool) {
	v, ok := m[key]
	if !ok || v == nil {
		return 0, false
	}
	return parseFlexibleInt(v)
}
