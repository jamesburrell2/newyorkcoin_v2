# nycswap

Swap NewYorkCoin directly with another person for **BTC, LTC, DOGE, BCH, DASH or
ZEC**. There is no exchange and nobody holds the coins in between. Either both
people get what they agreed on, or both can take their own coins back.

> **Experimental.** Tested only on private regtest chains. It has not been
> audited and has never moved real coins. Start with amounts you can afford to
> lose.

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
| Bitcoin SV (BSV) | No | Removed P2SH addresses and script time locks in 2020 |
| Kaspa (KAS) | No | Has suitable scripts, but its own transaction, signature and node formats |
| Cardano (ADA) | No | Needs a Plutus smart contract |
| Monero (XMR) | No | Has no scripts. Needs a different protocol (adaptor signatures) |
| Midnight (NIGHT) | No | Needs its own zero-knowledge contract |

Another Bitcoin-style coin can be added with one entry in `chains.py`, if it has
P2SH addresses and enforces `OP_CHECKLOCKTIMEVERIFY`.

## Setting up

You need a synced node for NYC and one for the other coin. The NYC node must be
NewYorkCoin Core v2, because the swap depends on its CSV time locks. For Zcash
use Zebra. No node wallet is used: you pay the swap's address from any wallet
you like.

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
2. **Bob** accepts, sends his reply to Alice, and leaves `run` going.
   ```
   ./nycswap.py accept <offer> --receive <his NYC address> --refund <his BTC address>
   ./nycswap.py run <id>
   ```
3. **Alice** imports the reply, runs the swap, and pays the NYC address it shows.
   ```
   ./nycswap.py import <id> <reply>
   ./nycswap.py run <id>
   ```
4. After 120 NYC confirmations (about an hour), Bob's screen shows a message for
   Alice and a BTC address. **Bob** sends the message, then pays the address.
5. **Alice** imports that message. Her `run` checks Bob's deposit and claims it.
6. Bob's `run` sees Alice's claim and claims the NYC.

**Both people should leave `run` going until it says the swap is complete.** It
picks up where it left off after a restart. If the other person stops, it takes
your own coins back when the time limit passes.

Other commands: `list`, `coins`, `claim` (send a claim again with a higher fee),
`sweep` (take back a payment of the wrong amount, or a second one), and `secret`
(enter the secret by hand).

## Time limits

| Limit | Length |
|-------|--------|
| NYC refund opens | 48 hours after the NYC deposit is mined |
| Other coin's refund opens | 24 hours after Bob is told to pay, and always at least 12 hours before the NYC refund |
| Bob is told not to pay | under 8 hours left on his deposit |
| Alice's tool won't claim | under 4 hours left on Bob's deposit |

## What can go wrong

- **Being offline is the main risk.** If Alice claims the BTC and Bob is offline
  until the NYC refund opens, Alice could take both. If Bob's refund time passes
  while he is offline, Alice can still claim his BTC, and after that Bob must
  claim the NYC in time.
- **Older NYC miners.** The NYC time lock is enforced by nodes running
  NewYorkCoin Core v2 since block 13,000,000. Older software doesn't enforce it.
  A dishonest miner on old software could help Alice take her NYC back early. If
  most mining power is on old software, that block would stand. **How much is on
  v2 has not been measured**, so keep amounts small until it has.
- **Reorganized blocks.** The tool waits for 120 NYC confirmations, 3 BTC, 6 LTC,
  40 DOGE, 6 BCH, 6 DASH or 60 ZEC. That is not enough for a large swap on a
  chain that is cheap to attack.
- **Lost files.** `~/.nycswap` holds the only keys to the deposits, unencrypted.
  Back up the swap's file before you pay, and don't share it.
- **Changed messages.** Someone who can alter your chat could replace the offer
  or the reply with their own. Use a chat you trust and compare the swap id.
- **Walking away.** Either person can stop after the first deposit. Nobody loses
  coins, but Alice's NYC stays locked for 48 hours.
- **NYC and DOGE addresses look alike.** Swap addresses on both start with the
  same characters. Paying the wrong coin to one can lose it.
- **Fees.** Every claim or refund costs a normal network fee, taken from the
  coins received.

## How it works

Both deposits sit in the same contract, paid to a P2SH address:

```
IF    SIZE 32 EQUALVERIFY SHA256 <hash> EQUALVERIFY <claim key> CHECKSIG
ELSE  <time limit> CHECKSEQUENCEVERIFY or CHECKLOCKTIMEVERIFY DROP <refund key> CHECKSIG
ENDIF
```

Alice knows the secret behind `<hash>`. Claiming the BTC publishes it, and that
is what lets Bob claim the NYC.

NYC doesn't enforce CLTV (BIP65), so its side uses CSV (BIP68 and BIP112), whose
clock starts when the deposit is mined. Dogecoin and Zcash don't enforce CSV, so
the other side always uses CLTV with a fixed date. That is why NYC goes first:
Bob's date is picked after the NYC deposit is mined and its refund time is
known, so a payment that confirms late can't upset the order of the two refunds.
Limits are in time rather than blocks, so a change in mining speed doesn't move
them.

`SIZE 32` stops a secret that is valid on one chain and too long on the other.
Every swap file is written to disk before a payment address is shown.

## Tests

```
python3 test_unit.py
python3 test_regtest.py --nycd path/to/nycd BTC=path/to/bitcoind DOGE=path/to/dogecoind
```

The second one starts private NYC and coin nodes and runs whole swaps, refunds
and attempts to steal. It uses no real coins. For Zcash, give it `zebrad`.
