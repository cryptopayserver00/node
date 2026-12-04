package service

import (
	"node/global"
	"node/sweep/chains"
)

// SweepChainStatus describes one chain adapter that would run when sweep is open.
type SweepChainStatus struct {
	ChainId     uint   `json:"chain_id"`
	Name        string `json:"name"`
	NetworkName string `json:"network_name"`
	Enabled     bool   `json:"enabled"`
}

// SweepStatus is the operational view of block-scan / payment monitoring.
type SweepStatus struct {
	OpenSweepBlock  bool               `json:"open_sweep_block"`
	SweepMainnet    bool               `json:"sweep_mainnet"`
	EnabledChainIds []uint             `json:"enabled_chain_ids"`
	Chains          []SweepChainStatus `json:"chains"`
}

// GetSweepStatus reports which chains are actively monitored for deposits.
// A chain is enabled only when open-sweep-block is on AND its adapter is configured
// for the current sweep-mainnet mode.
func (n *NService) GetSweepStatus() SweepStatus {
	cfg := global.NODE_CONFIG.Blockchain
	status := SweepStatus{
		OpenSweepBlock:  cfg.OpenSweepBlock,
		SweepMainnet:    cfg.SweepMainnet,
		EnabledChainIds: make([]uint, 0),
		Chains:          make([]SweepChainStatus, 0),
	}

	for _, a := range chains.Configured() {
		enabled := cfg.OpenSweepBlock
		status.Chains = append(status.Chains, SweepChainStatus{
			ChainId:     a.ChainId,
			Name:        a.Name,
			NetworkName: a.NetworkName,
			Enabled:     enabled,
		})
		if enabled {
			status.EnabledChainIds = append(status.EnabledChainIds, a.ChainId)
		}
	}

	return status
}

// IsChainSweepEnabled reports whether incoming payments on chainId are monitored.
func (n *NService) IsChainSweepEnabled(chainId uint) bool {
	if chainId == 0 || !global.NODE_CONFIG.Blockchain.OpenSweepBlock {
		return false
	}
	for _, a := range chains.Configured() {
		if a.ChainId == chainId {
			return true
		}
	}
	return false
}
