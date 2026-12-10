package services

// Сканер арбітражу: різниця ціни однієї монети між біржами.
//
// Однаковий тікер на різних біржах не гарантує однаковий токен: ELON на KuCoin —
// Dogelon Mars, на Gate — Echelon; під MA, ETN на Bybit торгуються токенізовані
// акції. Тому ціни порівнюються не за тікером, а за ідентичністю токена (P-066):
//
//  1. coin_id CoinGecko або адреса контракту з довідника token_identities —
//     ціни групуються за ними, і кожен токен під тікером порівнюється окремо;
//  2. біржа без ідентичності приєднується до групи, ціна якої близька до її ціни
//     (у межах arbClusterRatio), — такий рядок не позначається Verified;
//  3. якщо ідентичності немає ні в кого — групування лише за ціною (P-065).
//
// Усередині групи одного токена ціни теж кластеризуються: біржа з ціною, далекою
// від решти, — це заморожений ринок (делістинг, закриті депозити), вона йде в
// Excluded.

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/okochadmytro/tradetracker/internal/models"
)

// arbClusterRatio — максимальне співвідношення сусідніх цін в одній групі (15%).
// Реальний арбітраж між великими біржами — частки відсотка, на неліквідних
// монетах — кілька відсотків; розрив у 15%+ майже завжди означає інший токен
// або заморожений ринок, з яким торгувати однаково не вийде.
const arbClusterRatio = 1.15

// tokenIDsTTL — як довго тримати довідник ідентичностей у пам'яті.
const tokenIDsTTL = 10 * time.Minute

// ArbitrageOpportunity — різниця ціни одного токена між двома біржами.
type ArbitrageOpportunity struct {
	Symbol       string  `json:"symbol"`
	CoinID       string  `json:"coin_id,omitempty"`   // CoinGecko id токена, якщо відомий
	CoinName     string  `json:"coin_name,omitempty"` // повна назва токена
	BuyExchange  string  `json:"buy_exchange"`
	BuyPrice     float64 `json:"buy_price"`
	SellExchange string  `json:"sell_exchange"`
	SellPrice    float64 `json:"sell_price"`
	SpreadUSD    float64 `json:"spread_usd"`
	SpreadPct    float64 `json:"spread_pct"`
	// Verified — на обох біржах токен визначено за coin_id / контрактом,
	// а не лише за близькістю ціни.
	Verified bool `json:"verified"`
	// Mismatch — ціни розходяться понад arbClusterRatio і більшості немає:
	// різні токени (якщо ідентичність невідома) або заморожений ринок.
	Mismatch bool `json:"mismatch"`
	// Excluded — біржі цього токена (або тікера), ціна яких далека від решти.
	Excluded []ExchangePrice `json:"excluded,omitempty"`
	// OtherTokens — інші токени з тим самим тікером на інших біржах.
	OtherTokens []OtherToken `json:"other_tokens,omitempty"`
}

// ExchangePrice — ціна символу на біржі.
type ExchangePrice struct {
	Exchange string  `json:"exchange"`
	Price    float64 `json:"price"`
	key      string  // ідентичність токена: "cg:<coin_id>" / "ca:<контракт>" / ""
	contract string  // адреса контракту в нижньому регістрі, якщо відома
}

// OtherToken — інший токен під тим самим тікером.
type OtherToken struct {
	CoinID    string   `json:"coin_id,omitempty"`
	CoinName  string   `json:"coin_name,omitempty"`
	Exchanges []string `json:"exchanges"`
}

// tokenIDCache — довідник ідентичностей у пам'яті analytics.
type tokenIDCache struct {
	mu     sync.Mutex
	data   map[string]map[string]models.TokenIdentity
	loaded time.Time
}

// GetArbitrage повертає можливості, де різниця цін >= minSpreadPct%.
// Ціни — з кешу PriceService (потоки / REST з TTL 30 с).
func (s *AnalyticsService) GetArbitrage(_ context.Context, minSpreadPct float64) []ArbitrageOpportunity {
	if s.prices == nil {
		return []ArbitrageOpportunity{}
	}
	return findArbitrage(s.prices.LivePricesAll(), s.tokenIdentities(), minSpreadPct)
}

func (s *AnalyticsService) tokenIdentities() map[string]map[string]models.TokenIdentity {
	if s.tokenIDs == nil {
		return nil
	}
	c := &s.tokenIDCache
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.data == nil || time.Since(c.loaded) > tokenIDsTTL {
		data, err := s.tokenIDs.All()
		if err != nil {
			s.logger.Warn("arbitrage: load token identities failed", "error", err)
			return c.data // попередня версія краща, ніж нічого
		}
		c.data, c.loaded = data, time.Now()
	}
	return c.data
}

