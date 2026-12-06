package analytics

import (
	"math"
	"testing"
)

func TestRollingWindowAndAnomaly(t *testing.T) {
	e := NewEngine(50)
	for i := 0; i < 50; i++ {
		e.Add(Sample{Timestamp: int64(i + 1), CPU: 50, RPS: 100})
	}
	result := e.Add(Sample{Timestamp: 51, CPU: 100, RPS: 200})
	if !result.Anomaly {
		t.Fatal("expected spike to be anomalous")
	}
	if result.WindowSize != 50 {
		t.Fatalf("window size=%d", result.WindowSize)
	}
}

func TestSyntheticPrecisionAndFalsePositiveRate(t *testing.T) {
	// Verify the statistical detector against a deterministic stream with 10% spikes.
	e := NewEngine(50)
	truePositive, falsePositive, positives, normals := 0, 0, 0, 0
	for i := 0; i < 500; i++ {
		anomaly := i%10 == 0 && i >= 50
		cpu, rps := 50.0, 100.0
		if anomaly {
			cpu, rps = 100, 200
		}
		result := e.Add(Sample{Timestamp: int64(i + 1), CPU: cpu, RPS: rps})
		if i < 50 {
			continue
		}
		if anomaly {
			positives++
			if result.Anomaly {
				truePositive++
			}
		} else {
			normals++
			if result.Anomaly {
				falsePositive++
			}
		}
	}
	if truePositive == 0 {
		t.Fatal("detector flagged no true positives")
	}
	precision := float64(truePositive) / float64(truePositive+falsePositive)
	recall := float64(truePositive) / float64(positives)
	falseRate := float64(falsePositive) / float64(normals)
	t.Logf("precision=%.2f recall=%.2f false_positive_rate=%.2f", precision, recall, falseRate)
	if precision <= .70 {
		t.Fatalf("precision %.2f <= .70", precision)
	}
	if falseRate >= .10 {
		t.Fatalf("false positive rate %.2f >= .10", falseRate)
	}
}

func TestSyntheticForecastAccuracy(t *testing.T) {
	// The documented stationary stream has 10% spikes; prediction is judged
	// independently from anomaly detection as within 10% of the actual value.
	e := NewEngine(50)
	withinCPU, withinRPS, total := 0, 0, 0
	var previous Result
	for i := 0; i < 500; i++ {
		cpu, rps := 50.0, 100.0
		if i >= 50 && i%10 == 0 {
			cpu, rps = 100, 200
		}
		if i >= 50 {
			total++
			if relativeError(previous.PredictionCPU, cpu) <= .10 {
				withinCPU++
			}
			if relativeError(previous.PredictionRPS, rps) <= .10 {
				withinRPS++
			}
		}
		previous = e.Add(Sample{Timestamp: int64(i + 1), CPU: cpu, RPS: rps})
	}
	accuracy := float64(withinCPU+withinRPS) / float64(2*total)
	if accuracy < .80 {
		t.Fatalf("forecast accuracy %.2f < .80", accuracy)
	}
}

func relativeError(predicted, actual float64) float64 {
	if actual == 0 {
		if predicted == 0 {
			return 0
		}
		return 1
	}
	return math.Abs(predicted-actual) / math.Abs(actual)
}
