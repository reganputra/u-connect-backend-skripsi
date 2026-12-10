package ws

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/reganputra/skripsi-backend/metrics"
)

func TestSlowClientBackpressureIncrementsDroppedMetric(t *testing.T) {
	hub := NewHub()
	hub.SetSendTimeout(2 * time.Millisecond)
	go hub.Run()
	defer hub.Close()

	// Unread small buffer simulates a slow consumer under burst (100 msgs).
	client := &Client{
		UserID: 42,
		Send:   make(chan []byte, 4),
		Done:   make(chan struct{}),
	}
	hub.Register <- client

	deadline := time.Now().Add(time.Second)
	for !hub.IsOnline(42) && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if !hub.IsOnline(42) {
		t.Fatal("client failed to register")
	}

	before := metrics.WSDropped.Value("slow_client")
	accepted := 0
	for i := 0; i < 100; i++ {
		if hub.SendToUser(42, []byte(`{"type":"message"}`)) {
			accepted++
		}
	}
	after := metrics.WSDropped.Value("slow_client")

	if accepted != 4 {
		t.Fatalf("accepted=%d want 4 buffered frames", accepted)
	}
	if gotDrops := after - before; gotDrops != 96 {
		t.Fatalf("dropped_ws_total delta=%d want 96", gotDrops)
	}

	var prom bytes.Buffer
	if err := metrics.WritePrometheus(&prom); err != nil {
		t.Fatalf("WritePrometheus: %v", err)
	}
	if !strings.Contains(prom.String(), `dropped_ws_total{reason="slow_client"}`) {
		t.Fatalf("expected dropped_ws_total{reason=\"slow_client\"} in prometheus output:\n%s", prom.String())
	}
}
