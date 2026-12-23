# Node Service

**cryptostack 的多链扫块与链上数据服务**：为 CryptoPayServer、DeShop 等上游提供区块扫描、余额查询、交易检索、广播、报价与入账事件推送。密钥与扫块逻辑留在自托管基础设施上。

## 简介

Node 是 Go 编写的链上能力层，不负责商户账单或店铺业务，只专注「看链、记链、推事件」：

- 按配置启停各链扫块（sweep），监听已登记地址的入账
- 通过 HTTP API 查询余额、UTXO、交易、手续费，并支持部分链的交易广播
- 通过 WebSocket / 签名 Webhook 把资金事件推给上游（如 DeShop）
- 拉取加密货币报价（CoinGecko，失败时降级 Binance → CoinCap）
- 可选测试网水龙头（`freecoin`，生产务必关闭）

在整栈中的位置：

```text
CryptoPayServer / DeShop  ──API / WS──►  Node  ──RPC / Explorer──►  各公链
```

## 核心能力

| 能力 | 说明 |
| ---- | ---- |
| **多链扫块** | 可按链开关；支持主网 / 测试网；`notify-mode` 可选扫到即推或确认后再推 |
| **地址登记** | `storeWalletAddress` / `bulkStoreUserWallet`，扫块只关注已登记地址 |
| **统一查询** | 余额、按地址/哈希查交易、资产列表与启停 |
| **UTXO 链** | BTC / LTC / BCH：余额、费率、UTXO、广播等 |
| **账户链** | ETH / BSC / Tron / Solana / TON / XRP 及多条 EVM L2 |
| **事件投递** | Outbox + WebSocket（`deshopWs`）+ HMAC 签名 Webhook，失败可重试 |
| **运维接口** | `opsStatus`、`sweepStatus`、`retryFailedOutbox`、`/api/health` |
| **安全** | API Token 鉴权、IP 限流、CORS / WS Origin 白名单 |

## 支持的链

配置项在 `blockchain.*`，按需开启：

| 类型 | 网络 |
| ---- | ---- |
| UTXO | Bitcoin、Litecoin、Bitcoin Cash（插件可选 Tatum / Mempool） |
| EVM | Ethereum、BNB Smart Chain、Optimism、Arbitrum One / Nova、Avalanche、Polygon、Base |
| 其他 | Tron、Solana、TON、XRP |

## 技术栈

| 分类 | 选型 |
| ---- | ---- |
| 语言 / 框架 | Go · Gin |
| 存储 | MySQL（GORM）· Redis · Memcached |
| 链 SDK | go-ethereum、btcd、bchd、solana-go、tonutils-go、xrpl-go 等 |
| 日志 / 配置 | Zap · Viper（`config.yaml`） |
| 部署 | Docker / docker-compose |

## 快速开始

### 环境要求

- Go（与 `go.mod` 版本一致）
- MySQL
- Redis、Memcached（配置中开启时）

### 1. 配置

```bash
cp config_example.yaml config.yaml
# 填写 mysql / redis / memcache、security.api-token、各链 RPC 与 key
```

务必修改：

- `security.api-token` — 业务 API 鉴权
- `wss.sec-wss-token` — WebSocket 鉴权
- `webhook.secret` — 若启用 HTTP 回调
- `freecoin.enabled` — 生产保持 `false`

### 2. 本地运行

```bash
go run . -c config.yaml
```

健康检查：`GET /api/health`（默认端口见 `system.addr`，示例为 `8080`）。

### 3. Docker

```bash
docker compose up -d
# 默认映射 8889 → 8080，挂载 ./config.yaml 与 ./json
```

全栈编排见上层 [`deploy/`](../deploy/)。

## API 概览

路由前缀默认 `api`（`system.router-prefix`）。业务接口需携带 API Token，并受 IP 限流。

**通用**

- `GET /api/health` — 健康检查（公开）
- `GET /api/networkInfo` — 网络信息
- `POST /api/storeWalletAddress` · `POST /api/bulkStoreUserWallet` — 登记监听地址
- `GET /api/getBalance` · `GET /api/getTransactionsByChainAndAddress` · `GET /api/getTransactionByHash`
- `GET /api/cryptoPrice` · `GET /api/listAssets` · `POST /api/upsertAsset` · `POST /api/setAssetEnabled`
- `GET /api/opsStatus` · `GET /api/sweepStatus` · `POST /api/retryFailedOutbox`
- `GET /api/coinFree` — 水龙头（仅 `freecoin.enabled=true`）
- `GET /api/deshopWs` — 入账事件 WebSocket

**按链**（前缀 `/api/node/{chain}/…`）

- 各链交易列表；BTC/LTC 另有余额、费率、UTXO、广播等

Webhook 签名头：`X-CryptoPay-Signature = sha256=HMAC(secret, timestamp + "." + body)`。

## 配置要点

见 `config_example.yaml`：

- `blockchain.open-sweep-block` / `sweep-mainnet` — 是否扫块、是否主网
- `blockchain.notify-mode` — `legacy`（扫到即推）或 `confirmed`（确认后推）
- `blockchain.address-poll` — Solana / BCH 改用「按监听地址拉交易」入账（代替逐块扫块），见下文
- `blockchain-plugin` — UTXO 数据源（tatum / mempool）
- `rpc.*` · `key.*` — 各链 RPC 与第三方 API Key
- `coingecko.api-key` — 报价；不可用时自动降级

### 按地址入账（address-poll）

逐块扫块跟不上的链（Solana 出块快、块大；BCH 公共区块 API 不稳定）可改为只轮询已登记地址：

```yaml
blockchain:
  open-sweep-block: true
  solana: true
  bch: true
  address-poll:
    solana: true
    bch: true
```

- **Solana**：对每个钱包及其已存在的 USDT/USDC/WSOL 关联代币账户（ATA）调用 `getSignaturesForAddress`（finalized）。转入已存在 ATA 的 SPL 交易不包含钱包地址本身，所以 ATA 必须单独轮询。
- **BCH**：通过公共 Fulcrum 服务器的 `blockchain.address.get_history` 拉已上链交易，主网与 chipnet 都走 Electrum，交易详情也走 Electrum。
- 发现的交易进入原有 pending 队列，由原有详情解析 → `SaveOwnTx`（按哈希去重）→ Outbox 推送，入账格式与扫块模式一致。
- 每个地址的游标存在 Redis hash `ADDRESS_POLL_CURSOR_<chainId>`。地址首次轮询只认 `watch_from_height` 之后（未设置则 `created_at` 前 10 分钟之后）的交易，避免把历史交易当新入账推送。
- 轮询量 ≈ 地址数 × (1 + 已存在 ATA 数) 次/轮，受 `rps` 限制；地址多时一轮会变长，可提高 `rps` 或换付费 RPC。

## 在 cryptostack 中的角色

| 上游 | 如何依赖 Node |
| ---- | ------------- |
| **DeShop** | 报价、扫块入账匹配；后端经 `deshopWs` 收事件 |
| **CryptoPayServer** | 可对接同一套链上查询 / 扫块能力（全栈用 `deploy/` 编排） |
| **deploy** | 私有 compose 一并拉起 node 与上下游服务 |

---

私有组件：请勿将含密钥的 `config.yaml` 或生产密钥提交到公开仓库。
