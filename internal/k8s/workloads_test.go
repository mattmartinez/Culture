package k8s

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mattmartinez/Culture/internal/model"
)

func workload(t *testing.T, name, meta, spec, status string) kubeWorkload {
	t.Helper()
	return decode[kubeWorkload](t, fmt.Sprintf(`{"items":[{"metadata":{"name":%q,"namespace":"d"%s},
		"spec":{"template":{"metadata":{"labels":{"app":%q}},"spec":{"containers":[{"name":"app","image":"app:1","resources":{"requests":{"cpu":"100m","memory":"64Mi"}}}]}}%s},
		"status":{%s}}]}`, name, meta, name, spec, status))[0]
}

func ownedBy(kind, name string) string {
	return fmt.Sprintf(`,"ownerReferences":[{"kind":%q,"name":%q}]`, kind, name)
}

func labeled(key, value string) string { return fmt.Sprintf(`,"labels":{%q:%q}`, key, value) }

const (
	runs     = `"phase":"Running","conditions":[{"type":"Ready","status":"True"}]`
	starts   = `"phase":"Pending","containerStatuses":[{"name":"app","state":{"waiting":{"reason":"ContainerCreating"}}}]`
	crashes  = `"phase":"Running","containerStatuses":[{"name":"app","state":{"waiting":{"reason":"CrashLoopBackOff"}}}]`
	hasEnded = `"phase":"Failed"`
	replaces = `,"deletionTimestamp":"2026-12-24T09:00:20Z"`
)

