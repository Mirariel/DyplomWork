package services

import (
	"github.com/okochadmytro/tradetracker/internal/models"
	"github.com/okochadmytro/tradetracker/internal/services/exchange"
)

// GetUserCredsByID знаходить і розшифровує API credentials за credential ID.
func GetUserCredsByID(
	portfolio *models.PortfolioRepository,
	enc *EncryptionService,
	userID int64,
	credentialID int64,
) (exchange.Credentials, string, error) {
	c, err := portfolio.GetCredentialByID(credentialID, userID)
	if err != nil {
		return exchange.Credentials{}, "", err
	}
	apiKey, err := enc.Decrypt(c.ApiKeyEncrypted)
	if err != nil {
		return exchange.Credentials{}, "", err
	}
	apiSecret, err := enc.Decrypt(c.ApiSecretEncrypted)
	if err != nil {
		return exchange.Credentials{}, "", err
	}
	passphrase := ""
	if c.PassphraseEncrypted != nil {
		passphrase, _ = enc.Decrypt(*c.PassphraseEncrypted)
	}
	return exchange.Credentials{
		APIKey:     apiKey,
		APISecret:  apiSecret,
		Passphrase: passphrase,
	}, c.Exchange, nil
}

// GetAccountCreds — розшифровані ключі конкретного біржового акаунту
// (bots/smart_orders/orders мають credential_id). Схема v4: пошуку ключа
// "за назвою біржі" більше немає — з кількома ключами однієї біржі він
// брав би довільний.
func GetAccountCreds(
	portfolio *models.PortfolioRepository,
	enc *EncryptionService,
	userID int64,
	credentialID *int64,
) (exchange.Credentials, error) {
	if credentialID == nil {
		return exchange.Credentials{}, exchange.ErrNoCredentials
	}
	creds, _, err := GetUserCredsByID(portfolio, enc, userID, *credentialID)
	return creds, err
}
