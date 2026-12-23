package core

import (
	"context"
	"fmt"
	"node/global"
	"node/global/constant"
	"node/sweep/core/plugin"
	"node/sweep/setup"
	"node/utils/electrum"
	"node/utils/redisq"
	"strconv"
	"time"

	"golang.org/x/time/rate"
)

const bchBlockInterval = 10 * time.Minute

// bchAddressPoller discovers mined txs per watched address from Fulcrum (Electrum protocol)
// address history and feeds them into the BCH pending-tx queue. Tx details are resolved via
// Electrum as well, so address mode does not depend on blockchain-plugin.bitcoincash.
type bchAddressPoller struct {
	chainId   uint
	st        *setup.ChainState
	limiter   *rate.Limiter
	startedAt time.Time
}

func RunBchAddressPoll(ctx context.Context, chainId uint) {
	st, ok := setup.GetChainState(chainId)
	if !ok {
		global.NODE_LOG.Error(fmt.Sprintf("RunBchAddressPoll: unsupported chain %d", chainId))
		return
	}

	p := &bchAddressPoller{
		chainId:   chainId,
		st:        st,
		limiter:   newAddressPollLimiter(),
		startedAt: time.Now(),
	}

	setup.UpdatePublicKey(ctx, chainId)

	txRetryCount := make(map[string]int)
	runPendingTxWorker(ctx, func(ctx context.Context) {
		processBchPendingTx(ctx, chainId, &txRetryCount, st.PendingTransactionKey, func(txHash string) error {
			return plugin.HandleBchTransactionDetailsByElectrum(ctx, chainId, st.PublicKeys, txHash)
		})
	})
	runAddressPollLoop(ctx, chainId, p.pollOnce)
}

func (p *bchAddressPoller) pollOnce(ctx context.Context) {
	chainName := constant.GetChainName(p.chainId)

	if err := p.limiter.Wait(ctx); err != nil {
		return
	}
	tip := plugin.GetBchBlockHeightByElectrum(ctx, p.chainId)
	if tip > 0 {
		setup.SetupLatestBlockHeight(ctx, p.chainId, tip)
		setup.UpdateConfirmations(ctx, p.chainId, tip)
	}

	setup.UpdatePublicKey(ctx, p.chainId)
	addrs := append([]string(nil), (*p.st.PublicKeys)...)
	if len(addrs) == 0 {
		return
	}

	cursors, err := loadAddressPollCursors(ctx, p.chainId)
	if err != nil {
		global.NODE_LOG.Error(fmt.Sprintf("%s -> load address cursors: %s", chainName, err.Error()))
		return
	}
	var fresh []string
	for _, a := range addrs {
		if _, ok := cursors[a]; !ok {
			fresh = append(fresh, a)
		}
	}
	starts := loadAddressWatchStarts(ctx, p.chainId, fresh, p.startedAt.Add(-addressWatchGrace))

	sess, err := plugin.DialBchElectrum(ctx, p.chainId)
	if err != nil {
		global.NODE_LOG.Error(fmt.Sprintf("%s -> electrum dial: %s", chainName, err.Error()))
		return
	}
	defer sess.Close()

	enqueued := 0
	for _, addr := range addrs {
		if ctx.Err() != nil {
			return
		}
		n, err := p.pollAddress(ctx, sess, addr, cursors[addr], starts[addr], tip)
		enqueued += n
		if err != nil {
			// The session is likely broken; the next round redials (possibly another server).
			global.NODE_LOG.Error(fmt.Sprintf("%s -> address poll %s: %s", chainName, addr, err.Error()))
			break
		}
	}
	if enqueued > 0 {
		global.NODE_LOG.Info(fmt.Sprintf("%s -> address poll queued %d txs from %d addresses", chainName, enqueued, len(addrs)))
	}
}

// pollAddress uses the highest processed block height as cursor. Fulcrum history carries no
// block time, so a first poll without watch_from_height estimates the start height from time.
func (p *bchAddressPoller) pollAddress(ctx context.Context, sess *electrum.Session, addr, cursor string, start addressWatchStart, tip int64) (int, error) {
	if err := p.limiter.Wait(ctx); err != nil {
		return 0, err
	}
	history, err := plugin.GetBchAddressConfirmedHistoryByElectrum(ctx, sess, p.chainId, addr)
	if err != nil {
		return 0, err
	}

	var fromHeight int64
	if h, err := strconv.ParseInt(cursor, 10, 64); err == nil && h > 0 {
		fromHeight = h + 1
	} else if start.Height > 0 {
		fromHeight = start.Height
	} else if tip > 0 {
		fromHeight = tip - int64(time.Since(start.Since)/bchBlockInterval) - 1
	} else {
		return 0, nil
	}

	enqueued := 0
	maxHeight := int64(0)
	for _, item := range history {
		maxHeight = max(maxHeight, item.Height)
		if item.Height < fromHeight {
			continue
		}
		added, err := redisq.EnqueueUnique(ctx, p.st.PendingTransactionKey, item.TxHash)
		if err != nil {
			return enqueued, err
		}
		if added {
			enqueued++
		}
	}

	if maxHeight > 0 {
		if err := setAddressPollCursor(ctx, p.chainId, addr, strconv.FormatInt(maxHeight, 10)); err != nil {
			return enqueued, err
		}
	}
	return enqueued, nil
}
