#!/usr/bin/env python3
# Copyright (c) 2026 The NewYorkCoin Core developers
# Distributed under the MIT software license, see the accompanying
# file COPYING or http://www.opensource.org/licenses/mit-license.php.
"""Real swaps between real nodes on private regtest chains. No real coins.

    python3 test_regtest.py --nycd path/to/nycd BTC=path/to/bitcoind ZEC=path/to/zebrad
"""

import argparse
import contextlib
import os
import shutil
import socket
import subprocess
import tempfile
import time

import nycswap
from chains import COIN, Node, NodeDown, SwapError, b58check_encode
from nycswap import HOUR, Policy, Store, Swap, accept_offer, make_offer
from swaptx import N, Spend, hash160, new_key, nyc_contract, p2sh_script, pubkey, sha256


def zebra_policy(node, now):
    """Zebra's regtest clock starts in 2011 and gains about a second every two blocks, and can't
    be set. Move the coin's date onto that clock, and switch off limits that compare it with now."""
    class ZebraPolicy(Policy):
        gap = Policy.nyc_lock + now - node.median_time(node.height()) - 15
        min_coin_lock = last_pay = claim_window = -10**10
    return ZebraPolicy


def free_port():
    with socket.socket() as s:
        s.bind(("127.0.0.1", 0))
        return s.getsockname()[1]


class Chain:
    def __init__(self, symbol, binary, root):
        self.symbol, self.dir = symbol, os.path.join(root, symbol)
        os.makedirs(self.dir)
        port, p2p = free_port(), free_port()
        self.zebra = symbol == "ZEC"
        self.key = new_key()
        self.pkh = b"\x76\xa9\x14" + hash160(pubkey(self.key)) + b"\x88\xac"
        conf = {"url": "http://127.0.0.1:%d" % port, "user": "t", "password": "t"}
        self.node = Node(symbol, "regtest", conf)
        self.addr = b58check_encode(self.node.net.p2pkh + hash160(pubkey(self.key)))
        if self.zebra:
            path = os.path.join(self.dir, "zebrad.toml")
            with open(path, "w") as f:
                f.write(ZEBRA_CONF % {"p2p": p2p, "rpc": port, "dir": self.dir, "addr": self.addr})
            cmd = [binary, "-c", path, "start"]
        else:
            name = {"DOGE": "dogecoin", "LTC": "litecoin", "DASH": "dash", "NYC": "newyorkcoin"}.get(symbol, "bitcoin")
            open(os.path.join(self.dir, name + ".conf"), "w").close()
            cmd = [binary, "-datadir=" + self.dir, "-regtest", "-server", "-listen=0", "-rpcuser=t",
                   "-rpcpassword=t", "-rpcport=%d" % port, "-printtoconsole=0", "-conf=" +
                   os.path.join(self.dir, name + ".conf")]
        self.log = open(os.path.join(self.dir, "out.log"), "w")
        self.proc = subprocess.Popen(cmd, stdout=self.log, stderr=subprocess.STDOUT)
        for _ in range(240):
            try:
                self.node.height()
                break
            except NodeDown:
                if self.proc.poll() is not None:
                    raise SystemExit("%s node stopped: see %s" % (symbol, self.dir))
                time.sleep(0.25)
        self.coins, self.fee = [], 500000 if symbol == "DOGE" else 50000

    def set_time(self, t):
        if not self.zebra:
            self.node.rpc("setmocktime", t)

    def mine(self, n):
        out = []
        while n > 0:
            out += self.node.rpc("generatetoaddress", min(n, 50), self.addr)
            n -= 50
        return out

    def prepare(self, blocks):
        first = self.mine(blocks)
        for h in first[:20]:
            tx = self.node.rpc("getblock", h, 2)["tx"][0]
            for i, o in enumerate(tx["vout"]):
                if o["scriptPubKey"].get("hex") == self.pkh.hex():
                    self.coins.append((tx["txid"], i, int(o["value"] * COIN)))

    def pay(self, spk, value):
        """What any wallet does: pay an address. Built here so that no node wallet is needed."""
        txid, vout, have = self.coins.pop()
        fee = self.fee
        tx = Spend(self.node.coin.style, txid, vout, have, self.pkh, self.pkh, spk, value,
                   branch_id=self.node.branch_id(), extra_outputs=[(have - value - fee, self.pkh)])
        raw = tx.plain(self.key)
        self.last_payment = raw
        return self.node.broadcast(raw)

    def stop(self):
        self.proc.terminate()
        try:
            self.proc.wait(60)
        except subprocess.TimeoutExpired:
            self.proc.kill()
        self.log.close()


