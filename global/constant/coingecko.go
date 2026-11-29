package constant

var (
	CoingeckoAPI      = "https://api.coingecko.com/api/v3"
	CoingeckoGetPrice = CoingeckoAPI + "/simple/price"

	// Free backup price APIs (no API key required).
	BinanceTickerPrice = "https://api.binance.com/api/v3/ticker/price"
	CoinCapAssetsAPI   = "https://api.coincap.io/v2/assets"
)

// Redis keys for cached market prices.
const (
	CRYPTO_PRICE_RAW    = "CRYPTO_PRICE_RAW"    // CoinGecko id-keyed JSON (bitcoin/ethereum/...)
	CRYPTO_PRICE_SYMBOL = "CRYPTO_PRICE_SYMBOL" // Symbol-keyed JSON (btc/eth/... ) for deshop
	CRYPTO_PRICE_META   = "CRYPTO_PRICE_META"   // {"updated_at": unix_ms, "source": "..."}
)

var (
	IDS_BTC   = "bitcoin"
	IDS_ETH   = "ethereum"
	IDS_USDT  = "tether"
	IDS_BNB   = "binancecoin"
	IDS_SOL   = "solana"
	IDS_USDC  = "usd-coin"
	IDS_XRP   = "ripple"
	IDS_TON   = "the-open-network"
	IDS_DOGE  = "dogecoin"
	IDS_ADA   = "cardano"
	IDS_TRX   = "tron"
	IDS_AVAX  = "avalanche-2"
	IDS_SHIB  = "shiba-inu"
	IDS_DOT   = "polkadot"
	IDS_LINK  = "chainlink"
	IDS_BCH   = "bitcoin-cash"
	IDS_DAI   = "dai"
	IDS_LTC   = "litecoin"
	IDS_POL   = "polygon-ecosystem-token"
	IDS_UNI   = "uniswap"
	IDS_PEPE  = "pepe"
	IDS_FIL   = "filecoin"
	IDS_ARB   = "arbitrum"
	IDS_OP    = "optimism"
	IDS_WIF   = "dogwifcoin"
	IDS_NOT   = "notcoin"
	IDS_BONK  = "bonk"
	IDS_AAVE  = "aave"
	IDS_FLOKI = "floki"
	IDS_JUP   = "jupiter"
	IDS_ENS   = "ethereum-name-service"
	IDS_W     = "wormhole"
	IDS_MEW   = "meow"
	IDS_WBTC  = "wrapped-bitcoin"
	IDS_WETH  = "weth"
	IDS_WSOL  = "wrapped-solana"
	IDS_SAND  = "the-sandbox"
)

var COIN_IDS = []string{
	IDS_BTC, IDS_ETH, IDS_USDT, IDS_BNB, IDS_SOL, IDS_USDC, IDS_XRP, IDS_TON,
	IDS_DOGE, IDS_ADA, IDS_TRX, IDS_AVAX, IDS_SHIB, IDS_DOT, IDS_LINK, IDS_BCH,
	IDS_DAI, IDS_LTC, IDS_POL, IDS_UNI, IDS_PEPE, IDS_FIL, IDS_ARB, IDS_OP,
	IDS_WIF, IDS_NOT, IDS_BONK, IDS_AAVE, IDS_FLOKI, IDS_JUP, IDS_ENS, IDS_W,
	IDS_MEW, IDS_WBTC, IDS_WETH, IDS_WSOL, IDS_SAND,
}

// PriceCoinMeta maps each CoinGecko id to backup-source identifiers.
type PriceCoinMeta struct {
	GeckoID     string
	BinancePair string // e.g. BTCUSDT; empty = stable ≈ 1 or alias
	CoinCapID   string // CoinCap asset id
	AliasOf     string // optional: copy USD from another gecko id (wrapped assets)
	StableUSD   bool   // force ≈ 1.0 USD
}

