package core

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
	"node/sweep/setup"
	sweepUtils "node/sweep/utils"
	"node/utils"
	NODE_Client "node/utils/http"
	"node/utils/notification"
	"node/utils/redisq"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/xssnick/tonutils-go/address"
)

// tonMaxWorkers keeps TonCenter rate limits in check (especially without an API key).
const tonMaxWorkers = 2

type tonCenterV3MasterchainInfo struct {
	Last struct {
		Seqno int64 `json:"seqno"`
	} `json:"last"`
}

type tonCenterV3TxPage struct {
	Transactions []tonCenterV3SweepTx            `json:"transactions"`
	AddressBook  map[string]tonCenterV3SweepAddr `json:"address_book"`
}

type tonCenterV3SweepAddr struct {
	UserFriendly string `json:"user_friendly"`
}

type tonCenterV3SweepTx struct {
	Account      string                `json:"account"`
	Hash         string                `json:"hash"`
	Now          int64                 `json:"now"`
	McBlockSeqno int64                 `json:"mc_block_seqno"`
	Description  tonCenterV3SweepDesc  `json:"description"`
	InMsg        *tonCenterV3SweepMsg  `json:"in_msg"`
	OutMsgs      []tonCenterV3SweepMsg `json:"out_msgs"`
}

type tonCenterV3SweepDesc struct {
	Aborted   bool                    `json:"aborted"`
	ComputePh *tonCenterV3SweepPhase  `json:"compute_ph"`
	Action    *tonCenterV3SweepAction `json:"action"`
}

type tonCenterV3SweepPhase struct {
	Skipped bool `json:"skipped"`
	Success bool `json:"success"`
}

type tonCenterV3SweepAction struct {
	Success bool `json:"success"`
}

type tonCenterV3SweepMsg struct {
	Source        *string `json:"source"`
	Destination   *string `json:"destination"`
	Value         *string `json:"value"`
	Bounced       *bool   `json:"bounced"`
	Opcode        string  `json:"opcode"`
	DecodedOpcode string  `json:"decoded_opcode"`
}

type tonCenterV3SweepActionsResponse struct {
	Actions     []tonCenterV3SweepActionEvent   `json:"actions"`
	AddressBook map[string]tonCenterV3SweepAddr `json:"address_book"`
}

type tonCenterV3SweepActionEvent struct {
	Success    bool                         `json:"success"`
	Type       string                       `json:"type"`
	StartUtime int64                        `json:"start_utime"`
	Details    tonCenterV3SweepActionDetail `json:"details"`
	TraceMc    int64                        `json:"trace_mc_seqno_end"`
}

type tonCenterV3SweepActionDetail struct {
	Asset    string `json:"asset"`
	Sender   string `json:"sender"`
	Receiver string `json:"receiver"`
	Amount   string `json:"amount"`
}

func SetupTonLatestBlockHeight(ctx context.Context, client NODE_Client.Client, chainId uint) {
	seqno, err := tonFetchMasterchainSeqno(ctx, client, chainId)
	if err != nil {
		global.NODE_LOG.Error(fmt.Sprintf("%s -> %s", constant.GetChainName(chainId), err.Error()))
		time.Sleep(2 * time.Second)
		return
	}
	if seqno > 0 {
		setup.SetupLatestBlockHeight(ctx, chainId, seqno)
	}
}

