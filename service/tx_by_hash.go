package service

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math/big"
	"node/global"
	"node/global/constant"
	"node/model"
	"node/model/node/request"
	"node/model/node/response"
	"node/model/node/response/mempool"
	sweepUtils "node/sweep/utils"
	"node/sweep/utils/erc20"
	"node/sweep/utils/tron"
	"node/utils"
	"strconv"
	"strings"
	"time"

	"github.com/gagliardetto/solana-go"
	lookup "github.com/gagliardetto/solana-go/programs/address-lookup-table"
	"github.com/gagliardetto/solana-go/rpc"
)

func (n *NService) ownTxsAsTransfers(ctx context.Context, chainId uint, hash string) ([]response.TransferByHash, error) {
	var rows []model.OwnTransaction
	// Only reuse confirmed indexed rows — detected/reorged must not settle payments.
	err := global.NODE_DB.WithContext(ctx).
		Where("chain_id = ? AND hash = ? AND status = ? AND tx_status = ?",
			chainId, hash, 1, model.TxStatusConfirmed).
		Find(&rows).Error
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, nil
	}
	out := make([]response.TransferByHash, 0, len(rows))
	seen := make(map[string]struct{}, len(rows))
	for _, row := range rows {
		key := strings.ToLower(row.FromAddress) + "|" + strings.ToLower(row.ToAddress) + "|" + row.Token + "|" + row.Amount
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, response.TransferByHash{
			Hash:           row.Hash,
			FromAddress:    row.FromAddress,
			ToAddress:      row.ToAddress,
			Token:          row.Token,
			ChainId:        row.ChainId,
			Amount:         row.Amount,
			BlockTimestamp: row.BlockTimestamp,
		})
	}
	return out, nil
}

// GetTransactionByHash returns transfer legs for chain_id + hash, shaped like
// deshop BlockchainResponse for TransactionPasteTxId matching.
func (n *NService) GetTransactionByHash(ctx context.Context, req request.TransactionByChainAndHash) ([]response.TransferByHash, error) {
	// Prefer already-indexed own txs (sweep / notification path) when present.
	if cached, err := n.ownTxsAsTransfers(ctx, req.ChainId, req.Hash); err == nil && len(cached) > 0 {
		return cached, nil
	}

	var txs []response.TransferByHash
	var err error

	switch req.ChainId {
	case constant.ETH_MAINNET, constant.BSC_MAINNET, constant.ARBITRUM_ONE, constant.ARBITRUM_NOVA,
		constant.OP_MAINNET, constant.POL_MAINNET, constant.AVAX_MAINNET, constant.BASE_MAINNET:
		txs, err = n.decodeEvmTxByHash(ctx, req.ChainId, req.Hash)
	case constant.BTC_MAINNET, constant.LTC_MAINNET, constant.BCH_MAINNET:
		txs, err = n.decodeUtxoTxByHashMempool(ctx, req.ChainId, req.Hash)
	case constant.TRON_MAINNET:
		var tx response.TransferByHash
		if tx, err = n.decodeTronTxByHash(ctx, req.ChainId, req.Hash); err == nil {
			txs = append(txs, tx)
		}
	case constant.SOL_MAINNET:
		txs, err = n.decodeSolanaTxByHash(ctx, req.ChainId, req.Hash)
	case constant.TON_MAINNET, constant.TON_TESTNET:
		txs, err = n.decodeTonTxByHash(ctx, req.ChainId, req.Hash)
	case constant.XRP_MAINNET:
		var tx response.TransferByHash
		if tx, err = n.decodeXrpTxByHash(ctx, req.ChainId, req.Hash); err == nil {
			txs = append(txs, tx)
		}
	default:
		return txs, errors.New("not support")
	}

	if err != nil {
		global.NODE_LOG.Error(err.Error())
		return txs, err
	}
	if len(txs) == 0 {
		return nil, errors.New("transaction not found on chain")
	}
	return txs, nil
}

