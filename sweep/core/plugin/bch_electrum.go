package plugin

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/big"
	"node/global"
	"node/global/constant"
	"node/model/node/request"
	sweepUtils "node/sweep/utils"
	"node/utils"
	"node/utils/electrum"
	"node/utils/notification"
	"node/utils/redisq"
	"strings"
	"time"
)

type bchElectrumHeaderTip struct {
	Height int64  `json:"height"`
	Hex    string `json:"hex"`
}

type bchElectrumHistoryItem struct {
	Height int64  `json:"height"`
	TxHash string `json:"tx_hash"`
}

type bchElectrumVerboseTx struct {
	TxID          string `json:"txid"`
	Hash          string `json:"hash"`
	BlockTime     int64  `json:"blocktime"`
	Time          int64  `json:"time"`
	Confirmations int64  `json:"confirmations"`
	Vin           []struct {
		TxID string `json:"txid"`
		Vout int    `json:"vout"`
	} `json:"vin"`
	Vout []struct {
		Value        float64 `json:"value"`
		N            int     `json:"n"`
		ScriptPubKey struct {
			Addresses []string `json:"addresses"`
		} `json:"scriptPubKey"`
	} `json:"vout"`
}

func bchElectrumEndpoints(chainId uint) []electrum.Endpoint {
	if chainId == constant.BCH_MAINNET {
		return electrum.BchMainnetEndpoints()
	}
	return electrum.BchChipnetEndpoints()
}

func normalizeBchSweepAddr(addr string) string {
	s := strings.TrimSpace(strings.ToLower(addr))
	if i := strings.IndexByte(s, ':'); i >= 0 && i+1 < len(s) {
		s = s[i+1:]
	}
	return s
}

func bchSweepAddrEqual(a, b string) bool {
	na := normalizeBchSweepAddr(a)
	return na != "" && na == normalizeBchSweepAddr(b)
}

func ensureBchCashAddr(chainId uint, address string) string {
	s := strings.TrimSpace(address)
	if s == "" || strings.Contains(s, ":") {
		return s
	}
	if chainId == constant.BCH_MAINNET {
		return "bitcoincash:" + s
	}
	return "bchtest:" + s
}

func bchCoinsToSats(coins float64) int64 {
	if coins <= 0 {
		return 0
	}
	return int64(math.Round(coins * 1e8))
}

// GetBchBlockHeightByElectrum reads the tip height from Fulcrum.
func GetBchBlockHeightByElectrum(ctx context.Context, chainId uint) int64 {
	if chainId != constant.BCH_TESTNET && chainId != constant.BCH_MAINNET {
		return 0
	}
	var tip bchElectrumHeaderTip
	if _, err := electrum.CallFirst(ctx, bchElectrumEndpoints(chainId), "blockchain.headers.subscribe", []any{}, &tip); err != nil {
		global.NODE_LOG.Error(fmt.Sprintf("%s -> electrum tip: %v", constant.GetChainName(chainId), err))
		return 0
	}
	return tip.Height
}

