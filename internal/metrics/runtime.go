package metrics

import (
	"os"
	"runtime"
	"runtime/metrics"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// RegisterRuntime adds the usual go_* and process_* metrics. Process
// metrics that the platform can't provide are left out.
func (r *Registry) RegisterRuntime() {
	sample := func(name string) func() (float64, bool) {
		return func() (float64, bool) {
			s := []metrics.Sample{{Name: name}}
			metrics.Read(s)
			switch s[0].Value.Kind() {
			case metrics.KindUint64:
				return float64(s[0].Value.Uint64()), true
			case metrics.KindFloat64:
				return s[0].Value.Float64(), true
			}
			return 0, false
		}
	}
	r.NewGaugeFunc("go_goroutines", "Number of goroutines that currently exist.", func() (float64, bool) {
		return float64(runtime.NumGoroutine()), true
	})
	r.NewGaugeFunc("go_threads", "Number of OS threads created.", func() (float64, bool) {
		n, _ := runtime.ThreadCreateProfile(nil)
		return float64(n), true
	})
	r.NewGaugeFunc("go_memstats_heap_alloc_bytes", "Number of heap bytes allocated and still in use.", sample("/memory/classes/heap/objects:bytes"))
	r.NewGaugeFunc("go_memstats_sys_bytes", "Number of bytes obtained from the system.", sample("/memory/classes/total:bytes"))
	r.NewCounterFunc("go_gc_cycles_total", "Number of completed GC cycles.", sample("/gc/cycles/total:gc-cycles"))

	start := float64(time.Now().UnixNano()) / 1e9
	r.NewGaugeFunc("process_start_time_seconds", "Start time of the process since unix epoch in seconds.", func() (float64, bool) {
		return start, true
	})
	r.NewCounterFunc("process_cpu_seconds_total", "Total user and system CPU time spent in seconds.", func() (float64, bool) {
		var u syscall.Rusage
		if err := syscall.Getrusage(syscall.RUSAGE_SELF, &u); err != nil {
			return 0, false
		}
		tv := func(t syscall.Timeval) float64 { return float64(t.Sec) + float64(t.Usec)/1e6 }
		return tv(u.Utime) + tv(u.Stime), true
	})
	r.NewGaugeFunc("process_resident_memory_bytes", "Resident memory size in bytes.", func() (float64, bool) {
		raw, err := os.ReadFile("/proc/self/statm")
		if err != nil {
			return 0, false
		}
		fields := strings.Fields(string(raw))
		if len(fields) < 2 {
			return 0, false
		}
		pages, err := strconv.ParseFloat(fields[1], 64)
		if err != nil {
			return 0, false
		}
		return pages * float64(os.Getpagesize()), true
	})
	r.NewGaugeFunc("process_open_fds", "Number of open file descriptors.", func() (float64, bool) {
		entries, err := os.ReadDir("/proc/self/fd")
		if err != nil {
			return 0, false
		}
		return float64(len(entries)), true
	})
}