func (n *NService) decodeEvmTxByHash(ctx context.Context, chainId uint, txid string) ([]response.TransferByHash, error) {
	var txs []response.TransferByHash

	rpcURL := constant.GetRPCUrlByChainId(chainId)
	if rpcURL == "" {
		return txs, errors.New("not support")
	}

	var rpcDetail response.RPCTransactionDetail
	jsonRpcRequest := request.JsonRpcRequest{
		Id:      1,
		Jsonrpc: "2.0",
		Method:  "eth_getTransactionByHash",
		Params:  []any{txid},
	}
	client.URL = rpcURL
	client.Headers = nil
	if err := client.HTTPPost(ctx, jsonRpcRequest, &rpcDetail); err != nil {
		return txs, err
	}
	if rpcDetail.Result.Hash == "" || rpcDetail.Result.BlockNumber == "" {
		return txs, errors.New("transaction not found on chain")
	}

	// Receipt is required: reverted txs must never settle payments.
	var rpcReceipt response.RPCReceiptTransactionDetail
	jsonRpcRequest.Method = "eth_getTransactionReceipt"
	jsonRpcRequest.Params = []any{txid}
	if err := client.HTTPPost(ctx, jsonRpcRequest, &rpcReceipt); err != nil {
		return txs, err
	}
	if rpcReceipt.Result.Status == "" {
		return txs, errors.New("transaction not found on chain")
	}
	if rpcReceipt.Result.Status == "0x0" {
		return txs, errors.New("transaction failed on-chain")
	}

	var rpcBlockInfo response.RPCBlockInfo
	jsonRpcRequest.Method = "eth_getBlockByNumber"
	jsonRpcRequest.Params = []any{rpcDetail.Result.BlockNumber, false}
	if err := client.HTTPPost(ctx, jsonRpcRequest, &rpcBlockInfo); err != nil {
		return txs, err
	}
	if rpcBlockInfo.Result.Timestamp == "" {
		return txs, errors.New("not support")
	}

	blockTimeStamp, err := utils.HexStringToUint64(rpcBlockInfo.Result.Timestamp)
	if err != nil {
		return txs, err
	}
	blockTsMs := int(blockTimeStamp) * 1000
	txHash := rpcDetail.Result.Hash

	// Native transfer.
	if rpcDetail.Result.Input == "0x" || rpcDetail.Result.Input == "" {
		isSupportContract, contractName, _, decimals := sweepUtils.GetContractInfo(chainId, constant.ETH_NATIVE_PLACEHOLDER_ADDRESS)
		if !isSupportContract {
			return txs, errors.New("can not find the contract")
		}
		if decimals == 0 {
			return txs, errors.New("decimals can not be 0")
		}
		value, err := utils.HexStringToBigInt(rpcDetail.Result.Value)
		if err != nil {
			return txs, err
		}
		if value.Sign() <= 0 {
			return txs, errors.New("transaction not found on chain")
		}
		txs = append(txs, response.TransferByHash{
			Hash:           txHash,
			FromAddress:    rpcDetail.Result.From,
			ToAddress:      rpcDetail.Result.To,
			Token:          contractName,
			ChainId:        chainId,
			Amount:         utils.CalculateBalance(value, decimals),
			BlockTimestamp: blockTsMs,
		})
		return txs, nil
	}

	// ERC20: prefer Transfer logs from the successful receipt (covers transfer / transferFrom / some routers).
	seen := make(map[string]struct{})
	for _, log := range rpcReceipt.Result.Logs {
		fromAddr, toAddr, contractName, decimals, amount, logErr := erc20.DecodeERC20TransactionReceiptLog(chainId, log)
		if logErr != nil || amount == nil || amount.Sign() <= 0 || decimals == 0 || contractName == "" {
			continue
		}
		key := strings.ToLower(fromAddr) + "|" + strings.ToLower(toAddr) + "|" + contractName + "|" + amount.String()
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		txs = append(txs, response.TransferByHash{
			Hash:           txHash,
			FromAddress:    fromAddr,
			ToAddress:      toAddr,
			Token:          contractName,
			ChainId:        chainId,
			Amount:         utils.CalculateBalance(amount, decimals),
			BlockTimestamp: blockTsMs,
		})
	}
	if len(txs) > 0 {
		return txs, nil
	}

	// Fallback: decode classic ERC20 calldata when logs are empty / unsupported.
	isSupportContract, contractName, _, decimals := sweepUtils.GetContractInfo(chainId, rpcDetail.Result.To)
	if !isSupportContract {
		return txs, errors.New("can not find the contract: " + rpcDetail.Result.To)
	}
	if decimals == 0 {
		return txs, errors.New("decimals can not be 0")
	}
	methodName, decodeFromAddress, decodeToAddress, transactionValue, err := erc20.DecodeERC20TransactionInputData(chainId, rpcDetail.Result.Hash, rpcDetail.Result.Input)
	if err != nil {
		return txs, err
	}
	fromAddr := rpcDetail.Result.From
	if methodName == erc20.TransferFrom {
		fromAddr = decodeFromAddress
	}
	txs = append(txs, response.TransferByHash{
		Hash:           txHash,
		FromAddress:    fromAddr,
		ToAddress:      decodeToAddress,
		Token:          contractName,
		ChainId:        chainId,
		Amount:         utils.CalculateBalance(transactionValue, decimals),
		BlockTimestamp: blockTsMs,
	})
	return txs, nil
}

