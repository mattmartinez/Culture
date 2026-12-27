// Package history keeps the usage of every pod and node over the last hour, one sample a minute.
package history

import (
	"slices"
	"time"

	"github.com/mattmartinez/Culture/internal/model"
)

const (
	// Samples is the length of a full history.
	Samples = 60
	step    = time.Minute
	// Polls come a little early or late.
	tolerance = 5 * time.Second
)

// Series holds the samples of one pod or node in millicores and bytes.
type Series struct {
	CPU []int64 `json:"cpu,omitempty"`
	Mem []int64 `json:"mem,omitempty"`
}

// Store holds the series of one cluster by pod or node ID.
type Store struct {
	Series    map[string]Series
	sampledAt time.Time
}

// Record adds a sample when a minute has passed, and gives every pod and node of the snapshot its history.
// Each history ends with the current value.
func (s *Store) Record(snap *model.ClusterSnapshot) {
	isDue := snap.UpdatedAt.Sub(s.sampledAt) >= step-tolerance
	if isDue {
		s.sampledAt = snap.UpdatedAt
	}
	next := make(map[string]Series, len(s.Series))
	extend := func(id string, cpu, mem *int64) Series {
		old := s.Series[id]
		full := old.With(cpu, mem)
		next[id] = old
		if isDue {
			next[id] = full
		}
		return full
	}
	for i := range snap.Nodes {
		n := &snap.Nodes[i]
		full := extend(n.ID, n.UsedCPUMilli, n.UsedMemBytes)
		n.CPUHistory, n.MemHistory = full.CPU, full.Mem
		for j := range n.Pods {
			p := &n.Pods[j]
			full := extend(p.ID, p.CPUMilli, p.MemBytes)
			p.CPUHistory, p.MemHistory = full.CPU, full.Mem
		}
	}
	s.Series = next
}

// With returns the series with one more sample. A sample that is nil is unknown and leaves no trace.
func (s Series) With(cpu, mem *int64) Series {
	return Series{CPU: withSample(s.CPU, cpu), Mem: withSample(s.Mem, mem)}
}

func withSample(series []int64, value *int64) []int64 {
	if value == nil {
		return series
	}
	return append(slices.Clone(series[max(0, len(series)-Samples+1):]), *value)
}
