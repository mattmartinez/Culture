package k8s

import (
	"testing"

	"github.com/mattmartinez/Culture/internal/model"
)

func TestParseCPUMilli(t *testing.T) {
	cases := []struct {
		in   string
		want int64
	}{
		{"0", 0},
		{"0n", 0},
		{"956710n", 1},
		{"2500000n", 3},
		{"500u", 1},
		{"1500u", 2},
		{"213m", 213},
		{"4", 4000},
		{"0.25", 250},
	}
	for _, tc := range cases {
		got, err := ParseCPUMilli(tc.in)
		if err != nil {
			t.Fatalf("ParseCPUMilli(%q) unexpected error: %v", tc.in, err)
		}
		if got != tc.want {
			t.Fatalf("ParseCPUMilli(%q) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestParseMemBytes(t *testing.T) {
	cases := []struct {
		in   string
		want int64
	}{
		{"0", 0},
		{"1024", 1024},
		{"1Ki", 1024},
		{"256Mi", 256 * 1024 * 1024},
		{"2Gi", 2 * 1024 * 1024 * 1024},
		{"500M", 500_000_000},
	}
	for _, tc := range cases {
		got, err := ParseMemBytes(tc.in)
		if err != nil {
			t.Fatalf("ParseMemBytes(%q) unexpected error: %v", tc.in, err)
		}
		if got != tc.want {
			t.Fatalf("ParseMemBytes(%q) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestBuildSnapshotClassificationAndMetrics(t *testing.T) {
	nodesJSON := []byte(`{
		"items": [
			{
				"metadata": {"name": "ip-10-42-17", "uid": "n1"},
				"status": {
					"allocatable": {"cpu": "4", "memory": "16Gi"},
					"conditions": [{"type": "Ready", "status": "True"}],
					"nodeInfo": {"kubeletVersion": "v1.31.2-eks"}
				}
			}
		]
	}`)

	podsJSON := []byte(`{
		"items": [
			{
				"metadata": {"name": "checkout-b6a48", "namespace": "payments", "uid": "p1"},
				"spec": {"nodeName": "ip-10-42-17"},
				"status": {
					"phase": "Running",
					"containerStatuses": [{
						"name": "app",
						"ready": false,
						"restartCount": 9,
						"state": {"waiting": {"reason": "CrashLoopBackOff"}},
						"lastState": {"terminated": {"exitCode": 137, "reason": "OOMKilled"}}
					}]
				}
			},
			{
				"metadata": {"name": "checkout-b800s", "namespace": "payments", "uid": "p2"},
				"spec": {"nodeName": "ip-10-42-17"},
				"status": {
					"phase": "Pending",
					"containerStatuses": [{
						"name": "app",
						"ready": false,
						"restartCount": 0,
						"state": {"waiting": {"reason": "ContainerCreating"}}
					}]
				}
			},
			{
				"metadata": {"name": "ingress-bkk2y", "namespace": "gateway", "uid": "p3"},
				"spec": {"nodeName": "ip-10-42-17"},
				"status": {
					"phase": "Running",
					"conditions": [{"type": "Ready", "status": "True"}],
					"containerStatuses": [{"name": "proxy", "ready": true, "restartCount": 0}]
				}
			},
			{
				"metadata": {"name": "cron-done-123", "namespace": "default", "uid": "p4"},
				"spec": {"nodeName": "ip-10-42-17"},
				"status": {"phase": "Succeeded"}
			}
		]
	}`)

	nodeMetricsJSON := []byte(`{
		"items": [{
			"metadata": {"name": "ip-10-42-17"},
			"usage": {"cpu": "2000m", "memory": "8Gi"}
		}]
	}`)

	podMetricsJSON := []byte(`{
		"items": [{
			"metadata": {"name": "ingress-bkk2y", "namespace": "gateway"},
			"containers": [{"name": "proxy", "usage": {"cpu": "553m", "memory": "145Mi"}}]
		}]
	}`)

	snap, err := BuildSnapshot("prod", "prod-us-east-1", nodesJSON, podsJSON, nodeMetricsJSON, podMetricsJSON)
	if err != nil {
		t.Fatalf("BuildSnapshot failed: %v", err)
	}

	if snap.NodeCount != 1 {
		t.Fatalf("NodeCount = %d, want 1", snap.NodeCount)
	}
	if snap.PodsTotal != 3 || snap.PodsReady != 1 || snap.NotReadyCount != 2 {
		t.Fatalf("counts = ready %d / total %d / notReady %d, want 1/3/2", snap.PodsReady, snap.PodsTotal, snap.NotReadyCount)
	}
	if snap.Distro != "EKS" {
		t.Fatalf("Distro = %q, want EKS", snap.Distro)
	}

	n := snap.Nodes[0]
	if !n.Ready || n.Status != "Ready" {
		t.Fatalf("node ready/status = %v/%q, want true/Ready", n.Ready, n.Status)
	}
	if n.CPUPercent == nil || *n.CPUPercent != 50 {
		t.Fatalf("node CPUPercent = %v, want 50", n.CPUPercent)
	}
	if n.MemPercent == nil || *n.MemPercent != 50 {
		t.Fatalf("node MemPercent = %v, want 50", n.MemPercent)
	}

	// Sorted: failing, starting, ready.
	if n.Pods[0].Mode != model.PodModeFailing || n.Pods[0].Status != "CrashLoopBackOff" || n.Pods[0].LastExit != "OOMKilled" || n.Pods[0].Restarts != 9 {
		t.Fatalf("failing pod mismatch: %+v", n.Pods[0])
	}
	if n.Pods[1].Mode != model.PodModeStarting || n.Pods[1].Status != "ContainerCreating" || n.Pods[1].CPUMilli != nil || n.Pods[1].MemBytes != nil {
		t.Fatalf("starting pod mismatch: %+v", n.Pods[1])
	}
	if n.Pods[2].Mode != model.PodModeReady || n.Pods[2].CPUMilli == nil || *n.Pods[2].CPUMilli != 553 {
		t.Fatalf("ready pod mismatch: %+v", n.Pods[2])
	}
}
