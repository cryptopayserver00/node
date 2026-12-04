package chains

import (
	"node/global"
	"node/global/constant"
)

// ChainInfo is a configured sweep target (may still be inactive if open-sweep-block is false).
type ChainInfo struct {
	ChainId     uint
	Name        string
	NetworkName string
}

// Configured returns adapters that would run for the current sweep-mainnet mode.
// It mirrors adapter.EnabledAdapters selection without importing runners (avoids import cycles).
func Configured() []ChainInfo {
	cfg := global.NODE_CONFIG.Blockchain
	mainnetMode := cfg.SweepMainnet
	out := make([]ChainInfo, 0, 16)

	addEVM := func(enabled bool, name string, mainID, testID uint) {
		if !enabled {
			return
		}
		id := mainID
		if !mainnetMode {
			if testID == 0 {
				return
			}
			id = testID
		}
		out = append(out, ChainInfo{
			ChainId:     id,
			Name:        name,
			NetworkName: constant.GetChainName(id),
		})
	}

	addEVM(cfg.Ethereum, "ethereum", constant.ETH_MAINNET, constant.ETH_SEPOLIA)
	addEVM(cfg.Bsc, "bsc", constant.BSC_MAINNET, constant.BSC_TESTNET)
	addEVM(cfg.Op, "optimism", constant.OP_MAINNET, constant.OP_SEPOLIA)
	addEVM(cfg.ArbitrumOne, "arbitrum", constant.ARBITRUM_ONE, constant.ARBITRUM_SEPOLIA)
	if cfg.ArbitrumNova && mainnetMode {
		out = append(out, ChainInfo{
			ChainId:     constant.ARBITRUM_NOVA,
			Name:        "arbitrum-nova",
			NetworkName: constant.GetChainName(constant.ARBITRUM_NOVA),
		})
	}
	addEVM(cfg.Pol, "polygon", constant.POL_MAINNET, constant.POL_TESTNET)
	addEVM(cfg.Avax, "avalanche", constant.AVAX_MAINNET, constant.AVAX_TESTNET)
	addEVM(cfg.Base, "base", constant.BASE_MAINNET, constant.BASE_SEPOLIA)

	addNamed := func(enabled bool, name string, mainID, testID uint) {
		if !enabled {
			return
		}
		id := mainID
		if !mainnetMode {
			id = testID
		}
		out = append(out, ChainInfo{
			ChainId:     id,
			Name:        name,
			NetworkName: constant.GetChainName(id),
		})
	}

	addNamed(cfg.Bitcoin, "bitcoin", constant.BTC_MAINNET, constant.BTC_TESTNET)
	addNamed(cfg.Litecoin, "litecoin", constant.LTC_MAINNET, constant.LTC_TESTNET)
	addNamed(cfg.Bch, "bitcoincash", constant.BCH_MAINNET, constant.BCH_TESTNET)
	addNamed(cfg.Tron, "tron", constant.TRON_MAINNET, constant.TRON_NILE)
	addNamed(cfg.Solana, "solana", constant.SOL_MAINNET, constant.SOL_DEVNET)
	addNamed(cfg.Ton, "ton", constant.TON_MAINNET, constant.TON_TESTNET)
	addNamed(cfg.Xrp, "xrp", constant.XRP_MAINNET, constant.XRP_TESTNET)

	return out
}
