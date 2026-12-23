package request

type StoreUserWallet struct {
	Address         string `json:"address" form:"address" binding:"required"`
	ChainId         uint   `json:"chain_id" form:"chain_id" binding:"required"`
	Source          string `json:"source" form:"source"`
	AccountRef      string `json:"account_ref" form:"account_ref"`
	WatchFromHeight int64  `json:"watch_from_height" form:"watch_from_height"`
}

type UpsertAssetRequest struct {
	ChainId  uint   `json:"chain_id" form:"chain_id" binding:"required"`
	Contract string `json:"contract" form:"contract"`
	Symbol   string `json:"symbol" form:"symbol" binding:"required"`
	Decimals int    `json:"decimals" form:"decimals" binding:"required"`
	Standard string `json:"standard" form:"standard"`
	IsNative bool   `json:"is_native" form:"is_native"`
	Enabled  *bool  `json:"enabled" form:"enabled"`
}

type ListAssetsRequest struct {
	ChainId uint `json:"chain_id" form:"chain_id"`
}

type SetAssetEnabledRequest struct {
	ChainId  uint   `json:"chain_id" form:"chain_id" binding:"required"`
	Contract string `json:"contract" form:"contract"`
	Enabled  bool   `json:"enabled" form:"enabled"`
}

type BulkStoreUserWallet struct {
	BulkStorage []StoreUserWallet `json:"bulk_storage" form:"bulk_storage" binding:"required"`
}

type ListWalletAddressesRequest struct {
	ChainId    uint   `json:"chain_id" form:"chain_id"`
	Address    string `json:"address" form:"address"`
	Source     string `json:"source" form:"source"`
	AccountRef string `json:"account_ref" form:"account_ref"`
	Status     int    `json:"status" form:"status"` // 0=all, 1=watching, 2=unwatched
	Page       int    `json:"page" form:"page"`
	PageSize   int    `json:"page_size" form:"page_size"`
}

type SetWalletAddressStatusRequest struct {
	ID      uint   `json:"id" form:"id"`
	ChainId uint   `json:"chain_id" form:"chain_id"`
	Address string `json:"address" form:"address"`
	Status  int    `json:"status" form:"status" binding:"required"` // 1=watching, 2=unwatched
}

type DeleteWalletAddressRequest struct {
	ID      uint   `json:"id" form:"id"`
	ChainId uint   `json:"chain_id" form:"chain_id"`
	Address string `json:"address" form:"address"`
}

type GetNetworkInfo struct {
	ChainId uint `json:"chain_id" form:"chain_id" binding:"required"`
}

type StoreChainContract struct {
	ChainId  uint   `json:"chain_id" form:"chain_id" binding:"required"`
	Symbol   string `json:"symbol" form:"symbol" binding:"required"`
	Decimals int    `json:"decimals" form:"decimals" binding:"required"`
	Contract string `json:"contract" form:"contract" binding:"required"`
}

type BulkStoreChainContract struct {
	BulkStorage []StoreChainContract `json:"bulk_storage" form:"bulk_storage" binding:"required"`
}

type TransactionByChainAndHash struct {
	ChainId uint   `json:"chain_id" form:"chain_id" binding:"required"`
	Hash    string `json:"hash" form:"hash" binding:"required"`
}

type TransactionsByChainAndAddress struct {
	ChainIds  string `json:"chainids" form:"chainids"`
	Addresses string `json:"addresses" form:"addresses"`
	Page      int    `json:"page" form:"page"`
	PageSize  int    `json:"pageSize" form:"page_size"`
}

type SendMessageToTelegram struct {
	AuthKey string `json:"auth_key" form:"auth_key" binding:"required"`
	Message string `json:"message" form:"message" binding:"required"`
}

type RevokeTelegramKey struct {
	AuthKey string `json:"auth_key" form:"auth_key" binding:"required"`
}

// GetChainTransactions 通用「按地址查交易」请求（EVM 及同类链）。
type GetChainTransactions struct {
	ChainId uint   `json:"chain_id" form:"chain_id" binding:"required"`
	Address string `json:"address" form:"address" binding:"required"`
	Asset   string `json:"asset" form:"asset"`
}

type GetEthTransactions = GetChainTransactions
type GetBscTransactions = GetChainTransactions
type GetXrpTransactions = GetChainTransactions
type GetBchTransactions = GetChainTransactions
type GetArbTransactions = GetChainTransactions
type GetArbNovaTransactions = GetChainTransactions
type GetAvaxTransactions = GetChainTransactions
type GetPolTransactions = GetChainTransactions
type GetBaseTransactions = GetChainTransactions
type GetOpTransactions = GetChainTransactions

// eth
type GetEthPendingTransaction struct {
	ChainId uint   `json:"chain_id" form:"chain_id" binding:"required"`
	Hash    string `json:"hash" form:"hash" binding:"required"`
}

