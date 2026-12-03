package api

import (
	"runtime"
	"strconv"

	"github.com/meadowboard/server/internal/metrics"
)

// durationBuckets are the bucket bounds of request durations
// (specs/operations.md, Metrics).
var durationBuckets = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10}

// Metrics are the API's metrics. A nil *Metrics records nothing. No label
// carries anything from a workspace.
type Metrics struct {
	requests    *metrics.CounterVec
	durations   *metrics.HistogramVec
	mutations   *metrics.CounterVec
	rateLimited *metrics.CounterVec
	syncStreams *metrics.GaugeVec
}

// NewMetrics registers the API's metrics and the build info in reg.
func NewMetrics(reg *metrics.Registry, version string) *Metrics {
	reg.NewGaugeVec("meadowboard_build_info", "The running build.", "version", "go_version").Set(1, version, runtime.Version())
	return &Metrics{
		requests:    reg.NewCounterVec("meadowboard_http_requests_total", "Finished HTTP requests.", "method", "route", "code"),
		durations:   reg.NewHistogramVec("meadowboard_http_request_duration_seconds", "Time from reading the request to writing the last byte.", durationBuckets, "method", "route"),
		mutations:   reg.NewCounterVec("meadowboard_mutations_total", "Mutations by name and result status.", "name", "status"),
		rateLimited: reg.NewCounterVec("meadowboard_rate_limited_total", "Requests answered with 429.", "limit"),
		syncStreams: reg.NewGaugeVec("meadowboard_sync_connections", "Open sync stream connections."),
	}
}

func (m *Metrics) request(method, route string, code int, seconds float64) {
	if m == nil {
		return
	}
	switch method {
	case "GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS":
	default:
		method = "other" // clients can't add label values
	}
	m.requests.Inc(method, route, strconv.Itoa(code))
	m.durations.Observe(seconds, method, route)
}

// mutation counts a mutation's result. Names outside the catalogue count
// as other, so clients can't add label values.
func (m *Metrics) mutation(name, status string, known bool) {
	if m == nil {
		return
	}
	if !known {
		name = "other"
	}
	m.mutations.Inc(name, status)
}

func (m *Metrics) limited(limit string) {
	if m == nil {
		return
	}
	m.rateLimited.Inc(limit)
}

// syncStream counts a sync stream opening (+1) or closing (-1).
func (m *Metrics) syncStream(delta float64) {
	if m == nil {
		return
	}
	m.syncStreams.Add(delta)
}
