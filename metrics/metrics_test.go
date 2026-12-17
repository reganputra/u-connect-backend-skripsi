package metrics

import (
	"bytes"
	"strings"
	"sync"
	"testing"
)

func TestCounterAndWritePrometheus(t *testing.T) {
	c := NewCounter("test_requests_total", "Test request counter.")
	c.Inc()
	c.IncReason("queue_full")
	c.Add(`bad"quote\slash`, 2)

	RegisterGaugeFunc("test_queue_depth", "Current test queue depth.", func() int64 { return 7 })

	if got := c.Value(""); got != 1 {
		t.Fatalf("unlabeled value = %d, want 1", got)
	}
	if got := c.Value("queue_full"); got != 1 {
		t.Fatalf("queue_full value = %d, want 1", got)
	}
	if got := c.Value("missing"); got != 0 {
		t.Fatalf("missing value = %d, want 0", got)
	}

	var buf bytes.Buffer
	if err := WritePrometheus(&buf); err != nil {
		t.Fatalf("WritePrometheus: %v", err)
	}
	out := buf.String()
	for _, want := range []string{
		"# HELP test_requests_total Test request counter.",
		"# TYPE test_requests_total counter",
		"test_requests_total 1",
		`test_requests_total{reason="queue_full"} 1`,
		`test_requests_total{reason="bad\"quote\\slash"} 2`,
		"# TYPE test_queue_depth gauge",
		"test_queue_depth 7",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("prometheus output missing %q:\n%s", want, out)
		}
	}
}

func TestCounterConcurrentIncrements(t *testing.T) {
	t.Parallel()
	c := NewCounter("test_concurrent_total", "Concurrent counter.")
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 100; i++ {
				c.IncReason("ok")
			}
		}()
	}
	wg.Wait()
	if got := c.Value("ok"); got != 800 {
		t.Fatalf("got %d, want 800", got)
	}
}
