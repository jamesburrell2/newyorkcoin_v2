// Copyright (c) 2024-2026 The NewYorkCoin Core developers
// Licensed under the Apache License, Version 2.0.
// Forked from coinbase/mesh-bitcoin.

package services

import (
	"net/http"

	"github.com/coinbase/rosetta-sdk-go/asserter"
	"github.com/coinbase/rosetta-sdk-go/server"

	"github.com/NewYorkCoinNYC/mesh-newyorkcoin/configuration"
)

// maxRequestBytes bounds request bodies. Even a very large signed transaction
// is far smaller.
const maxRequestBytes = 8 << 20

// NewRouter creates the HTTP handler. node and index are nil when offline; the
// endpoints that need them then answer that they are unavailable.
func NewRouter(config *configuration.Configuration, node Node, index Index, a *asserter.Asserter) http.Handler {
	router := server.NewRouter(
		server.NewNetworkAPIController(&NetworkAPIService{config: config, node: node, index: index}, a),
		server.NewBlockAPIController(&BlockAPIService{config: config, node: node, index: index}, a),
		server.NewAccountAPIController(&AccountAPIService{config: config, index: index}, a),
		server.NewMempoolAPIController(&MempoolAPIService{config: config, node: node, index: index}, a),
		server.NewConstructionAPIController(&ConstructionAPIService{config: config, node: node, index: index}, a),
	)
	return http.MaxBytesHandler(router, maxRequestBytes)
}
