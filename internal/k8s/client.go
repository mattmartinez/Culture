package k8s

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"regexp"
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

	mu      sync.Mutex
	proxies map[string]*proxy
}

// NewClient constructs a Kubernetes client using the given kubeconfig path.
func NewClient(kubeconfig string) *Client {
	return &Client{
		Kubeconfig: kubeconfig,
		KubectlBin: "kubectl",
		proxies:    make(map[string]*proxy),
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
	Clusters []struct {
		Name    string `json:"name"`
		Cluster struct {
			Server string `json:"server"`
		} `json:"cluster"`
	} `json:"clusters"`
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

// ListContexts discovers configured kubeconfig contexts. It fails when there are none.
func (c *Client) ListContexts(ctx context.Context) ([]model.ContextInfo, error) {
	out, err := c.run(ctx, "", "config", "view", "-o", "json")
	if err != nil {
		return nil, err
	}
	var cfg kubeConfigView
	if err := json.Unmarshal(out, &cfg); err != nil {
		return nil, fmt.Errorf("parse kubeconfig json: %w", err)
	}
	if len(cfg.Contexts) == 0 {
		return nil, fmt.Errorf("no clusters found in %s", firstNonEmpty(c.Kubeconfig, os.Getenv("KUBECONFIG"), "~/.kube/config"))
	}
	return cfg.contexts(), nil
}

// contexts gives every context a short label. Two contexts that would share one keep their full names.
func (v kubeConfigView) contexts() []model.ContextInfo {
	servers := make(map[string]string, len(v.Clusters))
	for _, entry := range v.Clusters {
		servers[entry.Name] = entry.Cluster.Server
	}
	contexts := make([]model.ContextInfo, 0, len(v.Contexts))
	uses := make(map[string]int)
	for _, entry := range v.Contexts {
		label := shortName(entry.Name)
		uses[label]++
		contexts = append(contexts, model.ContextInfo{
			ID:      entry.Name,
			Label:   label,
			Cluster: shortName(firstNonEmpty(entry.Context.Cluster, entry.Name)),
			Server:  servers[entry.Context.Cluster],
			Current: entry.Name == v.CurrentContext,
		})
	}
	for i := range contexts {
		if uses[contexts[i].Label] > 1 {
			contexts[i].Label = contexts[i].ID
		}
	}
	return contexts
}

// lend shares the proxy that follows a cluster with single reads. A nil proxy ends that.
func (c *Client) lend(contextID string, p *proxy) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.proxies[contextID] = p
}

// borrow returns the proxy that follows a cluster, or starts one that lasts until the caller is done.
func (c *Client) borrow(ctx context.Context, contextID string) (p *proxy, done func(), err error) {
	c.mu.Lock()
	p = c.proxies[contextID]
	c.mu.Unlock()
	if p != nil {
		return p, func() {}, nil
	}
	p, err = c.startProxy(ctx, contextID)
	if err != nil {
		return nil, nil, err
	}
	return p, p.close, nil
}

// FetchEvents returns recent Kubernetes events for a specific pod or node.
func (c *Client) FetchEvents(ctx context.Context, contextID, namespace, kind, name string) ([]model.EventInfo, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	p, done, err := c.borrow(ctx, contextID)
	if err != nil {
		return nil, err
	}
	defer done()
	selector := "involvedObject.name=" + name
	if kind != "" {
		selector += ",involvedObject.kind=" + kind
	}
	path := "/api/v1/events"
	if namespace != "" && kind != "Node" {
		path = "/api/v1/namespaces/" + namespace + "/events"
	}
	var list kubeEventList
	if err := p.read(ctx, path, url.Values{"fieldSelector": {selector}}, &list); err != nil {
		return nil, err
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
			AgeSec:  secondsSince(parseTime(ts), now),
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

func secondsSince(t, now time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return max(0, int64(now.Sub(t).Seconds()))
}

const (
	logLines = 2000
	// Kubernetes counts lines only from the end of a log, so the start is limited in bytes.
	logStartBytes = 400_000
)

// FetchLogs reads the first or the last lines of one container run.
func (c *Client) FetchLogs(ctx context.Context, contextID string, q model.LogQuery) (*model.LogPart, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	p, done, err := c.borrow(ctx, contextID)
	if err != nil {
		return nil, err
	}
	defer done()
	query := url.Values{"timestamps": {"true"}, "previous": {strconv.FormatBool(q.Earlier)}}
	if q.Container != "" {
		query.Set("container", q.Container)
	}
	if q.FromStart {
		query.Set("limitBytes", strconv.Itoa(logStartBytes))
	} else {
		query.Set("tailLines", strconv.Itoa(logLines))
	}
	body, err := p.open(ctx, "/api/v1/namespaces/"+q.Namespace+"/pods/"+q.Pod+"/log", query)
	if err != nil {
		return nil, err
	}
	defer func() { _ = body.Close() }()
	raw, err := io.ReadAll(body)
	if err != nil {
		return nil, fmt.Errorf("read the log: %w", err)
	}
	return parseLogPart(string(raw), q.FromStart), nil
}

func parseLogPart(raw string, fromStart bool) *model.LogPart {
	part := &model.LogPart{Lines: []model.LogLine{}}
	if fromStart && len(raw) >= logStartBytes {
		part.Cut = true
		raw = raw[:strings.LastIndexByte(raw, '\n')+1]
	}
	for line := range strings.Lines(raw) {
		if len(part.Lines) == logLines {
			part.Cut = true
			break
		}
		part.Lines = append(part.Lines, parseLogLine(strings.TrimRight(line, "\r\n")))
	}
	if !fromStart && len(part.Lines) == logLines {
		part.Cut = true
	}
	return part
}

var terminalCode = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)

// parseLogLine splits off the time that Kubernetes puts before each line. Its own notes have none.
func parseLogLine(line string) model.LogLine {
	line = terminalCode.ReplaceAllString(line, "")
	stamp, text, _ := strings.Cut(line, " ")
	at, err := time.Parse(time.RFC3339Nano, stamp)
	if err != nil {
		return model.LogLine{Text: line}
	}
	return model.LogLine{At: at, Text: text}
}

func (c *Client) run(ctx context.Context, contextID string, extra ...string) ([]byte, error) {
	args := c.buildArgs(contextID, extra...)
	cmd := exec.CommandContext(ctx, c.KubectlBin, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return nil, errors.New(msg)
		}
		return nil, c.explainStart(err)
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

// shortName finds the cluster's own name in the long names that EKS and GKE write to a kubeconfig.
func shortName(name string) string {
	if idx := strings.LastIndex(name, "/"); idx >= 0 && idx+1 < len(name) {
		return name[idx+1:]
	}
	if parts := strings.SplitN(name, "_", 4); len(parts) == 4 && parts[0] == "gke" {
		return parts[3]
	}
	return name
}
