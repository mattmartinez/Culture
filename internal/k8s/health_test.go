package k8s

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/mattmartinez/Culture/internal/model"
)

const readyNodes = `{"items":[
	{"metadata":{"name":"n1"},"status":{"conditions":[{"type":"Ready","status":"True"}]}},
	{"metadata":{"name":"n2"},"status":{"conditions":[{"type":"Ready","status":"True"}]}}
]}`

func ago(d time.Duration) string {
	return testNow.Add(-d).Format(time.RFC3339)
}

func condition(name, status string, since time.Duration) string {
	return fmt.Sprintf(`{"type":%q,"status":%q,"lastTransitionTime":%q}`, name, status, ago(since))
}

func makePod(t *testing.T, name, meta, spec, status string) kubePod {
	t.Helper()
	raw := fmt.Sprintf(`{"metadata":{"name":%q,"namespace":"d"%s},"spec":{"containers":[{"name":"app"}]%s},"status":{%s}}`, name, meta, spec, status)
	var p kubePod
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		t.Fatalf("pod %s: %v", name, err)
	}
	return p
}

func TestClassifyPod(t *testing.T) {
	created := func(d time.Duration) string { return fmt.Sprintf(`,"creationTimestamp":%q`, ago(d)) }
	deleted := func(deadline time.Duration) string {
		return created(48*time.Hour) + fmt.Sprintf(`,"deletionTimestamp":%q`, ago(deadline))
	}
	running := func(ready string, since time.Duration, state string) string {
		return `"phase":"Running","conditions":[` + condition("Ready", ready, since) + `],"containerStatuses":[{"name":"app","ready":` +
			map[string]string{"True": "true", "False": "false"}[ready] + `,"state":` + state + `}]`
	}
	waiting := func(reason string) string {
		return fmt.Sprintf(`"phase":"Pending","conditions":[%s],"containerStatuses":[{"name":"app","state":{"waiting":{"reason":%q}}}]`,
			condition("PodScheduled", "True", time.Minute), reason)
	}
	unscheduled := func(reason string) string {
		return fmt.Sprintf(`"phase":"Pending","conditions":[{"type":"PodScheduled","status":"False","reason":%q}]`, reason)
	}

	cases := []struct {
		name, meta, status string
		mode               model.PodMode
		want, lastExit     string
	}{
		{"ready", created(time.Hour), running("True", time.Hour, `{"running":{}}`), model.PodModeReady, "Ready", ""},
		{"old copy of a rollout", deleted(-20 * time.Second), running("False", 0, `{"terminated":{"exitCode":143,"reason":"Error"}}`), model.PodModeTerminating, "Terminating", "Exit 143"},
		{"past its deletion deadline", deleted(time.Hour), running("False", time.Hour, `{"running":{}}`), model.PodModeFailing, "Stuck terminating", ""},
		{"crash loop", created(time.Hour), running("False", time.Minute, `{"waiting":{"reason":"CrashLoopBackOff"}}`), model.PodModeFailing, "CrashLoopBackOff", ""},
		{"image never pulled", created(time.Minute), waiting("ImagePullBackOff"), model.PodModeFailing, "ImagePullBackOff", ""},
		{"creating", created(time.Minute), waiting("ContainerCreating"), model.PodModeStarting, "ContainerCreating", ""},
		{"creating after a long wait for a node", created(6 * time.Hour), waiting("ContainerCreating"), model.PodModeStarting, "ContainerCreating", ""},
		{"no room on any node", created(6 * time.Hour), unscheduled("Unschedulable"), model.PodModeFailing, "Stuck: Unschedulable", ""},
		{"held back on purpose", created(6 * time.Hour), unscheduled("SchedulingGated"), model.PodModeStarting, "SchedulingGated", ""},
		{"failing its readiness probe for hours", created(48 * time.Hour), running("False", 6*time.Hour, `{"running":{}}`), model.PodModeFailing, "Stuck: NotReady", ""},
		{"failing its readiness probe for a minute", created(48 * time.Hour), running("False", time.Minute, `{"running":{}}`), model.PodModeStarting, "NotReady", ""},
		{"evicted", created(time.Hour), `"phase":"Failed","reason":"Evicted"`, model.PodModeFailing, "Evicted", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := classifyPod(makePod(t, "app", tc.meta, `,"nodeName":"n1"`, tc.status), testNow)
			if got.mode != tc.mode || got.status != tc.want || got.lastExit != tc.lastExit {
				t.Fatalf("got mode %d, status %q, last exit %q; want %d, %q, %q", got.mode, got.status, got.lastExit, tc.mode, tc.want, tc.lastExit)
			}
		})
	}
}