// identityKey — ключ токена для групування: coin_id, інакше контракт.
func identityKey(ids map[string]map[string]models.TokenIdentity, exchange, symbol string) (key, contract, name string) {
	t, ok := ids[exchange][symbol]
	if !ok {
		return "", "", ""
	}
	if t.Contract != nil {
		contract = strings.ToLower(strings.TrimSpace(*t.Contract))
	}
	switch {
	case t.CoinID != nil && *t.CoinID != "":
		key = "cg:" + *t.CoinID
	case contract != "":
		key = "ca:" + contract
	}
	return key, contract, t.CoinName
}

// mergeByContract об'єднує ключі, що мають спільну адресу контракту: та сама
// адреса — той самий токен, навіть якщо CoinGecko дав біржам різні coin_id
// (застаріле зіставлення після ребрендингу: NOM на KuCoin — onomy-protocol,
// на Gate — nomina, контракт один). Канонічний ключ — найменший "cg:".
func mergeByContract(quotes []ExchangePrice, names map[string]string) {
	parent := map[string]string{}
	var find func(string) string
	find = func(k string) string {
		if p, ok := parent[k]; ok && p != k {
			r := find(p)
			parent[k] = r
			return r
		}
		parent[k] = k
		return k
	}
	union := func(a, b string) {
		ra, rb := find(a), find(b)
		if ra == rb {
			return
		}
		// корінь — "cg:" перед "ca:", далі за алфавітом
		if (strings.HasPrefix(rb, "cg:") && !strings.HasPrefix(ra, "cg:")) || (strings.HasPrefix(ra, "cg:") == strings.HasPrefix(rb, "cg:") && rb < ra) {
			ra, rb = rb, ra
		}
		parent[rb] = ra
	}
	for _, q := range quotes {
		if q.key != "" && q.contract != "" {
			union(q.key, "ca:"+q.contract)
		}
	}
	for i := range quotes {
		if quotes[i].key == "" {
			continue
		}
		root := find(quotes[i].key)
		if root != quotes[i].key {
			if names[root] == "" {
				names[root] = names[quotes[i].key]
			}
			quotes[i].key = root
		}
	}
}

// findArbitrage — чиста функція сканера (exchange → symbol → price).
// Беруться лише ключі виду BASEUSDT: так кожна біржа віддає пари до USDT.
// ids може бути nil — тоді групування лише за ціною.
func findArbitrage(byExchange map[string]map[string]float64, ids map[string]map[string]models.TokenIdentity, minSpreadPct float64) []ArbitrageOpportunity {
	type symQuotes struct {
		quotes []ExchangePrice
		names  map[string]string // key → назва токена
	}
	bySymbol := make(map[string]*symQuotes)
	for exName, prices := range byExchange {
		for k, price := range prices {
			base, ok := strings.CutSuffix(k, "USDT")
			if !ok || base == "" || price <= 0 || stableSymbols[base] {
				continue
			}
			sq := bySymbol[base]
			if sq == nil {
				sq = &symQuotes{names: map[string]string{}}
				bySymbol[base] = sq
			}
			key, contract, name := identityKey(ids, exName, base)
			if key != "" && name != "" {
				sq.names[key] = name
			}
			sq.quotes = append(sq.quotes, ExchangePrice{Exchange: exName, Price: price, key: key, contract: contract})
		}
	}

	opps := make([]ArbitrageOpportunity, 0)
	for symbol, sq := range bySymbol {
		if len(sq.quotes) < 2 {
			continue
		}
		mergeByContract(sq.quotes, sq.names)
		groups, unknown := groupByIdentity(sq.quotes)

		var rows []ArbitrageOpportunity
		var rowKeys []string // ключ групи кожного рядка ("" — без ідентичності)
		for key, g := range groups {
			row, ok := spreadRow(symbol, g, minSpreadPct)
			if !ok {
				continue
			}
			row.CoinID = strings.TrimPrefix(key, "cg:")
			if strings.HasPrefix(key, "ca:") {
				row.CoinID = ""
			}
			row.CoinName = sq.names[key]
			row.Verified = allIdentified(g)
			rows, rowKeys = append(rows, row), append(rowKeys, key)
		}
		// Біржі без ідентичності, що не підійшли жодному відомому токену
		if row, ok := spreadRow(symbol, unknown, minSpreadPct); ok {
			rows, rowKeys = append(rows, row), append(rowKeys, "")
		}

		// Інші токени під тим самим тікером — для пояснення в UI
		if len(groups) > 0 {
			for i := range rows {
				rows[i].OtherTokens = otherTokens(groups, sq.names, rowKeys[i])
			}
		}
		opps = append(opps, rows...)
	}

	// Спершу достовірні, всередині — за спредом
	sort.Slice(opps, func(i, j int) bool {
		a, b := opps[i], opps[j]
		if a.Mismatch != b.Mismatch {
			return !a.Mismatch
		}
		if a.SpreadPct != b.SpreadPct {
			return a.SpreadPct > b.SpreadPct
		}
		return a.Symbol+a.CoinID < b.Symbol+b.CoinID
	})
	return opps
}

