package service

import (
	"context"
	"encoding/base64"
	"encoding/hex"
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
	"sort"
	"strings"
	"time"

	"github.com/xssnick/tonutils-go/address"
)

type tonCenterTxResponse struct {
	Ok     bool `json:"ok"`
	Result []struct {
		TransactionID struct {
			Hash string `json:"hash"`
			Lt   string `json:"lt"`
		} `json:"transaction_id"`
		Utime   int64          `json:"utime"`
		Fee     string         `json:"fee"`
		InMsg   *tonCenterMsg  `json:"in_msg"`
		OutMsgs []tonCenterMsg `json:"out_msgs"`
	} `json:"result"`
	Error string `json:"error"`
}

type tonCenterMsg struct {
	Source      string `json:"source"`
	Destination string `json:"destination"`
	Value       string `json:"value"`
	Message     string `json:"message"`
	MsgData     any    `json:"msg_data"`
}

func (n *NService) GetTonTransactions(ctx context.Context, req request.GetTonTransactions) ([]response.ClientTransaction, error) {
	txs, err := n.fetchTonCenterTransactions(ctx, req.ChainId, req.Address)
	if err != nil {
		global.NODE_LOG.Error(fmt.Sprintf("ton txs failed chain=%d addr=%s: %v", req.ChainId, req.Address, err))
		return []response.ClientTransaction{}, nil
	}
	asset := strings.TrimSpace(req.Asset)
	if asset == "" {
		return txs, nil
	}
	out := make([]response.ClientTransaction, 0, len(txs))
	for _, tx := range txs {
		if strings.EqualFold(tx.Asset, asset) {
			out = append(out, tx)
		}
	}
	return out, nil
}

func (n *NService) GetTonCoinTransactions(ctx context.Context, req request.GetTonCoinTransactions) ([]response.ClientTransaction, error) {
	return n.GetTonTransactions(ctx, request.GetTonTransactions{
		ChainId: req.ChainId,
		Address: req.Address,
		Asset:   constant.TON,
	})
}

func (n *NService) GetTon20Transactions(ctx context.Context, req request.GetTon20Transactions) ([]response.ClientTransaction, error) {
	base := constant.GetTonCenterAPIV3Base(req.ChainId)
	if base == "" {
		return []response.ClientTransaction{}, nil
	}
	addr := strings.TrimSpace(req.Address)
	if addr == "" {
		return []response.ClientTransaction{}, nil
	}

	q := url.Values{}
	q.Set("owner_address", addr)
	q.Set("limit", "50")
	q.Set("sort", "desc")
	if master := strings.TrimSpace(req.ContractAddress); master != "" {
		q.Set("jetton_master", master)
	}
	if key := strings.TrimSpace(global.NODE_CONFIG.Key.ToncenterApiKey); key != "" {
		q.Set("api_key", key)
	}

	httpClient := client
	httpClient.URL = fmt.Sprintf("%s/jetton/transfers?%s", base, q.Encode())
	httpClient.Timeout = 25 * time.Second
	httpClient.Headers = map[string]string{}
	if key := strings.TrimSpace(global.NODE_CONFIG.Key.ToncenterApiKey); key != "" {
		httpClient.Headers["X-API-Key"] = key
	}

	var resp tonCenterV3JettonTransfersResponse
	if err := httpClient.HTTPGet(ctx, &resp); err != nil {
		global.NODE_LOG.Error(fmt.Sprintf("ton jetton txs failed chain=%d addr=%s: %v", req.ChainId, addr, err))
		return []response.ClientTransaction{}, nil
	}

	out := make([]response.ClientTransaction, 0, len(resp.JettonTransfers))
	for _, row := range resp.JettonTransfers {
		if row.TransactionAborted {
			continue
		}
		amountInt, ok := new(big.Int).SetString(strings.TrimSpace(row.Amount), 10)
		if !ok || amountInt.Sign() <= 0 {
			continue
		}
		isSupport, contractName, _, decimals := sweepUtils.GetContractInfo(req.ChainId, row.JettonMaster)
		if !isSupport || decimals == 0 || contractName == "" {
			continue
		}
		model := response.ClientTransaction{
			ChainId:        req.ChainId,
			Address:        addr,
			Hash:           tonPreferHashHex("", row.TransactionHash),
			Asset:          contractName,
			Category:       "jetton",
			Amount:         utils.CalculateBalance(amountInt, decimals),
			Status:         "Success",
			BlockTimestamp: int(row.TransactionNow * 1000),
		}
		if tonAddrEqual(row.Source, addr) {
			model.Type = "Send"
		} else {
			model.Type = "Received"
		}
		out = append(out, model)
	}
	return out, nil
}

