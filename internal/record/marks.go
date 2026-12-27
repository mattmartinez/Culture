package record

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/mattmartinez/Culture/internal/model"
)

const (
	// A pod in a crash loop looks well between two crashes.
	recoveryTime = 5 * time.Minute
	// Some rollouts stop the old pods before they start the new ones.
	absenceTime = time.Minute
	outageTime  = 30 * time.Second
	// After a longer silence, Culture was not looking when the cluster stopped answering.
	lookedTime = 3 * time.Minute
)

// observer compares each snapshot with the one before and marks what a reader would want to know.
type observer struct {
	restarts   map[string]int       // by pod ID
	nodes      map[string]string    // names by node ID
	conditions map[string]condition // of the current snapshot
	troubles   map[string]time.Time // since when something that had trouble is well again, or zero
	workloads  map[string]workload

	isStarted bool
	seenAt    time.Time // of the last snapshot
	silentAt  time.Time // of the first missing answer since then
	isSilent  bool

	now   time.Time
	marks []model.Mark
}

// condition tells how something does that can have trouble. It is one node, one pod, or the pods that
// belong together because they try the same work.
type condition struct {
	id, name, kind string // for its marks
	trouble        string // Continues the name, and is empty without trouble.
	isWell         bool   // A pod that starts has no trouble and is not well yet.
	recovery       string // Continues the name once it is well again.
}

type workload struct {
	name     string
	revision string
	newestAt time.Time
	seenAt   time.Time
	goneAt   time.Time // of the first snapshot without a pod of it, or zero
}

func newObserver() *observer {
	return &observer{
		restarts:  map[string]int{},
		nodes:     map[string]string{},
		troubles:  map[string]time.Time{},
		workloads: map[string]workload{},
	}
}

// observe returns the marks for everything that happened since the last snapshot. The first snapshot has none.
func (o *observer) observe(snap *model.ClusterSnapshot) []model.Mark {
	now := snap.UpdatedAt
	o.now, o.marks = now, nil
	if o.isSilent {
		o.mark(now, model.MarkOther, "", "", "The cluster answers again")
	}
	o.isSilent, o.silentAt = false, time.Time{}

	restarts, nodes := map[string]int{}, map[string]string{}
	o.conditions = map[string]condition{}
	missing := countMissing(snap)
	for _, n := range snap.Nodes {
		if !n.VirtualGroup {
			nodes[n.ID] = n.Name
			o.lookAtNode(n)
		}
		for _, p := range n.Pods {
			restarts[p.ID] = p.Restarts
			o.lookAtPod(p, missing[ownerKey(p)])
		}
	}
	for _, job := range snap.CronJobs {
		o.lookAtCronJob(job)
	}
	for id, name := range o.nodes {
		if _, stays := nodes[id]; !stays {
			o.mark(now, model.MarkOther, id, name, name+" left the cluster")
		}
	}
	for _, key := range slices.Sorted(maps.Keys(o.conditions)) {
		o.follow(key, o.conditions[key])
	}
	for key := range o.troubles {
		if _, stays := o.conditions[key]; !stays {
			delete(o.troubles, key)
		}
	}
	for key, w := range o.workloads {
		switch {
		case w.seenAt.Equal(now):
		case w.goneAt.IsZero():
			w.goneAt = now
			o.workloads[key] = w
		case now.Sub(w.goneAt) >= absenceTime:
			o.mark(w.goneAt, model.MarkOther, "", w.name, w.name+" has no pods left")
			delete(o.workloads, key)
		}
	}
	o.restarts, o.nodes, o.seenAt = restarts, nodes, now
	if !o.isStarted {
		o.isStarted = true
		return nil
	}
	return o.marks
}

// silence notes that the cluster did not answer. It returns one mark for each outage that lasts.
func (o *observer) silence(now time.Time, reason string) []model.Mark {
	wasLooking := now.Sub(o.seenAt) <= lookedTime
	switch {
	case !o.isStarted || o.isSilent:
		return nil
	case o.silentAt.IsZero() && wasLooking:
		o.silentAt = now
		return nil
	case o.silentAt.IsZero() || now.Sub(o.silentAt) < outageTime:
		return nil
	}
	o.isSilent = true
	return []model.Mark{{At: o.silentAt, Kind: model.MarkContact, Text: "The cluster stopped answering, " + reason}}
}

func (o *observer) lookAtNode(n model.NodeInfo) {
	if _, isKnown := o.nodes[n.ID]; !isKnown {
		o.markSince(n.CreatedAt, model.MarkOther, n.ID, n.Name, n.Name+" joined the cluster")
	}
	trouble := ""
	switch {
	case !n.Ready:
		trouble = " is not ready"
	case len(n.Warnings) > 0:
		trouble = " has " + strings.Join(n.Warnings, " and ")
	}
	o.note(n.ID, condition{id: n.ID, name: n.Name, kind: model.MarkNode, trouble: trouble, isWell: trouble == "", recovery: " is ready again"})
}

func ownerKey(p model.PodInfo) string { return p.NS + "/" + p.OwnerKind + "/" + p.OwnerName }

func countMissing(snap *model.ClusterSnapshot) map[string]int {
	count := map[string]int{}
	for _, n := range snap.Nodes {
		for _, p := range n.Pods {
			if p.Mode == model.PodModeMissing {
				count[ownerKey(p)]++
			}
		}
	}
	return count
}

