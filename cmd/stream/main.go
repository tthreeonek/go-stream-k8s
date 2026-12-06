package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"net/http/pprof"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/tthreeonek/go-stream-k8s/internal/analytics"
	"github.com/tthreeonek/go-stream-k8s/internal/cache"
	"github.com/tthreeonek/go-stream-k8s/internal/observability"
	"github.com/tthreeonek/go-stream-k8s/internal/service"
)

func main() {
	addr := ":" + env("PORT", "8080")
	queueSize := envInt("QUEUE_SIZE", 1024)
	store := cache.New(os.Getenv("REDIS_ADDR"), os.Getenv("REDIS_PASSWORD"), 30*time.Second)
	metrics := observability.NewMetrics(prometheus.DefaultRegisterer)
	app := service.New(analytics.NewEngine(50), store, metrics, queueSize)
	server := &http.Server{Addr: addr, Handler: app.Handler(), ReadHeaderTimeout: 2 * time.Second, ReadTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second, IdleTimeout: 60 * time.Second}
	go func() {
		log.Printf("stream service listening on %s (redis=%t)", addr, store.Enabled())
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatal(err)
		}
	}()
	pprofServer := &http.Server{Addr: env("PPROF_ADDR", ":6060"), Handler: pprofMux(), ReadHeaderTimeout: 2 * time.Second}
	if strings.EqualFold(env("ENABLE_PPROF", "false"), "true") || env("ENABLE_PPROF", "false") == "1" {
		go func() {
			log.Printf("pprof listening on %s", pprofServer.Addr)
			if err := pprofServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				log.Printf("pprof: %v", err)
			}
		}()
	}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = server.Shutdown(ctx)
	_ = pprofServer.Shutdown(ctx)
	app.Close()
	_ = store.Close()
}

func pprofMux() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /debug/pprof/", pprof.Index)
	mux.HandleFunc("GET /debug/pprof/cmdline", pprof.Cmdline)
	mux.HandleFunc("GET /debug/pprof/profile", pprof.Profile)
	mux.HandleFunc("GET /debug/pprof/symbol", pprof.Symbol)
	mux.HandleFunc("GET /debug/pprof/trace", pprof.Trace)
	return mux
}

func env(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}
func envInt(key string, fallback int) int {
	value, err := strconv.Atoi(env(key, ""))
	if err != nil || value < 1 {
		return fallback
	}
	return value
}
