package service

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/url"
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
	"time"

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
	case constant.BTC_MAINNET, constant.BTC_TESTNET:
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
	case constant.LTC_MAINNET, constant.LTC_TESTNET:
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
		constant.OP_MAINNET, constant.POL_MAINNET, constant.AVAX_MAINNET, constant.BASE_MAINNET,
		constant.ETH_SEPOLIA, constant.BSC_TESTNET, constant.ARBITRUM_SEPOLIA, constant.OP_SEPOLIA,
		constant.POL_TESTNET, constant.AVAX_TESTNET, constant.BASE_SEPOLIA:
		return n.getEvmBalance(ctx, chainId, address, coin)
	case constant.SOL_MAINNET, constant.SOL_DEVNET:
		return n.getSolBalance(ctx, chainId, address, coin)
	case constant.TRON_MAINNET, constant.TRON_NILE:
		return n.getTronBalance(ctx, chainId, address, coin)
	case constant.XRP_MAINNET, constant.XRP_TESTNET:
		return n.getXrpBalance(ctx, chainId, address, coin)
	case constant.BCH_MAINNET, constant.BCH_TESTNET:
		return n.getBchBalance(ctx, chainId, address, coin)
	case constant.TON_MAINNET, constant.TON_TESTNET:
		return n.getTonBalance(ctx, chainId, address, coin)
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

func (n *NService) getSolBalance(ctx context.Context, chainId uint, address, coin string) (response.ClientBalanceResponse, error) {
	var result response.ClientBalanceResponse
	rpcURL := constant.GetRPCUrlByChainId(chainId)
	if strings.TrimSpace(rpcURL) == "" {
		return result, errors.New("solana rpc not configured")
	}
	cli := solanarpc.New(rpcURL)
	owner, err := solana.PublicKeyFromBase58(address)
	if err != nil {
		return result, err
	}

	if coin == constant.SOL {
		out, err := cli.GetBalance(ctx, owner, solanarpc.CommitmentConfirmed)
		if err != nil {
			return result, err
		}
		lamports := big.NewInt(0)
		if out != nil {
			lamports = new(big.Int).SetUint64(out.Value)
		}
		return balanceFromRaw(lamports, 9, coin)
	}

	ok, _, contract, decimals := sweepUtils.GetContractInfoByChainIdAndSymbol(chainId, coin)
	if !ok || contract == "" {
		return result, fmt.Errorf("unknown coin %s on chain %d", coin, chainId)
	}
	mint, err := solana.PublicKeyFromBase58(contract)
	if err != nil {
		return result, fmt.Errorf("invalid spl mint %s: %w", contract, err)
	}
	out, err := cli.GetTokenAccountsByOwner(ctx, owner,
		&solanarpc.GetTokenAccountsConfig{Mint: mint.ToPointer()},
		&solanarpc.GetTokenAccountsOpts{Commitment: solanarpc.CommitmentConfirmed, Encoding: solana.EncodingBase64},
	)
	if err != nil {
		return result, err
	}
	// SPL token account layout (Token and Token-2022 share it): mint[0:32] owner[32:64] amount u64 LE [64:72].
	total := big.NewInt(0)
	if out != nil {
		for _, acc := range out.Value {
			if acc == nil || acc.Account.Data == nil {
				continue
			}
			data := acc.Account.Data.GetBinary()
			if len(data) < 72 {
				continue
			}
			total.Add(total, new(big.Int).SetUint64(binary.LittleEndian.Uint64(data[64:72])))
		}
	}
	return balanceFromRaw(total, decimals, coin)
}

func tonCenterHeaders() map[string]string {
	headers := map[string]string{}
	if key := strings.TrimSpace(global.NODE_CONFIG.Key.ToncenterApiKey); key != "" {
		headers["X-API-Key"] = key
	}
	return headers
}

