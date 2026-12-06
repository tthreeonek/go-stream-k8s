package analytics

import (
	"math"
	"sync"
)

// Sample is one observation from the streaming metrics source.
type Sample struct {
	Timestamp int64   `json:"timestamp"`
	CPU       float64 `json:"cpu"`
	RPS       float64 `json:"rps"`
}

// Result contains rolling statistics and anomaly/prediction decisions.
type Result struct {
	Sample        Sample  `json:"sample"`
	WindowSize    int     `json:"window_size"`
	AverageCPU    float64 `json:"average_cpu"`
	AverageRPS    float64 `json:"average_rps"`
	StdDevCPU     float64 `json:"stddev_cpu"`
	StdDevRPS     float64 `json:"stddev_rps"`
	ZScoreCPU     float64 `json:"zscore_cpu"`
	ZScoreRPS     float64 `json:"zscore_rps"`
	Anomaly       bool    `json:"anomaly"`
	PredictionCPU float64 `json:"prediction_cpu"`
	PredictionRPS float64 `json:"prediction_rps"`
}

// Engine is a bounded, lock-protected rolling analytics engine.
type Engine struct {
	mu      sync.RWMutex
	window  []Sample
	maxSize int
	latest  Result
}

func NewEngine(size int) *Engine {
	if size < 2 {
		size = 50
	}
	return &Engine{maxSize: size, window: make([]Sample, 0, size)}
}

func (e *Engine) Add(s Sample) Result {
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.window) == e.maxSize {
		copy(e.window, e.window[1:])
		e.window = e.window[:e.maxSize-1]
	}
	e.window = append(e.window, s)
	e.latest = calculate(s, e.window)
	return e.latest
}

func (e *Engine) Latest() (Result, bool) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.latest, len(e.window) > 0
}

func calculate(s Sample, values []Sample) Result {
	var sumCPU, sumRPS float64
	for _, v := range values {
		sumCPU += v.CPU
		sumRPS += v.RPS
	}
	n := float64(len(values))
	avgCPU, avgRPS := sumCPU/n, sumRPS/n
	var varianceCPU, varianceRPS float64
	for _, v := range values {
		varianceCPU += (v.CPU - avgCPU) * (v.CPU - avgCPU)
		varianceRPS += (v.RPS - avgRPS) * (v.RPS - avgRPS)
	}
	stdCPU, stdRPS := math.Sqrt(varianceCPU/n), math.Sqrt(varianceRPS/n)
	zCPU, zRPS := zscore(s.CPU, avgCPU, stdCPU), zscore(s.RPS, avgRPS, stdRPS)
	return Result{
		Sample: s, WindowSize: len(values), AverageCPU: avgCPU, AverageRPS: avgRPS,
		StdDevCPU: stdCPU, StdDevRPS: stdRPS, ZScoreCPU: zCPU, ZScoreRPS: zRPS,
		Anomaly:       math.Abs(zCPU) > 2 || math.Abs(zRPS) > 2,
		PredictionCPU: avgCPU, PredictionRPS: avgRPS,
	}
}

func zscore(value, average, stddev float64) float64 {
	if stddev < 1e-9 {
		return 0
	}
	return (value - average) / stddev
}
