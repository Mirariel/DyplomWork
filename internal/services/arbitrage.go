package services

// Сканер арбітражу: різниця ціни однієї монети між біржами.
//
// Однаковий тікер на різних біржах не гарантує однаковий токен: ELON, HOLD, MA,
// BIFI на одних біржах — одні проєкти, на інших — зовсім інші (або токенізовані
// акції). Ціни таких «двійників» відрізняються в рази, і наївне порівняння давало
// «спреди» в мільйони відсотків.
//
// Тому ціни монети групуються: відсортовані за зростанням ціни бірж, що
// відрізняються від сусідньої не більше ніж на arbClusterRatio, — одна група
// (ймовірно, той самий токен). Спред рахується лише всередині найбільшої групи,
// біржі з інших груп повертаються як Excluded. Якщо найбільших груп кілька
// (наприклад, одна біржа проти однієї), визначити справжній токен неможливо —
// такий рядок позначається Mismatch, і фронтенд за замовчуванням його ховає.

import (
	"context"
	"sort"
	"strings"
)

// arbClusterRatio — максимальне співвідношення сусідніх цін в одній групі (15%).
// Реальний арбітраж між великими біржами — частки відсотка, на неліквідних
// монетах — кілька відсотків; розрив у 15%+ майже завжди означає інший токен
// або заморожений ринок, з яким торгувати однаково не вийде.
const arbClusterRatio = 1.15

// ArbitrageOpportunity — різниця ціни одного символу між двома біржами.
type ArbitrageOpportunity struct {
	Symbol       string  `json:"symbol"`
	BuyExchange  string  `json:"buy_exchange"`
	BuyPrice     float64 `json:"buy_price"`
	SellExchange string  `json:"sell_exchange"`
	SellPrice    float64 `json:"sell_price"`
	SpreadUSD    float64 `json:"spread_usd"`
	SpreadPct    float64 `json:"spread_pct"`
	// Mismatch — ціни бірж розходяться понад arbClusterRatio і більшості немає:
	// найімовірніше, під одним тікером різні токени.
	Mismatch bool `json:"mismatch"`
	// Excluded — біржі з цим тікером, ціна яких не схожа на ціну основної групи
	// (ймовірно, інший токен). Не беруть участі в спреді.
	Excluded []ExchangePrice `json:"excluded,omitempty"`
}

// ExchangePrice — ціна символу на біржі.
type ExchangePrice struct {
	Exchange string  `json:"exchange"`
	Price    float64 `json:"price"`
}

// GetArbitrage повертає можливості, де різниця цін >= minSpreadPct%.
// Ціни — з кешу PriceService (потоки / REST з TTL 30 с), без нових запитів,
// якщо кеш свіжий.
func (s *AnalyticsService) GetArbitrage(_ context.Context, minSpreadPct float64) []ArbitrageOpportunity {
	if s.prices == nil {
		return []ArbitrageOpportunity{}
	}
	return findArbitrage(s.prices.LivePricesAll(), minSpreadPct)
}

// findArbitrage — чиста функція сканера (exchange → symbol → price).
// Беруться лише ключі виду BASEUSDT: так кожна біржа віддає пари до USDT.
func findArbitrage(byExchange map[string]map[string]float64, minSpreadPct float64) []ArbitrageOpportunity {
	bySymbol := make(map[string][]ExchangePrice)
	for exName, prices := range byExchange {
		for key, price := range prices {
			base, ok := strings.CutSuffix(key, "USDT")
			if !ok || base == "" || price <= 0 || stableSymbols[base] {
				continue
			}
			bySymbol[base] = append(bySymbol[base], ExchangePrice{Exchange: exName, Price: price})
		}
	}

	opps := make([]ArbitrageOpportunity, 0)
	for symbol, quotes := range bySymbol {
		if len(quotes) < 2 {
			continue
		}
		// mismatch: main — усі ціни (показуємо як є, але з позначкою)
		main, excluded, mismatch := clusterPrices(quotes)
		if len(main) < 2 {
			continue
		}
		lo, hi := main[0], main[len(main)-1]
		spreadPct := (hi.Price - lo.Price) / lo.Price * 100
		if spreadPct < minSpreadPct || lo.Exchange == hi.Exchange {
			continue
		}
		opps = append(opps, ArbitrageOpportunity{
			Symbol:       symbol,
			BuyExchange:  lo.Exchange,
			BuyPrice:     lo.Price,
			SellExchange: hi.Exchange,
			SellPrice:    hi.Price,
			SpreadUSD:    hi.Price - lo.Price,
			SpreadPct:    spreadPct,
			Mismatch:     mismatch,
			Excluded:     excluded,
		})
	}

	// Спершу достовірні, всередині — за спредом
	sort.Slice(opps, func(i, j int) bool {
		if opps[i].Mismatch != opps[j].Mismatch {
			return !opps[i].Mismatch
		}
		if opps[i].SpreadPct != opps[j].SpreadPct {
			return opps[i].SpreadPct > opps[j].SpreadPct
		}
		return opps[i].Symbol < opps[j].Symbol
	})
	return opps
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