func isRun(p model.PodInfo) bool { return p.OwnerKind == "Job" || p.OwnerKind == "CronJob" }

// hasFailed also finds a failed Job that has no pod any more. The outline in its place tells the failure.
func hasFailed(p model.PodInfo) bool {
	return p.Mode == model.PodModeFailing || (p.Mode == model.PodModeMissing && isRun(p) && p.Status != "Missing")
}

func (o *observer) lookAtPod(p model.PodInfo, missing int) {
	o.lookAtRestarts(p)
	o.lookAtHealth(p)
	o.lookAtCopies(p, missing)
	if p.OwnerKind != "" && p.OwnerKind != "Node" && !isRun(p) {
		o.lookAtVersion(p)
	}
}

func (o *observer) lookAtRestarts(p model.PodInfo) {
	if again := p.Restarts - o.restarts[p.ID]; again > 0 {
		text := p.ShortName + " restarted"
		if again > 1 {
			text = fmt.Sprintf("%s %d times", text, again)
		}
		if p.LastExit != "" {
			text += ", " + p.LastExit
		}
		o.markSince(p.LastRestartAt, model.MarkRestart, p.ID, p.ShortName, text)
	}
}

func (o *observer) lookAtHealth(p model.PodInfo) {
	c := condition{id: p.ID, name: p.ShortName, kind: model.MarkFailure, isWell: p.Mode == model.PodModeReady, recovery: " is ready again"}
	if hasFailed(p) {
		c.trouble = " is failing, " + p.Status
	}
	key := p.ID
	if isRun(p) {
		// Every attempt and every run has a pod of its own. Only the CronJob itself tells that a run worked.
		key, c.recovery, c.isWell = ownerKey(p), " works again", c.isWell && p.OwnerKind == "Job"
	}
	o.note(key, c)
}

func (o *observer) lookAtCopies(p model.PodInfo, missing int) {
	c := condition{id: p.ID, name: p.ShortName, kind: model.MarkFailure, isWell: true, recovery: " has all its pods again"}
	if p.Mode == model.PodModeMissing && !hasFailed(p) {
		c.isWell, c.trouble = false, " is missing a pod"
		if missing > 1 {
			c.trouble = fmt.Sprintf(" is missing %d pods", missing)
		}
		if p.Absence != nil && p.Absence.Reason != "" {
			c.trouble += ", " + p.Absence.Reason
		}
	}
	o.note("pods of "+ownerKey(p), c)
}

func (o *observer) lookAtVersion(p model.PodInfo) {
	w, isKnown := o.workloads[ownerKey(p)]
	isMissing := p.Mode == model.PodModeMissing
	isNewer := p.CreatedAt.After(w.newestAt)
	switch {
	case isMissing && !isKnown:
		return
	case isMissing:
	case !isKnown:
		o.markSince(p.CreatedAt, model.MarkOther, p.ID, p.OwnerName, p.OwnerName+" appeared")
	case isNewer && p.Revision != w.revision:
		o.markSince(p.CreatedAt, model.MarkRollout, p.ID, p.OwnerName, p.OwnerName+" got a new version")
	}
	if isNewer {
		w = workload{name: p.OwnerName, revision: p.Revision, newestAt: p.CreatedAt}
	}
	w.seenAt, w.goneAt = o.now, time.Time{}
	o.workloads[ownerKey(p)] = w
}

func (o *observer) lookAtCronJob(job model.CronJobInfo) {
	c := condition{id: job.ID, name: job.Name, kind: model.MarkFailure, isWell: !job.Failing && !job.Suspended, recovery: " works again"}
	if job.Failing {
		c.trouble = " is failing, " + job.Status
	}
	o.note(job.NS+"/CronJob/"+job.Name, c)
}

// note keeps one condition for things that share a key. The first trouble counts most, and then what is well.
func (o *observer) note(key string, c condition) {
	if known := o.conditions[key]; known.trouble == "" && (c.trouble != "" || !known.isWell) {
		o.conditions[key] = c
	}
}

// follow makes one mark when trouble begins and one when it is over, however often it comes and goes between.
func (o *observer) follow(key string, c condition) {
	wellSince, isOpen := o.troubles[key]
	switch {
	case c.trouble != "" && !isOpen:
		o.mark(o.now, c.kind, c.id, c.name, c.name+c.trouble)
		o.troubles[key] = time.Time{}
	case c.trouble != "":
		o.troubles[key] = time.Time{}
	case isOpen && c.isWell && wellSince.IsZero():
		o.troubles[key] = o.now
	case isOpen && c.isWell && o.now.Sub(wellSince) >= recoveryTime:
		o.mark(wellSince, model.MarkOther, c.id, c.name, c.name+c.recovery)
		delete(o.troubles, key)
	}
}

func (o *observer) mark(at time.Time, kind, id, name, text string) {
	o.marks = append(o.marks, model.Mark{At: at, Kind: kind, ID: id, Name: name, Text: text})
}

// markSince uses the time that Kubernetes gave when it lies between the last two snapshots, and otherwise now.
func (o *observer) markSince(at time.Time, kind, id, name, text string) {
	mark := model.Mark{At: o.now, Kind: kind, ID: id, Name: name, Text: text}
	if at.After(o.seenAt) && at.Before(o.now) {
		mark.At, mark.SeenAt = at, o.now
	}
	o.marks = append(o.marks, mark)
}
