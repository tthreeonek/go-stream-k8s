// Command streambench reproduces bounded, constant-rate tests on a local stand.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"sort"
	"sync"
	"time"
)

type result struct {
	status int
	d      time.Duration
}

type summary struct {
	URL           string      `json:"url"`
	Host          string      `json:"host,omitempty"`
	Method        string      `json:"method"`
	Started       time.Time   `json:"started_utc"`
	Ended         time.Time   `json:"ended_utc"`
	TargetRPS     int         `json:"target_rps"`
	Scheduled     int         `json:"scheduled"`
	Dispatched    int         `json:"dispatched"`
	Dropped       int         `json:"generator_dropped"`
	Succeeded     int         `json:"success"`
	Status        map[int]int `json:"status_counts"`
	Seconds       float64     `json:"elapsed_seconds"`
	SuccessfulRPS float64     `json:"successful_rps"`
	Availability  float64     `json:"success_pct_of_scheduled"`
	MeanMS        float64     `json:"mean_ms_success"`
	P50MS         float64     `json:"p50_ms_success"`
	P95MS         float64     `json:"p95_ms_success"`
	P99MS         float64     `json:"p99_ms_success"`
}

func run(ctx context.Context, client *http.Client, target, host, method string, rate, seconds, workers int) summary {
	s := summary{URL: target, Host: host, Method: method, TargetRPS: rate, Scheduled: rate * seconds, Status: map[int]int{}}
	jobs := make(chan int, workers)
	results := make(chan result, workers)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				var body io.Reader
				if method == http.MethodPost {
					cpu, rps := 50+(i%17)-8, 500+(i%19)-9
					if i%997 == 0 {
						cpu, rps = 95, 1400
					}
					body = bytes.NewBuffer(fmt.Appendf(nil, `{"timestamp":%d,"cpu":%d,"rps":%d}`, time.Now().UnixNano(), cpu, rps))
				}
				req, err := http.NewRequestWithContext(ctx, method, target, body)
				if err != nil {
					results <- result{}
					continue
				}
				if host != "" {
					req.Host = host
				}
				if body != nil {
					req.Header.Set("Content-Type", "application/json")
				}
				start := time.Now()
				res, err := client.Do(req)
				r := result{}
				if err == nil {
					r.status = res.StatusCode
					if _, err = io.Copy(io.Discard, res.Body); err != nil {
						r.status = 0
					}
					res.Body.Close()
				}
				r.d = time.Since(start)
				results <- r
			}
		}()
	}
	var dispatchDone = make(chan int, 1)
	s.Started = time.Now().UTC()
	start := time.Now()
	go func() {
		defer close(jobs)
		ticker := time.NewTicker(10 * time.Millisecond)
		defer ticker.Stop()
		sent, dropped := 0, 0
		for sent < rate*seconds {
			select {
			case <-ctx.Done():
				dispatchDone <- dropped + rate*seconds - sent
				return
			case <-ticker.C:
				due := min(rate*seconds, int(time.Since(start).Nanoseconds()*int64(rate)/int64(time.Second)))
				// Do not compensate for scheduler stalls with a large burst.
				batch := (rate + 99) / 100
				if due-sent > 2*batch {
					dropped += due - sent - 2*batch
					sent = due - 2*batch
				}
				for ; sent < due; sent++ {
					select {
					case jobs <- sent:
					default:
						dropped++
					}
				}
			}
		}
		dispatchDone <- dropped
	}()
	go func() {
		wg.Wait()
		close(results)
	}()
	durations := make([]time.Duration, 0, s.Scheduled)
	var sum time.Duration
	for r := range results {
		s.Dispatched++
		s.Status[r.status]++
		if r.status >= 200 && r.status < 300 {
			durations = append(durations, r.d)
			sum += r.d
		}
	}
	s.Ended = time.Now().UTC()
	s.Dropped = <-dispatchDone
	s.Seconds = time.Since(start).Seconds()
	s.Succeeded = len(durations)
	s.SuccessfulRPS = float64(s.Succeeded) / s.Seconds
	s.Availability = 100 * float64(s.Succeeded) / float64(s.Scheduled)
	if len(durations) != 0 {
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		percentile := func(p float64) float64 {
			return float64(durations[int(math.Ceil(p*float64(len(durations))))-1]) / float64(time.Millisecond)
		}
		s.MeanMS = float64(sum) / float64(len(durations)) / float64(time.Millisecond)
		s.P50MS, s.P95MS, s.P99MS = percentile(.5), percentile(.95), percentile(.99)
	}
	return s
}

func main() {
	target := flag.String("url", "http://127.0.0.1:8080/metrics", "HTTP URL on the local stand")
	host := flag.String("host", "", "optional HTTP Host for the local ingress")
	method := flag.String("method", "POST", "POST with synthetic metrics, or GET")
	rate := flag.Int("rps", 500, "target requests per second")
	seconds := flag.Int("seconds", 60, "duration in seconds")
	workers := flag.Int("workers", 24, "number of HTTP workers")
	minSuccess := flag.Float64("min-success-rps", 0, "exit 1 below this rate of successful requests")
	minPct := flag.Float64("min-success-pct", 0, "exit 1 below this percentage of scheduled requests succeeding")
	maxP95 := flag.Float64("max-p95-ms", 0, "exit 1 above this p95 latency of successful requests")
	flag.Parse()
	u, err := url.Parse(*target)
	if err != nil || u.Scheme != "http" || (u.Hostname() != "127.0.0.1" && u.Hostname() != "::1") || u.User != nil || (*method != http.MethodPost && *method != http.MethodGet) || *rate < 1 || *rate > 2500 || *seconds < 1 || *seconds > 360 || *workers < 1 || *workers > 64 {
		fmt.Fprintln(os.Stderr, "Use a loopback HTTP endpoint with 1–2500 RPS, duration 1–360 s and 1–64 workers.")
		os.Exit(2)
	}
	transport := &http.Transport{MaxIdleConns: *workers, MaxIdleConnsPerHost: *workers, MaxConnsPerHost: *workers, IdleConnTimeout: 15 * time.Second}
	client := &http.Client{Transport: transport, Timeout: 2 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer transport.CloseIdleConnections()
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(*seconds+5)*time.Second)
	defer cancel()
	s := run(ctx, client, *target, *host, *method, *rate, *seconds, *workers)
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(s)
	if s.SuccessfulRPS < *minSuccess || s.Availability < *minPct || (*maxP95 > 0 && (s.Succeeded == 0 || s.P95MS > *maxP95)) {
		os.Exit(1)
	}
}