func (n *NService) fetchTonCenterTransactions(ctx context.Context, chainId uint, addressRaw string) ([]response.ClientTransaction, error) {
	base := constant.GetTonCenterAPIBase(chainId)
	if base == "" {
		return nil, fmt.Errorf("unsupported ton chain %d", chainId)
	}

	addr := strings.TrimSpace(addressRaw)
	if addr == "" {
		return nil, fmt.Errorf("empty ton address")
	}

	q := url.Values{}
	q.Set("address", addr)
	q.Set("limit", "50")
	q.Set("archival", "true")
	if key := strings.TrimSpace(global.NODE_CONFIG.Key.ToncenterApiKey); key != "" {
		q.Set("api_key", key)
	}

	httpClient := client
	httpClient.URL = fmt.Sprintf("%s/getTransactions?%s", base, q.Encode())
	httpClient.Timeout = 25 * time.Second
	httpClient.Headers = map[string]string{}
	if key := strings.TrimSpace(global.NODE_CONFIG.Key.ToncenterApiKey); key != "" {
		httpClient.Headers["X-API-Key"] = key
	}

	var resp tonCenterTxResponse
	if err := httpClient.HTTPGet(ctx, &resp); err != nil {
		return nil, err
	}
	if !resp.Ok {
		return nil, fmt.Errorf("toncenter error: %s", firstNonEmpty(resp.Error, "request failed"))
	}

	seen := make(map[string]struct{}, len(resp.Result)*2)
	var out []response.ClientTransaction
	for _, row := range resp.Result {
		hash := strings.TrimSpace(row.TransactionID.Hash)
		if hash == "" {
			continue
		}
		tsMs := int(row.Utime * 1000)

		if row.InMsg != nil {
			if model, ok := decodeTonMsg(chainId, addr, hash, tsMs, *row.InMsg); ok {
				key := hash + "|" + model.Type + "|" + model.Amount
				if _, exists := seen[key]; !exists {
					seen[key] = struct{}{}
					out = append(out, model)
				}
			}
		}

		for _, msg := range row.OutMsgs {
			if model, ok := decodeTonMsg(chainId, addr, hash, tsMs, msg); ok {
				key := hash + "|" + model.Type + "|" + model.Amount
				if _, exists := seen[key]; !exists {
					seen[key] = struct{}{}
					out = append(out, model)
				}
			}
		}
	}

	sort.Slice(out, func(i, j int) bool {
		return out[i].BlockTimestamp > out[j].BlockTimestamp
	})
	return out, nil
}

func decodeTonMsg(chainId uint, walletAddr, hash string, tsMs int, msg tonCenterMsg) (response.ClientTransaction, bool) {
	var model response.ClientTransaction
	amountInt, ok := new(big.Int).SetString(strings.TrimSpace(msg.Value), 10)
	if !ok || amountInt.Sign() <= 0 {
		return model, false
	}

	isSend := tonAddrEqual(msg.Source, walletAddr)
	isRecv := tonAddrEqual(msg.Destination, walletAddr)
	if !isSend && !isRecv {
		return model, false
	}
	// External inbound msgs can have empty source; treat as received when destination matches.
	if isSend && isRecv {
		// Self-transfer / bounce edge: prefer Send when source matches.
		isRecv = false
	}

	model.ChainId = chainId
	model.Address = walletAddr
	model.Hash = hash
	model.Asset = constant.TON
	model.Category = "ton"
	model.Amount = utils.CalculateBalance(amountInt, 9) // nanotons
	model.Status = "Success"
	model.BlockTimestamp = tsMs
	if isSend {
		model.Type = "Send"
	} else {
		model.Type = "Received"
	}
	return model, true
}

