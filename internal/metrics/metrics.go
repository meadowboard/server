// Package metrics keeps the server's metrics and writes them in the
// Prometheus text exposition format, version 0.0.4 (specs/operations.md,
// Metrics). It supports the few metric types the server needs: counters,
// gauges and histograms with fixed label names.
package metrics

import (
	"fmt"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// Registry holds metric families and writes them in registration order.
type Registry struct {
	mu       sync.Mutex
	families []family
}

// family is one metric with its HELP and TYPE lines.
type family interface {
	write(w io.Writer) error
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry { return &Registry{} }

func (r *Registry) add(f family) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.families = append(r.families, f)
}

// ContentType is the media type of WriteText's output.
const ContentType = "text/plain; version=0.0.4; charset=utf-8"

// WriteText writes every metric.
func (r *Registry) WriteText(w io.Writer) error {
	r.mu.Lock()
	families := slices.Clone(r.families)
	r.mu.Unlock()
	for _, f := range families {
		if err := f.write(w); err != nil {
			return err
		}
	}
	return nil
}

// series is the value of one label combination.
type series struct {
	labels []string
	value  float64
	// histogram only
	buckets []uint64
	sum     float64
	count   uint64
}

// vec is a metric family with fixed label names.
type vec struct {
	name, help, kind string
	labelNames       []string
	bounds           []float64 // histogram bucket upper bounds
	mu               sync.Mutex
	series           map[string]*series
}

func newVec(r *Registry, kind, name, help string, labelNames []string) *vec {
	v := &vec{name: name, help: help, kind: kind, labelNames: labelNames, series: map[string]*series{}}
	r.add(v)
	return v
}

// get returns the series of the label values, creating it. The caller
// holds v.mu.
func (v *vec) get(labels []string) *series {
	if len(labels) != len(v.labelNames) {
		panic(fmt.Sprintf("metrics: %s takes %d labels, got %d", v.name, len(v.labelNames), len(labels)))
	}
	key := strings.Join(labels, "\xff")
	s, ok := v.series[key]
	if !ok {
		s = &series{labels: slices.Clone(labels)}
		if v.bounds != nil {
			s.buckets = make([]uint64, len(v.bounds))
		}
		v.series[key] = s
	}
	return s
}

func (v *vec) write(w io.Writer) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if _, err := fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s %s\n", v.name, escapeHelp(v.help), v.name, v.kind); err != nil {
		return err
	}
	keys := make([]string, 0, len(v.series))
	for k := range v.series {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		s := v.series[k]
		if v.kind != "histogram" {
			if _, err := fmt.Fprintf(w, "%s%s %s\n", v.name, labelSet(v.labelNames, s.labels, "", ""), formatValue(s.value)); err != nil {
				return err
			}
			continue
		}
		var cumulative uint64
		for i, bound := range v.bounds {
			cumulative += s.buckets[i]
			if _, err := fmt.Fprintf(w, "%s_bucket%s %d\n", v.name, labelSet(v.labelNames, s.labels, "le", formatValue(bound)), cumulative); err != nil {
				return err
			}
		}
		if _, err := fmt.Fprintf(w, "%s_bucket%s %d\n%s_sum%s %s\n%s_count%s %d\n",
			v.name, labelSet(v.labelNames, s.labels, "le", "+Inf"), s.count,
			v.name, labelSet(v.labelNames, s.labels, "", ""), formatValue(s.sum),
			v.name, labelSet(v.labelNames, s.labels, "", ""), s.count); err != nil {
			return err
		}
	}
	return nil
}

// CounterVec is a counter with labels.
type CounterVec struct{ v *vec }

// NewCounterVec registers a counter.
func (r *Registry) NewCounterVec(name, help string, labelNames ...string) *CounterVec {
	return &CounterVec{newVec(r, "counter", name, help, labelNames)}
}

// Inc adds one to the series of the label values.
func (c *CounterVec) Inc(labels ...string) { c.Add(1, labels...) }

