package proxyhost

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Nwflower/reims-go/internal/atomicfile"
)

// Store manages persistent host configuration, imported subscriptions, and per-VM port bindings.
type Store struct {
	dataDir string
}

// NewStore opens or initializes a Store rooted at dataDir.
func NewStore(dataDir string) *Store {
	return &Store{dataDir: dataDir}
}

// StatePath returns the on-disk JSON state path.
func (s *Store) StatePath() string {
	return filepath.Join(s.dataDir, "state.json")
}

// RuntimeDir returns the runtime directory where generated core configs are written.
func (s *Store) RuntimeDir() string {
	return filepath.Join(s.dataDir, "runtime")
}

// Load reads persisted state.json, returning defaults when no state file exists yet.
func (s *Store) Load() (HostState, error) {
	def := HostState{
		Config:      DefaultConfig(),
		Assignments: map[string]VMAssignment{},
	}
	if strings.TrimSpace(s.dataDir) == "" {
		return def, nil
	}
	raw, err := os.ReadFile(s.StatePath())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return def, nil
		}
		return HostState{}, err
	}
	var st HostState
	if err := json.Unmarshal(raw, &st); err != nil {
		return HostState{}, fmt.Errorf("parse %s: %w", s.StatePath(), err)
	}
	st.Config = NormalizeConfig(st.Config)
	if st.Assignments == nil {
		st.Assignments = map[string]VMAssignment{}
	}
	normalized := make(map[string]VMAssignment, len(st.Assignments))
	for k, a := range st.Assignments {
		nk := NormalizeVMKey(a.VMName)
		if nk == "" {
			nk = NormalizeVMKey(k)
		}
		if nk == "" {
			continue
		}
		if a.VMName == "" {
			a.VMName = strings.TrimSpace(k)
		}
		normalized[nk] = a
	}
	st.Assignments = normalized
	return st, nil
}

// Save atomically persists st into state.json using internal/atomicfile.
func (s *Store) Save(st HostState) error {
	if strings.TrimSpace(s.dataDir) == "" {
		return errors.New("plugin data directory is not initialized")
	}
	if err := os.MkdirAll(s.dataDir, 0o755); err != nil {
		return err
	}
	st.Config = NormalizeConfig(st.Config)
	if st.Assignments == nil {
		st.Assignments = map[string]VMAssignment{}
	}
	return atomicfile.WriteJSON(s.StatePath(), st, 0o600)
}

// NormalizeVMKey normalizes a VM identifier for case-insensitive binding lookup.
func NormalizeVMKey(vmName string) string {
	return strings.ToLower(strings.TrimSpace(vmName))
}

// AssignVM allocates or reuses an isolated loopback port for vmName and binds it to node.
func AssignVM(st *HostState, vmName string, node ProxyNode, now time.Time) (VMAssignment, error) {
	trimmedVM := strings.TrimSpace(vmName)
	key := NormalizeVMKey(trimmedVM)
	if key == "" {
		return VMAssignment{}, errors.New("vm name is required")
	}
	if strings.TrimSpace(node.ID) == "" {
		return VMAssignment{}, errors.New("node id is required")
	}
	st.Config = NormalizeConfig(st.Config)
	if st.Assignments == nil {
		st.Assignments = map[string]VMAssignment{}
	}

	port := 0
	if cur, exists := st.Assignments[key]; exists {
		if cur.LocalPort >= st.Config.PortStart && cur.LocalPort <= st.Config.PortEnd {
			port = cur.LocalPort
		}
	}
	if port == 0 {
		used := make(map[int]bool, len(st.Assignments))
		for k, a := range st.Assignments {
			if k != key && a.LocalPort > 0 {
				used[a.LocalPort] = true
			}
		}
		for candidate := st.Config.PortStart; candidate <= st.Config.PortEnd; candidate++ {
			if used[candidate] {
				continue
			}
			if !canBindLoopbackTCP(candidate) {
				continue
			}
			port = candidate
			break
		}
	}
	if port == 0 {
		return VMAssignment{}, fmt.Errorf("no free loopback ports left in configured range %d-%d", st.Config.PortStart, st.Config.PortEnd)
	}

	assign := VMAssignment{
		VMName:         trimmedVM,
		LocalPort:      port,
		NodeID:         node.ID,
		NodeName:       node.Name,
		SubscriptionID: node.SubscriptionID,
		Country:        node.Country,
		HighRisk:       node.HighRisk,
		UpdatedAt:      now.UTC(),
	}
	st.Assignments[key] = assign
	return assign, nil
}

// UnassignVM releases any dedicated port binding for vmName.
func UnassignVM(st *HostState, vmName string) bool {
	key := NormalizeVMKey(vmName)
	if key == "" || st.Assignments == nil {
		return false
	}
	if _, ok := st.Assignments[key]; !ok {
		return false
	}
	delete(st.Assignments, key)
	return true
}

// SortedAssignments returns VM assignments ordered deterministically by local port then VM name.
func SortedAssignments(st HostState) []VMAssignment {
	out := make([]VMAssignment, 0, len(st.Assignments))
	for _, a := range st.Assignments {
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].LocalPort != out[j].LocalPort {
			return out[i].LocalPort < out[j].LocalPort
		}
		return out[i].VMName < out[j].VMName
	})
	return out
}

// NodeIndex builds a node ID lookup map across all subscriptions.
func NodeIndex(subs []Subscription) map[string]ProxyNode {
	idx := make(map[string]ProxyNode)
	for _, sub := range subs {
		for _, node := range sub.Nodes {
			if node.SubscriptionID == "" {
				node.SubscriptionID = sub.ID
			}
			idx[node.ID] = node
		}
	}
	return idx
}

func canBindLoopbackTCP(port int) bool {
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return false
	}
	_ = ln.Close()
	return true
}
