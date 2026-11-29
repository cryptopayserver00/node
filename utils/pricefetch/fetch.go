package pricefetch

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/url"
	"node/global/constant"
	"node/model/node/response"
	NODE_Client "node/utils/http"
	"strconv"
	"strings"
	"time"
)

const (
	SourceCoingecko = "coingecko"
	SourceBinance   = "binance"
	SourceCoinCap   = "coincap"
)

var defaultSourceOrder = []string{SourceCoingecko, SourceBinance, SourceCoinCap}

// NormalizeSource maps UI / API labels to internal source ids.
// Legacy "Kraken" maps to CoinGecko (was never wired).
func NormalizeSource(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "coingecko", "gecko", "coin gecko":
		return SourceCoingecko
	case "binance":
		return SourceBinance
	case "coincap", "coin cap", "coin-cap":
		return SourceCoinCap
	case "kraken":
		return SourceCoingecko
	default:
		return ""
	}
}

// FetchUSD tries sources in default order (CoinGecko → Binance → CoinCap).
func FetchUSD(ctx context.Context, httpClient *NODE_Client.Client, geckoAPIKey string) (map[string]response.CoingeckoPriceCore, string, error) {
	return FetchUSDPreferred(ctx, httpClient, geckoAPIKey, "")
}

// FetchUSDPreferred tries the preferred source first, then the remaining backups.
func FetchUSDPreferred(ctx context.Context, httpClient *NODE_Client.Client, geckoAPIKey, preferred string) (map[string]response.CoingeckoPriceCore, string, error) {
	order := sourceOrder(preferred)
	var errs []string
	for _, src := range order {
		prices, err := fetchOne(ctx, httpClient, geckoAPIKey, src)
		if err == nil && len(prices) > 0 {
			return prices, src, nil
		}
		if err != nil {
			errs = append(errs, src+": "+err.Error())
		}
	}
	if len(errs) == 0 {
		return nil, "", fmt.Errorf("no price data from any source")
	}
	return nil, "", fmt.Errorf("%s", strings.Join(errs, "; "))
}

func sourceOrder(preferred string) []string {
	pref := NormalizeSource(preferred)
	if pref == "" {
		out := make([]string, len(defaultSourceOrder))
		copy(out, defaultSourceOrder)
		return out
	}
	out := []string{pref}
	for _, s := range defaultSourceOrder {
		if s != pref {
			out = append(out, s)
		}
	}
	return out
}

func fetchOne(ctx context.Context, httpClient *NODE_Client.Client, geckoAPIKey, source string) (map[string]response.CoingeckoPriceCore, error) {
	switch NormalizeSource(source) {
	case SourceCoingecko:
		return fromCoinGecko(ctx, httpClient, geckoAPIKey)
	case SourceBinance:
		return fromBinance(ctx, httpClient)
	case SourceCoinCap:
		return fromCoinCap(ctx, httpClient)
	default:
		return nil, fmt.Errorf("unknown source %q", source)
	}
}

// ToSymbolPrice converts id-keyed prices into the deshop symbol-keyed shape.
func ToSymbolPrice(prices map[string]response.CoingeckoPriceCore) (response.CustomCoingeckoPrice, error) {
	raw, err := json.Marshal(prices)
	if err != nil {
		return response.CustomCoingeckoPrice{}, err
	}
	var typed response.CoingeckoPrice
	if err := json.Unmarshal(raw, &typed); err != nil {
		return response.CustomCoingeckoPrice{}, err
	}
	return response.CustomCoingeckoPrice{
		BTC: typed.BTC, ETH: typed.ETH, USDT: typed.USDT, BNB: typed.BNB, SOL: typed.SOL,
		USDC: typed.USDC, XRP: typed.XRP, TON: typed.TON, DOGE: typed.DOGE, ADA: typed.ADA,
		TRX: typed.TRX, AVAX: typed.AVAX, SHIB: typed.SHIB, DOT: typed.DOT, LINK: typed.LINK,
		BCH: typed.BCH, DAI: typed.DAI, LTC: typed.LTC, POL: typed.POL, UNI: typed.UNI,
		PEPE: typed.PEPE, FIL: typed.FIL, ARB: typed.ARB, OP: typed.OP, WIF: typed.WIF,
		NOT: typed.NOT, BONK: typed.BONK, AAVE: typed.AAVE, FLOKI: typed.FLOKI, JUP: typed.JUP,
		ENS: typed.ENS, W: typed.W, MEW: typed.MEW, WBTC: typed.WBTC, WETH: typed.WETH,
		WSOL: typed.WSOL, SAND: typed.SAND,
	}, nil
}