func (n *NService) decodeUtxoTxByHashMempool(ctx context.Context, chainId uint, txid string) ([]response.TransferByHash, error) {
	var txs []response.TransferByHash

	mempoolTxURL := constant.MempoolGetTransctionByNetwork(chainId)
	if mempoolTxURL == "" {
		return txs, errors.New("not support")
	}

	var utxoTx mempool.MempoolTx
	client.URL = fmt.Sprintf(mempoolTxURL, txid)
	client.Headers = nil
	if err := client.HTTPGet(ctx, &utxoTx); err != nil {
		return txs, err
	}
	if len(utxoTx.Vin) == 0 || len(utxoTx.Vout) == 0 {
		return txs, errors.New("not support")
	}
	if !utxoTx.Status.Confirmed || utxoTx.Status.BlockTime <= 0 {
		return txs, errors.New("transaction not found on chain")
	}

	_, contractName, _, decimals := sweepUtils.GetContractInfo(chainId, "")
	if decimals == 0 {
		return txs, errors.New("not support")
	}

	fromAddress := ""
	for _, input := range utxoTx.Vin {
		if input.Prevout.Scriptpubkey_address != "" {
			fromAddress = input.Prevout.Scriptpubkey_address
			break
		}
	}

	// One leg per destination output (no vin×vout cartesian product).
	for _, output := range utxoTx.Vout {
		if output.Scriptpubkey_address == "" {
			continue
		}
		if fromAddress != "" && strings.EqualFold(output.Scriptpubkey_address, fromAddress) {
			continue // change back to sender
		}
		txs = append(txs, response.TransferByHash{
			Hash:           utxoTx.TxId,
			FromAddress:    fromAddress,
			ToAddress:      output.Scriptpubkey_address,
			Token:          contractName,
			ChainId:        chainId,
			Amount:         utils.CalculateBalance(big.NewInt(int64(output.Value)), decimals),
			BlockTimestamp: utxoTx.Status.BlockTime * 1000,
		})
	}
	return txs, nil
}

