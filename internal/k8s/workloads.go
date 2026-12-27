package k8s

import (
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mattmartinez/Culture/internal/model"
)

// Kubernetes creates a pod within a second, so after this time something holds it back.
const creationGrace = 10 * time.Second

// kubeWorkload is an object that creates pods. Each kind fills in only some of the fields.
type kubeWorkload struct {
	kubeObject
	Spec struct {
		Replicas            *int   `json:"replicas"`
		Suspend             bool   `json:"suspend"`
		PodManagementPolicy string `json:"podManagementPolicy"`
		Ordinals            struct {
			Start int `json:"start"`
		} `json:"ordinals"`
		Template struct {
			Metadata struct {
				Labels map[string]string `json:"labels"`
			} `json:"metadata"`
			Spec kubePodSpec `json:"spec"`
		} `json:"template"`
	} `json:"spec"`
	Status struct {
		Conditions             []kubeCondition `json:"conditions"`
		UpdateRevision         string          `json:"updateRevision"`
		DesiredNumberScheduled int             `json:"desiredNumberScheduled"`
		CurrentNumberScheduled int             `json:"currentNumberScheduled"`
		StartTime              string          `json:"startTime"`
		CompletionTime         string          `json:"completionTime"`
	} `json:"status"`
}

func (w kubeWorkload) wantedReplicas() int {
	if w.Spec.Replicas == nil {
		return 1
	}
	return *w.Spec.Replicas
}

func (w kubeWorkload) isLeaving() bool { return w.Metadata.DeletionTimestamp != "" }

// lineage tells which workload a pod belongs to. The pod names only its direct creator,
// which is a ReplicaSet for a Deployment and a Job for a CronJob.
type lineage struct {
	kind, name string
	wanted     int
	// A pod whose label has another value than the current one comes from an earlier version.
	versionLabel, current string
}

func (l lineage) isOutdated(p kubePod) bool {
	version := p.Metadata.Labels[l.versionLabel]
	return l.current != "" && version != "" && version != l.current
}

type lineages map[string]lineage // by the direct creator

func findLineages(objs clusterObjects) lineages {
	found := make(lineages)
	for _, d := range objs.deployments {
		found["Deployment/"+d.key()] = lineage{kind: "Deployment", name: d.Metadata.Name, wanted: d.wantedReplicas(), versionLabel: "pod-template-hash"}
	}
	newest := make(map[string]int)
	for _, set := range objs.replicaSets {
		revision, _ := strconv.Atoi(set.Metadata.Annotations.Revision)
		if owner, isKnown := found[set.creator()]; isKnown && revision > newest[set.creator()] {
			newest[set.creator()] = revision
			owner.current = set.Metadata.Labels[owner.versionLabel]
			found[set.creator()] = owner
		}
	}
	for _, set := range objs.replicaSets {
		found["ReplicaSet/"+set.key()] = found.parentOf(set, lineage{kind: "ReplicaSet", name: set.Metadata.Name, wanted: set.wantedReplicas()})
	}
	for _, set := range objs.statefulSets {
		found["StatefulSet/"+set.key()] = lineage{kind: "StatefulSet", name: set.Metadata.Name, wanted: set.wantedReplicas(),
			versionLabel: "controller-revision-hash", current: set.Status.UpdateRevision}
	}
	for _, set := range objs.daemonSets {
		found["DaemonSet/"+set.key()] = lineage{kind: "DaemonSet", name: set.Metadata.Name, wanted: set.Status.DesiredNumberScheduled,
			versionLabel: "pod-template-generation", current: set.Metadata.Annotations.TemplateGeneration}
	}
	for _, job := range objs.jobs {
		found["Job/"+job.key()] = found.parentOf(job, lineage{kind: "Job", name: job.Metadata.Name})
	}
	return found
}

func (l lineages) parentOf(w kubeWorkload, itself lineage) lineage {
	if len(w.Metadata.OwnerReferences) == 0 {
		return itself
	}
	if parent, isKnown := l[w.creator()]; isKnown {
		return parent
	}
	return lineage{kind: w.Metadata.OwnerReferences[0].Kind, name: w.Metadata.OwnerReferences[0].Name}
}

func (l lineages) of(p kubePod) lineage {
	if len(p.Metadata.OwnerReferences) == 0 {
		return lineage{}
	}
	if found, isKnown := l[p.creator()]; isKnown {
		return found
	}
	ref := p.Metadata.OwnerReferences[0]
	// A Deployment names each ReplicaSet after itself and this label.
	hash := p.Metadata.Labels["pod-template-hash"]
	if name, isPart := strings.CutSuffix(ref.Name, "-"+hash); ref.Kind == "ReplicaSet" && hash != "" && isPart {
		return lineage{kind: "Deployment", name: name}
	}
	return lineage{kind: ref.Kind, name: ref.Name}
}

// absence marks a pod that should exist and does not.
type absence struct {
	status string
	model.Absence
}

