// Package metrics provides a tiny, dependency-free Prometheus text exporter
// for operational counters (C-5). Counters are process-local; scrape every
// replica individually.
package metrics

import (
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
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