// Add adds n, which must not be negative.
func (c *CounterVec) Add(n float64, labels ...string) {
	if c == nil {
		return
	}
	if n < 0 {
		panic("metrics: a counter can't go down")
	}
	c.v.mu.Lock()
	defer c.v.mu.Unlock()
	c.v.get(labels).value += n
}

// GaugeVec is a gauge with labels.
type GaugeVec struct{ v *vec }

// NewGaugeVec registers a gauge.
func (r *Registry) NewGaugeVec(name, help string, labelNames ...string) *GaugeVec {
	return &GaugeVec{newVec(r, "gauge", name, help, labelNames)}
}

// Set sets the series of the label values.
func (g *GaugeVec) Set(x float64, labels ...string) {
	if g == nil {
		return
	}
	g.v.mu.Lock()
	defer g.v.mu.Unlock()
	g.v.get(labels).value = x
}

// Add adds x, which may be negative.
func (g *GaugeVec) Add(x float64, labels ...string) {
	if g == nil {
		return
	}
	g.v.mu.Lock()
	defer g.v.mu.Unlock()
	g.v.get(labels).value += x
}

// HistogramVec is a histogram with labels.
type HistogramVec struct{ v *vec }

// NewHistogramVec registers a histogram with the given bucket upper
// bounds, in increasing order.
func (r *Registry) NewHistogramVec(name, help string, bounds []float64, labelNames ...string) *HistogramVec {
	if !slices.IsSorted(bounds) {
		panic("metrics: histogram bounds must increase")
	}
	v := newVec(r, "histogram", name, help, labelNames)
	v.bounds = slices.Clone(bounds)
	return &HistogramVec{v}
}

// Observe records one value in the series of the label values.
func (h *HistogramVec) Observe(x float64, labels ...string) {
	if h == nil {
		return
	}
	h.v.mu.Lock()
	defer h.v.mu.Unlock()
	s := h.v.get(labels)
	if i, _ := slices.BinarySearch(h.v.bounds, x); i < len(s.buckets) {
		s.buckets[i]++
	}
	s.sum += x
	s.count++
}

// funcFamily is a gauge or counter without labels whose value is read
// when the metrics are written.
type funcFamily struct {
	name, help, kind string
	value            func() (float64, bool)
}

// NewGaugeFunc registers a gauge read from f at every scrape. When f
// reports false, the metric is left out.
func (r *Registry) NewGaugeFunc(name, help string, f func() (float64, bool)) {
	r.add(&funcFamily{name: name, help: help, kind: "gauge", value: f})
}

// NewCounterFunc registers a counter read from f at every scrape.
func (r *Registry) NewCounterFunc(name, help string, f func() (float64, bool)) {
	r.add(&funcFamily{name: name, help: help, kind: "counter", value: f})
}

func (f *funcFamily) write(w io.Writer) error {
	x, ok := f.value()
	if !ok {
		return nil
	}
	_, err := fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s %s\n%s %s\n", f.name, escapeHelp(f.help), f.name, f.kind, f.name, formatValue(x))
	return err
}

func labelSet(names, values []string, extraName, extraValue string) string {
	if len(names) == 0 && extraName == "" {
		return ""
	}
	parts := make([]string, 0, len(names)+1)
	for i, n := range names {
		parts = append(parts, n+`="`+escapeLabel(values[i])+`"`)
	}
	if extraName != "" {
		parts = append(parts, extraName+`="`+extraValue+`"`)
	}
	return "{" + strings.Join(parts, ",") + "}"
}

var (
	labelEscaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`)
	helpEscaper  = strings.NewReplacer(`\`, `\\`, "\n", `\n`)
)

func escapeLabel(s string) string { return labelEscaper.Replace(s) }
func escapeHelp(s string) string  { return helpEscaper.Replace(s) }

func formatValue(x float64) string {
	switch {
	case math.IsInf(x, 1):
		return "+Inf"
	case math.IsInf(x, -1):
		return "-Inf"
	case math.IsNaN(x):
		return "NaN"
	}
	return strconv.FormatFloat(x, 'g', -1, 64)
}
