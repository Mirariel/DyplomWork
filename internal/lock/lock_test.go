package lock

import (
	"context"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	goredis "github.com/redis/go-redis/v9"
)

// Дві одночасні спроби: виконується лише одна; після неї ключ вільний.
func testExclusive(t *testing.T, l Locker, key string) {
	t.Helper()
	ctx := context.Background()
	var runs atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		ran, err := l.TryRun(ctx, key, 0, func(context.Context) {
			runs.Add(1)
			close(started)
			<-release
		})
		if !ran || err != nil {
			t.Errorf("first TryRun: ran=%v err=%v", ran, err)
		}
	}()
	<-started

	ran, err := l.TryRun(ctx, key, 0, func(context.Context) { runs.Add(1) })
	if ran || err != nil {
		t.Fatalf("second TryRun while busy: ran=%v err=%v, want false, nil", ran, err)
	}
	close(release)
	wg.Wait()

	if ran, err := l.TryRun(ctx, key, 0, func(context.Context) { runs.Add(1) }); !ran || err != nil {
		t.Fatalf("TryRun after release: ran=%v err=%v", ran, err)
	}
	if n := runs.Load(); n != 2 {
		t.Errorf("runs = %d, want 2", n)
	}
}

func TestLocal_Exclusive(t *testing.T) {
	testExclusive(t, NewLocal(), "job")
}

// Інтеграційні тести з Redis: REDIS_TEST_URL=localhost:6379
func testRedis(t *testing.T) *goredis.Client {
	addr := os.Getenv("REDIS_TEST_URL")
	if addr == "" {
		t.Skip("REDIS_TEST_URL not set")
	}
	rdb := goredis.NewClient(&goredis.Options{Addr: addr})
	if err := rdb.Ping(context.Background()).Err(); err != nil {
		t.Skipf("redis unavailable: %v", err)
	}
	t.Cleanup(func() { rdb.Close() })
	return rdb
}

func TestRedis_Exclusive(t *testing.T) {
	rdb := testRedis(t)
	key := "tt:test:lock:" + t.Name()
	rdb.Del(context.Background(), key)
	// Дві «копії сервісу» — два окремі Locker на одному Redis
	a, b := NewRedis(rdb), NewRedis(rdb)

	ctx := context.Background()
	started, release := make(chan struct{}), make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = a.TryRun(ctx, key, 0, func(context.Context) { close(started); <-release })
	}()
	<-started
	if ran, err := b.TryRun(ctx, key, 0, func(context.Context) {}); ran || err != nil {
		t.Fatalf("second instance ran while first holds the lock: ran=%v err=%v", ran, err)
	}
	close(release)
	<-done
	if ran, err := b.TryRun(ctx, key, 0, func(context.Context) {}); !ran || err != nil {
		t.Fatalf("lock not released: ran=%v err=%v", ran, err)
	}
}

// minHold: ключ лишається зайнятим до кінця інтервалу, навіть якщо задача вже завершилась.
func TestRedis_MinHold(t *testing.T) {
	rdb := testRedis(t)
	key := "tt:test:lock:" + t.Name()
	ctx := context.Background()
	rdb.Del(ctx, key)
	l := NewRedis(rdb)

	if ran, _ := l.TryRun(ctx, key, 400*time.Millisecond, func(context.Context) {}); !ran {
		t.Fatal("first run did not run")
	}
	if ran, _ := l.TryRun(ctx, key, 0, func(context.Context) {}); ran {
		t.Fatal("ran again inside minHold")
	}
	time.Sleep(500 * time.Millisecond)
	if ran, _ := l.TryRun(ctx, key, 0, func(context.Context) {}); !ran {
		t.Fatal("did not run after minHold expired")
	}
}

// Задача довша за lease не втрачає lock: оренда продовжується.
func TestRedis_LeaseExtended(t *testing.T) {
	rdb := testRedis(t)
	key := "tt:test:lock:" + t.Name()
	ctx := context.Background()
	rdb.Del(ctx, key)
	a := &Redis{rdb: rdb, lease: 300 * time.Millisecond}
	b := &Redis{rdb: rdb, lease: 300 * time.Millisecond}

	_, _ = a.TryRun(ctx, key, 0, func(context.Context) {
		time.Sleep(900 * time.Millisecond) // 3 × lease
		if ran, _ := b.TryRun(ctx, key, 0, func(context.Context) {}); ran {
			t.Error("lock expired while the job was still running")
		}
	})
}