func SweepTonBlockchainTransaction(
	ctx context.Context,
	client NODE_Client.Client,
	chainId uint,
	publicKey *[]string,
	sweepBlockHeight, cacheBlockHeight *int64,
	constantSweepBlock, constantPendingBlock, constantPendingTransaction string) {
	defer utils.HandlePanic()

	if len(*publicKey) <= 0 {
		SetupTonLatestBlockHeight(ctx, client, chainId)
		setup.UpdateCacheBlockHeight(ctx, chainId)
		setup.UpdateSweepBlockHeight(ctx, chainId)
		setup.UpdatePublicKey(ctx, chainId)
		return
	}

	if *sweepBlockHeight >= *cacheBlockHeight {
		SetupTonLatestBlockHeight(ctx, client, chainId)
		setup.UpdateCacheBlockHeight(ctx, chainId)
		setup.UpdatePublicKey(ctx, chainId)
		time.Sleep(time.Second * 3)
		return
	}

	var wg sync.WaitGroup
	numWorkers := calcNumWorkers(*sweepBlockHeight, *cacheBlockHeight, tonMaxWorkers)
	if numWorkers == 0 {
		return
	}

	start := *sweepBlockHeight
	end := start + int64(numWorkers) - 1
	for h := start; h <= end; h++ {
		wg.Add(1)
		go func(height int64) {
			defer wg.Done()
			defer utils.HandlePanic()
			err := SweepTonBlockchainTransactionCore(ctx, client, chainId, publicKey, height, constantPendingTransaction)
			if err != nil {
				if _, rpushErr := redisq.EnqueueUnique(ctx, constantPendingBlock, strconv.FormatInt(height, 10)); rpushErr != nil {
					global.NODE_LOG.Error(fmt.Sprintf("%s -> %s", constant.GetChainName(chainId), rpushErr.Error()))
				}
			}
		}(h)
	}
	wg.Wait()
	*sweepBlockHeight = end + 1
	setup.PersistSweepProgress(ctx, chainId, *sweepBlockHeight, constantSweepBlock)
}

func SweepTonBlockchainTransactionCore(
	ctx context.Context,
	client NODE_Client.Client,
	chainId uint,
	publicKey *[]string,
	sweepBlockHeight int64,
	constantPendingTransaction string,
) error {
	defer utils.HandlePanic()

	watch := tonBuildWatchSet(*publicKey)
	if len(watch) == 0 {
		return nil
	}

	page, err := tonFetchTransactionsByMasterchainSeqno(ctx, client, chainId, sweepBlockHeight)
	if err != nil {
		global.NODE_LOG.Error(fmt.Sprintf("%s -> %s", constant.GetChainName(chainId), err.Error()))
		time.Sleep(2 * time.Second)
		return err
	}

	for _, row := range page.Transactions {
		if row.McBlockSeqno != 0 && row.McBlockSeqno != sweepBlockHeight {
			continue
		}
		if !tonSweepTxSuccessful(row) {
			continue
		}
		if !tonTxTouchesWatch(row, watch, page.AddressBook) {
			continue
		}
		hash := tonPreferHashHex("", row.Hash)
		if hash == "" {
			continue
		}
		if _, err = redisq.EnqueueUnique(ctx, constantPendingTransaction, hash); err != nil {
			global.NODE_LOG.Error(fmt.Sprintf("%s -> %s", constant.GetChainName(chainId), err.Error()))
			time.Sleep(2 * time.Second)
			return err
		}
	}
	return nil
}

func SweepTonBlockchainTransactionDetails(
	ctx context.Context,
	client NODE_Client.Client,
	chainId uint,
	publicKey *[]string,
	txRetryCount *map[string]int,
	constantPendingTransaction string,
) {
	defer utils.HandlePanic()

	txHash, err := redisq.Pop(ctx, constantPendingTransaction)
	if err != nil {
		if redisq.IsEmpty(err) {
			time.Sleep(2 * time.Second)
			return
		}
		global.NODE_LOG.Error(fmt.Sprintf("%s -> %s", constant.GetChainName(chainId), err.Error()))
		time.Sleep(2 * time.Second)
		return
	}

	global.NODE_LOG.Info(fmt.Sprintf("%s -> handle tx: %s", constant.GetChainName(chainId), txHash))
	err = handleTonTransactionDetails(ctx, client, chainId, publicKey, txHash)
	if err != nil {
		global.NODE_LOG.Error(fmt.Sprintf("Can not handle the tx: %s, Retry | %s -> %s", txHash, constant.GetChainName(chainId), err.Error()))
		retryCount := (*txRetryCount)[txHash]
		retryCount++
		if retryCount >= setup.SweepThreshold {
			global.NODE_LOG.Error(fmt.Sprintf("give up tx after retries: %s", txHash))
			if ackErr := redisq.Ack(ctx, constantPendingTransaction, txHash); ackErr != nil {
				global.NODE_LOG.Error(fmt.Sprintf("%s -> %s", constant.GetChainName(chainId), ackErr.Error()))
				time.Sleep(2 * time.Second)
				return
			}
			delete(*txRetryCount, txHash)
			return
		}
		(*txRetryCount)[txHash] = retryCount
		_ = redisq.Requeue(ctx, constantPendingTransaction, txHash)
		time.Sleep(2 * time.Second)
		return
	}

	if err = redisq.Ack(ctx, constantPendingTransaction, txHash); err != nil {
		global.NODE_LOG.Error(fmt.Sprintf("%s -> %s", constant.GetChainName(chainId), err.Error()))
		time.Sleep(2 * time.Second)
		return
	}
	delete(*txRetryCount, txHash)
}

