// Copyright (c) 2026 The NewYorkCoin Core developers
// Distributed under the MIT software license, see the accompanying
// file COPYING or http://www.opensource.org/licenses/mit-license.php.

#include <blockencodings.h>
#include <chainparams.h>
#include <streams.h>
#include <txmempool.h>

#include <test/util/setup_common.h>

#include <boost/test/unit_test.hpp>

BOOST_FIXTURE_TEST_SUITE(auxpow_relay_tests, RegTestingSetup)

BOOST_AUTO_TEST_CASE(compact_block_keeps_auxpow)
{
    // A merge-mined block's proof has to survive the trip, or the peer can't rebuild the block.
    CTxMemPool pool;
    CBlock block;
    for (int i = 0; i < 3; i++) {
        CMutableTransaction tx;
        tx.vin.resize(1);
        if (i > 0) tx.vin[0].prevout = COutPoint(InsecureRand256(), 0);
        tx.vout.resize(1);
        tx.vout[0].nValue = 42;
        block.vtx.push_back(MakeTransactionRef(tx));
    }
    block.nBits = 0x1e0ffff0;
    block.nVersion = (Params().GetConsensus().nAuxpowChainId << 16) | BLOCK_VERSION_AUXPOW | 5;

    auto auxpow = std::make_shared<CAuxPow>();
    auxpow->coinbaseTx = block.vtx[0];
    auxpow->parentBlock.nNonce = 12345;
    auxpow->vMerkleBranch.push_back(InsecureRand256());
    auxpow->hashBlock = auxpow->parentBlock.GetHash();
    block.auxpow = auxpow;

    CDataStream stream(SER_NETWORK, PROTOCOL_VERSION);
    stream << CBlockHeaderAndShortTxIDs(block, true);
    CBlockHeaderAndShortTxIDs shortIDs;
    stream >> shortIDs;
    BOOST_CHECK(stream.empty());

    PartiallyDownloadedBlock partialBlock(&pool, MWEB::Block());
    // The made-up proof isn't valid. This test is only about carrying it.
    partialBlock.m_check_block_mock = [](const CBlock&, BlockValidationState&, const Consensus::Params&, bool, bool) { return true; };
    BOOST_CHECK(partialBlock.InitData(shortIDs, {}) == READ_STATUS_OK);
    CBlock rebuilt;
    BOOST_CHECK(partialBlock.FillBlock(rebuilt, {block.vtx[1], block.vtx[2]}) == READ_STATUS_OK);

    CDataStream expected(SER_NETWORK, PROTOCOL_VERSION), actual(SER_NETWORK, PROTOCOL_VERSION);
    expected << block;
    actual << rebuilt;
    BOOST_CHECK(expected.str() == actual.str());
}

BOOST_AUTO_TEST_SUITE_END()
