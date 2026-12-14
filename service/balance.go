package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"node/global"
	"node/global/constant"
	"node/model/node/request"
	"node/model/node/response"
	sweepUtils "node/sweep/utils"
	"node/utils"
	"node/utils/electrum"
	"node/utils/wallet"
	"strconv"
	"strings"

	"github.com/gagliardetto/solana-go"
	solanarpc "github.com/gagliardetto/solana-go/rpc"
	"github.com/gin-gonic/gin"
)

// GetBalance is the unified address balance API for all supported chains.
// Query: chain_id, address, coin (symbol, e.g. BTC / ETH / USDT).
func (n *NService) GetBalance(c *gin.Context, req request.GetBalance) (response.ClientBalanceResponse, error) {
	ctx := c.Request.Context()
	var empty response.ClientBalanceResponse

	chainId := req.ChainId
	address := strings.TrimSpace(req.Address)
	coin := strings.ToUpper(strings.TrimSpace(req.Coin))
	if address == "" {
		return empty, errors.New("address required")
	}
	if coin == "" {
		return empty, errors.New("coin required")
	}

	switch chainId {
	case constant.BTC_MAINNET:
		if coin != constant.BTC {
			return empty, fmt.Errorf("unsupported coin %s on bitcoin", coin)
		}
		out, err := n.GetBtcBalance(c, request.GetBtcBalance{ChainId: chainId, Address: address})
		if err != nil {
			return empty, err
		}
		if out.Amount == "" {
			out.Amount = strconv.FormatFloat(out.Balance, 'f', -1, 64)
		}
		out.Coin = coin
		return out, nil
	case constant.LTC_MAINNET:
		if coin != constant.LTC {
			return empty, fmt.Errorf("unsupported coin %s on litecoin", coin)
		}
		out, err := n.GetLtcBalance(c, request.GetLtcBalance{ChainId: chainId, Address: address})
		if err != nil {
			return empty, err
		}
		if out.Amount == "" {
			out.Amount = strconv.FormatFloat(out.Balance, 'f', -1, 64)
		}
		out.Coin = coin
		return out, nil
	case constant.ETH_MAINNET, constant.BSC_MAINNET, constant.ARBITRUM_ONE, constant.ARBITRUM_NOVA,
		constant.OP_MAINNET, constant.POL_MAINNET, constant.AVAX_MAINNET, constant.BASE_MAINNET:
		return n.getEvmBalance(ctx, chainId, address, coin)
	case constant.SOL_MAINNET:
		return n.getSolBalance(ctx, address, coin)
	case constant.TRON_MAINNET:
		return n.getTronBalance(ctx, chainId, address, coin)
	case constant.XRP_MAINNET:
		return n.getXrpBalance(ctx, address, coin)
	case constant.BCH_MAINNET:
		return n.getBchBalance(ctx, chainId, address, coin)
	default:
		return empty, fmt.Errorf("balance not supported for chain %d", chainId)
	}
}

func (n *NService) getEvmBalance(ctx context.Context, chainId uint, address, coin string) (response.ClientBalanceResponse, error) {
	var result response.ClientBalanceResponse
	ok, _, contract, decimals := sweepUtils.GetContractInfoByChainIdAndSymbol(chainId, coin)
	if !ok {
		return result, fmt.Errorf("unknown coin %s on chain %d", coin, chainId)
	}
	rpcURL := constant.GetRPCUrlByChainId(chainId)
	if strings.TrimSpace(rpcURL) == "" {
		return result, errors.New("rpc not configured")
	}

	var bal *big.Int
	var err error
	if contract == "" || strings.EqualFold(contract, constant.ETH_NATIVE_PLACEHOLDER_ADDRESS) {
		bal, err = wallet.GetEthBalanceByAddress(ctx, rpcURL, address)
	} else {
		bal, err = wallet.GetTokenBalanceByAddress(ctx, rpcURL, address, contract)
	}
	if err != nil {
		return result, err
	}
	if bal == nil {
		bal = big.NewInt(0)
	}
	return balanceFromRaw(bal, decimals, coin)
}

