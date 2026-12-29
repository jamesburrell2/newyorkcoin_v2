// Copyright (c) 2024-2026 The NewYorkCoin Core developers
// Licensed under the Apache License, Version 2.0.
// Forked from coinbase/mesh-bitcoin.

package services

import (
	"context"

	"github.com/coinbase/rosetta-sdk-go/types"

	"github.com/NewYorkCoinNYC/mesh-newyorkcoin/configuration"
)

// BlockAPIService implements the /block endpoints.
type BlockAPIService struct {
	config *configuration.Configuration
	node   Node
	index  Index
}

func (s *BlockAPIService) block(ctx context.Context, id *types.PartialBlockIdentifier) (*types.Block, *types.Error) {
	if id == nil || (id.Index == nil && id.Hash == nil) {
		st := s.index.Status()
		if st.Height < 0 {
			return nil, ErrNotReady
		}
		id = &types.PartialBlockIdentifier{Index: &st.Height, Hash: &st.Hash}
	}
	raw, err := s.node.GetBlock(ctx, id)
	if err != nil {
		return nil, lookupError(err)
	}
	coins, skipped, err := s.index.Hydrate(raw)
	if err != nil {
		return nil, lookupError(err)
	}
	block, err := s.node.ParseBlock(raw, coins, skipped)
	if err != nil {
		return nil, hidden(ErrUnableToParseBlock, err)
	}
	return block, nil
}

// Block implements /block.
func (s *BlockAPIService) Block(
	ctx context.Context, request *types.BlockRequest,
) (*types.BlockResponse, *types.Error) {
	if s.config.Mode != configuration.Online {
		return nil, ErrUnavailableOffline
	}
	block, e := s.block(ctx, request.BlockIdentifier)
	if e != nil {
		return nil, e
	}
	return &types.BlockResponse{Block: block}, nil
}

// BlockTransaction implements /block/transaction.
func (s *BlockAPIService) BlockTransaction(
	ctx context.Context, request *types.BlockTransactionRequest,
) (*types.BlockTransactionResponse, *types.Error) {
	if s.config.Mode != configuration.Online {
		return nil, ErrUnavailableOffline
	}
	block, e := s.block(ctx, types.ConstructPartialBlockIdentifier(request.BlockIdentifier))
	if e != nil {
		return nil, e
	}
	for _, tx := range block.Transactions {
		if tx.TransactionIdentifier.Hash == request.TransactionIdentifier.Hash {
			return &types.BlockTransactionResponse{Transaction: tx}, nil
		}
	}
	return nil, ErrTransactionNotFound
}