// shortfall lists the pods that one workload lacks at a moment.
type shortfall struct {
	kind     string
	creator  kubeWorkload
	copies   []kubePod
	reason   string
	since    string
	isStated bool // Kubernetes itself says so.
}

func newShortfall(kind string, creator kubeWorkload) shortfall {
	return shortfall{kind: kind, creator: creator}
}

// explain takes over the reason from a condition of the workload.
func (s *shortfall) explain(c kubeCondition) {
	s.isStated, s.reason, s.since = true, c.Message, c.LastTransitionTime
	if _, reason, isRefused := strings.Cut(c.Message, " is forbidden: "); isRefused {
		s.reason = reason
	}
}

// add describes one missing pod with the template that its creator would use.
func (s *shortfall) add(slot, name, node, status string) {
	var p kubePod
	p.Metadata.UID = fmt.Sprintf("missing:%s/%s/%s", s.kind, s.creator.key(), slot)
	p.Metadata.Name, p.Metadata.Namespace = name, s.creator.Metadata.Namespace
	p.Metadata.Labels = s.creator.Spec.Template.Metadata.Labels
	p.Metadata.OwnerReferences = []kubeOwner{{Kind: s.kind, Name: s.creator.Metadata.Name}}
	p.Spec = s.creator.Spec.Template.Spec
	p.Spec.NodeName = node
	p.absence = &absence{status: status, Absence: model.Absence{
		Reason: s.reason, Since: parseTime(s.since), CreatorKind: s.kind, CreatorName: s.creator.Metadata.Name,
	}}
	s.copies = append(s.copies, p)
}

func (s *shortfall) addMany(count int, node string) {
	for i := range max(0, count) {
		s.add(strconv.Itoa(i), "", node, "Missing")
	}
}

// findShortfalls compares what every workload wants with the pods it has. Pods that are still shutting
// down hold back their successors on purpose, so they count as long as nothing has failed.
func findShortfalls(objs clusterObjects, now time.Time) []shortfall {
	podsOf := make(map[string][]kubePod)
	for _, p := range objs.pods {
		podsOf[p.creator()] = append(podsOf[p.creator()], p)
	}
	// With several nodes, only the scheduler could tell where most pods would go.
	node := ""
	if len(objs.nodes) == 1 {
		node = objs.nodes[0].Metadata.Name
	}

	var found []shortfall
	covered := make(map[string]int) // by Deployment
	for _, set := range objs.replicaSets {
		if set.isLeaving() {
			continue
		}
		active, leaving := countCopies(podsOf["ReplicaSet/"+set.key()])
		covered[set.creator()] += set.wantedReplicas() + leaving
		s := newShortfall("ReplicaSet", set)
		count := set.wantedReplicas() - active
		if refusal := findCondition(set.Status.Conditions, "ReplicaFailure"); refusal.Status == "True" {
			s.explain(refusal)
		} else {
			count -= leaving
		}
		s.addMany(count, node)
		found = append(found, s)
	}
	for _, d := range objs.deployments {
		if d.isLeaving() || objs.isUnread("replica sets") {
			continue
		}
		s := newShortfall("Deployment", d)
		if progress := findCondition(d.Status.Conditions, "Progressing"); progress.Status == "False" && progress.Reason == "ReplicaSetCreateError" {
			s.explain(progress)
		}
		s.addMany(d.wantedReplicas()-covered["Deployment/"+d.key()], node)
		found = append(found, s)
	}
	for _, set := range objs.statefulSets {
		if !set.isLeaving() {
			found = append(found, missingMembers(set, podsOf["StatefulSet/"+set.key()], node, now))
		}
	}
	for _, set := range objs.daemonSets {
		if !set.isLeaving() {
			found = append(found, missingDaemons(set, podsOf["DaemonSet/"+set.key()], objs.nodes))
		}
	}
	for _, job := range objs.jobs {
		if !job.isLeaving() && !strings.HasPrefix(job.creator(), "CronJob/") {
			found = append(found, missingWorker(job, podsOf["Job/"+job.key()], node))
		}
	}
	return slices.DeleteFunc(found, func(s shortfall) bool { return len(s.copies) == 0 })
}

func countCopies(pods []kubePod) (active, leaving int) {
	for _, p := range pods {
		switch {
		case p.Metadata.DeletionTimestamp != "":
			leaving++
		case p.Status.Phase != "Succeeded" && p.Status.Phase != "Failed":
			active++
		}
	}
	return active, leaving
}