func TestPodsKnowTheirWorkload(t *testing.T) {
	revision := func(n string) string { return `,"annotations":{"deployment.kubernetes.io/revision":"` + n + `"}` }
	objs := clusterObjects{
		deployments: []kubeWorkload{workload(t, "web", "", `,"replicas":4`, "")},
		replicaSets: []kubeWorkload{
			workload(t, "web-old", revision("9")+ownedBy("Deployment", "web")+labeled("pod-template-hash", "old"), "", ""),
			workload(t, "web-new", revision("10")+ownedBy("Deployment", "web")+labeled("pod-template-hash", "new"), "", ""),
			workload(t, "my-backend", "", `,"replicas":2`, ""),
			workload(t, "canary-5d9f8c", ownedBy("Rollout", "canary"), "", ""),
		},
		statefulSets: []kubeWorkload{workload(t, "db", "", `,"replicas":3`, `"updateRevision":"db-2"`)},
		daemonSets: []kubeWorkload{workload(t, "agent", `,"annotations":{"deprecated.daemonset.template.generation":"7"}`, "",
			`"desiredNumberScheduled":5`)},
		jobs: []kubeWorkload{workload(t, "backup-29960000", ownedBy("CronJob", "backup"), "", ""), workload(t, "migrate-2", "", "", "")},
	}
	cases := []struct {
		name, meta string
		want       string
	}{
		{"old copy", ownedBy("ReplicaSet", "web-old") + labeled("pod-template-hash", "old"), "Deployment web wants 4, outdated"},
		{"new copy", ownedBy("ReplicaSet", "web-new") + labeled("pod-template-hash", "new"), "Deployment web wants 4"},
		{"ReplicaSet without a Deployment", ownedBy("ReplicaSet", "my-backend"), "ReplicaSet my-backend wants 2"},
		{"ReplicaSet of another controller", ownedBy("ReplicaSet", "canary-5d9f8c"), "Rollout canary wants 0"},
		{"ReplicaSet that is not known yet", ownedBy("ReplicaSet", "shop-7f9c8d6b5") + labeled("pod-template-hash", "7f9c8d6b5"), "Deployment shop wants 0"},
		{"old member", ownedBy("StatefulSet", "db") + labeled("controller-revision-hash", "db-1"), "StatefulSet db wants 3, outdated"},
		{"new member", ownedBy("StatefulSet", "db") + labeled("controller-revision-hash", "db-2"), "StatefulSet db wants 3"},
		{"old daemon", ownedBy("DaemonSet", "agent") + labeled("pod-template-generation", "6"), "DaemonSet agent wants 5, outdated"},
		{"new daemon", ownedBy("DaemonSet", "agent") + labeled("pod-template-generation", "7"), "DaemonSet agent wants 5"},
		{"scheduled run", ownedBy("Job", "backup-29960000"), "CronJob backup wants 0"},
		{"job", ownedBy("Job", "migrate-2"), "Job migrate-2 wants 0"},
		{"static pod", ownedBy("Node", "n1"), "Node n1 wants 0"},
		{"standalone pod", "", "  wants 0"},
	}
	for _, tc := range cases {
		objs.pods = []kubePod{makePod(t, "p", tc.meta, `,"nodeName":"n1"`, runs)}
		pod := podNamed(t, buildSnapshot("c", "c", objs, testNow), "p")
		got := fmt.Sprintf("%s %s wants %d", pod.OwnerKind, pod.OwnerName, pod.Wanted)
		if pod.Outdated {
			got += ", outdated"
		}
		if got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestMissingPods(t *testing.T) {
	const oneNode = `{"items":[{"metadata":{"name":"n1"}}]}`
	refused := `"conditions":[{"type":"ReplicaFailure","status":"True","reason":"FailedCreate","lastTransitionTime":"2026-12-24T08:00:00Z",
		"message":"pods \"web-1-k9p27\" is forbidden: exceeded quota: compute, requested: pods=1, used: pods=2, limited: pods=2"}]`
	failed := func(reason string) string {
		return fmt.Sprintf(`"conditions":[{"type":"Failed","status":"True","reason":%q,"message":"Job ran out of time"}]`, reason)
	}
	webPod := func(name, meta, status string) kubePod {
		return makePod(t, name, ownedBy("ReplicaSet", "web-1")+meta, "", status)
	}
	member := func(name, status string) kubePod { return makePod(t, name, ownedBy("StatefulSet", "db"), "", status) }

	cases := []struct {
		name string
		objs clusterObjects
		want []string
	}{
		{"every copy exists", clusterObjects{
			replicaSets: []kubeWorkload{workload(t, "web-1", "", `,"replicas":2`, "")},
			pods:        []kubePod{webPod("a", "", runs), webPod("b", "", starts)},
		}, nil},
		{"a quota refuses one copy", clusterObjects{
			replicaSets: []kubeWorkload{workload(t, "web-1", "", `,"replicas":3`, refused)},
			pods:        []kubePod{webPod("a", "", runs), webPod("b", "", runs)},
		}, []string{"n1 ReplicaSet/d/web-1/0 Missing, exceeded quota: compute, requested: pods=1, used: pods=2, limited: pods=2"}},
		{"a refused copy counts although another one still shuts down", clusterObjects{
			replicaSets: []kubeWorkload{workload(t, "web-1", "", `,"replicas":1`, refused)},
			pods:        []kubePod{webPod("a", replaces, runs)},
		}, []string{"n1 ReplicaSet/d/web-1/0 Missing, exceeded quota: compute, requested: pods=1, used: pods=2, limited: pods=2"}},
		{"failed pods are no copies", clusterObjects{
			replicaSets: []kubeWorkload{workload(t, "web-1", "", `,"replicas":1`, "")},
			pods:        []kubePod{webPod("a", "", hasEnded)},
		}, []string{"n1 ReplicaSet/d/web-1/0 Missing"}},
		{"a workload on its way out", clusterObjects{
			replicaSets:  []kubeWorkload{workload(t, "web-1", replaces, `,"replicas":3`, "")},
			statefulSets: []kubeWorkload{workload(t, "db", replaces, `,"replicas":3`, "")},
			daemonSets:   []kubeWorkload{workload(t, "agent", replaces, "", `"desiredNumberScheduled":1`)},
			jobs:         []kubeWorkload{workload(t, "migrate", replaces, "", "")},
			deployments:  []kubeWorkload{workload(t, "web", replaces, "", "")},
		}, nil},
		{"a deployment that could not begin", clusterObjects{
			deployments: []kubeWorkload{workload(t, "web", "", `,"replicas":2`, `"conditions":[{"type":"Progressing","status":"False","reason":"ReplicaSetCreateError",
				"message":"Failed to create new replica set \"web-1\": replicasets.apps \"web-1\" is forbidden: exceeded quota: sets"}]`)},
		}, []string{"n1 Deployment/d/web/0 Missing, exceeded quota: sets", "n1 Deployment/d/web/1 Missing, exceeded quota: sets"}},
		{"a rollout that stops the old pod first", clusterObjects{
			deployments: []kubeWorkload{workload(t, "web", "", "", "")},
			replicaSets: []kubeWorkload{workload(t, "web-1", ownedBy("Deployment", "web"), `,"replicas":0`, "")},
			pods:        []kubePod{webPod("a", replaces, runs)},
		}, nil},
		{"replica sets that nobody may read", clusterObjects{
			deployments: []kubeWorkload{workload(t, "web", "", "", "")},
			missing:     []model.MissingSource{{Source: "replica sets", Reason: "forbidden"}},
		}, nil},
		{"a set that starts one member after the other", clusterObjects{
			statefulSets: []kubeWorkload{workload(t, "db", "", `,"replicas":3`, "")},
			pods:         []kubePod{member("db-0", runs), member("db-1", starts)},
		}, nil},
		{"a member that fails holds back the others", clusterObjects{
			statefulSets: []kubeWorkload{workload(t, "db", "", `,"replicas":3,"ordinals":{"start":5}`, "")},
			pods:         []kubePod{member("db-5", crashes)},
		}, []string{"n1 StatefulSet/d/db/6 db-6 Waits for db-5", "n1 StatefulSet/d/db/7 db-7 Waits for db-5"}},
		{"a member that can't be created holds back the others", clusterObjects{
			statefulSets: []kubeWorkload{workload(t, "db", "", `,"replicas":3`, "")},
			pods:         []kubePod{member("db-0", runs)},
		}, []string{"n1 StatefulSet/d/db/1 db-1 Missing", "n1 StatefulSet/d/db/2 db-2 Waits for db-1"}},
		{"a set that starts all members at once", clusterObjects{
			statefulSets: []kubeWorkload{workload(t, "db", "", `,"replicas":3,"podManagementPolicy":"Parallel"`, "")},
			pods:         []kubePod{member("db-1", starts)},
		}, []string{"n1 StatefulSet/d/db/0 db-0 Missing", "n1 StatefulSet/d/db/2 db-2 Missing"}},
		{"a job that ran out of time has no pod left", clusterObjects{
			jobs: []kubeWorkload{workload(t, "migrate", "", "", failed("DeadlineExceeded"))},
		}, []string{"n1 Job/d/migrate/0 DeadlineExceeded, Job ran out of time"}},
		{"a job that can't start", clusterObjects{
			jobs: []kubeWorkload{workload(t, "migrate", "", "", "")},
		}, []string{"n1 Job/d/migrate/0 Missing"}},
		{"jobs that need no pod", clusterObjects{
			jobs: []kubeWorkload{
				workload(t, "done", "", "", `"conditions":[{"type":"Complete","status":"True"}]`),
				workload(t, "paused", "", `,"suspend":true`, ""),
				workload(t, "failed-with-pod", "", "", failed("BackoffLimitExceeded")),
				workload(t, "backup-29960000", ownedBy("CronJob", "backup"), "", failed("DeadlineExceeded")),
			},
			pods: []kubePod{makePod(t, "x", ownedBy("Job", "failed-with-pod"), "", hasEnded)},
		}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.objs.nodes = decode[kubeNode](t, oneNode)
			if got := describeMissing((&absences{}).find(tc.objs, testNow)); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got  %q\nwant %q", got, tc.want)
			}
		})
	}
}

