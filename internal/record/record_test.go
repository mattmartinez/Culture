package record

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mattmartinez/Culture/internal/history"
	"github.com/mattmartinez/Culture/internal/model"
)

var (
	start   = time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	cluster = model.ContextInfo{ID: "default", Label: "default", Server: "https://10.0.0.1:6443"}
)

func openStore(t *testing.T) *Store {
	t.Helper()
	store, err := Open(filepath.Join(t.TempDir(), "culture"), 7)
	if err != nil {
		t.Fatal(err)
	}
	return store
}

func startRecorder(t *testing.T, store *Store) *Recorder {
	t.Helper()
	r, err := store.Start(cluster)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	return r
}

func number(v int64) *int64 { return &v }

func pod(name string, change ...func(*model.PodInfo)) model.PodInfo {
	p := model.PodInfo{
		ID: name, Name: name, ShortName: strings.TrimRight(name, "-0123456789"), NS: "d", NodeName: "n1", Status: "Ready",
		CreatedAt: start.Add(-time.Hour), CPUMilli: number(10), MemBytes: number(20),
	}
	for _, c := range change {
		c(&p)
	}
	return p
}

func snapshot(at time.Time, pods ...model.PodInfo) *model.ClusterSnapshot {
	snap := &model.ClusterSnapshot{
		Source: "live", ContextID: "default", ClusterName: "default", NodeCount: 1, UpdatedAt: at,
		PodsTotal: len(pods), PodsReady: len(pods),
		Nodes: []model.NodeInfo{{ID: "n1", Name: "n1", Ready: true, Status: "Ready", PodsTotal: len(pods), AllocCPUMilli: number(1000), AllocMemBytes: number(1000), UsedCPUMilli: number(400), UsedMemBytes: number(500), Pods: pods}},
	}
	n := &snap.Nodes[0]
	n.CPUPercent, n.MemPercent = model.Percent(n.UsedCPUMilli, n.AllocCPUMilli), model.Percent(n.UsedMemBytes, n.AllocMemBytes)
	if n.Pods == nil {
		n.Pods = []model.PodInfo{}
	}
	snap.Sort()
	return snap
}

func toJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestReplayGivesBackWhatHappened(t *testing.T) {
	store := openStore(t)
	r := startRecorder(t, store)
	random := rand.New(rand.NewPCG(1, 2))
	var usage history.Store
	taken := map[time.Time]string{}
	pods := []model.PodInfo{pod("a-1"), pod("b-1"), pod("c-1")}
	at := start
	for i := range 400 {
		at = at.Add(time.Duration(300+random.IntN(20_000)) * time.Millisecond)
		switch random.IntN(5) {
		case 0:
			pods = append(pods, pod(fmt.Sprintf("job-%d", i), func(p *model.PodInfo) { p.Mode = model.PodModeStarting }))
		case 1:
			gone := random.IntN(len(pods))
			pods = append(pods[:gone:gone], pods[gone+1:]...)
			pods = append(pods, pod(fmt.Sprintf("new-%d", i)))
		case 2:
			pods[random.IntN(len(pods))].Restarts++
		}
		isUsageDue := r.file == nil || at.Sub(r.usageAt) >= usageStep-stepTolerance || at.Sub(r.current.from) >= longestFile
		if isUsageDue {
			for j := range pods {
				pods[j].CPUMilli = number(random.Int64N(500))
			}
		}
		snap := snapshot(at, append([]model.PodInfo(nil), pods...)...)
		for j := range i / 20 % 4 {
			snap.CronJobs = append(snap.CronJobs, model.CronJobInfo{ID: fmt.Sprint("cron-", j), Name: fmt.Sprint("cron-", j), Status: "Succeeded", LastSuccessAt: at.Truncate(time.Minute)})
		}
		snap.Edges = []model.TopologyEdge{{FromPodID: pods[0].ID, ToPodID: pods[1].ID, Kind: "service", Label: "x"}}
		usage.Record(snap)
		r.Add(snap, usage.Series)
		if isUsageDue {
			taken[at] = toJSON(t, withoutHistory(snap))
		}
	}
	if len(taken) < 20 {
		t.Fatalf("only %d moments to compare", len(taken))
	}
	for at, want := range taken {
		snap, err := store.At(cluster, at)
		if err != nil {
			t.Fatal(err)
		}
		if got := toJSON(t, withoutHistory(snap)); got != want {
			t.Fatalf("at %s\n got %s\nwant %s", at, got, want)
		}
	}
	files, _ := recordingsIn(store.folder(cluster))
	if want := int(at.Sub(start)/longestFile) + 1; len(files) != want {
		t.Errorf("%d files for %s, want %d", len(files), at.Sub(start), want)
	}
	last, _ := store.At(cluster, at)
	if n := len(last.Nodes[0].CPUHistory); n != history.Samples {
		t.Errorf("the replay has %d samples, want the last hour", n)
	}
}

