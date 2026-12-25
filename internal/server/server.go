package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/mattmartinez/Culture/internal/model"
	"github.com/mattmartinez/Culture/internal/record"
	"github.com/mattmartinez/Culture/internal/sim"
)

// LiveProvider abstracts Kubernetes access so the HTTP server is easy to test.
type LiveProvider interface {
	ListContexts(ctx context.Context) ([]model.ContextInfo, error)
	// Follow blocks until ctx ends. It calls onUpdate, one call at a time, with a snapshot or with an error.
	Follow(ctx context.Context, cluster model.ContextInfo, poll time.Duration, watched <-chan bool, onUpdate func(*model.ClusterSnapshot, error))
	FetchEvents(ctx context.Context, contextID, namespace, kind, name string) ([]model.EventInfo, error)
	FetchLogs(ctx context.Context, contextID string, query model.LogQuery) (*model.LogPart, error)
}

// Config configures the Culture HTTP server.
type Config struct {
	Live           LiveProvider
	StaticFS       fs.FS
	DefaultDemo    bool
	DefaultContext model.ContextInfo
	PollInterval   time.Duration
	// Recordings is nil when nothing should be recorded.
	Recordings *record.Store
	// Hosts are the names a browser may use besides localhost and plain addresses.
	Hosts []string
}

// Server serves the Culture UI and real-time cluster API.
type Server struct {
	cfg Config
	mux *http.ServeMux
	hub *hub
}

// New constructs a Culture server. It records the default cluster right away and follows clusters until ctx ends.
func New(ctx context.Context, cfg Config) *Server {
	if cfg.PollInterval <= 0 {
		cfg.PollInterval = 5 * time.Second
	}
	s := &Server{cfg: cfg, mux: http.NewServeMux(), hub: newHub(ctx, cfg.Live, cfg.PollInterval, cfg.Recordings)}
	if cfg.Live != nil && cfg.Recordings != nil && !cfg.DefaultDemo && cfg.DefaultContext.ID != "" {
		s.hub.open(cfg.DefaultContext)
	}
	s.routes()
	return s
}

// Wait returns once every cluster is let go and every recording has its proper end.
func (s *Server) Wait() {
	s.hub.running.Wait()
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if host := hostName(r.Host); !s.answersTo(host) {
		slog.Warn("request refused", "host", host, "path", r.URL.Path)
		http.Error(w, fmt.Sprintf("Culture does not answer to the name %q. Start it with --allow-host %s to allow it.", host, host), http.StatusForbidden)
		return
	}
	s.mux.ServeHTTP(w, r)
}

func hostName(hostport string) string {
	host, _, err := net.SplitHostPort(hostport)
	if err != nil {
		host = strings.Trim(hostport, "[]")
	}
	return strings.ToLower(host)
}

// answersTo refuses names Culture does not know. Without this check, a web page could point its own
// name at this address and read the cluster through the visitor's browser.
func (s *Server) answersTo(host string) bool {
	return host == "localhost" || net.ParseIP(host) != nil || slices.Contains(s.cfg.Hosts, host)
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /api/contexts", s.handleContexts)
	s.mux.HandleFunc("GET /api/snapshot", s.handleSnapshot)
	s.mux.HandleFunc("GET /api/stream", s.handleStream)
	s.mux.HandleFunc("GET /api/events", s.handleEvents)
	s.mux.HandleFunc("GET /api/logs", s.handleLogs)
	s.mux.HandleFunc("GET /api/timeline", s.handleTimeline)
	s.mux.HandleFunc("GET /api/replay", s.handleReplay)

	if s.cfg.StaticFS != nil {
		fileServer := http.FileServer(http.FS(s.cfg.StaticFS))
		s.mux.Handle("GET /", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasPrefix(r.URL.Path, "/fonts/") || strings.HasPrefix(r.URL.Path, "/vendor/") {
				w.Header().Set("Cache-Control", "public, max-age=86400")
			} else {
				w.Header().Set("Cache-Control", "no-cache")
			}
			fileServer.ServeHTTP(w, r)
		}))
	}
}

func (s *Server) handleContexts(w http.ResponseWriter, r *http.Request) {
	payload := model.BootstrapPayload{
		DefaultMode: "simulation",
		Live:        []model.ContextInfo{},
		Simulation:  sim.Contexts(),
		RefreshSec:  s.cfg.PollInterval.Seconds(),
		Records:     s.cfg.Recordings != nil,
	}

	if s.cfg.Live != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		live, err := s.cfg.Live.ListContexts(ctx)
		if err != nil {
			payload.LiveError = err.Error()
		} else if len(live) > 0 {
			if slices.ContainsFunc(live, func(c model.ContextInfo) bool { return c.ID == s.cfg.DefaultContext.ID }) {
				for i := range live {
					live[i].Current = live[i].ID == s.cfg.DefaultContext.ID
				}
			}
			payload.Live = live
			if !s.cfg.DefaultDemo {
				payload.DefaultMode = "live"
			}
		}
	}

	writeJSON(w, http.StatusOK, payload)
}