func fromCoinGecko(ctx context.Context, c *NODE_Client.Client, apiKeyCSV string) (map[string]response.CoingeckoPriceCore, error) {
	keys := filterNonEmpty(strings.Split(apiKeyCSV, ","))
	if len(keys) == 0 {
		return nil, fmt.Errorf("api-key is empty")
	}
	query := url.Values{}
	query.Set("ids", strings.Join(constant.COIN_IDS, ","))
	query.Set("vs_currencies", "USD")
	query.Set("include_market_cap", "true")
	query.Set("include_24hr_vol", "true")
	query.Set("include_24hr_change", "true")
	query.Set("include_last_updated_at", "true")
	query.Set("x_cg_demo_api_key", keys[rand.IntN(len(keys))])

	c.URL = constant.CoingeckoGetPrice + "?" + query.Encode()
	c.Headers = nil
	var raw map[string]response.CoingeckoPriceCore
	if err := c.HTTPGet(ctx, &raw); err != nil {
		return nil, err
	}
	if len(raw) == 0 {
		return nil, fmt.Errorf("empty response")
	}
	return raw, nil
}

func fromBinance(ctx context.Context, c *NODE_Client.Client) (map[string]response.CoingeckoPriceCore, error) {
	c.URL = constant.BinanceTickerPrice
	c.Headers = nil
	var tickers []struct {
		Symbol string `json:"symbol"`
		Price  string `json:"price"`
	}
	if err := c.HTTPGet(ctx, &tickers); err != nil {
		return nil, err
	}
	bySymbol := make(map[string]float64, len(tickers))
	for _, t := range tickers {
		p, err := strconv.ParseFloat(t.Price, 64)
		if err != nil || p <= 0 {
			continue
		}
		bySymbol[t.Symbol] = p
	}

	now := int(time.Now().Unix())
	out := make(map[string]response.CoingeckoPriceCore, len(constant.PRICE_COINS))
	for _, meta := range constant.PRICE_COINS {
		usd := 0.0
		if meta.StableUSD {
			usd = 1
		}
		if meta.BinancePair != "" {
			if p, ok := bySymbol[meta.BinancePair]; ok && p > 0 {
				usd = p
			}
		}
		if usd > 0 {
			out[meta.GeckoID] = response.CoingeckoPriceCore{USD: usd, LastUpdatedAt: now}
		}
	}
	applyAliases(out)
	if len(out) == 0 {
		return nil, fmt.Errorf("no matched tickers")
	}
	return out, nil
}

func fromCoinCap(ctx context.Context, c *NODE_Client.Client) (map[string]response.CoingeckoPriceCore, error) {
	ids := make([]string, 0, len(constant.PRICE_COINS))
	seen := make(map[string]struct{})
	for _, meta := range constant.PRICE_COINS {
		if meta.CoinCapID == "" {
			continue
		}
		if _, ok := seen[meta.CoinCapID]; ok {
			continue
		}
		seen[meta.CoinCapID] = struct{}{}
		ids = append(ids, meta.CoinCapID)
	}

	query := url.Values{}
	query.Set("ids", strings.Join(ids, ","))
	c.URL = constant.CoinCapAssetsAPI + "?" + query.Encode()
	c.Headers = nil
	var resp struct {
		Data []struct {
			ID       string `json:"id"`
			PriceUsd string `json:"priceUsd"`
		} `json:"data"`
	}
	if err := c.HTTPGet(ctx, &resp); err != nil {
		return nil, err
	}

	byCap := make(map[string]float64, len(resp.Data))
	for _, a := range resp.Data {
		p, err := strconv.ParseFloat(a.PriceUsd, 64)
		if err != nil || p <= 0 {
			continue
		}
		byCap[a.ID] = p
	}

	now := int(time.Now().Unix())
	out := make(map[string]response.CoingeckoPriceCore, len(constant.PRICE_COINS))
	for _, meta := range constant.PRICE_COINS {
		usd := 0.0
		if meta.StableUSD {
			usd = 1
		}
		if p, ok := byCap[meta.CoinCapID]; ok && p > 0 {
			usd = p
		}
		if usd > 0 {
			out[meta.GeckoID] = response.CoingeckoPriceCore{USD: usd, LastUpdatedAt: now}
		}
	}
	applyAliases(out)
	if len(out) == 0 {
		return nil, fmt.Errorf("no matched assets")
	}
	return out, nil
}

func applyAliases(out map[string]response.CoingeckoPriceCore) {
	now := int(time.Now().Unix())
	for _, meta := range constant.PRICE_COINS {
		if meta.AliasOf == "" {
			continue
		}
		if _, ok := out[meta.GeckoID]; ok {
			continue
		}
		if src, ok := out[meta.AliasOf]; ok && src.USD > 0 {
			out[meta.GeckoID] = response.CoingeckoPriceCore{USD: src.USD, LastUpdatedAt: now}
		}
	}
}

func filterNonEmpty(in []string) []string {
	out := make([]string, 0, len(in))
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}