func handleTonTransactionDetails(
	ctx context.Context,
	client NODE_Client.Client,
	chainId uint,
	publicKey *[]string,
	txHash string,
) error {
	type leg struct {
		from, to, amount, token string
		tsMs                    int
		blockNo                 int64
		idx                     int
	}
	legs := make([]leg, 0, 4)
	outHash := tonPreferHashHex(txHash, "")

	page, err := tonFetchTransactionsByHash(ctx, client, chainId, txHash)
	if err == nil {
		isSupport, contractName, _, decimals := sweepUtils.GetContractInfoByChainIdAndSymbol(chainId, constant.TON)
		if !isSupport || decimals == 0 {
			contractName = constant.TON
			decimals = 9
		}
		for _, row := range page.Transactions {
			if !tonSweepTxSuccessful(row) {
				continue
			}
			outHash = tonPreferHashHex(txHash, row.Hash)
			tsMs := int(row.Now * 1000)
			blockNo := row.McBlockSeqno
			if row.InMsg != nil {
				if from, to, amount, ok := tonSweepMsgLeg(*row.InMsg, page.AddressBook, decimals); ok {
					legs = append(legs, leg{from, to, amount, contractName, tsMs, blockNo, 0})
				}
			}
			for i, msg := range row.OutMsgs {
				if from, to, amount, ok := tonSweepMsgLeg(msg, page.AddressBook, decimals); ok {
					legs = append(legs, leg{from, to, amount, contractName, tsMs, blockNo, i + 1})
				}
			}
		}
	}

	if jettonLegs, jErr := tonFetchJettonLegsByHash(ctx, client, chainId, txHash); jErr == nil {
		for i, j := range jettonLegs {
			legs = append(legs, leg{j.from, j.to, j.amount, j.token, j.tsMs, j.blockNo, 1000 + i})
		}
	}

	if len(legs) == 0 {
		if err != nil {
			return err
		}
		return errors.New("transaction not found on chain")
	}

	isProcess := false
	for _, item := range legs {
		var notifyRequest request.NotificationRequest
		notifyRequest.Hash = outHash
		notifyRequest.Chain = chainId
		notifyRequest.Token = item.token
		notifyRequest.Amount = item.amount
		notifyRequest.FromAddress = item.from
		notifyRequest.ToAddress = item.to
		notifyRequest.BlockTimestamp = item.tsMs
		notifyRequest.BlockNumber = item.blockNo
		notifyRequest.SetTransferIndex(item.idx)

		for _, v := range *publicKey {
			if tonAddrEqualSweep(v, item.from) {
				notifyRequest.TransactType = "send"
				notifyRequest.Address = v
				if nErr := notification.NotificationRequest(ctx, notifyRequest); nErr != nil {
					global.NODE_LOG.Error(fmt.Sprintf("%s -> %s", constant.GetChainName(chainId), nErr.Error()))
					return nErr
				}
				isProcess = true
			}
			if tonAddrEqualSweep(v, item.to) {
				notifyRequest.TransactType = "receive"
				notifyRequest.Address = v
				if nErr := notification.NotificationRequest(ctx, notifyRequest); nErr != nil {
					global.NODE_LOG.Error(fmt.Sprintf("%s -> %s", constant.GetChainName(chainId), nErr.Error()))
					return nErr
				}
				isProcess = true
			}
		}
	}

	if !isProcess {
		return fmt.Errorf("no monitored address matched for tx: %s", txHash)
	}
	return nil
}

