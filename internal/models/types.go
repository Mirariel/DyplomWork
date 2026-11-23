package models

import (
	"bytes"
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// Leverage — кредитне плече. У БД — DECIMAL(6,2) (схема v4), у JSON —
// рядок "10x" / "2.5x" / "0x", як і раніше: фронтенд розбирає саме такий
// формат, тож HTTP-контракт не змінюється. 0 = невідоме плече (UI показує "—").
type Leverage float64

// ParseLeverage: "10x" → 10, "2.5" → 2.5, "", "0x", некоректне → 0.
func ParseLeverage(s string) Leverage {
	v, err := strconv.ParseFloat(strings.TrimSuffix(strings.ToLower(strings.TrimSpace(s)), "x"), 64)
	if err != nil || v < 0 {
		return 0
	}
	return Leverage(v)
}

// String повертає "10x" / "2.5x".
func (l Leverage) String() string {
	return strconv.FormatFloat(float64(l), 'f', -1, 64) + "x"
}

func (l Leverage) MarshalJSON() ([]byte, error) {
	return json.Marshal(l.String())
}

// UnmarshalJSON приймає і "10x", і число 10.
func (l *Leverage) UnmarshalJSON(b []byte) error {
	if bytes.Equal(b, []byte("null")) {
		*l = 0
		return nil
	}
	var s string
	if err := json.Unmarshal(b, &s); err == nil {
		*l = ParseLeverage(s)
		return nil
	}
	var f float64
	if err := json.Unmarshal(b, &f); err != nil {
		return fmt.Errorf("leverage: %w", err)
	}
	*l = Leverage(f)
	return nil
}

// NullLeverage — плече ордера: NULL для спот-ордерів. JSON: "" для NULL
// (як старий VARCHAR ”), інакше "10x".
type NullLeverage struct {
	Leverage Leverage
	Valid    bool
}

// NewNullLeverage з рядка запиту ("" → NULL).
func NewNullLeverage(s string) NullLeverage {
	if strings.TrimSpace(s) == "" {
		return NullLeverage{}
	}
	return NullLeverage{Leverage: ParseLeverage(s), Valid: true}
}

func (n NullLeverage) MarshalJSON() ([]byte, error) {
	if !n.Valid {
		return []byte(`""`), nil
	}
	return n.Leverage.MarshalJSON()
}

func (n *NullLeverage) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err == nil {
		*n = NewNullLeverage(s)
		return nil
	}
	var l Leverage
	if err := l.UnmarshalJSON(b); err != nil {
		return err
	}
	*n = NullLeverage{Leverage: l, Valid: true}
	return nil
}

func (n *NullLeverage) Scan(src interface{}) error {
	if src == nil {
		*n = NullLeverage{}
		return nil
	}
	var f float64
	switch v := src.(type) {
	case []byte:
		p, err := strconv.ParseFloat(string(v), 64)
		if err != nil {
			return err
		}
		f = p
	case string:
		p, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return err
		}
		f = p
	case float64:
		f = v
	case int64:
		f = float64(v)
	default:
		return fmt.Errorf("NullLeverage: unsupported type %T", src)
	}
	*n = NullLeverage{Leverage: Leverage(f), Valid: true}
	return nil
}

func (n NullLeverage) Value() (driver.Value, error) {
	if !n.Valid {
		return nil, nil
	}
	return float64(n.Leverage), nil
}

// MarginMode — ENUM('cross','isolated') у схемі v4.
type MarginMode string

const (
	MarginCross    MarginMode = "cross"
	MarginIsolated MarginMode = "isolated"
)

// NormalizeMarginMode зводить відповідь біржі до ENUM; невідоме → cross
// (так само, як раніше робив синк для порожнього значення).
func NormalizeMarginMode(s string) MarginMode {
	if strings.EqualFold(strings.TrimSpace(s), string(MarginIsolated)) {
		return MarginIsolated
	}
	return MarginCross
}

// PositionStatus — ENUM('open','closed').
type PositionStatus string

const (
	PositionOpen   PositionStatus = "open"
	PositionClosed PositionStatus = "closed"
)

// PosSide — orders.pos_side ENUM('net','long','short') для hedge mode.
type PosSide string

const (
	PosSideNet   PosSide = "net"
	PosSideLong  PosSide = "long"
	PosSideShort PosSide = "short"
)