// HandleBchBlockTransactionsByElectrum scans monitored addresses' history for txs mined at height.
// Chipnet has no public Esplora; Fulcrum address history is the practical indexer.
func HandleBchBlockTransactionsByElectrum(
	ctx context.Context,
	chainId uint,
	publicKey *[]string,
	sweepBlockHeight int64,
	constantPendingTransaction string,
) error {
	if chainId != constant.BCH_TESTNET {
		return errors.New("electrum bch sweep only supports chipnet/testnet")
	}
	if publicKey == nil || len(*publicKey) == 0 {
		return nil
	}

	sess, err := electrum.DialFirst(ctx, bchElectrumEndpoints(chainId))
	if err != nil {
		global.NODE_LOG.Error(fmt.Sprintf("%s -> electrum dial: %v", constant.GetChainName(chainId), err))
		time.Sleep(2 * time.Second)
		return err
	}
	defer sess.Close()

	seen := make(map[string]struct{})
	for _, key := range *publicKey {
		cashAddr := ensureBchCashAddr(chainId, key)
		var history []bchElectrumHistoryItem
		if err := sess.Call(ctx, "blockchain.address.get_history", []any{cashAddr}, &history); err != nil {
			global.NODE_LOG.Error(fmt.Sprintf("%s -> electrum history %s: %v", constant.GetChainName(chainId), cashAddr, err))
			time.Sleep(2 * time.Second)
			return err
		}
		for _, item := range history {
			if item.Height != sweepBlockHeight || item.TxHash == "" {
				continue
			}
			txid := strings.ToLower(item.TxHash)
			if _, ok := seen[txid]; ok {
				continue
			}
			seen[txid] = struct{}{}
			if _, err := redisq.EnqueueUnique(ctx, constantPendingTransaction, item.TxHash); err != nil {
				global.NODE_LOG.Error(fmt.Sprintf("%s -> %s", constant.GetChainName(chainId), err.Error()))
				time.Sleep(2 * time.Second)
				return err
			}
		}
	}
	return nil
}

// BchElectrumConfirmedTx is a mined tx from an address's Fulcrum history.
type BchElectrumConfirmedTx struct {
	Height int64
	TxHash string
}

func DialBchElectrum(ctx context.Context, chainId uint) (*electrum.Session, error) {
	return electrum.DialFirst(ctx, bchElectrumEndpoints(chainId))
}

// GetBchAddressConfirmedHistoryByElectrum returns mined txs (height > 0) for an address.
func GetBchAddressConfirmedHistoryByElectrum(ctx context.Context, sess *electrum.Session, chainId uint, address string) ([]BchElectrumConfirmedTx, error) {
	var history []bchElectrumHistoryItem
	if err := sess.Call(ctx, "blockchain.address.get_history", []any{ensureBchCashAddr(chainId, address)}, &history); err != nil {
		return nil, err
	}
	out := make([]BchElectrumConfirmedTx, 0, len(history))
	for _, item := range history {
		if item.Height <= 0 || item.TxHash == "" {
			continue
		}
		out = append(out, BchElectrumConfirmedTx{Height: item.Height, TxHash: item.TxHash})
	}
	return out, nil
}

func HandleBchPendingBlockByElectrum(
	ctx context.Context,
	chainId uint,
	publicKey *[]string,
	constantPendingTransaction string,
	blockHeightInt int64,
) error {
	return HandleBchBlockTransactionsByElectrum(ctx, chainId, publicKey, blockHeightInt, constantPendingTransaction)
}

