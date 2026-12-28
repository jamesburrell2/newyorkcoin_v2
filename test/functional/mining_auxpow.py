#!/usr/bin/env python3
# Copyright (c) 2026 The NewYorkCoin Core developers
# Distributed under the MIT software license, see the accompanying
# file COPYING or http://www.opensource.org/licenses/mit-license.php.
"""Test merged mining, NYC block versions, and activation of CSV and SegWit by miner readiness.

-minerreadiness gives regtest mainnet's block versions and activation, with a
144-block window, of which 137 blocks (95%) must signal.
"""
from decimal import Decimal
from io import BytesIO
import hashlib
import struct

from test_framework.blocktools import create_coinbase
from test_framework.messages import (
    CBlockHeader,
    COIN,
    COutPoint,
    CTransaction,
    CTxIn,
    CTxOut,
    ser_uint256,
    uint256_from_compact,
)
from test_framework.script import CScript, OP_0, OP_TRUE, hash160
from test_framework.test_framework import BitcoinTestFramework
from test_framework.util import assert_equal, assert_raises_rpc_error

CHAIN_ID = 1985
VERSION_AUXPOW = 1 << 8
VERSION_V1_3 = CHAIN_ID << 16 | 3
VERSION_V1_14 = CHAIN_ID << 16 | 4
VERSION_V2 = CHAIN_ID << 16 | 5
GBT_PARAMS = {"rules": ["mweb", "segwit"]}
WINDOW = 144
THRESHOLD = 137
ANYONE_CAN_SPEND = CScript([OP_TRUE])


def pow_hash(header):
    data = header.serialize()
    return int.from_bytes(hashlib.scrypt(data, salt=data, n=1024, r=1, p=1, dklen=32), "little")


def solve_auxpow(block_hash, bits, *, solve=True):
    """Mine a parent block that commits to block_hash, and return the serialized CAuxPow."""
    parent_coinbase = create_coinbase(1)
    parent_coinbase.vin[0].scriptSig = CScript(
        b"\xfa\xbemm" + bytes.fromhex(block_hash) + struct.pack("<II", 1, 0))
    parent_coinbase.rehash()

    parent = CBlockHeader()
    parent.hashMerkleRoot = parent_coinbase.sha256
    target = uint256_from_compact(int(bits, 16))
    while (pow_hash(parent) <= target) != solve:
        parent.nNonce += 1
    parent.rehash()

    return (parent_coinbase.serialize_without_witness()
            + ser_uint256(parent.sha256)
            + b"\x00" + struct.pack("<i", 0)      # coinbase merkle branch and index
            + b"\x00" + struct.pack("<i", 0)      # chain merkle branch and index
            + parent.serialize()).hex()


