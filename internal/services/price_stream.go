package services

// PriceStreamer тримає кеш цін свіжим через WebSocket-потоки бірж.
//
// Як це працює:
//   - на старті (і при кожному перепідключенні) — повний REST-знімок цін біржі:
//     він дає ціни всіх пар і список пар, які на біржі взагалі є;
//   - потік приносить зміни; раз на flushEvery змінені біржі записуються в
//     кеш (знімок + свіжі ціни) з тим самим priceTTL, що й REST;
//   - якщо потік впав, кеш через priceTTL протермінується і fetchAllPrices
//     сам повернеться до REST — потоки лише прискорюють, а не замінюють його.
//
// OKX і Bybit вимагають підписки на кожну пару, тож підписуємося на символи
// з таблиці markets (те, що є в портфелях, ботах і смарт-ордерах). Binance
// віддає всі пари одним потоком.

import (
	"context"
	"log/slog"
	"maps"
	"sort"
	"sync"
	"time"

	"github.com/okochadmytro/tradetracker/internal/services/exchange"
)

const (
	streamFlushEvery  = 1 * time.Second
	streamReconnectIn = 30 * time.Minute // плановий реконект: новий знімок і нові символи
	streamBackoffMax  = time.Minute
)

type PriceStreamer struct {
	ps      *PriceService
	streams map[string]exchange.TickerStream
	logger  *slog.Logger
	// onFlush викликається після запису свіжих цін у кеш (market-data шле NATS).
	onFlush func()

	mu       sync.Mutex
	snapshot map[string]map[string]float64 // біржа → символ → ціна (знімок + усі зміни)
	dirty    map[string]bool
}

func NewPriceStreamer(ps *PriceService, logger *slog.Logger, onFlush func()) *PriceStreamer {
	return &PriceStreamer{
		ps:       ps,
		streams:  exchange.TickerStreams(),
		logger:   logger,
		onFlush:  onFlush,
		snapshot: map[string]map[string]float64{},
		dirty:    map[string]bool{},
	}
}

// Run запускає потоки всіх бірж і блокує до скасування ctx.
func (s *PriceStreamer) Run(ctx context.Context) {
	var wg sync.WaitGroup
	for name, st := range s.streams {
		ex, ok := s.ps.exchanges[name]
		if !ok {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.runExchange(ctx, name, ex, st)
		}()
	}

	t := time.NewTicker(streamFlushEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			wg.Wait()
			return
		case <-t.C:
			s.flush()
		}
	}
}

// runExchange — цикл «знімок → потік → реконект» з експоненційною паузою.
func (s *PriceStreamer) runExchange(ctx context.Context, name string, ex exchange.Exchange, st exchange.TickerStream) {
	backoff := time.Second
	for ctx.Err() == nil {
		started := time.Now()
		err := s.session(ctx, name, ex, st)
		if ctx.Err() != nil {
			return
		}
		if time.Since(started) > 2*streamBackoffMax {
			backoff = time.Second // з'єднання жило довго — не накопичуємо паузу
		}
		s.logger.Warn("price stream: reconnecting", "exchange", name, "in", backoff, "error", err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, streamBackoffMax)
	}
}

// session — одне з'єднання: REST-знімок, підписка, читання до розриву
// або до планового реконекту.
func (s *PriceStreamer) session(ctx context.Context, name string, ex exchange.Exchange, st exchange.TickerStream) error {
	fctx, cancel := context.WithTimeout(ctx, priceFetchTimeout)
	snap, err := ex.GetPrices(fctx, nil)
	cancel()
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.snapshot[name] = snap
	s.dirty[name] = true
	s.mu.Unlock()

	symbols := s.symbolsOn(snap)
	sctx, cancel := context.WithTimeout(ctx, streamReconnectIn)
	defer cancel()
	s.logger.Info("price stream: connected", "exchange", name, "symbols", len(symbols))
	err = st.Run(sctx, symbols, func(prices map[string]float64) { s.apply(name, prices) })
	if sctx.Err() == context.DeadlineExceeded && ctx.Err() == nil {
		return nil // плановий реконект
	}
	return err
}

// symbolsOn — символи з markets, які біржа котирує до USDT (є в знімку).
func (s *PriceStreamer) symbolsOn(snap map[string]float64) []string {
	var tracked []string
	if err := s.ps.db.Select(&tracked, `
		SELECT DISTINCT a.symbol FROM markets m JOIN assets a ON a.id = m.base_asset_id`); err != nil {
		s.logger.Warn("price stream: load symbols failed", "error", err)
	}
	out := make([]string, 0, len(tracked))
	for _, sym := range tracked {
		if !stableSymbols[sym] && snap[sym] > 0 {
			out = append(out, sym)
		}
	}
	sort.Strings(out)
	return out
}

// apply кладе ціни з потоку в знімок біржі. Ключі — як у REST GetPrices
// цієї біржі: OKX і Bybit дублюють символ з суфіксом USDT.
func (s *PriceStreamer) apply(name string, prices map[string]float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	snap := s.snapshot[name]
	if snap == nil {
		snap = map[string]float64{}
		s.snapshot[name] = snap
	}
	withSuffix := name != "binance"
	for sym, p := range prices {
		snap[sym] = p
		if withSuffix {
			snap[sym+"USDT"] = p
		}
	}
	s.dirty[name] = true
}

// flush записує змінені біржі в кеш. Копія — бо кеш у пам'яті тримає map
// за посиланням, а знімок далі змінюється потоком.
func (s *PriceStreamer) flush() {
	s.mu.Lock()
	updates := make(map[string]map[string]float64, len(s.dirty))
	for name := range s.dirty {
		updates[name] = maps.Clone(s.snapshot[name])
	}
	clear(s.dirty)
	s.mu.Unlock()

	if len(updates) == 0 {
		return
	}
	for name, prices := range updates {
		s.ps.cache.Set(name, prices, priceTTL)
	}
	if s.onFlush != nil {
		s.onFlush()
	}
}
