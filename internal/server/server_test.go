package server

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mattmartinez/Culture/internal/model"
	"github.com/mattmartinez/Culture/internal/record"
	"github.com/mattmartinez/Culture/internal/sim"
)

type fakeLive struct {
	contexts []model.ContextInfo
	events   []model.EventInfo
	logs     *model.LogPart

	mu         sync.Mutex
	query      model.LogQuery
	follows    atomic.Int32
	watchedLog []bool
	initial    *model.ClusterSnapshot
	initialErr error
}

func (f *fakeLive) ListContexts(ctx context.Context) ([]model.ContextInfo, error) {
	return f.contexts, nil
}

func (f *fakeLive) Follow(ctx context.Context, cluster model.ContextInfo, poll time.Duration, watched <-chan bool, onUpdate func(*model.ClusterSnapshot, error)) {
	f.follows.Add(1)
	if f.initial != nil || f.initialErr != nil {
		onUpdate(cloneSnapshot(f.initial), f.initialErr)
	}
	for {
		select {
		case <-ctx.Done():
			return
		case w := <-watched:
			f.mu.Lock()
			f.watchedLog = append(f.watchedLog, w)
			f.mu.Unlock()
		}
	}
}

func (f *fakeLive) FetchEvents(ctx context.Context, contextID, namespace, kind, name string) ([]model.EventInfo, error) {
	return f.events, nil
}

func (f *fakeLive) FetchLogs(ctx context.Context, contextID string, q model.LogQuery) (*model.LogPart, error) {
	f.mu.Lock()
	f.query = q
	f.mu.Unlock()
	return f.logs, nil
}

func (f *fakeLive) watchedStates() []bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]bool(nil), f.watchedLog...)
}

func cloneSnapshot(src *model.ClusterSnapshot) *model.ClusterSnapshot {
	if src == nil {
		return nil
	}
	raw, _ := json.Marshal(src)
	var dst model.ClusterSnapshot
	_ = json.Unmarshal(raw, &dst)
	return &dst
}

func newTestServer(t *testing.T, cfg Config) (*Server, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	srv := New(ctx, cfg)
	t.Cleanup(func() {
		cancel()
		srv.Wait()
	})
	return srv, cancel
}

func sampleSnapshot(at time.Time, status string, mode model.PodMode, restarts int) *model.ClusterSnapshot {
	cpu := int64(250)
	mem := int64(400)
	alloc := int64(1000)
	ready := 0
	if mode == model.PodModeReady {
		ready = 1
	}
	return &model.ClusterSnapshot{
		Source:        "live",
		ContextID:     "default",
		ClusterName:   "default",
		NodeCount:     1,
		PodsReady:     ready,
		PodsTotal:     1,
		NotReadyCount: 1 - ready,
		MetricsReady:  true,
		UpdatedAt:     at,
		Nodes: []model.NodeInfo{{
			ID: "n1", Name: "localhost", Ready: true, Status: "Ready",
			CPUPercent: model.Percent(&cpu, &alloc), MemPercent: model.Percent(&mem, &alloc),
			AllocCPUMilli: &alloc, AllocMemBytes: &alloc, UsedCPUMilli: &cpu, UsedMemBytes: &mem,
			PodsReady: ready, PodsTotal: 1,
			Pods: []model.PodInfo{{
				ID: "p1", Name: "vault-0", ShortName: "vault", NS: "vault", NodeName: "localhost",
				Mode: mode, Status: status, Restarts: restarts,
				CreatedAt: at.Add(-time.Hour), CPUMilli: &cpu, MemBytes: &mem,
			}},
		}},
	}
}

func TestSimulationReferenceFrame(t *testing.T) {
	snap, err := sim.Snapshot("eks")
	if err != nil {
		t.Fatalf("sim.Snapshot(eks) error: %v", err)
	}
	if snap.ClusterName != "prod-us-east-1" {
		t.Fatalf("ClusterName = %q, want prod-us-east-1", snap.ClusterName)
	}
	if snap.NodeCount != 7 || snap.PodsTotal != 88 || snap.PodsReady != 85 || snap.NotReadyCount != 3 {
		t.Fatalf("EKS counts = nodes %d, ready %d / %d, notReady %d", snap.NodeCount, snap.PodsReady, snap.PodsTotal, snap.NotReadyCount)
	}
	firstPod := snap.Nodes[0].Pods[0]
	if firstPod.Name != "checkout-b6a48" || firstPod.NS != "payments" || firstPod.Status != "CrashLoopBackOff" || firstPod.LastExit != "OOMKilled" || firstPod.Restarts != 9 {
		t.Fatalf("reference failing pod mismatch: %+v", firstPod)
	}
	if snap.Nodes[0].Name != "ip-10-42-17" {
		t.Fatalf("center node name = %q, want ip-10-42-17", snap.Nodes[0].Name)
	}
	if len(snap.Edges) == 0 {
		t.Fatalf("expected simulated topology edges, got 0")
	}
}

