// Copyright (c) 2024-2026 The NewYorkCoin Core developers
// Licensed under the Apache License, Version 2.0.
// Forked from coinbase/mesh-bitcoin.

package newyorkcoin

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/coinbase/rosetta-sdk-go/types"
)

const (
	jSONRPCVersion = "1.0"
	rpcTimeout     = 40 * time.Second
	// maxIdleConns lets the indexer reuse its connections to the node.
	maxIdleConns = 16
	// maxRPCResponse bounds how much of a node reply is read into memory.
	maxRPCResponse = 256 << 20

	// Block verbosity 2 returns full transaction details.
	blockVerbosity = 2

	// Error codes returned by nycd.
	rpcInvalidAddressOrKey = -5
	rpcInvalidParameter    = -8

	// MillisecondsPerSecond converts block times to the units Rosetta expects.
	MillisecondsPerSecond = 1000
)

var (
	// ErrBlockNotFound is returned when the node does not have a block.
	ErrBlockNotFound = errors.New("block not found")
	// ErrTransactionNotFound is returned when the node does not have a transaction.
	ErrTransactionNotFound = errors.New("transaction not found")
	// ErrJSONRPCError is returned when the node answers with an error.
	ErrJSONRPCError = errors.New("JSON-RPC error")
	// ErrCoinUnknown is returned when an input spends a coin that was not supplied.
	ErrCoinUnknown = errors.New("spent coin is unknown")
	// ErrMWEBUnsupported is returned for MWEB data, which NYC does not activate.
	ErrMWEBUnsupported = errors.New("MWEB transactions are not supported")
)

type request struct {
	JSONRPC string        `json:"jsonrpc"`
	ID      int           `json:"id"`
	Method  string        `json:"method"`
	Params  []interface{} `json:"params"`
}

type responseError struct {
	Code    int64  `json:"code"`
	Message string `json:"message"`
}

type blockResponse struct {
	Result *Block         `json:"result"`
	Error  *responseError `json:"error"`
}

// LocalhostURL returns the RPC URL for the NYC daemon on localhost.
func LocalhostURL(port int) string {
	return fmt.Sprintf("http://127.0.0.1:%d", port)
}

// Login supplies the node's user name and password for each request.
type Login func() (user, password string, err error)

// Client is a JSON-RPC client for the NYC daemon.
type Client struct {
	baseURL    string
	login      Login
	currency   *types.Currency
	params     *Params
	httpClient *http.Client
}

// NewClient creates a new NYC RPC client.
func NewClient(
	baseURL string,
	currency *types.Currency,
	params *Params,
	login Login,
) *Client {
	return &Client{
		baseURL:  baseURL,
		login:    login,
		currency: currency,
		params:   params,
		httpClient: &http.Client{
			Timeout:   rpcTimeout,
			Transport: &http.Transport{MaxIdleConnsPerHost: maxIdleConns, IdleConnTimeout: time.Minute},
		},
	}
}

