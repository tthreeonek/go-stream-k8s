package main

import (
	"encoding/json"
	"flag"
	"math/rand"
	"os"
	"time"

	"github.com/tthreeonek/go-stream-k8s/internal/analytics"
)

func main() {
	count := flag.Int("count", 100, "number of samples")
	anomalyEvery := flag.Int("anomaly-every", 0, "inject a spike at this interval; zero disables")
	out := flag.String("out", "", "output file; defaults to stdout")
	flag.Parse()
	var output = os.Stdout
	if *out != "" {
		f, err := os.Create(*out)
		if err != nil {
			panic(err)
		}
		defer f.Close()
		output = f
	}
	encoder := json.NewEncoder(output)
	rng := rand.New(rand.NewSource(42))
	for i := 0; i < *count; i++ {
		cpu, rps := 45+rng.NormFloat64()*3, 100+rng.NormFloat64()*5
		if *anomalyEvery > 0 && i > 0 && i%*anomalyEvery == 0 {
			cpu, rps = 95, 250
		}
		if err := encoder.Encode(analytics.Sample{Timestamp: time.Now().UnixNano() + int64(i), CPU: cpu, RPS: rps}); err != nil {
			panic(err)
		}
	}
}
