package managedproxy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	proxyDelayPrimaryURL = "https://www.gstatic.com/generate_204"
	proxyDelayFallback   = "https://cp.cloudflare.com/generate_204"
	proxyDelayWorkers    = 6
	proxyDelayMaxIDs     = 300
)

func checkControllerReady(ctx context.Context, addr, secret string, s Store) error {
	var cfg struct {
		Port         int  `json:"mixed-port"`
		UnifiedDelay bool `json:"unified-delay"`
	}
	if err := requestController(ctx, addr, secret, http.MethodGet, "/configs", nil, &cfg); err != nil {
		return &coreError{stage: "readiness.configs", err: err}
	}
	if cfg.Port != s.Port {
		return &coreError{stage: "readiness.port"}
	}
	var group struct {
		Now string `json:"now"`
	}
	if err := requestController(ctx, addr, secret, http.MethodGet, "/proxies/"+Group, nil, &group); err != nil {
		return &coreError{stage: "readiness.group", err: err}
	}
	wantGroup := s.Selected
	if wantGroup == "" {
		wantGroup = "REJECT"
	}
	if group.Now != wantGroup {
		return &coreError{stage: "readiness.selection"}
	}
	if s.HasRelayGroups() {
		hops, err := s.ResolveRoute()
		if err != nil {
			return err
		}
		for _, hop := range hops {
			if hop.Relay == nil {
				continue
			}
			var rg struct {
				Type string   `json:"type"`
				All  []string `json:"all"`
			}
			if err := requestController(ctx, addr, secret, http.MethodGet, "/proxies/"+url.PathEscape(hop.GroupName), nil, &rg); err != nil {
				return &coreError{stage: "readiness.relay-group", err: err}
			}
			if !relayGroupMatches(rg.Type, rg.All, hop) {
				return &coreError{stage: "readiness.relay-group"}
			}
		}
	}
	return nil
}

// API sends an authenticated JSON request to the running Mihomo controller.
func (m *Manager) API(ctx context.Context, method, path string, body, reply any) error {
	addr, secret, ok := m.controller()
	if !ok {
		return &coreError{stage: "api.transport", err: errors.New("core not running")}
	}
	return requestController(ctx, addr, secret, method, path, body, reply)
}

func requestController(ctx context.Context, addr, secret, method, path string, body, reply any) error {
	var data []byte
	if body != nil {
		var err error
		data, err = json.Marshal(body)
		if err != nil {
			return &coreError{stage: "api.encode", err: err}
		}
	}
	reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, method, "http://"+addr+path, bytes.NewReader(data))
	if err != nil {
		return &coreError{stage: "api.request", err: err}
	}
	req.Header.Set("Content-Type", "application/json")
	if secret != "" {
		req.Header.Set("Authorization", "Bearer "+secret)
	}
	client := &http.Client{
		Transport:     &http.Transport{Proxy: nil, DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("redirect refused") },
	}
	res, err := client.Do(req)
	if err != nil {
		return &coreError{stage: "api.transport", err: err}
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return &coreError{stage: fmt.Sprintf("api.http-%d", res.StatusCode), status: res.StatusCode}
	}
	if reply != nil {
		if err := json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(reply); err != nil {
			return &coreError{stage: "api.decode", err: err}
		}
	}
	return nil
}

// Version queries Mihomo /version on the active controller.
func (m *Manager) Version(ctx context.Context) string {
	var v struct {
		Version string `json:"version"`
	}
	if err := m.API(ctx, http.MethodGet, "/version", nil, &v); err != nil {
		return ""
	}
	return v.Version
}

// ActiveRelayNode queries the currently active candidate of a Mihomo relay group.
func (m *Manager) ActiveRelayNode(ctx context.Context, groupName string) string {
	var pg struct {
		Now string `json:"now"`
	}
	if err := m.API(ctx, http.MethodGet, "/proxies/"+url.PathEscape(groupName), nil, &pg); err != nil {
		return ""
	}
	return pg.Now
}

// ProbeDelay measures HTTP round-trip delay for nodeID with fallback target.
func (m *Manager) ProbeDelay(ctx context.Context, nodeID string) (int, string, error) {
	delay, err := m.probeDelayTarget(ctx, nodeID, proxyDelayPrimaryURL, 6*time.Second)
	if err == nil {
		return delay, proxyDelayPrimaryURL, nil
	}
	if !delayTimedOut(err) || ctx.Err() != nil {
		return 0, "", translateDelayError(err)
	}
	delay, fbErr := m.probeDelayTarget(ctx, nodeID, proxyDelayFallback, 6*time.Second)
	if fbErr == nil {
		return delay, proxyDelayFallback, nil
	}
	if delayTimedOut(fbErr) {
		return 0, "", translateDelayError(err)
	}
	return 0, "", translateDelayError(fbErr)
}

func (m *Manager) probeDelayTarget(ctx context.Context, route, target string, budget time.Duration) (int, error) {
	addr, secret, ok := m.controller()
	if !ok {
		return 0, &coreError{stage: "api.transport", err: errors.New("core not running")}
	}
	reqCtx, cancel := context.WithTimeout(ctx, budget+3*time.Second)
	defer cancel()
	path := fmt.Sprintf("/proxies/%s/delay?timeout=%d&url=%s", url.PathEscape(route), budget.Milliseconds(), url.QueryEscape(target))
	var res struct {
		Delay int `json:"delay"`
	}
	if err := requestController(reqCtx, addr, secret, http.MethodGet, path, nil, &res); err != nil {
		return 0, err
	}
	if res.Delay <= 0 {
		return 0, &coreError{stage: "api.delay", status: http.StatusBadGateway, err: errors.New("delay zero")}
	}
	return res.Delay, nil
}