// GetBalance is the unified multi-chain address balance query.
type GetBalance struct {
	ChainId uint   `json:"chain_id" form:"chain_id" binding:"required"`
	Address string `json:"address" form:"address" binding:"required"`
	Coin    string `json:"coin" form:"coin" binding:"required"`
}

// btc
type GetBtcBalance struct {
	ChainId uint   `json:"chain_id" form:"chain_id" binding:"required"`
	Address string `json:"address" form:"address" binding:"required"`
}

type GetBtcFeeRate struct {
	ChainId uint `json:"chain_id" form:"chain_id" binding:"required"`
}

type GetBtcAddressUtxo struct {
	ChainId uint   `json:"chain_id" form:"chain_id" binding:"required"`
	Address string `json:"address" form:"address" binding:"required"`
}

type PostBtcBroadcast struct {
	ChainId uint   `json:"chain_id" form:"chain_id" binding:"required"`
	TxData  string `json:"tx_data" form:"tx_data" binding:"required"`
}

type GetBtcTransactions struct {
	ChainId uint   `json:"chain_id" form:"chain_id" binding:"required"`
	Address string `json:"address" form:"address" binding:"required"`
}

type GetBtcTransactionDetail struct {
	ChainId uint   `json:"chain_id" form:"chain_id" binding:"required"`
	Hash    string `json:"hash" form:"hash" binding:"required"`
}

// ltc
type GetLtcBalance struct {
	ChainId uint   `json:"chain_id" form:"chain_id" binding:"required"`
	Address string `json:"address" form:"address" binding:"required"`
}

type GetLtcFeeRate struct {
	ChainId uint `json:"chain_id" form:"chain_id" binding:"required"`
}

type PostLtcBroadcast struct {
	ChainId uint   `json:"chain_id" form:"chain_id" binding:"required"`
	TxData  string `json:"tx_data" form:"tx_data" binding:"required"`
}

type GetLtcTransactions struct {
	ChainId uint   `json:"chain_id" form:"chain_id" binding:"required"`
	Address string `json:"address" form:"address" binding:"required"`
}

type GetLtcTxByHash struct {
	ChainId uint   `json:"chain_id" form:"chain_id" binding:"required"`
	Hash    string `json:"hash" form:"hash" binding:"required"`
}

type GetLtcAddressUtxo struct {
	ChainId uint   `json:"chain_id" form:"chain_id" binding:"required"`
	Address string `json:"address" form:"address" binding:"required"`
}

type GetTronTransactions struct {
	ChainId uint   `json:"chain_id" form:"chain_id" binding:"required"`
	Address string `json:"address" form:"address" binding:"required"`
}

type GetTrxTransactions struct {
	ChainId uint   `json:"chain_id" form:"chain_id" binding:"required"`
	Address string `json:"address" form:"address" binding:"required"`
}

type GetTrc20Transactions struct {
	ChainId         uint   `json:"chain_id" form:"chain_id" binding:"required"`
	Address         string `json:"address" form:"address" binding:"required"`
	ContractAddress string `json:"contract_address" form:"contract_address" binding:"required"`
}

type GetSolanaTransactions struct {
	ChainId uint   `json:"chain_id" form:"chain_id" binding:"required"`
	Address string `json:"address" form:"address" binding:"required"`
}

type GetSolTransactions struct {
	ChainId uint   `json:"chain_id" form:"chain_id" binding:"required"`
	Address string `json:"address" form:"address" binding:"required"`
}

type GetSplTransactions struct {
	ChainId         uint   `json:"chain_id" form:"chain_id" binding:"required"`
	Address         string `json:"address" form:"address" binding:"required"`
	ContractAddress string `json:"contract_address" form:"contract_address" binding:"required"`
}

type GetTonTransactions struct {
	ChainId uint   `json:"chain_id" form:"chain_id" binding:"required"`
	Address string `json:"address" form:"address" binding:"required"`
	Asset   string `json:"asset" form:"asset"`
}

type GetTonCoinTransactions struct {
	ChainId uint   `json:"chain_id" form:"chain_id" binding:"required"`
	Address string `json:"address" form:"address" binding:"required"`
}

type GetTon20Transactions struct {
	ChainId         uint   `json:"chain_id" form:"chain_id" binding:"required"`
	Address         string `json:"address" form:"address" binding:"required"`
	ContractAddress string `json:"contract_address" form:"contract_address" binding:"required"`
}

type GetFreeCoin struct {
	ChainId uint   `json:"chain_id" form:"chain_id" binding:"required"`
	Address string `json:"address" form:"address" binding:"required"`
	Coin    string `json:"coin" form:"coin" binding:"required"`
	Amount  string `json:"amount" form:"amount"`
}
