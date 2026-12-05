package constant

import (
	"math/rand/v2"
	"node/global"
	"strings"
)

var (
	TrongridMainnetAPI = "https://api.trongrid.io"
	TrongridNileAPI    = "https://nile.trongrid.io"

	BlockStreamMainnetAPI = "https://blockstream.info/api"
	BlockStreamTestnetAPI = "https://blockstream.info/testnet/api"

	BlockStreamWebsiteTxMainnetUrl = "https://blockstream.info/tx"
	BlockStreamWebsiteTxTestnetUrl = "https://blockstream.info/testnet/tx"

	LtcSochainMainnetUrl = "https://sochain.com/tx/LTC"
	LtcSochainTestnetUrl = "https://sochain.com/tx/LTCTEST"

	BscscanMainnetAPI = "https://api.bscscan.com"
	BscscanTestnetAPI = "https://api-testnet.bscscan.com"

	TonMainnetAPI = "https://ton.org/global.config.json"
	TonTestnetAPI = "https://ton.org/testnet-global.config.json"

	XRPWsMainnetAPI = "https://xrplcluster.com"
	XRPWsTestnetAPI = "https://s.altnet.rippletest.net:51234"
)

func GetBscScanUrlByNetwork(network uint) string {
	switch network {
	case BSC_MAINNET:
		return BscscanMainnetAPI
	case BSC_TESTNET:
		return BscscanTestnetAPI
	default:
		panic("not support")
	}
}

func GetHttpUrlByNetwork(network uint) string {
	switch network {
	case TRON_MAINNET:
		return TrongridMainnetAPI
	case TRON_NILE:
		return TrongridNileAPI
	case TON_MAINNET:
		return TonMainnetAPI
	case TON_TESTNET:
		return TonTestnetAPI
	default:
		panic("not support")
	}
}

func GetBlcokStreamHttpUrlByNetwork(network uint) string {
	switch network {
	case BTC_MAINNET:
		return BlockStreamMainnetAPI
	case BTC_TESTNET:
		return BlockStreamTestnetAPI
	default:
		panic("not support")
	}
}

func GetBlockStreamWebsiteTxUrlByNetwork(network uint) string {
	switch network {
	case BTC_MAINNET:
		return BlockStreamWebsiteTxMainnetUrl
	case BTC_TESTNET:
		return BlockStreamWebsiteTxTestnetUrl
	default:
		panic("not support")
	}
}

func GetSochainTxUrlByNetwork(network uint) string {
	switch network {
	case LTC_MAINNET:
		return LtcSochainMainnetUrl
	case LTC_TESTNET:
		return LtcSochainTestnetUrl
	default:
		panic("not support")
	}
}

func GetRandomHTTPKeyByNetwork(network uint) string {
	keys := GetAllHTTPKeyByNetwork(network)
	if len(keys) == 0 {
		panic("not support")
	}
	return keys[rand.IntN(len(keys))]
}

func GetAllHTTPKeyByNetwork(network uint) []string {
	switch network {
	case TRON_MAINNET:
		return strings.Split(global.NODE_CONFIG.Key.TrongridMainnetKey, ",")
	case TRON_NILE:
		return strings.Split(global.NODE_CONFIG.Key.TrongridNileKey, ",")
	default:
		panic("not support")
	}
}

func TronGetBlockByNetwork(network uint) string {
	switch network {
	case TRON_MAINNET:
		return TrongridMainnetAPI + "/walletsolidity/getblock"
	case TRON_NILE:
		return TrongridNileAPI + "/walletsolidity/getblock"
	default:
		panic("not support")
	}
}

func TronGetBlockByNumByNetwork(network uint) string {
	switch network {
	case TRON_MAINNET:
		return TrongridMainnetAPI + "/walletsolidity/getblockbynum"
	case TRON_NILE:
		return TrongridNileAPI + "/walletsolidity/getblockbynum"
	default:
		panic("not support")
	}
}

func TronGetTxByIdByNetwork(network uint) string {
	switch network {
	case TRON_MAINNET:
		return TrongridMainnetAPI + "/walletsolidity/gettransactionbyid"
	case TRON_NILE:
		return TrongridNileAPI + "/walletsolidity/gettransactionbyid"
	default:
		panic("not support")
	}
}

// TronGetTxInfoByIdByNetwork returns tx receipt/info including blockNumber.
// gettransactionbyid alone often omits blockNumber.
func TronGetTxInfoByIdByNetwork(network uint) string {
	switch network {
	case TRON_MAINNET:
		return TrongridMainnetAPI + "/walletsolidity/gettransactioninfobyid"
	case TRON_NILE:
		return TrongridNileAPI + "/walletsolidity/gettransactioninfobyid"
	default:
		panic("not support")
	}
}

func TronValidateAddressByNetwork(network uint) string {
	switch network {
	case TRON_MAINNET:
		return TrongridMainnetAPI + "/wallet/validateaddress"
	case TRON_NILE:
		return TrongridNileAPI + "/wallet/validateaddress"
	default:
		panic("not support")
	}
}

func TronValidateContractAddressByNetwork(network uint) string {
	switch network {
	case TRON_MAINNET:
		return TrongridMainnetAPI + "/wallet/getcontract"
	case TRON_NILE:
		return TrongridNileAPI + "/wallet/getcontract"
	default:
		panic("not support")
	}
}

func XrpWsByNetwork(network uint) string {
	switch network {
	case XRP_MAINNET:
		return XRPWsMainnetAPI
	case XRP_TESTNET:
		return XRPWsTestnetAPI
	default:
		panic("not support")
	}
}
