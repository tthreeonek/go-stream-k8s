package service

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/tthreeonek/go-stream-k8s/internal/analytics"
	"github.com/tthreeonek/go-stream-k8s/internal/cache"
	"github.com/tthreeonek/go-stream-k8s/internal/observability"
)

func TestIngestAndAnalyze(t *testing.T) {
	reg := prometheus.NewRegistry()
	obs := observability.NewMetrics(reg)
	app := New(analytics.NewEngine(50), cache.New("", "", time.Second), obs, 4)
	defer app.Close()
	ts := httptest.NewServer(app.Handler())
	defer ts.Close()
	body, _ := json.Marshal(analytics.Sample{Timestamp: 1, CPU: 20, RPS: 10})
	response, err := http.Post(ts.URL+"/metrics", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusAccepted {
		t.Fatalf("status=%d", response.StatusCode)
	}
	response.Body.Close()
	// Wait for the asynchronous worker to consume the sample.
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		response, err = http.Get(ts.URL + "/analyze?cache=off")
		if err != nil {
			t.Fatal(err)
		}
		if response.StatusCode == http.StatusOK {
			response.Body.Close()
			return
		}
		response.Body.Close()
		time.Sleep(time.Millisecond)
	}
	t.Fatal("sample was not processed")
}

func TestIngestRejectsInvalidBodies(t *testing.T) {
	sample := `{"timestamp":1,"cpu":0,"rps":0}`
	cases := map[string]string{
		"missing cpu": `{"timestamp":1,"rps":0}`,
		"null rps":    `{"timestamp":1,"cpu":0,"rps":null}`,
		"extra value": sample + ` {}`,
		"over limit":  sample + strings.Repeat(" ", 4096),
	}
	app := New(analytics.NewEngine(50), cache.New("", "", time.Second), observability.NewMetrics(prometheus.NewRegistry()), 4)
	defer app.Close()
	handler := app.Handler()
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/metrics", strings.NewReader(body)))
			if w.Code != http.StatusBadRequest {
				t.Fatalf("status=%d, body=%s", w.Code, w.Body)
			}
		})
	}
}

func TestHealthDoesNotNeedRedis(t *testing.T) {
	reg := prometheus.NewRegistry()
	app := New(analytics.NewEngine(50), cache.New("invalid:6379", "", time.Second), observability.NewMetrics(reg), 1)
	defer app.Close()
	record := httptest.NewRecorder()
	app.Handler().ServeHTTP(record, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if record.Code != http.StatusOK {
		t.Fatalf("status=%d", record.Code)
	}
}
