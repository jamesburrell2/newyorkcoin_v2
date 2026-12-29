// Copyright (c) 2024-2026 The NewYorkCoin Core developers
// Licensed under the Apache License, Version 2.0.
// Forked from coinbase/mesh-bitcoin.

package newyorkcoin

import (
	"encoding/json"
	"fmt"

	"github.com/coinbase/rosetta-sdk-go/types"
)

const (
	// Blockchain is the blockchain name reported to the Rosetta API.
	Blockchain string = "NewYorkCoin"

	// MainnetNetwork is the network name for mainnet.
	MainnetNetwork string = "Mainnet"

	// TestnetNetwork is the network name for testnet.
	TestnetNetwork string = "Testnet"

	// RegtestNetwork is the network name for regtest.
	RegtestNetwork string = "Regtest"

	// Decimals is the number of decimal places in NYC (10^8 nyoshis).
	Decimals = 8

	// NyoshisInNYC is the number of nyoshis in 1 NYC.
	NyoshisInNYC = 100000000

	// InputOpType is the operation type for transaction inputs.
	InputOpType = "INPUT"

	// OutputOpType is the operation type for transaction outputs.
	OutputOpType = "OUTPUT"

	// CoinbaseOpType is the operation type for coinbase transactions.
	CoinbaseOpType = "COINBASE"

	// SuccessStatus is the status of all on-chain operations.
	SuccessStatus = "SUCCESS"

	// SkippedStatus is the status of BIP-30 skipped operations.
	SkippedStatus = "SKIPPED"

	// TransactionHashLength is the hex length of a txid.
	TransactionHashLength = 64

	// NullData is returned by the daemon for OP_RETURN outputs.
	NullData = "nulldata"
)

var (
	// MainnetGenesisBlockIdentifier is the NYC mainnet genesis block.
	MainnetGenesisBlockIdentifier = &types.BlockIdentifier{
		Hash:  "5597f25c062a3038c7fd815fe46c67dedfcb3c839fbc8e01ed4044540d08fe48",
		Index: 0,
	}

	// TestnetGenesisBlockIdentifier is the NYC testnet genesis block.
	TestnetGenesisBlockIdentifier = &types.BlockIdentifier{
		Hash:  "24463e4d3c625b0a9059f309044c2cf0d7e196cf2a6ecce901f24f681be33c8f",
		Index: 0,
	}

	// RegtestGenesisBlockIdentifier is the NYC private test network genesis block.
	RegtestGenesisBlockIdentifier = &types.BlockIdentifier{
		Hash:  "2f08f2b2d2f67a489799191baf2e76d317dd840e479abee58eaf29856cea0053",
		Index: 0,
	}

	// MainnetCurrency is the Rosetta Currency for NYC mainnet.
	MainnetCurrency = &types.Currency{
		Symbol:   "NYC",
		Decimals: Decimals,
	}

	// TestnetCurrency is the Rosetta Currency for NYC testnet.
	TestnetCurrency = &types.Currency{
		Symbol:   "tNYC",
		Decimals: Decimals,
	}

	// OperationTypes are all supported Rosetta operation types.
	OperationTypes = []string{
		InputOpType,
		OutputOpType,
		CoinbaseOpType,
	}

	// OperationStatuses are all supported Rosetta operation statuses.
	OperationStatuses = []*types.OperationStatus{
		{
			Status:     SuccessStatus,
			Successful: true,
		},
		{
			Status:     SkippedStatus,
			Successful: false,
		},
	}
)

// ScriptPubKey is a script placed on the output operations
// of a NYC transaction that must be satisfied to spend the output.
type ScriptPubKey struct {
	ASM          string   `json:"asm"`
	Hex          string   `json:"hex"`
	RequiredSigs int64    `json:"reqSigs,omitempty"`
	Type         string   `json:"type"`
	Addresses    []string `json:"addresses,omitempty"`
}

// ScriptSig is a script on the input operations of a
// NYC transaction that satisfies the ScriptPubKey.
type ScriptSig struct {
	ASM string `json:"asm"`
	Hex string `json:"hex"`
}

// BlockchainInfo is information about the NYC network.
type BlockchainInfo struct {
	Chain         string `json:"chain"`
	Blocks        int64  `json:"blocks"`
	BestBlockHash string `json:"bestblockhash"`
	// Softforks holds the state of each rule change, by name.
	Softforks map[string]Softfork `json:"softforks"`
}

// Softfork is the state of one rule change.
type Softfork struct {
	// Active is true when the rules apply to the next block.
	Active bool `json:"active"`
}

// PeerInfo is a collection of relevant info about a particular peer.
type PeerInfo struct {
	Addr           string `json:"addr"`
	Version        int64  `json:"version"`
	SubVer         string `json:"subver"`
	StartingHeight int64  `json:"startingheight"`
	RelayTxes      bool   `json:"relaytxes"`
	LastSend       int64  `json:"lastsend"`
	LastRecv       int64  `json:"lastrecv"`
	BanScore       int64  `json:"banscore"`
	SyncedBlocks   int64  `json:"synced_blocks"`
	SyncedHeaders  int64  `json:"synced_headers"`
}