func TestRestartsCountLikeKubectl(t *testing.T) {
	containers := func(initialized string) string {
		ended := func(d time.Duration) string {
			return fmt.Sprintf(`"lastState":{"terminated":{"exitCode":1,"reason":"Error","finishedAt":%q}}`, ago(d))
		}
		return `"phase":"Running","conditions":[` + condition("Initialized", initialized, time.Hour) + `],
			"initContainerStatuses":[
				{"name":"migrate","restartCount":3,` + ended(time.Minute) + `},
				{"name":"proxy","restartCount":2,` + ended(3*time.Hour) + `}],
			"containerStatuses":[{"name":"app","restartCount":6,` + ended(5*time.Hour) + `}]`
	}
	spec := `,"initContainers":[{"name":"migrate"},{"name":"proxy","restartPolicy":"Always"}]`

	for _, tc := range []struct {
		initialized string
		restarts    int
		last        time.Duration
	}{
		{"True", 8, 3 * time.Hour},
		{"False", 5, time.Minute},
	} {
		got := classifyPod(makePod(t, "app", "", spec, containers(tc.initialized)), testNow)
		if got.restarts != tc.restarts || !got.lastRestartAt.Equal(testNow.Add(-tc.last)) {
			t.Errorf("Initialized=%s: got %d restarts, last at %s; want %d, %s ago", tc.initialized, got.restarts, got.lastRestartAt, tc.restarts, tc.last)
		}
	}
}

