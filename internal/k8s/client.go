package k8s

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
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

// FetchSnapshot loads nodes, pods, and optional metrics for one context in parallel.
func (c *Client) FetchSnapshot(ctx context.Context, contextID string) (*model.ClusterSnapshot, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	var (
		wg             sync.WaitGroup
		nodesRaw       []byte
		podsRaw        []byte
		nodeMetricsRaw []byte
		podMetricsRaw  []byte
		nodesErr       error
		podsErr        error
	)

	wg.Add(4)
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

	return BuildSnapshot(contextID, clusterName, nodesRaw, podsRaw, nodeMetricsRaw, podMetricsRaw)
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
	// Trim ARN-style EKS context names (arn:aws:eks:region:acct:cluster/prod) to cluster tail.
	if idx := strings.LastIndex(name, "/"); idx >= 0 && idx+1 < len(name) {
		name = name[idx+1:]
	}
	// Trim GKE context names (gke_project_zone_cluster) to the final segment.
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
