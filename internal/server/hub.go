package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/mattmartinez/Culture/internal/history"
	"github.com/mattmartinez/Culture/internal/model"
	"github.com/mattmartinez/Culture/internal/record"
)

const (
	// A reloaded page comes back within this time.
	idleTime = 30 * time.Second
	// Another Culture may stop, and then this one can record.
	recordRetry = time.Minute
)

var errStopping = errors.New("Culture is shutting down")

// hub reads each cluster once and shares the updates with every open tab and with the recording.
type hub struct {
	ctx     context.Context
	live    LiveProvider
	poll    time.Duration
	store   *record.Store
	running sync.WaitGroup

	mu    sync.Mutex
	rooms map[string]*room
}

// room holds what the tabs of one cluster need.
type room struct {
	hub     *hub
	cluster model.ContextInfo
	watched chan bool
	stop    context.CancelFunc

	mu       sync.Mutex
	viewers  map[chan []byte]bool
	isClosed bool
	idle     *time.Timer
	snapshot []byte // the newest one, in JSON
	seenAt   time.Time
	problem  string

	usage    history.Store
	recorder *record.Recorder
	triedAt  time.Time
}

func newHub(ctx context.Context, live LiveProvider, poll time.Duration, store *record.Store) *hub {
	return &hub{ctx: ctx, live: live, poll: poll, store: store, rooms: map[string]*room{}}
}

// open returns the room of a cluster and starts to follow the cluster when nobody did before.
func (h *hub) open(cluster model.ContextInfo) *room {
	h.mu.Lock()
	defer h.mu.Unlock()
	if r := h.rooms[cluster.ID]; r != nil {
		return r
	}
	ctx, stop := context.WithCancel(h.ctx)
	r := &room{hub: h, cluster: cluster, stop: stop, watched: make(chan bool, 1), viewers: map[chan []byte]bool{}}
	h.rooms[cluster.ID] = r
	h.running.Add(1)
	go func() {
		defer h.running.Done()
		h.live.Follow(ctx, cluster, h.poll, r.watched, r.update)
		r.mu.Lock()
		if r.idle != nil {
			r.idle.Stop()
		}
		r.isClosed = true
		r.recorder.Close()
		r.mu.Unlock()
	}()
	return r
}

// join gives a tab the newest state right away and every later one as it comes. A slow tab skips some.
func (h *hub) join(cluster model.ContextInfo) (updates <-chan []byte, leave func(), err error) {
	for h.ctx.Err() == nil {
		if updates, leave, ok := h.open(cluster).join(); ok {
			return updates, leave, nil
		}
	}
	return nil, nil, errStopping
}

// newest waits for the first answer of a cluster that nobody follows yet.
func (h *hub) newest(ctx context.Context, cluster model.ContextInfo) (json.RawMessage, error) {
	updates, leave, err := h.join(cluster)
	if err != nil {
		return nil, err
	}
	defer leave()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-updates:
	}
	r := h.open(cluster)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.problem != "" {
		return nil, errors.New(r.problem)
	}
	return r.snapshot, nil
}

func (r *room) join() (updates <-chan []byte, leave func(), ok bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.isClosed {
		return nil, nil, false
	}
	if r.idle != nil {
		r.idle.Stop()
	}
	tab := make(chan []byte, 1)
	r.viewers[tab] = true
	r.setWatched(true)
	// An older state could be wrong by now, and a new one is only a moment away.
	if r.problem != "" || time.Since(r.seenAt) < 2*r.hub.poll {
		tab <- r.message()
	}
	return tab, func() { r.leave(tab) }, true
}

func (r *room) leave(tab chan []byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.viewers, tab)
	if len(r.viewers) > 0 {
		return
	}
	r.setWatched(false)
	if r.hub.store == nil {
		r.idle = time.AfterFunc(idleTime, r.closeIfIdle)
	}
}

func (r *room) closeIfIdle() {
	r.hub.mu.Lock()
	defer r.hub.mu.Unlock()
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.viewers) > 0 || r.isClosed {
		return
	}
	r.isClosed = true
	r.stop()
	delete(r.hub.rooms, r.cluster.ID)
}

// setWatched replaces a word that the follower has not heard yet.
func (r *room) setWatched(watched bool) {
	select {
	case <-r.watched:
	default:
	}
	r.watched <- watched
}

// update takes one snapshot, or the reason why there is none, and passes it on.
func (r *room) update(snap *model.ClusterSnapshot, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err != nil {
		r.problem = err.Error()
		r.recorder.Silence(time.Now(), r.problem)
	} else {
		r.usage.Record(snap)
		r.record(snap)
		data, err := json.Marshal(snap)
		if err != nil {
			slog.Error("can't encode a snapshot", "context", r.cluster.ID, "err", err)
			return
		}
		r.snapshot, r.seenAt, r.problem = data, snap.UpdatedAt, ""
	}
	message := r.message()
	for tab := range r.viewers {
		select {
		case <-tab:
		default:
		}
		tab <- message
	}
}

func (r *room) record(snap *model.ClusterSnapshot) {
	if r.hub.store == nil {
		return
	}
	if r.recorder == nil && time.Since(r.triedAt) > recordRetry {
		r.triedAt = time.Now()
		recorder, err := r.hub.store.Start(r.cluster)
		if errors.Is(err, record.ErrBusy) {
			slog.Info("not recording", "context", r.cluster.ID, "reason", err)
		} else if err != nil {
			slog.Warn("can't record", "context", r.cluster.ID, "err", err)
		}
		r.recorder = recorder
	}
	snap.MarkCount = r.recorder.Add(snap, r.usage.Series)
}

// message holds the newest snapshot, and the reason when that is no longer how the cluster is now.
func (r *room) message() []byte {
	var message bytes.Buffer
	if r.snapshot != nil {
		message.Write(snapshotMessage(r.snapshot))
	}
	if r.problem != "" {
		problem := model.Problem{Error: r.problem}
		if r.snapshot != nil {
			age := time.Since(r.seenAt).Seconds()
			problem.AgeSec = &age
		}
		data, _ := json.Marshal(problem)
		fmt.Fprintf(&message, "event: problem\ndata: %s\n\n", data)
	}
	return message.Bytes()
}

func snapshotMessage(data []byte) []byte {
	return fmt.Appendf(nil, "event: snapshot\ndata: %s\n\n", data)
}
