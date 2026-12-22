// Package metrics provides a tiny, dependency-free Prometheus text exporter
// for operational counters (C-5). Counters are process-local; scrape every
// replica individually.
package metrics

import (
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type family struct {
	name   string
	help   string
	kind   string // "counter" | "gauge"
	mu     sync.RWMutex
	series map[string]*atomic.Int64 // key = rendered label set, "" for none
	gauge  func() int64             // optional dynamic gauge
}

var (
	registryMu sync.RWMutex
	registry   = map[string]*family{}
)

func register(name, help, kind string) *family {
	registryMu.Lock()
	defer registryMu.Unlock()
	if f, ok := registry[name]; ok {
		return f
	}
	f := &family{name: name, help: help, kind: kind, series: map[string]*atomic.Int64{}}
	registry[name] = f
	return f
}

// Counter is a monotonically increasing value with an optional single "reason" label.
type Counter struct{ f *family }

// NewCounter registers (or returns the existing) counter family.
func NewCounter(name, help string) Counter { return Counter{f: register(name, help, "counter")} }

// Inc increments the unlabeled series.
func (c Counter) Inc() { c.Add("", 1) }

// IncReason increments the series labeled reason="<reason>".
func (c Counter) IncReason(reason string) { c.Add(reason, 1) }

// Add adds delta to the series labeled with reason ("" for unlabeled).
func (c Counter) Add(reason string, delta int64) {
	key := ""
	if reason != "" {
		key = `reason="` + escapeLabel(reason) + `"`
	}
	c.f.mu.RLock()
	v, ok := c.f.series[key]
	c.f.mu.RUnlock()
	if !ok {
		c.f.mu.Lock()
		if v, ok = c.f.series[key]; !ok {
			v = &atomic.Int64{}
			c.f.series[key] = v
		}
		c.f.mu.Unlock()
	}
	v.Add(delta)
}

// Value returns the current value for a reason ("" for unlabeled). Intended for tests.
func (c Counter) Value(reason string) int64 {
	key := ""
	if reason != "" {
		key = `reason="` + escapeLabel(reason) + `"`
	}
	c.f.mu.RLock()
	defer c.f.mu.RUnlock()
	if v, ok := c.f.series[key]; ok {
		return v.Load()
	}
	return 0
}

// RegisterGaugeFunc exposes a value sampled at scrape time (e.g. queue depth).
func RegisterGaugeFunc(name, help string, fn func() int64) {
	f := register(name, help, "gauge")
	f.mu.Lock()
	f.gauge = fn
	f.mu.Unlock()
}

// WritePrometheus renders all registered families in Prometheus text format 0.0.4.
func WritePrometheus(w io.Writer) error {
	registryMu.RLock()
	names := make([]string, 0, len(registry))
	for n := range registry {
		names = append(names, n)
	}
	registryMu.RUnlock()
	sort.Strings(names)

	for _, n := range names {
		registryMu.RLock()
		f := registry[n]
		registryMu.RUnlock()

		if _, err := fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s %s\n", f.name, f.help, f.name, f.kind); err != nil {
			return err
		}
		f.mu.RLock()
		if f.gauge != nil {
			fn := f.gauge
			f.mu.RUnlock()
			if _, err := fmt.Fprintf(w, "%s %d\n", f.name, fn()); err != nil {
				return err
			}
			continue
		}
		keys := make([]string, 0, len(f.series))
		for k := range f.series {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		if len(keys) == 0 {
			f.mu.RUnlock()
			if _, err := fmt.Fprintf(w, "%s 0\n", f.name); err != nil {
				return err
			}
			continue
		}
		for _, k := range keys {
			line := f.name
			if k != "" {
				line += "{" + k + "}"
			}
			if _, err := fmt.Fprintf(w, "%s %d\n", line, f.series[k].Load()); err != nil {
				f.mu.RUnlock()
				return err
			}
		}
		f.mu.RUnlock()
	}
	return writeHTTPMetrics(w)
}

// ── HTTP Golden Signals (low-cardinality counter + latency histogram) ────────

var httpDurationBuckets = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5}

