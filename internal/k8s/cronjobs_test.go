package k8s

import (
	"fmt"
	"testing"
	"time"

	"github.com/mattmartinez/Culture/internal/model"
)

func TestCronJobs(t *testing.T) {
	cron := func(spec, status string) kubeCronJob {
		return decode[kubeCronJob](t, `{"items":[{"metadata":{"name":"backup","namespace":"d","uid":"c1"},"spec":{"schedule":"*/5 * * * *"`+spec+`},"status":{`+status+`}}]}`)[0]
	}
	times := func(last, success time.Duration, active string) string {
		text := `"lastScheduleTime":"` + ago(last) + `"`
		if success > 0 {
			text += `,"lastSuccessfulTime":"` + ago(success) + `"`
		}
		if active != "" {
			text += `,"active":[{"name":"` + active + `"}]`
		}
		return text
	}
	job := func(name string, started time.Duration, status string) kubeWorkload {
		return workload(t, name, ownedBy("CronJob", "backup")+`,"creationTimestamp":"`+ago(started)+`"`, "", `"startTime":"`+ago(started)+`"`+status)
	}
	ended := func(how, reason string, since time.Duration) string {
		return fmt.Sprintf(`,"conditions":[{"type":%q,"status":"True","reason":%q,"lastTransitionTime":%q}]`, how, reason, ago(since))
	}
	complete := func(since time.Duration) string { return ended("Complete", "CompletionsReached", since) }
	failed := func(since time.Duration) string { return ended("Failed", "BackoffLimitExceeded", since) }
	podOf := func(name, status string) kubePod { return makePod(t, name+"-x", ownedBy("Job", name), "", status) }
	exit2 := `"phase":"Failed","containerStatuses":[{"name":"app","state":{"terminated":{"exitCode":2,"reason":"Error"}}}]`

	cases := []struct {
		name    string
		cron    kubeCronJob
		jobs    []kubeWorkload
		pods    []kubePod
		status  string
		failing bool
		success time.Duration
	}{
		{"it never ran", cron("", ""), nil, nil, "No run yet", false, 0},
		{"it is paused", cron(`,"suspend":true`, times(time.Hour, 0, "")), nil, nil, "Suspended", false, 0},
		{"the last run worked", cron("", times(time.Minute, 5*time.Minute, "backup-2")),
			[]kubeWorkload{job("backup-2", time.Minute, complete(10*time.Second)), job("backup-1", 6*time.Minute, complete(5*time.Minute))}, nil,
			"Running", false, 10 * time.Second},
		{"every trace of a success is gone", cron("", times(time.Hour, 59*time.Minute, "")), nil, nil, "Succeeded", false, 59 * time.Minute},
		{"it runs", cron("", times(5*time.Second, 5*time.Minute, "backup-2")),
			[]kubeWorkload{job("backup-2", 5*time.Second, "")}, []kubePod{podOf("backup-2", runs)}, "Running", false, 5 * time.Minute},
		{"the last run failed", cron("", times(time.Minute, 6*time.Minute, "")),
			[]kubeWorkload{job("backup-2", time.Minute, failed(30*time.Second)), job("backup-1", 7*time.Minute, complete(6*time.Minute))},
			[]kubePod{podOf("backup-2", exit2)}, "Exit 2", true, 6 * time.Minute},
		{"the pod of the failed run is gone", cron("", times(time.Minute, 0, "")),
			[]kubeWorkload{job("backup-2", time.Minute, failed(30*time.Second))}, nil, "BackoffLimitExceeded", true, 0},
		{"every trace of the failed run is gone", cron("", times(time.Minute, time.Hour, "")), nil, nil, "Failed", true, time.Hour},
		{"it stays failing while it tries again", cron("", times(5*time.Second, 0, "backup-3")),
			[]kubeWorkload{job("backup-3", 5*time.Second, ""), job("backup-2", 5*time.Minute, failed(4*time.Minute))},
			[]kubePod{podOf("backup-3", runs)}, "BackoffLimitExceeded", true, 0},
		{"a run by hand worked", cron("", times(time.Hour, 0, "")),
			[]kubeWorkload{job("by-hand", time.Minute, complete(30*time.Second)), job("backup-2", time.Hour, failed(59*time.Minute))}, nil,
			"Succeeded", false, 30 * time.Second},
		{"no run gets a pod", cron("", times(5*time.Second, time.Hour, "backup-3")),
			[]kubeWorkload{job("backup-3", 5*time.Second, ""), job("backup-2", time.Minute, "")}, nil, "Can't start a pod", true, time.Hour},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			snap := buildSnapshot("c", "c", clusterObjects{cronJobs: []kubeCronJob{tc.cron}, jobs: tc.jobs, pods: tc.pods}, testNow)
			got := snap.CronJobs[0]
			var success time.Time
			if tc.success > 0 {
				success = testNow.Add(-tc.success)
			}
			if got.Status != tc.status || got.Failing != tc.failing || !got.LastSuccessAt.Equal(success) {
				t.Errorf("got %q, failing %v, last success %s; want %q, %v, %s", got.Status, got.Failing, got.LastSuccessAt, tc.status, tc.failing, success)
			}
			for i := 1; i < len(got.Runs); i++ {
				if got.Runs[i].StartedAt.After(got.Runs[i-1].StartedAt) {
					t.Errorf("runs are out of order: %+v", got.Runs)
				}
			}
		})
	}
}