func TestHTTPContextsSnapshotEventsAndLogs(t *testing.T) {
	cluster := model.ContextInfo{ID: "default", Label: "default", Cluster: "default", Server: "https://10.0.0.1:6443", Current: true}
	live := &fakeLive{
		contexts: []model.ContextInfo{cluster},
		initial:  sampleSnapshot(time.Now().UTC(), "Ready", model.PodModeReady, 0),
		events:   []model.EventInfo{{Type: "Normal", Reason: "Started", Message: "Container started", Count: 1, AgeSec: 30}},
		logs:     &model.LogPart{Lines: []model.LogLine{{Text: "line 1"}, {Text: "line 2"}}},
	}

	srv, _ := newTestServer(t, Config{Live: live, DefaultContext: cluster})

	req := httptest.NewRequest(http.MethodGet, "http://localhost/api/contexts", nil)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/contexts status = %d", rec.Code)
	}
	var boot model.BootstrapPayload
	if err := json.Unmarshal(rec.Body.Bytes(), &boot); err != nil {
		t.Fatalf("decode bootstrap: %v", err)
	}
	if boot.DefaultMode != "live" || len(boot.Live) != 1 || len(boot.Simulation) != 4 || boot.Records {
		t.Fatalf("unexpected bootstrap payload: %+v", boot)
	}

	req = httptest.NewRequest(http.MethodGet, "http://localhost/api/snapshot?source=live&context=default", nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/snapshot status = %d %s", rec.Code, rec.Body.String())
	}
	var liveSnap model.ClusterSnapshot
	if err := json.Unmarshal(rec.Body.Bytes(), &liveSnap); err != nil {
		t.Fatalf("decode live snapshot: %v", err)
	}
	if len(liveSnap.Nodes[0].CPUHistory) != 1 {
		t.Fatalf("expected 1 rolling CPU sample, got %v", liveSnap.Nodes[0].CPUHistory)
	}

	req = httptest.NewRequest(http.MethodGet, "http://localhost/api/events?source=live&context=default&namespace=vault&kind=Pod&name=vault-1", nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Container started") {
		t.Fatalf("GET /api/events failed: %d %s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodGet, "http://localhost/api/logs?source=live&context=default&namespace=vault&pod=vault-1&container=app&run=earlier&part=start", nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "line 2") {
		t.Fatalf("GET /api/logs failed: %d %s", rec.Code, rec.Body.String())
	}
	if want := (model.LogQuery{Namespace: "vault", Pod: "vault-1", Container: "app", Earlier: true, FromStart: true}); live.query != want {
		t.Fatalf("GET /api/logs asked for %+v, want %+v", live.query, want)
	}
}

func TestSSEStreamEmitsInitialSnapshot(t *testing.T) {
	srv, _ := newTestServer(t, Config{})
	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest(http.MethodGet, "http://localhost/api/stream?source=simulation&context=eks", nil).WithContext(ctx)
	rec := httptest.NewRecorder()

	done := make(chan struct{})
	go func() {
		srv.ServeHTTP(rec, req)
		close(done)
	}()

	time.Sleep(50 * time.Millisecond)
	cancel()
	<-done

	body := rec.Body.String()
	if !strings.Contains(body, "event: snapshot") || !strings.Contains(body, "prod-us-east-1") {
		t.Fatalf("unexpected SSE body: %q", body)
	}
}

type scriptedLive struct {
	fakeLive
	emit chan struct {
		snap *model.ClusterSnapshot
		err  error
	}
}

func (s *scriptedLive) Follow(ctx context.Context, cluster model.ContextInfo, poll time.Duration, watched <-chan bool, onUpdate func(*model.ClusterSnapshot, error)) {
	s.follows.Add(1)
	for {
		select {
		case <-ctx.Done():
			return
		case w := <-watched:
			s.mu.Lock()
			s.watchedLog = append(s.watchedLog, w)
			s.mu.Unlock()
		case item := <-s.emit:
			onUpdate(item.snap, item.err)
		}
	}
}