func TestFailedPodLeavesOnceItsWorkIsDone(t *testing.T) {
	owned := func(kind, name string, created time.Duration) string {
		return fmt.Sprintf(`,"creationTimestamp":%q,"ownerReferences":[{"kind":%q,"name":%q}]`, ago(created), kind, name)
	}
	failed := func(since time.Duration) string {
		return `"phase":"Failed","reason":"Evicted","conditions":[` + condition("Ready", "False", since) + `]`
	}
	ready := `"phase":"Running","conditions":[{"type":"Ready","status":"True"}]`
	onNode := func(name string) string { return fmt.Sprintf(`,"nodeName":%q`, name) }

	cases := []struct {
		name   string
		failed kubePod
		other  kubePod
		shown  bool
	}{
		{"a new copy is ready",
			makePod(t, "old", owned("ReplicaSet", "api-5d9f8c7b6d", 5*time.Hour), onNode("n1"), failed(time.Minute)),
			makePod(t, "new", owned("ReplicaSet", "api-5d9f8c7b6d", time.Minute), onNode("n1"), ready), false},
		{"the new copy is not ready yet",
			makePod(t, "old", owned("ReplicaSet", "api-5d9f8c7b6d", 5*time.Hour), onNode("n1"), failed(time.Minute)),
			makePod(t, "new", owned("ReplicaSet", "api-5d9f8c7b6d", time.Minute), onNode("n1"), `"phase":"Pending"`), true},
		{"new copies keep failing beside an old one",
			makePod(t, "new", owned("ReplicaSet", "api-5d9f8c7b6d", 2*time.Minute), onNode("n1"), failed(time.Minute)),
			makePod(t, "old", owned("ReplicaSet", "api-5d9f8c7b6d", 5*time.Hour), onNode("n1"), ready), true},
		{"it failed long ago beside an equally old copy",
			makePod(t, "a", owned("ReplicaSet", "api-5d9f8c7b6d", 5*time.Hour), onNode("n1"), failed(time.Hour)),
			makePod(t, "b", owned("ReplicaSet", "api-5d9f8c7b6d", 5*time.Hour), onNode("n1"), ready), false},
		{"another node has a ready daemon",
			makePod(t, "a", owned("DaemonSet", "agent", 5*time.Hour), onNode("n1"), failed(time.Hour)),
			makePod(t, "b", owned("DaemonSet", "agent", time.Hour), onNode("n2"), ready), true},
		{"another member of the set is ready",
			makePod(t, "db-1", owned("StatefulSet", "db", 5*time.Hour), onNode("n1"), failed(time.Hour)),
			makePod(t, "db-0", owned("StatefulSet", "db", time.Hour), onNode("n1"), ready), true},
		{"a later scheduled run succeeded",
			makePod(t, "a", owned("Job", "backup-29960000", 72*time.Hour), onNode("n1"), failed(71*time.Hour)),
			makePod(t, "b", owned("Job", "backup-29964000", time.Hour), onNode("n1"), `"phase":"Succeeded"`), false},
		{"only an earlier scheduled run succeeded",
			makePod(t, "b", owned("Job", "backup-29964000", time.Hour), onNode("n1"), failed(time.Hour)),
			makePod(t, "a", owned("Job", "backup-29960000", 72*time.Hour), onNode("n1"), `"phase":"Succeeded"`), true},
		{"the retry is still running",
			makePod(t, "a", owned("Job", "backup-29964000", time.Hour), onNode("n1"), failed(time.Hour)),
			makePod(t, "b", owned("Job", "backup-29964000", time.Minute), onNode("n1"), ready), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			snap := buildSnapshot("c", "c", clusterObjects{nodes: decode[kubeNode](t, readyNodes), pods: []kubePod{tc.failed, tc.other}}, testNow)
			shown := false
			for _, n := range snap.Nodes {
				for _, p := range n.Pods {
					shown = shown || p.Name == tc.failed.Metadata.Name
				}
			}
			if shown != tc.shown {
				t.Fatalf("failed pod shown = %v, want %v", shown, tc.shown)
			}
		})
	}
}

func TestTerminatingPodsStayOutOfTheCounts(t *testing.T) {
	leaving := makePod(t, "old", fmt.Sprintf(`,"deletionTimestamp":%q`, ago(-time.Second)), `,"nodeName":"n1"`, `"phase":"Running"`)
	ready := makePod(t, "new", "", `,"nodeName":"n1"`, `"phase":"Running","conditions":[{"type":"Ready","status":"True"}]`)
	snap := buildSnapshot("c", "c", clusterObjects{nodes: decode[kubeNode](t, readyNodes), pods: []kubePod{leaving, ready}}, testNow)
	node := snap.Nodes[0]
	if snap.PodsReady != 1 || snap.PodsTotal != 1 || snap.NotReadyCount != 0 || node.PodsTotal != 1 {
		t.Fatalf("cluster %d of %d ready and %d not ready, node total %d; want 1 of 1, 0, 1", snap.PodsReady, snap.PodsTotal, snap.NotReadyCount, node.PodsTotal)
	}
	if len(node.Pods) != 2 {
		t.Fatalf("node has %d pods, want both", len(node.Pods))
	}
}

func TestNodeWarnings(t *testing.T) {
	nodes := decode[kubeNode](t, `{"items":[{"metadata":{"name":"n1"},"status":{"conditions":[
		{"type":"MemoryPressure","status":"True"},{"type":"DiskPressure","status":"True"},{"type":"PIDPressure","status":"False"},{"type":"Ready","status":"True"}
	]}}]}`)
	node := buildSnapshot("c", "c", clusterObjects{nodes: nodes}, testNow).Nodes[0]
	if !node.Ready || fmt.Sprint(node.Warnings) != "[DiskPressure MemoryPressure]" {
		t.Fatalf("ready = %v, warnings = %v", node.Ready, node.Warnings)
	}
}

