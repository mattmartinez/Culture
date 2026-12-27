package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	"github.com/mattmartinez/Culture/internal/k8s"
	"github.com/mattmartinez/Culture/internal/model"
	"github.com/mattmartinez/Culture/internal/record"
	"github.com/mattmartinez/Culture/internal/server"
	"github.com/mattmartinez/Culture/web"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "culture:", err)
		os.Exit(1)
	}
}

func run() error {
	addr := flag.String("addr", "127.0.0.1:7314", "HTTP listen address")
	allowHost := flag.String("allow-host", "", "Comma-separated names that browsers may use to reach Culture, such as culture.lan")
	kubeconfig := flag.String("kubeconfig", "", "Path to kubeconfig file (defaults to KUBECONFIG or ~/.kube/config)")
	contextName := flag.String("context", "", "Initial Kubernetes context name (defaults to the current one)")
	demo := flag.Bool("demo", false, "Start in simulation mode instead of live cluster mode")
	poll := flag.Duration("poll", 5*time.Second, "Live metrics refresh interval")
	recordDir := flag.String("record-dir", "", "Folder for cluster recordings (defaults to the user state directory)")
	keepDays := flag.Int("keep-days", 7, "Days to keep cluster recordings (0 turns recording off)")
	verbose := flag.Bool("debug", false, "Log every step")
	showVersion := flag.Bool("version", false, "Print the version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Println("culture", version())
		return nil
	}
	if *verbose {
		slog.SetLogLoggerLevel(slog.LevelDebug)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	client := k8s.NewClient(*kubeconfig)
	startIn, err := startContext(ctx, client, *contextName, *demo)
	if err != nil {
		return err
	}
	recordings, err := openRecordings(*recordDir, *keepDays)
	if err != nil {
		return err
	}

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		return err
	}
	srv := server.New(ctx, server.Config{
		Live:           client,
		StaticFS:       web.StaticFS(),
		DefaultDemo:    *demo,
		DefaultContext: startIn,
		PollInterval:   *poll,
		Recordings:     recordings,
		Hosts:          ownNames(*addr, *allowHost),
	})
	httpServer := &http.Server{
		Handler:           srv,
		ReadHeaderTimeout: 10 * time.Second,
		// Live streams never end on their own, so they must see the shutdown signal.
		BaseContext: func(net.Listener) context.Context { return ctx },
	}

	mode := "live"
	if *demo {
		mode = "simulation"
	}
	fmt.Printf("CULTURE %s listening on http://%s (initial mode: %s)\n", version(), ln.Addr(), mode)

	failed := make(chan error, 1)
	go func() { failed <- httpServer.Serve(ln) }()
	select {
	case err := <-failed:
		stop()
		srv.Wait()
		return err
	case <-ctx.Done():
	}
	slog.Debug("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err = httpServer.Shutdown(shutdownCtx)
	srv.Wait()
	return err
}

func openRecordings(dir string, days int) (*record.Store, error) {
	if days < 0 {
		return nil, fmt.Errorf("--keep-days must be 0 or more, got %d", days)
	}
	if days == 0 {
		return nil, nil
	}
	if dir == "" {
		var err error
		dir, err = record.DefaultDir()
		if err != nil {
			return nil, err
		}
	}
	return record.Open(dir, days)
}

type contextLister interface {
	ListContexts(ctx context.Context) ([]model.ContextInfo, error)
}

// startContext picks the cluster to open first. A name that does not exist is an error,
// because opening another cluster instead would mislead the reader.
func startContext(ctx context.Context, live contextLister, wanted string, demo bool) (model.ContextInfo, error) {
	contexts, err := live.ListContexts(ctx)
	if err != nil && demo {
		slog.Info("live clusters are off", "reason", err)
		return model.ContextInfo{}, nil
	}
	if err != nil {
		return model.ContextInfo{}, fmt.Errorf("%w. Start with --demo to see the simulated clusters", err)
	}
	current := contexts[0]
	known := make([]string, 0, len(contexts))
	for _, c := range contexts {
		if c.ID == wanted {
			return c, nil
		}
		if c.Current {
			current = c
		}
		known = append(known, c.ID)
	}
	if wanted != "" {
		return model.ContextInfo{}, fmt.Errorf("context %q is not in your kubeconfig, which has %s", wanted, strings.Join(known, ", "))
	}
	return current, nil
}

// ownNames lists the names this server answers to, from --allow-host, --addr, and the machine itself.
func ownNames(addr, allowed string) []string {
	listen, _, _ := net.SplitHostPort(addr)
	machine, _ := os.Hostname()
	var names []string
	for _, name := range append(strings.Split(allowed, ","), listen, machine) {
		if name = strings.ToLower(strings.TrimSpace(name)); name != "" {
			names = append(names, name)
		}
	}
	return names
}

func version() string {
	info, ok := debug.ReadBuildInfo()
	if !ok || info.Main.Version == "" {
		return "unknown"
	}
	return info.Main.Version
}
