# mesh-newyorkcoin

Rosetta API implementation for NewYorkCoin (NYC), enabling standardized exchange
integration following the [Coinbase Mesh/Rosetta specification](https://docs.cdp.coinbase.com/mesh/docs/welcome/).

Forked from [coinbase/mesh-bitcoin](https://github.com/coinbase/mesh-bitcoin)
and adapted for NewYorkCoin Core v2.

## Architecture

```
┌────────────────────────────────────────────────┐
│                Docker Container                │
│                                                │
│  ┌──────────────┐    JSON-RPC    ┌───────────┐ │
│  │     nycd     │ ◄────────────► │   mesh-   │ │
│  │  (NYC Core)  │   port 17021   │newyorkcoin│ │
│  │  P2P: 17020  │                │  :8080    │ │
│  └──────────────┘                └───────────┘ │
│                                    ▲           │
│                                    │ HTTP      │
└────────────────────────────────────┼───────────┘
                                     │
                              Rosetta API clients
                            (Coinbase, exchanges)
```

`mesh-newyorkcoin` is a standalone Go service that runs alongside `nycd` (the
NYC Core daemon). It communicates with `nycd` via JSON-RPC and exposes the
Rosetta Data API and Construction API over HTTP.

## Rosetta API Coverage

| Endpoint                  | Status       |
|---------------------------|-------------|
| `/network/list`           | ✅ Implemented |
| `/network/options`        | ✅ Implemented |
| `/network/status`         | ✅ Implemented |
| `/block`                  | ✅ Implemented |
| `/block/transaction`      | ✅ Implemented |
| `/account/balance`        | ✅ Implemented |
| `/account/coins`          | ✅ Implemented |
| `/mempool`                | ✅ Implemented |
| `/mempool/transaction`    | ✅ Implemented |
| `/construction/derive`    | ✅ Implemented |
| `/construction/preprocess`| ✅ Implemented |
| `/construction/metadata`  | ✅ Implemented |
| `/construction/submit`    | ✅ Implemented |
| `/construction/payloads`  | ✅ Implemented|
| `/construction/combine`   | ✅ Implemented|
| `/construction/parse`     | ✅ Implemented|
| `/construction/hash`      | ✅ Implemented|

## NYC Chain Parameters

| Parameter         | Mainnet                                                            | Testnet  |
|-------------------|--------------------------------------------------------------------|----------|
| **Symbol**        | NYC                                                                | tNYC     |
| **Decimals**      | 8                                                                  | 8        |
| **P2P Port**      | 17020                                                              | 27020    |
| **RPC Port**      | 17021                                                              | 27021    |
| **Block Time**    | 30 seconds                                                         | 30s      |
| **PoW Algorithm** | Scrypt                                                             | Scrypt   |
| **AuxPoW Chain ID** | 1985                                                             | 1985     |
| **Fees**          | Fee-free                                                           | Fee-free |
| **Genesis Hash**  | `5597f25c062a3038c7fd815fe46c67dedfcb3c839fbc8e01ed4044540d08fe48` | —        |

## Quick Start

### Prerequisites

- Docker (recommended)
- Or: Go 1.23+ and a running `nycd` instance

### Build & Run with Docker

```bash
# Build the Docker image (from the root of the repository)
docker build -t newyorkcoin/rosetta -f mesh-newyorkcoin/Dockerfile .

# Run mainnet (online mode)
# NOTE: bind to 127.0.0.1 — Docker bypasses UFW/iptables, so without this
# the Rosetta port would be publicly reachable. nginx provides TLS via
# https://rosetta.paywith.nyc and proxies to this port.
docker run -d --rm \
  -e MODE=ONLINE \
  -e NETWORK=MAINNET \
  -e PORT=8006 \
  -p 127.0.0.1:8006:8006 \
  -p 17020:17020 \
  -v nyc-mainnet-data:/data \
  newyorkcoin/rosetta

# Run mainnet (offline mode — construction API only)
docker run -d --rm \
  -e MODE=OFFLINE \
  -e NETWORK=MAINNET \
  -e PORT=8006 \
  -p 127.0.0.1:8006:8006 \
  newyorkcoin/rosetta
```

### Build & Run Locally

```bash
cd mesh-newyorkcoin

# Build
go build -o mesh-newyorkcoin .

# Run (requires nycd with txindex=1 on localhost:17021)
MODE=ONLINE NETWORK=MAINNET PORT=8080 LISTEN_ADDRESS=127.0.0.1 \
  EXTERNAL_RPC=true RPC_COOKIE_FILE=/path/to/.cookie DATA_DIR=./data ./mesh-newyorkcoin
```

### Using the Makefile

```bash
cd mesh-newyorkcoin

# Local Go build
make build

# Docker build
make docker-build

# Docker run targets
make run-mainnet-online
make run-mainnet-offline
make run-testnet-online
make run-testnet-offline
```

## Verify with rosetta-cli

Install [rosetta-cli](https://github.com/coinbase/mesh-cli) and run:

```bash
rosetta-cli check:data --configuration-file rosetta-cli-conf/mainnet/config.json
```

`rosetta-cli-conf/regtest/newyorkcoin.ros` holds the payment tests for
`check:construction`. Run them on a private network only, with an account of
that network under `prefunded_accounts`. Never put a key that holds real NYC in
a configuration file.

### Results on the real chain, December 29, 2026

- **Totals:** the index matched the node's `gettxoutsetinfo` coin count and total.
- **`check:data`:** passed on eight sections, with 0 failed balance checks out of
  about 438,000. The sections were blocks 0 to 20,000, then 4,000 blocks from each
  of 500,000, 2,000,000, 4,000,000, 7,000,000, 10,000,000 and 12,500,000, and the
  newest 3,000. In the first section the tool skipped 166,298 checks because its
  queue was full.
- **Not run:** one pass over all 13.3 million blocks. It would take about a day.
- **Resources:** building the index took about 100 minutes, 3.3 GB of disk and at
  most 1.2 GB of memory.

## Environment Variables

| Variable          | Default              | Description |
|-------------------|----------------------|-------------|
| `MODE`            | required             | `ONLINE` = everything; `OFFLINE` = only the endpoints that need no node |
| `NETWORK`         | required             | `MAINNET`, `TESTNET` or `REGTEST` |
| `PORT`            | required             | HTTP port of the API |
| `LISTEN_ADDRESS`  | all interfaces       | Use `127.0.0.1` behind a reverse proxy |
| `DATA_DIR`        | `/data`              | Folder for the balance index (created with mode 0700) |
| `EXTERNAL_RPC`    | `false`              | `true` = use a running nycd instead of starting one |
| `RPC_PORT`        | network default      | Port of nycd on this machine |
| `RPC_COOKIE_FILE` | nycd's, if started here | File with the login nycd creates at each start |
| `RPC_USER`, `RPC_PASSWORD` | none        | Login, if no cookie file is used. Never logged |
| `INDEX_WORKERS`   | `3`                  | Blocks fetched at once while building the index |
| `INDEX_CACHE_MB`  | `128`                | Memory for the index cache |

The API has no login of its own, as the specification requires. Put a reverse
proxy with TLS and rate limits in front of it, and allow only the clients that
need it.

## NYC specifics

- **Balances** come from an index of every block, built on first start. Blocks
  are served while it is built; `/network/status` reports the progress.
- **Mining rewards** are mostly paid to raw public keys. They belong to the
  `R...` address of that key.
- **Fees** are optional on NYC, so the suggested fee is 0.
- **SegWit** (`nyc1...`) addresses cannot be paid through this API until miners
  activate SegWit, because anyone could take such coins until then. On mainnet
  the API asks the node (`softforks.csv_segwit` in `getblockchaininfo`), which
  needs nycd v2.1.2 or later. With an older node these payments stay refused.
- **Amounts** are exact integers. The total supply is larger than a signed
  64-bit number can hold.
- **Outputs without one owner**, such as bare multisig, are accounts named after
  the output (`txid:index`).

## License

Apache License 2.0 — same as [coinbase/mesh-bitcoin](https://github.com/coinbase/mesh-bitcoin).