type httpCounterKey struct {
	method      string
	route       string
	statusClass string
}

type httpHistKey struct {
	method string
	route  string
}

type httpHistSeries struct {
	buckets []atomic.Int64 // len == len(httpDurationBuckets)+1 (last is +Inf)
	count   atomic.Int64
	sumBits atomic.Uint64 // float64 sum stored atomically via CAS
}

func (h *httpHistSeries) observe(sec float64) {
	for i, bound := range httpDurationBuckets {
		if sec <= bound {
			h.buckets[i].Add(1)
		}
	}
	h.buckets[len(httpDurationBuckets)].Add(1)
	h.count.Add(1)
	for {
		old := h.sumBits.Load()
		next := math.Float64bits(math.Float64frombits(old) + sec)
		if h.sumBits.CompareAndSwap(old, next) {
			return
		}
	}
}

var (
	httpMetricsMu sync.RWMutex
	httpCounters  = map[httpCounterKey]*atomic.Int64{}
	httpHists     = map[httpHistKey]*httpHistSeries{}
)

func statusClassOf(status int) string {
	switch {
	case status >= 500:
		return "5xx"
	case status >= 400:
		return "4xx"
	case status >= 300:
		return "3xx"
	default:
		return "2xx"
	}
}

// RecordHTTPRequest records low-cardinality HTTP request count and duration histogram.
// Pass Fiber's matched route pattern (e.g. "/api/feed/:id"); empty routes map to "unmatched"
// so random 404 bot scans cannot create unbounded label cardinality.
func RecordHTTPRequest(method, route string, status int, dur time.Duration) {
	if route == "" {
		route = "unmatched"
	}
	if route == "/metrics" {
		return
	}
	// Clone strings so Fiber/fasthttp zero-allocation request buffers cannot mutate map keys.
	method = strings.Clone(method)
	route = strings.Clone(route)

	ck := httpCounterKey{method: method, route: route, statusClass: statusClassOf(status)}
	httpMetricsMu.RLock()
	ctr := httpCounters[ck]
	httpMetricsMu.RUnlock()
	if ctr == nil {
		httpMetricsMu.Lock()
		if ctr = httpCounters[ck]; ctr == nil {
			ctr = &atomic.Int64{}
			httpCounters[ck] = ctr
		}
		httpMetricsMu.Unlock()
	}
	ctr.Add(1)

	hk := httpHistKey{method: method, route: route}
	httpMetricsMu.RLock()
	hs := httpHists[hk]
	httpMetricsMu.RUnlock()
	if hs == nil {
		httpMetricsMu.Lock()
		if hs = httpHists[hk]; hs == nil {
			hs = &httpHistSeries{buckets: make([]atomic.Int64, len(httpDurationBuckets)+1)}
			httpHists[hk] = hs
		}
		httpMetricsMu.Unlock()
	}
	hs.observe(dur.Seconds())
}

