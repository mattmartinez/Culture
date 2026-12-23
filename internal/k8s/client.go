package k8s

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mattmartinez/Culture/internal/model"
)

// Client reads live cluster state through kubectl so exec auth, client certs,
// and multi-context kubeconfigs work consistently across EKS, K3s, RKE2, and K8s.
type Client struct {
	Kubeconfig string
	KubectlBin string

	mu          sync.RWMutex
	clusterByID map[string]string
}

// NewClient constructs a Kubernetes client using the given kubeconfig path.
func NewClient(kubeconfig string) *Client {
	return &Client{
		Kubeconfig:  kubeconfig,
		KubectlBin:  "kubectl",
		clusterByID: make(map[string]string),
	}
}

type kubeConfigView struct {
	CurrentContext string `json:"current-context"`
	Contexts       []struct {
		Name    string `json:"name"`
		Context struct {
			Cluster string `json:"cluster"`
		} `json:"context"`
	} `json:"contexts"`
}

type kubeEventList struct {
	Items []struct {
		Type           string `json:"type"`
		Reason         string `json:"reason"`
		Message        string `json:"message"`
		Count          int    `json:"count"`
		LastTimestamp  string `json:"lastTimestamp"`
		EventTime      string `json:"eventTime"`
		FirstTimestamp string `json:"firstTimestamp"`
	} `json:"items"`
}

// ListContexts discovers configured kubeconfig contexts.
func (c *Client) ListContexts(ctx context.Context) ([]model.ContextInfo, error) {
	out, err := c.run(ctx, "", "config", "view", "-o", "json")
	if err != nil {
		return nil, err
	}
	var cfg kubeConfigView
	if err := json.Unmarshal(out, &cfg); err != nil {
		return nil, fmt.Errorf("parse kubeconfig json: %w", err)
	}
	contexts := make([]model.ContextInfo, 0, len(cfg.Contexts))
	for _, entry := range cfg.Contexts {
		label := shortContextLabel(entry.Name)
		cluster := entry.Context.Cluster
		if cluster == "" {
			cluster = entry.Name
		}
		contexts = append(contexts, model.ContextInfo{
			ID:      entry.Name,
			Label:   label,
			Cluster: cluster,
			Current: entry.Name == cfg.CurrentContext,
		})
	}
	c.mu.Lock()
	for _, entry := range contexts {
		c.clusterByID[entry.ID] = entry.Cluster
	}
	c.mu.Unlock()
	return contexts, nil
}

// FetchSnapshot loads nodes, pods, optional metrics, and topology objects for one context in parallel.
func (c *Client) FetchSnapshot(ctx context.Context, contextID string) (*model.ClusterSnapshot, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	var (
		wg             sync.WaitGroup
		nodesRaw       []byte
		podsRaw        []byte
		nodeMetricsRaw []byte
		podMetricsRaw  []byte
		extras         SnapshotExtras
		nodesErr       error
		podsErr        error
	)

	wg.Add(8)
	go func() {
		defer wg.Done()
		nodesRaw, nodesErr = c.run(ctx, contextID, "get", "nodes", "-o", "json")
	}()
	go func() {
		defer wg.Done()
		podsRaw, podsErr = c.run(ctx, contextID, "get", "pods", "-A", "-o", "json")
	}()
	go func() {
		defer wg.Done()
		if raw, err := c.run(ctx, contextID, "get", "--raw", "/apis/metrics.k8s.io/v1beta1/nodes"); err == nil {
			nodeMetricsRaw = raw
		}
	}()
	go func() {
		defer wg.Done()
		if raw, err := c.run(ctx, contextID, "get", "--raw", "/apis/metrics.k8s.io/v1beta1/pods"); err == nil {
			podMetricsRaw = raw
		}
	}()
	go func() {
		defer wg.Done()
		if raw, err := c.run(ctx, contextID, "get", "services", "-A", "-o", "json"); err == nil {
			extras.ServicesRaw = raw
		}
	}()
	go func() {
		defer wg.Done()
		if raw, err := c.run(ctx, contextID, "get", "ingresses.networking.k8s.io", "-A", "-o", "json"); err == nil {
			extras.IngressesRaw = raw
		}
	}()
	go func() {
		defer wg.Done()
		if raw, err := c.run(ctx, contextID, "get", "pvc", "-A", "-o", "json"); err == nil {
			extras.PVCsRaw = raw
		}
	}()
	go func() {
		defer wg.Done()
		if raw, err := c.run(ctx, contextID, "get", "certificates.cert-manager.io", "-A", "-o", "json"); err == nil {
			extras.CertificatesRaw = raw
		}
	}()
	wg.Wait()

	if nodesErr != nil {
		return nil, fmt.Errorf("fetch nodes: %w", nodesErr)
	}
	if podsErr != nil {
		return nil, fmt.Errorf("fetch pods: %w", podsErr)
	}

	c.mu.RLock()
	clusterName := c.clusterByID[contextID]
	c.mu.RUnlock()
	if clusterName == "" {
		clusterName = contextID
	}

	return BuildSnapshotWithExtras(contextID, clusterName, nodesRaw, podsRaw, nodeMetricsRaw, podMetricsRaw, extras)
}