func (s *Server) handleSnapshot(w http.ResponseWriter, r *http.Request) {
	if s.isSimulation(r) {
		snap, err := sim.Snapshot(r.URL.Query().Get("context"))
		if err != nil {
			writeError(w, http.StatusNotFound, err)
			return
		}
		writeJSON(w, http.StatusOK, snap)
		return
	}
	cluster, err := s.clusterOf(r)
	if err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	snap, err := s.hub.newest(r.Context(), cluster)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

func (s *Server) isSimulation(r *http.Request) bool {
	return r.URL.Query().Get("source") == "simulation" || s.cfg.Live == nil
}

// clusterOf finds the cluster that a request names. Without a name it is the default one.
func (s *Server) clusterOf(r *http.Request) (model.ContextInfo, error) {
	id := r.URL.Query().Get("context")
	if s.cfg.Live == nil {
		return model.ContextInfo{}, errors.New("live clusters are off")
	}
	if s.cfg.DefaultContext.ID != "" && (id == "" || id == s.cfg.DefaultContext.ID) {
		return s.cfg.DefaultContext, nil
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	known, err := s.cfg.Live.ListContexts(ctx)
	if err != nil {
		return model.ContextInfo{}, err
	}
	if len(known) == 0 {
		return model.ContextInfo{}, errors.New("no clusters found")
	}
	if id == "" {
		for _, cluster := range known {
			if cluster.Current {
				return cluster, nil
			}
		}
		return known[0], nil
	}
	for _, cluster := range known {
		if cluster.ID == id {
			return cluster, nil
		}
	}
	return model.ContextInfo{}, fmt.Errorf("context %q is not in your kubeconfig", id)
}

func (s *Server) handleTimeline(w http.ResponseWriter, r *http.Request) {
	s.playBack(w, r, func(cluster model.ContextInfo) (any, error) { return s.cfg.Recordings.Timeline(cluster) })
}

func (s *Server) handleReplay(w http.ResponseWriter, r *http.Request) {
	at, err := time.Parse(time.RFC3339Nano, r.URL.Query().Get("at"))
	if err != nil {
		writeError(w, http.StatusBadRequest, errors.New("at needs a time such as 2026-12-24T21:00:00Z"))
		return
	}
	s.playBack(w, r, func(cluster model.ContextInfo) (any, error) { return s.cfg.Recordings.At(cluster, at) })
}

func (s *Server) playBack(w http.ResponseWriter, r *http.Request, read func(model.ContextInfo) (any, error)) {
	if s.isSimulation(r) {
		writeError(w, http.StatusNotFound, errors.New("simulation clusters are not recorded"))
		return
	}
	if s.cfg.Recordings == nil {
		writeError(w, http.StatusNotFound, errors.New("recording is off"))
		return
	}
	cluster, err := s.clusterOf(r)
	if err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	answer, err := read(cluster)
	if err != nil {
		slog.Warn("can't read the recording", "context", cluster.ID, "path", r.URL.Path, "err", err)
		writeError(w, http.StatusNotFound, err)
		return
	}
	writeJSON(w, http.StatusOK, answer)
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	source := r.URL.Query().Get("source")
	contextID := r.URL.Query().Get("context")
	namespace := r.URL.Query().Get("namespace")
	kind := r.URL.Query().Get("kind")
	name := r.URL.Query().Get("name")

	if !validNames(namespace, name) || name == "" {
		writeError(w, http.StatusBadRequest, errors.New("that is not a Kubernetes object name"))
		return
	}
	if source == "simulation" || s.cfg.Live == nil {
		writeJSON(w, http.StatusOK, model.EventsPayload{Events: sim.Events(kind, name)})
		return
	}

	if contextID == "" {
		contextID = s.cfg.DefaultContext.ID
	}
	events, err := s.cfg.Live.FetchEvents(r.Context(), contextID, namespace, kind, name)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, model.EventsPayload{Events: events})
}

func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	source := r.URL.Query().Get("source")
	contextID := r.URL.Query().Get("context")
	query := model.LogQuery{
		Namespace: r.URL.Query().Get("namespace"),
		Pod:       r.URL.Query().Get("pod"),
		Container: r.URL.Query().Get("container"),
		Earlier:   r.URL.Query().Get("run") == "earlier",
		FromStart: r.URL.Query().Get("part") == "start",
	}
	if !validNames(query.Namespace, query.Pod, query.Container) || query.Pod == "" {
		writeError(w, http.StatusBadRequest, errors.New("that is not a Kubernetes pod name"))
		return
	}

	fetch := sim.Logs
	if source != "simulation" && s.cfg.Live != nil {
		if contextID == "" {
			contextID = s.cfg.DefaultContext.ID
		}
		fetch = s.cfg.Live.FetchLogs
	}
	part, err := fetch(r.Context(), contextID, query)
	if err != nil {
		slog.Warn("logs failed", "context", contextID, "namespace", query.Namespace, "pod", query.Pod, "container", query.Container, "err", err)
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, part)
}

var kubernetesName = regexp.MustCompile(`^([a-z0-9]([-a-z0-9.]{0,251}[a-z0-9])?)?$`)

func validNames(names ...string) bool {
	return !slices.ContainsFunc(names, func(name string) bool { return !kubernetesName.MatchString(name) })
}

func (s *Server) handleStream(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}

	updates, leave, err := s.follow(r)
	if err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	defer leave()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	flusher.Flush()

	// A comment keeps the stream open while a cluster has nothing new.
	keepalive := time.NewTicker(25 * time.Second)
	defer keepalive.Stop()
	for {
		message := []byte(": ping\n\n")
		select {
		case <-r.Context().Done():
			return
		case message = <-updates:
		case <-keepalive.C:
		}
		if _, err := w.Write(message); err != nil {
			return
		}
		flusher.Flush()
	}
}

func (s *Server) follow(r *http.Request) (updates <-chan []byte, leave func(), err error) {
	if !s.isSimulation(r) {
		cluster, err := s.clusterOf(r)
		if err != nil {
			return nil, nil, err
		}
		updates, leave = s.hub.join(cluster)
		return updates, leave, nil
	}
	snap, err := sim.Snapshot(r.URL.Query().Get("context"))
	if err != nil {
		return nil, nil, err
	}
	data, err := json.Marshal(snap)
	if err != nil {
		return nil, nil, err
	}
	once := make(chan []byte, 1)
	once <- snapshotMessage(data)
	return once, func() {}, nil
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