func writeHTTPMetrics(w io.Writer) error {
	httpMetricsMu.RLock()
	ckeys := make([]httpCounterKey, 0, len(httpCounters))
	for k := range httpCounters {
		ckeys = append(ckeys, k)
	}
	hkeys := make([]httpHistKey, 0, len(httpHists))
	for k := range httpHists {
		hkeys = append(hkeys, k)
	}
	httpMetricsMu.RUnlock()

	if len(ckeys) > 0 {
		sort.Slice(ckeys, func(i, j int) bool {
			if ckeys[i].route != ckeys[j].route {
				return ckeys[i].route < ckeys[j].route
			}
			if ckeys[i].method != ckeys[j].method {
				return ckeys[i].method < ckeys[j].method
			}
			return ckeys[i].statusClass < ckeys[j].statusClass
		})
		if _, err := fmt.Fprint(w, "# HELP http_requests_total Total HTTP requests by method, route, and status class.\n# TYPE http_requests_total counter\n"); err != nil {
			return err
		}
		httpMetricsMu.RLock()
		for _, k := range ckeys {
			ctr := httpCounters[k]
			if ctr == nil {
				continue
			}
			v := ctr.Load()
			if _, err := fmt.Fprintf(w, "http_requests_total{method=%q,route=%q,status_class=%q} %d\n",
				escapeLabel(k.method), escapeLabel(k.route), k.statusClass, v); err != nil {
				httpMetricsMu.RUnlock()
				return err
			}
		}
		httpMetricsMu.RUnlock()
	}

	if len(hkeys) > 0 {
		sort.Slice(hkeys, func(i, j int) bool {
			if hkeys[i].route != hkeys[j].route {
				return hkeys[i].route < hkeys[j].route
			}
			return hkeys[i].method < hkeys[j].method
		})
		if _, err := fmt.Fprint(w, "# HELP http_request_duration_seconds HTTP request latency histogram in seconds.\n# TYPE http_request_duration_seconds histogram\n"); err != nil {
			return err
		}
		httpMetricsMu.RLock()
		for _, k := range hkeys {
			hs := httpHists[k]
			if hs == nil {
				continue
			}
			m, r := escapeLabel(k.method), escapeLabel(k.route)
			for i, bound := range httpDurationBuckets {
				if _, err := fmt.Fprintf(w, "http_request_duration_seconds_bucket{method=%q,route=%q,le=%q} %d\n",
					m, r, strconv.FormatFloat(bound, 'f', -1, 64), hs.buckets[i].Load()); err != nil {
					httpMetricsMu.RUnlock()
					return err
				}
			}
			if _, err := fmt.Fprintf(w, "http_request_duration_seconds_bucket{method=%q,route=%q,le=\"+Inf\"} %d\n",
				m, r, hs.buckets[len(httpDurationBuckets)].Load()); err != nil {
				httpMetricsMu.RUnlock()
				return err
			}
			if _, err := fmt.Fprintf(w, "http_request_duration_seconds_sum{method=%q,route=%q} %.6f\n",
				m, r, math.Float64frombits(hs.sumBits.Load())); err != nil {
				httpMetricsMu.RUnlock()
				return err
			}
			if _, err := fmt.Fprintf(w, "http_request_duration_seconds_count{method=%q,route=%q} %d\n",
				m, r, hs.count.Load()); err != nil {
				httpMetricsMu.RUnlock()
				return err
			}
		}
		httpMetricsMu.RUnlock()
	}

	return nil
}

func escapeLabel(v string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(v)
}

// ── Application counters ─────────────────────────────────────────────────────

var (
	// WSDropped counts WebSocket frames that could not be handed to a local
	// client (slow consumer timeout, closed client). Reasons: slow_client, error_frame.
	WSDropped = NewCounter("dropped_ws_total", "WebSocket frames dropped before reaching a local client.")
	// WSSlowClientEvicted counts local sockets closed because they could not keep up.
	WSSlowClientEvicted = NewCounter("ws_slow_client_evictions_total", "Local WebSocket clients evicted for falling behind.")
	// WSPublishFailed counts Redis publish failures for cross-replica delivery.
	WSPublishFailed = NewCounter("ws_publish_failed_total", "Redis publish failures for WebSocket delivery.")
	// WSPublished counts accepted Redis publications.
	WSPublished = NewCounter("ws_published_total", "WebSocket deliveries published to Redis.")

	// NotificationQueued counts delivery jobs accepted by the bounded worker pool.
	NotificationQueued = NewCounter("notification_delivery_queued_total", "Notification delivery jobs accepted by the worker pool.")
	// NotificationDropped counts realtime pushes skipped because the pool was saturated or stopping.
	// The notification row is always persisted; clients recover via REST.
	NotificationDropped = NewCounter("notification_delivery_dropped_total", "Realtime notification pushes skipped (row persisted; REST fallback).")
)