func (n *NService) getSolBalance(ctx context.Context, address, coin string) (response.ClientBalanceResponse, error) {
	var result response.ClientBalanceResponse
	if coin != constant.SOL {
		// SPL omitted for now
		return result, nil
	}
	rpcURL := constant.GetRPCUrlByChainId(constant.SOL_MAINNET)
	if strings.TrimSpace(rpcURL) == "" {
		return result, errors.New("solana rpc not configured")
	}
	cli := solanarpc.New(rpcURL)
	pk, err := solana.PublicKeyFromBase58(address)
	if err != nil {
		return result, err
	}
	out, err := cli.GetBalance(ctx, pk, solanarpc.CommitmentConfirmed)
	if err != nil {
		return result, err
	}
	lamports := big.NewInt(0)
	if out != nil {
		lamports = new(big.Int).SetUint64(uint64(out.Value))
	}
	return balanceFromRaw(lamports, 9, coin)
}

func (n *NService) getTronBalance(ctx context.Context, chainId uint, address, coin string) (response.ClientBalanceResponse, error) {
	var result response.ClientBalanceResponse
	base := strings.TrimRight(constant.GetHttpUrlByNetwork(chainId), "/")
	if base == "" {
		return result, errors.New("tron api not configured")
	}
	reqURL := fmt.Sprintf("%s/v1/accounts/%s", base, address)
	headers := map[string]string{}
	if key := constant.GetRandomHTTPKeyByNetwork(chainId); key != "" {
		headers["TRON-PRO-API-KEY"] = key
	}
	var payload struct {
		Data []struct {
			Balance int64               `json:"balance"`
			TRC20   []map[string]string `json:"trc20"`
		} `json:"data"`
	}
	cli := client
	cli.URL = reqURL
	cli.Headers = headers
	if err := cli.HTTPGet(ctx, &payload); err != nil {
		return result, err
	}
	if len(payload.Data) == 0 {
		return balanceFromRaw(big.NewInt(0), 6, coin)
	}
	acct := payload.Data[0]
	if coin == constant.TRX {
		return balanceFromRaw(big.NewInt(acct.Balance), 6, coin)
	}
	ok, _, contract, decimals := sweepUtils.GetContractInfoByChainIdAndSymbol(chainId, coin)
	if !ok || contract == "" {
		return result, fmt.Errorf("unknown tron coin %s", coin)
	}
	for _, row := range acct.TRC20 {
		for k, v := range row {
			if strings.EqualFold(k, contract) {
				raw := new(big.Int)
				if _, good := raw.SetString(v, 10); !good {
					return balanceFromRaw(big.NewInt(0), decimals, coin)
				}
				return balanceFromRaw(raw, decimals, coin)
			}
		}
	}
	return balanceFromRaw(big.NewInt(0), decimals, coin)
}

func (n *NService) getXrpBalance(ctx context.Context, address, coin string) (response.ClientBalanceResponse, error) {
	var result response.ClientBalanceResponse
	if coin != constant.XRP {
		return result, nil
	}
	rpcURL := constant.GetRPCUrlByChainId(constant.XRP_MAINNET)
	if strings.TrimSpace(rpcURL) == "" {
		return result, errors.New("xrp rpc not configured")
	}
	body := map[string]any{
		"method": "account_info",
		"params": []map[string]any{{
			"account":      address,
			"ledger_index": "validated",
		}},
	}
	var payload struct {
		Result struct {
			Status      string          `json:"status"`
			AccountData json.RawMessage `json:"account_data"`
		} `json:"result"`
	}
	cli := client
	cli.URL = rpcURL
	cli.Headers = nil
	if err := cli.HTTPPost(ctx, body, &payload); err != nil {
		return result, err
	}
	if payload.Result.Status != "success" {
		return balanceFromRaw(big.NewInt(0), 6, coin)
	}
	var acct struct {
		Balance string `json:"Balance"`
	}
	_ = json.Unmarshal(payload.Result.AccountData, &acct)
	drops := new(big.Int)
	if _, ok := drops.SetString(strings.TrimSpace(acct.Balance), 10); !ok {
		return balanceFromRaw(big.NewInt(0), 6, coin)
	}
	return balanceFromRaw(drops, 6, coin)
}

