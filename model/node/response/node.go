package response

import (
	"node/model"
	"time"
)

// type NetworkInfo struct {
// 	TatumUrl    string `json:"tatum_url"`
// 	TatumKey    string `json:"tatum_key"`
// 	ChainId     uint   `json:"chain_id"`
// 	RPCUrl      string `json:"rpc_url"`
// 	HTTPUrl     string `json:"http_url"`
// 	HTTPKey     string `json:"http_key"`
// }

type NetworkInfo struct {
	ChainId     uint   `json:"chain_id"`
	LatestBlock string `json:"latest_block"`
	CacheBlock  string `json:"cache_block"`
	SweepBlock  string `json:"sweep_block"`
}

type StoreUserWallet struct {
	Address string `json:"address" `
	ChainId uint   `json:"chain_id"`
}

type BulkStoreUserWalletResponse struct {
	BulkStorage []StoreUserWallet `json:"bulk_storage"`
}

type StoreChainContract struct {
	Contract string `json:"contract" `
	ChainId  uint   `json:"chain_id"`
}

type BulkStoreChainContractResponse struct {
	BulkStorage []StoreChainContract `json:"bulk_storage"`
}

type OwnListResponse struct {
	Transactions []model.OwnTransaction `json:"transactions"`
	Total        int64                  `json:"total"`
	Page         int                    `json:"page"`
	PageSize     int                    `json:"pageSize"`
}

// WalletAddressItem exposes the fields NODE_MODEL hides from JSON (id, status, timestamps)
// for the admin address-management endpoints.
type WalletAddressItem struct {
	ID              uint      `json:"id"`
	Address         string    `json:"address"`
	ChainId         uint      `json:"chain_id"`
	NetworkName     string    `json:"network_name"`
	Source          string    `json:"source"`
	AccountRef      string    `json:"account_ref"`
	WatchFromHeight int64     `json:"watch_from_height"`
	Status          int       `json:"status"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

func NewWalletAddressItem(w model.Wallet) WalletAddressItem {
	return WalletAddressItem{
		ID:              w.ID,
		Address:         w.Address,
		ChainId:         w.ChainId,
		NetworkName:     w.NetworkName,
		Source:          w.Source,
		AccountRef:      w.AccountRef,
		WatchFromHeight: w.WatchFromHeight,
		Status:          w.Status,
		CreatedAt:       w.CreatedAt,
		UpdatedAt:       w.UpdatedAt,
	}
}

type WalletAddressListResponse struct {
	Wallets  []WalletAddressItem `json:"wallets"`
	Total    int64               `json:"total"`
	Page     int                 `json:"page"`
	PageSize int                 `json:"page_size"`
}

type FreeCoinResponse struct {
	ChainId uint   `json:"chain_id"`
	Hash    string `json:"hash"`
}

// TransferByHash is one transfer leg of a tx, aligned with deshop BlockchainResponse
// for TransactionPasteTxId matching.
type TransferByHash struct {
	Hash           string `json:"hash"`
	FromAddress    string `json:"from_address"`
	ToAddress      string `json:"to_address"`
	Token          string `json:"token"`
	ChainId        uint   `json:"chain_id"`
	Amount         string `json:"amount"`
	BlockTimestamp int    `json:"block_timestamp"`
}