// FetchEvents returns recent Kubernetes events for a specific pod or node.
func (c *Client) FetchEvents(ctx context.Context, contextID, namespace, kind, name string) ([]model.EventInfo, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	selector := fmt.Sprintf("involvedObject.name=%s", name)
	if kind != "" {
		selector += fmt.Sprintf(",involvedObject.kind=%s", kind)
	}
	args := []string{"get", "events", "--field-selector", selector, "-o", "json"}
	if namespace != "" && kind != "Node" {
		args = append([]string{"-n", namespace}, args...)
	} else {
		args = append(args, "-A")
	}

	raw, err := c.run(ctx, contextID, args...)
	if err != nil {
		return nil, err
	}

	var list kubeEventList
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, fmt.Errorf("parse events json: %w", err)
	}

	now := time.Now().UTC()
	events := make([]model.EventInfo, 0, len(list.Items))
	for _, ev := range list.Items {
		ts := ev.LastTimestamp
		if ts == "" {
			ts = ev.EventTime
		}
		if ts == "" {
			ts = ev.FirstTimestamp
		}
		count := ev.Count
		if count <= 0 {
			count = 1
		}
		events = append(events, model.EventInfo{
			Type:    ev.Type,
			Reason:  ev.Reason,
			Message: ev.Message,
			Count:   count,
			AgeSec:  parseAgeSec(ts, now),
		})
	}
	sort.SliceStable(events, func(i, j int) bool {
		return events[i].AgeSec < events[j].AgeSec
	})
	if len(events) > 25 {
		events = events[:25]
	}
	return events, nil
}

// FetchLogs returns the last tailLines of logs for one pod container.
func (c *Client) FetchLogs(ctx context.Context, contextID, namespace, pod, container string, tailLines int) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	if tailLines <= 0 || tailLines > 200 {
		tailLines = 60
	}
	args := []string{"logs", "-n", namespace, pod, "--tail", strconv.Itoa(tailLines)}
	if container != "" {
		args = append(args, "-c", container)
	}

	raw, err := c.run(ctx, contextID, args...)
	if err != nil {
		return nil, err
	}
	trimmed := strings.TrimRight(string(raw), "\n")
	if trimmed == "" {
		return []string{}, nil
	}
	return strings.Split(trimmed, "\n"), nil
}

// WatchChanges streams pod and node watch events and calls onChange whenever the cluster mutates.
// It returns when ctx is cancelled.
func (c *Client) WatchChanges(ctx context.Context, contextID string, onChange func()) {
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		c.watchResource(ctx, contextID, []string{"get", "pods", "-A", "--watch-only", "-o", "name"}, onChange)
	}()
	go func() {
		defer wg.Done()
		c.watchResource(ctx, contextID, []string{"get", "nodes", "--watch-only", "-o", "name"}, onChange)
	}()
	wg.Wait()
}

func (c *Client) watchResource(ctx context.Context, contextID string, baseArgs []string, onChange func()) {
	backoff := time.Second
	for {
		if ctx.Err() != nil {
			return
		}
		args := c.buildArgs(contextID, baseArgs...)
		cmd := exec.CommandContext(ctx, c.KubectlBin, args...)
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
				continue
			}
		}
		if err := cmd.Start(); err != nil {
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
				continue
			}
		}

		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			onChange()
		}
		_ = cmd.Wait()

		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
			if backoff < 10*time.Second {
				backoff *= 2
			}
		}
	}
}

func (c *Client) run(ctx context.Context, contextID string, extra ...string) ([]byte, error) {
	args := c.buildArgs(contextID, extra...)
	cmd := exec.CommandContext(ctx, c.KubectlBin, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, fmt.Errorf("%s", msg)
	}
	return stdout.Bytes(), nil
}

func (c *Client) buildArgs(contextID string, extra ...string) []string {
	args := make([]string, 0, len(extra)+4)
	if c.Kubeconfig != "" {
		args = append(args, "--kubeconfig", c.Kubeconfig)
	}
	if contextID != "" {
		args = append(args, "--context", contextID)
	}
	args = append(args, extra...)
	return args
}

func shortContextLabel(name string) string {
	if idx := strings.LastIndex(name, "/"); idx >= 0 && idx+1 < len(name) {
		name = name[idx+1:]
	}
	if strings.HasPrefix(name, "gke_") {
		parts := strings.Split(name, "_")
		if len(parts) >= 4 {
			name = parts[len(parts)-1]
		}
	}
	if len(name) > 16 {
		return name[:15] + "…"
	}
	return name
}
