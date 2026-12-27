package k8s

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/mattmartinez/Culture/internal/model"
)

const (
	// Kubernetes gives a rollout this long without progress before it reports a failure.
	stuckAfter = 10 * time.Minute
	// The deletion timestamp already includes the grace period, so a pod is late once it passes.
	lateTermination = 2 * time.Minute
)

type podHealth struct {
	mode          model.PodMode
	status        string
	lastExit      string
	restarts      int
	lastRestartAt time.Time
}

func classifyPod(p kubePod, now time.Time) podHealth {
	if p.absence != nil {
		return podHealth{mode: model.PodModeMissing, status: p.absence.status}
	}
	restarts, lastEnd := countRestarts(p)
	h := podHealth{restarts: restarts}
	if lastEnd != nil {
		h.lastExit = formatTerminated(lastEnd)
		h.lastRestartAt = parseTime(lastEnd.FinishedAt)
	}

	var failingReason, startingReason string
	for _, cs := range slices.Concat(p.Status.InitContainerStatuses, p.Status.ContainerStatuses) {
		if cs.State.Terminated != nil && cs.State.Terminated.ExitCode != 0 {
			h.lastExit = formatTerminated(cs.State.Terminated)
			if failingReason == "" {
				failingReason = h.lastExit
			}
		}
		if cs.State.Waiting != nil && cs.State.Waiting.Reason != "" {
			r := cs.State.Waiting.Reason
			if isFailureWaitingReason(r) {
				if failingReason == "" {
					failingReason = r
				}
			} else if startingReason == "" {
				startingReason = r
			}
		}
	}

	if deadline := parseTime(p.Metadata.DeletionTimestamp); !deadline.IsZero() {
		if now.Sub(deadline) > lateTermination {
			h.mode, h.status = model.PodModeFailing, "Stuck terminating"
		} else {
			h.mode, h.status = model.PodModeTerminating, "Terminating"
		}
		return h
	}

	if failingReason == "" && p.Status.Phase == "Failed" {
		failingReason = firstNonEmpty(p.Status.Reason, h.lastExit, "Failed")
	}
	if failingReason != "" {
		h.mode, h.status = model.PodModeFailing, failingReason
		return h
	}

	unscheduled := findCondition(p.Status.Conditions, "PodScheduled")
	switch {
	case startingReason != "":
		h.mode, h.status = model.PodModeStarting, startingReason
	case p.Status.Phase == "Pending" && unscheduled.Status == "False" && unscheduled.Reason != "":
		h.mode, h.status = model.PodModeStarting, unscheduled.Reason
	case p.Status.Phase == "Pending":
		h.mode, h.status = model.PodModeStarting, "Pending"
	case findCondition(p.Status.Conditions, "Ready").Status == "True":
		h.mode, h.status = model.PodModeReady, "Ready"
	case p.Status.Phase == "Running":
		h.mode, h.status = model.PodModeStarting, "NotReady"
	default:
		h.mode, h.status = model.PodModeStarting, firstNonEmpty(p.Status.Phase, "Unknown")
	}

	waitsOnPurpose := h.status == "SchedulingGated"
	since := lastProgress(p)
	if h.mode == model.PodModeStarting && !waitsOnPurpose && !since.IsZero() && now.Sub(since) > stuckAfter {
		h.mode, h.status = model.PodModeFailing, "Stuck: "+h.status
	}
	return h
}

// countRestarts counts like kubectl get pods. Setup containers count only until they finish.
// It also returns the most recent end of a container that restarted.
func countRestarts(p kubePod) (int, *kubeTerminatedState) {
	staysRunning := make(map[string]bool)
	for _, c := range p.Spec.InitContainers {
		staysRunning[c.Name] = c.RestartPolicy == "Always"
	}
	settingUp := isSettingUp(p)

	var counted []kubeContainerStatus
	for _, cs := range p.Status.InitContainerStatuses {
		if settingUp || staysRunning[cs.Name] {
			counted = append(counted, cs)
		}
	}
	if !settingUp {
		counted = append(counted, p.Status.ContainerStatuses...)
	}

	restarts := 0
	var last *kubeTerminatedState
	for _, cs := range counted {
		restarts += cs.RestartCount
		end := cs.LastState.Terminated
		if end != nil && (last == nil || parseTime(end.FinishedAt).After(parseTime(last.FinishedAt))) {
			last = end
		}
	}
	return restarts, last
}

func isSettingUp(p kubePod) bool {
	return findCondition(p.Status.Conditions, "Initialized").Status == "False"
}

// lastProgress returns when the pod last moved forward. Each step changes a pod condition.
func lastProgress(p kubePod) time.Time {
	latest := parseTime(p.Metadata.CreationTimestamp)
	for _, c := range p.Status.Conditions {
		if t := parseTime(c.LastTransitionTime); t.After(latest) {
			latest = t
		}
	}
	return latest
}

