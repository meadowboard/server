package metrics

import (
	"bytes"
	"strings"
	"testing"
)

func TestWriteText(t *testing.T) {
	r := NewRegistry()
	c := r.NewCounterVec("requests_total", "Requests.\nAll of them.", "method", "path")
	c.Inc("GET", `/a"b\c`)
	c.Add(2, "GET", `/a"b\c`)
	c.Inc("POST", "/x")
	g := r.NewGaugeVec("open", "Open things.")
	g.Set(3)
	g.Add(-1)
	h := r.NewHistogramVec("duration_seconds", "Durations.", []float64{0.1, 1}, "route")
	h.Observe(0.05, "/a")
	h.Observe(0.1, "/a")
	h.Observe(5, "/a")
	r.NewGaugeFunc("answer", "The answer.", func() (float64, bool) { return 42, true })
	r.NewGaugeFunc("missing", "Left out.", func() (float64, bool) { return 0, false })

	var b bytes.Buffer
	if err := r.WriteText(&b); err != nil {
		t.Fatal(err)
	}
	want := `# HELP requests_total Requests.\nAll of them.
# TYPE requests_total counter
requests_total{method="GET",path="/a\"b\\c"} 3
requests_total{method="POST",path="/x"} 1
# HELP open Open things.
# TYPE open gauge
open 2
# HELP duration_seconds Durations.
# TYPE duration_seconds histogram
duration_seconds_bucket{route="/a",le="0.1"} 2
duration_seconds_bucket{route="/a",le="1"} 2
duration_seconds_bucket{route="/a",le="+Inf"} 3
duration_seconds_sum{route="/a"} 5.15
duration_seconds_count{route="/a"} 3
# HELP answer The answer.
# TYPE answer gauge
answer 42
`
	if b.String() != want {
		t.Fatalf("got\n%s\nwant\n%s", b.String(), want)
	}
}

func TestNilMetricsRecordNothing(t *testing.T) {
	var c *CounterVec
	var g *GaugeVec
	var h *HistogramVec
	c.Inc()
	g.Set(1)
	h.Observe(1)
}

func TestRuntimeMetrics(t *testing.T) {
	r := NewRegistry()
	r.RegisterRuntime()
	var b bytes.Buffer
	if err := r.WriteText(&b); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"go_goroutines ", "go_memstats_heap_alloc_bytes ", "go_gc_cycles_total ", "process_start_time_seconds ", "process_cpu_seconds_total "} {
		if !strings.Contains(b.String(), "\n"+name) {
			t.Errorf("no %s in\n%s", name, b.String())
		}
	}
}
