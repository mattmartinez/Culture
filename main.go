package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/mattmartinez/Culture/internal/k8s"
	"github.com/mattmartinez/Culture/internal/server"
	"github.com/mattmartinez/Culture/web"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:7314", "HTTP listen address")
	kubeconfig := flag.String("kubeconfig", "", "Path to kubeconfig file (defaults to KUBECONFIG or ~/.kube/config)")
	contextName := flag.String("context", "", "Initial Kubernetes context name")
	demo := flag.Bool("demo", false, "Start in simulation mode instead of live cluster mode")
	poll := flag.Duration("poll", 5*time.Second, "Live metrics refresh interval")
	flag.Parse()

	client := k8s.NewClient(*kubeconfig)
	srv := server.New(server.Config{
		Live:           client,
		StaticFS:       web.StaticFS(),
		DefaultDemo:    *demo,
		DefaultContext: *contextName,
		PollInterval:   *poll,
	})

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		log.Fatalf("listen %s: %v", *addr, err)
	}

	httpServer := &http.Server{
		Handler:           srv,
		ReadHeaderTimeout: 10 * time.Second,
	}

	mode := "live"
	if *demo {
		mode = "simulation"
	}
	fmt.Printf("CULTURE listening on http://%s (initial mode: %s)\n", ln.Addr().String(), mode)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go func() {
		if err := httpServer.Serve(ln); err != nil && err != http.ErrServerClosed {
			log.Fatalf("http server error: %v", err)
		}
	}()

	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = httpServer.Shutdown(shutdownCtx)
}
