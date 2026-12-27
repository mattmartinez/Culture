package record

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/mattmartinez/Culture/internal/model"
)

// state is a cluster cut into parts that change on their own. Usage changes all the time, so it stays apart.
type state struct {
	cluster, edges        string
	nodes, pods, cronJobs map[string]string
	usage                 map[string]usage
}

func emptyState() state {
	return state{nodes: map[string]string{}, pods: map[string]string{}, cronJobs: map[string]string{}, usage: map[string]usage{}}
}

func cut(snap *model.ClusterSnapshot) (state, error) {
	s := emptyState()
	var failed error
	encode := func(part any) string {
		raw, err := json.Marshal(part)
		if err != nil {
			failed = fmt.Errorf("encode a recording: %w", err)
		}
		return string(raw)
	}

	head := *snap
	head.Nodes, head.CronJobs, head.Edges, head.UpdatedAt, head.MarkCount = nil, nil, nil, time.Time{}, 0
	s.cluster, s.edges = encode(head), encode(snap.Edges)
	for _, job := range snap.CronJobs {
		s.cronJobs[job.ID] = encode(job)
	}
	for _, n := range snap.Nodes {
		for _, p := range n.Pods {
			s.usage[p.ID] = usage{p.CPUMilli, p.MemBytes}
			p.CPUMilli, p.MemBytes, p.CPUHistory, p.MemHistory = nil, nil, nil, nil
			s.pods[p.ID] = encode(p)
		}
		s.usage[n.ID] = usage{n.UsedCPUMilli, n.UsedMemBytes}
		n.CPUPercent, n.MemPercent, n.UsedCPUMilli, n.UsedMemBytes = nil, nil, nil, nil
		n.Pods, n.CPUHistory, n.MemHistory = nil, nil, nil
		s.nodes[n.ID] = encode(n)
	}
	return s, failed
}

// since returns what changed between two states of a cluster.
func (s state) since(old state, withUsage bool) frame {
	var f frame
	if s.cluster != old.cluster {
		f.Cluster = json.RawMessage(s.cluster)
	}
	if s.edges != old.edges {
		f.Edges = json.RawMessage(s.edges)
	}
	f.Nodes, f.Pods, f.CronJobs = changed(old.nodes, s.nodes), changed(old.pods, s.pods), changed(old.cronJobs, s.cronJobs)
	if !withUsage {
		return f
	}
	f.Usage = map[string]usage{}
	for id, now := range s.usage {
		before, isKnown := old.usage[id]
		if !isKnown || !same(before[0], now[0]) || !same(before[1], now[1]) {
			f.Usage[id] = now
		}
	}
	return f
}

func changed(before, after map[string]string) map[string]json.RawMessage {
	parts := map[string]json.RawMessage{}
	for id, part := range after {
		if before[id] != part {
			parts[id] = json.RawMessage(part)
		}
	}
	for id := range before {
		if _, stays := after[id]; !stays {
			parts[id] = json.RawMessage("null")
		}
	}
	return parts
}

func same(a, b *int64) bool {
	return (a == nil && b == nil) || (a != nil && b != nil && *a == *b)
}

// apply adds one frame of a recording to the state.
func (s *state) apply(f frame) {
	if f.Cluster != nil {
		s.cluster = string(f.Cluster)
	}
	if f.Edges != nil {
		s.edges = string(f.Edges)
	}
	replace(s.nodes, f.Nodes)
	replace(s.pods, f.Pods)
	replace(s.cronJobs, f.CronJobs)
	for id, now := range f.Usage {
		s.usage[id] = now
	}
}

func replace(parts map[string]string, changes map[string]json.RawMessage) {
	for id, part := range changes {
		if string(part) == "null" {
			delete(parts, id)
		} else {
			parts[id] = string(part)
		}
	}
}

// join puts the parts together again.
func (s state) join(at time.Time) (*model.ClusterSnapshot, error) {
	var snap model.ClusterSnapshot
	if err := json.Unmarshal([]byte(s.cluster), &snap); err != nil {
		return nil, fmt.Errorf("read a recorded cluster: %w", err)
	}
	if err := json.Unmarshal([]byte(s.edges), &snap.Edges); err != nil {
		return nil, fmt.Errorf("read recorded veins: %w", err)
	}
	snap.UpdatedAt = at
	podsOn := map[string][]model.PodInfo{}
	for id, part := range s.pods {
		var p model.PodInfo
		if err := json.Unmarshal([]byte(part), &p); err != nil {
			return nil, fmt.Errorf("read a recorded pod: %w", err)
		}
		p.CPUMilli, p.MemBytes = s.usage[id][0], s.usage[id][1]
		podsOn[p.NodeName] = append(podsOn[p.NodeName], p)
	}
	snap.Nodes = []model.NodeInfo{}
	for id, part := range s.nodes {
		var n model.NodeInfo
		if err := json.Unmarshal([]byte(part), &n); err != nil {
			return nil, fmt.Errorf("read a recorded node: %w", err)
		}
		n.UsedCPUMilli, n.UsedMemBytes = s.usage[id][0], s.usage[id][1]
		n.CPUPercent, n.MemPercent = model.Percent(n.UsedCPUMilli, n.AllocCPUMilli), model.Percent(n.UsedMemBytes, n.AllocMemBytes)
		n.Pods = append([]model.PodInfo{}, podsOn[n.Name]...)
		snap.Nodes = append(snap.Nodes, n)
	}
	for _, part := range s.cronJobs {
		var job model.CronJobInfo
		if err := json.Unmarshal([]byte(part), &job); err != nil {
			return nil, fmt.Errorf("read a recorded scheduled job: %w", err)
		}
		snap.CronJobs = append(snap.CronJobs, job)
	}
	snap.Sort()
	return &snap, nil
}
