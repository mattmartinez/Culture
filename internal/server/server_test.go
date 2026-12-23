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
}

func (f *fakeLive) ListContexts(ctx context.Context) ([]model.ContextInfo, error) {
	return f.contexts, nil
}

func (f *fakeLive) FetchSnapshot(ctx context.Context, contextID string) (*model.ClusterSnapshot, error) {
	return f.snap, nil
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
	// Verify the reference selected failing pod from README.md and Culture.pdf.
	firstPod := snap.Nodes[0].Pods[0]
	if firstPod.Name != "checkout-b6a48" || firstPod.NS != "payments" || firstPod.Status != "CrashLoopBackOff" || firstPod.LastExit != "OOMKilled" || firstPod.Restarts != 9 {
		t.Fatalf("reference failing pod mismatch: %+v", firstPod)
	}
	if snap.Nodes[0].Name != "ip-10-42-17" {
		t.Fatalf("center node name = %q, want ip-10-42-17", snap.Nodes[0].Name)
	}
}

func TestHTTPContextsAndSnapshot(t *testing.T) {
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
			Nodes:       []model.NodeInfo{{ID: "n1", Name: "localhost", Ready: true, Status: "Ready"}},
		},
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

	req = httptest.NewRequest(http.MethodGet, "/api/snapshot?source=simulation&context=k3s", nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/snapshot status = %d", rec.Code)
	}
	var snap model.ClusterSnapshot
	if err := json.Unmarshal(rec.Body.Bytes(), &snap); err != nil {
		t.Fatalf("decode snapshot: %v", err)
	}
	if snap.ClusterName != "edge-lab" || snap.NodeCount != 3 {
		t.Fatalf("unexpected k3s snapshot: %+v", snap)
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
