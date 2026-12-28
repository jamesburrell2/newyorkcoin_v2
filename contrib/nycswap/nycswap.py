#!/usr/bin/env python3
# Copyright (c) 2026 The NewYorkCoin Core developers
# Distributed under the MIT software license, see the accompanying
# file COPYING or http://www.opensource.org/licenses/mit-license.php.
"""Swap NewYorkCoin directly for BTC, LTC, DOGE, BCH, DASH or ZEC.

See README.md in this directory for how a swap works and what can go wrong.
"""

import argparse
import base64
import contextlib
import json
import os
import sys
import time
from datetime import datetime, timezone
from decimal import Decimal, InvalidOperation

import swaptx
from chains import COIN, COINS, UNSUPPORTED, Node, NodeDown, RpcError, SwapError, p2pkh_script
from swaptx import Spend, hash160, hash256, is_pubkey, new_key, p2sh_script, pubkey, sha256

HOUR = 3600
NYC_FEE = 100000       # fixed, because both people must build the same NYC refund
STAGING_CONFIRMATIONS = 6


class Policy:
    """Time limits, in seconds. Tests shorten them. Nothing on the command line does."""
    nyc_lock = 48 * HOUR       # NYC refund, counted from when the deposit is prepared
    gap = 24 * HOUR            # the other coin's refund opens this long before the NYC refund
    min_coin_lock = 10 * HOUR  # don't lock NYC with less than this left on the coin
    last_pay = 8 * HOUR        # don't tell anyone to pay the coin with less than this left
    claim_window = 4 * HOUR    # don't reveal the secret with less than this left
    max_nyc_lock = 7 * 24 * HOUR


def amount(text):
    try:
        value = Decimal(text) * COIN
        if not value.is_finite() or value != value.to_integral_value() or value <= 0:
            raise InvalidOperation
    except InvalidOperation:
        raise SwapError("%r is not a valid amount" % text)
    return int(value)


def show(value):
    return format((Decimal(value) / COIN).normalize(), "f")


def when(ts):
    return datetime.fromtimestamp(ts, timezone.utc).strftime("%Y-%m-%d %H:%M UTC")


# --- messages the two people send each other ------------------------------


def pack(kind, body):
    raw = json.dumps(body, sort_keys=True, separators=(",", ":")).encode()
    return "nycswap1-%s-%s" % (kind, base64.urlsafe_b64encode(raw + sha256(raw)[:4]).decode().rstrip("="))


def unpack(text, kind):
    text = "".join(text.split())
    head = "nycswap1-%s-" % kind
    if not text.startswith(head):
        raise SwapError("this is not a nycswap %r message" % kind)
    try:
        raw = base64.urlsafe_b64decode(text[len(head):] + "=" * (-len(text[len(head):]) % 4))
        if sha256(raw[:-4])[:4] != raw[-4:]:
            raise ValueError
        body = json.loads(raw[:-4])
        if not isinstance(body, dict):
            raise ValueError
        return body
    except ValueError:
        raise SwapError("the message is damaged or incomplete. Copy all of it again.")


def _hex(body, name, size):
    try:
        got = bytes.fromhex(body[name])
    except (KeyError, TypeError, ValueError):
        got = b""
    if len(got) != size:
        raise SwapError("the message has a bad %s" % name)
    return got


def _pub(body, name):
    if not is_pubkey(_hex(body, name, 33)):
        raise SwapError("the message has a bad %s" % name)
    return body[name]


