package service

import (
	"context"
	"encoding/json"
	"fmt"
	"math/big"
	"node/global"
	"node/global/constant"
	"node/model/node/request"
	"node/model/node/response"
	sweepUtils "node/sweep/utils"
	"node/sweep/utils/tron"
	"sort"
	"strings"

	"node/utils"
	"sync"

	"github.com/bradfitz/gomemcache/memcache"
	"github.com/gin-gonic/gin"
)

var (
	// tx-chainId-coin(trx,trx20)-address
	constantTronTransactionHistory = "txs-%d-%s-%s"
	trx                            = "trx"
	trc20                          = "trc20"
)

func (n *NService) GetTronTransactions(c *gin.Context, req request.GetTronTransactions) ([]response.ClientTransaction, error) {
	var (
		values []response.ClientTransaction
		mu     sync.Mutex
		wg     sync.WaitGroup
	)

	wg.Add(1)
	go func() {
		defer wg.Done()
		var trxReq request.GetTrxTransactions
		trxReq.ChainId = req.ChainId
		trxReq.Address = req.Address
		trxTxs, err := n.GetTrxTransactions(c, trxReq)
		if err != nil {
			global.NODE_LOG.Error(err.Error())
			return
		}
		mu.Lock()
		values = append(values, trxTxs...)
		mu.Unlock()
	}()

	isSupport, coins := sweepUtils.GetCoinsByChainId(req.ChainId)
	if isSupport && len(coins) > 0 {
		for _, item := range coins {
			if item.IsMainCoin || item.Decimals == 0 || item.Contract == "" {
				continue
			}
			contract := item.Contract
			wg.Add(1)
			go func() {
				defer wg.Done()
				var erc20 request.GetTrc20Transactions
				erc20.ChainId = req.ChainId
				erc20.Address = req.Address
				erc20.ContractAddress = contract
				trcTxs, err := n.GetTrc20Transactions(c, erc20)
				if err != nil {
					global.NODE_LOG.Error(err.Error())
					return
				}
				mu.Lock()
				values = append(values, trcTxs...)
				mu.Unlock()
			}()
		}
	}

	wg.Wait()

	sort.Slice(values, func(i, j int) bool {
		if values[i].BlockTimestamp == 0 && values[j].BlockTimestamp != 0 {
			return true
		} else if values[i].BlockTimestamp != 0 && values[j].BlockTimestamp == 0 {
			return false
		} else {
			return values[i].BlockTimestamp > values[j].BlockTimestamp
		}
	})

	return values, nil
}

func (n *NService) GetTrxTransactions(c *gin.Context, req request.GetTrxTransactions) ([]response.ClientTransaction, error) {
	ctx := c.Request.Context()

	if err := n.UpdateTronTransactionsByTrongrid(ctx, req); err != nil {
		global.NODE_LOG.Error(err.Error())
	}

	item, err := global.NODE_MEMCACHE.Get(fmt.Sprintf(constantTronTransactionHistory, req.ChainId, req.Address, trx))
	if err != nil {
		global.NODE_LOG.Error(err.Error())
		return nil, nil
	}

	var allTrxs []response.ClientTransaction

	err = json.Unmarshal([]byte(item.Value), &allTrxs)
	if err != nil {
		global.NODE_LOG.Error(err.Error())
		return nil, err
	}

	return allTrxs, nil
}

