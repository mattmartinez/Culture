package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mattmartinez/Culture/internal/model"
	"github.com/mattmartinez/Culture/internal/sim"
)

type fakeLive struct {
	contexts []model.ContextInfo
	snap     *model.ClusterSnapshot
	events   []model.EventInfo
	logs     []string
}

func (f *fakeLive) ListContexts(ctx context.Context) ([]model.ContextInfo, error) {
	return f.contexts, nil
}

func (f *fakeLive) FetchSnapshot(ctx context.Context, contextID string) (*model.ClusterSnapshot, error) {
	return f.snap, nil
}

func (f *fakeLive) FetchEvents(ctx context.Context, contextID, namespace, kind, name string) ([]model.EventInfo, error) {
	return f.events, nil
}

func (f *fakeLive) FetchLogs(ctx context.Context, contextID, namespace, pod, container string, tailLines int) ([]string, error) {
	return f.logs, nil
}

func (f *fakeLive) WatchChanges(ctx context.Context, contextID string, onChange func()) {
	<-ctx.Done()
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
	cpu := 25
	mem := 40
	live := &fakeLive{
		contexts: []model.ContextInfo{{ID: "default", Label: "default", Cluster: "default", Current: true}},
		snap: &model.ClusterSnapshot{
			Source:      "live",
			ContextID:   "default",
			ClusterName: "default",
			NodeCount:   1,
			PodsReady:   2,
			PodsTotal:   2,
			UpdatedAt:   time.Now().UTC(),
			Nodes:       []model.NodeInfo{{ID: "n1", Name: "localhost", Ready: true, Status: "Ready", CPUPercent: &cpu, MemPercent: &mem}},
		},
		events: []model.EventInfo{{Type: "Normal", Reason: "Started", Message: "Container started", Count: 1, AgeSec: 30}},
		logs:   []string{"line 1", "line 2"},
	}

	srv := New(Config{Live: live})

	req := httptest.NewRequest(http.MethodGet, "/api/contexts", nil)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/contexts status = %d", rec.Code)
	}
	var boot model.BootstrapPayload
	if err := json.Unmarshal(rec.Body.Bytes(), &boot); err != nil {
		t.Fatalf("decode bootstrap: %v", err)
	}
	if boot.DefaultMode != "live" || len(boot.Live) != 1 || len(boot.Simulation) != 4 {
		t.Fatalf("unexpected bootstrap payload: %+v", boot)
	}

	// Verify live snapshot records rolling history.
	for i := 0; i < 2; i++ {
		req = httptest.NewRequest(http.MethodGet, "/api/snapshot?source=live&context=default", nil)
		rec = httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/snapshot status = %d", rec.Code)
		}
	}
	var liveSnap model.ClusterSnapshot
	if err := json.Unmarshal(rec.Body.Bytes(), &liveSnap); err != nil {
		t.Fatalf("decode live snapshot: %v", err)
	}
	if len(liveSnap.Nodes[0].CPUHistory) != 2 {
		t.Fatalf("expected 2 rolling CPU samples, got %v", liveSnap.Nodes[0].CPUHistory)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/events?source=live&context=default&namespace=vault&kind=Pod&name=vault-1", nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Container started") {
		t.Fatalf("GET /api/events failed: %d %s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodGet, "/api/logs?source=live&context=default&namespace=vault&pod=vault-1&tail=20", nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "line 2") {
		t.Fatalf("GET /api/logs failed: %d %s", rec.Code, rec.Body.String())
	}
}

func TestSSEStreamEmitsInitialSnapshot(t *testing.T) {
	srv := New(Config{})
	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest(http.MethodGet, "/api/stream?source=simulation&context=eks", nil).WithContext(ctx)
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