// missingMembers finds the members that a StatefulSet lacks. It creates them one after the other,
// so a member that waits for one that only starts is not missing yet.
func missingMembers(set kubeWorkload, pods []kubePod, node string, now time.Time) shortfall {
	s := newShortfall("StatefulSet", set)
	existing := make(map[string]kubePod, len(pods))
	for _, p := range pods {
		existing[p.Metadata.Name] = p
	}
	blocker, isBroken := "", false
	for i := range set.wantedReplicas() {
		ordinal := strconv.Itoa(set.Spec.Ordinals.Start + i)
		name := set.Metadata.Name + "-" + ordinal
		p, exists := existing[name]
		switch {
		case exists && blocker == "" && set.Spec.PodManagementPolicy != "Parallel":
			if mode := classifyPod(p, now).mode; mode != model.PodModeReady {
				blocker, isBroken = name, mode == model.PodModeFailing
			}
		case exists:
		case blocker == "":
			s.add(ordinal, name, node, "Missing")
			if set.Spec.PodManagementPolicy != "Parallel" {
				blocker, isBroken = name, true
			}
		case isBroken:
			s.add(ordinal, name, node, "Waits for "+blocker)
		}
	}
	return s
}

// missingDaemons finds the nodes that lack the pod of a DaemonSet. When it is not clear which nodes
// those are, the pods get none.
func missingDaemons(set kubeWorkload, pods []kubePod, nodes []kubeNode) shortfall {
	s := newShortfall("DaemonSet", set)
	count := set.Status.DesiredNumberScheduled - set.Status.CurrentNumberScheduled
	if count <= 0 {
		return s
	}
	var without []string
	for _, n := range nodes {
		hasPod := slices.ContainsFunc(pods, func(p kubePod) bool { return p.Spec.NodeName == n.Metadata.Name })
		if !hasPod && set.Spec.Template.Spec.mayRunOn(n) {
			without = append(without, n.Metadata.Name)
		}
	}
	if len(without) != count {
		s.addMany(count, "")
		return s
	}
	for _, name := range without {
		s.add(name, "", name, "Missing")
	}
	return s
}

// mayRunOn checks the node selector and the taints, but no affinity rules. Every DaemonSet tolerates
// the taints that Kubernetes sets itself.
func (s kubePodSpec) mayRunOn(n kubeNode) bool {
	for key, value := range s.NodeSelector {
		if n.Metadata.Labels[key] != value {
			return false
		}
	}
	return !slices.ContainsFunc(n.Spec.Taints, func(t kubeTaint) bool {
		if t.Effect == "PreferNoSchedule" || strings.HasPrefix(t.Key, "node.kubernetes.io/") {
			return false
		}
		return !slices.ContainsFunc(s.Tolerations, func(allowed kubeToleration) bool {
			fitsKey := allowed.Key == t.Key || (allowed.Key == "" && allowed.Operator == "Exists")
			fitsValue := allowed.Value == t.Value || allowed.Operator == "Exists"
			return fitsKey && fitsValue && (allowed.Effect == "" || allowed.Effect == t.Effect)
		})
	})
}

// missingWorker reports a Job that has no pod. Kubernetes removes the pod of some failed Jobs,
// and then only the Job itself still tells about the failure.
func missingWorker(job kubeWorkload, pods []kubePod, node string) shortfall {
	s := newShortfall("Job", job)
	hasPod := slices.ContainsFunc(pods, func(p kubePod) bool { return p.Status.Phase != "Succeeded" })
	isDone := findCondition(job.Status.Conditions, "Complete").Status == "True"
	if hasPod || isDone || job.Spec.Suspend {
		return s
	}
	status := "Missing"
	if failure := findCondition(job.Status.Conditions, "Failed"); failure.Status == "True" {
		s.explain(failure)
		status = firstNonEmpty(failure.Reason, "Failed")
	}
	s.add("0", "", node, status)
	s.copies[0].Metadata.CreationTimestamp = job.Metadata.CreationTimestamp
	if s.isStated {
		s.copies[0].Status.Phase = "Failed"
	}
	return s
}

// absences remembers how long each workload has lacked pods.
type absences struct {
	context string
	waits   map[string]wait // by workload
}

type wait struct {
	count  int
	since  time.Time
	isOver bool
}

// find returns the pods that are missing for longer than Kubernetes needs to create them. The wait
// starts again while their number changes. At the first look there is nothing to compare with,
// so what is missing then counts right away.
func (a *absences) find(objs clusterObjects, now time.Time) []kubePod {
	waits := make(map[string]wait)
	var missing []kubePod
	for _, s := range findShortfalls(objs, now) {
		key := s.kind + "/" + s.creator.key()
		before, isKnown := a.waits[key]
		w := wait{count: len(s.copies), since: now}
		if isKnown && before.count == w.count {
			w.since = before.since
		}
		w.isOver = before.isOver || s.isStated || a.waits == nil || now.Sub(w.since) >= creationGrace
		waits[key] = w
		if !w.isOver {
			continue
		}
		missing = append(missing, s.copies...)
		if !before.isOver {
			slog.Info("pods are missing", "context", a.context, "workload", key, "count", w.count, "reason", firstNonEmpty(s.reason, "not stated"))
		}
	}
	for key, w := range a.waits {
		if _, stillWaits := waits[key]; w.isOver && !stillWaits {
			slog.Info("no pod is missing any more", "context", a.context, "workload", key)
		}
	}
	a.waits = waits
	return missing
}