// tonAddrEqual compares TON addresses by workchain+account id so 0Q/EQ/UQ forms match.
func tonAddrEqual(a, b string) bool {
	a = strings.TrimSpace(a)
	b = strings.TrimSpace(b)
	if a == "" || b == "" {
		return false
	}
	aa, errA := tonParseAnyAddr(a)
	bb, errB := tonParseAnyAddr(b)
	if errA != nil || errB != nil {
		return strings.EqualFold(a, b)
	}
	return aa.Equals(bb)
}

func tonParseAnyAddr(raw string) (*address.Address, error) {
	a, err := address.ParseAddr(raw)
	if err == nil {
		return a, nil
	}
	return address.ParseRawAddr(raw)
}

// --- toncenter v3 by-hash decode (paste TxID) ---

type tonCenterV3TxResponse struct {
	Transactions []tonCenterV3Tx            `json:"transactions"`
	AddressBook  map[string]tonCenterV3Addr `json:"address_book"`
}

type tonCenterV3Addr struct {
	UserFriendly string `json:"user_friendly"`
}

type tonCenterV3Tx struct {
	Account     string           `json:"account"`
	Hash        string           `json:"hash"`
	Now         int64            `json:"now"`
	Description tonCenterV3Desc  `json:"description"`
	InMsg       *tonCenterV3Msg  `json:"in_msg"`
	OutMsgs     []tonCenterV3Msg `json:"out_msgs"`
}

type tonCenterV3Desc struct {
	Aborted   bool               `json:"aborted"`
	ComputePh *tonCenterV3Phase  `json:"compute_ph"`
	Action    *tonCenterV3Action `json:"action"`
}

type tonCenterV3Phase struct {
	Skipped bool `json:"skipped"`
	Success bool `json:"success"`
}

type tonCenterV3Action struct {
	Success bool `json:"success"`
}

type tonCenterV3Msg struct {
	Source      *string `json:"source"`
	Destination *string `json:"destination"`
	Value       *string `json:"value"`
	Bounced     *bool   `json:"bounced"`
}

type tonCenterV3JettonTransfersResponse struct {
	JettonTransfers []tonCenterV3JettonTransfer `json:"jetton_transfers"`
	AddressBook     map[string]tonCenterV3Addr  `json:"address_book"`
}

type tonCenterV3JettonTransfer struct {
	Amount             string `json:"amount"`
	Source             string `json:"source"`
	Destination        string `json:"destination"`
	JettonMaster       string `json:"jetton_master"`
	TransactionHash    string `json:"transaction_hash"`
	TransactionNow     int64  `json:"transaction_now"`
	TransactionAborted bool   `json:"transaction_aborted"`
}

type tonCenterV3ActionsResponse struct {
	Actions     []tonCenterV3ActionEvent   `json:"actions"`
	AddressBook map[string]tonCenterV3Addr `json:"address_book"`
}

type tonCenterV3ActionEvent struct {
	Success         bool                     `json:"success"`
	Type            string                   `json:"type"`
	StartUtime      int64                    `json:"start_utime"`
	TraceMcSeqnoEnd int64                    `json:"trace_mc_seqno_end"`
	Details         tonCenterV3ActionDetails `json:"details"`
}

type tonCenterV3ActionDetails struct {
	Asset    string `json:"asset"`
	Sender   string `json:"sender"`
	Receiver string `json:"receiver"`
	Amount   string `json:"amount"`
}