func (n *NService) decodeTronTxByHash(ctx context.Context, chainId uint, txid string) (response.TransferByHash, error) {
	var tx response.TransferByHash

	tronKey := constant.GetRandomHTTPKeyByNetwork(chainId)
	if tronKey == "" {
		return tx, errors.New("not support")
	}
	tronTxURL := constant.TronGetTxByIdByNetwork(chainId)
	if tronTxURL == "" {
		return tx, errors.New("not support")
	}

	var txResponse response.TronGetTxResponse
	client.URL = tronTxURL
	client.Headers = map[string]string{"TRON-PRO-API-KEY": tronKey}
	if err := client.HTTPPost(ctx, request.TronGetBlockTxByIdRequest{Value: txid}, &txResponse); err != nil {
		return tx, err
	}
	if len(txResponse.Ret) == 0 || txResponse.Ret[0].ContractRet != "SUCCESS" {
		return tx, errors.New("not support")
	}
	if len(txResponse.RawData.Contract) == 0 {
		return tx, errors.New("not support")
	}

	tx.Hash = txResponse.TxID
	tx.ChainId = chainId
	tx.BlockTimestamp = txResponse.RawData.Timestamp

	contractType := txResponse.RawData.Contract[0].Type
	switch contractType {
	case tron.TransferContract:
		isSupportContract, contractName, _, decimals := sweepUtils.GetContractInfo(chainId, constant.TRX_NATIVE_PLACEHOLDER_ADDRESS)
		if !isSupportContract {
			return tx, errors.New("can not find the contract")
		}
		if decimals == 0 {
			return tx, errors.New("decimals can not be 0")
		}
		var err error
		tx.FromAddress, err = tron.FromHexAddress(txResponse.RawData.Contract[0].Parameter.Value.OwnerAddress)
		if err != nil {
			return tx, err
		}
		tx.ToAddress, err = tron.FromHexAddress(txResponse.RawData.Contract[0].Parameter.Value.ToAddress)
		if err != nil {
			return tx, err
		}
		tx.Amount = utils.CalculateBalance(big.NewInt(int64(txResponse.RawData.Contract[0].Parameter.Value.Amount)), decimals)
		tx.Token = contractName
	case tron.TriggerSmartContract:
		contractData := txResponse.RawData.Contract[0].Parameter.Value.Data
		methodID, _, _ := tron.TronDecodeMethod(contractData)
		method := tron.KnownMethods[methodID]
		if method == "" {
			return tx, fmt.Errorf("can not find the method: %s", methodID)
		}
		switch method {
		case tron.Transfer:
			var err error
			tx.FromAddress, err = tron.FromHexAddress(txResponse.RawData.Contract[0].Parameter.Value.OwnerAddress)
			if err != nil {
				return tx, err
			}
			const minTransferDataLen = 136
			if len(contractData) < minTransferDataLen {
				return tx, fmt.Errorf("insufficient contract data length: %d", len(contractData))
			}
			tx.ToAddress, err = tron.FromHexAddress("41" + contractData[32:72])
			if err != nil {
				return tx, err
			}
			value, good := new(big.Int).SetString(contractData[len(contractData)-64:], 16)
			if !good {
				return tx, fmt.Errorf("can not decode the value: %s", contractData[len(contractData)-64:])
			}
			contractAddress, err := tron.FromHexAddress(txResponse.RawData.Contract[0].Parameter.Value.ContractAddress)
			if err != nil {
				return tx, err
			}
			_, contractName, _, decimals := sweepUtils.GetContractInfo(chainId, contractAddress)
			tx.Token = contractName
			tx.Amount = utils.CalculateBalance(value, decimals)
		case tron.TransferFrom:
			const minTransferDataLen = 200
			if len(contractData) < minTransferDataLen {
				return tx, fmt.Errorf("insufficient contract data length: %d", len(contractData))
			}
			var err error
			tx.FromAddress, err = tron.FromHexAddress("41" + contractData[32:72])
			if err != nil {
				return tx, err
			}
			tx.ToAddress, err = tron.FromHexAddress("41" + contractData[96:136])
			if err != nil {
				return tx, err
			}
			value, good := new(big.Int).SetString(contractData[len(contractData)-64:], 16)
			if !good {
				return tx, fmt.Errorf("can not decode the value: %s", contractData[len(contractData)-64:])
			}
			contractAddress, err := tron.FromHexAddress(txResponse.RawData.Contract[0].Parameter.Value.ContractAddress)
			if err != nil {
				return tx, err
			}
			_, contractName, _, decimals := sweepUtils.GetContractInfo(chainId, contractAddress)
			tx.Token = contractName
			tx.Amount = utils.CalculateBalance(value, decimals)
		default:
			return tx, fmt.Errorf("known but unhandled method: %s", method)
		}
	default:
		return tx, errors.New("not support")
	}
	return tx, nil
}