// call sends one JSON-RPC request and decodes its result.
func (c *Client) call(ctx context.Context, method string, result interface{}, params ...interface{}) error {
	if params == nil {
		params = []interface{}{}
	}
	body, err := json.Marshal(&request{JSONRPC: jSONRPCVersion, ID: 1, Method: method, Params: params})
	if err != nil {
		return fmt.Errorf("%s: encode request: %w", method, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("%s: create request: %w", method, err)
	}
	req.Header.Set("Content-Type", "application/json")
	user, password, err := c.login()
	if err != nil {
		return fmt.Errorf("%s: %w", method, err)
	}
	req.SetBasicAuth(user, password)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("%s: %w", method, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxRPCResponse))
	if err != nil {
		return fmt.Errorf("%s: read response: %w", method, err)
	}

	var envelope struct {
		Result json.RawMessage `json:"result"`
		Error  *responseError  `json:"error"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return fmt.Errorf("%w: %s: HTTP status %d", ErrJSONRPCError, method, resp.StatusCode)
	}
	if envelope.Error != nil {
		return &RPCError{Method: method, Code: envelope.Error.Code, Message: envelope.Error.Message}
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%w: %s: HTTP status %d", ErrJSONRPCError, method, resp.StatusCode)
	}
	if err := json.Unmarshal(envelope.Result, result); err != nil {
		return fmt.Errorf("%s: decode result: %w", method, err)
	}
	return nil
}

// RPCError is an error reported by the node itself.
type RPCError struct {
	Method  string
	Code    int64
	Message string
}

func (e *RPCError) Error() string {
	return fmt.Sprintf("%s: node error %d: %s", e.Method, e.Code, e.Message)
}

// Unwrap lets callers match any node error with ErrJSONRPCError.
func (e *RPCError) Unwrap() error { return ErrJSONRPCError }

func isRPCCode(err error, codes ...int64) bool {
	var e *RPCError
	if !errors.As(err, &e) {
		return false
	}
	for _, c := range codes {
		if e.Code == c {
			return true
		}
	}
	return false
}

// GetBlockchainInfo returns info about the NYC blockchain.
func (c *Client) GetBlockchainInfo(ctx context.Context) (*BlockchainInfo, error) {
	info := &BlockchainInfo{}
	if err := c.call(ctx, "getblockchaininfo", info); err != nil {
		return nil, err
	}
	return info, nil
}

// SegwitActive reports whether SegWit rules protect outputs from the next block
// on. Before that, anyone can spend a SegWit output. A node that does not report
// the rule change counts as not active.
func (c *Client) SegwitActive(ctx context.Context) (bool, error) {
	info, err := c.GetBlockchainInfo(ctx)
	if err != nil {
		return false, err
	}
	return info.Softforks[c.params.SegwitFork].Active, nil
}

// GetPeers returns a list of connected peers.
func (c *Client) GetPeers(ctx context.Context) ([]*types.Peer, error) {
	var info []*PeerInfo
	if err := c.call(ctx, "getpeerinfo", &info); err != nil {
		return nil, err
	}
	peers := make([]*types.Peer, len(info))
	for i, p := range info {
		peers[i] = &types.Peer{
			PeerID: p.Addr,
			Metadata: map[string]interface{}{
				"version":         p.Version,
				"subver":          p.SubVer,
				"starting_height": p.StartingHeight,
			},
		}
	}
	return peers, nil
}

// GetBlockHash returns the hash of the block at a height on the active chain.
func (c *Client) GetBlockHash(ctx context.Context, height int64) (string, error) {
	var hash string
	if err := c.call(ctx, "getblockhash", &hash, height); err != nil {
		if isRPCCode(err, rpcInvalidParameter, rpcInvalidAddressOrKey) {
			return "", fmt.Errorf("%w: height %d", ErrBlockNotFound, height)
		}
		return "", err
	}
	return hash, nil
}

// GetBlock returns the block at the given identifier.
func (c *Client) GetBlock(ctx context.Context, id *types.PartialBlockIdentifier) (*Block, error) {
	var hash string
	var err error
	switch {
	case id != nil && id.Hash != nil:
		hash = *id.Hash
	case id != nil && id.Index != nil:
		if hash, err = c.GetBlockHash(ctx, *id.Index); err != nil {
			return nil, err
		}
	default:
		info, err := c.GetBlockchainInfo(ctx)
		if err != nil {
			return nil, err
		}
		hash = info.BestBlockHash
	}

	block := &Block{}
	if err := c.call(ctx, "getblock", block, hash, blockVerbosity); err != nil {
		if isRPCCode(err, rpcInvalidAddressOrKey, rpcInvalidParameter) {
			return nil, ErrBlockNotFound
		}
		return nil, err
	}
	if id != nil && id.Index != nil && *id.Index != block.Height {
		return nil, fmt.Errorf("%w: hash and height do not match", ErrBlockNotFound)
	}
	return block, nil
}

// SendRawTransaction broadcasts a signed raw transaction.
func (c *Client) SendRawTransaction(ctx context.Context, rawTx string) (string, error) {
	var hash string
	if err := c.call(ctx, "sendrawtransaction", &hash, rawTx); err != nil {
		return "", err
	}
	return hash, nil
}

// GetRawMempool returns the list of transaction hashes in the mempool.
func (c *Client) GetRawMempool(ctx context.Context) ([]string, error) {
	hashes := []string{}
	if err := c.call(ctx, "getrawmempool", &hashes); err != nil {
		return nil, err
	}
	return hashes, nil
}

// GetMempoolTransaction returns an unconfirmed transaction.
func (c *Client) GetMempoolTransaction(ctx context.Context, hash string) (*Transaction, error) {
	var entry json.RawMessage
	if err := c.call(ctx, "getmempoolentry", &entry, hash); err != nil {
		if isRPCCode(err, rpcInvalidAddressOrKey, rpcInvalidParameter) {
			return nil, ErrTransactionNotFound
		}
		return nil, err
	}
	tx := &Transaction{}
	if err := c.call(ctx, "getrawtransaction", tx, hash, true); err != nil {
		if isRPCCode(err, rpcInvalidAddressOrKey, rpcInvalidParameter) {
			return nil, ErrTransactionNotFound
		}
		return nil, err
	}
	return tx, nil
}

// PruneBlockchain prunes the blockchain to the given height.
func (c *Client) PruneBlockchain(ctx context.Context, height int64) (int64, error) {
	var pruned int64
	err := c.call(ctx, "pruneblockchain", &pruned, height)
	return pruned, err
}

// Currency returns the currency associated with this client.
func (c *Client) Currency() *types.Currency { return c.currency }

// Params returns the address settings of the client's network.
func (c *Client) Params() *Params { return c.params }

// PrevOut is what an input needs to know about the coin it spends.
type PrevOut struct {
	Address string
	Value   int64
}

// Coin is an output, with its owner resolved.
type Coin struct {
	PrevOut
	Script []byte
	// Spendable is false for data outputs, which can never be spent.
	Spendable bool
}

// OutputCoin resolves the owner and exact value of an output. Outputs without a
// single owner are assigned the pseudo-address "txid:index", as in Coinbase's
// Bitcoin implementation, so that every balance stays accounted for.
func OutputCoin(txHash string, o *Output, p *Params) (*Coin, error) {
	if o.IsMWEB {
		return nil, ErrMWEBUnsupported
	}
	if o.ScriptPubKey == nil {
		return nil, fmt.Errorf("output %s has no script", CoinIdentifier(txHash, o.Index))
	}
	value, err := ParseAmount(o.Value.String())
	if err != nil {
		return nil, err
	}
	script, err := hex.DecodeString(o.ScriptPubKey.Hex)
	if err != nil {
		return nil, fmt.Errorf("output %s: %w", CoinIdentifier(txHash, o.Index), err)
	}
	address, ok := ScriptToAddress(script, p)
	if !ok {
		address = CoinIdentifier(txHash, o.Index)
	}
	return &Coin{
		PrevOut:   PrevOut{Address: address, Value: value},
		Script:    script,
		Spendable: o.ScriptPubKey.Type != NullData,
	}, nil
}

// ParseBlock converts a node block into Rosetta types. coins must hold every
// coin spent by the block that was created in an earlier block. Transactions in
// skipped are reported as having no effect on balances.
func (c *Client) ParseBlock(
	block *Block,
	coins map[string]*PrevOut,
	skipped map[string]bool,
) (*types.Block, error) {
	id := &types.BlockIdentifier{Hash: block.Hash, Index: block.Height}
	parent := id
	if block.Height != 0 {
		parent = &types.BlockIdentifier{Hash: block.PreviousBlockHash, Index: block.Height - 1}
	}
	metadata, err := block.Metadata()
	if err != nil {
		return nil, fmt.Errorf("block metadata: %w", err)
	}

	known := make(map[string]*PrevOut, len(coins))
	for k, v := range coins {
		known[k] = v
	}
	txs := make([]*types.Transaction, len(block.Txs))
	for i, tx := range block.Txs {
		// The genesis reward was never added to the node's set of coins.
		status := SuccessStatus
		if block.Height == 0 || skipped[tx.Hash] {
			status = SkippedStatus
		}
		if txs[i], err = c.ParseTransaction(tx, known, status); err != nil {
			return nil, fmt.Errorf("tx %s: %w", tx.Hash, err)
		}
	}
	return &types.Block{
		BlockIdentifier:       id,
		ParentBlockIdentifier: parent,
		Timestamp:             block.Time * MillisecondsPerSecond,
		Transactions:          txs,
		Metadata:              metadata,
	}, nil
}

// ParseTransaction converts one transaction and adds the coins it creates to
// known, so later transactions can spend them.
func (c *Client) ParseTransaction(
	tx *Transaction,
	known map[string]*PrevOut,
	status string,
) (*types.Transaction, error) {
	ops := make([]*types.Operation, 0, len(tx.Inputs)+len(tx.Outputs))
	add := func(op *types.Operation, networkIndex int64) {
		op.OperationIdentifier = &types.OperationIdentifier{Index: int64(len(ops)), NetworkIndex: &networkIndex}
		op.Status = types.String(status)
		ops = append(ops, op)
	}

	for i, in := range tx.Inputs {
		if in.IsMWEB {
			return nil, ErrMWEBUnsupported
		}
		metadata, err := in.Metadata()
		if err != nil {
			return nil, err
		}
		if in.Coinbase != "" {
			add(&types.Operation{Type: CoinbaseOpType, Metadata: metadata}, int64(i))
			continue
		}
		coinID := CoinIdentifier(in.TxHash, in.Vout)
		coin, ok := known[coinID]
		if !ok {
			return nil, fmt.Errorf("%w: %s", ErrCoinUnknown, coinID)
		}
		add(&types.Operation{
			Type:    InputOpType,
			Account: &types.AccountIdentifier{Address: coin.Address},
			Amount:  &types.Amount{Value: strconv.FormatInt(-coin.Value, 10), Currency: c.currency},
			CoinChange: &types.CoinChange{
				CoinIdentifier: &types.CoinIdentifier{Identifier: coinID},
				CoinAction:     types.CoinSpent,
			},
			Metadata: metadata,
		}, int64(i))
	}

	for _, out := range tx.Outputs {
		coin, err := OutputCoin(tx.Hash, out, c.params)
		if err != nil {
			return nil, err
		}
		metadata, err := out.Metadata()
		if err != nil {
			return nil, err
		}
		op := &types.Operation{
			Type:     OutputOpType,
			Account:  &types.AccountIdentifier{Address: coin.Address},
			Amount:   &types.Amount{Value: strconv.FormatInt(coin.Value, 10), Currency: c.currency},
			Metadata: metadata,
		}
		if coin.Spendable {
			coinID := CoinIdentifier(tx.Hash, out.Index)
			known[coinID] = &coin.PrevOut
			op.CoinChange = &types.CoinChange{
				CoinIdentifier: &types.CoinIdentifier{Identifier: coinID},
				CoinAction:     types.CoinCreated,
			}
		}
		add(op, out.Index)
	}

	metadata, err := tx.Metadata()
	if err != nil {
		return nil, err
	}
	return &types.Transaction{
		TransactionIdentifier: &types.TransactionIdentifier{Hash: tx.Hash},
		Operations:            ops,
		Metadata:              metadata,
	}, nil
}
