NewYorkCoin Core v2.1.2
=======================

> **WARNING: EXPERIMENTAL SOFTWARE - READ BEFORE USE**
>
> This codebase is under active development and has **not** been audited for
> production use. It may contain bugs, consensus incompatibilities, or security
> vulnerabilities. **Do not use this software to store significant funds.**
> By building or running this software you accept all associated risks.

---

## What is NewYorkCoin?

NewYorkCoin (NYC) is a peer-to-peer digital currency originally launched in
March 2014. It features:

- **30-second block targets** with Kimoto Gravity Well (KGW) difficulty
  retargeting per block
- **Scrypt proof-of-work** with AuxPoW (merged mining) support — chain ID **1985** (0x07C1)
- **Legacy P2PKH addresses** starting with `R` (PUBKEY_ADDRESS = 60)
- **Ticker symbol**: NYC
- **P2P port**: 17020 (mainnet), 27020 (testnet)
- **RPC port**: 17021 (mainnet), 27021 (testnet)
- **Payment URI scheme**: `newyorkcoin:`
- **bech32 HRP**: `nyc`

For more information see [https://paywith.nyc/](https://paywith.nyc/).

---

## About NewYorkCoin Core v2.0

NewYorkCoin Core v2.0 is a **modernised full-node wallet** forked from
[Litecoin Core v0.21.4](https://github.com/litecoin-project/litecoin), which is
itself a fork of [Bitcoin Core](https://github.com/bitcoin/bitcoin).

### Goals

#### Completed

1. **Restore a maintained full-node client** — the original NYC 1.x codebase is
   based on Bitcoin Core 0.10 (2015). v2.0 brings the codebase forward to a
   modern base (0.21.x) with active upstream security backports.

2. **Full NYC network compatibility** — correct network magic
   (`0xC0 0xC0 0xC0 0xC0`), protocol version 70012, and chain parameters
   matching the live NYC mainnet (genesis block, ports, address prefixes).

3. **Clean branding** — all Litecoin/Bitcoin strings replaced with
   NewYorkCoin/NYC throughout the Qt GUI, RPC responses, signed-message magic,
   URI handling, and user-facing text.

4. **Legacy address generation** — wallet defaults to `OutputType::LEGACY` so
   receive addresses begin with `R`, matching addresses used on exchanges and
   the original 1.x wallet.

5. **Merged mining (AuxPoW)** — NYC uses chain ID **1985** (0x07C1) and follows
   the Namecoin/Dogecoin AuxPoW protocol. Pools can merge-mine NYC alongside any
   other Scrypt coin. The `createauxblock` and
   `submitauxblock` RPCs provide the work interface.

6. **Android companion wallet** — the
   [nyc-openwallet-android](https://github.com/openwalletGH/openwallet-android)
   project provides a lightweight SPV wallet that can connect to this full node.

7. **ElectrumX server** — public ElectrumX endpoint at `electrum.paywith.nyc:50002`
   (SSL) for lightweight wallet connectivity without running a full node.

8. **Rosetta API** — the
   [Coinbase Rosetta](https://docs.cloud.coinbase.com/rosetta/docs/welcome)
   service ([`mesh-newyorkcoin`](mesh-newyorkcoin/README.md)) has a public
   endpoint at `https://rosetta.paywith.nyc`. Version 1.0 implements the standard
   Data and Construction endpoints, including balances at any block, coins, and
   building, signing and sending payments. The public endpoint still runs the
   earlier version, which reports zero balances, until it is switched to 1.0.

#### In Progress

9. **MimbleWimble (MWEB)** — MimbleWimble extension blocks are **scheduled for
   activation** via BIP9 bit 4 miner signaling between blocks
   **15,000,000 – 17,000,000**.  The full Litecoin MWEB implementation
   (source files under `src/mweb/`) is present and compiled in; the MWEB
   bech32 HRP is `nycmweb`.  Miners must signal ≥ 2160 of any 2880-block
   period within that window to lock in.  The signaling window opens at block
   15,000,000 (estimated ~Aug 2028).

#### Planned

10. **Atomic Swaps** — direct peer-to-peer swaps between NYC and BTC, LTC, DOGE,
   BCH, DASH or ZEC without a centralised intermediary. An **experimental**
   command-line tool is in [`contrib/nycswap`](contrib/nycswap/README.md). It has
   been tested only on regtest and needs an independent review before real use.

11. **NYC Ordinals** — an ordinals/inscription protocol for the NYC chain,
    analogous to Bitcoin Ordinals. NYC's 30-second blocks and low fees make it
    well-suited for high-throughput inscription use-cases.

12. **SegWit & Taproot addresses** — activate SegWit (P2WPKH/P2WSH, bech32
    `nyc1q...`) and Taproot (P2TR, bech32m `nyc1p...`) to reduce transaction fees,
    enable more complex scripts, and lay the groundwork for the Lightning Network.

13. **Custom OP_CODE scripting** — extend NYC's script interpreter with
    domain-specific opcodes useful for DeFi-style contracts, cross-chain
    commitments, and ordinals metadata — building on the Taproot script path
    infrastructure.

14. **DNS seed infrastructure, checkpoints, and security audit** — add reliable
    DNS seeds, embed mainnet checkpoints, and commission a third-party security
    audit before recommending production use.

### Fork Lineage

```
Bitcoin Core  ->  Litecoin Core v0.21.4  ->  NewYorkCoin Core v2.0
```

Key departures from the Litecoin base:

| Parameter | Litecoin | NewYorkCoin Core v2.0 |
|-----------|----------|----------------------|
| Protocol version | 70017 | **70012** |
| Network magic | `0xFB 0xC0 0xB6 0xDB` | **`0xC0 0xC0 0xC0 0xC0`** |
| P2P port | 9333 | **17020** |
| PUBKEY_ADDRESS | 48 (`L`) | **60 (`R`)** |
| Block target | 2.5 min | **30 seconds** |
| Difficulty algo | KGW / DGW | **KGW (Kimoto Gravity Well)** |
| bech32 HRP | `ltc` | **`nyc`** |
| Merged mining | No | **AuxPoW (chain ID 1985 / 0x07C1)** |

---

## Soft-Fork Activation Schedule (v2.0)

All activations listed below are **soft forks** — they tighten validation
rules. A soft fork is only safe once most mining power enforces it: v1.14.x and
v1.3.x nodes enforce none of the forks below, so if they mined a block that
breaks a rule, nodes that enforce it would split off.

| Soft Fork | BIPs | Activation Height | Approx. Date | Notes |
|-----------|------|-------------------|-------------|-------|
| P2SH | BIP16 | **0** (genesis) | March 2014 | Always active |
| CSV (relative lock-times) and SegWit | BIP68, 112, 113 and BIP141, 143, 147 | **By miner readiness**, counted from block 13,377,600 | When 95% of blocks signal | Activate together. v2.0–v2.1.1 used fixed heights (13,000,000 and 13,500,000); see below |
| Taproot | BIP340, 341, 342 | BIP9 bit 2, blocks 14,000,000–16,000,000 | ~Aug 2027 (signaling opens) | Requires SegWit; 75% of 2880-block window to lock in |
| MWEB (MimbleWimble) | — | BIP9 bit 4, blocks **15,000,000–17,000,000** | ~Aug 2028 (signaling opens) | Overlaps Taproot window; same 75% threshold; HRP `nycmweb` |
| BIP34 / BIP65 / BIP66 | — | `INT_MAX` (deferred) | TBD | Requires miners to change coinbase format; will be coordinated in a v2.1 release |

Dates are estimates; the block heights are what count. They are projected from
block 13,326,700 (December 28, 2026) at the 30-second block target. Blocks
averaged 30.07 seconds between April and December 2026. At that pace, 100,000
blocks take about 35 days and 1,000,000 blocks take about 347 days. The Taproot
and MWEB dates are when miner signaling opens, not when the features activate.
The signaling windows close around July 2029 (Taproot) and June 2030 (MWEB).

### CSV and SegWit: activation by miner readiness

Blocks mined with v2.1.2 or later carry base version **5** (`nVersion`
`0x07C10005`, or `0x07C10105` when merge-mined). v1.3.x blocks have base version
3 and v1.14.x blocks have base version 4. When **2736 of the 2880 blocks (95%)**
in a window have NYC's chain ID and a base version of 5 or more, CSV and SegWit
lock in. They are enforced one window (about a day) later. There is no deadline:
without the miners, they do not activate.

`getblockchaininfo` shows the progress under `softforks.csv_segwit`.

**Do not send coins to SegWit (`nyc1...`) addresses before activation.** Until
miners enforce SegWit, anyone can spend them.

**Upgrade every v2.0–v2.1.1 node before block 13,500,000** (about late February
2027). Those versions enforce SegWit from that block whether or not miners do.

### Miner confirmation window (Taproot and MWEB)

- `nMinerConfirmationWindow` = **2880 blocks** (~24 hours at 30 s/block)
- `nRuleChangeActivationThreshold` = **2160 blocks** (75 % of window)

So Taproot locks in when ≥ 2160 of any rolling 2880-block window within
blocks 14,000,000 – 16,000,000 signal BIP9 bit 2.

Similarly, MWEB locks in when ≥ 2160 of any rolling 2880-block window within
blocks 15,000,000 – 17,000,000 signal BIP9 bit 4.  Both windows can be
signaled simultaneously (different bits).

**Known problem:** a BIP9 signal needs the top bits of `nVersion` to be `001`,
which is impossible in a block that carries NYC's chain ID. Miners therefore
cannot signal for Taproot or MWEB, and as the code stands both lock in without
them when their windows close, at blocks 16,000,000 and 17,000,000. This needs a
new activation plan before then.

---

## Build Instructions

See the platform-specific docs in [`doc/`](doc/):

- [Linux](doc/build-unix.md)
- [macOS](doc/build-osx.md)
- [Windows (cross-compile)](doc/build-windows.md)

Quick start on Ubuntu/Debian:

```bash
# Install dependencies
sudo apt-get install build-essential libtool autotools-dev automake pkg-config \
  bsdmainutils python3 libssl-dev libevent-dev libboost-all-dev \
  libminiupnpc-dev libzmq3-dev libqt5gui5 libqt5core5a libqt5dbus5 \
  qttools5-dev qttools5-dev-tools libdb5.3++-dev

# Configure and build (daemon + GUI)
./autogen.sh
./configure --with-gui=qt5
make -j$(nproc)

# Binaries produced:
#   src/nycd           (daemon)
#   src/nyc-cli        (CLI)
#   src/qt/nyc-qt      (Qt GUI wallet)
#   src/nyc-tx         (transaction utility)
#   src/nyc-wallet     (wallet utility)
```

> **Note (Ubuntu 22.04+ / 24.04):** If `./autogen.sh` fails with
> `ltmain.sh: No such file or directory`, run these two commands instead:
> ```bash
> libtoolize --copy --force
> autoreconf -fiv
> ```
> Then proceed with `./configure` as normal.

**Daemon-only build** (no Qt, no wallet — suitable for headless VPS):

```bash
libtoolize --copy --force
autoreconf -fiv
./configure --without-gui --disable-wallet --disable-tests --disable-bench
make -j$(nproc)
# Installs to /usr/local/bin/nycd, nyc-cli, nyc-tx
sudo make install
# Copy to the legacy binary name used by service files:
sudo cp /usr/local/bin/nycd /usr/local/bin/newyorkcoind
sudo cp /usr/local/bin/nyc-cli /usr/local/bin/newyorkcoin-cli
```

### Connecting to the Network

Create `~/.newyorkcoin/newyorkcoin.conf` (or pass `-datadir=<path>`):

```ini
# Known active mainnet nodes (April 2026)
addnode=24.52.248.184
addnode=37.59.20.42
addnode=66.70.182.1
addnode=85.19.25.38
```

---

## Rosetta API (mesh-newyorkcoin)

[`mesh-newyorkcoin/`](mesh-newyorkcoin/README.md) implements the
[Coinbase Rosetta](https://docs.cloud.coinbase.com/rosetta/docs/welcome) (Mesh)
specification for NYC, so exchanges and wallets can use one standard API. It is
based on Coinbase's own Bitcoin implementation and reads from a running `nycd`.

### What version 1.0 adds

- **Balances and coins.** An index of every block answers `/account/balance`,
  also for past blocks, and `/account/coins`. Before, every balance was zero.
- **Payments.** All `/construction` steps work: derive, preprocess, metadata,
  payloads, combine, parse, hash and submit. Signatures are verified before a
  payment is returned.
- **Mining rewards** paid to raw public keys count toward their `R...` address
  and can be spent.
- **SegWit protection.** Payments to `nyc1...` addresses are refused until SegWit
  activates at block 13,500,000, because anyone could take such coins before.
- **Exact amounts.** Values are never rounded.
- **Safer operation.** The node login is never logged, the service needs no root
  access, and internal errors are not shown to callers.
- **Tests.** Unit tests cover every package. Coinbase's `rosetta-cli` checks for
  data and for payments are set up in `mesh-newyorkcoin/rosetta-cli-conf`. Both
  pass on a private network, and the data check passes on eight sections of the
  real chain ([details](mesh-newyorkcoin/README.md#verify-with-rosetta-cli)).

### Public endpoint

```
https://rosetta.paywith.nyc
```

### Running it next to your own node

`nycd` needs `txindex=1`. Building the index reads the whole chain once.

```bash
cd mesh-newyorkcoin
make test build

MODE=ONLINE NETWORK=MAINNET PORT=8006 LISTEN_ADDRESS=127.0.0.1 \
  EXTERNAL_RPC=true RPC_COOKIE_FILE=$HOME/.newyorkcoin/.cookie \
  DATA_DIR=./data ./mesh-newyorkcoin
```

If you use `RPC_USER` and `RPC_PASSWORD` instead of the cookie file, keep them
in a file only the service can read, not in the systemd unit. All settings are
listed in the [service README](mesh-newyorkcoin/README.md#environment-variables).

### Quick test

```bash
curl -s -X POST https://rosetta.paywith.nyc/network/list \
  -H 'Content-Type: application/json' -d '{"metadata":{}}'
# {"network_identifiers":[{"blockchain":"NewYorkCoin","network":"Mainnet"}]}

curl -s -X POST https://rosetta.paywith.nyc/network/status \
  -H 'Content-Type: application/json' \
  -d '{"network_identifier":{"blockchain":"NewYorkCoin","network":"Mainnet"}}'
```

---

## Merged Mining (AuxPoW)

NewYorkCoin Core v2.0 supports **merge mining** via the AuxPoW protocol
(the same system used by Namecoin, Dogecoin, and others).

| Parameter | Value |
|-----------|-------|
| Chain ID | **1985** (0x07C1) |
| PoW algo | Scrypt (1024/1/1) |
| Block version flag | `0x100` (bit 8 of nVersion) |
| nVersion of AuxPoW block | `(1985 << 16) \| 0x100 \| base` = `0x07C10105` from v2.1.2 |

### How it works

A miner places the NYC block hash inside the coinbase scriptSig of a parent
chain block (e.g. a Litecoin or Dogecoin block) using the magic bytes
`0xfabe6d6d`.  When the parent block solves its own difficulty, the miner
submits the parent block header and coinbase merkle proof to NYC as an AuxPoW
solution.  As long as the parent block's Scrypt hash satisfies NYC's current
target, the NYC block is accepted.

### Pool integration — `createauxblock` and `submitauxblock`

```bash
# Create a block that pays its reward to your address
nyc-cli createauxblock <address>

# Submit a solved AuxPoW; prints true if the block was accepted
nyc-cli submitauxblock <hash> <auxpow-hex>
```

Pool software that only knows `getauxblock` can keep using it: start the node
with `-auxpowaddress=<address>`. Without that option it creates no work.

Do not merge-mine with v2.1.1 or earlier: its `getauxblock` creates blocks that
are invalid and that pay no particular address.

Pools that build blocks from `getblocktemplate` should copy `version` as it is,
and add `0x100` for a merge-mined block. Before v2.1.2, `version` lacked NYC's
chain ID, and older nodes rejected the block.

The returned JSON contains:

| Field | Description |
|-------|-------------|
| `hash` | NYC block hash to embed in the parent coinbase |
| `chainid` | Always 1985 (0x07C1) |
| `previousblockhash` | Current chain tip |
| `coinbasevalue` | Total block reward available (satoshis) |
| `bits` | Compact difficulty target |
| `height` | Height of the next block |
| `target` | Full 256-bit PoW target, in reversed byte order as in v1.3.x and v1.14.x |

### Coinbase commitment format

```
OP_RETURN  (or anywhere in scriptSig)
  0xfabe6d6d          -- 4-byte merged-mining magic
  <chainRoot>         -- 32 bytes: chain merkle tree root (= NYC block hash
                         when mining NYC alone, i.e. nSize=1)
  <nSize>             -- uint32 LE: 2^(chain branch height), 1 for solo NYC
  <nNonce>            -- uint32 LE: chainId % nSize, 0 for solo NYC (1985%1=0)
```

---

## Branch Structure

| Branch | Purpose |
|--------|---------|
| `nyc-core-v2.0` | Main development branch -- **this branch** |
| `master` | Upstream Litecoin v0.21.4 base (unmodified) |

---

## Current Status

| Feature | Status |
|---------|--------|
| Builds from source (Linux) | ✅ OK |
| Builds from source (Windows x64) | ✅ OK (cross-compiled via MinGW + depends/) |
| Builds from source (macOS) | ✅ OK |
| Connects to NYC mainnet peers | ✅ OK |
| Correct `R` address generation | ✅ OK |
| NYC branding throughout GUI | ✅ OK |
| KGW difficulty algorithm | ✅ OK |
| Full chain sync | ✅ Synced (height ~12.6M, April 2026) |
| AuxPoW merged mining | ✅ OK — chain ID 1985 (0x07C1), `createauxblock` RPC |
| ElectrumX public endpoint | ✅ `electrum.paywith.nyc:50002` (SSL) |
| Release binaries (Linux/Windows/macOS) | ✅ Available — see [Releases](https://github.com/jamesburrell2/newyorkcoin_v2/releases) |
| SHA256 / MD5 checksums for releases | ✅ Included in each release |
| DNS seed servers | ⚠️ Offline — use `addnode` |
| Checkpoints | 🔲 Planned |
| Rosetta API | ✅ **Version 1.0 complete**, tested with Coinbase's `rosetta-cli`. `https://rosetta.paywith.nyc` still runs the earlier version until it is switched over |
| Atomic Swaps | 🧪 Experimental tool in `contrib/nycswap` |
| NYC Ordinals | 🔲 Planned |
| CSV and SegWit activation | 🔜 When 95% of blocks signal readiness |
| Taproot activation | ⚠️ Blocks **14M–16M** (opens ~Aug 2027); needs a new activation plan |
| MWEB activation | ⚠️ Blocks **15M–17M** (opens ~Aug 2028); needs a new activation plan |
| Custom OP_CODE scripting | 🔲 Planned (post-Taproot) |
| Security audit | ❌ Not yet performed |

---

## License

NewYorkCoin Core is released under the terms of the MIT license. See
[COPYING](COPYING) for more information or see
<https://opensource.org/licenses/MIT>.

This software includes code from Bitcoin Core and Litecoin Core, both released
under the MIT license. All original copyright notices are preserved.

---

## Disclaimer

THIS SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND. THE AUTHORS
AND CONTRIBUTORS ACCEPT NO LIABILITY FOR ANY LOSS OF FUNDS OR OTHER DAMAGES
ARISING FROM THE USE OF THIS SOFTWARE. THIS IS EXPERIMENTAL CODE -- USE AT
YOUR OWN RISK.
