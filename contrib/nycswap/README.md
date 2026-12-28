# nycswap

Swap NewYorkCoin directly with another person for **BTC, LTC, DOGE, BCH, DASH or
ZEC**. There is no exchange and nobody holds the coins in between. Either both
people get what they agreed on, or both can take their own coins back.

> **Experimental.** Tested only on private regtest chains, with NewYorkCoin Core
> v2.1.1 on the NYC side. It has not been audited, has never moved real coins, and
> has not been run against v1.3 or v1.14 nodes.

Needs Python 3.8 or newer and nothing else.

## Which coins

These are the coins in the top 100 (CoinMarketCap, 28 December 2026) that, like
Bitcoin, keep balances as separate spendable outputs.

| Coin | Works | Why |
|------|-------|-----|
| Bitcoin (BTC) | Yes | |
| Zcash (ZEC) | Yes | Transparent addresses only. Uses version 5 transactions, because Zcash stopped accepting version 4 in November 2026 |
| Dogecoin (DOGE) | Yes | |
| Bitcoin Cash (BCH) | Yes | |
| Litecoin (LTC) | Yes | Ordinary addresses only, not MWEB |
| Dash (DASH) | Yes | |
| Bitcoin SV (BSV) | No | Removed P2SH addresses and script time locks in 2020, so it needs its own contract |
| Kaspa (KAS) | No | Has suitable scripts, but its own transaction, signature and node formats |
| Cardano (ADA) | No | Needs a Plutus smart contract |
| Monero (XMR) | No | Has no scripts. Needs a different protocol (adaptor signatures) |
| Midnight (NIGHT) | No | Needs its own zero-knowledge contract |

Another Bitcoin-style coin can be added with one entry in `chains.py`, if it has
P2SH addresses and enforces `OP_CHECKLOCKTIMEVERIFY`.

## Setting up

You need a synced node for NYC and one for the other coin. For Zcash use Zebra.
No node wallet is used: you pay the addresses shown from any wallet you like.

Create `~/.nycswap/config.json`:

```json
{
  "main": {
    "NYC": {"url": "http://127.0.0.1:17021", "user": "me", "password": "secret"},
    "BTC": {"url": "http://127.0.0.1:8332", "cookie": "~/.bitcoin/.cookie"}
  }
}
```

Run `chmod 600` on it. Don't send logins over the internet with plain `http`.

## Making a swap

Alice has NYC and wants BTC. Bob has BTC and wants NYC. **The person selling NYC
always makes the offer and pays first.**

1. **Alice** makes an offer and sends Bob the text it prints.
   ```
   ./nycswap.py offer --nyc 500000 --coin BTC --amount 0.01 \
       --receive <her BTC address> --refund <her NYC address>
   ```
2. **Bob** accepts and sends his reply to Alice.
   ```
   ./nycswap.py accept <offer> --receive <his NYC address> --refund <his BTC address>
   ```
3. **Alice** imports the reply and leaves `run` going. It shows an NYC address of
   her own. She pays it, and a few minutes later gets a lock message for Bob.
   ```
   ./nycswap.py import <id> <reply>
   ./nycswap.py run <id>
   ```
4. **Bob** imports the lock message, sends the signature it prints back to Alice,
   and leaves `run` going. This signature is Alice's way out if the swap stops.
   ```
   ./nycswap.py import <id> <lock message>
   ./nycswap.py run <id>
   ```
5. **Alice** imports the signature. Her `run` now locks the NYC.
6. After 120 NYC confirmations (about an hour), Bob's screen shows a BTC address.
   **Bob** pays it. Alice's `run` checks his deposit and claims it.
7. Bob's `run` sees Alice's claim and claims the NYC.

**Both people should leave `run` going until it says the swap is complete.** It
picks up where it left off after a restart. If the other person stops, it takes
your own coins back when the time limit passes.