func (n *NService) decodeSolanaTxByHash(ctx context.Context, chainId uint, txid string) ([]response.TransferByHash, error) {
	var txs []response.TransferByHash
	var tx response.TransferByHash

	endpoint := constant.GetRPCUrlByChainId(chainId)
	if endpoint == "" {
		return txs, errors.New("not support")
	}
	rpcClient := rpc.New(endpoint)

	txSig, err := solana.SignatureFromBase58(txid)
	if err != nil {
		return txs, err
	}

	transactionResult, err := rpcClient.GetTransaction(ctx, txSig, &rpc.GetTransactionOpts{
		MaxSupportedTransactionVersion: &rpc.MaxSupportedTransactionVersion1,
		Encoding:                       solana.EncodingBase64,
	})
	if err != nil {
		return txs, err
	}
	if transactionResult == nil {
		return txs, errors.New("not support")
	}
	if transactionResult.Meta != nil && transactionResult.Meta.Err != nil {
		return txs, errors.New("transaction failed on-chain")
	}

	transaction, err := transactionResult.Transaction.GetTransaction()
	if err != nil {
		return txs, err
	}
	if len(transaction.Signatures) == 0 {
		return txs, errors.New("transaction signatures length can not be 0")
	}
	if err := processSolanaAddressLookups(ctx, rpcClient, transaction); err != nil {
		return txs, fmt.Errorf("%s -> address lookup resolve failed: %s", constant.GetChainName(chainId), err.Error())
	}

	tx.Hash = transaction.Signatures[0].String()
	tx.ChainId = chainId
	if transactionResult.BlockTime != nil {
		tx.BlockTimestamp = int(transactionResult.BlockTime.Time().Unix()) * 1000
	}

	for _, inst := range transaction.Message.Instructions {
		if int(inst.ProgramIDIndex) >= len(transaction.Message.AccountKeys) {
			continue
		}
		programID := transaction.Message.AccountKeys[inst.ProgramIDIndex]
		switch programID {
		case solana.SystemProgramID:
			if len(inst.Data) < 12 || binary.LittleEndian.Uint32(inst.Data[0:4]) != 2 {
				continue
			}
			if len(inst.Accounts) < 2 {
				continue
			}
			amount := binary.LittleEndian.Uint64(inst.Data[4:12])
			from := transaction.Message.AccountKeys[inst.Accounts[0]]
			to := transaction.Message.AccountKeys[inst.Accounts[1]]
			tx.Token = "SOL"
			tx.FromAddress = from.String()
			tx.ToAddress = to.String()
			tx.Amount = utils.CalculateBalance(big.NewInt(int64(amount)), 9)
			txs = append(txs, tx)
		case solana.TokenProgramID:
			if len(inst.Data) < 1 {
				continue
			}
			switch inst.Data[0] {
			case 3:
				if len(inst.Data) < 9 || len(inst.Accounts) < 2 {
					continue
				}
				amount := binary.LittleEndian.Uint64(inst.Data[1:9])
				fromOwner, fromMint, fromOk := lookupSolanaTokenAccountOwnerMint(transactionResult.Meta, inst.Accounts[0])
				toOwner, toMint, toOk := lookupSolanaTokenAccountOwnerMint(transactionResult.Meta, inst.Accounts[1])
				if !fromOk || !toOk || !fromMint.Equals(toMint) {
					continue
				}
				isSupportContract, contractName, _, decimals := sweepUtils.GetContractInfo(chainId, fromMint.String())
				if !isSupportContract {
					continue
				}
				tx.FromAddress = fromOwner.String()
				tx.ToAddress = toOwner.String()
				tx.Token = contractName
				tx.Amount = utils.CalculateBalance(big.NewInt(int64(amount)), decimals)
				txs = append(txs, tx)
			case 12:
				if len(inst.Data) < 9 || len(inst.Accounts) < 3 {
					continue
				}
				amount := binary.LittleEndian.Uint64(inst.Data[1:9])
				fromOwner, fromMint, fromOk := lookupSolanaTokenAccountOwnerMint(transactionResult.Meta, inst.Accounts[0])
				toOwner, _, toOk := lookupSolanaTokenAccountOwnerMint(transactionResult.Meta, inst.Accounts[2])
				if !fromOk || !toOk {
					continue
				}
				isSupportContract, contractName, _, decimals := sweepUtils.GetContractInfo(chainId, fromMint.String())
				if !isSupportContract {
					continue
				}
				tx.FromAddress = fromOwner.String()
				tx.ToAddress = toOwner.String()
				tx.Token = contractName
				tx.Amount = utils.CalculateBalance(big.NewInt(int64(amount)), decimals)
				txs = append(txs, tx)
			}
		}
	}
	return txs, nil
}

