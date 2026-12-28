#!/usr/bin/env python3
# Copyright (c) 2026 The NewYorkCoin Core developers
# Distributed under the MIT software license, see the accompanying
# file COPYING or http://www.opensource.org/licenses/mit-license.php.
"""Tests that need no node. Run: python3 test_unit.py"""

import os
import tempfile
import unittest

import chains
import nycswap
import swaptx
from chains import Net, SwapError
from swaptx import coin_contract, new_key, nyc_contract, pubkey, sha256


class Crypto(unittest.TestCase):
    def test_ripemd160(self):
        for text, want in (("", "9c1185a5c5e9fc54612808977ee8f548b2258d31"),
                           ("abc", "8eb208f7e05d987a9b044a8e98c6b087f15a0bfc"),
                           ("a" * 200, None), ("1234567890" * 8, "9b752e45573d4b39f4dbd3323cab82bf63326bfb")):
            got = swaptx.ripemd160(text.encode()).hex()
            if want:
                self.assertEqual(got, want)

    def test_pubkey(self):
        self.assertEqual(pubkey((1).to_bytes(32, "big")).hex(),
                         "0279be667ef9dcbbac55a06295ce870b07029bfcdb2dce28d959f2815b16f81798")
        self.assertTrue(swaptx.is_pubkey(pubkey(new_key())))
        self.assertFalse(swaptx.is_pubkey(b"\x02" + (5).to_bytes(32, "big")))  # x = 5 is not on the curve
        self.assertFalse(swaptx.is_pubkey(b"\x04" + b"\1" * 32))

    def test_rfc6979_vector(self):
        # Widely published secp256k1 vector: key 1, SHA256("Satoshi Nakamoto").
        sig = swaptx.sign((1).to_bytes(32, "big"), sha256(b"Satoshi Nakamoto"))
        self.assertIn("934b1ea10a4b3c1757e2b0c017d0b6143ce3c9a7e6a4a49860d7a6ab210ee3d8", sig.hex())
        self.assertIn("2442ce9d2b916064108014783e923ec36b49743e2ffa1c4496f01a512aafd9e5", sig.hex())

    def test_against_openssl(self):
        try:
            from cryptography.hazmat.primitives import hashes
            from cryptography.hazmat.primitives.asymmetric import ec, utils
        except ImportError:
            self.skipTest("the cryptography package is not installed")
        for i in range(20):
            key, digest = new_key(), sha256(b"%d" % i)
            pub = ec.EllipticCurvePublicKey.from_encoded_point(ec.SECP256K1(), pubkey(key))
            sig = swaptx.sign(key, digest)
            pub.verify(sig, digest, ec.ECDSA(utils.Prehashed(hashes.SHA256())))
            self.assertLessEqual(utils.decode_dss_signature(sig)[1], swaptx.N // 2)


    def test_verify(self):
        key, digest = new_key(), sha256(b"m")
        sig = swaptx.sign(key, digest)
        self.assertTrue(swaptx.verify(pubkey(key), digest, sig))
        self.assertFalse(swaptx.verify(pubkey(new_key()), digest, sig))
        self.assertFalse(swaptx.verify(pubkey(key), sha256(b"n"), sig))
        for bad in (b"", b"\x30", sig[:-1], sig + b"\0", bytes(71)):
            self.assertFalse(swaptx.verify(pubkey(key), digest, bad))


class Contract(unittest.TestCase):
    def test_rejects_bad_parameters(self):
        a, b, h = pubkey(new_key()), pubkey(new_key()), sha256(b"x")
        for deadline in (0, 800000, 0xffffffff):
            self.assertRaises(ValueError, coin_contract, h, a, b, deadline)
        coin_contract(h, a, b, 1800000000)
        self.assertRaises(ValueError, nyc_contract, h[:31], a, b)
        self.assertRaises(ValueError, nyc_contract, h, b"\x02" + (5).to_bytes(32, "big"), b)

    def test_nyc_contract_has_no_script_time_lock(self):
        # Miners disagree about these opcodes, so the NYC side must never rely on them.
        # Keys and hashes are data, so blank them before looking.
        a, b, h = pubkey(new_key()), pubkey(new_key()), sha256(b"x")
        code = nyc_contract(h, a, b).replace(a, b"").replace(b, b"").replace(h, b"")
        self.assertNotIn(0xb1, code)
        self.assertNotIn(0xb2, code)

    def test_secret_parsing(self):
        secret, redeem = new_key(), b"\x63" * 120
        sig = b"\x30" * 71
        claim = swaptx.push(sig) + swaptx.push(secret) + b"\x51" + swaptx.push(redeem)
        self.assertEqual(swaptx.secret_from_scriptsig(claim, sha256(secret)), secret)
        refund = swaptx.push(sig) + b"\x00" + swaptx.push(redeem)
        self.assertIsNone(swaptx.secret_from_scriptsig(refund, sha256(secret)))
        self.assertIsNone(swaptx.secret_from_scriptsig(b"\x4c", sha256(secret)))


class Addresses(unittest.TestCase):
    H = bytes(range(20))

    def test_round_trip(self):
        for sym in chains.COINS:
            for network in ("main", "regtest"):
                net = Net(sym, network)
                text = net.p2sh_address(b"\x51")
                self.assertEqual(net.script_for(text), swaptx.p2sh_script(b"\x51"), text)
                self.assertRaises(SwapError, net.script_for, text[:-1] + ("a" if text[-1] != "a" else "c"))

    def test_known_addresses(self):
        # Published in BIP173, BIP350 and the cashaddr specification.
        btc = Net("BTC", "main")
        self.assertEqual(btc.script_for("BC1QW508D6QEJXTDG4Y5R3ZARVARY0C5XW7KV8F3T4").hex(),
                         "0014751e76e8199196d454941c45d1b3a323f1433bd6")
        self.assertEqual(btc.script_for("bc1p0xlxvlhemja6c4dqv22uapctqupfhlxm9h8z3k2e72q4k9hcz7vqzk5jj0").hex(),
                         "512079be667ef9dcbbac55a06295ce870b07029bfcdb2dce28d959f2815b16f81798")
        bch, legacy = Net("BCH", "main"), "1BpEi6DfDAUFd7GtittLSdBeYJvcoaVggu"
        cash = "bitcoincash:qpm2qsznhks23z7629mms6s4cwef74vcwvy22gdx6a"
        self.assertEqual(bch.script_for(cash), bch.script_for(legacy))
        self.assertEqual(bch.script_for(cash[12:]), bch.script_for(legacy))

    def test_other_coins_addresses_are_refused(self):
        for a, b in (("BTC", "LTC"), ("DOGE", "NYC"), ("DASH", "BTC"), ("ZEC", "BTC"), ("NYC", "BTC")):
            text = chains.b58check_encode(Net(a, "main").p2pkh + self.H)
            self.assertRaises(SwapError, Net(b, "main").script_for, text)
        # BIP350 invalid: version 0 with a bech32m checksum, version 1 with bech32.
        for bad in ("bc1q0xlxvlhemja6c4dqv22uapctqupfhlxm9h8z3k2e72q4k9hcz7vqh2y7hd",
                    "bc1p38j9r5y49hruaue7wxjce0updqjuyyx0kh56v8s25huc6995vvpql3jow4"):
            self.assertRaises(SwapError, Net("BTC", "main").script_for, bad)

    def test_nyc_segwit_is_refused(self):
        prog = chains._regroup(self.H, 8, 5, True)
        expand = [ord(c) >> 5 for c in "nyc"] + [0] + [ord(c) & 31 for c in "nyc"]
        chk = chains._bech32_polymod(expand + [0] + prog + [0] * 6) ^ 1
        text = "nyc1" + "".join(chains.B32[d] for d in [0] + prog + [(chk >> 5 * (5 - i)) & 31 for i in range(6)])
        self.assertEqual(chains.segwit_script(text, "nyc"), b"\0\x14" + self.H)  # well formed
        with self.assertRaisesRegex(SwapError, "not safe yet"):
            Net("NYC", "main").script_for(text)


class Messages(unittest.TestCase):
    def test_damage_is_noticed(self):
        text = nycswap.pack("offer", {"a": 1})
        self.assertEqual(nycswap.unpack(text[:20] + "\n  " + text[20:], "offer"), {"a": 1})
        for bad in (text[:-1], text.replace("offer", "accept"), "hello", text[:-3] + "AAA"):
            self.assertRaises(SwapError, nycswap.unpack, bad, "offer")

    def test_amounts(self):
        self.assertEqual(nycswap.amount("1.00000001"), 100000001)
        for bad in ("0", "-1", "1.000000001", "nan", "inf", "x"):
            self.assertRaises(SwapError, nycswap.amount, bad)

    def test_time_limits_fit_together(self):
        p = nycswap.Policy
        self.assertGreater(p.nyc_lock - p.gap, p.min_coin_lock)
        self.assertGreaterEqual(p.gap, 12 * nycswap.HOUR)
        self.assertGreater(p.min_coin_lock, p.last_pay)
        self.assertGreater(p.last_pay, p.claim_window)


class Saving(unittest.TestCase):
    def test_store(self):
        with tempfile.TemporaryDirectory() as d:
            store = nycswap.Store(os.path.join(d, "s"))
            store.save({"id": "ab12", "x": 1})
            store.save({"id": "ab12", "x": 2})
            self.assertEqual(store.load("ab12")["x"], 2)
            self.assertEqual(store.ids(), ["ab12"])
            if os.name == "posix":
                self.assertEqual(os.stat(store.path("ab12")).st_mode & 0o777, 0o600)
            self.assertRaises(SwapError, store.path, "../x")


if __name__ == "__main__":
    unittest.main()
