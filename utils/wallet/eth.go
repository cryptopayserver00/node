package wallet

import (
	"context"
	"crypto/ecdsa"
	"errors"
	"fmt"
	"math/big"
	"node/global"
	"node/global/constant"
	sweepUtils "node/sweep/utils"
	"node/sweep/utils/erc20"
	"node/utils"
	"strings"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
)

var (
	Transfer     = "transfer"
	TransferFrom = "transferFrom"
	Name         = "name"
	Symbol       = "symbol"
	Decimals     = "decimals"
	TotalSupply  = "totalSupply"
	BalanceOf    = "balanceOf"
	Approve      = "approve"

	CreateNewContract = "createNewContract"
	Withdraw          = "withdraw"

	knownMethods = map[string]string{
		"0xa9059cbb": Transfer,
		"0x23b872dd": TransferFrom,

		"0x694e974c": CreateNewContract,
	}
)

func GenerateEthereumWallet() (string, string, error) {
	privateKey, err := crypto.GenerateKey()
	if err != nil {
		return "", "", err
	}

	privateKeyBytes := crypto.FromECDSA(privateKey)
	pKey := hexutil.Encode(privateKeyBytes)[2:]

	publicKey := privateKey.Public()
	publicKeyECDSA, ok := publicKey.(*ecdsa.PublicKey)
	if !ok {
		return "", "", errors.New("error casting public key to ECDSA")
	}

	address := crypto.PubkeyToAddress(*publicKeyECDSA).Hex()

	return pKey, address, nil
}

func CallEthTransfer(ctx context.Context, chainId uint, rpc, fromPri, fromPub, toAddress string, value *big.Int, gasLimit uint64) (hash string, err error) {
	var data []byte
	hash, err = CallWalletTransactionCore(ctx, chainId, rpc, fromPri, fromPub, toAddress, value, data, gasLimit)
	if err != nil {
		return "", err
	}

	return hash, nil
}

func CallTokenTransfer(ctx context.Context, chainId uint, rpc, fromPri, fromPub, toAddress, tokenAddress string, tokenValue *big.Int, gasLimit uint64) (hash string, err error) {
	var value = big.NewInt(0)

	data, err := erc20.ERC20ABI.Pack(Transfer, common.HexToAddress(toAddress), tokenValue)
	if err != nil {
		return "", err
	}

	hash, err = CallWalletTransactionCore(ctx, chainId, rpc, fromPri, fromPub, tokenAddress, value, data, gasLimit)
	if err != nil {
		return "", err
	}

	return hash, nil
}

func CallTokenName(ctx context.Context, rpc, tokenAddress string) (result any, err error) {
	result, err = CallContractCore(ctx, rpc, tokenAddress, Name)
	if err != nil {
		return nil, err
	}

	return
}

func CallTokenSymbol(ctx context.Context, rpc, tokenAddress string) (result any, err error) {
	result, err = CallContractCore(ctx, rpc, tokenAddress, Symbol)
	if err != nil {
		return nil, err
	}
	return
}

func CallTokenDecimals(ctx context.Context, rpc, tokenAddress string) (result any, err error) {
	result, err = CallContractCore(ctx, rpc, tokenAddress, Decimals)
	if err != nil {
		return nil, err
	}
	return
}

func CallTokenBalanceOf(ctx context.Context, rpc, fromPub, tokenAddress string) (balance *big.Int, err error) {
	result, err := CallContractCore(ctx, rpc, tokenAddress, BalanceOf, common.HexToAddress(fromPub))
	if err != nil {
		return nil, err
	}

	return result["balance"].(*big.Int), nil
}

func GetTransactionSenderFromTx(tx *types.Transaction) (string, error) {
	from, err := types.Sender(types.LatestSignerForChainID(tx.ChainId()), tx)
	return from.String(), err
}

// evmRPCCandidates returns ordered RPC URLs for transfers: pool pick first,
// then remaining configured endpoints, then Alchemy as last resort.
func evmRPCCandidates(chainId uint) []string {
	seen := make(map[string]struct{})
	var out []string
	add := func(u string) {
		u = strings.TrimSpace(u)
		if u == "" {
			return
		}
		if _, ok := seen[u]; ok {
			return
		}
		seen[u] = struct{}{}
		out = append(out, u)
	}
	add(constant.GetRPCUrlByChainId(chainId))
	for _, u := range constant.GetAllRPCUrlByChainId(chainId) {
		add(u)
	}
	add(constant.GetAlchemyRPCUrlByChainId(chainId))
	return out
}

