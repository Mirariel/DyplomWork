package exchange

import (
	"context"
	"math"
	"strconv"
	"strings"
	"time"
)

// ClosedOrdersImporter — опційний інтерфейс: відновлення закритих угод з
// історії ОРДЕРІВ біржі для періоду, який уже не віддає основний ендпоінт
// закритих позицій (GetClosedTrades).
//
// OKX: positions-history віддає ~7 місяців, а orders-history-archive — ~1 рік.
type ClosedOrdersImporter interface {
	GetClosedTradesFromOrders(ctx context.Context, creds Credentials, startMs, endMs int64) ([]ClosedTrade, error)
}

// okxArchiveOrder — запис /api/v5/trade/orders-history-archive.
type okxArchiveOrder struct {
	InstType   string `json:"instType"`
	InstId     string `json:"instId"`
	OrdId      string `json:"ordId"`
	Side       string `json:"side"`    // buy | sell
	PosSide    string `json:"posSide"` // long | short | net
	TdMode     string `json:"tdMode"`  // cross | isolated | cash
	AvgPx      string `json:"avgPx"`
	AccFillSz  string `json:"accFillSz"` // у контрактах (SWAP/FUTURES)
	Pnl        string `json:"pnl"`
	Fee        string `json:"fee"` // від'ємна для списаної комісії
	Lever      string `json:"lever"`
	ReduceOnly string `json:"reduceOnly"`
	State      string `json:"state"`
	CTime      string `json:"cTime"`
	UTime      string `json:"uTime"`
}

// okxOrderHistoryInstTypes — типи інструментів з позиціями (як у positions-history).
var okxOrderHistoryInstTypes = []string{"SWAP", "FUTURES", "MARGIN"}

// okxOrderClosesPosition: ордер закриває (повністю чи частково) позицію.
func okxOrderClosesPosition(o okxArchiveOrder) bool {
	if parseFloat(o.AccFillSz) <= 0 {
		return false
	}
	switch strings.ToLower(o.PosSide) {
	case "long":
		return o.Side == "sell"
	case "short":
		return o.Side == "buy"
	}
	// net mode: закривальний ордер має реалізований PnL або reduceOnly
	return parseFloat(o.Pnl) != 0 || o.ReduceOnly == "true"
}

// okxOrderToClosedTrade перетворює закривальний ордер на закриту угоду.
//
// Наближення порівняно з positions-history (бо ордер не знає про позицію):
//   - EntryPrice обчислюється з PnL: LONG: exit − pnl/(qty·ctVal), SHORT: exit + pnl/(qty·ctVal);
//   - Fee — лише комісія закривального ордера (без комісії відкриття);
//   - OpenedAt невідомий (0); частковi закриття — окремі угоди.
//
// Quantity — у контрактах, як і в GetClosedTrades (positions-history).
func okxOrderToClosedTrade(o okxArchiveOrder, ctVal float64) ClosedTrade {
	if ctVal <= 0 {
		ctVal = 1
	}
	qty := parseFloat(o.AccFillSz)
	exit := parseFloat(o.AvgPx)
	pnl := parseFloat(o.Pnl)

	side := "LONG"
	switch strings.ToLower(o.PosSide) {
	case "long":
		side = "LONG"
	case "short":
		side = "SHORT"
	default: // net: sell закриває long, buy закриває short
		if o.Side == "buy" {
			side = "SHORT"
		}
	}

	entry := exit
	if qty > 0 {
		if side == "LONG" {
			entry = exit - pnl/(qty*ctVal)
		} else {
			entry = exit + pnl/(qty*ctVal)
		}
	}

	fee := parseFloat(o.Fee)
	if fee < 0 {
		fee = -fee
	}
	mgn := strings.ToLower(o.TdMode)
	if mgn != "isolated" {
		mgn = "cross"
	}

	return ClosedTrade{
		Symbol:           normalizeSymbol(o.InstId),
		Side:             side,
		Quantity:         qty,
		EntryPrice:       entry,
		ClosePrice:       exit,
		PnL:              pnl,
		Leverage:         int(parseFloat(o.Lever)),
		Fee:              fee,
		NotionalUsd:      qty * ctVal * exit,
		NotionalEntryUsd: qty * ctVal * entry,
		MarginMode:       mgn,
		OpenedAt:         0,
		ClosedAt:         parseInt64(o.UTime),
	}
}

// okxOrderPageFetcher — одна сторінка orders-history-archive для instType;
// after = ordId-курсор ("" — найновіші).
type okxOrderPageFetcher func(instType, after string) (code string, items []okxArchiveOrder, err error)

// collectClosingOrders посторінково збирає закривальні ордери з uTime у [startMs, endMs].
// Зупиняється на неповній сторінці або коли ордери стали старші за startMs.
func collectClosingOrders(fetch okxOrderPageFetcher, startMs, endMs int64, pause time.Duration) ([]okxArchiveOrder, error) {
	var out []okxArchiveOrder
	seen := make(map[string]bool)
	for _, instType := range okxOrderHistoryInstTypes {
		after := ""
		for page := 0; page < okxHistoryMaxPages; page++ {
			if pause > 0 && (page > 0 || len(out) > 0) {
				time.Sleep(pause)
			}
			code, items, err := fetch(instType, after)
			if err != nil {
				if page == 0 && len(out) == 0 {
					return nil, err
				}
				break // часткові дані: імпорт ідемпотентний, решту дотягне наступний запуск
			}
			if code != "0" || len(items) == 0 {
				break
			}
			oldestCTime := int64(math.MaxInt64)
			for _, o := range items {
				if ct := parseInt64(o.CTime); ct > 0 && ct < oldestCTime {
					oldestCTime = ct
				}
				ut := parseInt64(o.UTime)
				if ut < startMs || ut > endMs || seen[o.OrdId] || !okxOrderClosesPosition(o) {
					continue
				}
				seen[o.OrdId] = true
				out = append(out, o)
			}
			after = items[len(items)-1].OrdId
			if len(items) < okxHistoryPageLimit || oldestCTime < startMs {
				break
			}
		}
	}
	return out, nil
}

// GetClosedTradesFromOrders — див. ClosedOrdersImporter.
func (o *OKX) GetClosedTradesFromOrders(ctx context.Context, creds Credentials, startMs, endMs int64) ([]ClosedTrade, error) {
	orders, err := collectClosingOrders(func(instType, after string) (string, []okxArchiveOrder, error) {
		var resp struct {
			Code string            `json:"code"`
			Data []okxArchiveOrder `json:"data"`
		}
		params := map[string]string{
			"instType": instType,
			"limit":    strconv.Itoa(okxHistoryPageLimit),
			"end":      strconv.FormatInt(endMs, 10),
		}
		if after != "" {
			params["after"] = after
		}
		if err := o.get(ctx, "/api/v5/trade/orders-history-archive", params, creds, &resp); err != nil {
			return "", nil, err
		}
		return resp.Code, resp.Data, nil
	}, startMs, endMs, okxHistoryPagePause)
	if err != nil {
		return nil, err
	}

	ids := make([]string, 0, len(orders))
	for _, ord := range orders {
		ids = append(ids, ord.InstId)
	}
	ctVals := o.ctValFor(ctx, ids)

	trades := make([]ClosedTrade, 0, len(orders))
	for _, ord := range orders {
		ctVal := ctVals[ord.InstId]
		if ord.InstType == "MARGIN" {
			ctVal = 1 // маржинальна торгівля — кількість уже в базовому активі
		}
		trades = append(trades, okxOrderToClosedTrade(ord, ctVal))
	}
	return trades, nil
}