func describeMissing(pods []kubePod) (found []string) {
	for _, p := range pods {
		text := strings.Join(strings.Fields(p.Spec.NodeName+" "+strings.TrimPrefix(p.Metadata.UID, "missing:")+" "+p.Metadata.Name+" "+p.absence.status), " ")
		if p.absence.Reason != "" {
			text += ", " + p.absence.Reason
		}
		found = append(found, text)
	}
	return found
}

func TestMissingDaemonsAppearOnTheirNodes(t *testing.T) {
	nodes := decode[kubeNode](t, `{"items":[
		{"metadata":{"name":"control"},"spec":{"taints":[{"key":"node-role.kubernetes.io/control-plane","effect":"NoSchedule"}]}},
		{"metadata":{"name":"gpu","labels":{"disk":"fast"}},"spec":{"taints":[{"key":"gpu","value":"yes","effect":"NoExecute"},{"key":"node.kubernetes.io/disk-pressure","effect":"NoSchedule"}]}},
		{"metadata":{"name":"w1","labels":{"disk":"fast"}},"spec":{"taints":[{"key":"spot","effect":"PreferNoSchedule"}]}},
		{"metadata":{"name":"w2"}}
	]}`)
	wants := func(desired, current int) string {
		return fmt.Sprintf(`"desiredNumberScheduled":%d,"currentNumberScheduled":%d`, desired, current)
	}
	// The spec of the pods comes last in the helper, so these fields go beside the template instead.
	agent := func(podSpec, status string) kubeWorkload {
		return decode[kubeWorkload](t, `{"items":[{"metadata":{"name":"agent","namespace":"d"},"spec":{"template":{"spec":{`+podSpec+`}}},"status":{`+status+`}}]}`)[0]
	}
	on := func(node string) kubePod {
		return makePod(t, "agent-"+node, ownedBy("DaemonSet", "agent"), `,"nodeName":"`+node+`"`, runs)
	}

	for _, tc := range []struct {
		name string
		set  kubeWorkload
		pods []kubePod
		want []string
	}{
		{"nothing missing", agent("", wants(2, 2)), []kubePod{on("w1"), on("w2")}, nil},
		{"taints keep it off two nodes", agent("", wants(2, 1)), []kubePod{on("w1")}, []string{"w2 DaemonSet/d/agent/w2 Missing"}},
		{"it tolerates everything", agent(`"tolerations":[{"operator":"Exists"}]`, wants(4, 2)), []kubePod{on("w1"), on("w2")},
			[]string{"control DaemonSet/d/agent/control Missing", "gpu DaemonSet/d/agent/gpu Missing"}},
		{"it tolerates one taint", agent(`"tolerations":[{"key":"gpu","value":"yes","effect":"NoExecute"}]`, wants(3, 2)), []kubePod{on("w1"), on("w2")},
			[]string{"gpu DaemonSet/d/agent/gpu Missing"}},
		{"it tolerates another value", agent(`"tolerations":[{"key":"gpu","value":"no"}]`, wants(2, 1)), []kubePod{on("w1")}, []string{"w2 DaemonSet/d/agent/w2 Missing"}},
		{"it selects nodes", agent(`"nodeSelector":{"disk":"fast"}`, wants(1, 0)), nil, []string{"w1 DaemonSet/d/agent/w1 Missing"}},
		{"the nodes are not clear", agent("", wants(1, 0)), nil, []string{"DaemonSet/d/agent/0 Missing"}},
	} {
		objs := clusterObjects{nodes: nodes, daemonSets: []kubeWorkload{tc.set}, pods: tc.pods}
		if got := describeMissing((&absences{}).find(objs, testNow)); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestAPodIsMissingOnlyAfterAWhile(t *testing.T) {
	refusal := `"conditions":[{"type":"ReplicaFailure","status":"True","message":"no room"}]`
	a := absences{}
	look := func(second, wanted, existing int, status string) int {
		objs := clusterObjects{replicaSets: []kubeWorkload{workload(t, "web-1", "", fmt.Sprintf(`,"replicas":%d`, wanted), status)}}
		for i := range existing {
			objs.pods = append(objs.pods, makePod(t, fmt.Sprint("web-1-", i), ownedBy("ReplicaSet", "web-1"), "", runs))
		}
		return len(a.find(objs, testNow.Add(time.Duration(second)*time.Second)))
	}
	for _, step := range []struct {
		second, wanted, existing int
		status                   string
		want                     int
		why                      string
	}{
		{0, 3, 2, "", 1, "at the first look it may have been missing for long"},
		{1, 3, 3, "", 0, "it exists now"},
		{2, 9, 3, "", 0, "Kubernetes has just begun to create six"},
		{11, 9, 5, "", 0, "it makes progress"},
		{20, 9, 5, "", 0, "it stopped 9 seconds ago"},
		{21, 9, 5, "", 4, "it stopped 10 seconds ago"},
		{22, 9, 7, "", 2, "the rest is still missing"},
		{23, 9, 9, "", 0, "it is done"},
		{24, 9, 8, "", 0, "a new gap waits again"},
		{25, 9, 8, refusal, 1, "Kubernetes says why, so there is no doubt"},
	} {
		if got := look(step.second, step.wanted, step.existing, step.status); got != step.want {
			t.Errorf("after %d seconds %d of %d exist: %d missing, want %d, because %s", step.second, step.existing, step.wanted, got, step.want, step.why)
		}
	}
}

func TestMissingPodsInTheSnapshot(t *testing.T) {
	objs := clusterObjects{
		nodes: decode[kubeNode](t, readyNodes),
		pods: []kubePod{
			makePod(t, "traefik-1", `,"labels":{"app":"traefik"}`, `,"nodeName":"n1"`, runs),
			makePod(t, "cache-1", `,"labels":{"app":"cache"}`, `,"nodeName":"n1"`, runs),
			makePod(t, "web-1-a", ownedBy("ReplicaSet", "web-1"), `,"nodeName":"n1"`, runs),
		},
		deployments: []kubeWorkload{workload(t, "web", "", `,"replicas":2`, "")},
		replicaSets: []kubeWorkload{workload(t, "web-1", ownedBy("Deployment", "web"), `,"replicas":2`, "")},
		statefulSets: []kubeWorkload{
			decode[kubeWorkload](t, `{"items":[{"metadata":{"name":"traefik","namespace":"d"},"spec":{"replicas":1,"template":{
				"metadata":{"labels":{"app":"traefik"}},"spec":{"containers":[{"name":"app","env":[{"name":"CACHE","value":"http://cache:6379"}]}]}}}}]}`)[0],
		},
		services: decode[kubeService](t, `{"items":[
			{"metadata":{"name":"web","namespace":"d"},"spec":{"type":"ClusterIP","selector":{"app":"web-1"}}},
			{"metadata":{"name":"cache","namespace":"d"},"spec":{"type":"ClusterIP","selector":{"app":"cache"}}}]}`),
		ingresses: decode[kubeIngress](t, `{"items":[{"metadata":{"name":"web","namespace":"d"},"spec":{"rules":[{"host":"web.example","http":{"paths":[
			{"backend":{"service":{"name":"web"}}}]}}]}}]}`),
	}
	objs.pods = append(objs.pods, (&absences{}).find(objs, testNow)...)
	snap := buildSnapshot("c", "c", objs, testNow)
	if snap.PodsReady != 3 || snap.PodsTotal != 5 || snap.NotReadyCount != 2 || snap.NodeCount != 2 {
		t.Errorf("%d of %d ready, %d not ready on %d nodes; want 3 of 5, 2, 2", snap.PodsReady, snap.PodsTotal, snap.NotReadyCount, snap.NodeCount)
	}

	missing := podNamed(t, snap, "web")
	if missing.Mode != model.PodModeMissing || missing.NodeName != "unscheduled" || missing.OwnerKind != "Deployment" || missing.Wanted != 2 {
		t.Errorf("missing copy = %+v", missing)
	}
	if want := (model.Absence{CreatorKind: "ReplicaSet", CreatorName: "web-1"}); missing.Absence == nil || *missing.Absence != want {
		t.Errorf("absence = %+v, want %+v", missing.Absence, want)
	}
	if len(missing.Containers) != 1 || missing.Containers[0].State != "Missing" || *missing.CPURequestMilli != 100 {
		t.Errorf("the missing copy has the containers %+v", missing.Containers)
	}
	for _, n := range snap.Nodes {
		if n.ReqCPUMilli != 0 {
			t.Errorf("%s reserves %dm for pods that do not exist", n.Name, n.ReqCPUMilli)
		}
	}
	// The path to a missing copy still shows. A missing gateway serves nothing and calls no service.
	if len(snap.Edges) != 1 || snap.Edges[0].FromPodID != "pod:d/traefik-1" || snap.Edges[0].ToPodID != missing.ID {
		t.Errorf("veins = %+v, want one from the running gateway to the missing copy", snap.Edges)
	}
}