type tonJettonLeg struct {
	from, to, amount, token string
	tsMs                    int
	blockNo                 int64
}

func tonFetchJettonLegsByHash(
	ctx context.Context,
	client NODE_Client.Client,
	chainId uint,
	hash string,
) ([]tonJettonLeg, error) {
	q := url.Values{}
	q.Set("tx_hash", strings.TrimSpace(hash))
	q.Set("limit", "20")
	var resp tonCenterV3SweepActionsResponse
	if err := tonCenterGET(ctx, client, chainId, "/actions", q, &resp); err != nil {
		return nil, err
	}
	out := make([]tonJettonLeg, 0)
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
		from := tonFriendlySweep(act.Details.Sender, resp.AddressBook)
		to := tonFriendlySweep(act.Details.Receiver, resp.AddressBook)
		if from == "" || to == "" {
			continue
		}
		out = append(out, tonJettonLeg{
			from:    from,
			to:      to,
			amount:  utils.CalculateBalance(amountInt, decimals),
			token:   contractName,
			tsMs:    int(act.StartUtime * 1000),
			blockNo: act.TraceMc,
		})
	}
	return out, nil
}

func SweepTonBlockchainPendingBlock(
	ctx context.Context,
	client NODE_Client.Client,
	chainId uint,
	publicKey *[]string,
	retryBlockCount *map[int64]int,
	constantPendingBlock, constantPendingTransaction string,
) {
	defer utils.HandlePanic()

	blockHeight, err := redisq.Pop(ctx, constantPendingBlock)
	if err != nil {
		if redisq.IsEmpty(err) {
			time.Sleep(2 * time.Second)
			return
		}
		global.NODE_LOG.Error(fmt.Sprintf("%s -> %s", constant.GetChainName(chainId), err.Error()))
		time.Sleep(10 * time.Second)
		return
	}

	blockHeightInt, err := strconv.ParseInt(blockHeight, 10, 64)
	if err != nil {
		global.NODE_LOG.Error(fmt.Sprintf("%s -> %s", constant.GetChainName(chainId), err.Error()))
		_ = redisq.Ack(ctx, constantPendingBlock, blockHeight)
		return
	}

	err = SweepTonBlockchainTransactionCore(ctx, client, chainId, publicKey, blockHeightInt, constantPendingTransaction)
	if err != nil {
		global.NODE_LOG.Error(fmt.Sprintf("%s -> %s", constant.GetChainName(chainId), err.Error()))
		retryCount := (*retryBlockCount)[blockHeightInt]
		retryCount++
		if retryCount >= setup.SweepThreshold {
			global.NODE_LOG.Error(fmt.Sprintf("give up block after retries: %d", blockHeightInt))
			if ackErr := redisq.Ack(ctx, constantPendingBlock, blockHeight); ackErr != nil {
				global.NODE_LOG.Error(fmt.Sprintf("%s -> %s", constant.GetChainName(chainId), ackErr.Error()))
				time.Sleep(2 * time.Second)
				return
			}
			delete(*retryBlockCount, blockHeightInt)
			return
		}
		(*retryBlockCount)[blockHeightInt] = retryCount
		_ = redisq.Requeue(ctx, constantPendingBlock, blockHeight)
		time.Sleep(2 * time.Second)
		return
	}

	if err = redisq.Ack(ctx, constantPendingBlock, blockHeight); err != nil {
		global.NODE_LOG.Error(fmt.Sprintf("%s -> %s", constant.GetChainName(chainId), err.Error()))
		time.Sleep(2 * time.Second)
		return
	}
	delete(*retryBlockCount, blockHeightInt)
}

// --- TonCenter helpers ---

func tonFetchMasterchainSeqno(ctx context.Context, client NODE_Client.Client, chainId uint) (int64, error) {
	var info tonCenterV3MasterchainInfo
	if err := tonCenterGET(ctx, client, chainId, "/masterchainInfo", nil, &info); err != nil {
		return 0, err
	}
	if info.Last.Seqno <= 0 {
		return 0, errors.New("invalid masterchain seqno")
	}
	return info.Last.Seqno, nil
}

