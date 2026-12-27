package k8s

import (
	"slices"
	"time"

	"github.com/mattmartinez/Culture/internal/model"
)

// Kubernetes itself keeps four finished runs unless the CronJob says otherwise.
const mostRuns = 5

type kubeCronJob struct {
	kubeObject
	Spec struct {
		Schedule string `json:"schedule"`
		TimeZone string `json:"timeZone"`
		Suspend  bool   `json:"suspend"`
	} `json:"spec"`
	Status struct {
		Active []struct {
			Name string `json:"name"`
		} `json:"active"`
		LastScheduleTime   string `json:"lastScheduleTime"`
		LastSuccessfulTime string `json:"lastSuccessfulTime"`
	} `json:"status"`
}

func cronJobID(cj kubeCronJob) string {
	return firstNonEmpty(cj.Metadata.UID, "cronjob:"+cj.key())
}

func describeCronJobs(objs clusterObjects, now time.Time) []model.CronJobInfo {
	jobsOf := make(map[string][]kubeWorkload)
	for _, job := range objs.jobs {
		jobsOf[job.creator()] = append(jobsOf[job.creator()], job)
	}
	podsOf := make(map[string][]kubePod)
	for _, p := range objs.pods {
		podsOf[p.creator()] = append(podsOf[p.creator()], p)
	}
	found := make([]model.CronJobInfo, 0, len(objs.cronJobs))
	for _, cj := range objs.cronJobs {
		var runs []model.JobRun
		for _, job := range jobsOf["CronJob/"+cj.key()] {
			runs = append(runs, describeJobRun(job, podsOf["Job/"+job.key()], now))
		}
		found = append(found, describeCronJob(cj, runs))
	}
	return found
}

// describeCronJob calls a scheduled job failing until a run succeeds. Kubernetes may have removed
// the failed run, but it always keeps the times of the last start and the last success.
func describeCronJob(cj kubeCronJob, runs []model.JobRun) model.CronJobInfo {
	startedAt := parseTime(cj.Status.LastScheduleTime)
	info := model.CronJobInfo{
		ID:            cronJobID(cj),
		Name:          cj.Metadata.Name,
		NS:            cj.Metadata.Namespace,
		Schedule:      cj.Spec.Schedule,
		TimeZone:      cj.Spec.TimeZone,
		Suspended:     cj.Spec.Suspend,
		Running:       len(cj.Status.Active) > 0,
		CreatedAt:     parseTime(cj.Metadata.CreationTimestamp),
		LastRunAt:     startedAt,
		LastSuccessAt: parseTime(cj.Status.LastSuccessfulTime),
	}
	slices.SortFunc(runs, func(a, b model.JobRun) int { return b.StartedAt.Compare(a.StartedAt) })
	info.Runs = runs[:min(len(runs), mostRuns)]

	var failure model.JobRun
	isStuck := false
	for _, run := range runs {
		if run.StartedAt.After(info.LastRunAt) {
			info.LastRunAt = run.StartedAt
		}
		switch {
		case run.EndedAt.IsZero():
			info.Running = true
			if run.Failed && !isStuck {
				isStuck, failure = true, run
			}
		case !run.Failed && run.EndedAt.After(info.LastSuccessAt):
			info.LastSuccessAt = run.EndedAt
		case run.Failed && !isStuck && run.EndedAt.After(failure.EndedAt):
			failure = run
		}
	}
	hasFailed := failure.EndedAt.After(info.LastSuccessAt) || (!info.Running && startedAt.After(info.LastSuccessAt))
	info.Failing = !info.Suspended && (isStuck || hasFailed)
	switch {
	case info.Failing:
		info.Status = firstNonEmpty(failure.Status, "Failed")
	case info.Suspended:
		info.Status = "Suspended"
	case info.Running:
		info.Status = "Running"
	case info.LastRunAt.IsZero():
		info.Status = "No run yet"
	default:
		info.Status = "Succeeded"
	}
	return info
}

// openFailures remembers the scheduled jobs that fail. Kubernetes can remove a failed run at once,
// and then nothing tells about it while the next run is active.
type openFailures map[string]model.CronJobInfo // by ID

// keep lets a scheduled job fail until its next success.
func (open openFailures) keep(jobs []model.CronJobInfo) {
	for i := range jobs {
		job := &jobs[i]
		before, isOpen := open[job.ID]
		switch {
		case job.Failing:
			open[job.ID] = *job
		case isOpen && !job.LastSuccessAt.Equal(before.LastSuccessAt):
			delete(open, job.ID)
		case isOpen && !job.Suspended:
			job.Failing, job.Status = true, before.Status
		}
	}
}

func describeJobRun(job kubeWorkload, pods []kubePod, now time.Time) model.JobRun {
	run := model.JobRun{Name: job.Metadata.Name, Status: "Running", StartedAt: parseTime(firstNonEmpty(job.Status.StartTime, job.Metadata.CreationTimestamp))}
	success, failure := findCondition(job.Status.Conditions, "Complete"), findCondition(job.Status.Conditions, "Failed")
	switch {
	case success.Status == "True":
		run.Status, run.EndedAt = "Succeeded", parseTime(firstNonEmpty(job.Status.CompletionTime, success.LastTransitionTime))
	case failure.Status == "True":
		run.Status, run.Failed, run.EndedAt = firstNonEmpty(failure.Reason, "Failed"), true, parseTime(failure.LastTransitionTime)
		// How the pod ended says more than the number of attempts.
		for _, p := range pods {
			if p.Status.Phase == "Failed" {
				run.Status = classifyPod(p, now).status
			}
		}
	case len(pods) == 0 && !job.Spec.Suspend && now.Sub(run.StartedAt) > creationGrace:
		run.Status, run.Failed = "Can't start a pod", true
	}
	return run
}
