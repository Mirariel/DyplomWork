package exchange

// Demo Trading: окремі сервери бірж з віртуальним балансом. Ключі створюються
// в демо-режимі того самого акаунту біржі й працюють лише з демо-сервером.
//
// На демо-сервер ідуть лише запити з ключем (баланси, позиції, ордери).
// Публічні дані (ціни, правила інструментів, ctVal) беруться з основного
// сервера: інструменти й кроки лоту там ті самі.
const (
	binanceDemoSpotURL    = "https://demo-api.binance.com"
	binanceDemoFuturesURL = "https://demo-fapi.binance.com"
	bybitDemoURL          = "https://api-demo.bybit.com"
	// OKX: той самий сервер, демо-режим вмикає заголовок
	okxDemoHeader = "x-simulated-trading"
)

// SupportsDemo — чи підтримує біржа ключі Demo Trading у застосунку.
func SupportsDemo(exchange string) bool {
	switch exchange {
	case "binance", "okx", "bybit":
		return true
	}
	return false
}

func binanceSpotBase(c Credentials) string {
	if c.Demo {
		return binanceDemoSpotURL
	}
	return binanceSpotURL
}

func binanceFuturesBase(c Credentials) string {
	if c.Demo {
		return binanceDemoFuturesURL
	}
	return binanceFuturesURL
}

func bybitBase(c Credentials) string {
	if c.Demo {
		return bybitDemoURL
	}
	return bybitBaseURL
}

// okxDemo додає заголовок демо-режиму до підписаного запиту OKX.
func okxDemo(c Credentials, headers map[string]string) map[string]string {
	if c.Demo {
		headers[okxDemoHeader] = "1"
	}
	return headers
}
