package sim

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/mattmartinez/Culture/internal/model"
)

const (
	runTime   = 41 * time.Second
	newestRun = 29972160 // Kubernetes numbers the runs of a scheduled job by the minute.
)

// refusals tells why Kubernetes does not create the missing pods of a workload.
var refusals = map[string]string{
	"otel":   `violates PodSecurity "restricted:latest": hostPath volumes (volume "varlog")`,
	"search": "exceeded quota: store, requested: pods=1, used: pods=13, limited: pods=13",
}

type scheduledJob struct {
	ns, name, schedule string
	every, lastRun     time.Duration // The newest run started lastRun ago. Without it, the job never ran.
	hasFailed          bool          // the newest run
	isRunning          bool
	isSuspended        bool
}

var scheduledJobs = map[string][]scheduledJob{
	"eks": {
		{ns: "payments", name: "settlement", schedule: "0 * * * *", every: time.Hour, lastRun: 23 * time.Minute},
		{ns: "store", name: "catalog-index", schedule: "*/15 * * * *", every: 15 * time.Minute, lastRun: 8 * time.Minute},
	},
	"k3s": {
		{ns: "jobs", name: "sensor-sync", schedule: "*/10 * * * *", every: 10 * time.Minute, lastRun: 12 * time.Second, isRunning: true},
		{ns: "system", name: "disk-cleanup", schedule: "30 2 * * *", every: 24 * time.Hour, lastRun: 6 * time.Hour},
	},
	"rke2": {
		{ns: "identity", name: "session-cleanup", schedule: "*/30 * * * *", every: 30 * time.Minute, lastRun: 11 * time.Minute},
		{ns: "jobs", name: "invoice-export", schedule: "0 3 * * *", every: 24 * time.Hour, lastRun: 9 * time.Hour, hasFailed: true},
	},
	"k8s": {
		{ns: "monitoring", name: "log-rollup", schedule: "0 * * * *", every: time.Hour, lastRun: 37 * time.Minute},
		{ns: "payments", name: "year-end-close", schedule: "0 6 1 1 *"},
		{ns: "store", name: "search-reindex", schedule: "0 4 * * 0", every: 7 * 24 * time.Hour, lastRun: 12 * 24 * time.Hour, isSuspended: true},
	},
}

// addWorkloads shows what a plain list of pods can't: a rollout, missing copies, and scheduled jobs.
// It draws no random number, so the pods of every scene keep their look.
func addWorkloads(snap *model.ClusterSnapshot) {
	copies := make(map[string]int)
	for _, p := range allPods(snap) {
		copies[p.OwnerName]++
	}
	for _, p := range allPods(snap) {
		p.Wanted = copies[p.OwnerName]
	}
	switch snap.ContextID {
	case "k3s":
		startRollout(snap, "orders")
	case "rke2":
		loseDaemon(snap, "otel")
	case "k8s":
		exceedQuota(snap, "search", 2)
	}
	for _, job := range scheduledJobs[snap.ContextID] {
		info := job.describe(snap.ContextID, snap.UpdatedAt)
		snap.CronJobs = append(snap.CronJobs, info)
		if info.Running {
			addRun(snap, info)
		}
	}
	countPods(snap)
}

func allPods(snap *model.ClusterSnapshot) []*model.PodInfo {
	var pods []*model.PodInfo
	for i := range snap.Nodes {
		for j := range snap.Nodes[i].Pods {
			pods = append(pods, &snap.Nodes[i].Pods[j])
		}
	}
	return pods
}

func copiesOf(snap *model.ClusterSnapshot, owner string) []*model.PodInfo {
	return slices.DeleteFunc(allPods(snap), func(p *model.PodInfo) bool { return p.OwnerName != owner })
}

func countPods(snap *model.ClusterSnapshot) {
	snap.PodsReady, snap.PodsTotal = 0, 0
	for i := range snap.Nodes {
		n := &snap.Nodes[i]
		n.PodsReady, n.PodsTotal = 0, len(n.Pods)
		for _, p := range n.Pods {
			if p.Mode == model.PodModeReady {
				n.PodsReady++
			}
		}
		snap.PodsReady += n.PodsReady
		snap.PodsTotal += n.PodsTotal
	}
	snap.NotReadyCount = snap.PodsTotal - snap.PodsReady
}

