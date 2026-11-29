package services

import (
	"testing"

	"github.com/okochadmytro/tradetracker/internal/models"
	"github.com/okochadmytro/tradetracker/internal/services/exchange"
)

func TestOrderChanged(t *testing.T) {
	open := models.Order{Status: "new"}
	cases := []struct {
		name string
		o    models.Order
		live exchange.PlacedOrder
		want bool
	}{
		{"still open", open, exchange.PlacedOrder{Status: exchange.OrderStatusNew}, false},
		{"filled", open, exchange.PlacedOrder{Status: exchange.OrderStatusFilled, FilledQty: 1}, true},
		{"cancelled", open, exchange.PlacedOrder{Status: exchange.OrderStatusCancelled}, true},
		{"partial fill grows", models.Order{Status: "partial", FilledQty: 1}, exchange.PlacedOrder{Status: exchange.OrderStatusPartial, FilledQty: 2}, true},
		{"empty status ignored", open, exchange.PlacedOrder{}, false},
	}
	for _, c := range cases {
		if got := orderChanged(c.o, c.live); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestIsFinalOrderStatus(t *testing.T) {
	for _, s := range []exchange.OrderStatus{exchange.OrderStatusFilled, exchange.OrderStatusCancelled, exchange.OrderStatusRejected} {
		if !IsFinalOrderStatus(s) {
			t.Errorf("%s should be final", s)
		}
	}
	for _, s := range []exchange.OrderStatus{exchange.OrderStatusNew, exchange.OrderStatusPartial} {
		if IsFinalOrderStatus(s) {
			t.Errorf("%s should not be final", s)
		}
	}
}
