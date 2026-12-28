// Copyright (c) 2024-2026 The NewYorkCoin Core developers
// Licensed under the Apache License, Version 2.0.
// Forked from coinbase/mesh-bitcoin.

package services

import (
	"context"
	"errors"

	"github.com/coinbase/rosetta-sdk-go/types"

	"github.com/NewYorkCoinNYC/mesh-newyorkcoin/configuration"
	"github.com/NewYorkCoinNYC/mesh-newyorkcoin/indexer"
	nyc "github.com/NewYorkCoinNYC/mesh-newyorkcoin/newyorkcoin"
)

// MempoolAPIService implements the /mempool endpoints.
type MempoolAPIService struct {
	config *configuration.Configuration
	node   Node
	index  Index
}

// Mempool implements /mempool.
func (s *MempoolAPIService) Mempool(
	ctx context.Context, _ *types.NetworkRequest,
) (*types.MempoolResponse, *types.Error) {
	if s.config.Mode != configuration.Online {
		return nil, ErrUnavailableOffline
	}
	hashes, err := s.node.GetRawMempool(ctx)
	if err != nil {
		return nil, hidden(ErrNodeConnection, err)
	}
	ids := make([]*types.TransactionIdentifier, len(hashes))
	for i, h := range hashes {
		ids[i] = &types.TransactionIdentifier{Hash: h}
	}
	return &types.MempoolResponse{TransactionIdentifiers: ids}, nil
}

// MempoolTransaction implements /mempool/transaction.
func (s *MempoolAPIService) MempoolTransaction(
	ctx context.Context, request *types.MempoolTransactionRequest,
) (*types.MempoolTransactionResponse, *types.Error) {
	if s.config.Mode != configuration.Online {
		return nil, ErrUnavailableOffline
	}
	raw, err := s.node.GetMempoolTransaction(ctx, request.TransactionIdentifier.Hash)
	if err != nil {
		return nil, lookupError(err)
	}
	known := map[string]*nyc.PrevOut{}
	for _, in := range raw.Inputs {
		id := nyc.CoinIdentifier(in.TxHash, in.Vout)
		coin, err := s.index.Coin(id)
		if err == nil {
			known[id] = &coin.PrevOut
			continue
		}
		if !errors.Is(err, indexer.ErrCoinNotFound) {
			return nil, lookupError(err)
		}
		// The coin was created by another unconfirmed transaction.
		parent, err := s.node.GetMempoolTransaction(ctx, in.TxHash)
		if err != nil {
			return nil, lookupError(err)
		}
		for _, o := range parent.Outputs {
			if o.Index != in.Vout {
				continue
			}
			c, err := nyc.OutputCoin(parent.Hash, o, s.config.Params)
			if err != nil {
				return nil, hidden(ErrUnableToParseBlock, err)
			}
			known[id] = &c.PrevOut
		}
	}
	tx, err := s.node.ParseTransaction(raw, known, nyc.SuccessStatus)
	if err != nil {
		return nil, hidden(ErrUnableToParseBlock, err)
	}
	return &types.MempoolTransactionResponse{Transaction: tx}, nil
}