// Block is a raw NYC block (with verbosity == 2).
type Block struct {
	Hash              string  `json:"hash"`
	Height            int64   `json:"height"`
	PreviousBlockHash string  `json:"previousblockhash"`
	Time              int64   `json:"time"`
	MedianTime        int64   `json:"mediantime"`
	Nonce             int64   `json:"nonce"`
	MerkleRoot        string  `json:"merkleroot"`
	Version           int32   `json:"version"`
	Size              int64   `json:"size"`
	Weight            int64   `json:"weight"`
	Bits              string  `json:"bits"`
	Difficulty        float64 `json:"difficulty"`

	Txs []*Transaction `json:"tx"`
}

// Metadata returns the metadata for a block.
func (b Block) Metadata() (map[string]interface{}, error) {
	m := &BlockMetadata{
		Nonce:      b.Nonce,
		MerkleRoot: b.MerkleRoot,
		Version:    b.Version,
		Size:       b.Size,
		Weight:     b.Weight,
		MedianTime: b.MedianTime,
		Bits:       b.Bits,
		Difficulty: b.Difficulty,
	}
	return types.MarshalMap(m)
}

// BlockMetadata is a collection of useful metadata in a block.
type BlockMetadata struct {
	Nonce      int64   `json:"nonce,omitempty"`
	MerkleRoot string  `json:"merkleroot,omitempty"`
	Version    int32   `json:"version,omitempty"`
	Size       int64   `json:"size,omitempty"`
	Weight     int64   `json:"weight,omitempty"`
	MedianTime int64   `json:"mediantime,omitempty"`
	Bits       string  `json:"bits,omitempty"`
	Difficulty float64 `json:"difficulty,omitempty"`
}

// Transaction is a raw NYC transaction.
type Transaction struct {
	Hex      string `json:"hex"`
	Hash     string `json:"txid"`
	Size     int64  `json:"size"`
	Vsize    int64  `json:"vsize"`
	Version  int32  `json:"version"`
	Locktime int64  `json:"locktime"`
	Weight   int64  `json:"weight"`

	Inputs  []*Input  `json:"vin"`
	Outputs []*Output `json:"vout"`
}

// Metadata returns the metadata for a transaction.
func (t Transaction) Metadata() (map[string]interface{}, error) {
	m := &TransactionMetadata{
		Size:     t.Size,
		Vsize:    t.Vsize,
		Version:  t.Version,
		Locktime: t.Locktime,
		Weight:   t.Weight,
	}
	return types.MarshalMap(m)
}

// TransactionMetadata is a collection of useful metadata in a transaction.
type TransactionMetadata struct {
	Size     int64 `json:"size,omitempty"`
	Vsize    int64 `json:"vsize,omitempty"`
	Version  int32 `json:"version,omitempty"`
	Locktime int64 `json:"locktime,omitempty"`
	Weight   int64 `json:"weight,omitempty"`
}

// Input is a raw input in a NYC transaction.
type Input struct {
	TxHash      string     `json:"txid"`
	Vout        int64      `json:"vout"`
	ScriptSig   *ScriptSig `json:"scriptSig"`
	Sequence    int64      `json:"sequence"`
	TxInWitness []string   `json:"txinwitness"`
	Coinbase    string     `json:"coinbase"`
	IsMWEB      bool       `json:"ismweb"`
}

// Metadata returns the metadata for an input.
func (i Input) Metadata() (map[string]interface{}, error) {
	m := &OperationMetadata{
		ScriptSig:   i.ScriptSig,
		Sequence:    i.Sequence,
		TxInWitness: i.TxInWitness,
		Coinbase:    i.Coinbase,
	}
	return types.MarshalMap(m)
}

// Output is a raw output in a NYC transaction.
type Output struct {
	Value        json.Number   `json:"value"`
	Index        int64         `json:"n"`
	ScriptPubKey *ScriptPubKey `json:"scriptPubKey"`
	IsMWEB       bool          `json:"ismweb"`
}

// Metadata returns the metadata for an output.
func (o Output) Metadata() (map[string]interface{}, error) {
	m := &OperationMetadata{
		ScriptPubKey: o.ScriptPubKey,
	}
	return types.MarshalMap(m)
}

// OperationMetadata is a collection of useful metadata from NYC inputs/outputs.
type OperationMetadata struct {
	Coinbase     string        `json:"coinbase,omitempty"`
	ScriptSig    *ScriptSig    `json:"scriptsig,omitempty"`
	Sequence     int64         `json:"sequence,omitempty"`
	TxInWitness  []string      `json:"txinwitness,omitempty"`
	ScriptPubKey *ScriptPubKey `json:"scriptPubKey,omitempty"`
}

// CoinIdentifier converts a tx hash and vout into the canonical identifier.
func CoinIdentifier(hash string, vout int64) string {
	return fmt.Sprintf("%s:%d", hash, vout)
}
