package proxyhost

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"
)

func (s *Service) cmdImportSubscription(ctx context.Context, args map[string]any) (map[string]any, error) {
	rawURL, _ := argString(args, "url")
	rawContent, _ := argString(args, "content")
	filePath, _ := argString(args, "file_path")
	name, _ := argString(args, "name")

	s.mu.Lock()
	st, err := s.loadStateLocked()
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}

	payload, formatHintURL, err := loadSubscriptionPayload(ctx, rawURL, rawContent, filePath, st.Config.HTTPProxy)
	if err != nil {
		return nil, err
	}
	nodes, format, err := ParseSubscription(payload)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	subID := makeSubscriptionID(name, formatHintURL, payload)
	if strings.TrimSpace(name) == "" {
		name = defaultSubscriptionName(formatHintURL, len(st.Subscriptions)+1)
	}
	for i := range nodes {
		nodes[i].SubscriptionID = subID
	}
	sub := Subscription{
		ID:        subID,
		Name:      strings.TrimSpace(name),
		URL:       strings.TrimSpace(formatHintURL),
		Format:    format,
		UpdatedAt: now,
		NodeCount: len(nodes),
		Nodes:     nodes,
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	st, err = s.loadStateLocked()
	if err != nil {
		return nil, err
	}
	replaced := false
	for i := range st.Subscriptions {
		if st.Subscriptions[i].ID == sub.ID || (sub.URL != "" && st.Subscriptions[i].URL == sub.URL) {
			sub.ID = st.Subscriptions[i].ID
			for j := range sub.Nodes {
				sub.Nodes[j].SubscriptionID = sub.ID
			}
			st.Subscriptions[i] = sub
			replaced = true
			break
		}
	}
	if !replaced {
		st.Subscriptions = append(st.Subscriptions, sub)
	} else {
		reconcileAssignmentsWithNodes(&st)
	}
	if err := s.saveStateLocked(st); err != nil {
		return nil, err
	}
	if replaced && s.sup.Status().Running {
		if len(st.Assignments) == 0 {
			s.sup.Stop()
		} else if st.Config.CorePath != "" {
			if _, err := s.applyRuntimeLocked(ctx, st, true); err != nil {
				return nil, err
			}
		}
	}
	return map[string]any{
		"subscription": summarizeSubscription(sub),
		"nodes":        redactNodes(sub.Nodes),
	}, nil
}

