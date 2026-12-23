package service

import (
	"context"
	"errors"
	"fmt"
	"node/global"
	"node/global/constant"
	"node/model"
	"node/model/common"
	"node/model/node/request"
	"node/model/node/response"
	"node/sweep/setup"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
)

func (n *NService) BulkStorageUserWallets(c *gin.Context, wallets request.BulkStoreUserWallet) (resp response.BulkStoreUserWalletResponse, err error) {
	ctx := c.Request.Context()

	if len(wallets.BulkStorage) == 0 {
		return resp, nil
	}

	pendingRedis := make([]request.StoreUserWallet, 0, len(wallets.BulkStorage))

	err = global.NODE_DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for _, v := range wallets.BulkStorage {
			_, saveErr := n.saveWalletDB(tx, v.ChainId, v.Address, v.Source, v.AccountRef, v.WatchFromHeight)
			if saveErr != nil {
				global.NODE_LOG.Error(fmt.Sprintf(
					"BulkStorageUserWallets saveWallet failed, chainId=%d, address=%s, err=%v",
					v.ChainId, v.Address, saveErr,
				))
				return fmt.Errorf("chain_id=%d address=%s: %w", v.ChainId, v.Address, saveErr)
			}
			pendingRedis = append(pendingRedis, v)
		}
		return nil
	})

	if err != nil {
		return resp, errors.New("some wallets failed to store")
	}

	for _, v := range pendingRedis {
		if redisErr := setup.SavePublicKeyToRedis(ctx, v.ChainId, v.Address); redisErr != nil {
			global.NODE_LOG.Error(fmt.Sprintf(
				"BulkStorageUserWallets redis sync failed, chainId=%d, address=%s, err=%v",
				v.ChainId, v.Address, redisErr,
			))
			return resp, errors.New("wallets stored but redis sync failed")
		}
	}

	return resp, nil
}

func (n *NService) StoreUserWallet(c *gin.Context, wallet request.StoreUserWallet) (err error) {
	ctx := c.Request.Context()
	return n.saveWallet(ctx, global.NODE_DB.WithContext(ctx), wallet.ChainId, wallet.Address, wallet.Source, wallet.AccountRef, wallet.WatchFromHeight)
}

func (n *NService) HasWalletByChainIdAndAddress(ctx context.Context, chainId uint, address string) (hasWallet bool, err error) {
	return n.hasWallet(global.NODE_DB.WithContext(ctx), chainId, address)
}

func (n *NService) hasWallet(tx *gorm.DB, chainId uint, address string) (bool, error) {
	var count int64
	err := tx.Model(&model.Wallet{}).Where("chain_id = ? AND address = ?", chainId, address).Count(&count).Error
	if err != nil {
		return false, err
	}
	return count > 0, nil
}

