package history

import (
	"sync"

	"github.com/mattmartinez/Culture/internal/model"
)

const maxSamples = 48

type series struct {
	cpu []int64
	mem []int64
}

func (s *series) push(cpuVal, memVal *int64) {
	if cpuVal != nil {
		s.cpu = appendBounded(s.cpu, *cpuVal)
	}
	if memVal != nil {
		s.mem = appendBounded(s.mem, *memVal)
	}
}

func appendBounded(vals []int64, next int64) []int64 {
	vals = append(vals, next)
	if len(vals) > maxSamples {
		vals = vals[len(vals)-maxSamples:]
	}
	return vals
}

func cloneSlice(src []int64) []int64 {
	if len(src) == 0 {
		return nil
	}
	out := make([]int64, len(src))
	copy(out, src)
	return out
}

// Store retains rolling CPU and memory histories in memory per cluster context.
type Store struct {
	mu    sync.Mutex
	nodes map[string]*series
	pods  map[string]*series
}

// NewStore creates an empty in-memory rolling metrics store.
func NewStore() *Store {
	return &Store{
		nodes: make(map[string]*series),
		pods:  make(map[string]*series),
	}
}

// Record appends current snapshot metrics to the rolling series and attaches history slices to snap.
func (s *Store) Record(snap *model.ClusterSnapshot) {
	if snap == nil || snap.Source != "live" {
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	prefix := snap.ContextID + "|"
	liveNodeKeys := make(map[string]struct{}, len(snap.Nodes))
	livePodKeys := make(map[string]struct{})

	for i := range snap.Nodes {
		n := &snap.Nodes[i]
		nKey := prefix + n.ID
		liveNodeKeys[nKey] = struct{}{}
		ns, ok := s.nodes[nKey]
		if !ok {
			ns = &series{}
			s.nodes[nKey] = ns
		}
		var cpuPtr, memPtr *int64
		if n.CPUPercent != nil {
			v := int64(*n.CPUPercent)
			cpuPtr = &v
		}
		if n.MemPercent != nil {
			v := int64(*n.MemPercent)
			memPtr = &v
		}
		ns.push(cpuPtr, memPtr)
		n.CPUHistory = cloneSlice(ns.cpu)
		n.MemHistory = cloneSlice(ns.mem)

		for j := range n.Pods {
			p := &n.Pods[j]
			pKey := prefix + p.ID
			livePodKeys[pKey] = struct{}{}
			ps, ok := s.pods[pKey]
			if !ok {
				ps = &series{}
				s.pods[pKey] = ps
			}
			ps.push(p.CPUMilli, p.MemBytes)
			p.CPUHistory = cloneSlice(ps.cpu)
			p.MemHistory = cloneSlice(ps.mem)
		}
	}

	// Prune deleted pods and nodes for this context so memory stays bounded.
	for k := range s.nodes {
		if len(k) > len(prefix) && k[:len(prefix)] == prefix {
			if _, ok := liveNodeKeys[k]; !ok {
				delete(s.nodes, k)
			}
		}
	}
	for k := range s.pods {
		if len(k) > len(prefix) && k[:len(prefix)] == prefix {
			if _, ok := livePodKeys[k]; !ok {
				delete(s.pods, k)
			}
		}
	}
}
