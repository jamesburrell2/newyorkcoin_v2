// Copyright (c) 2009-2010 Satoshi Nakamoto
// Copyright (c) 2009-2019 The Bitcoin Core developers
// Distributed under the MIT software license, see the accompanying
// file COPYING or http://www.opensource.org/licenses/mit-license.php.

#ifndef BITCOIN_CONSENSUS_PARAMS_H
#define BITCOIN_CONSENSUS_PARAMS_H

#include <consensus/consensus.h>
#include <uint256.h>
#include <limits>
#include <vector>

namespace Consensus {

enum DeploymentPos
{
    DEPLOYMENT_TESTDUMMY,
    DEPLOYMENT_TAPROOT, // Deployment of Schnorr/Taproot (BIPs 340-342)
    DEPLOYMENT_MWEB, // Deployment of MWEB (LIPs 0002-0004)
    DEPLOYMENT_CSV_SEGWIT, // Joint deployment of CSV (BIPs 68, 112, 113) and SegWit (BIPs 141, 143, 147), by miner readiness
    // NOTE: Also add new deployments to VersionBitsDeploymentInfo in versionbits.cpp
    MAX_VERSION_BITS_DEPLOYMENTS
};

/**
 * Struct for each individual consensus rule change using BIP9.
 */
struct BIP9Deployment {
    /** Bit position to select the particular bit in nVersion. */
    int bit;
    /** Start MedianTime for version bits miner confirmation. Can be a date in the past */
    int64_t nStartTime = 0;
    /** Timeout/expiry MedianTime for the deployment attempt. */
    int64_t nTimeout = 0;
    /** Start block height for version bits miner confirmation. Should be a retarget block, can be in the past */
    int64_t nStartHeight = 0;
    /** Timeout/expiry block height for the deployment attempt. Should be a retarget block. */
    int64_t nTimeoutHeight = 0;
    /** If nonzero, a block signals for this deployment by carrying our chain ID in the
     *  upper 16 bits of nVersion and a base version (low byte) of at least this value,
     *  instead of by a BIP9 bit. BIP9 needs the top three bits of nVersion to be 001,
     *  which can never be the case in a block that carries NYC's chain ID. */
    int nMinBaseVersion = 0;
    /** If nonzero, overrides nRuleChangeActivationThreshold for this deployment. */
    uint32_t nThreshold = 0;

    /** Constant for nTimeout very far in the future. */
    static constexpr int64_t NO_TIMEOUT = std::numeric_limits<int64_t>::max();

    /** Special value for nStartTime indicating that the deployment is always active.
     *  This is useful for testing, as it means tests don't need to deal with the activation
     *  process (which takes at least 3 BIP9 intervals). Only tests that specifically test the
     *  behaviour during activation cannot use this. */
    static constexpr int64_t ALWAYS_ACTIVE = -1;

