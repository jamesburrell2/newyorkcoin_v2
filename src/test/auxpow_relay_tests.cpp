// Copyright (c) 2026 The NewYorkCoin Core developers
// Distributed under the MIT software license, see the accompanying
// file COPYING or http://www.opensource.org/licenses/mit-license.php.

#include <blockencodings.h>
#include <chainparams.h>
#include <coins.h>
#include <consensus/tx_check.h>
#include <consensus/tx_verify.h>
#include <consensus/validation.h>
#include <pow.h>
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

BOOST_FIXTURE_TEST_CASE(coinbase_maturity_by_height, TestingSetup)
{
    const Consensus::Params& main = Params().GetConsensus();
    BOOST_CHECK_EQUAL(main.CoinbaseMaturity(4799999), 30);
    BOOST_CHECK_EQUAL(main.CoinbaseMaturity(4800000), 240);

    // The same rule through CheckTxInputs
    for (const auto& [height, maturity] : std::vector<std::pair<int, int>>{{4799999, 30}, {4800000, 240}}) {
        CCoinsView base;
        CCoinsViewCache coins(&base);
        const COutPoint prevout(InsecureRand256(), 0);
        coins.AddCoin(prevout, Coin(CTxOut(COIN, CScript() << OP_TRUE), height, true, false), false);
        CMutableTransaction tx;
        tx.vin.emplace_back(prevout);
        tx.vout.emplace_back(COIN, CScript() << OP_TRUE);
        CAmount fee;
        TxValidationState early, ready;
        BOOST_CHECK(!Consensus::CheckTxInputs(CTransaction(tx), early, coins, height + maturity - 1, fee, main));
        BOOST_CHECK_EQUAL(early.GetRejectReason(), "bad-txns-premature-spend-of-coinbase");
        BOOST_CHECK(Consensus::CheckTxInputs(CTransaction(tx), ready, coins, height + maturity, fee, main));
    }
}

BOOST_AUTO_TEST_CASE(output_total_is_limited)
{
    CMutableTransaction tx;
    tx.vin.emplace_back(COutPoint(InsecureRand256(), 0));
    tx.vout.emplace_back(MAX_MONEY, CScript() << OP_TRUE);
    TxValidationState ok, total, single;
    BOOST_CHECK(CheckTransaction(CTransaction(tx), ok));
    tx.vout.emplace_back(1, CScript() << OP_TRUE);
    BOOST_CHECK(!CheckTransaction(CTransaction(tx), total));
    BOOST_CHECK_THROW(CTransaction(tx).GetValueOut(), std::runtime_error);
    tx.vout = {CTxOut(MAX_MONEY + 1, CScript() << OP_TRUE)};
    BOOST_CHECK(!CheckTransaction(CTransaction(tx), single));
}

BOOST_AUTO_TEST_CASE(auxpow_coinbase_without_input)
{
    CAuxPow auxpow;
    auxpow.coinbaseTx = MakeTransactionRef(CMutableTransaction());
    auxpow.nIndex = 0;
    auxpow.parentBlock.hashMerkleRoot = auxpow.coinbaseTx->GetHash();
    BOOST_CHECK(!auxpow.Check(InsecureRand256(), 1985, Params().GetConsensus()));
}

// Relaying nodes could add a witness to the proof's coinbase, because its txid doesn't cover one.
BOOST_AUTO_TEST_CASE(proof_coinbase_drops_witness)
{
    CMutableTransaction tx;
    tx.vin.resize(1);
    tx.vin[0].scriptSig = CScript() << 1;
    tx.vout.emplace_back(1, CScript() << OP_TRUE);
    CAuxPow plain;
    plain.coinbaseTx = MakeTransactionRef(tx);
    tx.vin[0].scriptWitness.stack.push_back({1, 2, 3});
    CAuxPow altered;
    altered.coinbaseTx = MakeTransactionRef(tx);
    BOOST_CHECK(altered.coinbaseTx->HasWitness());

    CDataStream expected(SER_NETWORK, PROTOCOL_VERSION), written(SER_NETWORK, PROTOCOL_VERSION);
    expected << plain;
    written << altered;
    BOOST_CHECK(expected.str() == written.str());

    // The same proof as an older node sends it, with the witness
    CDataStream old(SER_NETWORK, PROTOCOL_VERSION);
    old << altered.coinbaseTx;
    old.write(expected.data() + GetSerializeSize(*plain.coinbaseTx, PROTOCOL_VERSION), expected.size() - GetSerializeSize(*plain.coinbaseTx, PROTOCOL_VERSION));
    CAuxPow read;
    old >> read;
    BOOST_CHECK(old.empty());
    BOOST_CHECK(!read.coinbaseTx->HasWitness());
    BOOST_CHECK(read.coinbaseTx->GetHash() == plain.coinbaseTx->GetHash());
}

BOOST_AUTO_TEST_CASE(header_proof)
{
    const Consensus::Params& params = Params().GetConsensus();
    CBlockHeader header;
    header.nVersion = (params.nAuxpowChainId << 16) | BLOCK_VERSION_AUXPOW | 5;
    header.nBits = 0x207fffff;
    BOOST_CHECK(!CheckHeaderProof(header, nullptr, params));

    const uint256 hash = header.GetHash();
    std::vector<unsigned char> commitment{0xfa, 0xbe, 0x6d, 0x6d};
    commitment.insert(commitment.end(), std::make_reverse_iterator(hash.end()), std::make_reverse_iterator(hash.begin()));
    commitment.insert(commitment.end(), {1, 0, 0, 0, 0, 0, 0, 0});
    CMutableTransaction tx;
    tx.vin.resize(1);
    tx.vin[0].scriptSig = CScript(commitment.begin(), commitment.end());
    tx.vout.emplace_back(0, CScript() << OP_TRUE);
    CAuxPow proof;
    proof.coinbaseTx = MakeTransactionRef(tx);
    proof.nIndex = 0;
    proof.nChainIndex = 0;
    proof.parentBlock.nVersion = 1;
    proof.parentBlock.hashMerkleRoot = proof.coinbaseTx->GetHash();
    auto solve = [&](bool good) {
        while (CheckProofOfWork(proof.GetParentBlockPoWHash(), header.nBits, params) != good) ++proof.parentBlock.nNonce;
    };
    solve(true);
    BOOST_CHECK(CheckHeaderProof(header, &proof, params));
    solve(false);
    BOOST_CHECK(!CheckHeaderProof(header, &proof, params));

    // A parent with our own chain ID is refused on arrival, but a stored block with one stays readable.
    proof.parentBlock.nVersion = (params.nAuxpowChainId << 16) | 5;
    solve(true);
    BOOST_CHECK(proof.Check(hash, params.nAuxpowChainId, params));
    BOOST_CHECK(!CheckHeaderProof(header, &proof, params));
}

BOOST_AUTO_TEST_SUITE_END()
