package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/url"
	"node/global"
	"node/global/constant"
	"node/model/node/request"
	"node/model/node/response"
	"node/utils/pricefetch"
	"strings"
	"time"
)

// GetCryptoPrice serves cached market prices (CoinGecko-compatible shape).
// - format=symbol → deshop CustomCoingeckoPrice
// - otherwise → CoinGecko id-keyed map; optional ids/currency/source filter (CPS compatible)
func (n *NService) GetCryptoPrice(ctx context.Context, req request.GetCryptoPrice) (any, error) {
	if global.NODE_REDIS == nil {
		return nil, errors.New("redis not available")
	}

	format := strings.ToLower(strings.TrimSpace(req.Format))
	if format == "" {
		format = "gecko"
	}
	currency := strings.ToLower(strings.TrimSpace(req.Currency))
	if currency == "" {
		currency = "usd"
	}
	preferred := pricefetch.NormalizeSource(req.Source)

	if format == "meta" {
		meta := readPriceMeta(ctx)
		if meta.UpdatedAt == 0 && meta.Source == "" {
			if _, fillErr := n.refreshUSDPriceCache(ctx, preferred); fillErr != nil {
				return nil, fmt.Errorf("crypto price meta unavailable: %w", fillErr)
			}
			meta = readPriceMeta(ctx)
		}
		return meta, nil
	}

	if format == "symbol" {
		data, err := global.NODE_REDIS.Get(ctx, constant.CRYPTO_PRICE_SYMBOL).Result()
		if err != nil {
			if _, fillErr := n.refreshUSDPriceCache(ctx, ""); fillErr != nil {
				return nil, fmt.Errorf("crypto price cache miss: %w", err)
			}
			data, err = global.NODE_REDIS.Get(ctx, constant.CRYPTO_PRICE_SYMBOL).Result()
			if err != nil {
				return nil, fmt.Errorf("crypto price cache miss: %w", err)
			}
		}
		var price response.CustomCoingeckoPrice
		if err := json.Unmarshal([]byte(data), &price); err != nil {
			return nil, err
		}
		return price, nil
	}

	// Non-USD: only CoinGecko supports multi-currency (Binance/CoinCap are USD-only).
	if currency != "usd" {
		return n.fetchLiveGeckoPrices(ctx, req.Ids, currency)
	}

	prices, meta, err := n.resolveUSDPrices(ctx, preferred)
	if err != nil {
		return nil, err
	}
	out := filterGeckoAny(priceMapToAny(prices), req.Ids, currency, meta.UpdatedAt)
	if meta.Source != "" {
		out["source"] = meta.Source
	}
	return out, nil
}

func (n *NService) resolveUSDPrices(ctx context.Context, preferred string) (map[string]response.CoingeckoPriceCore, response.CryptoPriceMeta, error) {
	// Preferred source: use per-source short cache, else live-fetch preferring that source.
	if preferred != "" {
		cacheKey := constant.CRYPTO_PRICE_RAW + ":" + preferred
		if cached, err := global.NODE_REDIS.Get(ctx, cacheKey).Result(); err == nil && cached != "" {
			var prices map[string]response.CoingeckoPriceCore
			if json.Unmarshal([]byte(cached), &prices) == nil && len(prices) > 0 {
				return prices, response.CryptoPriceMeta{
					UpdatedAt: time.Now().UnixMilli(),
					Source:    preferred,
				}, nil
			}
		}

		prices, source, err := pricefetch.FetchUSDPreferred(ctx, &client, global.NODE_CONFIG.Coingecko.ApiKey, preferred)
		if err != nil {
			return nil, response.CryptoPriceMeta{}, err
		}
		if b, mErr := json.Marshal(prices); mErr == nil {
			_ = global.NODE_REDIS.Set(ctx, cacheKey, string(b), 5*time.Minute).Err()
		}
		// Also refresh primary cache when preferred fetch succeeds.
		_ = n.writeUSDPriceCache(ctx, prices, source)
		return prices, response.CryptoPriceMeta{
			UpdatedAt: time.Now().UnixMilli(),
			Source:    source,
		}, nil
	}

	// Auto: serve primary redis cache; refill on miss.
	raw, err := global.NODE_REDIS.Get(ctx, constant.CRYPTO_PRICE_RAW).Result()
	if err != nil {
		prices, fillErr := n.refreshUSDPriceCache(ctx, "")
		if fillErr != nil {
			return nil, response.CryptoPriceMeta{}, fmt.Errorf("crypto price cache miss: %w", err)
		}
		return prices, readPriceMeta(ctx), nil
	}

	var prices map[string]response.CoingeckoPriceCore
	if err := json.Unmarshal([]byte(raw), &prices); err != nil {
		return nil, response.CryptoPriceMeta{}, err
	}
	return prices, readPriceMeta(ctx), nil
}

func readPriceMeta(ctx context.Context) response.CryptoPriceMeta {
	var meta response.CryptoPriceMeta
	data, err := global.NODE_REDIS.Get(ctx, constant.CRYPTO_PRICE_META).Result()
	if err != nil {
		return meta
	}
	_ = json.Unmarshal([]byte(data), &meta)
	return meta
}