func TestARunHasAVeinFromItsCronJob(t *testing.T) {
	snap := buildSnapshot("c", "c", clusterObjects{
		cronJobs: decode[kubeCronJob](t, `{"items":[{"metadata":{"name":"backup","namespace":"d","uid":"c1"},"spec":{"schedule":"@daily"}}]}`),
		jobs:     []kubeWorkload{workload(t, "backup-29960000", ownedBy("CronJob", "backup"), "", "")},
		pods: []kubePod{
			makePod(t, "run", ownedBy("Job", "backup-29960000"), `,"nodeName":"n1"`, runs),
			makePod(t, "other", ownedBy("Job", "restore"), `,"nodeName":"n1"`, runs),
		},
	}, testNow)
	want := model.TopologyEdge{FromPodID: "c1", ToPodID: "pod:d/run", Kind: "run", Label: "@daily"}
	if len(snap.Edges) != 1 || snap.Edges[0] != want {
		t.Errorf("veins = %+v, want %+v", snap.Edges, want)
	}
}

func TestASuccessClearsFailedRuns(t *testing.T) {
	failedAt := `,"creationTimestamp":"` + ago(time.Hour) + `"`
	failedPod := makePod(t, "old", ownedBy("Job", "backup-1")+failedAt, `,"nodeName":"n1"`, hasEnded)
	failedJob := workload(t, "backup-1", failedAt, "", `"conditions":[{"type":"Failed","status":"True","reason":"DeadlineExceeded"}]`)
	complete := workload(t, "backup-2", `,"creationTimestamp":"`+ago(time.Minute)+`"`, "", `"conditions":[{"type":"Complete","status":"True"}]`)
	for _, tc := range []struct {
		name  string
		objs  clusterObjects
		shown int
	}{
		{"nothing worked since", clusterObjects{pods: []kubePod{failedPod}}, 1},
		{"a later job worked and its pod is gone", clusterObjects{pods: []kubePod{failedPod}, jobs: []kubeWorkload{complete}}, 0},
		{"a failed job without a pod", clusterObjects{jobs: []kubeWorkload{failedJob}}, 1},
		{"a failed job without a pod, and a later one worked", clusterObjects{jobs: []kubeWorkload{failedJob, complete}}, 0},
		{"the schedule worked since and every run is gone", clusterObjects{pods: []kubePod{failedPod},
			cronJobs: decode[kubeCronJob](t, `{"items":[{"metadata":{"name":"backup","namespace":"d"},"status":{"lastSuccessfulTime":"`+ago(time.Minute)+`"}}]}`)}, 0},
	} {
		tc.objs.nodes = decode[kubeNode](t, `{"items":[{"metadata":{"name":"n1"}}]}`)
		tc.objs.pods = append(tc.objs.pods, (&absences{}).find(tc.objs, testNow)...)
		if got := buildSnapshot("c", "c", tc.objs, testNow).PodsTotal; got != tc.shown {
			t.Errorf("%s: %d failed runs show, want %d", tc.name, got, tc.shown)
		}
	}
}

func TestAFailedRunCountsUntilTheNextSuccess(t *testing.T) {
	open := openFailures{}
	for _, step := range []struct {
		name string
		job  model.CronJobInfo
		want string
	}{
		{"it runs", model.CronJobInfo{Status: "Running", Running: true}, "Running"},
		{"it failed", model.CronJobInfo{Status: "Exit 2", Failing: true}, "Exit 2, failing"},
		{"it runs again and the failed run is gone", model.CronJobInfo{Status: "Running", Running: true}, "Exit 2, failing"},
		{"it is paused", model.CronJobInfo{Status: "Suspended", Suspended: true}, "Suspended"},
		{"it runs once more", model.CronJobInfo{Status: "Running", Running: true}, "Exit 2, failing"},
		{"it worked", model.CronJobInfo{Status: "Succeeded", LastSuccessAt: testNow}, "Succeeded"},
		{"it runs after a success", model.CronJobInfo{Status: "Running", Running: true, LastSuccessAt: testNow}, "Running"},
	} {
		step.job.ID = "c1"
		jobs := []model.CronJobInfo{step.job, {ID: "c2", Status: "Succeeded"}}
		open.keep(jobs)
		got := jobs[0].Status
		if jobs[0].Failing {
			got += ", failing"
		}
		if got != step.want || jobs[1].Status != "Succeeded" {
			t.Errorf("%s: %q, want %q; the other job is %q", step.name, got, step.want, jobs[1].Status)
		}
	}
}
