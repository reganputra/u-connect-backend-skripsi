package middleware

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/reganputra/skripsi-backend/models"
)

type spyBatchWriter struct {
	mu      sync.Mutex
	batches int
	rows    int
}

func (w *spyBatchWriter) CreatePageViewsBatch(views []models.PageView) error {
	w.mu.Lock()
	w.batches++
	w.rows += len(views)
	w.mu.Unlock()
	return nil
}

func TestPageViewBatcherBatches1000ViewsIntoAtMost12Flushes(t *testing.T) {
	writer := &spyBatchWriter{}
	batcher := NewPageViewBatcher(writer, 5*time.Second, 100)

	// 1,000 distinct views (anonymous / nil userID) should flush in 10 batches of 100.
	for i := 0; i < 1000; i++ {
		_ = batcher.RecordPageView("post", uint(i%20+1), nil, ViewCooldownDuration)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := batcher.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}

	writer.mu.Lock()
	defer writer.mu.Unlock()
	if writer.rows != 1000 {
		t.Fatalf("flushed rows=%d want 1000", writer.rows)
	}
	if writer.batches > 12 {
		t.Fatalf("flush batches=%d want <= 12", writer.batches)
	}
}

func TestPageViewBatcherDeduplicatesWithinCooldownInMemory(t *testing.T) {
	writer := &spyBatchWriter{}
	batcher := NewPageViewBatcher(writer, 5*time.Second, 100)

	uid := uint(55)
	for i := 0; i < 10; i++ {
		_ = batcher.RecordPageView("post", 12, &uid, time.Hour)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := batcher.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}

	writer.mu.Lock()
	defer writer.mu.Unlock()
	if writer.rows != 1 || writer.batches != 1 {
		t.Fatalf("rows=%d batches=%d, want 1 row in 1 batch", writer.rows, writer.batches)
	}
}

func TestPageViewBatcherConcurrentRecordAndShutdownNoPanic(t *testing.T) {
	writer := &spyBatchWriter{}
	batcher := NewPageViewBatcher(writer, 10*time.Millisecond, 50)

	var wg sync.WaitGroup
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				_ = batcher.RecordPageView("post", uint(id*1000+i+1), nil, 0)
			}
		}(g)
	}

	time.Sleep(2 * time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := batcher.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	wg.Wait()
}