func TestHubSharesOneFollowerAndRecordsForPlayback(t *testing.T) {
	cluster := model.ContextInfo{ID: "default", Label: "default", Cluster: "default", Server: "https://10.0.0.1:6443", Current: true}
	store, err := record.Open(filepath.Join(t.TempDir(), "culture"), 7)
	if err != nil {
		t.Fatal(err)
	}
	live := &scriptedLive{
		fakeLive: fakeLive{contexts: []model.ContextInfo{cluster}},
		emit: make(chan struct {
			snap *model.ClusterSnapshot
			err  error
		}, 10),
	}
	srv, _ := newTestServer(t, Config{Live: live, DefaultContext: cluster, Recordings: store, PollInterval: 5 * time.Second})
	ts := httptest.NewServer(srv)
	defer ts.Close()

	// Recording starts without any open browser tab.
	t0 := time.Now().UTC().Add(-2 * time.Minute).Truncate(time.Second)
	t1 := t0.Add(time.Minute)
	live.emit <- struct {
		snap *model.ClusterSnapshot
		err  error
	}{snap: sampleSnapshot(t0, "Ready", model.PodModeReady, 0)}
	live.emit <- struct {
		snap *model.ClusterSnapshot
		err  error
	}{snap: sampleSnapshot(t1, "CrashLoopBackOff", model.PodModeFailing, 1)}

	// Wait until both snapshots have been recorded into the timeline.
	deadline := time.Now().Add(3 * time.Second)
	var tl model.Timeline
	for time.Now().Before(deadline) {
		res, err := http.Get(ts.URL + "/api/timeline?source=live&context=default")
		if err != nil {
			t.Fatal(err)
		}
		_ = json.NewDecoder(res.Body).Decode(&tl)
		_ = res.Body.Close()
		if len(tl.Marks) > 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if len(tl.Spans) != 1 || len(tl.Marks) < 1 {
		t.Fatalf("timeline = %+v, want 1 span and at least 1 mark", tl)
	}
	if live.follows.Load() != 1 {
		t.Fatalf("follows = %d, want 1 shared follower", live.follows.Load())
	}

	// Open two SSE tabs at once and confirm they both receive updates from the single follower.
	openStream := func() (*bufio.Scanner, context.CancelFunc) {
		ctx, cancel := context.WithCancel(context.Background())
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/api/stream?source=live&context=default", nil)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = res.Body.Close() })
		return bufio.NewScanner(res.Body), cancel
	}
	readEvent := func(sc *bufio.Scanner) (string, string) {
		var kind, data string
		for sc.Scan() {
			line := sc.Text()
			if line == "" && kind != "" {
				return kind, data
			}
			if v, ok := strings.CutPrefix(line, "event: "); ok {
				kind = v
			} else if v, ok := strings.CutPrefix(line, "data: "); ok {
				data = v
			}
		}
		t.Fatalf("stream ended early: %v", sc.Err())
		return "", ""
	}

	sc1, cancel1 := openStream()
	sc2, cancel2 := openStream()
	defer cancel1()
	defer cancel2()

	t2 := time.Now().UTC().Truncate(time.Second)
	live.emit <- struct {
		snap *model.ClusterSnapshot
		err  error
	}{snap: sampleSnapshot(t2, "Ready", model.PodModeReady, 1)}

	for i, sc := range []*bufio.Scanner{sc1, sc2} {
		kind, data := readEvent(sc)
		if kind != "snapshot" || !strings.Contains(data, `"markCount":`) {
			t.Errorf("tab %d got %s %s", i+1, kind, data)
		}
	}
	if live.follows.Load() != 1 {
		t.Fatalf("two open tabs started %d followers, want 1", live.follows.Load())
	}

	// Emit a cluster problem and verify ageSec is included.
	live.emit <- struct {
		snap *model.ClusterSnapshot
		err  error
	}{err: errors.New("connection refused")}

	// Drain snapshot + problem on tab 1.
	gotProblem := false
	for range 3 {
		kind, data := readEvent(sc1)
		if kind == "problem" {
			var p model.Problem
			if err := json.Unmarshal([]byte(data), &p); err != nil {
				t.Fatal(err)
			}
			if p.Error != "connection refused" || p.AgeSec == nil {
				t.Fatalf("problem = %+v, want error and ageSec", p)
			}
			gotProblem = true
			break
		}
	}
	if !gotProblem {
		t.Fatal("tab 1 did not receive a problem event")
	}

	// Replay at t0 returns Ready; replay at t1 returns CrashLoopBackOff.
	for _, tc := range []struct {
		at   time.Time
		want string
	}{{t0, "Ready"}, {t1, "CrashLoopBackOff"}} {
		res, err := http.Get(ts.URL + "/api/replay?source=live&context=default&at=" + tc.at.Format(time.RFC3339Nano))
		if err != nil {
			t.Fatal(err)
		}
		var snap model.ClusterSnapshot
		_ = json.NewDecoder(res.Body).Decode(&snap)
		_ = res.Body.Close()
		if res.StatusCode != http.StatusOK || snap.Nodes[0].Pods[0].Status != tc.want {
			t.Errorf("replay at %s = %d %+v, want %s", tc.at, res.StatusCode, snap, tc.want)
		}
	}

	// Bad time and simulation replay return clear errors.
	for _, tc := range []struct {
		path string
		want int
	}{
		{"/api/replay?source=live&context=default&at=not-a-time", http.StatusBadRequest},
		{"/api/timeline?source=simulation&context=eks", http.StatusNotFound},
		{"/api/replay?source=simulation&context=eks&at=" + t0.Format(time.RFC3339), http.StatusNotFound},
	} {
		res, err := http.Get(ts.URL + tc.path)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		if res.StatusCode != tc.want {
			t.Errorf("GET %s = %d, want %d", tc.path, res.StatusCode, tc.want)
		}
	}

	// Closing both tabs tells the follower that nobody is looking.
	cancel1()
	cancel2()
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		states := live.watchedStates()
		if len(states) > 0 && !states[len(states)-1] {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	states := live.watchedStates()
	if len(states) == 0 || states[len(states)-1] {
		t.Errorf("watched states = %v, want false once every tab closes", states)
	}
}

func TestNobodyJoinsAStoppedServer(t *testing.T) {
	cluster := model.ContextInfo{ID: "default", Label: "default", Current: true}
	live := &fakeLive{contexts: []model.ContextInfo{cluster}, initial: sampleSnapshot(time.Now().UTC(), "Ready", model.PodModeReady, 0)}
	srv, stop := newTestServer(t, Config{Live: live, DefaultContext: cluster})
	ask := func(path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://localhost"+path, nil))
		return rec
	}
	if rec := ask("/api/snapshot?source=live&context=default"); rec.Code != http.StatusOK {
		t.Fatalf("GET /api/snapshot = %d %s", rec.Code, rec.Body)
	}
	stop()
	srv.Wait()
	for _, path := range []string{"/api/snapshot?source=live&context=default", "/api/stream?source=live&context=default"} {
		if rec := ask(path); !strings.Contains(rec.Body.String(), errStopping.Error()) {
			t.Errorf("GET %s after the end = %d %s, want %q", path, rec.Code, rec.Body, errStopping)
		}
	}
}

func TestRefusesUnknownHostsAndNames(t *testing.T) {
	srv, _ := newTestServer(t, Config{Live: &fakeLive{}, Hosts: []string{"culture.lan"}})
	cases := []struct {
		url  string
		want int
	}{
		{"http://localhost:7314/api/contexts", http.StatusOK},
		{"http://127.0.0.1:7314/api/contexts", http.StatusOK},
		{"http://[::1]:7314/api/contexts", http.StatusOK},
		{"http://Culture.lan/api/contexts", http.StatusOK},
		{"http://rebound.example:7314/api/contexts", http.StatusForbidden},
		{"http://localhost.rebound.example/api/contexts", http.StatusForbidden},
		{"http://localhost/api/logs?source=live&namespace=vault&pod=vault-1", http.StatusOK},
		{"http://localhost/api/logs?source=live&namespace=vault&pod=--help", http.StatusBadRequest},
		{"http://localhost/api/logs?source=live&namespace=vault&pod=..", http.StatusBadRequest},
		{"http://localhost/api/logs?source=live&namespace=vault&pod=vault-1&container=a%2Fb", http.StatusBadRequest},
		{"http://localhost/api/logs?source=live&namespace=vault", http.StatusBadRequest},
		{"http://localhost/api/events?source=live&kind=Pod&name=a,involvedObject.kind%3DSecret", http.StatusBadRequest},
		{"http://localhost/api/timeline?source=live", http.StatusNotFound},
	}
	for _, tc := range cases {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.url, nil))
		if rec.Code != tc.want {
			t.Errorf("GET %s = %d, want %d", tc.url, rec.Code, tc.want)
		}
	}
}