func filterGeckoAny(all map[string]any, ids, currency string, updatedAt int64) map[string]any {
	idList := splitCSV(ids)
	out := make(map[string]any)
	selectID := func(id string, v any) {
		m, ok := v.(map[string]any)
		if !ok {
			out[id] = v
			return
		}
		picked := make(map[string]any)
		for k, val := range m {
			lk := strings.ToLower(k)
			if lk == "last_updated_at" || lk == currency || strings.HasPrefix(lk, currency+"_") {
				picked[lk] = val
			}
		}
		if len(picked) == 0 {
			out[id] = m
		} else {
			out[id] = picked
		}
	}

	if len(idList) == 0 {
		for id, v := range all {
			selectID(id, v)
		}
		if updatedAt > 0 {
			out["updated_at"] = updatedAt
		}
		return out
	}
	for _, id := range idList {
		if v, ok := all[id]; ok {
			selectID(id, v)
		}
	}
	if updatedAt > 0 {
		out["updated_at"] = updatedAt
	}
	return out
}

func splitCSV(s string) []string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func priceMapToAny(prices map[string]response.CoingeckoPriceCore) map[string]any {
	out := make(map[string]any, len(prices))
	for id, core := range prices {
		out[id] = map[string]any{
			"usd":             core.USD,
			"usd_market_cap":  core.USDMarketCap,
			"usd_24h_vol":     core.USD24hVol,
			"usd_24h_change":  core.USD24hChange,
			"last_updated_at": core.LastUpdatedAt,
		}
	}
	return out
}

func (n *NService) refreshUSDPriceCache(ctx context.Context, preferred string) (map[string]response.CoingeckoPriceCore, error) {
	prices, source, err := pricefetch.FetchUSDPreferred(ctx, &client, global.NODE_CONFIG.Coingecko.ApiKey, preferred)
	if err != nil {
		return nil, err
	}
	if err := n.writeUSDPriceCache(ctx, prices, source); err != nil {
		return nil, err
	}
	return prices, nil
}

func (n *NService) writeUSDPriceCache(ctx context.Context, prices map[string]response.CoingeckoPriceCore, source string) error {
	rawByte, err := json.Marshal(prices)
	if err != nil {
		return err
	}
	custom, err := pricefetch.ToSymbolPrice(prices)
	if err != nil {
		return err
	}
	symbolByte, err := json.Marshal(custom)
	if err != nil {
		return err
	}
	metaByte, err := json.Marshal(response.CryptoPriceMeta{
		UpdatedAt: time.Now().UnixMilli(),
		Source:    source,
	})
	if err != nil {
		return err
	}
	pipe := global.NODE_REDIS.Pipeline()
	pipe.Set(ctx, constant.CRYPTO_PRICE_RAW, string(rawByte), time.Hour)
	pipe.Set(ctx, constant.CRYPTO_PRICE_SYMBOL, string(symbolByte), time.Hour)
	pipe.Set(ctx, constant.CRYPTO_PRICE_META, string(metaByte), time.Hour)
	_, err = pipe.Exec(ctx)
	return err
}

// fetchLiveGeckoPrices pulls CoinGecko on demand for non-USD vs currencies.
// Backup sources only provide USD; non-USD still requires CoinGecko.
func (n *NService) fetchLiveGeckoPrices(ctx context.Context, ids, currency string) (map[string]any, error) {
	idList := splitCSV(ids)
	if len(idList) == 0 {
		idList = constant.COIN_IDS
	}

	cacheKey := fmt.Sprintf("%s:%s:%s", constant.CRYPTO_PRICE_RAW, currency, strings.Join(idList, ","))
	if cached, err := global.NODE_REDIS.Get(ctx, cacheKey).Result(); err == nil && cached != "" {
		var out map[string]any
		if json.Unmarshal([]byte(cached), &out) == nil {
			return out, nil
		}
	}

	keys := splitCSV(global.NODE_CONFIG.Coingecko.ApiKey)
	if len(keys) == 0 {
		return nil, errors.New("coingecko api-key is empty (required for non-USD)")
	}

	query := url.Values{}
	query.Set("ids", strings.Join(idList, ","))
	query.Set("vs_currencies", currency)
	query.Set("include_market_cap", "true")
	query.Set("include_24hr_vol", "true")
	query.Set("include_24hr_change", "true")
	query.Set("include_last_updated_at", "true")
	query.Set("x_cg_demo_api_key", keys[rand.IntN(len(keys))])

	client.URL = constant.CoingeckoGetPrice + "?" + query.Encode()
	client.Headers = nil
	var dest map[string]any
	if err := client.HTTPGet(ctx, &dest); err != nil {
		return nil, err
	}

	if b, err := json.Marshal(dest); err == nil {
		_ = global.NODE_REDIS.Set(ctx, cacheKey, string(b), 5*time.Minute).Err()
	}
	return dest, nil
}