ZEBRA_CONF = """
[network]
network = "Regtest"
listen_addr = "127.0.0.1:%(p2p)d"
cache_dir = "%(dir)s"
[network.testnet_parameters.activation_heights]
NU5 = 1
NU6 = 1
"NU6.1" = 1
"NU6.2" = 1
NU7 = 1
[rpc]
listen_addr = "127.0.0.1:%(rpc)d"
enable_cookie_auth = false
[state]
cache_dir = "%(dir)s"
[mining]
miner_address = "%(addr)s"
"""


class Test:
    def __init__(self, nyc, coin, root):
        self.nyc, self.coin, self.root = nyc, coin, root
        self.t = int(time.time())
        self.count = 0
        self.policy = Policy
        self.nodes = {"NYC": nyc.node, coin.symbol: coin.node}

    def clock(self):
        return self.t

    def advance(self, seconds):
        """Move time on both chains, and mine enough for the median to follow."""
        self.t += seconds
        for c in (self.nyc, self.coin):
            c.set_time(self.t)
            c.mine(12)

    def wait_coin_deadline(self, swap):
        if self.coin.zebra:
            while self.coin.node.median_time(self.coin.node.height()) <= swap.coin_deadline():
                self.coin.mine(10)
        else:
            self.advance(swap.coin_deadline() - self.t + 1)

    def start(self):
        """Offer, accept and reply, through the same messages people would send."""
        self.count += 1
        if self.coin.zebra:
            self.policy = zebra_policy(self.coin.node, self.t)
        stores = [Store(os.path.join(self.root, "%s-%d-%s" % (self.coin.symbol, self.count, r)))
                  for r in ("maker", "taker")]
        self.want = {"nyc": 1000 * COIN, "coin": COIN // 2 if self.coin.symbol != "DOGE" else 100 * COIN}
        maker = make_offer(stores[0], self.nodes, "regtest", self.coin.symbol, self.want["nyc"],
                           self.want["coin"], self.coin.addr, self.nyc.addr, self.clock, self.policy)
        taker = accept_offer(stores[1], lambda c: self.nodes, "regtest", maker.offer_message(),
                             self.nyc.addr, self.coin.addr, self.clock, self.policy)
        maker.import_message(taker.accept_message())
        assert maker.address("nyc") == taker.address("nyc")
        self.ids = {"maker": (stores[0], maker.s["id"]), "taker": (stores[1], taker.s["id"])}

    def get(self, who):
        """Always reload from disk, as if the program had just crashed and restarted."""
        store, i = self.ids[who]
        return Swap(store.load(i), self.nodes, store, self.clock, self.policy)

    def step(self, who, expect):
        done, text = self.get(who).step()
        assert expect in text, "%s: expected %r, got %r" % (who, expect, text)
        return done

    def pay(self, value=None):
        """The taker pays the printed coin address."""
        swap = self.get("taker")
        spk = self.coin.node.net.script_for(swap.address("coin"))
        assert spk == p2sh_script(swap.coin_contract())
        self.coin.pay(spk, value or self.want["coin"])
        self.coin.mine(1)

    def stage(self, value=None):
        """The maker pays the maker's own waiting address."""
        swap = self.get("maker")
        spk = self.nyc.node.net.script_for(self.nyc.node.net.p2pkh_address(bytes.fromhex(swap.s["stage_pub"])))
        self.nyc.pay(spk, value or self.want["nyc"] + nycswap.NYC_FEE)
        self.nyc.mine(1)

    def lock_message(self):
        self.stage()
        self.step("maker", "1 of 6 confirmations")
        self.nyc.mine(5)
        self.step("maker", "ready to lock")
        swap = self.get("maker")
        return swap.lock_message(swap.s["fund_txid"])

    def nyc_locked(self):
        self.start()
        self.step("maker", "Pay 1000.001 NYC")
        self.step("taker", "import the lock message")
        signature = self.get("taker").import_message(self.lock_message())
        self.step("taker", "Don't pay anything yet")
        self.get("maker").import_message(signature)
        self.step("maker", "NYC deposit sent")
        self.nyc.mine(1)
        self.step("taker", "1 of 120 confirmations. Don't pay")
        self.nyc.mine(119)
        self.step("maker", "Your NYC is locked")

    def both_locked(self):
        self.nyc_locked()
        self.step("taker", "The NYC deposit is good")
        self.pay()
        self.step("taker", "is locked")

    def rejected(self, chain, raw, why=""):
        try:
            chain.node.broadcast(raw)
        except SwapError as e:
            # A refusal over fees or format would prove nothing about the contract.
            assert any(w in str(e).lower() for w in ("script", "final", "locktime", "lock time")), e
            assert why in str(e), "%s not in %s" % (why, e)
        else:
            raise AssertionError("the node accepted a spend it should have refused")

    def paid_out(self, who, which):
        """The finished spend really pays the person's own address, less a small fee."""
        swap = self.get(who)
        out = swap.side(which)[0].output(swap.s[which + "_spend"]["txid"], 0, False)
        assert out["spk"] == self.chain_of(which).pkh.hex()
        assert self.want[which] * 0.95 < out["value"] < self.want[which], out

    def chain_of(self, which):
        return self.nyc if which == "nyc" else self.coin

    def refused(self, action):
        try:
            action()
        except SwapError:
            return
        raise AssertionError("accepted a bad message")

    # scenarios

    def test_full_swap(self):
        self.both_locked()
        need = self.coin.node.coin.confirmations
        self.step("maker", "1 of %d confirmations" % need)
        self.coin.mine(need - 1)
        self.step("maker", "Claimed the")
        self.step("maker", "waiting to be mined")  # broadcasting again does no harm
        self.coin.mine(1)
        self.step("taker", "NYC claim is sent")
        self.nyc.mine(120)
        assert self.step("taker", "Swap complete: you claimed the NYC")
        self.coin.mine(need)
        assert self.step("maker", "Swap complete: you claimed the")
        self.paid_out("taker", "nyc")
        self.paid_out("maker", "coin")

    def test_secret_from_unmined_claim(self):
        self.both_locked()
        self.coin.mine(self.coin.node.coin.confirmations)
        self.step("maker", "Claimed the")
        self.step("taker", "NYC claim is sent")

    def test_both_refund(self):
        self.both_locked()
        maker, taker = self.get("maker"), self.get("taker")
        nyc_dep, coin_dep = maker.find_deposit("nyc"), taker.find_deposit("coin")
        nyc_refund = maker._spend("nyc", nyc_dep, "refund")
        coin_refund = taker._spend("coin", coin_dep, "refund")
        self.rejected(self.nyc, nyc_refund)
        self.rejected(self.coin, coin_refund)
        self.wait_coin_deadline(taker)
        self.rejected(self.nyc, nyc_refund)  # the NYC must stay locked for longer
        if not self.coin.zebra:
            self.step("maker", "Not claiming")
        self.step("taker", "refund sent")
        self.coin.mine(self.coin.node.coin.confirmations)
        assert self.step("taker", "refunded")
        self.advance(49 * HOUR)
        self.step("maker", "NYC refund sent")
        self.nyc.mine(120)
        assert self.step("maker", "your NYC was refunded")
        self.paid_out("maker", "nyc")
        self.paid_out("taker", "coin")

    def test_bad_spends(self):
        """Ways to steal from either contract, all checked by the real node."""
        self.both_locked()
        maker, taker = self.get("maker"), self.get("taker")
        secret = bytes.fromhex(maker.s["secret"])
        for which, chain, owner, other in (("nyc", self.nyc, maker, taker), ("coin", self.coin, taker, maker)):
            node, redeem, _ = owner.side(which)
            dep = owner.find_deposit(which)
            refund_key = bytes.fromhex(owner.s[which + "_refund_key"])
            claim_key = bytes.fromhex(other.s[which + "_claim_key"])

            def tx(**k):
                return Spend(node.coin.style, dep["txid"], dep["vout"], dep["value"], p2sh_script(redeem),
                             redeem, chain.pkh, dep["value"] - chain.fee, branch_id=node.branch_id(), **k)
            bad = [tx().claim(claim_key, b"\1" * 32), tx().claim(refund_key, secret)]
            if which == "nyc":
                good = maker.nyc_refund(dep["txid"])
                sig = bytes.fromhex(maker.s["refund_signatures"][dep["txid"]])
                early = maker.nyc_refund(dep["txid"])
                early.locktime = 0
                final = maker.nyc_refund(dep["txid"])
                final.sequence = 0xffffffff
                bad += [good.joint_refund(refund_key, sig),               # signed, but too early
                        early.joint_refund(refund_key, sig),              # date removed
                        final.joint_refund(refund_key, sig),              # date switched off
                        tx().joint_refund(refund_key, tx().signature(refund_key)),  # maker signs for both
                        tx().joint_refund(claim_key, tx().signature(claim_key)),    # taker signs for both
                        good.claim(refund_key, secret)]
                # The same through a block, so that consensus decides and not just relay policy.
                for raw in bad:
                    try:
                        chain.node.rpc("generateblock", chain.addr, [raw.hex()])
                    except SwapError as e:
                        assert "TestBlockValidity" in str(e), e
                    else:
                        raise AssertionError("a block with an invalid spend was accepted")
            else:
                date = owner.coin_deadline()
                bad += [tx(locktime=date).refund(refund_key), tx(locktime=date).refund(claim_key),
                        tx().refund(refund_key), tx(locktime=1).refund(refund_key),
                        tx(sequence=0xffffffff, locktime=date).refund(refund_key)]
            for raw in bad:
                self.rejected(chain, raw)

    def test_secret_length(self):
        """A 31- or 33-byte secret with a matching hash must not open a contract."""
        k = new_key()
        for size in (31, 33):
            secret = b"\7" * size
            redeem = nyc_contract(sha256(secret), pubkey(k), pubkey(k))
            txid = self.nyc.pay(p2sh_script(redeem), 10 * COIN)
            self.nyc.mine(1)
            spend = Spend("legacy", txid, 0, 10 * COIN, p2sh_script(redeem), redeem, self.nyc.pkh,
                          10 * COIN - self.nyc.fee)
            self.rejected(self.nyc, spend.claim(k, secret), "EQUALVERIFY")

    def test_second_deadline_is_never_signed(self):
        """Two signed dates would let the maker refund early and still claim the coin."""
        self.start()
        lock = self.lock_message()
        first = self.get("taker").import_message(lock)
        assert first == self.get("taker").import_message(lock)
        body = nycswap.unpack(lock, "lock")
        for change in ({"nyc_deadline": body["nyc_deadline"] + HOUR}, {"terms": "00" * 32}, {"hash": "00" * 32}):
            self.refused(lambda: self.get("taker").import_message(nycswap.pack("lock", dict(body, **change))))
        # Another transaction with the same date is fine: that is how a changed deposit id is repaired.
        assert self.get("taker").import_message(nycswap.pack("lock", dict(body, txid="11" * 32)))

    def test_bad_signature(self):
        self.start()
        body = nycswap.unpack(self.get("taker").import_message(self.lock_message()), "signature")
        for bad in ("", "30", body["signature"][:-2] + "02", body["signature"][:-6] + "000001"):
            self.refused(lambda: self.get("maker").import_message(nycswap.pack("signature", dict(body, signature=bad))))
        self.step("maker", "ready to lock")

    def test_changed_deposit_id(self):
        """A miner alters the deposit's signature, so its id changes. The refund must be signed again."""
        self.start()
        signature = self.get("taker").import_message(self.lock_message())
        self.get("maker").import_message(signature)
        raw = bytes.fromhex(self.get("maker").s["fund_tx"])
        r_len = raw[4 + 1 + 36 + 1 + 1 + 3]
        at = 4 + 1 + 36 + 1 + 1 + 4 + r_len + 1           # length byte of s
        s = N - int.from_bytes(raw[at + 1:at + 1 + raw[at]], "big")
        new_s = s.to_bytes(s.bit_length() // 8 + 1, "big")
        grow = len(new_s) - raw[at]
        twin = bytearray(raw[:at] + bytes([len(new_s)]) + new_s + raw[at + 1 + raw[at]:])
        for place in (41, 42, 44):                        # script, push and DER lengths
            twin[place] += grow
        self.nyc.node.rpc("generateblock", self.nyc.addr, [bytes(twin).hex()])
        swap = self.get("maker")
        swap.s["fund_sent"] = True                        # as if it had been sent and altered on the way
        swap.save()
        self.step("maker", "needs a new signature")
        swap = self.get("maker")
        again = swap.lock_message(swap.s["nyc_deposit"]["txid"])
        swap.import_message(self.get("taker").import_message(again))
        self.advance(49 * HOUR)
        self.step("maker", "NYC refund sent")

    def test_maker_late(self):
        """The maker comes back with too little time left, and must not reveal the secret."""
        self.both_locked()
        self.coin.mine(self.coin.node.coin.confirmations)
        self.advance(21 * HOUR)
        self.step("maker", "Not claiming: too little time")
        assert not self.get("maker").s.get("coin_claim_tx")

    def test_taker_late(self):
        """A slow payer must not make a second deposit."""
        self.nyc_locked()
        self.step("taker", "The NYC deposit is good")
        self.advance(17 * HOUR)
        self.step("taker", "Too late to pay")

    def test_setup_too_slow(self):
        """The NYC is not locked when the signature arrives late, and comes straight back."""
        self.start()
        signature = self.get("taker").import_message(self.lock_message())
        self.advance(15 * HOUR)
        self.get("maker").import_message(signature)
        self.step("maker", "took too long")
        assert len(self.get("maker").sweep()) == 1
        assert self.step("maker", "Swap cancelled")

    def test_wrong_amounts(self):
        self.start()
        self.stage(999 * COIN)
        self.step("maker", "Pay 1000.001 NYC")
        signature = self.get("taker").import_message(self.lock_message())
        self.get("maker").import_message(signature)
        self.step("maker", "NYC deposit sent")
        got = self.get("maker").sweep()
        assert len(got) == 1 and "999 NYC returned" in got[0], got
        self.nyc.mine(120)
        self.step("taker", "The NYC deposit is good")
        self.pay(self.want["coin"] - 1000)
        self.step("taker", "The NYC deposit is good")
        assert self.get("taker").s["notes"]
        assert "can be refunded after" in self.get("taker").sweep()[0]
        self.wait_coin_deadline(self.get("taker"))
        assert "refunded in" in self.get("taker").sweep()[0]

    def test_reorg(self):
        """The NYC deposit vanishes after the taker was told to pay."""
        self.nyc_locked()
        self.step("taker", "The NYC deposit is good")
        block = self.get("taker").s["nyc_deposit"]["block"]
        self.nyc.node.rpc("invalidateblock", block)
        self.nyc.mine(1)
        self.step("taker", "Don't pay anything yet")
        with contextlib.suppress(SwapError):  # it may still be in the mempool
            self.nyc.node.broadcast(self.nyc.last_payment)
        self.nyc.mine(1)
        self.step("maker", "NYC deposit sent")  # it sends the deposit again by itself
        self.nyc.mine(1)
        self.step("taker", "1 of 120 confirmations. Don't pay")
        self.nyc.mine(120)
        self.step("taker", "The NYC deposit is good")

    def test_nyc_node_down_refund(self):
        """A taker can still get the coin back while the NYC node is unreachable."""
        self.both_locked()
        self.wait_coin_deadline(self.get("taker"))
        swap = self.get("taker")
        swap.nyc = Node("NYC", "regtest", {"url": "http://127.0.0.1:1"})
        assert "refund sent" in swap.step()[1]

    def test_messages_cannot_change_the_deal(self):
        self.start()
        other = self.get("taker").s
        body = nycswap.unpack(self.get("taker").accept_message(), "accept")
        body["nyc_claim_pub"] = pubkey(new_key()).hex()
        for text in (nycswap.pack("accept", body), nycswap.pack("accept", dict(body, hash="00" * 32))):
            self.refused(lambda: self.get("maker").import_message(text))
        assert self.get("maker").s["nyc_claim_pub"] == other["nyc_claim_pub"]

    EVERY_COIN = ["test_full_swap", "test_secret_from_unmined_claim", "test_both_refund", "test_bad_spends",
                  "test_nyc_node_down_refund"]
    ONCE = ["test_secret_length", "test_second_deadline_is_never_signed", "test_bad_signature",
            "test_changed_deposit_id", "test_setup_too_slow", "test_maker_late", "test_taker_late", "test_wrong_amounts", "test_reorg",
            "test_messages_cannot_change_the_deal"]


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--nycd", required=True)
    ap.add_argument("--keep", action="store_true", help="keep the node folders")
    ap.add_argument("--only", help="run one scenario")
    ap.add_argument("coins", nargs="+", metavar="COIN=NODE")
    a = ap.parse_args()
    root, chains, failed = tempfile.mkdtemp(prefix="nycswap-"), [], 0
    try:
        for pair in a.coins:
            sym, binary = pair.split("=", 1)
            sub = os.path.join(root, "with-" + sym)
            # A fresh NYC chain each time, because every test moves the clock forward.
            nyc, coin = Chain("NYC", a.nycd, sub), None
            chains.append(nyc)
            coin = Chain(sym, binary, sub)
            chains.append(coin)
            t = Test(nyc, coin, sub)
            nyc.set_time(t.t)
            coin.set_time(t.t)
            nyc.prepare(450)
            coin.prepare(1370 if sym in ("DOGE", "BCH") else 130)
            names = [a.only] if a.only else t.EVERY_COIN + ([] if coin.zebra else t.ONCE)
            for name in names:
                began = time.time()
                try:
                    getattr(t, name)()
                    result = "ok"
                except Exception as e:  # report every scenario, then fail at the end
                    failed += 1
                    result = "FAILED %s: %s" % (type(e).__name__, e)
                print("%-5s %-38s %s (%.0fs)" % (sym, name[5:], result, time.time() - began), flush=True)
            while chains:
                chains.pop().stop()
    finally:
        while chains:
            chains.pop().stop()
        if a.keep:
            print("kept", root)
        else:
            shutil.rmtree(root, ignore_errors=True)
    raise SystemExit("%d scenarios failed" % failed if failed else 0)


if __name__ == "__main__":
    main()
