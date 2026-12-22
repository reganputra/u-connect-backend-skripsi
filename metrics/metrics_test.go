package metrics

import (
	"bytes"
	"strings"
	"sync"
	"testing"
	"time"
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

func TestRecordHTTPRequestAndPrometheusHistogram(t *testing.T) {
	RecordHTTPRequest("GET", "/api/feed/:id", 200, 12*time.Millisecond)
	RecordHTTPRequest("GET", "/api/feed/:id", 500, 300*time.Millisecond)
	RecordHTTPRequest("GET", "", 404, 1*time.Millisecond)
	RecordHTTPRequest("GET", "/metrics", 200, 1*time.Millisecond) // skipped

	var buf bytes.Buffer
	if err := WritePrometheus(&buf); err != nil {
		t.Fatalf("WritePrometheus: %v", err)
	}
	out := buf.String()
	for _, want := range []string{
		"# TYPE http_requests_total counter",
		`http_requests_total{method="GET",route="/api/feed/:id",status_class="2xx"} 1`,
		`http_requests_total{method="GET",route="/api/feed/:id",status_class="5xx"} 1`,
		`http_requests_total{method="GET",route="unmatched",status_class="4xx"} 1`,
		"# TYPE http_request_duration_seconds histogram",
		`http_request_duration_seconds_bucket{method="GET",route="/api/feed/:id",le="0.025"} 1`,
		`http_request_duration_seconds_bucket{method="GET",route="/api/feed/:id",le="0.5"} 2`,
		`http_request_duration_seconds_bucket{method="GET",route="/api/feed/:id",le="+Inf"} 2`,
		`http_request_duration_seconds_count{method="GET",route="/api/feed/:id"} 2`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in prometheus output:\n%s", want, out)
		}
	}
	if strings.Contains(out, `route="/metrics"`) {
		t.Fatalf("/metrics should not be self-recorded:\n%s", out)
	}
}
