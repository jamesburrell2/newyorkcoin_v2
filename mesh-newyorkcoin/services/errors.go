// Copyright (c) 2024-2026 The NewYorkCoin Core developers
// Licensed under the Apache License, Version 2.0.
// Forked from coinbase/mesh-bitcoin.

package services

import (
	"errors"
	"fmt"

	"github.com/coinbase/rosetta-sdk-go/types"
	"go.uber.org/zap"

	"github.com/NewYorkCoinNYC/mesh-newyorkcoin/indexer"
	nyc "github.com/NewYorkCoinNYC/mesh-newyorkcoin/newyorkcoin"
)

// Errors returned by the Rosetta API. Codes are part of the public interface
// and must not be reused.
var (
	ErrUnavailableOffline = &types.Error{Code: 1, Message: "Endpoint unavailable offline"}
	ErrNotReady           = &types.Error{Code: 2, Message: "Node is not ready", Retriable: true}
	ErrNodeConnection     = &types.Error{Code: 3, Message: "Unable to communicate with node", Retriable: true}
	// ErrBlockNotFound is retriable because the block may not be indexed yet.
	ErrBlockNotFound       = &types.Error{Code: 4, Message: "Block not found", Retriable: true}
	ErrUnableToParseBlock  = &types.Error{Code: 5, Message: "Unable to parse block"}
	ErrTransactionNotFound = &types.Error{Code: 6, Message: "Transaction not found"}
	ErrUnimplemented       = &types.Error{Code: 7, Message: "Endpoint not implemented"}
	ErrInvalidInput        = &types.Error{Code: 8, Message: "Invalid input"}
	ErrInvalidAddress      = &types.Error{Code: 9, Message: "Invalid address"}
	ErrUnclearIntent       = &types.Error{Code: 10, Message: "Unable to parse intent"}
	ErrCoinUnavailable     = &types.Error{Code: 11, Message: "Coin cannot be spent as requested"}
	ErrInvalidTransaction  = &types.Error{Code: 12, Message: "Invalid transaction"}
	ErrInvalidSignature    = &types.Error{Code: 13, Message: "Invalid signature"}
	ErrTransactionRejected = &types.Error{Code: 14, Message: "Transaction rejected by the node"}
	ErrSegwitNotActive     = &types.Error{Code: 15, Message: "SegWit addresses cannot be paid safely before activation"}
	ErrInternal            = &types.Error{Code: 16, Message: "Internal error", Retriable: true}

	// Errors is the list of all possible errors.
	Errors = []*types.Error{
		ErrUnavailableOffline, ErrNotReady, ErrNodeConnection, ErrBlockNotFound,
		ErrUnableToParseBlock, ErrTransactionNotFound, ErrUnimplemented, ErrInvalidInput,
		ErrInvalidAddress, ErrUnclearIntent, ErrCoinUnavailable, ErrInvalidTransaction,
		ErrInvalidSignature, ErrTransactionRejected, ErrSegwitNotActive, ErrInternal,
	}
)

// wrapError adds detail about the caller's own input to an error.
func wrapError(base *types.Error, err error) *types.Error {
	return &types.Error{
		Code: base.Code, Message: base.Message, Retriable: base.Retriable,
		Details: map[string]interface{}{"context": err.Error()},
	}
}

// hidden logs an internal failure and returns the error without its details,
// which could reveal addresses and paths of this server.
func hidden(base *types.Error, err error) *types.Error {
	zap.S().Warnw(base.Message, "error", err)
	return base
}

// lookupError translates errors of the node and the index.
func lookupError(err error) *types.Error {
	switch {
	case errors.Is(err, nyc.ErrBlockNotFound), errors.Is(err, indexer.ErrNotIndexed):
		return ErrBlockNotFound
	case errors.Is(err, nyc.ErrTransactionNotFound):
		return ErrTransactionNotFound
	case errors.Is(err, indexer.ErrInconsistent):
		return hidden(ErrInternal, err)
	default:
		return hidden(ErrNodeConnection, err)
	}
}

func invalidf(base *types.Error, format string, args ...interface{}) *types.Error {
	return wrapError(base, fmt.Errorf(format, args...))
}
