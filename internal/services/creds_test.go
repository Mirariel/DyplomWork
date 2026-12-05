package services

import (
	"errors"
	"testing"

	"github.com/okochadmytro/tradetracker/internal/models"
	"github.com/okochadmytro/tradetracker/internal/services/exchange"
)

func testEnc(t *testing.T) *EncryptionService {
	t.Helper()
	enc, err := NewEncryptionService("0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	return enc
}

func TestDecryptCredentials(t *testing.T) {
	enc := testEnc(t)
	key, _ := enc.Encrypt("key")
	secret, _ := enc.Encrypt("secret")
	pass, _ := enc.Encrypt("pass")

	cred := func(k, s string, p *string, demo bool) *models.ApiCredential {
		return &models.ApiCredential{ApiKeyEncrypted: k, ApiSecretEncrypted: s, PassphraseEncrypted: p, IsDemo: demo}
	}

	got, err := enc.DecryptCredentials(cred(key, secret, &pass, true))
	if err != nil || got != (exchange.Credentials{APIKey: "key", APISecret: "secret", Passphrase: "pass", Demo: true}) {
		t.Errorf("full: %+v %v", got, err)
	}
	empty := ""
	if got, err := enc.DecryptCredentials(cred(key, secret, &empty, false)); err != nil || got.Passphrase != "" {
		t.Errorf("empty passphrase: %+v %v", got, err)
	}
	if _, err := enc.DecryptCredentials(cred(key, secret, nil, false)); err != nil {
		t.Errorf("no passphrase: %v", err)
	}
	// Раніше зіпсована passphrase мовчки ставала порожньою
	bad := "not-base64!"
	if _, err := enc.DecryptCredentials(cred(key, secret, &bad, false)); err == nil {
		t.Error("broken passphrase must fail")
	}
	if _, err := enc.DecryptCredentials(cred("not-base64!", secret, nil, false)); err == nil {
		t.Error("broken api key must fail")
	}
}

// fakeExchange — біржа лише для читання (без Trader).
type fakeExchange struct{ exchange.Exchange }

func TestResolveTrader(t *testing.T) {
	db, up := migrateTestDB(t, 21)
	up()
	enc := testEnc(t)
	portfolio := models.NewPortfolioRepository(db)

	key, _ := enc.Encrypt("k")
	secret, _ := enc.Encrypt("s")
	user := mustExec(t, db, `INSERT INTO users (username, email, password) VALUES ('r','r@t','x')`)
	addCred := func(exchange string, active int) int64 {
		return mustExec(t, db, `INSERT INTO api_credentials (user_id, exchange, label, api_key_hint, api_key_encrypted, api_secret_encrypted, is_active) VALUES (?, ?, ?, '', ?, ?, ?)`,
			user, exchange, exchange, key, secret, active)
	}
	binance, kraken, gate, inactive := addCred("binance", 1), addCred("kraken", 1), addCred("gate", 1), addCred("bybit", 0)

	trader := &fakeTrader{}
	exchanges := map[string]exchange.Exchange{
		"binance": struct {
			exchange.Exchange
			exchange.Trader
		}{fakeExchange{}, trader},
		"kraken": fakeExchange{},
	}

	at, err := ResolveTrader(portfolio, enc, exchanges, user, &binance)
	if err != nil || at.Exchange != "binance" || at.Creds.APIKey != "k" || at.Trader == nil || at.Ex == nil {
		t.Fatalf("binance: %+v %v", at, err)
	}

	cases := []struct {
		name string
		id   *int64
		uid  int64
		want error
	}{
		{"nil credential", nil, user, exchange.ErrNoCredentials},
		{"inactive", &inactive, user, exchange.ErrNoCredentials},
		{"other user", &binance, user + 1, exchange.ErrNoCredentials},
		{"read-only exchange", &kraken, user, ErrTradingNotSupported},
		{"unknown exchange", &gate, user, ErrUnknownExchange},
	}
	for _, c := range cases {
		_, err := ResolveTrader(portfolio, enc, exchanges, c.uid, c.id)
		if !errors.Is(err, c.want) || !IsAccountSetupError(err) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
	}

	// Зіпсовані ключі — не «налаштування»: бот не зупиняється назавжди
	mustExec(t, db, `UPDATE api_credentials SET api_secret_encrypted = 'broken' WHERE id = ?`, binance)
	if _, err := ResolveTrader(portfolio, enc, exchanges, user, &binance); err == nil || IsAccountSetupError(err) {
		t.Errorf("broken secret: %v", err)
	}
}