    /** Special value for nStartTime indicating that the deployment is never active.
     *  This is useful for integrating the code changes for a new feature
     *  prior to deploying it on some or all networks. */
    static constexpr int64_t NEVER_ACTIVE = -2;
};

/**
 * Parameters that influence chain consensus.
 */
struct Params {
    uint256 hashGenesisBlock;
    int nSubsidyHalvingInterval;
    /** Block height at which BIP16 becomes active */
    int BIP16Height;
    /** Block height and hash at which BIP34 becomes active */
    int BIP34Height;
    uint256 BIP34Hash;
    /** Block height at which BIP65 becomes active */
    int BIP65Height;
    /** Block height at which BIP66 becomes active */
    int BIP66Height;
    /** Block height at which CSV (BIP68, BIP112 and BIP113) becomes active */
    int CSVHeight;
    /** Block height at which Segwit (BIP141, BIP143 and BIP147) becomes active.
     * Note that segwit v0 script rules are enforced on all blocks except the
     * BIP 16 exception blocks. */
    int SegwitHeight;
    /** Don't warn about unknown BIP 9 activations below this height.
     * This prevents us from warning about the CSV and segwit activations. */
    int MinBIP9WarningHeight;
    /**
     * Minimum blocks including miner confirmation of the total of 2016 blocks in a retargeting period,
     * (nPowTargetTimespan / nPowTargetSpacing) which is also used for BIP9 deployments.
     * Examples: 1916 for 95%, 1512 for testchains.
     */
    uint32_t nRuleChangeActivationThreshold;
    uint32_t nMinerConfirmationWindow;
    BIP9Deployment vDeployments[MAX_VERSION_BITS_DEPLOYMENTS];
    /** Proof of work parameters */
    uint256 powLimit;
    bool fPowAllowMinDifficultyBlocks;
    bool fPowNoRetargeting;
    int64_t nPowTargetSpacing;
    int64_t nPowTargetTimespan;
    /** First block whose difficulty follows GetNextWorkRequired(). Older blocks were mined
     *  under a different rule and are secured by the checkpoints instead. */
    int nDigiShieldHeight{0};
    /** Coinbase maturity for coinbases mined at nDigiShieldHeight or later */
    int nDigiShieldCoinbaseMaturity{COINBASE_MATURITY};
    /** Depth at which a coinbase mined at the given height can be spent */
    int CoinbaseMaturity(int nCoinHeight) const { return nCoinHeight >= nDigiShieldHeight ? nDigiShieldCoinbaseMaturity : COINBASE_MATURITY; }
    int64_t DifficultyAdjustmentInterval() const { return nPowTargetTimespan / nPowTargetSpacing; }
    /** The best chain should have at least this much work */
    uint256 nMinimumChainWork;
    /** By default assume that the signatures in ancestors of this block are valid */
    uint256 defaultAssumeValid;

    /** Optional one-block grandfather for the known MWEB input-metadata exploit. */
    uint256 mweb_input_metadata_grandfather_blockhash;

    /** MWEB kernels signaling pegouts must contain at least one pegout at and after this height. */
    int mweb_pegout_feature_activation_height{0};

    /** MWEB kernels signaling extra data must contain non-empty extra data at and after this height. */
    int mweb_extradata_feature_activation_height{0};

    /** Frozen MWEB output IDs that may not be spent. */
    std::vector<uint256> frozen_mweb_output_ids;

    /**
     * If true, witness commitments contain a payload equal to a Bitcoin Script solution
     * to the signet challenge. See BIP325.
     */
    bool signet_blocks{false};
    std::vector<uint8_t> signet_challenge;

    //
    // AuxPoW (merged mining) parameters.
    //

    /** Chain ID embedded in nVersion bits 16-31 of AuxPoW blocks.
     *  NYC uses chain ID 56 (0x38) — the original NewYorkCoin chain ID.
     *  Miners must put exactly this ID in the merged-mining commitment so that
     *  the same parent block cannot be reused for a different chain. */
    int nAuxpowChainId{1985};

    /** Refuse blocks without our chain ID from nDigiShieldHeight on, and merge-mined ones before it */
    bool fStrictChainId{false};

    /** If nonzero, new blocks use nVersion = (chain ID << 16) | nBlockBaseVersion.
     *  v1.3 and v1.14 nodes reject every block that lacks the chain ID, and v1.3 nodes
     *  also reject base versions below 3. If zero, new blocks use BIP9 versions. */
    int32_t nBlockBaseVersion{0};

    /** The nVersion that carries our chain ID and base version, without the AuxPoW flag. */
    int32_t ChainIdBlockVersion() const { return nAuxpowChainId * (1 << 16) + nBlockBaseVersion; }

    /** Whether SegWit is active or can become active on this chain. */
    bool SegwitDeployed() const
    {
        return SegwitHeight != std::numeric_limits<int>::max() ||
               vDeployments[DEPLOYMENT_CSV_SEGWIT].nStartTime != BIP9Deployment::NEVER_ACTIVE;
    }
};
} // namespace Consensus

#endif // BITCOIN_CONSENSUS_PARAMS_H
