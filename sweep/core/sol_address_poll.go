package core

import (
	"context"
	"errors"
	"fmt"
	"node/global"
	"node/global/constant"
	"node/sweep/setup"
	sweepUtils "node/sweep/utils"
	"node/utils/redisq"
	"time"

	"github.com/gagliardetto/solana-go"
	"github.com/gagliardetto/solana-go/rpc"
	"golang.org/x/time/rate"
)

const (
	solSignaturePageSize   = 1000
	solMaxSignaturePages   = 10
	solMultipleAccountsMax = 100
)

type solWatchedAccount struct {
	Address solana.PublicKey
	Owner   string
}

// solAddressPoller discovers txs per watched wallet via getSignaturesForAddress and feeds
// them into the same pending-tx queue the block sweeper uses.
//
// SPL transfers into an existing token account do not list the owner wallet, so each
// wallet's associated token accounts for supported mints are polled too. A deposit that
// creates the ATA does include the wallet, so it is caught on the wallet itself.
type solAddressPoller struct {
	chainId      uint
	st           *setup.ChainState
	limiter      *rate.Limiter
	startedAt    time.Time
	initialLimit int
	mints        []solana.PublicKey
	clients      map[string]*rpc.Client
	ownerATAs    map[string][]solana.PublicKey
	knownATAs    map[solana.PublicKey]bool
}

func RunSolAddressPoll(ctx context.Context, chainId uint) {
	st, ok := setup.GetChainState(chainId)
	if !ok {
		global.NODE_LOG.Error(fmt.Sprintf("RunSolAddressPoll: unsupported chain %d", chainId))
		return
	}

	p := &solAddressPoller{
		chainId:      chainId,
		st:           st,
		limiter:      newAddressPollLimiter(),
		startedAt:    time.Now(),
		initialLimit: global.NODE_CONFIG.Blockchain.AddressPoll.EffectiveInitialLimit(),
		mints:        solWatchedMints(chainId),
		clients:      map[string]*rpc.Client{},
		ownerATAs:    map[string][]solana.PublicKey{},
		knownATAs:    map[solana.PublicKey]bool{},
	}

	setup.UpdatePublicKey(ctx, chainId)

	txRetryCount := make(map[string]int)
	runPendingTxWorker(ctx, func(ctx context.Context) {
		SweepSolBlockchainTransactionDetails(ctx, chainId, st.PublicKeys, &txRetryCount, st.PendingTransactionKey)
	})
	runAddressPollLoop(ctx, chainId, p.pollOnce)
}

func solWatchedMints(chainId uint) []solana.PublicKey {
	_, coins := sweepUtils.GetCoinsByChainId(chainId)
	mints := make([]solana.PublicKey, 0, len(coins))
	for _, coin := range coins {
		if coin.Contract == "" {
			continue
		}
		mint, err := solana.PublicKeyFromBase58(coin.Contract)
		if err != nil {
			global.NODE_LOG.Error(fmt.Sprintf("%s -> invalid mint %s: %s", constant.GetChainName(chainId), coin.Contract, err.Error()))
			continue
		}
		mints = append(mints, mint)
	}
	return mints
}

// call rate-limits one RPC request and reports the endpoint health to the shared RPC pool.
func (p *solAddressPoller) call(ctx context.Context, fn func(*rpc.Client) error) error {
	if err := p.limiter.Wait(ctx); err != nil {
		return err
	}
	url := constant.GetRPCUrlByChainId(p.chainId)
	if url == "" {
		return errors.New("no rpc configured")
	}
	client, ok := p.clients[url]
	if !ok {
		client = rpc.New(url)
		p.clients[url] = client
	}
	if err := fn(client); err != nil {
		constant.ReportRPCFailure(p.chainId, url)
		return err
	}
	constant.ReportRPCSuccess(p.chainId, url)
	return nil
}

func (p *solAddressPoller) pollOnce(ctx context.Context) {
	chainName := constant.GetChainName(p.chainId)

	var tip uint64
	err := p.call(ctx, func(c *rpc.Client) error {
		var callErr error
		tip, callErr = c.GetSlot(ctx, rpc.CommitmentFinalized)
		return callErr
	})
	if err != nil {
		global.NODE_LOG.Error(fmt.Sprintf("%s -> address poll get slot: %s", chainName, err.Error()))
	} else if tip > 0 {
		setup.SetupLatestBlockHeight(ctx, p.chainId, int64(tip))
		setup.UpdateConfirmations(ctx, p.chainId, int64(tip))
	}

	setup.UpdatePublicKey(ctx, p.chainId)
	owners := append([]string(nil), (*p.st.PublicKeys)...)
	if len(owners) == 0 {
		return
	}

	cursors, err := loadAddressPollCursors(ctx, p.chainId)
	if err != nil {
		global.NODE_LOG.Error(fmt.Sprintf("%s -> load address cursors: %s", chainName, err.Error()))
		return
	}

	accounts := p.collectAccounts(ctx, owners)

	var fresh []string
	seenOwner := map[string]bool{}
	for _, acct := range accounts {
		if _, ok := cursors[acct.Address.String()]; !ok && !seenOwner[acct.Owner] {
			seenOwner[acct.Owner] = true
			fresh = append(fresh, acct.Owner)
		}
	}
	starts := loadAddressWatchStarts(ctx, p.chainId, fresh, p.startedAt.Add(-addressWatchGrace))

	enqueued := 0
	for _, acct := range accounts {
		if ctx.Err() != nil {
			return
		}
		n, err := p.pollAccount(ctx, acct, cursors[acct.Address.String()], starts[acct.Owner])
		enqueued += n
		if err != nil {
			global.NODE_LOG.Error(fmt.Sprintf("%s -> address poll %s: %s", chainName, acct.Address.String(), err.Error()))
		}
	}
	if enqueued > 0 {
		global.NODE_LOG.Info(fmt.Sprintf("%s -> address poll queued %d txs from %d accounts", chainName, enqueued, len(accounts)))
	}
}