// startRollout keeps an old pod beside the one that starts, and calls all others old too.
func startRollout(snap *model.ClusterSnapshot, owner string) {
	var old model.PodInfo
	var host string
	for _, p := range copiesOf(snap, owner) {
		if p.Mode == model.PodModeStarting {
			host = p.NodeName
			continue
		}
		p.Outdated = true
		p.Containers[0].Image = "registry.internal/" + owner + ":v2.4.0"
		old = *p
	}
	old.ID, old.Name, old.NodeName = old.ID+":old", owner+"-7xq2m", host
	for i := range snap.Nodes {
		if snap.Nodes[i].Name == host {
			snap.Nodes[i].Pods = append(snap.Nodes[i].Pods, old)
		}
	}
}

// loseDaemon turns a workload into a DaemonSet that can't create its pod on the last node.
func loseDaemon(snap *model.ClusterSnapshot, owner string) {
	daemons := copiesOf(snap, owner)
	for _, p := range daemons {
		p.OwnerKind, p.Wanted = "DaemonSet", len(snap.Nodes)
	}
	last := &snap.Nodes[len(snap.Nodes)-1]
	absence := model.Absence{CreatorKind: "DaemonSet", CreatorName: owner}
	last.Pods = append(last.Pods, missingCopy(*daemons[0], last.ID, last.Name, absence))
}

// exceedQuota lets a workload want more copies than its namespace may have.
func exceedQuota(snap *model.ClusterSnapshot, owner string, count int) {
	copies := copiesOf(snap, owner)
	for _, p := range copies {
		p.Wanted += count
	}
	absence := model.Absence{
		CreatorKind: "ReplicaSet", CreatorName: owner + "-7c9d8b5f64", Reason: refusals[owner], Since: snap.UpdatedAt.Add(-26 * time.Minute),
	}
	waiting := model.NodeInfo{ID: "sim:" + snap.ContextID + ":unscheduled", Name: "unscheduled", Status: "Pending", VirtualGroup: true}
	for i := range count {
		waiting.Pods = append(waiting.Pods, missingCopy(*copies[0], fmt.Sprintf("%s:%d", waiting.ID, i), waiting.Name, absence))
	}
	snap.Nodes = append(snap.Nodes, waiting)
}

func missingCopy(p model.PodInfo, place, node string, absence model.Absence) model.PodInfo {
	c := p.Containers[0]
	c.Ready, c.State, c.StartedAt, c.Restarts, c.EarlierRun = false, "Missing", time.Time{}, 0, nil
	return model.PodInfo{
		ID: place + ":missing:" + p.OwnerName, Name: p.OwnerName, ShortName: p.ShortName, NS: p.NS, NodeName: node,
		Mode: model.PodModeMissing, Status: "Missing", Absence: &absence,
		OwnerKind: p.OwnerKind, OwnerName: p.OwnerName, Wanted: p.Wanted,
		CPURequestMilli: p.CPURequestMilli, CPULimitMilli: p.CPULimitMilli, MemRequestBytes: p.MemRequestBytes, MemLimitBytes: p.MemLimitBytes,
		ContainerCount: 1, Containers: []model.ContainerInfo{c}, Volumes: p.Volumes, Services: p.Services,
	}
}