func (s *Service) cmdRefreshSubscription(ctx context.Context, args map[string]any) (map[string]any, error) {
	subID, ok := argString(args, "id")
	if !ok || strings.TrimSpace(subID) == "" {
		return nil, errors.New("subscription id is required")
	}

	s.mu.Lock()
	st, err := s.loadStateLocked()
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	idx := -1
	for i := range st.Subscriptions {
		if st.Subscriptions[i].ID == subID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return nil, fmt.Errorf("subscription %q not found", subID)
	}
	if strings.TrimSpace(st.Subscriptions[idx].URL) == "" {
		return nil, fmt.Errorf("subscription %q has no source URL to refresh", subID)
	}

	body, err := FetchSubscriptionURL(ctx, st.Subscriptions[idx].URL, st.Config.HTTPProxy)
	if err != nil {
		return nil, err
	}
	nodes, format, err := ParseSubscription(string(body))
	if err != nil {
		return nil, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	st, err = s.loadStateLocked()
	if err != nil {
		return nil, err
	}
	idx = -1
	for i := range st.Subscriptions {
		if st.Subscriptions[i].ID == subID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return nil, fmt.Errorf("subscription %q not found", subID)
	}
	for i := range nodes {
		nodes[i].SubscriptionID = subID
	}
	st.Subscriptions[idx].Format = format
	st.Subscriptions[idx].UpdatedAt = time.Now().UTC()
	st.Subscriptions[idx].NodeCount = len(nodes)
	st.Subscriptions[idx].Nodes = nodes

	reconcileAssignmentsWithNodes(&st)
	if err := s.saveStateLocked(st); err != nil {
		return nil, err
	}
	if s.sup.Status().Running {
		if len(st.Assignments) == 0 {
			s.sup.Stop()
		} else if st.Config.CorePath != "" {
			if _, err := s.applyRuntimeLocked(ctx, st, true); err != nil {
				return nil, err
			}
		}
	}
	return map[string]any{
		"subscription": summarizeSubscription(st.Subscriptions[idx]),
		"assignments":  SortedAssignments(st),
	}, nil
}

func (s *Service) cmdRemoveSubscription(ctx context.Context, args map[string]any) (map[string]any, error) {
	subID, ok := argString(args, "id")
	if !ok || strings.TrimSpace(subID) == "" {
		return nil, errors.New("subscription id is required")
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.loadStateLocked()
	if err != nil {
		return nil, err
	}
	kept := make([]Subscription, 0, len(st.Subscriptions))
	found := false
	for _, sub := range st.Subscriptions {
		if sub.ID == subID {
			found = true
			continue
		}
		kept = append(kept, sub)
	}
	if !found {
		return nil, fmt.Errorf("subscription %q not found", subID)
	}
	st.Subscriptions = kept
	reconcileAssignmentsWithNodes(&st)
	if err := s.saveStateLocked(st); err != nil {
		return nil, err
	}
	if s.sup.Status().Running {
		if len(st.Assignments) == 0 {
			s.sup.Stop()
		} else if st.Config.CorePath != "" {
			if _, err := s.applyRuntimeLocked(ctx, st, true); err != nil {
				return nil, err
			}
		}
	}
	return map[string]any{
		"removed":       subID,
		"subscriptions": summarizeSubscriptions(st.Subscriptions),
		"assignments":   SortedAssignments(st),
		"core":          s.sup.Status(),
	}, nil
}

func loadSubscriptionPayload(ctx context.Context, rawURL, rawContent, filePath, httpProxy string) (string, string, error) {
	if strings.TrimSpace(rawContent) != "" {
		return rawContent, strings.TrimSpace(rawURL), nil
	}
	if strings.TrimSpace(filePath) != "" {
		b, err := os.ReadFile(strings.TrimSpace(filePath))
		if err != nil {
			return "", "", fmt.Errorf("read subscription file: %w", err)
		}
		if len(b) > maxSubscriptionBytes {
			return "", "", errors.New("subscription file exceeds 8 MiB limit")
		}
		return string(b), "", nil
	}
	if strings.TrimSpace(rawURL) != "" {
		b, err := FetchSubscriptionURL(ctx, rawURL, httpProxy)
		if err != nil {
			return "", "", err
		}
		return string(b), strings.TrimSpace(rawURL), nil
	}
	return "", "", errors.New("provide one of subscription url, content, or file_path")
}

func makeSubscriptionID(name, sourceURL, payload string) string {
	key := strings.TrimSpace(sourceURL)
	if key == "" {
		key = strings.TrimSpace(name) + "|" + payload
	}
	sum := sha256.Sum256([]byte(key))
	return "sub-" + hex.EncodeToString(sum[:6])
}

func defaultSubscriptionName(sourceURL string, seq int) string {
	if sourceURL != "" {
		sanitized := SanitizeURLForLog(sourceURL)
		if strings.HasPrefix(sanitized, "http") {
			return sanitized
		}
	}
	return fmt.Sprintf("Subscription #%d", seq)
}

func reconcileAssignmentsWithNodes(st *HostState) {
	idx := NodeIndex(st.Subscriptions)
	for vmKey, a := range st.Assignments {
		if node, ok := idx[a.NodeID]; ok {
			a.NodeName = node.Name
			a.Country = node.Country
			a.HighRisk = node.HighRisk
			a.SubscriptionID = node.SubscriptionID
			st.Assignments[vmKey] = a
			continue
		}
		matched := false
		for _, node := range idx {
			if node.SubscriptionID == a.SubscriptionID && node.Name == a.NodeName {
				a.NodeID = node.ID
				a.Country = node.Country
				a.HighRisk = node.HighRisk
				st.Assignments[vmKey] = a
				matched = true
				break
			}
		}
		if !matched {
			delete(st.Assignments, vmKey)
		}
	}
}

func summarizeSubscriptions(subs []Subscription) []SubscriptionSummary {
	out := make([]SubscriptionSummary, 0, len(subs))
	for _, sub := range subs {
		out = append(out, summarizeSubscription(sub))
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Name < out[j].Name
	})
	return out
}

func summarizeSubscription(sub Subscription) SubscriptionSummary {
	hr := 0
	for _, n := range sub.Nodes {
		if n.HighRisk {
			hr++
		}
	}
	return SubscriptionSummary{
		ID:            sub.ID,
		Name:          sub.Name,
		URL:           sanitizeURLForLogIfSet(sub.URL),
		Format:        sub.Format,
		UpdatedAt:     sub.UpdatedAt,
		NodeCount:     len(sub.Nodes),
		HighRiskCount: hr,
	}
}

func sanitizeURLForLogIfSet(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return ""
	}
	return SanitizeURLForLog(raw)
}

func redactNodes(nodes []ProxyNode) []RedactedNode {
	out := make([]RedactedNode, 0, len(nodes))
	for _, n := range nodes {
		out = append(out, n.Redacted())
	}
	return out
}
