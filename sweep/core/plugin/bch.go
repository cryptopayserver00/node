package plugin

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"node/global"
	"node/global/constant"
	"node/model/node/request"
	"node/model/node/response/mempool"
	"node/model/node/response/tatum"
	sweepUtils "node/sweep/utils"
	"node/utils"
	NODE_Client "node/utils/http"
	"node/utils/notification"
	"node/utils/redisq"
	"strings"
	"time"
)

func GetBchBlockHeightByTatum(ctx context.Context, client NODE_Client.Client, chainId uint) int64 {
	client.URL = constant.TatumGetBitcoinCashInfo
	client.Headers = map[string]string{
		"x-api-key": constant.GetTatumRandomKeyByNetwork(chainId),
	}

	var info tatum.TatumGetBitcoinInfo
	if err := client.HTTPGet(ctx, &info); err != nil {
		global.NODE_LOG.Error(fmt.Sprintf("%s -> %s", constant.GetChainName(chainId), err.Error()))
		return 0
	}
	return int64(info.Blocks)
}

func HandleBchBlockTransactionsByTatum(
	ctx context.Context,
	client NODE_Client.Client,
	chainId uint,
	publicKey *[]string,
	sweepBlockHeight int64,
	constantPendingTransaction string,
) error {
	client.URL = constant.TatumGetBitcoinCashBlockByHashOrHeight + fmt.Sprint(sweepBlockHeight)
	client.Headers = map[string]string{
		"x-api-key": constant.GetTatumRandomKeyByNetwork(chainId),
	}

	var block tatum.TatumGetBitcoinBlock
	if err := client.HTTPGet(ctx, &block); err != nil {
		global.NODE_LOG.Error(fmt.Sprintf("%s -> %s", constant.GetChainName(chainId), err.Error()))
		time.Sleep(2 * time.Second)
		return err
	}

	if sweepBlockHeight != int64(block.Height) {
		global.NODE_LOG.Error(fmt.Sprintf("%s -> %s", constant.GetChainName(chainId), fmt.Sprintf("Not the same height of block: %d - %d", sweepBlockHeight, int64(block.Height))))
		time.Sleep(2 * time.Second)
		return errors.New("not the same height of block")
	}

	for _, transaction := range block.Txs {
		if len(transaction.Inputs) == 0 || len(transaction.Outputs) == 0 {
			continue
		}
		for i := 0; i < len(*publicKey); i++ {
			isMonitorTx := false
			for _, input := range transaction.Inputs {
				if bchAddrEqual((*publicKey)[i], input.Coin.Address) {
					isMonitorTx = true
					break
				}
			}
			if !isMonitorTx {
				for _, output := range transaction.Outputs {
					if bchAddrEqual((*publicKey)[i], output.Address) {
						isMonitorTx = true
						break
					}
				}
			}
			if isMonitorTx {
				if _, err := redisq.EnqueueUnique(ctx, constantPendingTransaction, transaction.Hash); err != nil {
					global.NODE_LOG.Error(fmt.Sprintf("%s -> %s", constant.GetChainName(chainId), err.Error()))
					time.Sleep(2 * time.Second)
					return err
				}
				break
			}
		}
	}
	return nil
}