// groupByIdentity групує ціни за ключем токена. Біржа без ключа приєднується до
// групи з найближчою ціною (будь-якої біржі групи), якщо та в межах
// arbClusterRatio. Слабкий ключ — лише контракт, якого немає в CoinGecko
// (Gate ACE: інша адреса, ніж у KuCoin), — теж спершу шукає групу coin_id за
// ціною, і тільки якщо такої немає, лишається окремим токеном.
func groupByIdentity(quotes []ExchangePrice) (groups map[string][]ExchangePrice, unknown []ExchangePrice) {
	groups = make(map[string][]ExchangePrice)
	var loose []ExchangePrice
	for _, q := range quotes {
		if strings.HasPrefix(q.key, "cg:") {
			groups[q.key] = append(groups[q.key], q)
		} else {
			loose = append(loose, q)
		}
	}
	known := make(map[string][]ExchangePrice, len(groups)) // лише coin_id
	for k, g := range groups {
		known[k] = g
	}
	for _, q := range loose {
		best, bestDist := "", 0.0
		for k, g := range known {
			for _, m := range g {
				r := q.Price / m.Price
				if r < 1 {
					r = 1 / r
				}
				if r <= arbClusterRatio && (best == "" || r < bestDist) {
					best, bestDist = k, r
				}
			}
		}
		switch {
		case best != "":
			q.key = "" // приєднано за ціною — не підтверджено
			groups[best] = append(groups[best], q)
		case q.key != "":
			groups[q.key] = append(groups[q.key], q)
		default:
			unknown = append(unknown, q)
		}
	}
	return groups, unknown
}

// spreadRow — найкращий спред усередині набору цін одного токена.
func spreadRow(symbol string, quotes []ExchangePrice, minSpreadPct float64) (ArbitrageOpportunity, bool) {
	if len(quotes) < 2 {
		return ArbitrageOpportunity{}, false
	}
	main, excluded, mismatch := clusterPrices(quotes)
	if len(main) < 2 {
		return ArbitrageOpportunity{}, false
	}
	lo, hi := main[0], main[len(main)-1]
	spreadPct := (hi.Price - lo.Price) / lo.Price * 100
	if spreadPct < minSpreadPct || lo.Exchange == hi.Exchange {
		return ArbitrageOpportunity{}, false
	}
	return ArbitrageOpportunity{
		Symbol:       symbol,
		BuyExchange:  lo.Exchange,
		BuyPrice:     lo.Price,
		SellExchange: hi.Exchange,
		SellPrice:    hi.Price,
		SpreadUSD:    hi.Price - lo.Price,
		SpreadPct:    spreadPct,
		Mismatch:     mismatch,
		Excluded:     excluded,
	}, true
}

func allIdentified(quotes []ExchangePrice) bool {
	for _, q := range quotes {
		if q.key == "" {
			return false
		}
	}
	return true
}

func otherTokens(groups map[string][]ExchangePrice, names map[string]string, selfKey string) []OtherToken {
	var out []OtherToken
	for key, g := range groups {
		if key == selfKey {
			continue // це сам рядок
		}
		ot := OtherToken{CoinName: names[key]}
		if strings.HasPrefix(key, "cg:") {
			ot.CoinID = strings.TrimPrefix(key, "cg:")
		}
		for _, q := range g {
			ot.Exchanges = append(ot.Exchanges, q.Exchange)
		}
		sort.Strings(ot.Exchanges)
		out = append(out, ot)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CoinName < out[j].CoinName })
	return out
}

// clusterPrices ділить ціни на групи сусідніх (у межах arbClusterRatio) і
// повертає найбільшу групу (відсортовану за ціною) та решту. mismatch=true —
// найбільших груп кілька, тож «справжню» обрати не можна; тоді main — усі ціни.
func clusterPrices(quotes []ExchangePrice) (main, excluded []ExchangePrice, mismatch bool) {
	sorted := append([]ExchangePrice(nil), quotes...)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].Price != sorted[j].Price {
			return sorted[i].Price < sorted[j].Price
		}
		return sorted[i].Exchange < sorted[j].Exchange
	})

	var clusters [][]ExchangePrice
	start := 0
	for i := 1; i <= len(sorted); i++ {
		if i == len(sorted) || sorted[i].Price/sorted[i-1].Price > arbClusterRatio {
			clusters = append(clusters, sorted[start:i])
			start = i
		}
	}
	if len(clusters) == 1 {
		return clusters[0], nil, false
	}

	best, ties := 0, 0
	for i, c := range clusters {
		switch {
		case len(c) > len(clusters[best]):
			best, ties = i, 0
		case i != best && len(c) == len(clusters[best]):
			ties++
		}
	}
	if ties > 0 {
		return sorted, nil, true // усі ціни, від меншої до більшої
	}
	for i, c := range clusters {
		if i != best {
			excluded = append(excluded, c...)
		}
	}
	sort.Slice(excluded, func(i, j int) bool { return excluded[i].Exchange < excluded[j].Exchange })
	return clusters[best], excluded, false
}
