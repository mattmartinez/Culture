package record

import (
	"bufio"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"time"

	"github.com/mattmartinez/Culture/internal/history"
	"github.com/mattmartinez/Culture/internal/model"
)

const mostMarks = 5000

var errNothing = errors.New("nothing was recorded before that moment")

// Timeline tells when a cluster was recorded and what happened to it.
func (s *Store) Timeline(cluster model.ContextInfo) (model.Timeline, error) {
	t := model.Timeline{Spans: []model.Span{}, Marks: []model.Mark{}}
	found, err := recordingsIn(s.folder(cluster))
	if err != nil {
		return t, err
	}
	for _, r := range found {
		if last := len(t.Spans) - 1; last >= 0 && r.from.Sub(t.Spans[last].To) <= longestSilence {
			t.Spans[last].To = r.to
		} else {
			t.Spans = append(t.Spans, model.Span{From: r.from, To: r.to})
		}
		marks, err := readMarks(r.marksPath())
		if err != nil {
			return t, err
		}
		t.Marks = append(t.Marks, marks...)
	}
	slices.SortStableFunc(t.Marks, func(a, b model.Mark) int { return a.At.Compare(b.At) })
	t.Marks = t.Marks[max(0, len(t.Marks)-mostMarks):]
	return t, nil
}

func readMarks(path string) ([]model.Mark, error) {
	file, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read marks: %w", err)
	}
	defer func() { _ = file.Close() }()
	var marks []model.Mark
	lines := json.NewDecoder(bufio.NewReader(file))
	for {
		var mark model.Mark
		if lines.Decode(&mark) != nil {
			return marks, nil
		}
		marks = append(marks, mark)
	}
}

// At returns the cluster as it was at a moment, or as it was last seen before when nothing was recorded then.
func (s *Store) At(cluster model.ContextInfo, moment time.Time) (*model.ClusterSnapshot, error) {
	found, err := recordingsIn(s.folder(cluster))
	if err != nil {
		return nil, err
	}
	for _, r := range slices.Backward(found) {
		if r.from.After(moment) {
			continue
		}
		snap, err := r.replay(moment)
		if errors.Is(err, errNothing) {
			continue
		}
		return snap, err
	}
	return nil, errNothing
}

// replay rebuilds the cluster from the frames up to a moment. Culture can stop while it writes,
// so the frames end at the first one that is incomplete.
func (r recording) replay(moment time.Time) (*model.ClusterSnapshot, error) {
	file, err := os.Open(r.path)
	if err != nil {
		return nil, fmt.Errorf("open a recording: %w", err)
	}
	defer func() { _ = file.Close() }()
	unzipped, err := gzip.NewReader(bufio.NewReader(file))
	if err != nil {
		return nil, errNothing
	}

	s := emptyState()
	past := map[string]history.Series{}
	var seenAt time.Time
	frames := json.NewDecoder(unzipped)
	for {
		var f frame
		isFirst := seenAt.IsZero()
		if frames.Decode(&f) != nil || (!isFirst && f.At.After(moment)) {
			break
		}
		if isFirst && f.Format != format {
			return nil, fmt.Errorf("this Culture can't read recording format %d", f.Format)
		}
		seenAt = f.At
		s.apply(f)
		if isFirst && f.Past != nil {
			past = f.Past
		} else if f.Usage != nil {
			for id, now := range s.usage {
				past[id] = past[id].With(now[0], now[1])
			}
		}
	}
	if seenAt.IsZero() {
		return nil, errNothing
	}
	if moment.Sub(seenAt) > longestSilence || moment.Before(seenAt) {
		moment = seenAt
	}
	snap, err := s.join(moment)
	if err != nil {
		return nil, err
	}
	for i := range snap.Nodes {
		n := &snap.Nodes[i]
		n.CPUHistory, n.MemHistory = past[n.ID].CPU, past[n.ID].Mem
		for j := range n.Pods {
			p := &n.Pods[j]
			p.CPUHistory, p.MemHistory = past[p.ID].CPU, past[p.ID].Mem
		}
	}
	return snap, nil
}
