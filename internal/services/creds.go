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

// DecryptCredentials розшифровує ключі рядка api_credentials.
// Passphrase (OKX, KuCoin), що не розшифровується, — теж помилка: інакше
// біржа отримала б порожню passphrase і відповіла б невиразною помилкою підпису.
func (e *EncryptionService) DecryptCredentials(apiKeyEnc, apiSecretEnc string, passphraseEnc *string) (exchange.Credentials, error) {
	apiKey, err := e.Decrypt(apiKeyEnc)
	if err != nil {
		return exchange.Credentials{}, fmt.Errorf("decrypt api key: %w", err)
	}
	apiSecret, err := e.Decrypt(apiSecretEnc)
	if err != nil {
		return exchange.Credentials{}, fmt.Errorf("decrypt api secret: %w", err)
	}
	passphrase := ""
	if passphraseEnc != nil && *passphraseEnc != "" {
		if passphrase, err = e.Decrypt(*passphraseEnc); err != nil {
			return exchange.Credentials{}, fmt.Errorf("decrypt passphrase: %w", err)
		}
	}
	return exchange.Credentials{APIKey: apiKey, APISecret: apiSecret, Passphrase: passphrase}, nil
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
		return AccountTrader{}, fmt.Errorf("load credential %d: %w", *credentialID, err)
	}

	at := AccountTrader{Exchange: c.Exchange}
	var ok bool
	if at.Ex, ok = exchanges[c.Exchange]; !ok {
		return at, fmt.Errorf("%w: %s", ErrUnknownExchange, c.Exchange)
	}
	if at.Trader, ok = at.Ex.(exchange.Trader); !ok {
		return at, fmt.Errorf("%w: %s", ErrTradingNotSupported, c.Exchange)
	}
	if at.Creds, err = enc.DecryptCredentials(c.ApiKeyEncrypted, c.ApiSecretEncrypted, c.PassphraseEncrypted); err != nil {
		return at, fmt.Errorf("credential %d: %w", *credentialID, err)
	}
	return at, nil
}
