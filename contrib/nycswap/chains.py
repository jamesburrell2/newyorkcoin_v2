#!/usr/bin/env python3
# Copyright (c) 2026 The NewYorkCoin Core developers
# Distributed under the MIT software license, see the accompanying
# file COPYING or http://www.opensource.org/licenses/mit-license.php.
"""The coins nycswap knows, their addresses, and how to ask their nodes things."""

import base64
import http.client
import json
import os
import struct
import urllib.parse
from decimal import Decimal

from swaptx import hash160, hash256, secret_from_scriptsig

COIN = 100000000


class SwapError(Exception):
    pass


class Coin:
    def __init__(self, symbol, name, style, p2pkh, p2sh, block_seconds, confirmations,
                 fee_rate, genesis, cltv_height=0, hrp=None, cashaddr=None, extra_p2sh=(),
                 fork_block=None, not_block=None, test_p2pkh=b"\x6f", test_p2sh=b"\xc4", test_hrp=None,
                 smart_fee=False, min_output=1000):
        self.symbol, self.name, self.style = symbol, name, style
        self.p2pkh, self.p2sh = p2pkh, p2sh
        self.block_seconds, self.confirmations = block_seconds, confirmations
        self.fee_rate, self.genesis, self.cltv_height = fee_rate, genesis, cltv_height
        self.hrp, self.cashaddr, self.extra_p2sh = hrp, cashaddr, extra_p2sh
        self.fork_block, self.not_block = fork_block, not_block
        self.test_p2pkh, self.test_p2sh, self.test_hrp = test_p2pkh, test_p2sh, test_hrp
        self.smart_fee, self.min_output = smart_fee, min_output


# Fee rates are in the coin's smallest unit per byte. Confirmations are the
# least nycswap waits for before treating a deposit as real.
COINS = {c.symbol: c for c in [
    Coin("NYC", "NewYorkCoin", "legacy", b"\x3c", b"\x16", 30, 120, 100,
         "5597f25c062a3038c7fd815fe46c67dedfcb3c839fbc8e01ed4044540d08fe48",
         hrp="nyc", extra_p2sh=(b"\x34",), test_hrp="tnyc"),
    Coin("BTC", "Bitcoin", "legacy", b"\x00", b"\x05", 600, 3, 20,
         "000000000019d6689c085ae165831e934ff763ae46a2a6c172b3f1b60a8ce26f",
         cltv_height=388381, hrp="bc", test_hrp="bcrt", smart_fee=True,
         not_block=(478559, "000000000000000000651ef99cb9fcbe0dadde1d424bd9f15ff20136191a5eec")),
    Coin("LTC", "Litecoin", "legacy", b"\x30", b"\x32", 150, 6, 10,
         "12a765e31ffd4059bada1e25190f6e98c99d9714d334efa41a195a7e7e04bfe2",
         cltv_height=918684, hrp="ltc", extra_p2sh=(b"\x05",), test_hrp="rltc",
         test_p2sh=b"\x3a"),
    Coin("DOGE", "Dogecoin", "legacy", b"\x1e", b"\x16", 60, 40, 2000,
         "1a91e3dace36e2be3bf030a65679fe821aa1d6ef92e7c9902eb318182c355691",
         cltv_height=3464751, min_output=1000000),
    Coin("BCH", "Bitcoin Cash", "forkid", b"\x00", b"\x05", 600, 6, 2,
         "000000000019d6689c085ae165831e934ff763ae46a2a6c172b3f1b60a8ce26f",
         cltv_height=388381, cashaddr=("bitcoincash", "bchreg"),
         fork_block=(556767, "0000000000000000004626ff6e3b936941d341c5932ece4357eeccac44e6d56c")),
    Coin("DASH", "Dash", "legacy", b"\x4c", b"\x10", 150, 6, 10,
         "00000ffd590b1485b3caadc19b22e6379c733355108f107a430458cdf3407ab6",
         cltv_height=619382, test_p2pkh=b"\x8c", test_p2sh=b"\x13"),
    Coin("ZEC", "Zcash", "zip244", b"\x1c\xb8", b"\x1c\xbd", 25, 60, None,
         "00040fe8ec8471911baa1db1266ea15dd06b4a8a5c453883c000b031973dce08",
         test_p2pkh=b"\x1d\x25", test_p2sh=b"\x1c\xba"),
]}

