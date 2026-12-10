package services

import (
	"testing"
	"time"

	"github.com/okochadmytro/tradetracker/internal/models"
)

func TestBotService_DueAndWake(t *testing.T) {
	s := NewBotService(nil, nil, nil, nil, nil)
	cred := int64(7)
	bot := models.Bot{ID: 1, CredentialID: &cred}
	t0 := time.Now()

	if !s.due(bot, t0) {
		t.Fatal("first check must be due")
	}
	if s.due(bot, t0.Add(2*time.Second)) {
		t.Fatal("due again after 2 s without an event")
	}
	// подія ордера на ключі бота — перевірка одразу
	time.Sleep(time.Millisecond)
	s.Wake(cred)
	if !s.due(bot, time.Now()) {
		t.Fatal("not due after Wake")
	}
	if s.due(bot, time.Now()) {
		t.Fatal("one Wake must trigger one check")
	}
	// подія на іншому ключі бота не будить
	s.Wake(99)
	if s.due(bot, time.Now()) {
		t.Fatal("woken by another credential")
	}
	// без подій — раз на botCheckEvery
	if !s.due(bot, time.Now().Add(botCheckEvery)) {
		t.Fatal("not due after botCheckEvery")
	}
}