func (n *NService) UpdateTronTransactionsByTrongrid(ctx context.Context, req request.GetTrxTransactions) (err error) {
	limit := 120
	base := constant.GetHttpUrlByNetwork(req.ChainId)
	apiKey := constant.GetRandomHTTPKeyByNetwork(req.ChainId)
	fromURL := fmt.Sprintf("%s/v1/accounts/%s/transactions?only_from=true&limit=%d&order_by=block_timestamp,desc&search_internal=false", base, req.Address, limit)
	toURL := fmt.Sprintf("%s/v1/accounts/%s/transactions?only_to=true&limit=%d&order_by=block_timestamp,desc&search_internal=false", base, req.Address, limit)

	var fromTrxs, toTrxs response.TronTxResponse
	var fromErr, toErr error
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		httpClient := client
		httpClient.URL = fromURL
		httpClient.Headers = map[string]string{"TRON-PRO-API-KEY": apiKey}
		fromErr = httpClient.HTTPGet(ctx, &fromTrxs)
	}()
	go func() {
		defer wg.Done()
		httpClient := client
		httpClient.URL = toURL
		httpClient.Headers = map[string]string{"TRON-PRO-API-KEY": apiKey}
		toErr = httpClient.HTTPGet(ctx, &toTrxs)
	}()
	wg.Wait()

	if fromErr != nil {
		global.NODE_LOG.Error(fromErr.Error())
		return fromErr
	}
	if toErr != nil {
		global.NODE_LOG.Error(toErr.Error())
		return toErr
	}

	transfers := append(fromTrxs.Data, toTrxs.Data...)
	if len(transfers) == 0 {
		return
	}

	var saveTxs []response.ClientTransaction
	for _, v := range transfers {
		model, decodeErr := n.DecodeTronTransaction(req.ChainId, req.Address, v)
		if decodeErr != nil {
			global.NODE_LOG.Error(decodeErr.Error())
			continue
		}
		saveTxs = append(saveTxs, model)
	}

	byteTxs, marshalErr := json.Marshal(saveTxs)
	if marshalErr != nil {
		global.NODE_LOG.Error(marshalErr.Error())
		return marshalErr
	}

	if err = global.NODE_MEMCACHE.Set(&memcache.Item{
		Key:        fmt.Sprintf(constantTronTransactionHistory, req.ChainId, req.Address, trx),
		Value:      byteTxs,
		Expiration: transactionHistoryCacheTTL,
	}); err != nil {
		global.NODE_LOG.Error(err.Error())
		return
	}

	return nil
}

func (n *NService) DecodeTronTransaction(chainId uint, address string, tx response.TronGetTxResponse) (model response.ClientTransaction, err error) {
	model.ChainId = chainId
	model.Address = address
	model.Hash = tx.TxID
	model.Amount = utils.CalculateBalance(big.NewInt(int64(tx.RawData.Contract[0].Parameter.Value.Amount)), 6)
	model.Asset = "TRX"
	model.ContractAddress = ""

	sendAddress, err := tron.FromHexAddress(tx.RawData.Contract[0].Parameter.Value.OwnerAddress)
	if err != nil {
		global.NODE_LOG.Error(err.Error())
		return model, err
	}

	if strings.EqualFold(sendAddress, address) {
		model.Type = "Send"
	}

	receiveAddress, err := tron.FromHexAddress(tx.RawData.Contract[0].Parameter.Value.ToAddress)
	if err != nil {
		global.NODE_LOG.Error(err.Error())
		return model, err
	}

	if strings.EqualFold(receiveAddress, address) {
		model.Type = "Received"
	}

	model.Category = "trx"
	model.Status = tx.Ret[0].ContractRet
	model.BlockTimestamp = tx.BlockTimestamp

	return
}

func (n *NService) GetTrc20Transactions(c *gin.Context, req request.GetTrc20Transactions) ([]response.ClientTransaction, error) {
	ctx := c.Request.Context()

	if err := n.UpdateTrc20TransactionsByTrongrid(ctx, req); err != nil {
		global.NODE_LOG.Error(err.Error())
	}

	item, err := global.NODE_MEMCACHE.Get(fmt.Sprintf(constantTronTransactionHistory, req.ChainId, req.Address, trc20))
	if err != nil {
		global.NODE_LOG.Error(err.Error())
		return nil, nil
	}

	var allTrxs []response.ClientTransaction

	err = json.Unmarshal([]byte(item.Value), &allTrxs)
	if err != nil {
		global.NODE_LOG.Error(err.Error())
		return nil, err
	}

	if req.ContractAddress != "" {
		var newTxs []response.ClientTransaction
		for _, innerItem := range allTrxs {
			if strings.EqualFold(innerItem.ContractAddress, req.ContractAddress) {
				newTxs = append(newTxs, innerItem)
			}
		}

		return newTxs, nil
	}

	return allTrxs, nil
}