# Other coins in the top 100 that keep coins as spendable outputs, and why the
# contract used here cannot run on them.
UNSUPPORTED = {
    "BSV": "Bitcoin SV removed both the P2SH address type and script time locks in 2020",
    "KAS": "Kaspa has suitable scripts, but its own transaction, signature and node formats",
    "ADA": "Cardano needs a Plutus smart contract instead of a Bitcoin script",
    "XMR": "Monero has no scripts, so it needs a different protocol (adaptor signatures)",
    "NIGHT": "Midnight needs its own zero-knowledge contract instead of a Bitcoin script",
}

# --- addresses ------------------------------------------------------------

B58 = "123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz"
B32 = "qpzry9x8gf2tvdw0s3jn54khce6mua7l"


def b58check_encode(payload):
    raw = payload + hash256(payload)[:4]
    n, out = int.from_bytes(raw, "big"), ""
    while n:
        n, r = divmod(n, 58)
        out = B58[r] + out
    return "1" * (len(raw) - len(raw.lstrip(b"\0"))) + out


def b58check_decode(text):
    n = 0
    for ch in text:
        if ch not in B58:
            return None
        n = n * 58 + B58.index(ch)
    raw = b"\0" * (len(text) - len(text.lstrip("1"))) + n.to_bytes((n.bit_length() + 7) // 8, "big")
    if len(raw) < 5 or hash256(raw[:-4])[:4] != raw[-4:]:
        return None
    return raw[:-4]


def _regroup(data, src, dst, pad):
    acc = bits = 0
    out = []
    for v in data:
        acc = (acc << src) | v
        bits += src
        while bits >= dst:
            bits -= dst
            out.append((acc >> bits) & ((1 << dst) - 1))
        acc &= (1 << bits) - 1
    if pad:
        if bits:
            out.append((acc << (dst - bits)) & ((1 << dst) - 1))
    elif bits >= src or acc:
        return None
    return out


def _bech32_polymod(values):
    chk = 1
    for v in values:
        top = chk >> 25
        chk = (chk & 0x1ffffff) << 5 ^ v
        for i, g in enumerate((0x3b6a57b2, 0x26508e6d, 0x1ea119fa, 0x3d4233dd, 0x2a1462b3)):
            chk ^= g if (top >> i) & 1 else 0
    return chk


def segwit_script(text, hrp):
    """scriptPubKey for a bech32 or bech32m address, or None."""
    if text.lower() != text and text.upper() != text:
        return None
    text = text.lower()
    if not text.startswith(hrp + "1") or len(text) > 90:
        return None
    data = [B32.find(c) for c in text[len(hrp) + 1:]]
    if -1 in data or len(data) < 8:
        return None
    expand = [ord(c) >> 5 for c in hrp] + [0] + [ord(c) & 31 for c in hrp]
    version = data[0]
    if version > 16 or _bech32_polymod(expand + data) != (1 if version == 0 else 0x2bc830a3):
        return None
    prog = _regroup(data[1:-6], 5, 8, False)
    if prog is None or not 2 <= len(prog) <= 40 or (version == 0 and len(prog) not in (20, 32)):
        return None
    if version == 1 and len(prog) != 32:
        return None
    return bytes([0x50 + version if version else 0, len(prog)]) + bytes(prog)


def _cash_polymod(values):
    c = 1
    for v in values:
        top = c >> 35
        c = (c & 0x07ffffffff) << 5 ^ v
        for i, g in enumerate((0x98f2bc8e61, 0x79b76d99e2, 0xf33e5fb3c4, 0xae2eabe2a8, 0x1e4f43e470)):
            c ^= g if (top >> i) & 1 else 0
    return c ^ 1


def cashaddr_encode(prefix, kind, h):
    data = _regroup(bytes([kind << 3]) + h, 8, 5, True)
    chk = _cash_polymod([ord(c) & 31 for c in prefix] + [0] + data + [0] * 8)
    return prefix + ":" + "".join(B32[d] for d in data + [(chk >> 5 * (7 - i)) & 31 for i in range(8)])


def cashaddr_decode(text, prefix):
    text = text.lower() if text.upper() == text else text
    body = text[len(prefix) + 1:] if text.startswith(prefix + ":") else text
    data = [B32.find(c) for c in body]
    if ":" in body or -1 in data or _cash_polymod([ord(c) & 31 for c in prefix] + [0] + data):
        return None
    raw = _regroup(data[:-8], 5, 8, False)
    # Version byte 0 is P2PKH and 8 is P2SH, both with a 20-byte hash.
    if not raw or len(raw) != 21 or raw[0] not in (0, 8):
        return None
    return raw[0] >> 3, bytes(raw[1:])


class Net:
    """A coin on one network: "main" or "regtest"."""

    def __init__(self, symbol, network):
        self.coin, self.main = COINS[symbol], network == "main"
        c = self.coin
        self.p2pkh = c.p2pkh if self.main else c.test_p2pkh
        self.p2sh = c.p2sh if self.main else c.test_p2sh
        self.hrp = c.hrp if self.main else c.test_hrp
        self.cash = c.cashaddr and c.cashaddr[0 if self.main else 1]

    def p2sh_address(self, redeem):
        h = hash160(redeem)
        return cashaddr_encode(self.cash, 1, h) if self.cash else b58check_encode(self.p2sh + h)

    def script_for(self, address, segwit_ok=True):
        """scriptPubKey that pays an address. Raises when it isn't this coin's."""
        address = address.strip()
        if self.cash:
            got = cashaddr_decode(address, self.cash)
            if got:
                return _p2sh(got[1]) if got[0] else _p2pkh(got[1])
        if self.hrp:
            got = segwit_script(address, self.hrp)
            if got:
                if not segwit_ok:
                    raise SwapError("SegWit is not active on %s yet, so coins sent to %s could be "
                                    "taken by anyone. Use a legacy address." % (self.coin.name, address))
                return got
        raw = b58check_decode(address)
        if raw and len(raw) == len(self.p2pkh) + 20 and raw[:-20] == self.p2pkh:
            return _p2pkh(raw[-20:])
        # The older shared prefixes (LTC "3...", NYC 52) are only read, never written.
        old = self.coin.extra_p2sh if self.main else (b"\xc4",) if self.coin.symbol != "DASH" else ()
        if raw and len(raw) == len(self.p2sh) + 20 and raw[:-20] in (self.p2sh,) + tuple(old):
            return _p2sh(raw[-20:])
        raise SwapError("%r is not a usable %s address" % (address, self.coin.name))


def _p2pkh(h):
    return b"\x76\xa9\x14" + h + b"\x88\xac"


def _p2sh(h):
    return b"\xa9\x14" + h + b"\x87"


# --- node access ----------------------------------------------------------


class RpcError(SwapError):
    def __init__(self, method, error):
        self.code = error.get("code") if isinstance(error, dict) else None
        self.text = str(error.get("message") if isinstance(error, dict) else error)
        super().__init__("%s: %s" % (method, self.text))


class NodeDown(SwapError):
    """The node could not be reached. Safe to try again."""


class Node:
    def __init__(self, symbol, network, conf):
        self.net, self.network = Net(symbol, network), network
        self.coin = self.net.coin
        url = urllib.parse.urlsplit(conf["url"])
        if url.scheme not in ("http", "https"):
            raise SwapError("%s node url must start with http:// or https://" % symbol)
        self.url, self.conf = url, conf

    def _auth(self):
        if self.conf.get("cookie"):
            with open(os.path.expanduser(self.conf["cookie"]), encoding="utf8") as f:
                login = f.read().strip()
        elif self.conf.get("user") is not None:
            login = "%s:%s" % (self.conf["user"], self.conf.get("password", ""))
        else:
            return {}
        return {"Authorization": "Basic " + base64.b64encode(login.encode()).decode()}

    def rpc(self, method, *params):
        cls = http.client.HTTPSConnection if self.url.scheme == "https" else http.client.HTTPConnection
        conn = cls(self.url.hostname, self.url.port, timeout=60)
        try:
            headers = {"Content-Type": "application/json"}
            headers.update(self._auth())
            conn.request("POST", self.url.path or "/", json.dumps(
                {"jsonrpc": "1.0", "id": "nycswap", "method": method, "params": params}), headers)
            resp = conn.getresponse()
            body = resp.read()
        except (OSError, http.client.HTTPException) as e:
            raise NodeDown("cannot reach the %s node: %s" % (self.coin.symbol, e))
        finally:
            conn.close()
        if resp.status in (401, 403):
            raise SwapError("the %s node refused the login" % self.coin.symbol)
        try:
            reply = json.loads(body, parse_float=Decimal)
        except ValueError:
            raise NodeDown("the %s node sent an unreadable reply (HTTP %d)" % (self.coin.symbol, resp.status))
        if reply.get("error"):
            if reply["error"].get("code") == -28:
                raise NodeDown("the %s node is still starting" % self.coin.symbol)
            raise RpcError(method, reply["error"])
        return reply["result"]

    # Everything below uses only calls that Core-family nodes and Zebra share.

    def height(self):
        return self.rpc("getblockcount")

    def header(self, block_hash):
        return self.rpc("getblockheader", block_hash, True)

    def median_time(self, height):
        """Median time past of the block at this height (BIP113)."""
        times, h = [], self.rpc("getblockhash", height)
        while h and len(times) < 11:
            head = self.header(h)
            times.append(head["time"])
            h = head.get("previousblockhash") if head["height"] > 0 else None
        return sorted(times)[len(times) // 2]

    def check(self, now):
        """Refuse to go on with the wrong chain, a stale node, or missing lock rules."""
        info = self.rpc("getblockchaininfo")
        c, height = self.coin, self.height()
        is_main = info["chain"] == "main"
        if is_main != (self.network == "main"):
            raise SwapError("the %s node is on network %r" % (c.symbol, info["chain"]))
        if is_main:
            if self.rpc("getblockhash", 0) != c.genesis:
                raise SwapError("the node set for %s is a different coin" % c.symbol)
            if c.fork_block and self.rpc("getblockhash", c.fork_block[0]) != c.fork_block[1]:
                raise SwapError("the node set for %s follows a different fork" % c.symbol)
            if c.not_block and self.rpc("getblockhash", c.not_block[0]) == c.not_block[1]:
                raise SwapError("the node set for %s follows a different fork" % c.symbol)
            if info.get("initialblockdownload"):
                raise NodeDown("the %s node is still syncing" % c.symbol)
            age = now - self.header(self.rpc("getblockhash", height))["time"]
            if not -7200 <= age <= 3 * 3600:
                raise NodeDown("the newest %s block is %d minutes from this computer's clock. The node "
                               "is behind or the clock is wrong." % (c.symbol, age // 60))
            if height < c.cltv_height:
                raise SwapError("%s time locks are not active at block %d" % (c.symbol, height))
        if c.symbol == "NYC":
            csv = (info.get("softforks") or {}).get("csv") or {}
            if not csv.get("active"):
                raise SwapError("this NewYorkCoin node does not enforce CSV time locks yet. "
                                "NewYorkCoin Core v2 past block 13,000,000 is required.")
        return info

    def segwit_active(self):
        if self.coin.symbol != "NYC":
            return True
        forks = self.rpc("getblockchaininfo").get("softforks") or {}
        return bool((forks.get("segwit") or {}).get("active"))

    def output(self, txid, vout, mempool):
        """An unspent output as {value, spk, confirmations}, or None if spent or unknown."""
        got = self.rpc("gettxout", txid, vout, mempool)
        if not got:
            return None
        return {"value": int(Decimal(got["value"]) * COIN), "spk": got["scriptPubKey"]["hex"],
                "confirmations": got["confirmations"]}

    def raw_block(self, block_hash):
        return self.rpc("getblock", block_hash, 0)

    def deposits_in(self, height, spk):
        """Every output in one block that pays the script."""
        h = self.rpc("getblockhash", height)
        if (bytes([len(spk)]) + spk).hex() not in self.raw_block(h):
            return []
        found = []
        for tx in self.rpc("getblock", h, 2)["tx"]:
            for i, out in enumerate(tx["vout"]):
                if out["scriptPubKey"].get("hex") == spk.hex():
                    found.append({"txid": tx["txid"], "vout": out.get("n", i), "height": height,
                                  "block": h, "value": int(Decimal(out["value"]) * COIN)})
        return found

    @staticmethod
    def _scriptsig_after(raw_hex, outpoint):
        at = raw_hex.find(outpoint)
        while at >= 0:
            if at % 2 == 0:
                rest = bytes.fromhex(raw_hex[at + 72:at + 72 + 2 * 600])
                if rest and rest[0] == 0xfd:
                    size, start = struct.unpack("<H", rest[1:3])[0], 3
                else:
                    size, start = (rest[0] if rest else 0), 1
                return rest[start:start + size]
            at = raw_hex.find(outpoint, at + 1)
        return None

    def spend_in(self, height, txid, vout, secret_hash):
        """How a block spends an output: None, or {txid, secret or None}."""
        outpoint = bytes.fromhex(txid)[::-1].hex() + struct.pack("<I", vout).hex()
        h = self.rpc("getblockhash", height)
        sig = self._scriptsig_after(self.raw_block(h), outpoint)
        if sig is None:
            return None
        secret, spender = secret_from_scriptsig(sig, secret_hash), None
        for tx in self.rpc("getblock", h, 2)["tx"]:
            if any(i.get("txid") == txid and i.get("vout") == vout for i in tx["vin"]):
                spender = tx["txid"]
        return {"txid": spender, "secret": secret and secret.hex(), "height": height, "block": h}

    def pending_secret(self, txid, vout, secret_hash):
        """Look for the secret in a claim that isn't in a block yet. Best effort."""
        outpoint = bytes.fromhex(txid)[::-1].hex() + struct.pack("<I", vout).hex()
        try:
            try:
                got = self.rpc("gettxspendingprevout", [{"txid": txid, "vout": vout}])
                ids = [got[0]["spendingtxid"]] if got and got[0].get("spendingtxid") else []
            except RpcError:
                ids = self.rpc("getrawmempool")[:5000]
            for i in ids:
                try:
                    sig = self._scriptsig_after(self.rpc("getrawtransaction", i, 0), outpoint)
                except RpcError:
                    continue
                if sig is not None:
                    return secret_from_scriptsig(sig, secret_hash)
        except RpcError:
            pass
        return None

    def fee_rate(self):
        c = self.coin
        if c.smart_fee:
            try:
                got = self.rpc("estimatesmartfee", 3).get("feerate")
                if got:
                    return max(2, int(Decimal(got) * COIN / 1000) + 1)
            except RpcError:
                pass
        return c.fee_rate

    def branch_id(self):
        if self.coin.style != "zip244":
            return None
        return int(self.rpc("getblockchaininfo")["consensus"]["nextblock"], 16)

    def broadcast(self, raw):
        return self.rpc("sendrawtransaction", raw.hex())