func (n *NService) getTonBalance(ctx context.Context, chainId uint, address, coin string) (response.ClientBalanceResponse, error) {
	var result response.ClientBalanceResponse

	if coin == constant.TON {
		base := constant.GetTonCenterAPIBase(chainId)
		if base == "" {
			return result, fmt.Errorf("unsupported ton chain %d", chainId)
		}
		q := url.Values{}
		q.Set("address", address)
		var payload struct {
			Ok     bool   `json:"ok"`
			Result string `json:"result"`
			Error  string `json:"error"`
		}
		cli := client
		cli.URL = fmt.Sprintf("%s/getAddressBalance?%s", base, q.Encode())
		cli.Timeout = 25 * time.Second
		cli.Headers = tonCenterHeaders()
		if err := cli.HTTPGet(ctx, &payload); err != nil {
			return result, err
		}
		if !payload.Ok {
			// On failure TonCenter puts the message in result (e.g. "Ratelimit exceed").
			return result, fmt.Errorf("toncenter error: %s", firstNonEmpty(payload.Error, payload.Result, "request failed"))
		}
		nano := new(big.Int)
		if _, good := nano.SetString(strings.TrimSpace(payload.Result), 10); !good {
			nano = big.NewInt(0)
		}
		return balanceFromRaw(nano, 9, coin)
	}

	ok, _, master, decimals := sweepUtils.GetContractInfoByChainIdAndSymbol(chainId, coin)
	if !ok || master == "" {
		return result, fmt.Errorf("unknown coin %s on chain %d", coin, chainId)
	}
	base := constant.GetTonCenterAPIV3Base(chainId)
	if base == "" {
		return result, fmt.Errorf("unsupported ton chain %d", chainId)
	}
	q := url.Values{}
	q.Set("owner_address", address)
	q.Set("jetton_address", master)
	q.Set("limit", "10")
	var payload struct {
		JettonWallets []struct {
			Balance string `json:"balance"`
		} `json:"jetton_wallets"`
	}
	cli := client
	cli.URL = fmt.Sprintf("%s/jetton/wallets?%s", base, q.Encode())
	cli.Timeout = 25 * time.Second
	cli.Headers = tonCenterHeaders()
	if err := cli.HTTPGet(ctx, &payload); err != nil {
		return result, err
	}
	// No jetton wallet yet means the address never received this jetton.
	total := big.NewInt(0)
	for _, w := range payload.JettonWallets {
		v := new(big.Int)
		if _, good := v.SetString(strings.TrimSpace(w.Balance), 10); good {
			total.Add(total, v)
		}
	}
	return balanceFromRaw(total, decimals, coin)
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

func (n *NService) getXrpBalance(ctx context.Context, chainId uint, address, coin string) (response.ClientBalanceResponse, error) {
	var result response.ClientBalanceResponse
	rpcURL := constant.GetRPCUrlByChainId(chainId)
	if strings.TrimSpace(rpcURL) == "" {
		return result, errors.New("xrp rpc not configured")
	}
	if coin != constant.XRP {
		return n.getXrpIssuedBalance(ctx, chainId, rpcURL, address, coin)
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

// getXrpIssuedBalance reads an issued-currency (IOU) trust line; the contract in ChainList is the issuer.
func (n *NService) getXrpIssuedBalance(ctx context.Context, chainId uint, rpcURL, address, coin string) (response.ClientBalanceResponse, error) {
	var result response.ClientBalanceResponse
	ok, _, issuer, _ := sweepUtils.GetContractInfoByChainIdAndSymbol(chainId, coin)
	if !ok || issuer == "" {
		return result, fmt.Errorf("unknown coin %s on chain %d", coin, chainId)
	}
	body := map[string]any{
		"method": "account_lines",
		"params": []map[string]any{{
			"account":      address,
			"peer":         issuer,
			"ledger_index": "validated",
		}},
	}
	var payload struct {
		Result struct {
			Status string `json:"status"`
			Lines  []struct {
				Balance  string `json:"balance"`
				Currency string `json:"currency"`
			} `json:"lines"`
		} `json:"result"`
	}
	cli := client
	cli.URL = rpcURL
	cli.Headers = nil
	if err := cli.HTTPPost(ctx, body, &payload); err != nil {
		return result, err
	}
	result.Coin = coin
	result.Amount = "0"
	if payload.Result.Status != "success" {
		return result, nil
	}
	for _, line := range payload.Result.Lines {
		if !strings.EqualFold(line.Currency, coin) {
			continue
		}
		amount := strings.TrimSpace(line.Balance)
		if f, err := strconv.ParseFloat(amount, 64); err == nil {
			if f < 0 {
				// Negative means the account is the issuer side of this line, not a holder.
				return result, nil
			}
			result.Balance = f
			result.Amount = amount
		}
		return result, nil
	}
	return result, nil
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
