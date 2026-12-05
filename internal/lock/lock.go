// Package lock не дає кільком копіям сервісу (або двом goroutine однієї копії)
// виконувати ту саму фонову задачу одночасно.
//
// Redis-реалізація: SET key token NX PX lease. Поки задача працює, оренда
// продовжується кожну lease/3, тож задача, довша за lease, не втрачає lock.
// Якщо копія впала, ключ зникне сам через lease. Звільнення і продовження —
// лише власником (перевірка token у Lua-скрипті).
//
// Без Redis (одна копія сервісу) — Local: м'ютекс на ключ у пам'яті.
package lock

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"sync"
	"time"

	goredis "github.com/redis/go-redis/v9"
)

// Locker виконує fn, лише якщо ключ вільний.
type Locker interface {
	// TryRun повертає ran=false, якщо ключ тримає хтось інший (fn не викликано).
	// minHold > 0 — ключ лишається зайнятим щонайменше minHold від старту
	// (задача з інтервалом виконується раз на інтервал на всі копії, а не по
	// разу на кожну). minHold = 0 — ключ звільняється одразу після fn.
	TryRun(ctx context.Context, key string, minHold time.Duration, fn func(context.Context)) (ran bool, err error)
}

// Lease — час життя ключа без продовження: на стільки lock переживе копію, що впала.
const Lease = 30 * time.Second

// ── Redis ────────────────────────────────────────────────────────────────────

var (
	// Усі три — лише якщо ключ досі наш (token).
	// extend: лише подовжує (довгий minHold не скорочується до lease).
	extendScript = goredis.NewScript(`
		if redis.call("GET", KEYS[1]) == ARGV[1] then
			if redis.call("PTTL", KEYS[1]) < tonumber(ARGV[2]) then
				return redis.call("PEXPIRE", KEYS[1], ARGV[2])
			end
			return 1
		end
		return 0`)
	// expire: точний залишок minHold після завершення задачі.
	expireScript = goredis.NewScript(`
		if redis.call("GET", KEYS[1]) == ARGV[1] then
			return redis.call("PEXPIRE", KEYS[1], ARGV[2])
		end
		return 0`)
	releaseScript = goredis.NewScript(`
		if redis.call("GET", KEYS[1]) == ARGV[1] then
			return redis.call("DEL", KEYS[1])
		end
		return 0`)
)

// Redis — розподілений lock для кількох копій сервісу.
type Redis struct {
	rdb   *goredis.Client
	lease time.Duration
}

func NewRedis(rdb *goredis.Client) *Redis { return &Redis{rdb: rdb, lease: Lease} }

func (r *Redis) TryRun(ctx context.Context, key string, minHold time.Duration, fn func(context.Context)) (bool, error) {
	token, err := newToken()
	if err != nil {
		return false, err
	}
	ok, err := r.rdb.SetNX(ctx, key, token, max(r.lease, minHold)).Result()
	if err != nil || !ok {
		return false, err
	}
	start := time.Now()

	// Продовжуємо оренду, поки fn працює
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		t := time.NewTicker(r.lease / 3)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-t.C:
				_ = extendScript.Run(context.Background(), r.rdb, []string{key}, token, r.lease.Milliseconds()).Err()
			}
		}
	}()

	fn(ctx)
	close(done)
	wg.Wait()

	// Звільнення не залежить від ctx задачі: при зупинці сервісу ключ теж треба віддати
	bg, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if rest := minHold - time.Since(start); rest > 0 {
		return true, expireScript.Run(bg, r.rdb, []string{key}, token, rest.Milliseconds()).Err()
	}
	return true, releaseScript.Run(bg, r.rdb, []string{key}, token).Err()
}

func newToken() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// ── Local ────────────────────────────────────────────────────────────────────

// Local — lock у пам'яті однієї копії. minHold ігнорується: у єдиної копії
// планувальник і так запускає задачу раз на інтервал.
type Local struct {
	mu   sync.Mutex
	busy map[string]bool
}

func NewLocal() *Local { return &Local{busy: make(map[string]bool)} }

func (l *Local) TryRun(ctx context.Context, key string, _ time.Duration, fn func(context.Context)) (bool, error) {
	l.mu.Lock()
	if l.busy[key] {
		l.mu.Unlock()
		return false, nil
	}
	l.busy[key] = true
	l.mu.Unlock()

	defer func() {
		l.mu.Lock()
		delete(l.busy, key)
		l.mu.Unlock()
	}()
	fn(ctx)
	return true, nil
}