// decodeTonTxByHash looks up a TON account transaction by hash via TonCenter v3 and
// returns native TON + Jetton transfer legs.
func (n *NService) decodeTonTxByHash(ctx context.Context, chainId uint, txid string) ([]response.TransferByHash, error) {
	var txs []response.TransferByHash

	base := constant.GetTonCenterAPIV3Base(chainId)
	if base == "" {
		return txs, errors.New("not support")
	}
	hash := strings.TrimSpace(txid)
	if hash == "" {
		return txs, errors.New("transaction not found on chain")
	}

	seen := make(map[string]struct{})
	appendLeg := func(leg response.TransferByHash) {
		key := strings.ToLower(leg.Token) + "|" + strings.ToLower(leg.FromAddress) + "|" + strings.ToLower(leg.ToAddress) + "|" + leg.Amount
		if _, exists := seen[key]; exists {
			return
		}
		seen[key] = struct{}{}
		txs = append(txs, leg)
	}

	// Native TON value transfers from account transactions.
	q := url.Values{}
	q.Set("hash", hash)
	q.Set("limit", "10")
	if key := strings.TrimSpace(global.NODE_CONFIG.Key.ToncenterApiKey); key != "" {
		q.Set("api_key", key)
	}
	httpClient := client
	httpClient.URL = fmt.Sprintf("%s/transactions?%s", base, q.Encode())
	httpClient.Timeout = 25 * time.Second
	httpClient.Headers = map[string]string{}
	if key := strings.TrimSpace(global.NODE_CONFIG.Key.ToncenterApiKey); key != "" {
		httpClient.Headers["X-API-Key"] = key
	}

	var resp tonCenterV3TxResponse
	txErr := httpClient.HTTPGet(ctx, &resp)
	if txErr == nil {
		isSupport, contractName, _, decimals := sweepUtils.GetContractInfoByChainIdAndSymbol(chainId, constant.TON)
		if !isSupport || decimals == 0 {
			contractName = constant.TON
			decimals = 9
		}
		for _, row := range resp.Transactions {
			if !tonV3TxSuccessful(row) {
				continue
			}
			outHash := tonPreferHashHex(hash, row.Hash)
			tsMs := int(row.Now * 1000)
			if row.InMsg != nil {
				if leg, ok := tonV3MsgToTransfer(chainId, outHash, contractName, decimals, tsMs, *row.InMsg, resp.AddressBook); ok {
					appendLeg(leg)
				}
			}
			for _, msg := range row.OutMsgs {
				if leg, ok := tonV3MsgToTransfer(chainId, outHash, contractName, decimals, tsMs, msg, resp.AddressBook); ok {
					appendLeg(leg)
				}
			}
		}
	}

	// Jetton transfers via indexed actions (covers transfer + notify hashes in a trace).
	for _, leg := range n.fetchTonJettonLegsByHash(ctx, chainId, hash) {
		appendLeg(leg)
	}

	if len(txs) == 0 {
		if txErr != nil {
			return txs, txErr
		}
		if len(resp.Transactions) > 0 && tonV3AnyAborted(resp.Transactions) {
			return txs, errors.New("transaction failed on-chain")
		}
		return txs, errors.New("transaction not found on chain")
	}
	return txs, nil
}

func (n *NService) fetchTonJettonLegsByHash(ctx context.Context, chainId uint, hash string) []response.TransferByHash {
	base := constant.GetTonCenterAPIV3Base(chainId)
	if base == "" {
		return nil
	}
	q := url.Values{}
	q.Set("tx_hash", hash)
	q.Set("limit", "20")
	if key := strings.TrimSpace(global.NODE_CONFIG.Key.ToncenterApiKey); key != "" {
		q.Set("api_key", key)
	}
	httpClient := client
	httpClient.URL = fmt.Sprintf("%s/actions?%s", base, q.Encode())
	httpClient.Timeout = 25 * time.Second
	httpClient.Headers = map[string]string{}
	if key := strings.TrimSpace(global.NODE_CONFIG.Key.ToncenterApiKey); key != "" {
		httpClient.Headers["X-API-Key"] = key
	}

	var resp tonCenterV3ActionsResponse
	if err := httpClient.HTTPGet(ctx, &resp); err != nil {
		global.NODE_LOG.Error(fmt.Sprintf("ton actions by hash failed: %v", err))
		return nil
	}

	out := make([]response.TransferByHash, 0)
	outHash := tonPreferHashHex(hash, "")
	for _, act := range resp.Actions {
		if !act.Success || !strings.EqualFold(strings.TrimSpace(act.Type), "jetton_transfer") {
			continue
		}
		amountInt, ok := new(big.Int).SetString(strings.TrimSpace(act.Details.Amount), 10)
		if !ok || amountInt.Sign() <= 0 {
			continue
		}
		isSupport, contractName, _, decimals := sweepUtils.GetContractInfo(chainId, act.Details.Asset)
		if !isSupport || decimals == 0 || contractName == "" {
			continue
		}
		from := tonFriendlyAddr(act.Details.Sender, resp.AddressBook)
		to := tonFriendlyAddr(act.Details.Receiver, resp.AddressBook)
		if from == "" || to == "" {
			continue
		}
		out = append(out, response.TransferByHash{
			Hash:           outHash,
			FromAddress:    from,
			ToAddress:      to,
			Token:          contractName,
			ChainId:        chainId,
			Amount:         utils.CalculateBalance(amountInt, decimals),
			BlockTimestamp: int(act.StartUtime * 1000),
		})
	}
	return out
}