func delayTimedOut(err error) bool {
	var ce *coreError
	return errors.As(err, &ce) && (ce.status == http.StatusGatewayTimeout || ce.status == http.StatusRequestTimeout || ce.status == http.StatusServiceUnavailable)
}

func translateDelayError(err error) error {
	var ce *coreError
	if !errors.As(err, &ce) {
		return fmt.Errorf("测速失败：%w", err)
	}
	switch {
	case ce.stage == "api.delay" && ce.status == http.StatusBadGateway:
		return errors.New("节点返回无效延迟 (0 ms)")
	case ce.status == http.StatusNotFound:
		return errors.New("节点未载入核心；请先应用节点以载入当前列表")
	case ce.status == http.StatusGatewayTimeout || ce.status == http.StatusRequestTimeout:
		return errors.New("测速超时：节点已载入核心，但 6 秒内没有收到响应；请检查节点或上游代理")
	case ce.status == http.StatusServiceUnavailable:
		return errors.New("测速失败：节点已载入核心，但连接节点或上游代理时出错")
	case ce.status != 0:
		return fmt.Errorf("测速失败：代理核心返回 HTTP %d", ce.status)
	case strings.HasPrefix(ce.stage, "api.transport"):
		return errors.New("代理核心未运行或无法连接；请先应用代理")
	default:
		return fmt.Errorf("测速失败：%w", err)
	}
}

// ProbeBatchDelay measures up to proxyDelayMaxIDs nodes concurrently.
func (m *Manager) ProbeBatchDelay(ctx context.Context, s Store, nodeIDs []string) ([]DelayResult, string, error) {
	if len(nodeIDs) == 0 {
		return nil, "", errors.New("请选择至少一个测速节点")
	}
	if len(nodeIDs) > proxyDelayMaxIDs {
		return nil, "", fmt.Errorf("一次最多测速 %d 个节点", proxyDelayMaxIDs)
	}
	blocked := s.BlockedNodes()
	results := make([]DelayResult, len(nodeIDs))
	jobs := make(chan int)
	var wg sync.WaitGroup
	for range min(proxyDelayWorkers, len(nodeIDs)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				id := nodeIDs[i]
				node, ok := s.Find(id)
				if !ok {
					results[i] = DelayResult{NodeID: id, Error: "节点不存在"}
					continue
				}
				if reason := blocked[id]; reason != "" {
					results[i] = DelayResult{NodeID: id, Error: reason}
					continue
				}
				if node.NeedsRelay() && !(s.Selected == id && len(s.RouteHops) > 0 && s.RouteHops[0].Direct) {
					results[i] = DelayResult{NodeID: id, Error: "原配置依赖分组中转；可直接设为单跳直连出口后再测速"}
					continue
				}
				delay, target, err := m.ProbeDelay(ctx, id)
				if err != nil {
					results[i] = DelayResult{NodeID: id, Error: err.Error()}
					continue
				}
				tgt := target
				if tgt == proxyDelayPrimaryURL {
					tgt = ""
				}
				results[i] = DelayResult{NodeID: id, Delay: delay, Target: tgt}
			}
		}()
	}
	for i := range nodeIDs {
		if ctx.Err() != nil {
			break
		}
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	if errors.Is(ctx.Err(), context.Canceled) {
		return nil, "", errors.New("测速已取消")
	}
	if ctx.Err() != nil {
		for i, id := range nodeIDs {
			if results[i].NodeID == "" {
				results[i] = DelayResult{NodeID: id, Error: "测速超时"}
			}
		}
	}
	best := ""
	bestDelay := 0
	for _, r := range results {
		if r.Error == "" && r.Delay > 0 && (best == "" || r.Delay < bestDelay) {
			best, bestDelay = r.NodeID, r.Delay
		}
	}
	return results, best, nil
}

// Connections returns a snapshot of current active streams and cumulative traffic.
func (m *Manager) Connections(ctx context.Context) (ConnectionsSnapshot, error) {
	var raw struct {
		UploadTotal   int64 `json:"uploadTotal"`
		DownloadTotal int64 `json:"downloadTotal"`
		Connections   []struct {
			ID       string `json:"id"`
			Upload   int64  `json:"upload"`
			Download int64  `json:"download"`
			Metadata struct {
				Network string `json:"network"`
				Host    string `json:"host"`
				IP      string `json:"destinationIP"`
				Port    string `json:"destinationPort"`
			} `json:"metadata"`
		} `json:"connections"`
	}
	if err := m.API(ctx, http.MethodGet, "/connections", nil, &raw); err != nil {
		return ConnectionsSnapshot{Connections: []ConnectionInfo{}}, nil
	}
	items := make([]ConnectionInfo, 0, min(100, len(raw.Connections)))
	for i, c := range raw.Connections {
		if i >= 100 {
			break
		}
		host := c.Metadata.Host
		if host == "" {
			host = c.Metadata.IP
		}
		items = append(items, ConnectionInfo{
			ID:       c.ID,
			Host:     host,
			Port:     c.Metadata.Port,
			Network:  c.Metadata.Network,
			Upload:   c.Upload,
			Download: c.Download,
		})
	}
	return ConnectionsSnapshot{
		UploadTotal:   raw.UploadTotal,
		DownloadTotal: raw.DownloadTotal,
		Connections:   items,
	}, nil
}