def _script(body, name):
    text = body.get(name)
    if not isinstance(text, str) or not 44 <= len(text) <= 84 or text != text.lower():
        raise SwapError("the message has a bad %s" % name)
    return _hex(body, name, len(text) // 2).hex()


def _int(body, name, low, high):
    v = body.get(name)
    if type(v) is not int or not low <= v <= high:
        raise SwapError("the message has a bad %s" % name)
    return v


# --- saved swaps ----------------------------------------------------------


class Store:
    """One private file per swap, always on disk before anyone is told to pay."""

    def __init__(self, home):
        self.home = home
        os.makedirs(home, mode=0o700, exist_ok=True)

    def path(self, swap_id):
        if not swap_id or any(c not in "0123456789abcdef" for c in swap_id):
            raise SwapError("%r is not a swap id" % swap_id)
        return os.path.join(self.home, swap_id + ".swap.json")

    def save(self, s):
        path = self.path(s["id"])
        tmp = path + ".tmp"
        with contextlib.suppress(FileNotFoundError):
            os.unlink(tmp)
        fd = os.open(tmp, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
        with os.fdopen(fd, "w", encoding="utf8") as f:
            json.dump(s, f, indent=1, sort_keys=True)
            f.flush()
            os.fsync(f.fileno())
        os.replace(tmp, path)
        if os.name == "posix":  # make the rename itself survive a power cut
            d = os.open(self.home, os.O_RDONLY)
            try:
                os.fsync(d)
            finally:
                os.close(d)

    def load(self, swap_id):
        try:
            with open(self.path(swap_id), encoding="utf8") as f:
                return json.load(f)
        except FileNotFoundError:
            raise SwapError("no swap %s in %s" % (swap_id, self.home))

    def ids(self):
        return sorted(n[:-10] for n in os.listdir(self.home) if n.endswith(".swap.json"))

    @contextlib.contextmanager
    def lock(self, swap_id):
        """Keep two copies of nycswap from writing the same swap."""
        with open(self.path(swap_id) + ".lock", "a+") as f:
            give_up = time.monotonic() + 120
            while True:
                try:
                    if os.name == "nt":
                        import msvcrt
                        f.seek(0)
                        msvcrt.locking(f.fileno(), msvcrt.LK_NBLCK, 1)
                    else:
                        import fcntl
                        fcntl.flock(f, fcntl.LOCK_EX | fcntl.LOCK_NB)
                    break
                except OSError:
                    if time.monotonic() > give_up:
                        raise SwapError("another nycswap is working on swap %s" % swap_id)
                    time.sleep(0.5)
            yield


# --- the swap -------------------------------------------------------------


class Swap:
    """One side of a swap.

    The maker sells NYC, knows the secret and always deposits first. The taker
    sells the other coin.

    Both refunds have fixed dates, and the coin's always comes a day before the
    NYC's, so a deposit that confirms late can't change their order. The maker
    first pays NYC to an address only the maker controls. The deposit is built
    from that but held back until the taker has signed its refund, so NYC is
    never locked without a way out.
    """

    def __init__(self, state, nodes, store, now=time.time, policy=Policy):
        self.s, self.store, self.policy = state, store, policy
        self.now = lambda: int(now())
        self.nyc, self.coin = nodes["NYC"], nodes[state["coin"]]
        self.fee_rate = None  # set to override the fee of a first claim or refund

    def save(self):
        self.store.save(self.s)

    # contracts

    def nyc_contract(self):
        s = self.s
        return swaptx.nyc_contract(bytes.fromhex(s["hash"]), bytes.fromhex(s["nyc_claim_pub"]),
                                   bytes.fromhex(s["nyc_refund_pub"]))

    def coin_deadline(self):
        return self.s["nyc_deadline"] - self.policy.gap

    def coin_contract(self):
        s = self.s
        return swaptx.coin_contract(bytes.fromhex(s["hash"]), bytes.fromhex(s["coin_claim_pub"]),
                                    bytes.fromhex(s["coin_refund_pub"]), self.coin_deadline())

    def nyc_refund(self, txid):
        """The NYC refund for a deposit. Both people build it and must get the same bytes."""
        s, redeem = self.s, self.nyc_contract()
        return Spend("legacy", txid, 0, s["nyc_amount"], p2sh_script(redeem), redeem,
                     bytes.fromhex(s["nyc_refund_spk"]), s["nyc_amount"] - NYC_FEE,
                     locktime=s["nyc_deadline"])

    def side(self, which):
        """(node, redeem script, agreed amount) for "nyc" or "coin"."""
        if which == "nyc":
            return self.nyc, self.nyc_contract(), self.s["nyc_amount"]
        return self.coin, self.coin_contract(), self.s["coin_amount"]

    def address(self, which):
        node, redeem, _ = self.side(which)
        return node.net.p2sh_address(redeem)

    # chain watching

    def find_deposit(self, which):
        """The deposit on one side, or None. Survives restarts and reorgs."""
        s, (node, redeem, want) = self.s, self.side(which)
        seen, cursor = s.get(which + "_deposit"), which + "_scan"
        tip = node.height()
        if seen:
            if seen["height"] <= tip and node.rpc("getblockhash", seen["height"]) == seen["block"]:
                return dict(seen, confirmations=tip - seen["height"] + 1)
            s[which + "_deposit"] = s[which + "_spend"] = None
            s[cursor] = max(s[which + "_start"], seen["height"] - 200)
        for h in range(s[cursor], tip + 1):
            for d in node.deposits_in(h, p2sh_script(redeem)):
                if d["value"] >= want:
                    s[which + "_deposit"] = d
                    self.save()
                    return dict(d, confirmations=tip - h + 1)
                note = "%s:%d paid only %s" % (d["txid"], d["vout"], show(d["value"]))
                if note not in s["notes"]:
                    s["notes"].append(note)
            # Stay a little behind the tip so that a reorg can't hide a deposit.
            s[cursor] = max(s[which + "_start"], h - 2 * node.coin.confirmations)
        self.save()
        return None

    def find_spend(self, which, deposit):
        """How a deposit was spent, or None while it is unspent."""
        s, (node, _, _) = self.s, self.side(which)
        seen, cursor = s.get(which + "_spend"), which + "_spend_scan"
        tip = node.height()
        if seen:
            if seen["height"] <= tip and node.rpc("getblockhash", seen["height"]) == seen["block"]:
                return dict(seen, confirmations=tip - seen["height"] + 1)
            s[which + "_spend"], s[cursor] = None, deposit["height"]
        if node.output(deposit["txid"], deposit["vout"], False):
            return None
        for h in range(max(deposit["height"], s.get(cursor) or 0), tip + 1):
            got = node.spend_in(h, deposit["txid"], deposit["vout"], bytes.fromhex(s["hash"]))
            if got:
                s[which + "_spend"] = got
                self.save()
                return dict(got, confirmations=tip - h + 1)
            s[cursor] = max(deposit["height"], h - 2 * node.coin.confirmations)
        return None

    # spending

    def _spend(self, which, deposit, kind, fee_rate=None):
        s, (node, redeem, _) = self.s, self.side(which)
        key = bytes.fromhex(s["%s_%s_key" % (which, kind)])
        if (which, kind) == ("nyc", "refund"):
            sig = s["refund_signatures"].get(deposit["txid"])
            if not sig:
                raise SwapError("the other person has not signed the refund for this deposit yet")
            return self.nyc_refund(deposit["txid"]).joint_refund(key, bytes.fromhex(sig))
        to = node.net.script_for(s[which + "_payout"])
        extra = {"locktime": self.coin_deadline()} if kind == "refund" else {}
        branch = node.branch_id()

        def build(fee):
            tx = Spend(node.coin.style, deposit["txid"], deposit["vout"], deposit["value"],
                       p2sh_script(redeem), redeem, to, deposit["value"] - fee, branch_id=branch, **extra)
            return tx.claim(key, bytes.fromhex(s["secret"])) if kind == "claim" else tx.refund(key)

        size = len(build(0)) + 2  # signatures vary by a byte or two
        if node.coin.style == "zip244":
            fee = 5000 * max(2, -(-(size - 60) // 150))  # ZIP 317
        else:
            fee = size * (fee_rate or (which == "coin" and self.fee_rate) or node.fee_rate())
        if deposit["value"] - fee < node.coin.min_output or fee * 4 > deposit["value"]:
            raise SwapError("a %s fee of %s is too much of this %s deposit. Wait for lower fees, or set "
                            "one with run --fee-rate." % (s_name(node), show(fee), show(deposit["value"])))
        return build(fee)

    def send(self, which, deposit, kind, fee_rate=None):
        """Sign, save, then broadcast. Sending the same spend twice is harmless."""
        s, node = self.s, self.side(which)[0]
        slot = "%s_%s_tx" % (which, kind)
        if fee_rate or not s.get(slot):
            s[slot] = self._spend(which, deposit, kind, fee_rate).hex()
            self.save()
        try:
            return node.broadcast(bytes.fromhex(s[slot]))
        except RpcError as e:
            if any(t in e.text.lower() for t in ("already", "txn-same", "in mempool")):
                return None
            if node.coin.style == "zip244":
                s[slot] = None  # a network upgrade changes what Zcash signatures commit to
                self.save()
            raise

    # what each side does next: returns (done, message)

    def step(self):
        s = self.s
        if s.get("finished"):
            return True, s["finished"]
        now = self.now()
        self.coin.check(now)
        try:
            self.nyc.check(now)
        except SwapError:
            # Trouble on the NYC side must not stop a taker from getting coins back.
            if s["role"] == "taker" and s.get("coin_deposit") and now >= self.coin_deadline():
                refund = self.taker_refund()
                if refund:
                    return refund
            raise
        return self.maker_step() if s["role"] == "maker" else self.taker_step()

    def finish(self, text):
        self.s["finished"] = text
        self.save()
        return True, text

    def _settling(self, which, spend, text):
        need = self.side(which)[0].coin.confirmations
        if spend["confirmations"] >= need:
            return self.finish(text)
        return False, "%s Waiting for confirmations (%d of %d)." % (text, spend["confirmations"], need)

    # the maker's NYC, before it is locked

    def staging_script(self):
        return p2pkh_script(hash160(bytes.fromhex(self.s["stage_pub"])))

    def staging_payments(self):
        """Unspent payments to the maker's own waiting address."""
        s, node, tip = self.s, self.nyc, self.nyc.height()
        for h in range(s["stage_scan"], tip + 1):
            for d in node.deposits_in(h, self.staging_script()):
                if d not in s["staged"]:
                    s["staged"].append(d)
        s["stage_scan"] = max(s["nyc_start"], tip - 200)
        self.save()
        out = []
        for d in s["staged"]:
            live = node.output(d["txid"], d["vout"], True)
            if live:
                out.append(dict(d, confirmations=live["confirmations"]))
        return out

    def prepare_deposit(self, stage):
        """Build the NYC deposit and save it, without sending it."""
        s = self.s
        change = stage["value"] - s["nyc_amount"] - NYC_FEE
        tx = Spend("legacy", stage["txid"], stage["vout"], stage["value"], self.staging_script(),
                   self.staging_script(), p2sh_script(self.nyc_contract()), s["nyc_amount"],
                   extra_outputs=[(change, bytes.fromhex(s["nyc_refund_spk"]))] if change > NYC_FEE else ())
        raw = tx.plain(bytes.fromhex(s["stage_key"]))
        s.update(fund_tx=raw.hex(), fund_txid=hash256(raw)[::-1].hex(),
                 nyc_deadline=self.now() + self.policy.nyc_lock)
        s["coin_start"] = s["coin_scan"] = max(0, self.coin.height() - 1)
        self.save()

    def maker_lock_step(self):
        """Everything up to sending the NYC deposit."""
        s, p = self.s, self.policy
        if s.get("fund_txid") and self.coin_deadline() - self.now() < p.min_coin_lock:
            return False, ("This swap took too long to set up, so your NYC will not be locked. Run the sweep "
                           "command to get it back, then make a new offer.")
        if not s.get("fund_txid"):
            need = s["nyc_amount"] + NYC_FEE
            good = [d for d in self.staging_payments() if d["value"] >= need]
            if not good:
                return False, ("Pay %s NYC in one payment to %s\nThis is your own waiting address: until the next "
                               "step only you can move it, and the sweep command returns it. It takes NYC only. "
                               "Coins of any other kind can be lost."
                               % (show(need), self.nyc.net.p2pkh_address(bytes.fromhex(s["stage_pub"]))))
            if good[0]["confirmations"] < STAGING_CONFIRMATIONS:
                return False, "NYC payment found, %d of %d confirmations." % (
                    good[0]["confirmations"], STAGING_CONFIRMATIONS)
            self.prepare_deposit(good[0])
        if s["fund_txid"] not in s["refund_signatures"]:
            return False, ("Your NYC is ready to lock. Send this message to the other person, then import the "
                           "signature they send back:\n%s" % self.lock_message(s["fund_txid"]))
        s["fund_sent"] = True  # saved first: from here on the deposit may exist
        self.save()
        self._push_deposit()
        return False, "NYC deposit sent. Waiting for it to be mined."

    def _push_deposit(self):
        try:
            self.nyc.broadcast(bytes.fromhex(self.s["fund_tx"]))
        except RpcError as e:
            if "already" not in e.text.lower() and "in mempool" not in e.text.lower():
                raise

    # the steps

    def maker_step(self):
        s, p = self.s, self.policy
        sym = s["coin"]
        if not s.get("nyc_claim_pub"):
            return False, "Send the offer to the other person, then import the reply they send back."
        if not s.get("fund_sent"):
            return self.maker_lock_step()
        dep = self.find_deposit("nyc")
        if not dep:
            self._push_deposit()
            return False, "NYC deposit sent. Waiting for it to be mined."
        opens, deadline = s["nyc_deadline"], self.coin_deadline()
        unsigned = dep["txid"] not in s["refund_signatures"]

        coin_dep = self.find_deposit("coin")
        if coin_dep:
            spend = self.find_spend("coin", coin_dep)
            if spend and spend["secret"]:
                return self._settling("coin", spend, "Swap complete: you claimed the %s." % sym)
            if not spend:
                if s.get("coin_claim_tx"):  # the secret is out, so keep pushing
                    self.send("coin", coin_dep, "claim")
                    return False, ("Your %s claim is waiting to be mined. It must confirm before %s. If it is "
                                   "slow, run: claim %s --fee-rate N" % (sym, when(deadline), s["id"]))
                need = self.coin.coin.confirmations
                if deadline - self.now() >= p.claim_window:
                    if coin_dep["confirmations"] < need:
                        return False, "%s deposit found, %d of %d confirmations." % (
                            sym, coin_dep["confirmations"], need)
                    self.send("coin", coin_dep, "claim")
                    return False, "Claimed the %s. Waiting for the claim to be mined." % sym

        spend = self.find_spend("nyc", dep)
        if spend:
            if spend["secret"]:
                return self._settling("nyc", spend, "The other person claimed the NYC.")
            return self._settling("nyc", spend, "Swap cancelled: your NYC was refunded.")
        if unsigned:
            return False, ("A miner changed your NYC deposit's id, so its refund needs a new signature. Send this "
                           "message to the other person, then import what they send back:\n%s"
                           % self.lock_message(dep["txid"]))
        if self.nyc.median_time(self.nyc.height()) > opens:
            self.send("nyc", dep, "refund")
            return False, "The swap did not finish in time. NYC refund sent, waiting for it to be mined."
        if coin_dep:
            return False, ("Not claiming: too little time is left on the %s deposit to do it safely. "
                           "Your NYC refund opens %s." % (sym, when(opens)))
        need = self.nyc.coin.confirmations
        if dep["confirmations"] < need:
            return False, "NYC deposit found, %d of %d confirmations." % (dep["confirmations"], need)
        return False, ("Your NYC is locked. Waiting for the %s deposit. If it never comes, your NYC refund "
                       "opens %s." % (sym, when(opens)))

    def taker_step(self):
        s, p = self.s, self.policy
        sym = s["coin"]
        if not s.get("nyc_deadline"):
            return False, "Send your reply to the other person, then import the lock message they send back."
        deadline = self.coin_deadline()
        coin_dep = self.find_deposit("coin")
        dep = self.find_deposit("nyc")
        if not coin_dep:
            left = deadline - self.now()
            if left < p.last_pay:
                return False, ("Too late to pay the %s safely. If you have not paid, stop here: you have lost "
                               "nothing. If you have, keep this running to get it back after %s."
                               % (sym, when(deadline)))
            if not dep:
                return False, "Waiting for the other person's NYC deposit. Don't pay anything yet."
            if self.find_spend("nyc", dep):
                return False, "Do NOT pay. The NYC deposit has already been spent."
            need = self.nyc.coin.confirmations
            if dep["confirmations"] < need:
                return False, "NYC deposit found, %d of %d confirmations. Don't pay anything yet." % (
                    dep["confirmations"], need)
            return False, ("The NYC deposit is good. Pay exactly %s %s to %s before %s.\nThis address takes %s "
                           "only. Keep nycswap running until the swap is done."
                           % (show(s["coin_amount"]), sym, self.address("coin"), when(deadline - p.last_pay), sym))

        spend = self.find_spend("coin", coin_dep)
        if not s.get("secret"):
            secret = spend and spend["secret"]
            if not spend and not self.coin.output(coin_dep["txid"], coin_dep["vout"], True):
                got = self.coin.pending_secret(coin_dep["txid"], coin_dep["vout"], bytes.fromhex(s["hash"]))
                secret = got and got.hex()
            if secret:
                self.learn(secret)
        if s.get("secret") and dep:
            got = self.find_spend("nyc", dep)
            if got and got["secret"]:
                return self._settling("nyc", got, "Swap complete: you claimed the NYC.")
            if got:
                return self._settling("nyc", got, "The NYC was refunded to the other person before your claim "
                                                  "was mined.")
            self.send("nyc", dep, "claim")
            return False, "The other person claimed the %s. Your NYC claim is sent, waiting for it to be mined." % sym
        return self.taker_refund() or (False, (
            "Your %s is locked, %d confirmations. Waiting for the other person to claim it. If they don't, your "
            "refund opens about %s. Keep nycswap running." % (sym, coin_dep["confirmations"], when(deadline))))

    def taker_refund(self):
        """Take the coin deposit back once its deadline has passed. None when there is nothing to do."""
        s = self.s
        dep = self.find_deposit("coin")
        if not dep:
            return None
        spend = self.find_spend("coin", dep)
        if spend and not spend["secret"]:
            return self._settling("coin", spend, "Swap cancelled: your %s was refunded." % s["coin"])
        if spend or self.coin.median_time(self.coin.height()) <= self.coin_deadline():
            return None
        self.send("coin", dep, "refund")
        return False, "The swap did not finish in time. %s refund sent, waiting for it to be mined." % s["coin"]

    def sweep(self):
        """Take back coins the swap did not use: unlocked NYC, wrong amounts and double payments."""
        return self._sweep_nyc() if self.s["role"] == "maker" else self._sweep_coin()

    def _sweep_nyc(self):
        s, out = self.s, []
        if not s.get("stage_scan"):
            return out
        locking = s.get("fund_sent") and bytes.fromhex(s["fund_tx"])
        for d in self.staging_payments():
            if locking and bytes.fromhex(d["txid"])[::-1] in locking:
                self._push_deposit()  # this one is the deposit itself, on its way
                continue
            tx = Spend("legacy", d["txid"], d["vout"], d["value"], self.staging_script(), self.staging_script(),
                       bytes.fromhex(s["nyc_refund_spk"]), d["value"] - NYC_FEE)
            out.append("%s NYC returned in %s" % (show(d["value"]), self.nyc.broadcast(
                tx.plain(bytes.fromhex(s["stage_key"])))))
        if out and not locking:
            self.finish("Swap cancelled: your NYC was returned before it was locked.")
        return out

    def _sweep_coin(self):
        s, node, out = self.s, self.coin, []
        if not s.get("nyc_deadline"):
            return out
        redeem, used, tip = self.coin_contract(), s.get("coin_deposit") or {}, node.height()
        open_now = node.median_time(tip) > self.coin_deadline()
        for h in range(s["coin_start"], tip + 1):
            for d in node.deposits_in(h, p2sh_script(redeem)):
                if (d["txid"], d["vout"]) == (used.get("txid"), used.get("vout")) or \
                        not node.output(d["txid"], d["vout"], True):
                    continue
                if open_now:
                    out.append("%s %s refunded in %s" % (show(d["value"]), s["coin"],
                                                         node.broadcast(self._spend("coin", d, "refund"))))
                else:
                    out.append("%s %s can be refunded after %s" % (show(d["value"]), s["coin"],
                                                                  when(self.coin_deadline())))
        return out

    def learn(self, secret_hex):
        raw = bytes.fromhex(secret_hex)
        if len(raw) != 32 or sha256(raw).hex() != self.s["hash"]:
            raise SwapError("that is not this swap's secret")
        self.s["secret"] = secret_hex
        self.save()

    # messages

    def offer_message(self):
        s = self.s
        return pack("offer", {k: s[k] for k in ("network", "coin", "hash", "nyc_amount", "coin_amount",
                                                "nyc_refund_pub", "nyc_refund_spk", "coin_claim_pub")})

    def accept_message(self):
        s = self.s
        return pack("accept", dict({k: s[k] for k in ("hash", "nyc_claim_pub", "coin_refund_pub")},
                                   terms=self.terms()))

    def terms(self):
        """A digest of everything agreed, so that a changed message is noticed."""
        s = self.s
        return sha256(json.dumps([s[k] for k in (
            "network", "coin", "hash", "nyc_amount", "coin_amount", "nyc_refund_pub", "nyc_refund_spk",
            "coin_claim_pub", "nyc_claim_pub", "coin_refund_pub")]).encode()).hex()

    def lock_message(self, txid):
        return pack("lock", {"hash": self.s["hash"], "txid": txid, "nyc_deadline": self.s["nyc_deadline"],
                             "terms": self.terms()})

    def import_message(self, text):
        """Read a message. Returns a message to send back, if there is one."""
        kind = "".join(text.split())[len("nycswap1-"):].split("-")[0]
        wanted = {"maker": ("accept", "signature"), "taker": ("lock",)}[self.s["role"]]
        if kind not in wanted:
            raise SwapError("expected a message of type: %s" % " or ".join(wanted))
        body = unpack(text, kind)
        if body.get("hash") != self.s["hash"]:
            raise SwapError("this message belongs to a different swap")
        return getattr(self, "_import_" + kind)(body)

    def _import_accept(self, body):
        s = self.s
        new = {"nyc_claim_pub": _pub(body, "nyc_claim_pub"), "coin_refund_pub": _pub(body, "coin_refund_pub")}
        if s.get("nyc_claim_pub"):
            if any(s[k] != v for k, v in new.items()):
                raise SwapError("this swap was already accepted with different keys")
            return
        self.nyc.check(self.now())
        s.update(new)
        if body.get("terms") != self.terms():
            raise SwapError("the reply was made for different swap terms")
        s["nyc_start"] = s["nyc_scan"] = s["stage_scan"] = max(1, self.nyc.height() - 1)
        self.save()

    def _import_lock(self, body):
        """Sign the maker's refund. It can only be used after the NYC deadline."""
        s, p = self.s, self.policy
        if body.get("terms") != self.terms():
            raise SwapError("the message was made for different swap terms")
        txid = _hex(body, "txid", 32).hex()
        deadline = _int(body, "nyc_deadline", swaptx.LOCKTIME_THRESHOLD, 0xfffffffe)
        if s.get("nyc_deadline"):
            # Signing a second date would hand the maker an NYC refund that opens before
            # the date this side relies on, and with it a way to take both deposits.
            if deadline != s["nyc_deadline"]:
                raise SwapError("a refund with a different deadline was already signed. Start a new swap.")
        else:
            left = deadline - p.gap - self.now()
            if left < p.min_coin_lock or deadline - self.now() > p.max_nyc_lock:
                raise SwapError("the deadline in this message is not safe. Check that both clocks are right, "
                                "then ask the other person for a new offer.")
            self.coin.check(self.now())
            s["nyc_deadline"] = deadline
            s["coin_start"] = s["coin_scan"] = max(0, self.coin.height() - 1)
        self.save()
        sig = self.nyc_refund(txid).signature(bytes.fromhex(s["nyc_claim_key"]))
        return pack("signature", {"hash": s["hash"], "txid": txid, "signature": sig.hex()})

    def _import_signature(self, body):
        s = self.s
        txid = _hex(body, "txid", 32).hex()
        if not s.get("nyc_deadline"):
            raise SwapError("this swap has not sent a lock message yet")
        try:
            sig = bytes.fromhex(body["signature"])
        except (KeyError, TypeError, ValueError):
            sig = b""
        digest, hash_type = self.nyc_refund(txid).digest()
        if sig[-1:] != bytes([hash_type]) or not swaptx.verify(bytes.fromhex(s["nyc_claim_pub"]), digest, sig[:-1]):
            raise SwapError("the signature is not valid for this refund. It may be for an older lock message.")
        s["refund_signatures"][txid] = sig.hex()
        self.save()


def s_name(node):
    return node.coin.symbol


def check_amounts(coin, nyc_amount, coin_amount):
    """Turn away swaps that fees would eat, before anyone deposits."""
    for sym, value in (("NYC", nyc_amount), (coin, coin_amount)):
        c = COINS[sym]
        least = 20 * (400 * c.fee_rate if c.fee_rate else 15000)
        if value < max(least, c.min_output * 2):
            raise SwapError("%s %s is too small to swap: fees would take too much of it. The least is %s."
                            % (show(value), sym, show(max(least, c.min_output * 2))))


def _blank(role, network, coin):
    return {"version": 1, "role": role, "network": network, "coin": coin, "notes": []}


def make_offer(store, nodes, network, coin, nyc_amount, coin_amount, coin_payout, nyc_refund,
               now=time.time, policy=Policy):
    if coin in UNSUPPORTED:
        raise SwapError("%s can't be swapped yet: %s." % (coin, UNSUPPORTED[coin]))
    if coin not in COINS or coin == "NYC":
        raise SwapError("%s is not supported. Run the coins command for the list." % coin)
    check_amounts(coin, nyc_amount, coin_amount)
    refund_spk = nodes["NYC"].net.script_for(nyc_refund)
    nodes[coin].net.script_for(coin_payout)
    s = _blank("maker", network, coin)
    secret, k1, k2, k3 = new_key(), new_key(), new_key(), new_key()
    s.update(id=sha256(secret).hex()[:12], secret=secret.hex(), hash=sha256(secret).hex(),
             nyc_amount=nyc_amount, coin_amount=coin_amount,
             stage_key=k3.hex(), stage_pub=pubkey(k3).hex(), staged=[], refund_signatures={},
             nyc_refund_spk=refund_spk.hex(),
             nyc_refund_key=k1.hex(), nyc_refund_pub=pubkey(k1).hex(),
             coin_claim_key=k2.hex(), coin_claim_pub=pubkey(k2).hex(),
             nyc_payout=nyc_refund, coin_payout=coin_payout)
    swap = Swap(s, nodes, store, now, policy)
    for n in nodes.values():
        n.check(swap.now())
    swap.save()
    return swap


def accept_offer(store, nodes_for, network, text, nyc_payout, coin_refund, now=time.time, policy=Policy):
    b = unpack(text, "offer")
    coin = b.get("coin")
    if coin not in COINS or coin == "NYC":
        raise SwapError("the offer is for a coin this version does not support")
    if b.get("network") != network:
        raise SwapError("the offer is for the %r network" % b.get("network"))
    s = _blank("taker", network, coin)
    s.update(hash=_hex(b, "hash", 32).hex(), nyc_amount=_int(b, "nyc_amount", 1, 1 << 62),
             coin_amount=_int(b, "coin_amount", 1, 1 << 62),
             nyc_refund_spk=_script(b, "nyc_refund_spk"),
             nyc_refund_pub=_pub(b, "nyc_refund_pub"), coin_claim_pub=_pub(b, "coin_claim_pub"))
    s["id"] = s["hash"][:12]
    check_amounts(coin, s["nyc_amount"], s["coin_amount"])
    if os.path.exists(store.path(s["id"])):
        raise SwapError("this offer is already saved here as swap %s" % s["id"])
    nodes = nodes_for(coin)
    nodes["NYC"].net.script_for(nyc_payout)
    nodes[coin].net.script_for(coin_refund)
    k1, k2 = new_key(), new_key()
    s.update(nyc_claim_key=k1.hex(), nyc_claim_pub=pubkey(k1).hex(),
             coin_refund_key=k2.hex(), coin_refund_pub=pubkey(k2).hex(),
             nyc_payout=nyc_payout, coin_payout=coin_refund)
    swap = Swap(s, nodes, store, now, policy)
    for n in nodes.values():
        n.check(swap.now())
    s["nyc_start"] = s["nyc_scan"] = max(0, nodes["NYC"].height() - 1)
    swap.save()
    return swap


# --- command line ---------------------------------------------------------


def connect(home, network, coin):
    path = os.path.join(home, "config.json")
    try:
        with open(path, encoding="utf8") as f:
            conf = json.load(f)
    except FileNotFoundError:
        raise SwapError("create %s first. README.md shows what goes in it." % path)
    except ValueError as e:
        raise SwapError("%s is not valid JSON: %s" % (path, e))
    nodes = {}
    for sym in ("NYC", coin):
        if sym not in conf.get(network, {}):
            raise SwapError("%s has no %s node under %r" % (path, sym, network))
        nodes[sym] = Node(sym, network, conf[network][sym])
    return nodes


def run(swap_id, store, load, every, once, fee_rate=None):
    last = None
    while True:
        try:
            with store.lock(swap_id):
                swap = load(swap_id)
                swap.fee_rate = fee_rate
                before = len(swap.s["notes"])
                done, text = swap.step()
                for note in swap.s["notes"][before:]:
                    print("WARNING: a deposit is too small and will not count: %s. Its sender can get it "
                          "back later with the sweep command." % note)
        except NodeDown as e:
            done, text = False, "Will retry: %s" % e
        except SwapError as e:  # an open swap is never abandoned because of an error
            done, text = False, "Problem, will retry: %s" % e
        if text != last:
            print("[%s] %s" % (datetime.now().strftime("%H:%M:%S"), text), flush=True)
            last = text
        if done or once:
            return
        time.sleep(every)


def main(argv=None):
    ap = argparse.ArgumentParser(prog="nycswap", description=__doc__.splitlines()[0])
    ap.add_argument("--home", default=os.path.expanduser("~/.nycswap"), help="where swaps are saved")
    ap.add_argument("--network", choices=("main", "regtest"), default="main")
    sub = ap.add_subparsers(dest="cmd", required=True)
    sub.add_parser("coins", help="list the coins that can be swapped")
    sub.add_parser("list", help="list your saved swaps")
    c = sub.add_parser("offer", help="offer NYC for another coin")
    c.add_argument("--nyc", required=True, help="NYC you give")
    c.add_argument("--coin", required=True, type=str.upper, help="coin you want, such as BTC")
    c.add_argument("--amount", required=True, help="amount of that coin you want")
    c.add_argument("--receive", required=True, help="your address for that coin")
    c.add_argument("--refund", required=True, help="your NYC address, if the swap is cancelled")
    c = sub.add_parser("accept", help="accept an offer")
    c.add_argument("offer")
    c.add_argument("--receive", required=True, help="your NYC address")
    c.add_argument("--refund", required=True, help="your address for the coin you pay, if cancelled")
    c.add_argument("--yes", action="store_true", help="don't ask to confirm the terms")
    c = sub.add_parser("import", help="read a message from the other person")
    c.add_argument("id")
    c.add_argument("message")
    c = sub.add_parser("run", help="carry a swap through: watch, claim and refund")
    c.add_argument("id")
    c.add_argument("--every", type=int, default=30, help="seconds between checks")
    c.add_argument("--once", action="store_true", help="check once and stop")
    c.add_argument("--fee-rate", type=int, help="fee for the other coin, in smallest units per byte")
    c = sub.add_parser("claim", help="send your claim again with a higher fee")
    c.add_argument("id")
    c.add_argument("--fee-rate", type=int, required=True, help="smallest units per byte")
    c = sub.add_parser("sweep", help="take back unlocked NYC, wrong amounts and double payments")
    c.add_argument("id")
    c = sub.add_parser("secret", help="enter the secret by hand, if this tool could not find it")
    c.add_argument("id")
    c.add_argument("secret")
    a = ap.parse_args(argv)

    if a.cmd == "coins":
        for sym, c in COINS.items():
            if sym != "NYC":
                print("%-5s %s" % (sym, c.name))
        print("\nNot possible with this tool:")
        for sym, why in UNSUPPORTED.items():
            print("%-5s %s" % (sym, why))
        return
    store = Store(os.path.join(a.home, a.network))

    def load(swap_id):
        s = store.load(swap_id)
        return Swap(s, connect(a.home, a.network, s["coin"]), store)

    if a.cmd == "list":
        for i in store.ids():
            s = store.load(i)
            print("%s  %s NYC for %s %s  (%s)  %s" % (i, show(s["nyc_amount"]), show(s["coin_amount"]),
                                                     s["coin"], s["role"], s.get("finished", "open")))
    elif a.cmd == "offer":
        nyc, other = amount(a.nyc), amount(a.amount)
        if a.coin in UNSUPPORTED or a.coin not in COINS or a.coin == "NYC":
            make_offer(store, {}, a.network, a.coin, nyc, other, "", "")
        swap = make_offer(store, connect(a.home, a.network, a.coin), a.network, a.coin, nyc, other,
                          a.receive, a.refund)
        print("Saved as swap %s. Send this offer to the other person:\n\n%s\n" % (swap.s["id"], swap.offer_message()))
        print("Then: nycswap.py import %s <their reply>" % swap.s["id"])
    elif a.cmd == "accept":
        b = unpack(a.offer, "offer")
        print("You give:    %s %s\nYou receive: %s NYC" % (show(_int(b, "coin_amount", 1, 1 << 62)), b.get("coin"),
                                                          show(_int(b, "nyc_amount", 1, 1 << 62))))
        if not a.yes and input("Accept these terms? [y/N] ").strip().lower() != "y":
            raise SwapError("not accepted")
        swap = accept_offer(store, lambda coin: connect(a.home, a.network, coin), a.network, a.offer,
                            a.receive, a.refund)
        print("Saved as swap %s. Send this reply to the other person:\n\n%s\n" % (swap.s["id"], swap.accept_message()))
        print("Then: nycswap.py import %s <the lock message they send back>" % swap.s["id"])
    elif a.cmd == "import":
        with store.lock(a.id):
            reply = load(a.id).import_message(a.message)
        if reply:
            print("Send this back to the other person:\n\n%s\n" % reply)
        print("Imported. Now: nycswap.py run %s" % a.id)
    elif a.cmd == "run":
        run(a.id, store, load, max(1, a.every), a.once, a.fee_rate)
    elif a.cmd == "claim":
        with store.lock(a.id):
            swap = load(a.id)
            which = "coin" if swap.s["role"] == "maker" else "nyc"
            if not swap.s.get(which + "_claim_tx"):
                raise SwapError("there is no claim to replace yet. Use run.")
            swap.send(which, swap.find_deposit(which), "claim", a.fee_rate)
        print("Claim sent again.")
    elif a.cmd == "sweep":
        with store.lock(a.id):
            print("\n".join(load(a.id).sweep()) or "Nothing to sweep.")
    elif a.cmd == "secret":
        with store.lock(a.id):
            load(a.id).learn(a.secret)
        print("Saved. Now: nycswap.py run %s" % a.id)


if __name__ == "__main__":
    try:
        main()
    except SwapError as e:
        sys.exit("nycswap: %s" % e)
    except KeyboardInterrupt:
        sys.exit("\nnycswap stopped. If a swap is open, start run again soon: deadlines keep counting.")