func tonV3AnyAborted(rows []tonCenterV3Tx) bool {
	for _, row := range rows {
		if !tonV3TxSuccessful(row) {
			return true
		}
	}
	return false
}

func tonV3TxSuccessful(row tonCenterV3Tx) bool {
	if row.Description.Aborted {
		return false
	}
	if row.Description.ComputePh != nil && !row.Description.ComputePh.Skipped && !row.Description.ComputePh.Success {
		return false
	}
	if row.Description.Action != nil && !row.Description.Action.Success {
		return false
	}
	return true
}

func tonV3MsgToTransfer(
	chainId uint,
	txHash, token string,
	decimals, tsMs int,
	msg tonCenterV3Msg,
	book map[string]tonCenterV3Addr,
) (response.TransferByHash, bool) {
	var out response.TransferByHash
	if msg.Bounced != nil && *msg.Bounced {
		return out, false
	}
	src := tonStringPtr(msg.Source)
	dst := tonStringPtr(msg.Destination)
	// External inbound (empty source) is not a peer transfer we can settle against.
	if src == "" || dst == "" {
		return out, false
	}
	valRaw := tonStringPtr(msg.Value)
	amountInt, ok := new(big.Int).SetString(strings.TrimSpace(valRaw), 10)
	if !ok || amountInt.Sign() <= 0 {
		return out, false
	}

	out = response.TransferByHash{
		Hash:           txHash,
		FromAddress:    tonFriendlyAddr(src, book),
		ToAddress:      tonFriendlyAddr(dst, book),
		Token:          token,
		ChainId:        chainId,
		Amount:         utils.CalculateBalance(amountInt, decimals),
		BlockTimestamp: tsMs,
	}
	return out, true
}

func tonStringPtr(p *string) string {
	if p == nil {
		return ""
	}
	return strings.TrimSpace(*p)
}

// tonFriendlyAddr prefers TonCenter address_book user_friendly; else bounceable form.
func tonFriendlyAddr(raw string, book map[string]tonCenterV3Addr) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if book != nil {
		if entry, ok := book[raw]; ok && strings.TrimSpace(entry.UserFriendly) != "" {
			return strings.TrimSpace(entry.UserFriendly)
		}
	}
	a, err := tonParseAnyAddr(raw)
	if err != nil {
		return raw
	}
	return a.String()
}

// tonPreferHashHex returns hex when request or API hash can be decoded; else the request hash.
func tonPreferHashHex(requestHash, apiHash string) string {
	if h, ok := tonHashToHex(requestHash); ok {
		return h
	}
	if h, ok := tonHashToHex(apiHash); ok {
		return h
	}
	if requestHash != "" {
		return requestHash
	}
	return apiHash
}

func tonHashToHex(h string) (string, bool) {
	h = strings.TrimSpace(h)
	if h == "" {
		return "", false
	}
	if strings.HasPrefix(strings.ToLower(h), "0x") {
		h = h[2:]
	}
	// Already hex (64 chars for 32-byte hash).
	if b, err := hex.DecodeString(h); err == nil && len(b) == 32 {
		return strings.ToLower(hex.EncodeToString(b)), true
	}
	// TonCenter often returns standard or URL-safe base64.
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if b, err := enc.DecodeString(h); err == nil && len(b) == 32 {
			return strings.ToLower(hex.EncodeToString(b)), true
		}
	}
	return "", false
}
