package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"strings"
	"time"

	"github.com/mattmartinez/Culture/internal/model"
	"github.com/mattmartinez/Culture/internal/sim"
)

// LiveProvider abstracts Kubernetes access so the HTTP server is easy to test.
type LiveProvider interface {
	ListContexts(ctx context.Context) ([]model.ContextInfo, error)
	FetchSnapshot(ctx context.Context, contextID string) (*model.ClusterSnapshot, error)
	WatchChanges(ctx context.Context, contextID string, onChange func())
}

// Config configures the Culture HTTP server.
type Config struct {
	Live           LiveProvider
	StaticFS       fs.FS
	DefaultDemo    bool
	DefaultContext string
	PollInterval   time.Duration
}

// Server serves the Culture UI and real-time cluster API.
type Server struct {
	cfg Config
	mux *http.ServeMux
}

// New constructs a configured Culture Server.
func New(cfg Config) *Server {
	if cfg.PollInterval <= 0 {
		cfg.PollInterval = 5 * time.Second
	}
	s := &Server{
		cfg: cfg,
		mux: http.NewServeMux(),
	}
	s.routes()
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mux.ServeHTTP(w, r)
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /api/contexts", s.handleContexts)
	s.mux.HandleFunc("GET /api/snapshot", s.handleSnapshot)
	s.mux.HandleFunc("GET /api/stream", s.handleStream)

	if s.cfg.StaticFS != nil {
		fileServer := http.FileServer(http.FS(s.cfg.StaticFS))
		s.mux.Handle("GET /", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasPrefix(r.URL.Path, "/fonts/") {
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
	}

	if s.cfg.Live != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		live, err := s.cfg.Live.ListContexts(ctx)
		if err != nil {
			payload.LiveError = err.Error()
		} else if len(live) > 0 {
			if s.cfg.DefaultContext != "" {
				for i := range live {
					live[i].Current = live[i].ID == s.cfg.DefaultContext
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
	source := r.URL.Query().Get("source")
	contextID := r.URL.Query().Get("context")

	snap, err := s.fetchSnapshot(r.Context(), source, contextID)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

func (s *Server) handleStream(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}

	source := r.URL.Query().Get("source")
	contextID := r.URL.Query().Get("context")

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	sendSnapshot := func() {
		snap, err := s.fetchSnapshot(r.Context(), source, contextID)
		if err != nil {
			errPayload, _ := json.Marshal(map[string]string{"error": err.Error()})
			_, _ = fmt.Fprintf(w, "event: error\ndata: %s\n\n", errPayload)
			flusher.Flush()
			return
		}
		data, err := json.Marshal(snap)
		if err != nil {
			return
		}
		_, _ = fmt.Fprintf(w, "event: snapshot\ndata: %s\n\n", data)
		flusher.Flush()
	}

	sendSnapshot()

	if source == "simulation" || s.cfg.Live == nil {
		keepalive := time.NewTicker(25 * time.Second)
		defer keepalive.Stop()
		for {
			select {
			case <-r.Context().Done():
				return
			case <-keepalive.C:
				_, _ = fmt.Fprint(w, ": ping\n\n")
				flusher.Flush()
			}
		}
	}

	changeCh := make(chan struct{}, 1)
	watchCtx, cancelWatch := context.WithCancel(r.Context())
	defer cancelWatch()

	go s.cfg.Live.WatchChanges(watchCtx, contextID, func() {
		select {
		case changeCh <- struct{}{}:
		default:
		}
	})

	pollTicker := time.NewTicker(s.cfg.PollInterval)
	defer pollTicker.Stop()

	var debounce *time.Timer
	var debounceCh <-chan time.Time

	for {
		select {
		case <-r.Context().Done():
			if debounce != nil {
				debounce.Stop()
			}
			return
		case <-changeCh:
			if debounce == nil {
				debounce = time.NewTimer(250 * time.Millisecond)
				debounceCh = debounce.C
			} else {
				if !debounce.Stop() {
					select {
					case <-debounce.C:
					default:
					}
				}
				debounce.Reset(250 * time.Millisecond)
			}
		case <-debounceCh:
			debounce = nil
			debounceCh = nil
			sendSnapshot()
		case <-pollTicker.C:
			sendSnapshot()
		}
	}
}

func (s *Server) fetchSnapshot(ctx context.Context, source, contextID string) (*model.ClusterSnapshot, error) {
	if source == "simulation" || (source == "" && s.cfg.Live == nil) {
		return sim.Snapshot(contextID)
	}
	if s.cfg.Live == nil {
		return nil, fmt.Errorf("live Kubernetes provider is unavailable")
	}
	return s.cfg.Live.FetchSnapshot(ctx, contextID)
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