func HandleBchTransactionDetailsByElectrum(
	ctx context.Context,
	chainId uint,
	publicKey *[]string,
	txHash string,
) error {
	global.NODE_LOG.Info(fmt.Sprintf("%s -> handle electrum detail: %s", constant.GetChainName(chainId), txHash))

	sess, err := electrum.DialFirst(ctx, bchElectrumEndpoints(chainId))
	if err != nil {
		return err
	}
	defer sess.Close()

	var tx bchElectrumVerboseTx
	if err := sess.Call(ctx, "blockchain.transaction.get", []any{txHash, true}, &tx); err != nil {
		time.Sleep(2 * time.Second)
		return err
	}
	txid := tx.TxID
	if txid == "" {
		txid = tx.Hash
	}
	if txid == "" || len(tx.Vout) == 0 {
		return errors.New("not support")
	}

	_, contractName, _, decimals := sweepUtils.GetContractInfo(chainId, "")
	if decimals == 0 {
		return errors.New("not support")
	}

	prevCache := make(map[string]*bchElectrumVerboseTx)
	getPrev := func(prevTxid string) (*bchElectrumVerboseTx, error) {
		if prevTxid == "" {
			return nil, fmt.Errorf("empty prev txid")
		}
		if cached, ok := prevCache[prevTxid]; ok {
			return cached, nil
		}
		var prev bchElectrumVerboseTx
		if err := sess.Call(ctx, "blockchain.transaction.get", []any{prevTxid, true}, &prev); err != nil {
			return nil, err
		}
		prevCache[prevTxid] = &prev
		return &prev, nil
	}

	var notifyRequest request.NotificationRequest
	notifyRequest.Hash = txid
	notifyRequest.Chain = chainId
	ts := tx.BlockTime
	if ts == 0 {
		ts = tx.Time
	}
	notifyRequest.BlockTimestamp = int(ts * 1000)
	if tip := GetBchBlockHeightByElectrum(ctx, chainId); tip > 0 && tx.Confirmations > 0 {
		notifyRequest.BlockNumber = tip - tx.Confirmations + 1
	}

	isProcess := false
	for _, vin := range tx.Vin {
		if vin.TxID == "" {
			continue
		}
		prev, err := getPrev(vin.TxID)
		if err != nil || prev == nil || vin.Vout < 0 || vin.Vout >= len(prev.Vout) {
			continue
		}
		prevOut := prev.Vout[vin.Vout]
		from := ""
		if len(prevOut.ScriptPubKey.Addresses) > 0 {
			from = prevOut.ScriptPubKey.Addresses[0]
		}
		if from == "" {
			continue
		}
		notifyRequest.FromAddress = from
		notifyRequest.Token = contractName

		for outIdx, output := range tx.Vout {
			to := ""
			if len(output.ScriptPubKey.Addresses) > 0 {
				to = output.ScriptPubKey.Addresses[0]
			}
			if to == "" || bchSweepAddrEqual(to, from) {
				continue
			}
			notifyRequest.Amount = utils.CalculateBalance(big.NewInt(bchCoinsToSats(output.Value)), decimals)
			notifyRequest.SetTransferIndex(outIdx)
			notifyRequest.ToAddress = to

			for _, v := range *publicKey {
				notifyRequest.Address = v
				if bchSweepAddrEqual(from, v) {
					notifyRequest.TransactType = "send"
					if err := notification.NotificationRequest(ctx, notifyRequest); err != nil {
						global.NODE_LOG.Error(fmt.Sprintf("%s -> %s", constant.GetChainName(chainId), err.Error()))
						return err
					}
					isProcess = true
				}
				if bchSweepAddrEqual(to, v) {
					notifyRequest.TransactType = "receive"
					if err := notification.NotificationRequest(ctx, notifyRequest); err != nil {
						global.NODE_LOG.Error(fmt.Sprintf("%s -> %s", constant.GetChainName(chainId), err.Error()))
						return err
					}
					isProcess = true
				}
			}
		}
	}

	// Receive-only (e.g. faucet) where vin doesn't belong to a watched key: still notify receives.
	if !isProcess {
		for outIdx, output := range tx.Vout {
			to := ""
			if len(output.ScriptPubKey.Addresses) > 0 {
				to = output.ScriptPubKey.Addresses[0]
			}
			if to == "" {
				continue
			}
			for _, v := range *publicKey {
				if !bchSweepAddrEqual(to, v) {
					continue
				}
				notifyRequest.FromAddress = ""
				notifyRequest.ToAddress = to
				notifyRequest.Address = v
				notifyRequest.Token = contractName
				notifyRequest.TransactType = "receive"
				notifyRequest.Amount = utils.CalculateBalance(big.NewInt(bchCoinsToSats(output.Value)), decimals)
				notifyRequest.SetTransferIndex(outIdx)
				if err := notification.NotificationRequest(ctx, notifyRequest); err != nil {
					global.NODE_LOG.Error(fmt.Sprintf("%s -> %s", constant.GetChainName(chainId), err.Error()))
					return err
				}
				isProcess = true
			}
		}
	}

	if !isProcess {
		return fmt.Errorf("%w for tx: %s", sweepUtils.ErrNoMonitoredMatch, txid)
	}
	return nil
}