func (j scheduledJob) describe(contextID string, now time.Time) model.CronJobInfo {
	info := model.CronJobInfo{
		ID: "sim:" + contextID + ":job:" + j.name, Name: j.name, NS: j.ns, Schedule: j.schedule, Status: "Succeeded",
		Failing: j.hasFailed, Running: j.isRunning, Suspended: j.isSuspended, CreatedAt: now.AddDate(0, 0, -64),
	}
	switch {
	case j.lastRun == 0:
		info.Status = "No run yet"
		return info
	case j.hasFailed:
		info.Status = "BackoffLimitExceeded"
	case j.isSuspended:
		info.Status = "Suspended"
	case j.isRunning:
		info.Status = "Running"
	}
	info.LastRunAt = now.Add(-j.lastRun)
	for i := range 3 {
		startedAt := info.LastRunAt.Add(-time.Duration(i) * j.every)
		run := model.JobRun{Name: fmt.Sprintf("%s-%d", j.name, newestRun-i*int(j.every.Minutes())), Status: "Succeeded", StartedAt: startedAt, EndedAt: startedAt.Add(runTime)}
		switch {
		case i == 0 && j.isRunning:
			run.Status, run.EndedAt = info.Status, time.Time{}
		case i == 0 && j.hasFailed:
			run.Status, run.Failed = info.Status, true
		case info.LastSuccessAt.IsZero():
			info.LastSuccessAt = run.EndedAt
		}
		info.Runs = append(info.Runs, run)
	}
	return info
}

// addRun puts the pod of a scheduled job that runs on the last node.
func addRun(snap *model.ClusterSnapshot, job model.CronJobInfo) {
	last := &snap.Nodes[len(snap.Nodes)-1]
	other := last.Pods[0]
	c := other.Containers[0]
	c.Name, c.Image, c.Ports, c.StartedAt = job.Name, "registry.internal/"+job.Name+":v1.3.0", nil, job.LastRunAt
	run := model.PodInfo{
		ID: job.ID + ":run", Name: job.Runs[0].Name + "-w4x8z", ShortName: job.Name, NS: job.NS, NodeName: last.Name,
		Mode: model.PodModeReady, Status: "Ready", OwnerKind: "CronJob", OwnerName: job.Name, CreatedAt: job.LastRunAt,
		CPUMilli: other.CPUMilli, MemBytes: other.MemBytes,
		CPURequestMilli: other.CPURequestMilli, CPULimitMilli: other.CPULimitMilli, MemRequestBytes: other.MemRequestBytes, MemLimitBytes: other.MemLimitBytes,
		QoSClass: other.QoSClass, ReadyContainers: 1, ContainerCount: 1, Containers: []model.ContainerInfo{c},
	}
	last.Pods = append(last.Pods, run)
	snap.Edges = append(snap.Edges, model.TopologyEdge{FromPodID: job.ID, ToPodID: run.ID, Kind: "run", Label: job.Schedule})
}

// refusalEvents tells why a workload lacks pods, in the words of Kubernetes.
func refusalEvents(creator string) []model.EventInfo {
	for owner, reason := range refusals {
		if creator == owner || strings.HasPrefix(creator, owner+"-") {
			return []model.EventInfo{
				{Type: "Warning", Reason: "FailedCreate", Message: fmt.Sprintf("Error creating: pods %q is forbidden: %s", creator+"-x7k2p", reason), Count: 14, AgeSec: 48},
			}
		}
	}
	return nil
}

func scheduledJobEvents(name string) []model.EventInfo {
	for contextID, jobs := range scheduledJobs {
		i := slices.IndexFunc(jobs, func(j scheduledJob) bool { return j.name == name })
		if i < 0 {
			continue
		}
		var events []model.EventInfo
		for _, run := range jobs[i].describe(contextID, time.Now()).Runs {
			age := func(at time.Time) int64 { return int64(time.Since(at).Seconds()) }
			if !run.EndedAt.IsZero() {
				condition := "Complete"
				if run.Failed {
					condition = "Failed"
				}
				events = append(events, model.EventInfo{Type: "Normal", Reason: "SawCompletedJob", Message: fmt.Sprintf("Saw completed job: %s, condition: %s", run.Name, condition), Count: 1, AgeSec: age(run.EndedAt)})
			}
			events = append(events, model.EventInfo{Type: "Normal", Reason: "SuccessfulCreate", Message: "Created job " + run.Name, Count: 1, AgeSec: age(run.StartedAt)})
		}
		return events
	}
	return nil
}
