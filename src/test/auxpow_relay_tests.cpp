// Copyright (c) 2026 The NewYorkCoin Core developers
// Distributed under the MIT software license, see the accompanying
// file COPYING or http://www.opensource.org/licenses/mit-license.php.

#include <blockencodings.h>
#include <chainparams.h>
#include <consensus/validation.h>
#include <streams.h>
#include <txmempool.h>
#include <util/strencodings.h>
#include <validation.h>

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

// A new node must accept the start of the real chain, whose difficulty followed an older rule.
BOOST_FIXTURE_TEST_CASE(mainnet_first_headers, TestingSetup)
{
    const std::vector<std::string> hex{
        "0100000048fe080d544440ed018ebc9f833ccbdfde676ce45f81fdc738302a065cf2975504d5fcbbbf971136b4a6b410a166f52d5af965907137ed9dce05e815850b222c40a81853ffff0f1e20f80000",
        "01000000ea2d406c44aeab774b62a84bc826fe62823c0205687676f00fedb7553a5934dfb83cf1b19e4c57e9fdd21eabe3adc4b185d9fcfebeecb36e1e67031a89d373dfedaa1853ffff0f1e0001f874",
        "0100000051692c28d9eb783a49e20dd056661936e082c1d83db09139e3f87746b8eac8eb5ea42cd4ff146e0ecd3dd0435236490f275b596d76f5945cc4f4116d049dbba6f2aa1853ffff0f1e00013126"};
    std::vector<CBlockHeader> headers;
    for (const std::string& h : hex) {
        CBlockHeader header;
        CDataStream(ParseHex(h), SER_NETWORK, PROTOCOL_VERSION) >> header;
        headers.push_back(header);
    }
    BlockValidationState state;
    BOOST_CHECK_MESSAGE(m_node.chainman->ProcessNewBlockHeaders(headers, state, Params()), state.ToString());
    BOOST_CHECK_EQUAL(WITH_LOCK(cs_main, return LookupBlockIndex(headers.back().GetHash())->nHeight), 3);
}

BOOST_AUTO_TEST_SUITE_END()