// saveWalletDB 只写库，返回是否新插入。已存在时会更新 source / account_ref / watch_from_height。
func (n *NService) saveWalletDB(tx *gorm.DB, chainId uint, address, source, accountRef string, watchFromHeight int64) (created bool, err error) {
	if !constant.IsNetworkSupport(chainId) {
		return false, errors.New("do not support the network")
	}

	if !constant.IsAddressSupport(chainId, address) {
		return false, fmt.Errorf("do not support wallet address: id: %d, address: %s", chainId, address)
	}

	normalizedSource := strings.ToLower(strings.TrimSpace(source))

	var existing model.Wallet
	findErr := tx.Where("chain_id = ? AND address = ?", chainId, address).Take(&existing).Error
	if findErr == nil {
		updates := map[string]any{}
		if existing.Status != 1 {
			updates["status"] = 1
		}
		if normalizedSource != "" {
			updates["source"] = normalizedSource
		}
		if accountRef != "" {
			updates["account_ref"] = accountRef
		}
		if watchFromHeight > 0 {
			updates["watch_from_height"] = watchFromHeight
		}
		if len(updates) > 0 {
			if err = tx.Model(&existing).Updates(updates).Error; err != nil {
				return false, err
			}
		}
		return false, nil
	}
	if !errors.Is(findErr, gorm.ErrRecordNotFound) {
		return false, findErr
	}

	saveWallet := model.Wallet{
		Address:         address,
		ChainId:         chainId,
		NetworkName:     constant.GetChainName(chainId),
		Source:          normalizedSource,
		AccountRef:      accountRef,
		WatchFromHeight: watchFromHeight,
		NODE_MODEL:      common.NODE_MODEL{Status: 1},
	}
	if err = tx.Create(&saveWallet).Error; err != nil {
		if isDuplicateKeyErr(err) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

func (n *NService) saveWallet(ctx context.Context, tx *gorm.DB, chainId uint, address, source, accountRef string, watchFromHeight int64) (err error) {
	_, err = n.saveWalletDB(tx, chainId, address, source, accountRef, watchFromHeight)
	if err != nil {
		return err
	}
	return setup.SavePublicKeyToRedis(ctx, chainId, address)
}

func isDuplicateKeyErr(err error) bool {
	var mysqlErr *mysql.MySQLError
	if errors.As(err, &mysqlErr) {
		return mysqlErr.Number == 1062
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "duplicate") || strings.Contains(msg, "unique constraint")
}

func (n *NService) ListWalletAddresses(ctx context.Context, req request.ListWalletAddressesRequest) (resp response.WalletAddressListResponse, err error) {
	page := req.Page
	if page <= 0 {
		page = 1
	}
	pageSize := req.PageSize
	if pageSize <= 0 {
		pageSize = 20
	}
	if pageSize > 200 {
		pageSize = 200
	}

	q := global.NODE_DB.WithContext(ctx).Model(&model.Wallet{})
	if req.ChainId > 0 {
		q = q.Where("chain_id = ?", req.ChainId)
	}
	if addr := strings.TrimSpace(req.Address); addr != "" {
		q = q.Where("address LIKE ?", "%"+addr+"%")
	}
	if src := strings.ToLower(strings.TrimSpace(req.Source)); src != "" {
		q = q.Where("source = ?", src)
	}
	if ref := strings.TrimSpace(req.AccountRef); ref != "" {
		q = q.Where("account_ref LIKE ?", "%"+ref+"%")
	}
	if req.Status == 1 || req.Status == 2 {
		q = q.Where("status = ?", req.Status)
	}

	var total int64
	if err = q.Count(&total).Error; err != nil {
		return resp, err
	}

	var wallets []model.Wallet
	if err = q.Order("id DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&wallets).Error; err != nil {
		return resp, err
	}

	items := make([]response.WalletAddressItem, 0, len(wallets))
	for _, w := range wallets {
		items = append(items, response.NewWalletAddressItem(w))
	}
	resp = response.WalletAddressListResponse{
		Wallets:  items,
		Total:    total,
		Page:     page,
		PageSize: pageSize,
	}
	return resp, nil
}

func (n *NService) findWalletForMutation(ctx context.Context, id uint, chainId uint, address string) (model.Wallet, error) {
	var wallet model.Wallet
	db := global.NODE_DB.WithContext(ctx)
	if id > 0 {
		if err := db.Where("id = ?", id).Take(&wallet).Error; err != nil {
			return wallet, err
		}
		return wallet, nil
	}
	addr := strings.TrimSpace(address)
	if chainId == 0 || addr == "" {
		return wallet, errors.New("id or (chain_id + address) is required")
	}
	if err := db.Where("chain_id = ? AND address = ?", chainId, addr).Take(&wallet).Error; err != nil {
		return wallet, err
	}
	return wallet, nil
}

func (n *NService) SetWalletAddressStatus(ctx context.Context, req request.SetWalletAddressStatusRequest) (model.Wallet, error) {
	if req.Status != 1 && req.Status != 2 {
		return model.Wallet{}, errors.New("status must be 1 (watching) or 2 (unwatched)")
	}
	wallet, err := n.findWalletForMutation(ctx, req.ID, req.ChainId, req.Address)
	if err != nil {
		return model.Wallet{}, err
	}

	if err = global.NODE_DB.WithContext(ctx).Model(&wallet).Update("status", req.Status).Error; err != nil {
		return model.Wallet{}, err
	}
	wallet.Status = req.Status

	if req.Status == 1 {
		if redisErr := setup.SavePublicKeyToRedis(ctx, wallet.ChainId, wallet.Address); redisErr != nil {
			return wallet, fmt.Errorf("status updated but redis sync failed: %w", redisErr)
		}
	} else {
		if redisErr := setup.RemovePublicKeyFromRedis(ctx, wallet.ChainId, wallet.Address); redisErr != nil {
			return wallet, fmt.Errorf("status updated but redis remove failed: %w", redisErr)
		}
	}
	return wallet, nil
}

func (n *NService) DeleteWalletAddress(ctx context.Context, req request.DeleteWalletAddressRequest) (model.Wallet, error) {
	wallet, err := n.findWalletForMutation(ctx, req.ID, req.ChainId, req.Address)
	if err != nil {
		return model.Wallet{}, err
	}

	if err = global.NODE_DB.WithContext(ctx).Unscoped().Delete(&wallet).Error; err != nil {
		return model.Wallet{}, err
	}

	if redisErr := setup.RemovePublicKeyFromRedis(ctx, wallet.ChainId, wallet.Address); redisErr != nil {
		return wallet, fmt.Errorf("deleted from db but redis remove failed: %w", redisErr)
	}
	return wallet, nil
}