func tonFetchTransactionsByMasterchainSeqno(
	ctx context.Context,
	client NODE_Client.Client,
	chainId uint,
	seqno int64,
) (tonCenterV3TxPage, error) {
	const pageSize = 1000
	var out tonCenterV3TxPage
	out.AddressBook = make(map[string]tonCenterV3SweepAddr)
	for offset := 0; ; offset += pageSize {
		q := url.Values{}
		q.Set("seqno", strconv.FormatInt(seqno, 10))
		q.Set("limit", strconv.Itoa(pageSize))
		q.Set("offset", strconv.Itoa(offset))
		q.Set("sort", "asc")
		var page tonCenterV3TxPage
		if err := tonCenterGET(ctx, client, chainId, "/transactionsByMasterchainBlock", q, &page); err != nil {
			return out, err
		}
		out.Transactions = append(out.Transactions, page.Transactions...)
		for k, v := range page.AddressBook {
			out.AddressBook[k] = v
		}
		if len(page.Transactions) < pageSize {
			break
		}
	}
	return out, nil
}

func tonFetchTransactionsByHash(
	ctx context.Context,
	client NODE_Client.Client,
	chainId uint,
	hash string,
) (tonCenterV3TxPage, error) {
	q := url.Values{}
	q.Set("hash", strings.TrimSpace(hash))
	q.Set("limit", "20")
	var page tonCenterV3TxPage
	if err := tonCenterGET(ctx, client, chainId, "/transactions", q, &page); err != nil {
		return page, err
	}
	return page, nil
}

func tonCenterGET(
	ctx context.Context,
	client NODE_Client.Client,
	chainId uint,
	path string,
	query url.Values,
	dest any,
) error {
	base := constant.GetTonCenterAPIV3Base(chainId)
	if base == "" {
		return errors.New("not support")
	}
	if query == nil {
		query = url.Values{}
	}
	if key := strings.TrimSpace(global.NODE_CONFIG.Key.ToncenterApiKey); key != "" {
		query.Set("api_key", key)
	}
	httpClient := client
	if len(query) > 0 {
		httpClient.URL = fmt.Sprintf("%s%s?%s", base, path, query.Encode())
	} else {
		httpClient.URL = fmt.Sprintf("%s%s", base, path)
	}
	httpClient.Timeout = 25 * time.Second
	httpClient.Headers = map[string]string{}
	if key := strings.TrimSpace(global.NODE_CONFIG.Key.ToncenterApiKey); key != "" {
		httpClient.Headers["X-API-Key"] = key
	}
	return httpClient.HTTPGet(ctx, dest)
}

func tonBuildWatchSet(keys []string) map[string]struct{} {
	out := make(map[string]struct{}, len(keys))
	for _, k := range keys {
		if c := tonCanonicalAddr(k); c != "" {
			out[c] = struct{}{}
		}
	}
	return out
}

func tonCanonicalAddr(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	a, err := tonParseSweepAddr(raw)
	if err != nil {
		return strings.ToLower(raw)
	}
	return fmt.Sprintf("%d:%s", a.Workchain(), strings.ToLower(hex.EncodeToString(a.Data())))
}

func tonParseSweepAddr(raw string) (*address.Address, error) {
	a, err := address.ParseAddr(raw)
	if err == nil {
		return a, nil
	}
	return address.ParseRawAddr(raw)
}

func tonAddrEqualSweep(a, b string) bool {
	ca, cb := tonCanonicalAddr(a), tonCanonicalAddr(b)
	if ca == "" || cb == "" {
		return false
	}
	return ca == cb
}