func TestIdleLoadBalancerHelperIsSkipped(t *testing.T) {
	helper := makePod(t, "svclb-dns-1a2b3c4d-x7k2p",
		`,"labels":{"svccontroller.k3s.cattle.io/svcname":"dns","svccontroller.k3s.cattle.io/svcnamespace":"d"}`, "", `"phase":"Pending"`)
	for address, shown := range map[string]bool{"10.0.0.53": false, "": true} {
		services := decode[kubeService](t, fmt.Sprintf(
			`{"items":[{"metadata":{"name":"dns","namespace":"d"},"spec":{"type":"LoadBalancer"},"status":{"loadBalancer":{"ingress":[{"ip":%q}]}}}]}`, address))
		snap := buildSnapshot("c", "c", clusterObjects{nodes: decode[kubeNode](t, readyNodes), pods: []kubePod{helper}, services: services}, testNow)
		if got := snap.PodsTotal == 1; got != shown {
			t.Errorf("address %q: helper shown = %v, want %v", address, got, shown)
		}
	}
}

func TestRunsOfAContainer(t *testing.T) {
	const first = `{"terminated":{"exitCode":1,"reason":"Error","finishedAt":"2026-12-24T08:00:00Z","containerID":"a"}}`
	const second = `{"terminated":{"exitCode":137,"reason":"OOMKilled","finishedAt":"2026-12-24T08:30:00Z","containerID":"b"}}`
	for _, tc := range []struct {
		name, state, lastState string
		last, earlier          string
	}{
		{"first run", `{"running":{}}`, `{}`, "", ""},
		{"runs again after a crash", `{"running":{}}`, first, "", "Error"},
		{"waits to restart", `{"waiting":{"reason":"CrashLoopBackOff"}}`, second, "OOMKilled", ""},
		{"has just ended", second, first, "OOMKilled", "Error"},
		{"has not started", `{"waiting":{"reason":"ContainerCreating"}}`, `{}`, "", ""},
	} {
		pods := decode[kubePod](t, `{"items":[{"status":{"containerStatuses":[{"name":"app","state":`+tc.state+`,"lastState":`+tc.lastState+`}]}}]}`)
		last, earlier := describeRuns(pods[0].Status.ContainerStatuses[0])
		reason := func(end *model.RunEnd) string {
			if end == nil {
				return ""
			}
			return end.Reason
		}
		if reason(last) != tc.last || reason(earlier) != tc.earlier {
			t.Errorf("%s: last run ended with %q and the earlier one with %q, want %q and %q", tc.name, reason(last), reason(earlier), tc.last, tc.earlier)
		}
	}
}

func TestSetupContainersAreListedUntilTheyFinish(t *testing.T) {
	for initialized, want := range map[string]int{"False": 2, "True": 1} {
		pods := decode[kubePod](t, `{"items":[{"metadata":{"name":"p","namespace":"d"},
			"spec":{"nodeName":"n1","initContainers":[{"name":"migrate","resources":{"requests":{"cpu":"2"}}}],"containers":[{"name":"app","resources":{"requests":{"cpu":"1"}}}]},
			"status":{"phase":"Pending","conditions":[{"type":"Initialized","status":"`+initialized+`"}],
				"initContainerStatuses":[{"name":"migrate","state":{"waiting":{"reason":"CrashLoopBackOff"}},"lastState":{"terminated":{"exitCode":3,"reason":"Error"}}}]}}]}`)
		pod := describePod(pods[0], usage{}, testNow)
		if len(pod.Containers) != want || pod.ContainerCount != 1 || *pod.CPURequestMilli != 1000 {
			t.Errorf("Initialized=%s: listed %d containers, counted %d with %dm CPU; want %d listed, 1 counted with 1000m",
				initialized, len(pod.Containers), pod.ContainerCount, *pod.CPURequestMilli, want)
		}
	}
}