func processSolanaAddressLookups(ctx context.Context, rpcClient *rpc.Client, tx *solana.Transaction) error {
	if !tx.Message.IsVersioned() {
		return nil
	}
	tableKeys := tx.Message.GetAddressTableLookups().GetTableIDs()
	if len(tableKeys) == 0 || tx.Message.GetAddressTableLookups().NumLookups() == 0 {
		return nil
	}
	resolutions := make(map[solana.PublicKey]solana.PublicKeySlice)
	for _, key := range tableKeys {
		info, err := rpcClient.GetAccountInfo(ctx, key)
		if err != nil {
			return fmt.Errorf("get address lookup table account info: %w", err)
		}
		tableContent, err := lookup.DecodeAddressLookupTableState(info.GetBinary())
		if err != nil {
			return fmt.Errorf("decode address lookup table: %w", err)
		}
		resolutions[key] = tableContent.Addresses
	}
	if err := tx.Message.SetAddressTables(resolutions); err != nil {
		return fmt.Errorf("set address tables: %w", err)
	}
	if err := tx.Message.ResolveLookups(); err != nil {
		return fmt.Errorf("resolve lookups: %w", err)
	}
	return nil
}

func lookupSolanaTokenAccountOwnerMint(meta *rpc.TransactionMeta, accountIndex uint16) (owner, mint solana.PublicKey, ok bool) {
	if meta == nil {
		return
	}
	for _, tb := range meta.PostTokenBalances {
		if tb.AccountIndex == accountIndex {
			if tb.Owner == nil {
				return
			}
			return *tb.Owner, tb.Mint, true
		}
	}
	for _, tb := range meta.PreTokenBalances {
		if tb.AccountIndex == accountIndex {
			if tb.Owner == nil {
				return
			}
			return *tb.Owner, tb.Mint, true
		}
	}
	return
}

func (n *NService) decodeXrpTxByHash(ctx context.Context, chainId uint, txid string) (response.TransferByHash, error) {
	var tx response.TransferByHash

	rpcURL := constant.GetRPCUrlByChainId(chainId)
	if rpcURL == "" {
		return tx, errors.New("not support")
	}

	var rpcTransactionDetail response.XrpscanTransactionResponse
	jsonRpcRequest := request.XrpJsonRpcRequest{
		Method: "tx",
		Params: []map[string]any{{
			"transaction": txid,
			"binary":      false,
			"api_version": 2,
		}},
	}
	client.URL = rpcURL
	client.Headers = nil
	if err := client.HTTPPost(ctx, jsonRpcRequest, &rpcTransactionDetail); err != nil {
		return tx, err
	}
	if rpcTransactionDetail.Result.Meta.TransactionResult != "tesSUCCESS" {
		return tx, errors.New("not support")
	}

	tx.Hash = rpcTransactionDetail.Result.Hash
	tx.ChainId = chainId
	timestamp, err := time.Parse(time.RFC3339, rpcTransactionDetail.Result.CloseTimeIso)
	if err != nil {
		return tx, err
	}
	tx.BlockTimestamp = int(timestamp.Unix()) * 1000
	tx.FromAddress = rpcTransactionDetail.Result.TxJson.Account
	tx.ToAddress = rpcTransactionDetail.Result.TxJson.Destination

	deliveredResult := rpcTransactionDetail.Result.Meta.DeliveredAmount
	if xrpResult, ok := deliveredResult.(string); ok {
		isSupportContract, contractName, _, decimals := sweepUtils.GetContractInfo(chainId, "")
		if !isSupportContract {
			return tx, fmt.Errorf("%s -> unsupported xrp, hash: %s, dropping", constant.GetChainName(chainId), tx.Hash)
		}
		tx.Token = contractName
		amount, err := strconv.ParseInt(xrpResult, 10, 64)
		if err != nil {
			return tx, err
		}
		tx.Amount = utils.CalculateBalance(big.NewInt(amount), decimals)
	} else if tokenResult, ok := deliveredResult.(map[string]any); ok {
		issuer, issuerOk := tokenResult["issuer"].(string)
		value, valueOk := tokenResult["value"].(string)
		if !issuerOk || !valueOk {
			return tx, fmt.Errorf("%s -> malformed token delivered_amount, hash: %s, dropping", constant.GetChainName(chainId), tx.Hash)
		}
		isSupportContract, contractName, _, _ := sweepUtils.GetContractInfo(chainId, issuer)
		if !isSupportContract {
			return tx, fmt.Errorf("%s -> unsupported token issuer: %s, hash: %s, dropping", constant.GetChainName(chainId), issuer, tx.Hash)
		}
		tx.Token = contractName
		tx.Amount = value
	} else {
		return tx, errors.New("not support")
	}
	return tx, nil
}