// PRICE_COINS is the canonical list used by primary + backup price fetchers.
var PRICE_COINS = []PriceCoinMeta{
	{GeckoID: IDS_BTC, BinancePair: "BTCUSDT", CoinCapID: "bitcoin"},
	{GeckoID: IDS_ETH, BinancePair: "ETHUSDT", CoinCapID: "ethereum"},
	{GeckoID: IDS_USDT, BinancePair: "USDTUSDT", CoinCapID: "tether", StableUSD: true},
	{GeckoID: IDS_BNB, BinancePair: "BNBUSDT", CoinCapID: "binance-coin"},
	{GeckoID: IDS_SOL, BinancePair: "SOLUSDT", CoinCapID: "solana"},
	{GeckoID: IDS_USDC, BinancePair: "USDCUSDT", CoinCapID: "usd-coin", StableUSD: true},
	{GeckoID: IDS_XRP, BinancePair: "XRPUSDT", CoinCapID: "xrp"},
	{GeckoID: IDS_TON, BinancePair: "TONUSDT", CoinCapID: "toncoin"},
	{GeckoID: IDS_DOGE, BinancePair: "DOGEUSDT", CoinCapID: "dogecoin"},
	{GeckoID: IDS_ADA, BinancePair: "ADAUSDT", CoinCapID: "cardano"},
	{GeckoID: IDS_TRX, BinancePair: "TRXUSDT", CoinCapID: "tron"},
	{GeckoID: IDS_AVAX, BinancePair: "AVAXUSDT", CoinCapID: "avalanche"},
	{GeckoID: IDS_SHIB, BinancePair: "SHIBUSDT", CoinCapID: "shiba-inu"},
	{GeckoID: IDS_DOT, BinancePair: "DOTUSDT", CoinCapID: "polkadot"},
	{GeckoID: IDS_LINK, BinancePair: "LINKUSDT", CoinCapID: "chainlink"},
	{GeckoID: IDS_BCH, BinancePair: "BCHUSDT", CoinCapID: "bitcoin-cash"},
	{GeckoID: IDS_DAI, BinancePair: "DAIUSDT", CoinCapID: "multi-collateral-dai", StableUSD: true},
	{GeckoID: IDS_LTC, BinancePair: "LTCUSDT", CoinCapID: "litecoin"},
	{GeckoID: IDS_POL, BinancePair: "POLUSDT", CoinCapID: "polygon-ecosystem-token"},
	{GeckoID: IDS_UNI, BinancePair: "UNIUSDT", CoinCapID: "uniswap"},
	{GeckoID: IDS_PEPE, BinancePair: "PEPEUSDT", CoinCapID: "pepe"},
	{GeckoID: IDS_FIL, BinancePair: "FILUSDT", CoinCapID: "filecoin"},
	{GeckoID: IDS_ARB, BinancePair: "ARBUSDT", CoinCapID: "arbitrum"},
	{GeckoID: IDS_OP, BinancePair: "OPUSDT", CoinCapID: "optimism"},
	{GeckoID: IDS_WIF, BinancePair: "WIFUSDT", CoinCapID: "dogwifhat"},
	{GeckoID: IDS_NOT, BinancePair: "NOTUSDT", CoinCapID: "notcoin"},
	{GeckoID: IDS_BONK, BinancePair: "BONKUSDT", CoinCapID: "bonk"},
	{GeckoID: IDS_AAVE, BinancePair: "AAVEUSDT", CoinCapID: "aave"},
	{GeckoID: IDS_FLOKI, BinancePair: "FLOKIUSDT", CoinCapID: "floki-inu"},
	{GeckoID: IDS_JUP, BinancePair: "JUPUSDT", CoinCapID: "jupiter-ag"},
	{GeckoID: IDS_ENS, BinancePair: "ENSUSDT", CoinCapID: "ethereum-name-service"},
	{GeckoID: IDS_W, BinancePair: "WUSDT", CoinCapID: "wormhole"},
	{GeckoID: IDS_MEW, BinancePair: "MEWUSDT", CoinCapID: "cat-in-a-dogs-world"},
	{GeckoID: IDS_WBTC, BinancePair: "WBTCUSDT", CoinCapID: "wrapped-bitcoin", AliasOf: IDS_BTC},
	{GeckoID: IDS_WETH, BinancePair: "WETHUSDT", CoinCapID: "weth", AliasOf: IDS_ETH},
	{GeckoID: IDS_WSOL, BinancePair: "SOLUSDT", CoinCapID: "solana", AliasOf: IDS_SOL},
	{GeckoID: IDS_SAND, BinancePair: "SANDUSDT", CoinCapID: "the-sandbox"},
}
