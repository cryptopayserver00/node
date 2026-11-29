package task

import (
	"context"
	"encoding/json"
	"fmt"
	"node/global"
	"node/global/constant"
	"node/model/node/response"
	"node/utils"
	"node/utils/pricefetch"
	"time"
)

const CoingeckoDuration = 300 // seconds

func RunCoingeckoTask(ctx context.Context) {
	RunCoingeckoCore(ctx)
	for {
		if !waitUntilNextInterval(ctx, CoingeckoDuration) {
			return
		}
		RunCoingeckoCore(ctx)
	}
}

func RunCoingeckoCore(ctx context.Context) {
	defer utils.HandlePanic()

	global.NODE_LOG.Info("---------- Run Price Task ----------")

	if global.NODE_REDIS == nil {
		global.NODE_LOG.Error("redis not initialized, skip price task")
		return
	}

	prices, source, err := pricefetch.FetchUSD(ctx, &client, global.NODE_CONFIG.Coingecko.ApiKey)
	if err != nil {
		global.NODE_LOG.Error("all price sources failed: " + err.Error())
		return
	}
	global.NODE_LOG.Info(fmt.Sprintf("price cache refreshed from %s (%d coins)", source, len(prices)))

	if err := persistPriceCache(ctx, prices, source); err != nil {
		global.NODE_LOG.Error(err.Error())
	}
}

func persistPriceCache(ctx context.Context, prices map[string]response.CoingeckoPriceCore, source string) error {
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

	ctxTimeout, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	pipe := global.NODE_REDIS.Pipeline()
	pipe.Set(ctxTimeout, constant.CRYPTO_PRICE_RAW, string(rawByte), time.Hour)
	pipe.Set(ctxTimeout, constant.CRYPTO_PRICE_SYMBOL, string(symbolByte), time.Hour)
	pipe.Set(ctxTimeout, constant.CRYPTO_PRICE_META, string(metaByte), time.Hour)
	_, err = pipe.Exec(ctxTimeout)
	return err
}