func (n *NService) getBchBalance(ctx context.Context, chainId uint, address, coin string) (response.ClientBalanceResponse, error) {
	var result response.ClientBalanceResponse
	if coin != constant.BCH {
		return result, fmt.Errorf("unsupported coin %s on bitcoin cash", coin)
	}
	// Tatum /v3/bcash/address/balance is deprecated (403 endpoint.deprecated on Free plan).
	// Public Esplora (bchexplorer.cash) is often behind Cloudflare PoW; Electrum is reliable.
	bal, err := n.fetchBchBalance(ctx, chainId, address)
	if err != nil {
		global.NODE_LOG.Error(err.Error())
		return result, err
	}
	result.Balance = bal
	result.Amount = strconv.FormatFloat(bal, 'f', -1, 64)
	result.Coin = coin
	return result, nil
}

func (n *NService) fetchBchBalance(ctx context.Context, chainId uint, address string) (float64, error) {
	cashAddr := ensureBchCashAddr(chainId, address)
	if cashAddr == "" {
		return 0, errors.New("empty bch address")
	}

	if eps := bchElectrumEndpoints(chainId); len(eps) > 0 {
		var bal struct {
			Confirmed   int64 `json:"confirmed"`
			Unconfirmed int64 `json:"unconfirmed"`
		}
		if _, err := electrum.CallFirst(ctx, eps, "blockchain.address.get_balance", []any{cashAddr}, &bal); err == nil {
			sats := bal.Confirmed
			if sats < 0 {
				sats = 0
			}
			return utils.FormatToBtcValue(sats)
		} else {
			global.NODE_LOG.Error(fmt.Sprintf("bch electrum balance failed: %v", err))
		}
	}

	return n.fetchBchBalanceEsplora(ctx, chainId, cashAddr)
}

func (n *NService) fetchBchBalanceEsplora(ctx context.Context, chainId uint, address string) (float64, error) {
	candidates := []string{normalizeBchAddress(address), address}
	addrTpl := constant.MempoolGetAddressByNetwork(chainId)
	if addrTpl == "" {
		return 0, errors.New("bch balance explorer not configured")
	}

	var lastErr error
	seen := map[string]struct{}{}
	for _, addr := range candidates {
		addr = strings.TrimSpace(addr)
		if addr == "" {
			continue
		}
		if _, ok := seen[addr]; ok {
			continue
		}
		seen[addr] = struct{}{}

		cli := client
		cli.URL = fmt.Sprintf(addrTpl, addr)
		cli.Headers = nil
		var summary struct {
			ChainStats struct {
				FundedTxoSum int64 `json:"funded_txo_sum"`
				SpentTxoSum  int64 `json:"spent_txo_sum"`
			} `json:"chain_stats"`
		}
		if err := cli.HTTPGet(ctx, &summary); err != nil {
			lastErr = err
			continue
		}
		sats := summary.ChainStats.FundedTxoSum - summary.ChainStats.SpentTxoSum
		if sats < 0 {
			sats = 0
		}
		return utils.FormatToBtcValue(sats)
	}
	if lastErr != nil {
		return 0, lastErr
	}
	return 0, errors.New("bch balance unavailable")
}

func balanceFromRaw(raw *big.Int, decimals int, coin string) (response.ClientBalanceResponse, error) {
	var result response.ClientBalanceResponse
	if raw == nil {
		raw = big.NewInt(0)
	}
	amount := utils.CalculateBalance(raw, decimals)
	result.Amount = amount
	result.Coin = coin
	if f, err := strconv.ParseFloat(amount, 64); err == nil {
		result.Balance = f
	}
	return result, nil
}
