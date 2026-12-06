package observability

import "github.com/prometheus/client_golang/prometheus"

// Metrics contains all application-level Prometheus collectors.
type Metrics struct {
	Requests      *prometheus.CounterVec
	Duration      *prometheus.HistogramVec
	Anomalies     prometheus.Counter
	Predictions   prometheus.Counter
	CacheRequests *prometheus.CounterVec
	QueueDepth    prometheus.Gauge
}

func NewMetrics(reg prometheus.Registerer) *Metrics {
	m := &Metrics{
		Requests:      prometheus.NewCounterVec(prometheus.CounterOpts{Name: "stream_http_requests_total", Help: "HTTP requests handled by route, method and status."}, []string{"route", "method", "code"}),
		Duration:      prometheus.NewHistogramVec(prometheus.HistogramOpts{Name: "stream_http_request_duration_seconds", Help: "HTTP request duration.", Buckets: []float64{.0001, .00025, .0005, .001, .0025, .005, .01, .025, .05, .1, .25, .5, 1, 2.5, 5}}, []string{"route", "method"}),
		Anomalies:     prometheus.NewCounter(prometheus.CounterOpts{Name: "stream_anomalies_total", Help: "Anomalies detected by the streaming analyzer."}),
		Predictions:   prometheus.NewCounter(prometheus.CounterOpts{Name: "stream_predictions_total", Help: "Predictions produced by the streaming analyzer."}),
		CacheRequests: prometheus.NewCounterVec(prometheus.CounterOpts{Name: "stream_cache_requests_total", Help: "Cache operations by result."}, []string{"result"}),
		QueueDepth:    prometheus.NewGauge(prometheus.GaugeOpts{Name: "stream_processing_queue_depth", Help: "Current number of samples waiting for processing."}),
	}
	reg.MustRegister(m.Requests, m.Duration, m.Anomalies, m.Predictions, m.CacheRequests, m.QueueDepth)
	return m
}
