// Copyright (c) 2024-2026 The NewYorkCoin Core developers
// Licensed under the Apache License, Version 2.0.
// Forked from coinbase/mesh-bitcoin.

package services

import (
	"context"

	"github.com/coinbase/rosetta-sdk-go/types"

	"github.com/NewYorkCoinNYC/mesh-newyorkcoin/configuration"
	nyc "github.com/NewYorkCoinNYC/mesh-newyorkcoin/newyorkcoin"
)

// NetworkAPIService implements the /network endpoints.
type NetworkAPIService struct {
	config *configuration.Configuration
	node   Node
	index  Index
}

// NetworkList implements /network/list.
func (s *NetworkAPIService) NetworkList(
	context.Context, *types.MetadataRequest,
) (*types.NetworkListResponse, *types.Error) {
	return &types.NetworkListResponse{NetworkIdentifiers: []*types.NetworkIdentifier{s.config.Network}}, nil
}

// NetworkOptions implements /network/options.
func (s *NetworkAPIService) NetworkOptions(
	context.Context, *types.NetworkRequest,
) (*types.NetworkOptionsResponse, *types.Error) {
	return &types.NetworkOptionsResponse{
		Version: &types.Version{
			RosettaVersion:    types.RosettaAPIVersion,
			NodeVersion:       NodeVersion,
			MiddlewareVersion: types.String(MiddlewareVersion),
		},
		Allow: &types.Allow{
			OperationStatuses:       nyc.OperationStatuses,
			OperationTypes:          nyc.OperationTypes,
			Errors:                  Errors,
			HistoricalBalanceLookup: HistoricalBalanceLookup,
			MempoolCoins:            MempoolCoins,
		},
	}, nil
}

// NetworkStatus implements /network/status. The current block is the last one
// whose balances are known, not the node's.
func (s *NetworkAPIService) NetworkStatus(
	ctx context.Context, _ *types.NetworkRequest,
) (*types.NetworkStatusResponse, *types.Error) {
	if s.config.Mode != configuration.Online {
		return nil, ErrUnavailableOffline
	}
	st := s.index.Status()
	if st.Height < 0 {
		return nil, ErrNotReady
	}
	peers, err := s.node.GetPeers(ctx)
	if err != nil {
		return nil, hidden(ErrNodeConnection, err)
	}
	target := s.index.Target()
	synced := target > 0 && st.Height >= target
	return &types.NetworkStatusResponse{
		CurrentBlockIdentifier: &types.BlockIdentifier{Index: st.Height, Hash: st.Hash},
		CurrentBlockTimestamp:  st.Time * nyc.MillisecondsPerSecond,
		GenesisBlockIdentifier: s.config.GenesisBlockIdentifier,
		SyncStatus:             &types.SyncStatus{CurrentIndex: &st.Height, TargetIndex: &target, Synced: &synced},
		Peers:                  peers,
	}, nil
}
