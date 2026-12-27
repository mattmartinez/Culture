package sim

import (
	"slices"
	"strings"
	"testing"

	"github.com/mattmartinez/Culture/internal/model"
)

func snapshotOf(t *testing.T, contextID string) (*model.ClusterSnapshot, map[string]*model.PodInfo) {
	t.Helper()
	snap, err := Snapshot(contextID)
	if err != nil {
		t.Fatal(err)
	}
	pods := make(map[string]*model.PodInfo)
	for _, p := range allPods(snap) {
		pods[p.ID] = p
	}
	return snap, pods
}

func TestScenesAreConsistent(t *testing.T) {
	for _, scene := range Contexts() {
		snap, pods := snapshotOf(t, scene.ID)
		ready := 0
		for _, p := range pods {
			if p.Mode == model.PodModeReady {
				ready++
			}
			if p.Wanted < 1 && p.OwnerKind != "CronJob" {
				t.Errorf("%s: %s does not tell how many copies %s wants", scene.ID, p.Name, p.OwnerName)
			}
		}
		// Two pods with one ID would leave fewer pods than the scene counts.
		if snap.PodsTotal != len(pods) || snap.PodsReady != ready || snap.NotReadyCount != len(pods)-ready {
			t.Errorf("%s: counts %d of %d ready and %d not, want %d of %d", scene.ID, snap.PodsReady, snap.PodsTotal, snap.NotReadyCount, ready, len(pods))
		}
		for _, e := range snap.Edges {
			isJob := slices.ContainsFunc(snap.CronJobs, func(j model.CronJobInfo) bool { return j.ID == e.FromPodID })
			if pods[e.ToPodID] == nil || (pods[e.FromPodID] == nil && !isJob) {
				t.Errorf("%s: the %s edge from %s to %s has a loose end", scene.ID, e.Kind, e.FromPodID, e.ToPodID)
			}
		}
		if len(snap.CronJobs) < 2 {
			t.Errorf("%s has %d scheduled jobs, want at least 2", scene.ID, len(snap.CronJobs))
		}
		for _, job := range snap.CronJobs {
			if len(job.Runs) > 0 && len(Events("CronJob", job.Name)) == 0 {
				t.Errorf("%s: scheduled job %s has runs but no events", scene.ID, job.Name)
			}
		}
	}
}

func TestSceneWithARollout(t *testing.T) {
	_, pods := snapshotOf(t, "k3s")
	var young *model.PodInfo
	for _, p := range pods {
		if p.Mode == model.PodModeStarting {
			young = p
		}
	}
	old := 0
	for _, p := range pods {
		if p.OwnerName == young.OwnerName && p.NodeName == young.NodeName && p.Outdated {
			old++
		}
	}
	if young.Outdated || old != 1 {
		t.Errorf("%d old pods stand beside the new pod of %s, want 1", old, young.OwnerName)
	}
}

func TestScenesWithMissingPods(t *testing.T) {
	for _, tc := range []struct {
		context, owner, node string
		count                int
	}{
		{"rke2", "otel", "rke2-05", 1},
		{"k8s", "search", "unscheduled", 2},
	} {
		_, pods := snapshotOf(t, tc.context)
		existing, missing, wanted := 0, 0, 0
		for _, p := range pods {
			if p.OwnerName != tc.owner {
				continue
			}
			wanted = p.Wanted
			if p.Mode != model.PodModeMissing {
				existing++
				continue
			}
			missing++
			if p.NodeName != tc.node {
				t.Errorf("%s: %s is missing on %s, want %s", tc.context, tc.owner, p.NodeName, tc.node)
			}
			events := Events(p.Absence.CreatorKind, p.Absence.CreatorName)
			if len(events) == 0 || !strings.HasSuffix(events[0].Message, "is forbidden: "+refusals[tc.owner]) {
				t.Errorf("%s: the events of %s don't tell why it lacks a pod: %+v", tc.context, tc.owner, events)
			}
		}
		if missing != tc.count || existing+missing != wanted {
			t.Errorf("%s: %s has %d pods and lacks %d of %d, want %d missing", tc.context, tc.owner, existing, missing, wanted, tc.count)
		}
	}
}

func TestScheduledJobsOfTheScenes(t *testing.T) {
	want := map[string]string{
		"settlement":      "Succeeded",
		"catalog-index":   "Succeeded",
		"sensor-sync":     "Running",
		"disk-cleanup":    "Succeeded",
		"session-cleanup": "Succeeded",
		"invoice-export":  "BackoffLimitExceeded",
		"log-rollup":      "Succeeded",
		"year-end-close":  "No run yet",
		"search-reindex":  "Suspended",
	}
	for _, scene := range Contexts() {
		snap, _ := snapshotOf(t, scene.ID)
		for _, job := range snap.CronJobs {
			if job.Status != want[job.Name] {
				t.Errorf("%s: status %q, want %q", job.Name, job.Status, want[job.Name])
			}
			if job.Failing != (job.Name == "invoice-export") {
				t.Errorf("%s: failing is %v", job.Name, job.Failing)
			}
			if hasSuccess := !job.LastSuccessAt.IsZero(); hasSuccess != (len(job.Runs) > 0) {
				t.Errorf("%s: the last success is %v with %d runs", job.Name, job.LastSuccessAt, len(job.Runs))
			}
			delete(want, job.Name)
		}
	}
	if len(want) > 0 {
		t.Errorf("no scene shows %v", want)
	}
}
