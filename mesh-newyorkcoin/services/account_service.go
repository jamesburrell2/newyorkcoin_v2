// Copyright (c) 2024-2026 The NewYorkCoin Core developers
// Licensed under the Apache License, Version 2.0.
// Forked from coinbase/mesh-bitcoin.

package services

import (
	"context"
	"strconv"

	"github.com/coinbase/rosetta-sdk-go/types"

	"github.com/NewYorkCoinNYC/mesh-newyorkcoin/configuration"
	nyc "github.com/NewYorkCoinNYC/mesh-newyorkcoin/newyorkcoin"
)

// AccountAPIService implements the /account endpoints.
type AccountAPIService struct {
	config *configuration.Configuration
	index  Index
}

// owner validates a requested account and returns the name it is indexed under.
func (s *AccountAPIService) owner(id *types.AccountIdentifier, currencies []*types.Currency) (string, *types.Error) {
	if id.SubAccount != nil {
		return "", invalidf(ErrInvalidInput, "sub-accounts are not supported")
	}
	for _, c := range currencies {
		if types.Hash(c) != types.Hash(s.config.Currency) {
			return "", invalidf(ErrInvalidInput, "currency %s is not supported", c.Symbol)
		}
	}
	// Outputs without a single owner are accounts named after the output.
	if nyc.IsCoinIdentifier(id.Address) {
		return id.Address, nil
	}
	script, err := nyc.AddressToScript(id.Address, s.config.Params)
	if err != nil {
		return "", wrapError(ErrInvalidAddress, err)
	}
	// Two encodings of one script address share a balance.
	address, ok := nyc.ScriptToAddress(script, s.config.Params)
	if !ok {
		return "", ErrInvalidAddress
	}
	return address, nil
}

// AccountBalance implements /account/balance.
func (s *AccountAPIService) AccountBalance(
	ctx context.Context, request *types.AccountBalanceRequest,
) (*types.AccountBalanceResponse, *types.Error) {
	if s.config.Mode != configuration.Online {
		return nil, ErrUnavailableOffline
	}
	owner, e := s.owner(request.AccountIdentifier, request.Currencies)
	if e != nil {
		return nil, e
	}
	value, at, err := s.index.Balance(ctx, owner, request.BlockIdentifier)
	if err != nil {
		return nil, lookupError(err)
	}
	return &types.AccountBalanceResponse{
		BlockIdentifier: at,
		Balances:        []*types.Amount{{Value: value, Currency: s.config.Currency}},
	}, nil
}

// AccountCoins implements /account/coins.
func (s *AccountAPIService) AccountCoins(
	_ context.Context, request *types.AccountCoinsRequest,
) (*types.AccountCoinsResponse, *types.Error) {
	if s.config.Mode != configuration.Online {
		return nil, ErrUnavailableOffline
	}
	owner, e := s.owner(request.AccountIdentifier, request.Currencies)
	if e != nil {
		return nil, e
	}
	unspent, at, err := s.index.Coins(owner)
	if err != nil {
		return nil, lookupError(err)
	}
	coins := make([]*types.Coin, len(unspent))
	for i, c := range unspent {
		coins[i] = &types.Coin{
			CoinIdentifier: &types.CoinIdentifier{Identifier: c.ID},
			Amount:         &types.Amount{Value: strconv.FormatUint(c.Value, 10), Currency: s.config.Currency},
		}
	}
	return &types.AccountCoinsResponse{BlockIdentifier: at, Coins: coins}, nil
}