func isNonRetriableEvmTransferErr(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "insufficient") ||
		strings.Contains(msg, "contract address not found") ||
		strings.Contains(msg, "transaction failed on-chain") ||
		strings.Contains(msg, "chain not support")
}

func SendEthTransfer(ctx context.Context, chainId uint, pri, pub, toAddress string, sendVal string) (hash string, err error) {
	rpcs := evmRPCCandidates(chainId)
	if len(rpcs) == 0 {
		return "", errors.New("chain not support")
	}

	const decimals = 18

	sendValue, err := utils.FormatToOriginalValue(sendVal, decimals)
	if err != nil {
		global.NODE_LOG.Error(fmt.Sprintf("%s -> %s", constant.GetChainName(chainId), err.Error()))
		return "", err
	}

	var lastErr error
	for _, rpc := range rpcs {
		bal, balErr := GetEthBalanceByAddress(ctx, rpc, pub)
		if balErr != nil {
			constant.ReportRPCFailure(chainId, rpc)
			lastErr = balErr
			global.NODE_LOG.Error(fmt.Sprintf("evm rpc balance failed chain=%d rpc=%s: %v", chainId, rpc, balErr))
			continue
		}
		constant.ReportRPCSuccess(chainId, rpc)
		if bal != nil && bal.Cmp(sendValue) < 0 {
			return "", fmt.Errorf(
				"faucet wallet insufficient native balance on chain %d (need %s, have %s)",
				chainId, sendVal, utils.CalculateBalance(bal, decimals),
			)
		}

		// gasLimit=0 → CallWalletTransactionCore estimates (Glamsterdam: new accounts need ~204600).
		hash, err = CallEthTransfer(ctx, chainId, rpc, pri, pub, toAddress, sendValue, 0)
		if err == nil {
			constant.ReportRPCSuccess(chainId, rpc)
			return hash, nil
		}
		constant.ReportRPCFailure(chainId, rpc)
		lastErr = err
		global.NODE_LOG.Error(fmt.Sprintf("evm native transfer failed chain=%d rpc=%s: %v", chainId, rpc, err))
		if isNonRetriableEvmTransferErr(err) {
			return "", err
		}
	}
	if lastErr != nil {
		return "", lastErr
	}
	return "", errors.New("no rpc available")
}

func SendEthTokenTransfer(ctx context.Context, chainId uint, pri, pub, toAddress, coin string, sendVal string) (hash string, err error) {
	rpcs := evmRPCCandidates(chainId)
	if len(rpcs) == 0 {
		return "", errors.New("chain not support")
	}

	isSupport, _, contractAddress, decimals := sweepUtils.GetContractInfoByChainIdAndSymbol(chainId, coin)
	if !isSupport {
		return "", errors.New("contract address not found")
	}

	sendValue, err := utils.FormatToOriginalValue(sendVal, decimals)
	if err != nil {
		global.NODE_LOG.Error(fmt.Sprintf("%s -> %s", constant.GetChainName(chainId), err.Error()))
		return "", err
	}

	var lastErr error
	for _, rpc := range rpcs {
		bal, balErr := CallTokenBalanceOf(ctx, rpc, pub, contractAddress)
		if balErr != nil {
			constant.ReportRPCFailure(chainId, rpc)
			lastErr = balErr
			global.NODE_LOG.Error(fmt.Sprintf("evm rpc token balance failed chain=%d rpc=%s: %v", chainId, rpc, balErr))
			continue
		}
		constant.ReportRPCSuccess(chainId, rpc)
		if bal != nil && bal.Cmp(sendValue) < 0 {
			return "", fmt.Errorf(
				"faucet wallet insufficient %s balance on chain %d (need %s, have %s)",
				coin, chainId, sendVal, utils.CalculateBalance(bal, decimals),
			)
		}

		// gasLimit=0 → core estimates with buffer / token floor.
		hash, err = CallTokenTransfer(ctx, chainId, rpc, pri, pub, toAddress, contractAddress, sendValue, 0)
		if err == nil {
			constant.ReportRPCSuccess(chainId, rpc)
			return hash, nil
		}
		constant.ReportRPCFailure(chainId, rpc)
		lastErr = err
		global.NODE_LOG.Error(fmt.Sprintf("evm token transfer failed chain=%d rpc=%s: %v", chainId, rpc, err))
		if isNonRetriableEvmTransferErr(err) {
			return "", err
		}
	}
	if lastErr != nil {
		return "", lastErr
	}
	return "", errors.New("no rpc available")
}
