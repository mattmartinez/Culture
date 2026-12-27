package record

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/mattmartinez/Culture/internal/history"
	"github.com/mattmartinez/Culture/internal/model"
)

const (
	format        = 1
	longestFile   = time.Hour
	usageStep     = time.Minute
	stepTolerance = 5 * time.Second
	retryStep     = time.Minute
)

// frame is one line of a recording. The first one describes the whole cluster and the others what changed since.
type frame struct {
	Format  int             `json:"format,omitempty"` // Only in the first frame.
	At      time.Time       `json:"at"`
	Cluster json.RawMessage `json:"cluster,omitempty"` // A snapshot without the parts below.
	Edges   json.RawMessage `json:"edges,omitempty"`
	// These hold null for what left.
	Nodes    map[string]json.RawMessage `json:"nodes,omitempty"`
	Pods     map[string]json.RawMessage `json:"pods,omitempty"`
	CronJobs map[string]json.RawMessage `json:"cronJobs,omitempty"`
	Usage    map[string]usage           `json:"usage,omitzero"` // Once a minute, and only what changed.
	Past     map[string]history.Series  `json:"past,omitempty"` // Only in the first frame.
}

func (f frame) isEmpty() bool {
	return f.Cluster == nil && f.Edges == nil && len(f.Nodes) == 0 && len(f.Pods) == 0 && len(f.CronJobs) == 0 && f.Usage == nil
}

// usage holds millicores and bytes.
type usage [2]*int64

// Recorder writes what happens in one cluster to disk. A nil Recorder does nothing.
type Recorder struct {
	store    *Store
	folder   string
	lock     *os.File
	observer *observer

	current   recording
	file      *os.File
	zip       *gzip.Writer
	written   state
	wroteAt   time.Time
	usageAt   time.Time
	markCount int
	brokenAt  time.Time
}

// Start begins to record a cluster. It compares the first snapshot with the last recorded one, so changes
// that happened while Culture was off get marks too.
func (s *Store) Start(cluster model.ContextInfo) (*Recorder, error) {
	folder := s.folder(cluster)
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return nil, fmt.Errorf("prepare the folder for recordings: %w", err)
	}
	held, err := lock(filepath.Join(folder, "lock"))
	if err != nil {
		return nil, err
	}
	r := &Recorder{store: s, folder: folder, lock: held, observer: newObserver()}
	if last, err := s.At(cluster, time.Now()); err == nil {
		r.observer.observe(last)
	}
	slog.Info("recording", "context", cluster.ID, "folder", folder, "days", s.keep.Hours()/24)
	return r, nil
}

// Close ends the recording.
func (r *Recorder) Close() {
	if r == nil {
		return
	}
	r.endFile()
	_ = r.lock.Close()
}

// Add writes what changed since the last snapshot. It returns how many marks this recorder has made.
func (r *Recorder) Add(snap *model.ClusterSnapshot, past map[string]history.Series) int {
	if r == nil {
		return 0
	}
	marks := r.observer.observe(snap)
	r.try(snap.UpdatedAt, func() error {
		if err := r.write(snap, past); err != nil {
			return err
		}
		return r.writeMarks(marks)
	})
	return r.markCount
}

// Silence notes that the cluster does not answer.
func (r *Recorder) Silence(now time.Time, reason string) {
	if r == nil {
		return
	}
	marks := r.observer.silence(now, reason)
	r.try(now, func() error { return r.writeMarks(marks) })
}

// try gives the disk a rest after a failure, so a full disk does not fill the log as well.
func (r *Recorder) try(now time.Time, write func() error) {
	if now.Sub(r.brokenAt) < retryStep {
		return
	}
	if err := write(); err != nil {
		slog.Warn("can't record, trying again in a minute", "folder", r.folder, "err", err)
		r.endFile()
		r.brokenAt = now
	}
}

func (r *Recorder) write(snap *model.ClusterSnapshot, past map[string]history.Series) error {
	now := snap.UpdatedAt
	if r.file != nil && (now.Sub(r.current.from) >= longestFile || now.Sub(r.wroteAt) > longestSilence) {
		r.endFile()
	}
	next, err := cut(snap)
	if err != nil {
		return err
	}
	isFirst := r.file == nil
	if isFirst {
		if err := r.beginFile(now); err != nil {
			return err
		}
	}
	withUsage := isFirst || now.Sub(r.usageAt) >= usageStep-stepTolerance
	f := next.since(r.written, withUsage)
	if f.isEmpty() {
		return nil
	}
	f.At = now
	if isFirst {
		f.Format, f.Past = format, past
	}
	if err := json.NewEncoder(r.zip).Encode(f); err != nil {
		return fmt.Errorf("write a recording: %w", err)
	}
	if err := r.zip.Flush(); err != nil {
		return fmt.Errorf("write a recording: %w", err)
	}
	if withUsage {
		r.usageAt = now
	} else {
		next.usage = r.written.usage
	}
	r.written, r.wroteAt = next, now
	return nil
}

func (r *Recorder) beginFile(now time.Time) error {
	r.store.prune(now)
	path := filepath.Join(r.folder, now.UTC().Format(nameLayout)+recordingSuffix)
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("begin a recording: %w", err)
	}
	r.current = recording{path: path, from: now}
	r.file, r.zip, r.written = file, gzip.NewWriter(file), emptyState()
	slog.Debug("began a recording", "path", path)
	return nil
}

// endFile leaves the time of the last frame on the file, because that is how far the recording goes.
func (r *Recorder) endFile() {
	if r.file == nil {
		return
	}
	if err := r.zip.Close(); err != nil {
		slog.Warn("can't finish a recording", "path", r.current.path, "err", err)
	}
	_ = r.file.Close()
	_ = os.Chtimes(r.current.path, r.wroteAt, r.wroteAt)
	r.file = nil
	slog.Debug("ended a recording", "path", r.current.path)
}

func (r *Recorder) writeMarks(marks []model.Mark) error {
	if len(marks) == 0 || r.current.path == "" {
		return nil
	}
	var lines bytes.Buffer
	for _, mark := range marks {
		slog.Debug("marked", "at", mark.At, "kind", mark.Kind, "text", mark.Text)
		if err := json.NewEncoder(&lines).Encode(mark); err != nil {
			return fmt.Errorf("write marks: %w", err)
		}
	}
	file, err := os.OpenFile(r.current.marksPath(), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("write marks: %w", err)
	}
	if _, err := file.Write(lines.Bytes()); err != nil {
		_ = file.Close()
		return fmt.Errorf("write marks: %w", err)
	}
	r.markCount += len(marks)
	return file.Close()
}