func tonSweepTxSuccessful(row tonCenterV3SweepTx) bool {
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

func tonTxTouchesWatch(row tonCenterV3SweepTx, watch map[string]struct{}, book map[string]tonCenterV3SweepAddr) bool {
	check := func(raw string) bool {
		if raw == "" {
			return false
		}
		if _, ok := watch[tonCanonicalAddr(raw)]; ok {
			return true
		}
		if book != nil {
			if entry, ok := book[raw]; ok {
				if _, ok := watch[tonCanonicalAddr(entry.UserFriendly)]; ok {
					return true
				}
			}
		}
		return false
	}

	if row.InMsg != nil {
		if _, _, _, ok := tonSweepMsgLeg(*row.InMsg, book, 9); ok {
			if check(tonStringPtrSweep(row.InMsg.Source)) || check(tonStringPtrSweep(row.InMsg.Destination)) {
				return true
			}
		}
		// Jetton transfer / notify: owner may be account, source, or destination.
		if tonMsgIsJetton(*row.InMsg) && (check(row.Account) || check(tonStringPtrSweep(row.InMsg.Source)) || check(tonStringPtrSweep(row.InMsg.Destination))) {
			return true
		}
	}
	for _, msg := range row.OutMsgs {
		if _, _, _, ok := tonSweepMsgLeg(msg, book, 9); ok {
			if check(tonStringPtrSweep(msg.Source)) || check(tonStringPtrSweep(msg.Destination)) {
				return true
			}
		}
		if tonMsgIsJetton(msg) && (check(tonStringPtrSweep(msg.Source)) || check(tonStringPtrSweep(msg.Destination))) {
			return true
		}
	}
	return false
}

func tonMsgIsJetton(msg tonCenterV3SweepMsg) bool {
	op := strings.ToLower(strings.TrimSpace(msg.Opcode))
	switch op {
	case "0x0f8a7ea5", "0xf8a7ea5", "0x7362d09c":
		return true
	}
	decoded := strings.ToLower(strings.TrimSpace(msg.DecodedOpcode))
	return strings.Contains(decoded, "jetton")
}

func tonSweepMsgLeg(msg tonCenterV3SweepMsg, book map[string]tonCenterV3SweepAddr, decimals int) (from, to, amount string, ok bool) {
	if msg.Bounced != nil && *msg.Bounced {
		return "", "", "", false
	}
	src := tonStringPtrSweep(msg.Source)
	dst := tonStringPtrSweep(msg.Destination)
	if src == "" || dst == "" {
		return "", "", "", false
	}
	valRaw := tonStringPtrSweep(msg.Value)
	amountInt, good := new(big.Int).SetString(strings.TrimSpace(valRaw), 10)
	if !good || amountInt.Sign() <= 0 {
		return "", "", "", false
	}
	return tonFriendlySweep(src, book), tonFriendlySweep(dst, book), utils.CalculateBalance(amountInt, decimals), true
}

func tonFriendlySweep(raw string, book map[string]tonCenterV3SweepAddr) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if book != nil {
		if entry, ok := book[raw]; ok && strings.TrimSpace(entry.UserFriendly) != "" {
			return strings.TrimSpace(entry.UserFriendly)
		}
	}
	a, err := tonParseSweepAddr(raw)
	if err != nil {
		return raw
	}
	return a.String()
}

func tonStringPtrSweep(p *string) string {
	if p == nil {
		return ""
	}
	return strings.TrimSpace(*p)
}

func tonPreferHashHex(requestHash, apiHash string) string {
	if h, ok := tonHashToHexSweep(requestHash); ok {
		return h
	}
	if h, ok := tonHashToHexSweep(apiHash); ok {
		return h
	}
	if strings.TrimSpace(requestHash) != "" {
		return strings.TrimSpace(requestHash)
	}
	return strings.TrimSpace(apiHash)
}

func tonHashToHexSweep(h string) (string, bool) {
	h = strings.TrimSpace(h)
	if h == "" {
		return "", false
	}
	if strings.HasPrefix(strings.ToLower(h), "0x") {
		h = h[2:]
	}
	if b, err := hex.DecodeString(h); err == nil && len(b) == 32 {
		return strings.ToLower(hex.EncodeToString(b)), true
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if b, err := enc.DecodeString(h); err == nil && len(b) == 32 {
			return strings.ToLower(hex.EncodeToString(b)), true
		}
	}
	return "", false
}