// replacedPods returns the IDs of failed pods whose work other pods have taken over.
// Kubernetes keeps such a pod after an eviction or a failed job run.
func replacedPods(objs clusterObjects, now time.Time) map[string]bool {
	newestReady := make(map[string]time.Time)
	newestSuccess := make(map[string]time.Time)
	note := func(newest map[string]time.Time, key string, at time.Time) {
		if at.After(newest[key]) {
			newest[key] = at
		}
	}
	for _, p := range objs.pods {
		key, isJob := replacementKey(p)
		created := parseTime(p.Metadata.CreationTimestamp)
		isReady := p.Metadata.DeletionTimestamp == "" && findCondition(p.Status.Conditions, "Ready").Status == "True"
		if isJob && p.Status.Phase == "Succeeded" {
			note(newestSuccess, key, created)
		}
		if !isJob && isReady {
			note(newestReady, key, created)
		}
	}
	// Kubernetes can remove the pod of a run that succeeded, or the whole run.
	for _, job := range objs.jobs {
		if findCondition(job.Status.Conditions, "Complete").Status == "True" {
			note(newestSuccess, jobKey(job.Metadata.Namespace, job.Metadata.Name), parseTime(job.Metadata.CreationTimestamp))
		}
	}
	for _, cj := range objs.cronJobs {
		note(newestSuccess, jobKey(cj.Metadata.Namespace, cj.Metadata.Name), parseTime(cj.Status.LastSuccessfulTime))
	}

	replaced := make(map[string]bool)
	for _, p := range objs.pods {
		key, isJob := replacementKey(p)
		if key == "" || p.Status.Phase != "Failed" {
			continue
		}
		created := parseTime(p.Metadata.CreationTimestamp)
		if isJob {
			replaced[podID(p)] = newestSuccess[key].After(created)
			continue
		}
		ready, found := newestReady[key]
		failedLongAgo := now.Sub(lastProgress(p)) > stuckAfter
		replaced[podID(p)] = found && (ready.After(created) || failedLongAgo)
	}
	return replaced
}

var runNumber = regexp.MustCompile(`-\d+$`)

// jobKey groups the runs of a job. A CronJob names each run after itself plus a number.
func jobKey(namespace, name string) string {
	return namespace + "/Job/" + runNumber.ReplaceAllString(name, "")
}

// replacementKey groups the pods that can stand in for each other. It returns an empty key for a pod
// that nothing replaces, such as a StatefulSet pod, which has its own identity and data.
func replacementKey(p kubePod) (key string, isJob bool) {
	owner := p.lineage
	group := p.Metadata.Namespace + "/" + owner.kind + "/" + owner.name
	switch owner.kind {
	case "Deployment", "ReplicaSet":
		return group, false
	case "DaemonSet":
		return group + "/" + p.Spec.NodeName, false
	case "Job", "CronJob":
		return jobKey(p.Metadata.Namespace, owner.name), true
	}
	return "", false
}

func nodeWarnings(n kubeNode) []string {
	var warnings []string
	for _, name := range []string{"DiskPressure", "MemoryPressure", "PIDPressure", "NetworkUnavailable"} {
		if findCondition(n.Status.Conditions, name).Status == "True" {
			warnings = append(warnings, name)
		}
	}
	return warnings
}

func findCondition(conditions []kubeCondition, name string) kubeCondition {
	for _, c := range conditions {
		if c.Type == name {
			return c
		}
	}
	return kubeCondition{}
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func parseTime(ts string) time.Time {
	t, err := time.Parse(time.RFC3339, ts)
	if err != nil {
		return time.Time{}
	}
	return t
}

func formatTerminated(t *kubeTerminatedState) string {
	if t == nil {
		return ""
	}
	if t.ExitCode != 0 && (t.Reason == "" || t.Reason == "Error") {
		return fmt.Sprintf("Exit %d", t.ExitCode)
	}
	return t.Reason
}

// describeRuns tells how the newest run of a container ended, when none is in progress, and how the run
// before it ended. While a container waits to restart, Kubernetes has the log of only one run.
func describeRuns(cs kubeContainerStatus) (last, earlier *model.RunEnd) {
	before := describeRunEnd(cs.LastState.Terminated)
	switch {
	case cs.State.Running != nil:
		return nil, before
	case cs.State.Terminated != nil:
		return describeRunEnd(cs.State.Terminated), before
	}
	return before, nil
}

func describeRunEnd(t *kubeTerminatedState) *model.RunEnd {
	if t == nil {
		return nil
	}
	return &model.RunEnd{
		Reason:    t.Reason,
		ExitCode:  t.ExitCode,
		StartedAt: parseTime(t.StartedAt),
		EndedAt:   parseTime(t.FinishedAt),
	}
}

func isFailureWaitingReason(reason string) bool {
	switch reason {
	case "CrashLoopBackOff",
		"ImagePullBackOff",
		"ErrImagePull",
		"CreateContainerConfigError",
		"CreateContainerError",
		"InvalidImageName",
		"RunContainerError",
		"OOMKilled",
		"StartError",
		"PreStartHookError",
		"ContainerStatusUnknown":
		return true
	}
	lower := strings.ToLower(reason)
	return strings.Contains(lower, "error") ||
		strings.Contains(lower, "backoff") ||
		strings.Contains(lower, "fail") ||
		strings.Contains(lower, "oom")
}
