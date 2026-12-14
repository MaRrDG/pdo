// Command pdo serves the PDO Studio proof-of-concept demo.
package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"pdo/internal/app"
	"pdo/internal/realtime"
	"pdo/internal/seed"
	"pdo/internal/store"
	"pdo/internal/web"
)

func main() {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	stop := make(chan struct{})
	// One store, app, bus and presence hub per seeded project: writes, change
	// requests, presence, cursors, limits and Reset never cross projects.
	var projects []web.Project
	for _, e := range seed.Projects() {
		bus := realtime.NewBus()
		hub := realtime.NewHub(bus)
		go hub.Run(stop)
		projects = append(projects, web.Project{App: app.New(store.NewMemory(e.Build()), bus), Bus: bus, Hub: hub})
	}
	srv := web.NewMulti(web.Options{StreamDelay: 350 * time.Millisecond, Heartbeat: 15 * time.Second}, projects...)
	liveCtx, stopLive := context.WithCancel(context.Background())
	liveDone := make(chan struct{})
	go func() { srv.Run(liveCtx); close(liveDone) }() // cursor coalescing + simulated teammate

	httpSrv := &http.Server{Addr: ":" + port, Handler: logRequests(srv.Handler()),
		// No WriteTimeout: SSE streams are long-lived (the stream handler exits on
		// write error / client disconnect and clears its own read deadline).
		ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second, IdleTimeout: 120 * time.Second, MaxHeaderBytes: 64 << 10}
	go func() {
		log.Printf("PDO Studio demo listening on :%s (%d projects)", port, len(projects))
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatal(err)
		}
	}()
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	<-sig
	close(stop)
	stopLive()
	<-liveDone
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(ctx)
}

func logRequests(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		h.ServeHTTP(w, r)
		if r.URL.Path != "/healthz" && !strings.HasSuffix(r.URL.Path, "/cursor") {
			log.Printf("%s %s %s", r.Method, r.URL.Path, time.Since(start).Round(time.Millisecond))
		}
	})
}
