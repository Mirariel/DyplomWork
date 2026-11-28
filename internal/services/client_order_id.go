package services

import (
	"crypto/rand"
	"encoding/hex"
)

// NewClientOrderID генерує orders.client_order_id — ВИКЛИКАТИ ДО звернення
// до біржі: той самий ID при ретраї після таймауту не дасть біржі створити
// дублікат ордера.
//
// Формат: "tt" + 30 hex = 32 символи [a-z0-9] — сумісно з обмеженнями
// Binance newClientOrderId (≤36), OKX clOrdId (≤32, лише літери/цифри) і
// Bybit orderLinkId (≤36).
func NewClientOrderID() string {
	b := make([]byte, 15)
	if _, err := rand.Read(b); err != nil {
		panic("crypto/rand: " + err.Error())
	}
	return "tt" + hex.EncodeToString(b)
}