// collectAccounts returns every wallet plus those of its ATAs that exist on chain.
func (p *solAddressPoller) collectAccounts(ctx context.Context, owners []string) []solWatchedAccount {
	out := make([]solWatchedAccount, 0, len(owners)*(1+len(p.mints)))
	var unknown []solWatchedAccount

	for _, owner := range owners {
		ownerKey, err := solana.PublicKeyFromBase58(owner)
		if err != nil {
			global.NODE_LOG.Warn(fmt.Sprintf("%s -> skip invalid address %s", constant.GetChainName(p.chainId), owner))
			continue
		}
		out = append(out, solWatchedAccount{Address: ownerKey, Owner: owner})

		atas, ok := p.ownerATAs[owner]
		if !ok {
			for _, mint := range p.mints {
				ata, _, err := solana.FindAssociatedTokenAddress(ownerKey, mint)
				if err == nil {
					atas = append(atas, ata)
				}
			}
			p.ownerATAs[owner] = atas
		}
		for _, ata := range atas {
			acct := solWatchedAccount{Address: ata, Owner: owner}
			if p.knownATAs[ata] {
				out = append(out, acct)
			} else {
				unknown = append(unknown, acct)
			}
		}
	}

	for i := 0; i < len(unknown); i += solMultipleAccountsMax {
		batch := unknown[i:min(i+solMultipleAccountsMax, len(unknown))]
		keys := make([]solana.PublicKey, len(batch))
		for j, acct := range batch {
			keys[j] = acct.Address
		}

		var res *rpc.GetMultipleAccountsResult
		err := p.call(ctx, func(c *rpc.Client) error {
			var callErr error
			res, callErr = c.GetMultipleAccountsWithOpts(ctx, keys, &rpc.GetMultipleAccountsOpts{
				Encoding:   solana.EncodingBase64,
				Commitment: rpc.CommitmentFinalized,
			})
			return callErr
		})
		if err != nil {
			global.NODE_LOG.Error(fmt.Sprintf("%s -> check token accounts: %s", constant.GetChainName(p.chainId), err.Error()))
			continue
		}
		for j, info := range res.Value {
			if info != nil && j < len(batch) {
				p.knownATAs[batch[j].Address] = true
				out = append(out, batch[j])
			}
		}
	}
	return out
}

// pollAccount queues every successful tx newer than the cursor (oldest first) and moves the
// cursor to the newest signature seen.
func (p *solAddressPoller) pollAccount(ctx context.Context, acct solWatchedAccount, cursor string, start addressWatchStart) (int, error) {
	limit := p.initialLimit
	opts := &rpc.GetSignaturesForAddressOpts{Commitment: rpc.CommitmentFinalized}
	if cursor != "" {
		until, err := solana.SignatureFromBase58(cursor)
		if err != nil {
			cursor = ""
		} else {
			limit = solSignaturePageSize
			opts.Until = until
		}
	}
	opts.Limit = &limit

	var collected []*rpc.TransactionSignature
	for page := 0; page < solMaxSignaturePages; page++ {
		var sigs []*rpc.TransactionSignature
		err := p.call(ctx, func(c *rpc.Client) error {
			var callErr error
			sigs, callErr = c.GetSignaturesForAddressWithOpts(ctx, acct.Address, opts)
			return callErr
		})
		if err != nil {
			return 0, err
		}
		collected = append(collected, sigs...)
		if cursor == "" || len(sigs) < limit {
			break
		}
		if page == solMaxSignaturePages-1 {
			global.NODE_LOG.Warn(fmt.Sprintf("%s -> %s has more than %d new txs in one round, older ones skipped",
				constant.GetChainName(p.chainId), acct.Address.String(), len(collected)))
		}
		opts.Before = sigs[len(sigs)-1].Signature
	}
	if len(collected) == 0 {
		return 0, nil
	}

	enqueued := 0
	for i := len(collected) - 1; i >= 0; i-- {
		sig := collected[i]
		if sig.Err != nil {
			continue
		}
		if cursor == "" {
			var blockTime int64
			if sig.BlockTime != nil {
				blockTime = int64(*sig.BlockTime)
			}
			if !start.accepts(int64(sig.Slot), blockTime) {
				continue
			}
		}
		payload := sweepUtils.FormatPendingTx(int64(sig.Slot), sig.Signature.String())
		added, err := redisq.EnqueueUnique(ctx, p.st.PendingTransactionKey, payload)
		if err != nil {
			return enqueued, err
		}
		if added {
			enqueued++
		}
	}

	if err := setAddressPollCursor(ctx, p.chainId, acct.Address.String(), collected[0].Signature.String()); err != nil {
		return enqueued, err
	}
	return enqueued, nil
}
