package k8s

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/mattmartinez/Culture/internal/model"
)

const (
	pageSize     = 500
	listTimeout  = 30 * time.Second
	watchTime    = 5 * time.Minute
	watchPause   = time.Second
	retryMissing = 30 * time.Second
)

// errExpired means that the cluster no longer knows the version Culture read last, so it has to read again.
var errExpired = errors.New("the version is too old")

type identified interface {
	key() string
	version() string
}

// mirror keeps a copy of every object of one kind. It lists them once and then watches for changes.
type mirror[T identified] struct {
	source
	path     string
	required bool
	items    map[string]T
	seen     string // The newest version this copy includes.
}

// follow keeps the copy current until ctx ends or the link to the cluster fails. A required kind has to be
// readable, so there every error counts as a failed link.
func (m *mirror[T]) follow(ctx context.Context, p *proxy, onChange func()) error {
	for {
		err := m.list(ctx, p)
		if err == nil {
			m.answered(nil)
			onChange()
		}
		for err == nil {
			err = m.watch(ctx, p, onChange)
			pause(ctx, watchPause)
		}
		var lost *linkError
		switch {
		case ctx.Err() != nil:
			return nil
		case errors.Is(err, errExpired):
			slog.Debug("reading again", "source", m.name, "reason", err)
			pause(ctx, watchPause)
		case m.required || errors.As(err, &lost):
			return fmt.Errorf("read %s: %w", m.name, err)
		default:
			m.replace(nil, "")
			m.answered(err)
			onChange()
			pause(ctx, retryMissing)
		}
	}
}

func (m *mirror[T]) list(ctx context.Context, p *proxy) error {
	ctx, cancel := context.WithTimeout(ctx, listTimeout)
	defer cancel()
	items := make(map[string]T)
	query := url.Values{"limit": {strconv.Itoa(pageSize)}}
	for {
		var page kubeList[T]
		if err := p.read(ctx, m.path, query, &page); err != nil {
			return expiredOr(err)
		}
		for _, item := range page.Items {
			items[item.key()] = item
		}
		if page.Metadata.Continue == "" {
			m.replace(items, page.Metadata.ResourceVersion)
			slog.Debug("listed", "source", m.name, "count", len(items))
			return nil
		}
		query.Set("continue", page.Metadata.Continue)
	}
}

// watch applies changes until the cluster ends the watch, which is normal after a few minutes.
func (m *mirror[T]) watch(ctx context.Context, p *proxy, onChange func()) error {
	lasts := watchTime + rand.N(watchTime)
	ctx, cancel := context.WithTimeout(ctx, lasts+listTimeout)
	defer cancel()
	body, err := p.open(ctx, m.path, url.Values{
		"watch":               {"1"},
		"allowWatchBookmarks": {"true"},
		"resourceVersion":     {m.seen},
		"timeoutSeconds":      {strconv.Itoa(int(lasts.Seconds()))},
	})
	if err != nil {
		return expiredOr(err)
	}
	defer func() { _ = body.Close() }()

	events := json.NewDecoder(body)
	for {
		var event struct {
			Type   string          `json:"type"`
			Object json.RawMessage `json:"object"`
		}
		if events.Decode(&event) != nil {
			return nil
		}
		if event.Type == "ERROR" {
			var refused apiError
			if err := json.Unmarshal(event.Object, &refused); err != nil {
				return fmt.Errorf("parse a watch error: %w", err)
			}
			return expiredOr(&refused)
		}
		var item T
		if err := json.Unmarshal(event.Object, &item); err != nil {
			return fmt.Errorf("parse a change: %w", err)
		}
		m.apply(event.Type, item)
		if event.Type != "BOOKMARK" {
			onChange()
		}
	}
}

// refresh reads every object again. The metrics API has no watch.
func (m *mirror[T]) refresh(ctx context.Context, p *proxy) {
	ctx, cancel := context.WithTimeout(ctx, usageTime)
	defer cancel()
	err := m.list(ctx, p)
	if errors.Is(err, context.Canceled) {
		return
	}
	if err != nil {
		m.replace(nil, "")
	}
	m.answered(err)
}

func expiredOr(err error) error {
	if hasCode(err, http.StatusGone) {
		return errExpired
	}
	return err
}

func (m *mirror[T]) apply(change string, item T) {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch change {
	case "ADDED", "MODIFIED":
		m.items[item.key()] = item
	case "DELETED":
		delete(m.items, item.key())
	}
	m.seen = item.version()
}

func (m *mirror[T]) replace(items map[string]T, version string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.items, m.seen = items, version
}

// all returns the objects in a stable order.
func (m *mirror[T]) all() []T {
	m.mu.Lock()
	defer m.mu.Unlock()
	keys := make([]string, 0, len(m.items))
	for key := range m.items {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	items := make([]T, len(keys))
	for i, key := range keys {
		items[i] = m.items[key]
	}
	return items
}

// source tells whether one kind of object could be read, and logs when that changes.
type source struct {
	name    string
	context string

	mu     sync.Mutex
	isDone bool // It has answered since the link came up, with objects or with an error.
	err    error
}

func (s *source) reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.isDone = false
}

func (s *source) answered(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	before := s.err
	s.isDone, s.err = true, err
	switch {
	case err == nil && before != nil:
		slog.Info("source is back", "context", s.context, "source", s.name)
	case err == nil || (before != nil && before.Error() == err.Error()):
	case hasCode(err, http.StatusNotFound):
		slog.Info("source is not installed", "context", s.context, "source", s.name)
	default:
		slog.Warn("source is missing", "context", s.context, "source", s.name, "reason", err)
	}
}

// status returns nil for the reason when nothing is wrong. A kind of object that the cluster does not serve
// at all is not missing, because many clusters run without cert-manager or the metrics server.
func (s *source) status() (isDone bool, missing *model.MissingSource) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil && !hasCode(s.err, http.StatusNotFound) {
		missing = &model.MissingSource{Source: s.name, Reason: s.err.Error()}
	}
	return s.isDone, missing
}

func pause(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}