func withoutHistory(snap *model.ClusterSnapshot) *model.ClusterSnapshot {
	plain := *snap
	plain.MarkCount = 0
	plain.Nodes = append([]model.NodeInfo(nil), snap.Nodes...)
	for i := range plain.Nodes {
		n := &plain.Nodes[i]
		n.CPUHistory, n.MemHistory = nil, nil
		n.Pods = append([]model.PodInfo{}, n.Pods...)
		for j := range n.Pods {
			n.Pods[j].CPUHistory, n.Pods[j].MemHistory = nil, nil
		}
	}
	return &plain
}

func TestReplaySurvivesASuddenEnd(t *testing.T) {
	store := openStore(t)
	r := startRecorder(t, store)
	r.Add(snapshot(start, pod("a-1")), nil)
	whole, _ := os.Stat(r.current.path)
	r.Add(snapshot(start.Add(time.Minute), pod("a-1"), pod("b-1")), nil)

	// The file has no proper end, because the recorder is still writing it.
	snap, err := store.At(cluster, start.Add(time.Minute))
	if err != nil || len(snap.Nodes[0].Pods) != 2 {
		t.Fatalf("an open recording gives %+v, %v", snap, err)
	}
	if err := os.Truncate(r.current.path, whole.Size()+9); err != nil {
		t.Fatal(err)
	}
	snap, err = store.At(cluster, start.Add(time.Minute))
	if err != nil || len(snap.Nodes[0].Pods) != 1 {
		t.Errorf("a cut recording gives %+v, %v, want the state before the cut", snap, err)
	}
	if err := os.Truncate(r.current.path, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := store.At(cluster, start.Add(time.Minute)); !errors.Is(err, errNothing) {
		t.Errorf("an empty recording gives %v", err)
	}
}

func TestGapsShowOnTheTimeline(t *testing.T) {
	store := openStore(t)
	r := startRecorder(t, store)
	for _, minute := range []int{0, 1, 2, 60, 61, 62, 63} {
		r.Add(snapshot(start.Add(time.Duration(minute)*time.Minute), pod("a-1")), nil)
	}
	r.Close()
	again := startRecorder(t, store)
	again.Add(snapshot(start.Add(64*time.Minute), pod("a-1")), nil)
	again.Close()

	got, err := store.Timeline(cluster)
	want := []model.Span{{From: start, To: start.Add(2 * time.Minute)}, {From: start.Add(time.Hour), To: start.Add(64 * time.Minute)}}
	if err != nil || len(got.Spans) != 2 || !got.Spans[0].To.Equal(want[0].To) || !got.Spans[1].From.Equal(want[1].From) || !got.Spans[1].To.Equal(want[1].To) {
		t.Errorf("spans = %+v, %v, want %+v", got.Spans, err, want)
	}
	snap, err := store.At(cluster, start.Add(30*time.Minute))
	if err != nil || !snap.UpdatedAt.Equal(start.Add(2*time.Minute)) {
		t.Errorf("in a gap the snapshot is from %v, %v, want the last moment before it", snap.UpdatedAt, err)
	}
	if _, err := store.At(cluster, start.Add(-time.Minute)); !errors.Is(err, errNothing) {
		t.Errorf("before the first recording the answer is %v", err)
	}
	if _, err := store.At(model.ContextInfo{ID: "default", Server: "https://10.0.0.2:6443"}, start); !errors.Is(err, errNothing) {
		t.Errorf("another cluster with the same name gives %v", err)
	}
}

func TestOldRecordingsAreRemoved(t *testing.T) {
	store := openStore(t)
	r := startRecorder(t, store)
	stranger := filepath.Join(r.folder, "notes.txt")
	if err := os.WriteFile(stranger, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	failing := func(p *model.PodInfo) { p.Mode, p.Status = model.PodModeFailing, "Exit 1" }
	r.Add(snapshot(start, pod("a-1")), nil)
	r.Add(snapshot(start.Add(time.Minute), pod("a-1", failing)), nil)
	oldest := []string{r.current.path, r.current.marksPath()}
	exist := func() (n int) {
		for _, path := range oldest {
			if _, err := os.Stat(path); err == nil {
				n++
			}
		}
		return n
	}
	r.Add(snapshot(start.Add(6*24*time.Hour), pod("a-1")), nil)
	if exist() != 2 {
		t.Error("a recording from 6 days ago is gone")
	}
	r.Add(snapshot(start.Add(8*24*time.Hour), pod("a-1")), nil)
	if exist() != 0 {
		t.Error("a recording from 8 days ago is still there")
	}
	if _, err := os.Stat(stranger); err != nil {
		t.Errorf("a file that is not a recording is gone: %v", err)
	}
}

func TestOnlyOneCultureRecordsACluster(t *testing.T) {
	store := openStore(t)
	first := startRecorder(t, store)
	if _, err := store.Start(cluster); !errors.Is(err, ErrBusy) {
		t.Fatalf("a second recorder gives %v", err)
	}
	first.Close()
	startRecorder(t, store)
}

func TestRecordingsArePrivate(t *testing.T) {
	store := openStore(t)
	r := startRecorder(t, store)
	r.Add(snapshot(start, pod("a-1")), nil)
	for path, want := range map[string]os.FileMode{store.dir: 0o700, r.folder: 0o700, r.current.path: 0o600} {
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != want {
			t.Errorf("%s has mode %v, %v, want %v", path, info.Mode().Perm(), err, want)
		}
	}
}

func TestMarks(t *testing.T) {
	mode := func(m model.PodMode, status string) func(*model.PodInfo) {
		return func(p *model.PodInfo) { p.Mode, p.Status = m, status }
	}
	restarted := func(n int, at time.Duration, exit string) func(*model.PodInfo) {
		return func(p *model.PodInfo) { p.Restarts, p.LastRestartAt, p.LastExit = n, start.Add(at), exit }
	}
	owned := func(kind, name, revision string, created time.Duration) func(*model.PodInfo) {
		return func(p *model.PodInfo) {
			p.ShortName, p.OwnerKind, p.OwnerName, p.Revision, p.CreatedAt = name, kind, name, revision, start.Add(created)
		}
	}
	failing := mode(model.PodModeFailing, "CrashLoopBackOff")
	missing := func(status, reason string) func(*model.PodInfo) {
		return func(p *model.PodInfo) {
			p.Mode, p.Status, p.CreatedAt, p.Absence = model.PodModeMissing, status, time.Time{}, &model.Absence{Reason: reason}
		}
	}
	web := func(name string, change ...func(*model.PodInfo)) model.PodInfo {
		return pod(name, append([]func(*model.PodInfo){owned("Deployment", "web", "v1", -time.Hour)}, change...)...)
	}
	run := func(name string, change ...func(*model.PodInfo)) model.PodInfo {
		return pod(name, append([]func(*model.PodInfo){owned("CronJob", "backup", "", 0)}, change...)...)
	}
	cron := func(status string, isFailing bool) []model.CronJobInfo {
		return []model.CronJobInfo{{ID: "cron", Name: "backup", NS: "d", Status: status, Failing: isFailing, Suspended: status == "Suspended"}}
	}
	type step struct {
		at   time.Duration
		pods []model.PodInfo
		jobs []model.CronJobInfo
	}
	cases := []struct {
		name  string
		steps []step
		want  []string
	}{
		{"nothing changed", []step{{at: 0, pods: []model.PodInfo{pod("a-1", failing)}}, {at: time.Minute, pods: []model.PodInfo{pod("a-1", failing)}}}, nil},
		{"a restart has the time that Kubernetes gives", []step{
			{at: 0, pods: []model.PodInfo{pod("a-1")}},
			{at: time.Minute, pods: []model.PodInfo{pod("a-1", restarted(1, 20*time.Second, "OOMKilled"))}},
		}, []string{"20s seen 1m0s restart a restarted, OOMKilled"}},
		{"several restarts between two looks", []step{
			{at: 0, pods: []model.PodInfo{pod("a-1", restarted(2, -time.Hour, "Exit 1"))}},
			{at: time.Hour, pods: []model.PodInfo{pod("a-1", restarted(5, 40*time.Minute, "Exit 1"))}},
		}, []string{"40m0s seen 1h0m0s restart a restarted 3 times, Exit 1"}},
		{"a crash loop is one failure", []step{
			{at: 0, pods: []model.PodInfo{pod("a-1")}},
			{at: time.Minute, pods: []model.PodInfo{pod("a-1", failing)}},
			{at: 2 * time.Minute, pods: []model.PodInfo{pod("a-1")}},
			{at: 3 * time.Minute, pods: []model.PodInfo{pod("a-1", failing)}},
			{at: 4 * time.Minute, pods: []model.PodInfo{pod("a-1")}},
			{at: 10 * time.Minute, pods: []model.PodInfo{pod("a-1")}},
		}, []string{"1m0s failure a is failing, CrashLoopBackOff", "4m0s other a is ready again"}},
		{"a rollout is one mark", []step{
			{at: 0, pods: []model.PodInfo{pod("web-1", owned("Deployment", "web", "v1", -time.Hour)), pod("web-2", owned("Deployment", "web", "v1", -time.Hour))}},
			{at: time.Minute, pods: []model.PodInfo{pod("web-1", owned("Deployment", "web", "v1", -time.Hour)), pod("web-3", owned("Deployment", "web", "v2", 30*time.Second))}},
			{at: 2 * time.Minute, pods: []model.PodInfo{pod("web-3", owned("Deployment", "web", "v2", 30*time.Second)), pod("web-4", owned("Deployment", "web", "v2", 70*time.Second))}},
		}, []string{"30s seen 1m0s rollout web got a new version"}},
		{"a rollout that stops the old pods first", []step{
			{at: 0, pods: []model.PodInfo{pod("web-1", owned("Deployment", "web", "v1", -time.Hour))}},
			{at: 10 * time.Second},
			{at: 30 * time.Second, pods: []model.PodInfo{pod("web-2", owned("Deployment", "web", "v2", 25*time.Second))}},
		}, []string{"25s seen 30s rollout web got a new version"}},
		{"a moved pod is not a rollout", []step{
			{at: 0, pods: []model.PodInfo{pod("web-1", owned("Deployment", "web", "v1", -time.Hour))}},
			{at: time.Minute, pods: []model.PodInfo{pod("web-2", owned("Deployment", "web", "v1", 30*time.Second))}},
		}, nil},
		{"a workload comes and goes", []step{
			{at: 0, pods: []model.PodInfo{pod("a-1")}},
			{at: time.Minute, pods: []model.PodInfo{pod("a-1"), pod("web-1", owned("Deployment", "web", "v1", 50*time.Second))}},
			{at: 2 * time.Minute, pods: []model.PodInfo{pod("a-1")}},
			{at: 4 * time.Minute, pods: []model.PodInfo{pod("a-1")}},
		}, []string{"50s seen 1m0s other web appeared", "2m0s other web has no pods left"}},
		{"jobs come and go without marks, but not when they fail", []step{
			{at: 0, pods: []model.PodInfo{pod("a-1")}},
			{at: time.Minute, pods: []model.PodInfo{pod("a-1"), pod("backup-1", owned("Job", "backup-1", "", time.Minute))}},
			{at: 2 * time.Minute, pods: []model.PodInfo{pod("a-1"), pod("backup-2", owned("Job", "backup-2", "", time.Minute), mode(model.PodModeFailing, "Exit 2"))}},
			{at: 9 * time.Minute, pods: []model.PodInfo{pod("a-1")}},
		}, []string{"2m0s failure backup-2 is failing, Exit 2"}},
		{"every attempt of a job is the same failure", []step{
			{at: 0},
			{at: time.Minute, pods: []model.PodInfo{pod("sync-a", owned("Job", "sync", "", 0), failing)}},
			{at: 2 * time.Minute, pods: []model.PodInfo{pod("sync-a", owned("Job", "sync", "", 0), failing), pod("sync-b", owned("Job", "sync", "", 0), failing)}},
			{at: 3 * time.Minute, pods: []model.PodInfo{pod("sync", owned("Job", "sync", "", 0), missing("DeadlineExceeded", "Job ran too long"))}},
		}, []string{"1m0s failure sync is failing, CrashLoopBackOff"}},
		{"a failed job without a pod", []step{
			{at: 0},
			{at: time.Minute, pods: []model.PodInfo{pod("sync", owned("Job", "sync", "", 0), missing("DeadlineExceeded", "Job ran too long"))}},
		}, []string{"1m0s failure sync is failing, DeadlineExceeded"}},
		{"two pods are missing for a while", []step{
			{at: 0, pods: []model.PodInfo{web("web-1")}},
			{at: time.Minute, pods: []model.PodInfo{web("web-1"), web("web", missing("Missing", "exceeded quota")), web("web-", missing("Missing", "exceeded quota"))}},
			{at: 2 * time.Minute, pods: []model.PodInfo{web("web-1"), web("web", missing("Missing", ""))}},
			{at: 3 * time.Minute, pods: []model.PodInfo{web("web-1"), web("web-2")}},
			{at: 9 * time.Minute, pods: []model.PodInfo{web("web-1"), web("web-2")}},
		}, []string{"1m0s failure web is missing 2 pods, exceeded quota", "3m0s other web has all its pods again"}},
		{"a workload whose pods are all missing has not left", []step{
			{at: 0, pods: []model.PodInfo{web("web-1")}},
			{at: time.Minute, pods: []model.PodInfo{web("web", missing("Missing", ""))}},
			{at: 9 * time.Minute, pods: []model.PodInfo{web("web", missing("Missing", ""))}},
			{at: 10 * time.Minute, pods: []model.PodInfo{web("web-2", owned("Deployment", "web", "v2", 9*time.Minute+30*time.Second))}},
		}, []string{"1m0s failure web is missing a pod", "9m30s seen 10m0s rollout web got a new version"}},
		{"a new workload that gets no pod has not appeared", []step{
			{at: 0},
			{at: time.Minute, pods: []model.PodInfo{web("web", missing("Missing", ""))}},
		}, []string{"1m0s failure web is missing a pod"}},
		{"a scheduled job is one failure until it works", []step{
			{at: 0, jobs: cron("Succeeded", false)},
			{at: 5 * time.Minute, pods: []model.PodInfo{run("run-a", failing)}, jobs: cron("Exit 2", true)},
			{at: 6 * time.Minute, jobs: cron("Exit 2", true)},
			{at: 10 * time.Minute, pods: []model.PodInfo{run("run-b", mode(model.PodModeReady, "Ready"))}, jobs: cron("Exit 2", true)},
			{at: 11 * time.Minute, pods: []model.PodInfo{run("run-b", failing)}, jobs: cron("Exit 3", true)},
			{at: 15 * time.Minute, pods: []model.PodInfo{run("run-c", mode(model.PodModeStarting, "Pending"))}, jobs: cron("Exit 3", true)},
			{at: 16 * time.Minute, jobs: cron("Succeeded", false)},
			{at: 20 * time.Minute, pods: []model.PodInfo{run("run-d", mode(model.PodModeStarting, "Pending"))}, jobs: cron("Running", false)},
			{at: 21 * time.Minute, jobs: cron("Succeeded", false)},
		}, []string{"5m0s failure backup is failing, CrashLoopBackOff", "16m0s other backup works again"}},
		{"a scheduled job that is paused did not recover", []step{
			{at: 0, jobs: cron("Succeeded", false)},
			{at: time.Minute, jobs: cron("Exit 2", true)},
			{at: 2 * time.Minute, pods: []model.PodInfo{run("run-a")}, jobs: cron("Suspended", false)},
			{at: 9 * time.Minute, pods: []model.PodInfo{run("run-a")}, jobs: cron("Suspended", false)},
		}, []string{"1m0s failure backup is failing, Exit 2"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			o := newObserver()
			var got []string
			for _, s := range tc.steps {
				snap := snapshot(start.Add(s.at), s.pods...)
				snap.CronJobs = s.jobs
				for _, m := range o.observe(snap) {
					when := m.At.Sub(start).String()
					if !m.SeenAt.IsZero() {
						when += " seen " + m.SeenAt.Sub(start).String()
					}
					got = append(got, fmt.Sprintf("%s %s %s", when, m.Kind, m.Text))
				}
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got  %q\nwant %q", got, tc.want)
			}
		})
	}
}

func TestMarksForNodesAndOutages(t *testing.T) {
	o := newObserver()
	look := func(at time.Duration, change func(*model.ClusterSnapshot)) (texts []string) {
		snap := snapshot(start.Add(at), pod("a-1"))
		change(snap)
		for _, m := range o.observe(snap) {
			texts = append(texts, m.Text)
		}
		return texts
	}
	fine := func(*model.ClusterSnapshot) {}
	look(0, fine)
	if got := look(time.Minute, func(s *model.ClusterSnapshot) { s.Nodes[0].Ready = false }); !reflect.DeepEqual(got, []string{"n1 is not ready"}) {
		t.Errorf("a broken node gives %q", got)
	}
	joined := func(s *model.ClusterSnapshot) {
		s.Nodes = append(s.Nodes, model.NodeInfo{ID: "n2", Name: "n2", Ready: true, Warnings: []string{"DiskPressure"}})
	}
	if got := look(2*time.Minute, joined); !reflect.DeepEqual(got, []string{"n2 joined the cluster", "n2 has DiskPressure"}) {
		t.Errorf("a new node under pressure gives %q", got)
	}
	if got := look(3*time.Minute, fine); !reflect.DeepEqual(got, []string{"n2 left the cluster"}) {
		t.Errorf("a node less gives %q", got)
	}

	at := func(d time.Duration) time.Time { return start.Add(3*time.Minute + d) }
	if got := o.silence(at(5*time.Second), "timeout"); got != nil {
		t.Errorf("a short silence gives %+v", got)
	}
	got := o.silence(at(40*time.Second), "timeout")
	if len(got) != 1 || !got[0].At.Equal(at(5*time.Second)) || got[0].Kind != model.MarkContact {
		t.Errorf("a long silence gives %+v", got)
	}
	if got := o.silence(at(time.Hour), "timeout"); got != nil {
		t.Errorf("the same silence gives another mark: %+v", got)
	}
	if got := look(2*time.Hour, fine); !reflect.DeepEqual(got, []string{"The cluster answers again", "n1 is ready again"}) {
		t.Errorf("the end of the silence gives %q", got)
	}
	for _, d := range []time.Duration{10 * time.Hour, 10*time.Hour + time.Minute} {
		if got := o.silence(start.Add(d), "timeout"); got != nil {
			t.Errorf("a computer that slept gives %+v", got)
		}
	}
}

func TestChangesWhileCultureWasOffGetMarks(t *testing.T) {
	store := openStore(t)
	now := time.Now().UTC()
	r := startRecorder(t, store)
	r.Add(snapshot(now.Add(-8*time.Hour), pod("a-1")), nil)
	r.Close()

	again := startRecorder(t, store)
	restartedAt := now.Add(-3 * time.Hour)
	count := again.Add(snapshot(now, pod("a-1", func(p *model.PodInfo) { p.Restarts, p.LastRestartAt, p.LastExit = 1, restartedAt, "OOMKilled" })), nil)
	got, err := store.Timeline(cluster)
	if err != nil || count != 1 || len(got.Marks) != 1 || !got.Marks[0].At.Equal(restartedAt) {
		t.Errorf("marks = %+v, %v", got.Marks, err)
	}
}

func TestRecordingIsOptional(t *testing.T) {
	var r *Recorder
	r.Silence(start, "off")
	if n := r.Add(snapshot(start), nil); n != 0 {
		t.Errorf("no recorder made %d marks", n)
	}
	r.Close()
}
