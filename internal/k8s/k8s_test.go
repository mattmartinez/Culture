package k8s

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/mattmartinez/Culture/internal/model"
)

var testNow = time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)

func decode[T any](t *testing.T, raw string) []T {
	t.Helper()
	var list kubeList[T]
	if err := json.Unmarshal([]byte(raw), &list); err != nil {
		t.Fatalf("decode %.60s: %v", raw, err)
	}
	return list.Items
}

func podNamed(t *testing.T, snap *model.ClusterSnapshot, name string) model.PodInfo {
	t.Helper()
	for _, n := range snap.Nodes {
		for _, p := range n.Pods {
			if p.Name == name {
				return p
			}
		}
	}
	t.Fatalf("pod %q is not in the snapshot", name)
	return model.PodInfo{}
}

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
	nodesJSON := `{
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
	}`

	podsJSON := `{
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
	}`

	nodeMetricsJSON := `{
		"items": [{
			"metadata": {"name": "ip-10-42-17"},
			"usage": {"cpu": "2000m", "memory": "8Gi"}
		}]
	}`

	podMetricsJSON := `{
		"items": [{
			"metadata": {"name": "ingress-bkk2y", "namespace": "gateway"},
			"containers": [{"name": "proxy", "usage": {"cpu": "553m", "memory": "145Mi"}}]
		}]
	}`

	snap := buildSnapshot("prod", "prod-us-east-1", clusterObjects{
		nodes:       decode[kubeNode](t, nodesJSON),
		pods:        decode[kubePod](t, podsJSON),
		nodeMetrics: decode[kubeNodeMetrics](t, nodeMetricsJSON),
		podMetrics:  decode[kubePodMetrics](t, podMetricsJSON),
	}, testNow)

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

	failing := podNamed(t, snap, "checkout-b6a48")
	if failing.Mode != model.PodModeFailing || failing.Status != "CrashLoopBackOff" || failing.LastExit != "OOMKilled" || failing.Restarts != 9 {
		t.Fatalf("failing pod mismatch: %+v", failing)
	}
	starting := podNamed(t, snap, "checkout-b800s")
	if starting.Mode != model.PodModeStarting || starting.Status != "ContainerCreating" || starting.CPUMilli != nil || starting.MemBytes != nil {
		t.Fatalf("starting pod mismatch: %+v", starting)
	}
	ready := podNamed(t, snap, "ingress-bkk2y")
	if ready.Mode != model.PodModeReady || ready.CPUMilli == nil || *ready.CPUMilli != 553 {
		t.Fatalf("ready pod mismatch: %+v", ready)
	}
}