func (n *NService) UpdateTrc20TransactionsByTrongrid(ctx context.Context, req request.GetTrc20Transactions) (err error) {
	limit := 120
	base := constant.GetHttpUrlByNetwork(req.ChainId)
	apiKey := constant.GetRandomHTTPKeyByNetwork(req.ChainId)
	fromURL := fmt.Sprintf("%s/v1/accounts/%s/transactions/trc20?only_from=true&limit=%d&contract_address=%s&search_internal=false", base, req.Address, limit, req.ContractAddress)
	toURL := fmt.Sprintf("%s/v1/accounts/%s/transactions/trc20?only_to=true&limit=%d&contract_address=%s&search_internal=false", base, req.Address, limit, req.ContractAddress)

	var fromTrxs, toTrxs response.TronTrc20Response
	var fromErr, toErr error
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		httpClient := client
		httpClient.URL = fromURL
		httpClient.Headers = map[string]string{"TRON-PRO-API-KEY": apiKey}
		fromErr = httpClient.HTTPGet(ctx, &fromTrxs)
	}()
	go func() {
		defer wg.Done()
		httpClient := client
		httpClient.URL = toURL
		httpClient.Headers = map[string]string{"TRON-PRO-API-KEY": apiKey}
		toErr = httpClient.HTTPGet(ctx, &toTrxs)
	}()
	wg.Wait()

	if fromErr != nil {
		global.NODE_LOG.Error(fromErr.Error())
		return fromErr
	}
	if toErr != nil {
		global.NODE_LOG.Error(toErr.Error())
		return toErr
	}

	transfers := append(fromTrxs.Data, toTrxs.Data...)
	if len(transfers) == 0 {
		return
	}

	var saveTxs []response.ClientTransaction
	for _, v := range transfers {
		model, decodeErr := n.DecodeTrc20Transaction(req.ChainId, req.Address, v)
		if decodeErr != nil {
			global.NODE_LOG.Error(decodeErr.Error())
			continue
		}
		saveTxs = append(saveTxs, model)
	}

	byteTxs, marshalErr := json.Marshal(saveTxs)
	if marshalErr != nil {
		return marshalErr
	}

	if err = global.NODE_MEMCACHE.Set(&memcache.Item{
		Key:        fmt.Sprintf(constantTronTransactionHistory, req.ChainId, req.Address, trc20),
		Value:      byteTxs,
		Expiration: transactionHistoryCacheTTL,
	}); err != nil {
		global.NODE_LOG.Error(err.Error())
		return
	}

	return nil
}

func (n *NService) DecodeTrc20Transaction(chainId uint, address string, tx response.TronGetTrc20Response) (model response.ClientTransaction, err error) {
	model.ChainId = chainId
	model.Address = address
	model.Hash = tx.TransactionId

	value, err := utils.HexStringToBigInt(tx.Value)
	if err != nil {
		global.NODE_LOG.Error(err.Error())
		return model, err
	}

	model.Amount = utils.CalculateBalance(value, tx.TokenInfo.Decimals)
	model.Asset = tx.TokenInfo.Symbol
	model.ContractAddress = tx.TokenInfo.Address

	if strings.EqualFold(tx.From, address) {
		model.Type = "Send"
	}

	if strings.EqualFold(tx.To, address) {
		model.Type = "Received"
	}

	model.Category = "trc20"
	model.Status = "SUCCESS"
	model.BlockTimestamp = tx.BlockTimestamp

	return
}
