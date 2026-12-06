package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/tthreeonek/go-stream-k8s/internal/analytics"
	"github.com/tthreeonek/go-stream-k8s/internal/cache"
	"github.com/tthreeonek/go-stream-k8s/internal/observability"
)

type Service struct {
	engine   *analytics.Engine
	cache    *cache.Store
	obs      *observability.Metrics
	queue    chan analytics.Sample
	closed   chan struct{}
	instance string
}

func New(engine *analytics.Engine, store *cache.Store, obs *observability.Metrics, queueSize int) *Service {
	if queueSize < 1 {
		queueSize = 256
	}
	instance := os.Getenv("POD_NAME")
	if instance == "" {
		instance = os.Getenv("HOSTNAME")
	}
	if instance == "" {
		instance = "local"
	}
	s := &Service{engine: engine, cache: store, obs: obs, queue: make(chan analytics.Sample, queueSize), closed: make(chan struct{}), instance: instance}
	go s.worker()
	return s
}

func (s *Service) worker() {
	for {
		select {
		case sample := <-s.queue:
			s.obs.QueueDepth.Set(float64(len(s.queue)))
			result := s.engine.Add(sample)
			if result.Anomaly {
				s.obs.Anomalies.Inc()
			}
			s.obs.Predictions.Inc()
			// Publish the latest processed snapshot so another API replica can
			// answer GET /analyze after a load-balancer hop.
			if s.cache.Available() {
				if body, err := json.Marshal(result); err == nil {
					if err := s.cache.Set(context.Background(), "stream:global:latest", body); err != nil {
						log.Printf("redis latest set: %v", err)
					}
				}
			}
		case <-s.closed:
			return
		}
	}
}

func (s *Service) Close() { close(s.closed) }

func (s *Service) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.health)
	mux.Handle("GET /metrics", promhttp.HandlerFor(prometheus.DefaultGatherer, promhttp.HandlerOpts{}))
	mux.HandleFunc("GET /analyze", s.analyze)
	mux.HandleFunc("POST /metrics", s.ingest)
	mux.HandleFunc("POST /analyze", s.ingest)
	return s.instrument(mux)
}

func (s *Service) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "queue_depth": len(s.queue)})
}

func (s *Service) ingest(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Timestamp int64    `json:"timestamp"`
		CPU       *float64 `json:"cpu"`
		RPS       *float64 `json:"rps"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		writeDecodeError(w, err)
		return
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		writeDecodeError(w, err)
		return
	}
	if input.Timestamp <= 0 || input.CPU == nil || input.RPS == nil || *input.CPU < 0 || *input.RPS < 0 || *input.CPU > 1000 || *input.RPS > 1e9 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "timestamp must be positive; cpu must be 0..1000 and rps 0..1e9"})
		return
	}
	sample := analytics.Sample{Timestamp: input.Timestamp, CPU: *input.CPU, RPS: *input.RPS}
	select {
	case s.queue <- sample:
		s.obs.QueueDepth.Set(float64(len(s.queue)))
		// Analytics is asynchronous; return accepted sample and queue state quickly.
		writeJSON(w, http.StatusAccepted, map[string]any{"accepted": true, "queue_depth": len(s.queue)})
	default:
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "processing queue is full"})
	}
}

func (s *Service) analyze(w http.ResponseWriter, r *http.Request) {
	// Read the local engine first. If a load-balancer hop reaches a replica
	// whose local window is empty, Redis provides the last processed snapshot.
	var latest analytics.Result
	if !s.latest(&latest) {
		if !strings.EqualFold(r.URL.Query().Get("cache"), "off") && s.cache.Available() {
			if body, hit, err := s.cache.Get(r.Context(), "stream:global:latest"); err == nil && hit && json.Unmarshal(body, &latest) == nil {
				s.obs.CacheRequests.WithLabelValues("hit").Inc()
				writeJSON(w, http.StatusOK, latest)
				return
			}
			s.obs.CacheRequests.WithLabelValues("miss").Inc()
		}
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no samples processed"})
		return
	}
	if strings.EqualFold(r.URL.Query().Get("cache"), "off") || !s.cache.Available() {
		s.obs.CacheRequests.WithLabelValues("bypass").Inc()
		writeJSON(w, http.StatusOK, latest)
		return
	}
	fingerprint, _ := json.Marshal(latest)
	digest := sha256.Sum256(fingerprint)
	key := "stream:" + s.instance + ":latest:" + strconv.FormatInt(latest.Sample.Timestamp, 10) + ":" + hex.EncodeToString(digest[:8])
	var result analytics.Result
	body, hit, err := s.cache.Get(r.Context(), key)
	if err != nil {
		s.obs.CacheRequests.WithLabelValues("error").Inc()
		log.Printf("redis get: %v", err)
	} else if hit {
		if json.Unmarshal(body, &result) == nil {
			s.obs.CacheRequests.WithLabelValues("hit").Inc()
			writeJSON(w, http.StatusOK, result)
			return
		}
		s.obs.CacheRequests.WithLabelValues("error").Inc()
	} else {
		s.obs.CacheRequests.WithLabelValues("miss").Inc()
	}
	body, err = json.Marshal(latest)
	if err == nil {
		if err = s.cache.Set(r.Context(), key, body); err != nil {
			log.Printf("redis set: %v", err)
		}
	}
	writeJSON(w, http.StatusOK, latest)
}

func (s *Service) latest(dst *analytics.Result) bool {
	result, ok := s.engine.Latest()
	if ok {
		*dst = result
	}
	return ok
}

func (s *Service) instrument(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		recorder := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(recorder, r)
		route := metricRoute(r.URL.Path)
		code := strconv.Itoa(recorder.status)
		method := metricMethod(r.Method)
		s.obs.Requests.WithLabelValues(route, method, code).Inc()
		s.obs.Duration.WithLabelValues(route, method).Observe(time.Since(started).Seconds())
	})
}

func metricRoute(path string) string {
	switch path {
	case "/metrics", "/analyze", "/healthz":
		return path
	default:
		return "__other__"
	}
}

func metricMethod(method string) string {
	switch method {
	case http.MethodGet, http.MethodPost:
		return method
	default:
		return "OTHER"
	}
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int)           { w.status = code; w.ResponseWriter.WriteHeader(code) }
func (w *statusWriter) Write(body []byte) (int, error) { return w.ResponseWriter.Write(body) }

func writeDecodeError(w http.ResponseWriter, err error) {
	message := "invalid JSON body"
	if err == io.EOF {
		message = "request body is required"
	}
	writeJSON(w, http.StatusBadRequest, map[string]string{"error": message})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
