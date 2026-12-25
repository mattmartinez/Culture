// Package record keeps what happens in each cluster on disk, so the page can play it back.
package record

import (
	"cmp"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/mattmartinez/Culture/internal/model"
)

const (
	recordingSuffix = ".jsonl.gz"
	marksSuffix     = ".marks.jsonl"
	nameLayout      = "20060102T150405Z"

	// A recording grows every minute, so a longer silence is a gap.
	longestSilence = 2 * time.Minute
	maxTotalBytes  = 1 << 30
)

// ErrBusy means that another Culture on this machine already records the cluster.
var ErrBusy = errors.New("another Culture already records this cluster")

// Store is the folder with the recordings of every cluster.
type Store struct {
	dir  string
	keep time.Duration
}

// Open prepares a folder that keeps recordings for a number of days.
func Open(dir string, days int) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("prepare the folder for recordings: %w", err)
	}
	return &Store{dir: dir, keep: time.Duration(days) * 24 * time.Hour}, nil
}

// DefaultDir returns the folder where this system keeps such data.
func DefaultDir() (string, error) {
	if dir := os.Getenv("XDG_STATE_HOME"); filepath.IsAbs(dir) {
		return filepath.Join(dir, "culture"), nil
	}
	parent, err := os.UserHomeDir()
	switch runtime.GOOS {
	case "windows":
		parent, err = os.UserCacheDir()
	case "darwin":
		parent, err = os.UserConfigDir()
	default:
		parent = filepath.Join(parent, ".local", "state")
	}
	if err != nil {
		return "", fmt.Errorf("find a folder for recordings: %w", err)
	}
	return filepath.Join(parent, "culture"), nil
}

var unsafeInNames = regexp.MustCompile(`[^A-Za-z0-9.-]+`)

// folder names the folder of one cluster. The address is part of it, because K3s calls every context "default".
func (s *Store) folder(cluster model.ContextInfo) string {
	readable := strings.Trim(unsafeInNames.ReplaceAllString(cluster.Label, "-"), "-.")
	sum := sha256.Sum256([]byte(cluster.ID + "\n" + cluster.Server))
	return filepath.Join(s.dir, fmt.Sprintf("%.40s-%x", cmp.Or(readable, "cluster"), sum[:6]))
}

// recording is one file. It starts with the whole cluster and goes on until something interrupts it.
type recording struct {
	path     string
	from, to time.Time
	size     int64
}

func (r recording) marksPath() string {
	return strings.TrimSuffix(r.path, recordingSuffix) + marksSuffix
}

func recordingsIn(folder string) ([]recording, error) {
	entries, err := os.ReadDir(folder)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("list the recordings: %w", err)
	}
	var found []recording
	for _, entry := range entries {
		stamp, isRecording := strings.CutSuffix(entry.Name(), recordingSuffix)
		from, err := time.Parse(nameLayout, stamp)
		if !isRecording || err != nil {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		to := info.ModTime().UTC()
		if to.Before(from) {
			to = from
		}
		found = append(found, recording{path: filepath.Join(folder, entry.Name()), from: from, to: to, size: info.Size()})
	}
	return found, nil
}

// prune removes recordings that are too old, and then the oldest ones until the rest fits the limit.
func (s *Store) prune(now time.Time) {
	folders, err := os.ReadDir(s.dir)
	if err != nil {
		slog.Warn("can't clean up recordings", "err", err)
		return
	}
	var all []recording
	var total int64
	for _, folder := range folders {
		found, _ := recordingsIn(filepath.Join(s.dir, folder.Name()))
		for _, r := range found {
			all = append(all, r)
			total += r.size
		}
	}
	slices.SortFunc(all, func(a, b recording) int { return cmp.Compare(a.from.UnixNano(), b.from.UnixNano()) })
	for _, r := range all {
		if now.Sub(r.to) <= s.keep && total <= maxTotalBytes {
			return
		}
		total -= r.size
		slog.Debug("removing an old recording", "path", r.path)
		for _, path := range []string{r.path, r.marksPath()} {
			if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
				slog.Warn("can't remove an old recording", "err", err)
			}
		}
	}
}
