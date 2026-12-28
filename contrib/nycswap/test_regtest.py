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
from swaptx import (OP_CSV, SEQ_RBF, Spend, contract, csv_sequence, hash160, new_key, p2sh_script,
                    pubkey, push, sha256)


class QuickPolicy(Policy):
    """For Zebra, whose clock can't be moved: seconds instead of hours for the coin."""
    coin_lock, min_coin_lock, last_pay, claim_window = 25, 0, 0, 0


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
        raw = tx.serialize(push(tx.signature(self.key)) + push(pubkey(self.key)))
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
        self.policy = QuickPolicy if coin.zebra else Policy
        self.nodes = {"NYC": nyc.node, coin.symbol: coin.node}

    def clock(self):
        return int(time.time()) if self.coin.zebra else self.t

    def advance(self, seconds):
        """Move time on both chains, and mine enough for the median to follow."""
        if self.coin.zebra:
            self.t = max(self.t, int(time.time())) + seconds
            self.nyc.set_time(self.t)
            self.nyc.mine(12)
            return
        self.t += seconds
        for c in (self.nyc, self.coin):
            c.set_time(self.t)
            c.mine(12)

    def wait_coin_deadline(self, swap):
        if self.coin.zebra:
            time.sleep(max(0, swap.s["coin_deadline"] + 2 - time.time()))
            self.coin.mine(12)
        else:
            self.advance(swap.s["coin_deadline"] - self.t + 1)

    def start(self):
        """Offer, accept and reply, through the same messages people would send."""
        self.count += 1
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

    def pay(self, who, which, value=None):
        swap = self.get(who)
        chain = self.nyc if which == "nyc" else self.coin
        # The printed address must lead to the contract, because that is what people pay.
        spk = chain.node.net.script_for(swap.address(which))
        assert spk == p2sh_script(swap.side(which)[1])
        txid = chain.pay(spk, value or self.want[which])
        chain.mine(1)
        return txid

    def nyc_locked(self):
        self.start()
        self.step("maker", "Pay exactly 1000 NYC")
        self.step("taker", "Don't pay anything yet")
        self.pay("maker", "nyc")
        self.step("taker", "1 of 120 confirmations. Don't pay")
        self.nyc.mine(119)
        self.step("maker", "Your NYC is locked")

    def both_locked(self):
        self.nyc_locked()
        self.step("taker", "The NYC deposit is good")
        self.get("maker").import_message(self.get("taker").deposit_message())
        self.pay("taker", "coin")
        self.step("taker", "is locked")

    def rejected(self, chain, raw, why=""):
        try:
            chain.node.broadcast(raw)
        except SwapError as e:
            # A refusal over fees or format would prove nothing about the contract.
            assert any(w in str(e).lower() for w in ("script", "final", "bip68", "locktime", "lock time")), e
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
        """Every way to steal from either contract, checked by the real node."""
        self.both_locked()
        maker, taker = self.get("maker"), self.get("taker")
        for which, chain, owner, other in (("nyc", self.nyc, maker, taker), ("coin", self.coin, taker, maker)):
            node, redeem, _ = owner.side(which)
            dep = owner.find_deposit(which)
            refund_key = bytes.fromhex(owner.s[which + "_refund_key"])
            claim_key = bytes.fromhex(other.s[which + "_claim_key"])
            lock = {"sequence": csv_sequence(owner.s["nyc_units"])} if which == "nyc" else \
                {"locktime": owner.s["coin_deadline"]}

            def tx(**k):
                return Spend(node.coin.style, dep["txid"], dep["vout"], dep["value"], p2sh_script(redeem),
                             redeem, chain.pkh, dep["value"] - chain.fee, branch_id=node.branch_id(), **k)
            self.rejected(chain, tx().claim(claim_key, b"\1" * 32))
            self.rejected(chain, tx().claim(refund_key, bytes.fromhex(maker.s["secret"])))
            self.rejected(chain, tx(**lock).refund(claim_key))
            self.rejected(chain, tx().refund(refund_key))                       # no lock at all
            self.rejected(chain, tx(sequence=0xffffffff, locktime=lock.get("locktime", 0)).refund(refund_key))
            if which == "nyc":
                self.rejected(chain, tx(sequence=csv_sequence(1)).refund(refund_key))
                self.rejected(chain, tx(sequence=SEQ_RBF, locktime=self.t).refund(refund_key))
                # The same through a block, so that consensus decides and not just relay policy.
                for raw in (tx(**lock).refund(refund_key), tx(sequence=csv_sequence(1)).refund(refund_key),
                            tx().claim(claim_key, b"\1" * 32)):
                    try:
                        chain.node.rpc("generateblock", chain.addr, [raw.hex()])
                    except SwapError as e:
                        assert "TestBlockValidity" in str(e), e
                    else:
                        raise AssertionError("a block with an invalid spend was accepted")

    def test_secret_length(self):
        """A 31- or 33-byte secret with a matching hash must not open a contract."""
        k = new_key()
        for size in (31, 33):
            secret = b"\7" * size
            redeem = contract(sha256(secret), pubkey(k), pubkey(k), OP_CSV, csv_sequence(5))
            txid = self.nyc.pay(p2sh_script(redeem), 10 * COIN)
            self.nyc.mine(1)
            spend = Spend("legacy", txid, 0, 10 * COIN, p2sh_script(redeem), redeem, self.nyc.pkh, 9 * COIN)
            self.rejected(self.nyc, spend.claim(k, secret), "EQUALVERIFY")

    def test_maker_late(self):
        """The maker comes back with too little time left, and must not reveal the secret."""
        self.both_locked()
        self.coin.mine(self.coin.node.coin.confirmations)
        self.advance(21 * HOUR)
        self.step("maker", "Not claiming: too little time")
        assert not self.get("maker").s.get("coin_claim_tx")

    def test_taker_late(self):
        """An old NYC deposit, or a slow payer, must not lead to a second deposit."""
        self.nyc_locked()
        self.advance(27 * HOUR)
        assert self.step("taker", "too old to swap safely")
        self.nyc_locked()
        self.step("taker", "The NYC deposit is good")
        self.advance(17 * HOUR)
        self.step("taker", "Too late to pay")

    def test_wrong_amounts(self):
        self.start()
        self.pay("maker", "nyc", 999 * COIN)
        self.nyc.mine(120)
        self.step("taker", "Don't pay anything yet")
        self.step("maker", "Pay exactly")
        assert "999" in self.get("maker").s["notes"][0]
        self.pay("maker", "nyc")
        self.step("maker", "NYC deposit found")
        assert "can be refunded after" in self.get("maker").sweep()[0]
        self.advance(49 * HOUR)
        got = self.get("maker").sweep()
        assert len(got) == 1 and "999 refunded" in got[0], got

    def test_reorg(self):
        """The NYC deposit vanishes after the taker was told to pay."""
        self.nyc_locked()
        self.step("taker", "The NYC deposit is good")
        block = self.get("taker").s["nyc_deposit"]["block"]
        self.nyc.node.rpc("invalidateblock", block)
        self.nyc.mine(1)
        self.step("taker", "disappeared from the chain. Do NOT pay")
        with contextlib.suppress(SwapError):  # it may still be in the mempool
            self.nyc.node.broadcast(self.nyc.last_payment)
        self.nyc.mine(1)
        self.step("taker", "Do NOT pay yet")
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
            try:
                self.get("maker").import_message(text)
            except SwapError:
                pass
            else:
                raise AssertionError("accepted a changed message")
        assert self.get("maker").s["nyc_claim_pub"] == other["nyc_claim_pub"]

    EVERY_COIN = ["test_full_swap", "test_secret_from_unmined_claim", "test_both_refund", "test_bad_spends",
                  "test_nyc_node_down_refund"]
    ONCE = ["test_secret_length", "test_maker_late", "test_taker_late", "test_wrong_amounts", "test_reorg",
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
