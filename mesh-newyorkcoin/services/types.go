// Copyright (c) 2024-2026 The NewYorkCoin Core developers
// Licensed under the Apache License, Version 2.0.
// Forked from coinbase/mesh-bitcoin.

package services

import (
	"context"

	"github.com/coinbase/rosetta-sdk-go/types"

	"github.com/NewYorkCoinNYC/mesh-newyorkcoin/indexer"
	nyc "github.com/NewYorkCoinNYC/mesh-newyorkcoin/newyorkcoin"
)

const (
	// NodeVersion is the nycd version this implementation is tested with.
	NodeVersion = "2.1.1"
	// MiddlewareVersion is the version of this service.
	MiddlewareVersion = "1.0.0"
	// HistoricalBalanceLookup says balances of earlier blocks can be queried.
	HistoricalBalanceLookup = true
	// MempoolCoins says unconfirmed coins are not part of /account/coins.
	MempoolCoins = false
)

// Node is the part of the NYC node the API needs.
type Node interface {
	SegwitActive(context.Context) (bool, error)
	GetPeers(context.Context) ([]*types.Peer, error)
	GetBlock(context.Context, *types.PartialBlockIdentifier) (*nyc.Block, error)
	GetRawMempool(context.Context) ([]string, error)
	GetMempoolTransaction(context.Context, string) (*nyc.Transaction, error)
	SendRawTransaction(context.Context, string) (string, error)
	ParseBlock(*nyc.Block, map[string]*nyc.PrevOut, map[string]bool) (*types.Block, error)
	ParseTransaction(*nyc.Transaction, map[string]*nyc.PrevOut, string) (*types.Transaction, error)
}

// Index is the part of the balance index the API needs.
type Index interface {
	Status() indexer.Status
	Target() int64
	Balance(context.Context, string, *types.PartialBlockIdentifier) (string, *types.BlockIdentifier, error)
	Coins(string) ([]indexer.Unspent, *types.BlockIdentifier, error)
	Coin(string) (*indexer.CoinInfo, error)
	Hydrate(*nyc.Block) (map[string]*nyc.PrevOut, map[string]bool, error)
}

// preprocessOptions travels from /construction/preprocess to /metadata.
type preprocessOptions struct {
	Coins         []spentCoin `json:"coins"`
	SegwitOutputs bool        `json:"segwit_outputs"`
}

type spentCoin struct {
	ID      string `json:"id"`
	Address string `json:"address"`
	Value   string `json:"value"`
}

// constructionMetadata travels from /construction/metadata to /payloads.
type constructionMetadata struct {
	Scripts      []string `json:"scripts"`
	SegwitActive bool     `json:"segwit_active"`
}

// unsignedTransaction carries what later offline steps need to know about the
// coins being spent.
type unsignedTransaction struct {
	Transaction string   `json:"transaction"`
	Scripts     []string `json:"scripts"`
	Values      []int64  `json:"values"`
}

// signedTransaction has the same content, with a signed transaction.
type signedTransaction struct {
	unsignedTransaction
	Signed bool `json:"signed"`
}