Other commands: `list`, `coins`, `claim` (send a claim again with a higher fee),
`sweep` (take back NYC that isn't locked yet, a payment of the wrong amount, or a
second one), and `secret` (enter the secret by hand).

## Time limits

All are counted from when Alice's lock message is made.

| Limit | When |
|-------|------|
| Alice won't lock her NYC | after 14 hours |
| Bob is told not to pay | after 16 hours |
| Alice's tool won't claim | after 20 hours |
| Bob's refund opens | after 24 hours |
| Alice's refund opens | after 48 hours |

## What can go wrong

- **Being offline is the main risk.** If Alice claims the BTC and Bob stays
  offline until her refund opens, she could take both. If Bob's refund time
  passes while he is offline, Alice can still claim his BTC, and then he must
  claim the NYC in time.
- **Reorganized blocks.** The tool waits for 120 NYC confirmations, 3 BTC, 6 LTC,
  40 DOGE, 6 BCH, 6 DASH or 60 ZEC. That is not enough for a large swap on a
  chain that is cheap to attack.
- **A changed NYC deposit id.** A dishonest miner can alter the id of Alice's NYC
  deposit as it is mined, which makes Bob's signature useless. Bob can't be
  robbed this way, but Alice needs a new signature from him to get a refund. The
  tool asks for it.
- **Lost files.** `~/.nycswap` holds the only keys to the deposits, unencrypted.
  Back up the swap's file after each step, and don't share it.
- **Changed messages.** Someone who can alter your chat could replace the offer
  or the reply with their own. Use a chat you trust and compare the swap id.
- **Walking away.** Either person can stop after the first deposit. Nobody loses
  coins, but Alice's NYC stays locked for up to 48 hours.
- **NYC and DOGE addresses look alike.** Swap addresses on both start with the
  same characters. Paying the wrong coin to one can lose it.
- **Fees.** Every claim or refund costs a normal network fee, taken from the
  coins received. Alice's side also pays 0.002 NYC.

## How it works

Both deposits are paid to P2SH contracts that share one claim branch. Alice knows
the secret behind `<hash>`. Claiming the BTC publishes it, and that is what lets
Bob claim the NYC.

```
The other coin                               NYC
IF                                           IF
  SIZE 32 EQUALVERIFY                          SIZE 32 EQUALVERIFY
  SHA256 <hash> EQUALVERIFY                    SHA256 <hash> EQUALVERIFY
  <Alice> CHECKSIG                             <Bob> CHECKSIG
ELSE                                         ELSE
  <date> CHECKLOCKTIMEVERIFY DROP              <Alice> CHECKSIGVERIFY
  <Bob> CHECKSIG                               <Bob> CHECKSIG
ENDIF                                        ENDIF
```

**Why NYC has no time lock in its script.** NYC miners run versions with different
rules. From their source code, v1.3 enforces neither CLTV nor CSV, v1.14 enforces
only CLTV, and v2 enforces only CSV. Of 400 blocks sampled across the 2,800 up to
13,326,817 (28 December 2026), 253 carried the version number v1.3 mines with, 147
carried v1.14's, and none carried the one v2's merged mining code produces. With
a script time lock, one dishonest miner could have helped Alice take her NYC back
early.

So Alice's refund is a transaction that both people sign *before* the NYC is
locked. Its `nLockTime` date stops it from being mined early, and every version
enforces that. Bob signs only one date per swap, because a second one would let
Alice pick the earlier.

Both refund dates are fixed, and Bob's is always a day before Alice's, so a
deposit that confirms late can't change their order. `SIZE 32` stops a secret that
is valid on one chain and too long on the other. Keys are written to disk before
any address is shown.

## Tests

```
python3 test_unit.py
python3 test_regtest.py --nycd path/to/nycd BTC=path/to/bitcoind DOGE=path/to/dogecoind
```

The second one starts private NYC and coin nodes and runs whole swaps, refunds
and attempts to steal. It uses no real coins. For Zcash, give it `zebrad`.