func TestTopologyExtraction(t *testing.T) {
	nodesJSON := `{"items":[{"metadata":{"name":"k3s-01","uid":"n1"},"status":{"conditions":[{"type":"Ready","status":"True"}]}}]}`
	podsJSON := `{"items":[
		{"metadata":{"name":"traefik-abc12-xyz99","namespace":"kube-system","uid":"p-traefik","labels":{"app":"traefik"},"ownerReferences":[{"kind":"ReplicaSet","name":"traefik-abc12345"}]},"spec":{"nodeName":"k3s-01","containers":[{"name":"traefik","image":"traefik:3.8","ports":[{"containerPort":8000}]}]},"status":{"phase":"Running","conditions":[{"type":"Ready","status":"True"}]}},
		{"metadata":{"name":"speaker-rnw8h","namespace":"metallb-system","uid":"p-speaker","labels":{"app":"metallb"}},"spec":{"nodeName":"k3s-01","containers":[{"name":"speaker","image":"speaker:v0.16"}]},"status":{"phase":"Running","conditions":[{"type":"Ready","status":"True"}]}},
		{"metadata":{"name":"cert-manager-5946b9c5d-h529g","namespace":"cert-manager","uid":"p-cm","labels":{"app":"cert-manager"}},"spec":{"nodeName":"k3s-01","containers":[{"name":"cert-manager","image":"cm:v1.22"}]},"status":{"phase":"Running","conditions":[{"type":"Ready","status":"True"}]}},
		{"metadata":{"name":"local-path-provisioner-9669574b5-j58zk","namespace":"kube-system","uid":"p-lpp","labels":{"app":"lpp"}},"spec":{"nodeName":"k3s-01","containers":[{"name":"lpp","image":"lpp:v0.0.38"}]},"status":{"phase":"Running","conditions":[{"type":"Ready","status":"True"}]}},
		{"metadata":{"name":"vault-9f758997d-qk45l","namespace":"vault","uid":"p-vault","labels":{"app":"vault","pod-template-hash":"9f758997d"},"ownerReferences":[{"kind":"ReplicaSet","name":"vault-9f758997d"}]},"spec":{"nodeName":"k3s-01","volumes":[{"name":"data","persistentVolumeClaim":{"claimName":"vault-data"}}],"containers":[{"name":"vault","image":"bluehelix-vault:v1","resources":{"requests":{"cpu":"50m","memory":"128Mi"},"limits":{"cpu":"500m","memory":"512Mi"}}}]},"status":{"phase":"Running","conditions":[{"type":"Ready","status":"True"}]}}
	]}`

	snap := buildSnapshot("default", "default", clusterObjects{
		nodes: decode[kubeNode](t, nodesJSON),
		pods:  decode[kubePod](t, podsJSON),
		services: decode[kubeService](t, `{"items":[
			{"metadata":{"name":"traefik","namespace":"kube-system"},"spec":{"type":"LoadBalancer","selector":{"app":"traefik"},"ports":[{"port":80,"protocol":"TCP"}]},"status":{"loadBalancer":{"ingress":[{"ip":"10.23.20.240"}]}}},
			{"metadata":{"name":"vault","namespace":"vault"},"spec":{"type":"ClusterIP","clusterIP":"10.43.196.169","selector":{"app":"vault"},"ports":[{"port":80,"protocol":"TCP"}]}}
		]}`),
		ingresses: decode[kubeIngress](t, `{"items":[
			{"metadata":{"name":"vault","namespace":"vault"},"spec":{"ingressClassName":"traefik","tls":[{"hosts":["vault.lan"],"secretName":"vault-tls"}],"rules":[{"host":"vault.lan","http":{"paths":[{"backend":{"service":{"name":"vault"}}}]}}]}}
		]}`),
		volumeClaims: decode[kubePVC](t, `{"items":[
			{"metadata":{"name":"vault-data","namespace":"vault"},"spec":{"storageClassName":"local-path"},"status":{"capacity":{"storage":"1Gi"}}}
		]}`),
		certificates: decode[kubeCert](t, `{"items":[
			{"metadata":{"name":"vault-tls","namespace":"vault"},"spec":{"secretName":"vault-tls"},"status":{"conditions":[{"type":"Ready","status":"True"}]}}
		]}`),
	}, testNow)

	kinds := make(map[string]bool)
	for _, e := range snap.Edges {
		kinds[e.Kind+":"+e.Label] = true
	}
	for _, want := range []string{
		"ingress:vault.lan",
		"loadbalancer:10.23.20.240",
		"tls:vault-tls",
		"storage:vault-data · 1Gi",
	} {
		if !kinds[want] {
			t.Fatalf("missing expected edge %q; got %+v", want, snap.Edges)
		}
	}

	vaultPod := podNamed(t, snap, "vault-9f758997d-qk45l")
	if vaultPod.ShortName != "vault" || vaultPod.OwnerKind != "Deployment" || vaultPod.OwnerName != "vault" {
		t.Fatalf("unexpected vault owner/shortName: %+v", vaultPod)
	}
	if !vaultPod.HasIngress || !vaultPod.HasStorage || vaultPod.CPULimitMilli == nil || *vaultPod.CPULimitMilli != 500 {
		t.Fatalf("unexpected vault cues/limits: %+v", vaultPod)
	}
}
