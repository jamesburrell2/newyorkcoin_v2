// Copyright (c) 2024-2026 The NewYorkCoin Core developers
// Licensed under the Apache License, Version 2.0.

// Package indexer keeps every NYC coin and address balance on disk, so that
// balances can be answered for the current block and for any earlier one.
//
// Unlike Coinbase's Bitcoin implementation it does not store whole blocks: NYC
// has over 13 million of them and the node already serves them. Only coins,
// balances after each change, and block hashes are kept.
package indexer
