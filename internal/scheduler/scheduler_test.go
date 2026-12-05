package scheduler

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"
)

// fakeLocker запам'ятовує ключ і minHold; busy — ключ зайнятий іншою копією.
type fakeLocker struct {
	busy    bool
	err     error
	key     string
	minHold time.Duration
}

func (f *fakeLocker) TryRun(ctx context.Context, key string, minHold time.Duration, fn func(context.Context)) (bool, error) {
	f.key, f.minHold = key, minHold
	if f.busy || f.err != nil {
		return false, f.err
	}
	fn(ctx)
	return true, nil
}

func TestRunOnce_Exclusive(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	runs := 0
	job := Job{Name: "grid-bots", Interval: 10 * time.Second, Fn: func(context.Context) { runs++ }, Exclusive: true}

	l := &fakeLocker{}
	s := New(logger).WithLocker(l, "trading")
	s.runOnce(context.Background(), job)
	if runs != 1 || l.key != "tt:job:trading:grid-bots" || l.minHold != 9*time.Second {
		t.Fatalf("free lock: runs=%d key=%q minHold=%v", runs, l.key, l.minHold)
	}

	l.busy = true // інша копія тримає ключ
	s.runOnce(context.Background(), job)
	l.busy, l.err = false, errors.New("redis down") // Redis недоступний — тік пропускається
	s.runOnce(context.Background(), job)
	if runs != 1 {
		t.Fatalf("job ran while the lock was busy or unavailable: runs=%d", runs)
	}

	// Не Exclusive — lock не потрібен
	job.Exclusive = false
	s.runOnce(context.Background(), job)
	// Без Locker — Exclusive-задача виконується як звичайна
	job.Exclusive = true
	New(logger).runOnce(context.Background(), job)
	if runs != 3 {
		t.Fatalf("runs=%d, want 3", runs)
	}
}