func HandleBchTransactionDetailsByTatum(
	ctx context.Context,
	client NODE_Client.Client,
	chainId uint,
	publicKey *[]string,
	constantPendingTransaction string,
	txHash string,
) error {
	global.NODE_LOG.Info(fmt.Sprintf("%s -> handle tatum detail: %s", constant.GetChainName(chainId), txHash))

	client.URL = constant.TatumGetBitcoinCashTxByHash + txHash
	client.Headers = map[string]string{
		"x-api-key": constant.GetTatumRandomKeyByNetwork(chainId),
	}

	var tx tatum.TatumBitcoinTx
	if err := client.HTTPGet(ctx, &tx); err != nil {
		global.NODE_LOG.Error(fmt.Sprintf("%s -> %s", constant.GetChainName(chainId), err.Error()))
		time.Sleep(2 * time.Second)
		return err
	}

	var notifyRequest request.NotificationRequest
	notifyRequest.Hash = tx.Hash
	notifyRequest.Chain = chainId
	notifyRequest.BlockTimestamp = tx.Time * 1000
	notifyRequest.BlockNumber = int64(tx.BlockNumber)

	if len(tx.Inputs) == 0 || len(tx.Outputs) == 0 {
		return errors.New("not support")
	}

	_, contractName, _, decimals := sweepUtils.GetContractInfo(chainId, "")
	if decimals == 0 {
		return errors.New("not support")
	}

	isProcess := false
	for _, input := range tx.Inputs {
		if input.Coin.Address == "" {
			continue
		}
		notifyRequest.FromAddress = input.Coin.Address
		notifyRequest.Token = contractName
		for outIdx, output := range tx.Outputs {
			if bchAddrEqual(output.Address, notifyRequest.FromAddress) {
				continue
			}
			notifyRequest.Amount = utils.CalculateBalance(big.NewInt(int64(output.Value)), decimals)
			notifyRequest.SetTransferIndex(outIdx)
			for _, v := range *publicKey {
				notifyRequest.Address = v
				notifyRequest.ToAddress = output.Address
				if bchAddrEqual(notifyRequest.FromAddress, v) {
					notifyRequest.TransactType = "send"
					if err := notification.NotificationRequest(ctx, notifyRequest); err != nil {
						global.NODE_LOG.Error(fmt.Sprintf("%s -> %s", constant.GetChainName(chainId), err.Error()))
						return err
					}
					isProcess = true
				}
				if bchAddrEqual(output.Address, v) {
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

	if !isProcess {
		return fmt.Errorf("%w for tx: %s", sweepUtils.ErrNoMonitoredMatch, notifyRequest.Hash)
	}
	return nil
}

func HandleBchPendingBlockByTatum(
	ctx context.Context,
	client NODE_Client.Client,
	chainId uint,
	publicKey *[]string,
	constantPendingBlock, constantPendingTransaction string,
	blockHeight string,
	blockHeightInt int64,
) error {
	_ = constantPendingBlock
	_ = blockHeight
	return HandleBchBlockTransactionsByTatum(ctx, client, chainId, publicKey, blockHeightInt, constantPendingTransaction)
}

// bchAddrEqual compares CashAddr with/without bitcoincash:/bchtest: prefix.
func bchAddrEqual(a, b string) bool {
	return strings.EqualFold(bchStripPrefix(a), bchStripPrefix(b))
}

func bchStripPrefix(addr string) string {
	addr = strings.TrimSpace(addr)
	if i := strings.Index(addr, ":"); i >= 0 {
		return addr[i+1:]
	}
	return addr
}

func GetBchBlockHeightByMempool(ctx context.Context, client NODE_Client.Client, chainId uint) int64 {
	var err error
	client.URL = constant.MempoolGetBlockHeightByNetwork(chainId)
	var blockHeight int64
	err = client.HTTPGetUnique(ctx, &blockHeight)
	if err != nil {
		global.NODE_LOG.Error(fmt.Sprintf("%s -> %s", constant.GetChainName(chainId), err.Error()))
		return 0
	}

	return blockHeight
}

func HandleBchBlockTransactionsByMempool(
	ctx context.Context,
	client NODE_Client.Client,
	chainId uint,
	publicKey *[]string,
	sweepBlockHeight int64,
	constantPendingTransaction string,
) error {
	var err error

	var blockHash string
	client.URL = fmt.Sprintf(constant.MempoolGetBlockHashByNetwork(chainId), sweepBlockHeight)
	err = client.HTTPGetUnique(ctx, &blockHash)
	if err != nil {
		global.NODE_LOG.Error(fmt.Sprintf("%s -> %s", constant.GetChainName(chainId), err.Error()))
		time.Sleep(2 * time.Second)
		return err
	}

	var block mempool.MempoolBlock
	client.URL = fmt.Sprintf(constant.MempoolGetBlockByNetwork(chainId), blockHash)
	err = client.HTTPGet(ctx, &block)
	if err != nil {
		global.NODE_LOG.Error(fmt.Sprintf("%s -> %s", constant.GetChainName(chainId), err.Error()))
		time.Sleep(2 * time.Second)
		return err
	}

	var bitcoincashTxsResponses []mempool.MempoolTx

	for i := 0; i < block.TxCount; i += 25 {
		client.URL = fmt.Sprintf(constant.MempoolGetBlockTransactionByNetwork(chainId), blockHash, i)
		var bitcoincashTxsResponse []mempool.MempoolTx
		err = client.HTTPGet(ctx, &bitcoincashTxsResponse)
		if err != nil {
			global.NODE_LOG.Error(fmt.Sprintf("%s -> %s", constant.GetChainName(chainId), err.Error()))
			time.Sleep(2 * time.Second)
			return err
		}

		bitcoincashTxsResponses = append(bitcoincashTxsResponses, bitcoincashTxsResponse...)
	}

	if len(bitcoincashTxsResponses) == 0 {
		time.Sleep(2 * time.Second)
		return errors.New("not support")
	}

	if sweepBlockHeight == int64(block.Height) {
		if len(bitcoincashTxsResponses) > 0 {
			for _, transaction := range bitcoincashTxsResponses {

				if len(transaction.Vin) == 0 || len(transaction.Vout) == 0 {
					continue
				}

				for i := 0; i < len(*publicKey); i++ {
					isMonitorTx := false

					if len(transaction.Vin) > 0 {
						for _, input := range transaction.Vin {
							if bchAddrEqual((*publicKey)[i], input.Prevout.Scriptpubkey_address) {
								isMonitorTx = true
								break
							}
						}
					}

					if len(transaction.Vout) > 0 {
						for _, output := range transaction.Vout {
							if bchAddrEqual((*publicKey)[i], output.Scriptpubkey_address) {
								isMonitorTx = true
								break
							}
						}
					}

					if isMonitorTx {
						if _, err = redisq.EnqueueUnique(ctx, constantPendingTransaction, transaction.TxId); err != nil {
							global.NODE_LOG.Error(fmt.Sprintf("%s -> %s", constant.GetChainName(chainId), err.Error()))
							time.Sleep(2 * time.Second)
							return err
						}
						break
					}
				}
			}
		}

		return nil
	} else {
		global.NODE_LOG.Error(fmt.Sprintf("%s -> %s", constant.GetChainName(chainId), fmt.Sprintf("Not the same height of block: %d - %d", sweepBlockHeight, int64(block.Height))))
		time.Sleep(2 * time.Second)
		return errors.New("not the same height of block")
	}
}

func HandleBchTransactionDetailsByMempool(
	ctx context.Context,
	client NODE_Client.Client,
	chainId uint,
	publicKey *[]string,
	constantPendingTransaction string,
	txHash string,
) error {
	global.NODE_LOG.Info(fmt.Sprintf("%s -> handle mempool detail: %s", constant.GetChainName(chainId), txHash))

	var err error

	client.URL = fmt.Sprintf(constant.MempoolGetTransctionByNetwork(chainId), txHash)
	var bitcoincashTxResponse mempool.MempoolTx
	err = client.HTTPGet(ctx, &bitcoincashTxResponse)
	if err != nil {
		global.NODE_LOG.Error(fmt.Sprintf("%s -> %s", constant.GetChainName(chainId), err.Error()))
		time.Sleep(2 * time.Second)
		return err
	}

	var notifyRequest request.NotificationRequest

	notifyRequest.Hash = bitcoincashTxResponse.TxId
	notifyRequest.Chain = chainId
	notifyRequest.BlockTimestamp = bitcoincashTxResponse.Status.BlockTime * 1000
	notifyRequest.BlockNumber = int64(bitcoincashTxResponse.Status.Blockeight)

	if len(bitcoincashTxResponse.Vin) == 0 || len(bitcoincashTxResponse.Vout) == 0 {
		return errors.New("not support")
	}

	_, contractName, _, decimals := sweepUtils.GetContractInfo(chainId, "")
	if decimals == 0 {
		return errors.New("not support")
	}

	isProcess := false

	for _, input := range bitcoincashTxResponse.Vin {
		if input.Prevout.Scriptpubkey_address != "" {

			notifyRequest.FromAddress = input.Prevout.Scriptpubkey_address
			notifyRequest.Token = contractName

			for outIdx, output := range bitcoincashTxResponse.Vout {
				if bchAddrEqual(output.Scriptpubkey_address, notifyRequest.FromAddress) {
					continue
				}

				notifyRequest.Amount = utils.CalculateBalance(big.NewInt(int64(output.Value)), decimals)
				notifyRequest.SetTransferIndex(outIdx)
				for _, v := range *publicKey {
					notifyRequest.Address = v
					notifyRequest.ToAddress = output.Scriptpubkey_address

					if bchAddrEqual(notifyRequest.FromAddress, v) {
						notifyRequest.TransactType = "send"

						err = notification.NotificationRequest(ctx, notifyRequest)
						if err != nil {
							global.NODE_LOG.Error(fmt.Sprintf("%s -> %s", constant.GetChainName(chainId), err.Error()))
							return err
						}
						isProcess = true
					}

					if bchAddrEqual(output.Scriptpubkey_address, v) {
						notifyRequest.TransactType = "receive"

						err = notification.NotificationRequest(ctx, notifyRequest)
						if err != nil {
							global.NODE_LOG.Error(fmt.Sprintf("%s -> %s", constant.GetChainName(chainId), err.Error()))
							return err
						}
						isProcess = true
					}
				}
			}
		}
	}

	if !isProcess {
		return fmt.Errorf("%w for tx: %s", sweepUtils.ErrNoMonitoredMatch, notifyRequest.Hash)
	}

	return nil
}

func HandleBchPendingBlockByMempool(
	ctx context.Context,
	client NODE_Client.Client,
	chainId uint,
	publicKey *[]string,
	constantPendingBlock, constantPendingTransaction string,
	blockHeight string,
	blockHeightInt int64,
) error {
	var err error

	var blockHash string
	client.URL = fmt.Sprintf(constant.MempoolGetBlockHashByNetwork(chainId), blockHeightInt)
	err = client.HTTPGetUnique(ctx, &blockHash)
	if err != nil {
		global.NODE_LOG.Error(fmt.Sprintf("%s -> %s", constant.GetChainName(chainId), err.Error()))
		time.Sleep(2 * time.Second)
		return err
	}

	var block mempool.MempoolBlock
	client.URL = fmt.Sprintf(constant.MempoolGetBlockByNetwork(chainId), blockHash)
	err = client.HTTPGet(ctx, &block)
	if err != nil {
		global.NODE_LOG.Error(fmt.Sprintf("%s -> %s", constant.GetChainName(chainId), err.Error()))
		time.Sleep(2 * time.Second)
		return err
	}

	var bitcoincashTxsResponses []mempool.MempoolTx

	for i := 0; i < block.TxCount; i += 25 {
		client.URL = fmt.Sprintf(constant.MempoolGetBlockTransactionByNetwork(chainId), blockHash, i)
		var bitcoinTxsResponse []mempool.MempoolTx
		err = client.HTTPGet(ctx, &bitcoinTxsResponse)
		if err != nil {
			global.NODE_LOG.Error(fmt.Sprintf("%s -> %s", constant.GetChainName(chainId), err.Error()))
			time.Sleep(2 * time.Second)
			return err
		}

		bitcoincashTxsResponses = append(bitcoincashTxsResponses, bitcoinTxsResponse...)
	}

	if len(bitcoincashTxsResponses) == 0 {
		time.Sleep(2 * time.Second)
		return errors.New("not support")
	}

	if blockHeightInt == int64(block.Height) {
		if len(bitcoincashTxsResponses) > 0 {
			for _, transaction := range bitcoincashTxsResponses {

				if len(transaction.Vin) == 0 || len(transaction.Vout) == 0 {
					continue
				}

				for i := 0; i < len(*publicKey); i++ {
					isMonitorTx := false

					if len(transaction.Vin) > 0 {
						for _, input := range transaction.Vin {
							if bchAddrEqual((*publicKey)[i], input.Prevout.Scriptpubkey_address) {
								isMonitorTx = true
								break
							}
						}
					}

					if len(transaction.Vout) > 0 {
						for _, output := range transaction.Vout {
							if bchAddrEqual((*publicKey)[i], output.Scriptpubkey_address) {
								isMonitorTx = true
								break
							}
						}
					}

					if isMonitorTx {
						if _, err = redisq.EnqueueUnique(ctx, constantPendingTransaction, transaction.TxId); err != nil {
							global.NODE_LOG.Error(fmt.Sprintf("%s -> %s", constant.GetChainName(chainId), err.Error()))
							time.Sleep(2 * time.Second)
							return err
						}
						break
					}
				}
			}
		}

		return nil
	} else {
		global.NODE_LOG.Error(fmt.Sprintf("%s -> %s", constant.GetChainName(chainId), fmt.Sprintf("Not the same sweepBlockHeight and blockHeight: %d - %d", blockHeightInt, int64(block.Height))))
		time.Sleep(2 * time.Second)
		return errors.New("not the same height of block")
	}
}
