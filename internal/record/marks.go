package record

import (
	"fmt"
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
	restarts  map[string]int       // by pod ID
	nodes     map[string]string    // names by node ID
	troubles  map[string]time.Time // since when a pod or node that failed is well again, or zero
	workloads map[string]workload

	isStarted bool
	seenAt    time.Time // of the last snapshot
	silentAt  time.Time // of the first missing answer since then
	isSilent  bool

	now   time.Time
	marks []model.Mark
}

type workload struct {
	name     string
	revision string
	newestAt time.Time
	seenAt   time.Time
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
	present := map[string]bool{}
	for _, n := range snap.Nodes {
		if !n.VirtualGroup {
			nodes[n.ID] = n.Name
			present[n.ID] = true
			o.lookAtNode(n)
		}
		for _, p := range n.Pods {
			restarts[p.ID] = p.Restarts
			present[p.ID] = true
			o.lookAtPod(p)
		}
	}
	for id, name := range o.nodes {
		if !present[id] {
			o.mark(now, model.MarkOther, id, name, name+" left the cluster")
		}
	}
	for id := range o.troubles {
		if !present[id] {
			delete(o.troubles, id)
		}
	}
	for key, w := range o.workloads {
		if now.Sub(w.seenAt) >= absenceTime {
			o.mark(w.seenAt, model.MarkOther, "", w.name, w.name+" has no pods left")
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
		o.mark(o.since(n.CreatedAt), model.MarkOther, n.ID, n.Name, n.Name+" joined the cluster")
	}
	trouble := ""
	switch {
	case !n.Ready:
		trouble = " is not ready"
	case len(n.Warnings) > 0:
		trouble = " has " + strings.Join(n.Warnings, " and ")
	}
	o.follow(n.ID, n.Name, model.MarkNode, trouble, trouble == "")
}

func (o *observer) lookAtPod(p model.PodInfo) {
	if again := p.Restarts - o.restarts[p.ID]; again > 0 {
		text := p.ShortName + " restarted"
		if again > 1 {
			text = fmt.Sprintf("%s %d times", text, again)
		}
		if p.LastExit != "" {
			text += ", " + p.LastExit
		}
		o.mark(o.since(p.LastRestartAt), model.MarkRestart, p.ID, p.ShortName, text)
	}
	trouble := ""
	if p.Mode == model.PodModeFailing {
		trouble = " is failing, " + p.Status
	}
	o.follow(p.ID, p.ShortName, model.MarkFailure, trouble, p.Mode == model.PodModeReady)

	if p.OwnerKind == "" || p.OwnerKind == "Job" || p.OwnerKind == "Node" {
		return
	}
	key := p.NS + "/" + p.OwnerKind + "/" + p.OwnerName
	w, isKnown := o.workloads[key]
	isNewer := p.CreatedAt.After(w.newestAt)
	switch {
	case !isKnown:
		o.mark(o.since(p.CreatedAt), model.MarkOther, p.ID, p.OwnerName, p.OwnerName+" appeared")
	case isNewer && p.Revision != w.revision:
		o.mark(o.since(p.CreatedAt), model.MarkRollout, p.ID, p.OwnerName, p.OwnerName+" got a new version")
	}
	if isNewer {
		w = workload{name: p.OwnerName, revision: p.Revision, newestAt: p.CreatedAt}
	}
	w.seenAt = o.now
	o.workloads[key] = w
}

// follow makes one mark when trouble begins and one when it is over, however often it comes and goes between.
func (o *observer) follow(id, name, kind, trouble string, isWell bool) {
	wellSince, isOpen := o.troubles[id]
	switch {
	case trouble != "" && !isOpen:
		o.mark(o.now, kind, id, name, name+trouble)
		o.troubles[id] = time.Time{}
	case trouble != "":
		o.troubles[id] = time.Time{}
	case isOpen && isWell && wellSince.IsZero():
		o.troubles[id] = o.now
	case isOpen && isWell && o.now.Sub(wellSince) >= recoveryTime:
		o.mark(wellSince, model.MarkOther, id, name, name+" is ready again")
		delete(o.troubles, id)
	}
}

// since returns a time that Kubernetes gave when it lies between the last two snapshots, and otherwise now.
func (o *observer) since(at time.Time) time.Time {
	if at.After(o.seenAt) && at.Before(o.now) {
		return at
	}
	return o.now
}

func (o *observer) mark(at time.Time, kind, id, name, text string) {
	o.marks = append(o.marks, model.Mark{At: at, Kind: kind, ID: id, Name: name, Text: text})
}
