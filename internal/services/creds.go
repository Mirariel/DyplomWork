package services

import (
	"database/sql"
	"errors"
	"fmt"

	"github.com/okochadmytro/tradetracker/internal/models"
	"github.com/okochadmytro/tradetracker/internal/services/exchange"
)

// Помилки ResolveTrader. Усі три — «налаштування»: повтор їх не виправить.
var (
	ErrUnknownExchange     = errors.New("unknown exchange")
	ErrTradingNotSupported = errors.New("exchange does not support trading")
)

// IsAccountSetupError — помилка, яку не виправить повтор: немає активного
// ключа, невідома біржа або біржа без торгівлі через API.
func IsAccountSetupError(err error) bool {
	return errors.Is(err, exchange.ErrNoCredentials) ||
		errors.Is(err, ErrUnknownExchange) ||
		errors.Is(err, ErrTradingNotSupported)
}

// ErrAccountUnavailable — ключ є, але прочитати його не вдалося (БД, розшифрування).
var ErrAccountUnavailable = errors.New("account unavailable")

// IsAccountError — помилка ResolveTrader, а не біржі.
func IsAccountError(err error) bool {
	return IsAccountSetupError(err) || errors.Is(err, ErrAccountUnavailable)
}

// DecryptCredentials розшифровує ключі рядка api_credentials (і переносить позначку demo).
// Passphrase (OKX, KuCoin), що не розшифровується, — теж помилка: інакше
// біржа отримала б порожню passphrase і відповіла б невиразною помилкою підпису.
func (e *EncryptionService) DecryptCredentials(c *models.ApiCredential) (exchange.Credentials, error) {
	apiKey, err := e.Decrypt(c.ApiKeyEncrypted)
	if err != nil {
		return exchange.Credentials{}, fmt.Errorf("decrypt api key: %w", err)
	}
	apiSecret, err := e.Decrypt(c.ApiSecretEncrypted)
	if err != nil {
		return exchange.Credentials{}, fmt.Errorf("decrypt api secret: %w", err)
	}
	passphrase := ""
	if c.PassphraseEncrypted != nil && *c.PassphraseEncrypted != "" {
		if passphrase, err = e.Decrypt(*c.PassphraseEncrypted); err != nil {
			return exchange.Credentials{}, fmt.Errorf("decrypt passphrase: %w", err)
		}
	}
	return exchange.Credentials{APIKey: apiKey, APISecret: apiSecret, Passphrase: passphrase, Demo: c.IsDemo}, nil
}

// AccountTrader — розшифровані ключі біржового акаунту і адаптери його біржі.
type AccountTrader struct {
	Creds    exchange.Credentials
	Exchange string            // назва біржі акаунту
	Ex       exchange.Exchange // читання: баланси, ціни, позиції
	Trader   exchange.Trader   // ордери
}

// ResolveTrader знаходить активний ключ користувача, розшифровує його і
// повертає торговий адаптер біржі цього ключа.
//
// Помилки: exchange.ErrNoCredentials (credentialID nil, ключ не знайдено або
// неактивний), ErrUnknownExchange, ErrTradingNotSupported — перевіряти через
// errors.Is / IsAccountSetupError; інші — БД або розшифрування.
func ResolveTrader(
	portfolio *models.PortfolioRepository,
	enc *EncryptionService,
	exchanges map[string]exchange.Exchange,
	userID int64,
	credentialID *int64,
) (AccountTrader, error) {
	if credentialID == nil {
		return AccountTrader{}, exchange.ErrNoCredentials
	}
	c, err := portfolio.GetCredentialByID(*credentialID, userID)
	if errors.Is(err, sql.ErrNoRows) {
		return AccountTrader{}, fmt.Errorf("credential %d: %w", *credentialID, exchange.ErrNoCredentials)
	}
	if err != nil {
		return AccountTrader{}, fmt.Errorf("%w: load credential %d: %w", ErrAccountUnavailable, *credentialID, err)
	}

	at := AccountTrader{Exchange: c.Exchange}
	var ok bool
	if at.Ex, ok = exchanges[c.Exchange]; !ok {
		return at, fmt.Errorf("%w: %s", ErrUnknownExchange, c.Exchange)
	}
	if at.Trader, ok = at.Ex.(exchange.Trader); !ok {
		return at, fmt.Errorf("%w: %s", ErrTradingNotSupported, c.Exchange)
	}
	if at.Creds, err = enc.DecryptCredentials(c); err != nil {
		return at, fmt.Errorf("%w: credential %d: %w", ErrAccountUnavailable, *credentialID, err)
	}
	return at, nil
}
