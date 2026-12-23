package core

import (
	"context"
	"errors"
	"fmt"
	"node/global"
	"node/global/constant"
	"node/model"
	"node/utils"
	"time"

	"github.com/redis/go-redis/v9"
	"golang.org/x/time/rate"
)

// A wallet row's created_at can be slightly later than the first deposit (upstream registers
// the address after showing it to the payer), so the first poll looks back a little further.
const addressWatchGrace = 10 * time.Minute

const addressWatchQueryChunk = 500

// addressPollCursorKey is a Redis hash: field = watched account, value = newest tx already
// handed to the pending-tx queue for it.
func addressPollCursorKey(chainId uint) string {
	return fmt.Sprintf("ADDRESS_POLL_CURSOR_%d", chainId)
}

func loadAddressPollCursors(ctx context.Context, chainId uint) (map[string]string, error) {
	cursors, err := global.NODE_REDIS.HGetAll(ctx, addressPollCursorKey(chainId)).Result()
	if err != nil && !errors.Is(err, redis.Nil) {
		return nil, err
	}
	if cursors == nil {
		cursors = map[string]string{}
	}
	return cursors, nil
}

func setAddressPollCursor(ctx context.Context, chainId uint, account, value string) error {
	return global.NODE_REDIS.HSet(ctx, addressPollCursorKey(chainId), account, value).Err()
}

// addressWatchStart bounds which history counts as a deposit the first time an account is polled.
type addressWatchStart struct {
	Height int64
	Since  time.Time
}

// accepts reports whether a tx at height/blockTime (unix seconds, 0 = unknown) is inside the watch window.
func (w addressWatchStart) accepts(height, blockTime int64) bool {
	if w.Height > 0 {
		return height >= w.Height
	}
	if blockTime <= 0 {
		return true
	}
	return blockTime >= w.Since.Unix()
}

// loadAddressWatchStarts uses wallet.watch_from_height, else wallet.created_at; addresses
// without a wallet row (e.g. config-only keys) fall back to `fallback`.
func loadAddressWatchStarts(ctx context.Context, chainId uint, addrs []string, fallback time.Time) map[string]addressWatchStart {
	out := make(map[string]addressWatchStart, len(addrs))
	for _, a := range addrs {
		out[a] = addressWatchStart{Since: fallback}
	}
	if global.NODE_DB == nil {
		return out
	}
	for i := 0; i < len(addrs); i += addressWatchQueryChunk {
		end := min(i+addressWatchQueryChunk, len(addrs))
		var wallets []model.Wallet
		err := global.NODE_DB.WithContext(ctx).
			Select("address", "watch_from_height", "created_at").
			Where("chain_id = ? AND address IN ?", chainId, addrs[i:end]).
			Find(&wallets).Error
		if err != nil {
			global.NODE_LOG.Error(fmt.Sprintf("%s -> load wallet watch start: %s", constant.GetChainName(chainId), err.Error()))
			continue
		}
		for _, w := range wallets {
			out[w.Address] = addressWatchStart{Height: w.WatchFromHeight, Since: w.CreatedAt.Add(-addressWatchGrace)}
		}
	}
	return out
}

func newAddressPollLimiter() *rate.Limiter {
	rps := global.NODE_CONFIG.Blockchain.AddressPoll.EffectiveRPS()
	return rate.NewLimiter(rate.Limit(rps), 1)
}

// runAddressPollLoop runs cycle back-to-back with the configured interval between rounds.
func runAddressPollLoop(ctx context.Context, chainId uint, cycle func(context.Context)) {
	interval := global.NODE_CONFIG.Blockchain.AddressPoll.EffectiveInterval()
	go func() {
		for {
			started := time.Now()
			func() {
				defer utils.HandlePanic()
				cycle(ctx)
			}()
			global.NODE_LOG.Debug(fmt.Sprintf("%s -> address poll round took %s", constant.GetChainName(chainId), time.Since(started)))

			select {
			case <-ctx.Done():
				return
			case <-time.After(interval):
			}
		}
	}()
}

func runPendingTxWorker(ctx context.Context, work func(context.Context)) {
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			default:
				work(ctx)
			}
		}
	}()
}