class AuxpowTest(BitcoinTestFramework):
    def set_test_params(self):
        self.setup_clean_chain = True
        self.num_nodes = 2
        self.extra_args = [["-minerreadiness", "-acceptnonstdtxn=1"]] * 2

    def skip_test_if_missing_module(self):
        self.skip_if_no_wallet()

    def assert_old_nodes_accept_header(self, block_hash):
        """The header and coinbase rules of v1.3.1.20 and v1.14.3 that v2.1.1's blocks broke."""
        block = self.nodes[0].getblock(block_hash, 2)
        assert_equal(block["version"] >> 16, CHAIN_ID)
        assert block["version"] & 0xff >= 3
        height = bytes(CScript([block["height"]]))
        assert bytes.fromhex(block["tx"][0]["vin"][0]["coinbase"]).startswith(height)

    def status(self):
        return self.nodes[0].getblockchaininfo()["softforks"]["csv_segwit"]

    def mine(self, count, version=None):
        """Mine blocks, as a node that uses the given block version if there is one."""
        if version is None:
            self.nodes[0].generatetoaddress(count, self.address)
        else:
            self.restart_node(1, self.extra_args[1] + ["-blockversion=%d" % version])
            self.connect_nodes(0, 1)
            hashes = self.nodes[1].generatetoaddress(count, self.address)
            assert_equal(self.nodes[1].getblockheader(hashes[-1])["version"], version)
        self.sync_blocks()

    def run_test(self):
        self.address = self.nodes[0].getnewaddress()
        self.mine(1)
        self.test_getblocktemplate()
        self.test_merged_mining()
        self.test_payout_address_required()
        self.test_activation()

    def test_getblocktemplate(self):
        self.log.info("getblocktemplate gives a block version that older nodes accept")
        template = self.nodes[0].getblocktemplate(GBT_PARAMS)
        assert_equal(template["version"], VERSION_V2)
        assert_equal(template["rules"], ["taproot"])
        assert_equal(template["vbavailable"], {})
        self.assert_old_nodes_accept_header(self.nodes[0].getbestblockhash())

    def test_merged_mining(self):
        node = self.nodes[0]
        payout = self.nodes[1].getnewaddress()

        self.log.info("createauxblock returns work in the format of v1.3 and v1.14")
        work = node.createauxblock(payout)
        assert_equal(work["chainid"], CHAIN_ID)
        assert_equal(work["previousblockhash"], node.getbestblockhash())
        assert_equal(work["height"], node.getblockcount() + 1)
        target = uint256_from_compact(int(work["bits"], 16))
        assert_equal(int.from_bytes(bytes.fromhex(work["target"]), "little"), target)
        assert_equal(node.createauxblock(payout), work)
        assert node.createauxblock(self.address)["hash"] != work["hash"]

        self.log.info("submitauxblock rejects bad work and keeps the block available")
        assert_raises_rpc_error(-5, "Invalid coinbase payout address", node.createauxblock, "nonsense")
        assert_raises_rpc_error(-8, "block hash unknown", node.submitauxblock, "00" * 32, "00")
        assert_raises_rpc_error(-22, "AuxPow decode failed", node.submitauxblock, work["hash"], "00")
        assert_equal(node.submitauxblock(work["hash"], solve_auxpow("11" * 32, work["bits"])), False)
        assert_equal(node.submitauxblock(work["hash"], solve_auxpow(work["hash"], work["bits"], solve=False)), False)
        assert_equal(node.getbestblockhash(), work["previousblockhash"])

        self.log.info("submitauxblock accepts solved work, and the reward goes to the address")
        assert_equal(node.submitauxblock(work["hash"], solve_auxpow(work["hash"], work["bits"])), True)
        self.sync_blocks()
        assert_equal(self.nodes[1].getbestblockhash(), work["hash"])
        block = node.getblock(work["hash"], 2)
        assert_equal(block["version"], VERSION_V2 | VERSION_AUXPOW)
        assert_equal(block["tx"][0]["vout"][0]["scriptPubKey"]["addresses"], [payout])
        assert_equal(self.nodes[1].getbalances()["mine"]["immature"] * COIN, Decimal(work["coinbasevalue"]))
        self.assert_old_nodes_accept_header(work["hash"])

        self.log.info("Work on an old tip is dropped once there is work on the new one")
        assert_equal(node.createauxblock(payout)["previousblockhash"], work["hash"])
        assert_raises_rpc_error(-8, "block hash unknown", node.submitauxblock, work["hash"], "00")

    def test_payout_address_required(self):
        self.log.info("getauxblock needs -auxpowaddress")
        assert_raises_rpc_error(-1, "No payout address", self.nodes[0].getauxblock)
        payout = self.nodes[1].getnewaddress()
        self.restart_node(0, self.extra_args[0] + ["-auxpowaddress=" + payout])
        node = self.nodes[0]
        work = node.getauxblock()
        assert_equal(node.getauxblock(work["hash"], solve_auxpow(work["hash"], work["bits"])), True)
        coinbase = node.getblock(work["hash"], 2)["tx"][0]
        assert_equal(coinbase["vout"][0]["scriptPubKey"]["addresses"], [payout])
        self.connect_nodes(0, 1)
        self.sync_blocks()

    def spend(self, outpoint, value, *, sequence):
        tx = CTransaction()
        tx.nVersion = 2
        tx.vin = [CTxIn(outpoint, b"", sequence)]
        tx.vout = [CTxOut(value, ANYONE_CAN_SPEND)]
        tx.rehash()
        return tx

    def confirm(self, tx):
        """Mine a block with tx. Fails if the block would be invalid."""
        return self.nodes[0].generateblock(self.address, [tx.serialize().hex()])["hash"]

    def test_activation(self):
        node = self.nodes[0]

        self.log.info("Prepare spends that break CSV and SegWit rules but that older nodes accept")
        self.mine(100)
        self.mine(WINDOW - 1 - node.getblockcount() % WINDOW)
        coin = node.listunspent()[0]
        funding = CTransaction()
        funding.vin = [CTxIn(COutPoint(int(coin["txid"], 16), coin["vout"]))]
        p2wpkh = CScript([OP_0, hash160(b"someone else's key")])
        funding.vout = [CTxOut(COIN, ANYONE_CAN_SPEND)] * 2 + [CTxOut(COIN, p2wpkh)] * 2
        signed = node.signrawtransactionwithwallet(funding.serialize().hex())
        assert signed["complete"]
        funding.deserialize(BytesIO(bytes.fromhex(signed["hex"])))
        funding.rehash()
        self.confirm(funding)
        too_early = [self.spend(COutPoint(funding.sha256, i), COIN, sequence=5000) for i in (0, 1)]
        stolen = [self.spend(COutPoint(funding.sha256, i), COIN, sequence=0xffffffff) for i in (2, 3)]

        self.log.info("Before activation, blocks with such spends do not split the chain")
        self.confirm(too_early[0])
        self.confirm(stolen[0])
        self.sync_blocks()
        assert_equal(self.status()["active"], False)

        self.log.info("Blocks of older nodes do not signal, whatever their number")
        self.mine(WINDOW - 1 - node.getblockcount() % WINDOW, VERSION_V1_14)
        assert_equal(self.status()["bip8"]["status"], "started")
        self.mine(WINDOW, VERSION_V1_3)
        self.mine(WINDOW - 1, VERSION_V1_14)
        assert_equal(self.status()["bip8"]["statistics"]["count"], 0)
        assert_equal(self.status()["bip8"]["min_base_version"], 5)
        self.mine(1, VERSION_V1_14)
        assert_equal(self.status()["bip8"]["status"], "started")

        self.log.info("One block short of 95% is not enough")
        self.mine(WINDOW - THRESHOLD + 1, VERSION_V1_14)
        self.mine(THRESHOLD - 1)
        assert_equal(self.status()["bip8"]["status"], "started")

        self.log.info("95% locks in, and activates one window later")
        self.mine(WINDOW - THRESHOLD, VERSION_V1_14)
        self.mine(THRESHOLD)
        assert_equal(self.status()["bip8"]["status"], "locked_in")
        self.mine(WINDOW - 1)
        assert_equal(self.status()["active"], False)
        self.mine(1)
        assert_equal(self.status()["active"], True)
        assert_equal(self.status()["height"], node.getblockcount() + 1)
        assert_equal(node.getblocktemplate(GBT_PARAMS)["rules"][:2], ["csv", "!segwit"])
        assert_equal(node.getblocktemplate(GBT_PARAMS)["version"], VERSION_V2)

        self.log.info("After activation, both rules are enforced")
        assert_raises_rpc_error(-25, "bad-txns-nonfinal", self.confirm, too_early[1])
        assert_raises_rpc_error(-25, "block-validation-failed", self.confirm, stolen[1])

        self.log.info("After activation, plain and merge-mined blocks with our chain ID are still valid")
        self.mine(1, VERSION_V1_3)
        self.mine(1, VERSION_V1_14)
        work = node.createauxblock(self.address)
        assert_equal(node.submitauxblock(work["hash"], solve_auxpow(work["hash"], work["bits"])), True)
        self.sync_blocks()

        self.log.info("The state survives a restart and a reindex")
        height, tip = node.getblockcount(), node.getbestblockhash()
        self.restart_node(0, self.extra_args[0] + ["-reindex"])
        self.wait_until(lambda: self.nodes[0].getblockcount() == height)
        assert_equal(self.nodes[0].getbestblockhash(), tip)
        assert_equal(self.status()["active"], True)


if __name__ == '__main__':
    AuxpowTest().main()
