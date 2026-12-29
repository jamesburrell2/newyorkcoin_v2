// Copyright (c) 2024-2026 The NewYorkCoin Core developers
// Licensed under the Apache License, Version 2.0.
// Forked from coinbase/mesh-bitcoin.

package services

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"strconv"

	"github.com/btcsuite/btcd/btcec/v2"
	"github.com/btcsuite/btcd/btcec/v2/ecdsa"
	"github.com/btcsuite/btcd/chaincfg/chainhash"
	"github.com/btcsuite/btcd/txscript"
	"github.com/btcsuite/btcd/wire"
	"github.com/coinbase/rosetta-sdk-go/types"

	"github.com/NewYorkCoinNYC/mesh-newyorkcoin/configuration"
	"github.com/NewYorkCoinNYC/mesh-newyorkcoin/indexer"
	nyc "github.com/NewYorkCoinNYC/mesh-newyorkcoin/newyorkcoin"
)

const (
	// txVersion 1 is accepted by every node version on the network.
	txVersion = 1
	// compactSigLen is the length of a signature as R followed by S.
	compactSigLen = 64
)

// ConstructionAPIService implements the /construction endpoints.
type ConstructionAPIService struct {
	config *configuration.Configuration
	node   Node
	index  Index
}

// payment is a validated request to spend coins.
type payment struct {
	coins   []spentCoin
	values  []int64
	points  []wire.OutPoint
	outputs []*wire.TxOut
	segwit  bool // pays at least one SegWit address
}

// parsePayment checks that the operations describe one complete payment.
func (s *ConstructionAPIService) parsePayment(ops []*types.Operation) (*payment, error) {
	p := &payment{}
	in, out := new(big.Int), new(big.Int)
	seen := map[wire.OutPoint]bool{}
	for i, op := range ops {
		if op.Type != nyc.InputOpType && op.Type != nyc.OutputOpType {
			return nil, fmt.Errorf("operation %d: type %q cannot be constructed", i, op.Type)
		}
		if op.Account == nil || op.Account.SubAccount != nil || op.Amount == nil || op.Amount.Currency == nil {
			return nil, fmt.Errorf("operation %d: an account and an amount are required", i)
		}
		if types.Hash(op.Amount.Currency) != types.Hash(s.config.Currency) {
			return nil, fmt.Errorf("operation %d: unsupported currency", i)
		}
		value, err := strconv.ParseInt(op.Amount.Value, 10, 64)
		if err != nil || value == 0 || value == math.MinInt64 {
			return nil, fmt.Errorf("operation %d: invalid amount", i)
		}
		if (op.Type == nyc.InputOpType) != (value < 0) {
			return nil, fmt.Errorf("operation %d: inputs must be negative and outputs positive", i)
		}

		if op.Type == nyc.OutputOpType {
			script, err := nyc.AddressToScript(op.Account.Address, s.config.Params)
			if err != nil {
				return nil, fmt.Errorf("operation %d: %w", i, err)
			}
			p.segwit = p.segwit || txscript.IsWitnessProgram(script)
			p.outputs = append(p.outputs, wire.NewTxOut(value, script))
			out.Add(out, big.NewInt(value))
			continue
		}

		if op.CoinChange == nil || op.CoinChange.CoinAction != types.CoinSpent || op.CoinChange.CoinIdentifier == nil {
			return nil, fmt.Errorf("operation %d: the coin to spend is missing", i)
		}
		id := op.CoinChange.CoinIdentifier.Identifier
		point, err := parseOutPoint(id)
		if err != nil {
			return nil, fmt.Errorf("operation %d: %w", i, err)
		}
		if seen[*point] {
			return nil, fmt.Errorf("operation %d: coin %s is spent twice", i, id)
		}
		seen[*point] = true
		p.points = append(p.points, *point)
		p.values = append(p.values, -value)
		p.coins = append(p.coins, spentCoin{ID: id, Address: op.Account.Address, Value: strconv.FormatInt(-value, 10)})
		in.Add(in, big.NewInt(-value))
	}
	if len(p.coins) == 0 || len(p.outputs) == 0 {
		return nil, errors.New("at least one input and one output are required")
	}
	if out.Cmp(in) > 0 {
		return nil, errors.New("outputs are worth more than inputs")
	}
	return p, nil
}

func parseOutPoint(id string) (*wire.OutPoint, error) {
	if !nyc.IsCoinIdentifier(id) {
		return nil, fmt.Errorf("invalid coin identifier %q", id)
	}
	hash, err := chainhash.NewHashFromStr(id[:nyc.TransactionHashLength])
	if err != nil {
		return nil, err
	}
	index, err := strconv.ParseUint(id[nyc.TransactionHashLength+1:], 10, 32)
	if err != nil {
		return nil, err
	}
	return wire.NewOutPoint(hash, uint32(index)), nil
}

// ConstructionDerive implements /construction/derive.
func (s *ConstructionAPIService) ConstructionDerive(
	_ context.Context, request *types.ConstructionDeriveRequest,
) (*types.ConstructionDeriveResponse, *types.Error) {
	if request.PublicKey == nil || request.PublicKey.CurveType != types.Secp256k1 {
		return nil, invalidf(ErrInvalidInput, "a secp256k1 public key is required")
	}
	address, err := nyc.PubKeyToAddress(request.PublicKey.Bytes, s.config.Params)
	if err != nil {
		return nil, wrapError(ErrInvalidInput, err)
	}
	return &types.ConstructionDeriveResponse{AccountIdentifier: &types.AccountIdentifier{Address: address}}, nil
}

// ConstructionPreprocess implements /construction/preprocess.
func (s *ConstructionAPIService) ConstructionPreprocess(
	_ context.Context, request *types.ConstructionPreprocessRequest,
) (*types.ConstructionPreprocessResponse, *types.Error) {
	p, err := s.parsePayment(request.Operations)
	if err != nil {
		return nil, wrapError(ErrUnclearIntent, err)
	}
	options, err := types.MarshalMap(&preprocessOptions{Coins: p.coins, SegwitOutputs: p.segwit})
	if err != nil {
		return nil, hidden(ErrInternal, err)
	}
	return &types.ConstructionPreprocessResponse{Options: options}, nil
}

// ConstructionMetadata implements /construction/metadata. It confirms with the
// index that every coin exists, is unspent and is worth what the caller says.
func (s *ConstructionAPIService) ConstructionMetadata(
	ctx context.Context, request *types.ConstructionMetadataRequest,
) (*types.ConstructionMetadataResponse, *types.Error) {
	if s.config.Mode != configuration.Online {
		return nil, ErrUnavailableOffline
	}
	var options preprocessOptions
	if err := types.UnmarshalMap(request.Options, &options); err != nil || len(options.Coins) == 0 {
		return nil, invalidf(ErrInvalidInput, "options must come from /construction/preprocess")
	}
	tip := s.index.Status()
	if tip.Height < 0 {
		return nil, ErrNotReady
	}
	active := false
	if options.SegwitOutputs {
		var err error
		if active, err = s.node.SegwitActive(ctx); err != nil {
			return nil, hidden(ErrNodeConnection, err)
		}
		if !active {
			return nil, ErrSegwitNotActive
		}
	}
	scripts := make([]string, len(options.Coins))
	for i, want := range options.Coins {
		coin, err := s.index.Coin(want.ID)
		if errors.Is(err, indexer.ErrCoinNotFound) {
			return nil, invalidf(ErrCoinUnavailable, "coin %s does not exist or is not confirmed", want.ID)
		}
		if err != nil {
			return nil, lookupError(err)
		}
		switch {
		case coin.Spent:
			return nil, invalidf(ErrCoinUnavailable, "coin %s is already spent", want.ID)
		case strconv.FormatInt(coin.Value, 10) != want.Value:
			return nil, invalidf(ErrCoinUnavailable, "coin %s has a different value", want.ID)
		case coin.Address != want.Address:
			return nil, invalidf(ErrCoinUnavailable, "coin %s belongs to another address", want.ID)
		}
		scripts[i] = hex.EncodeToString(coin.Script)
	}
	metadata, err := types.MarshalMap(&constructionMetadata{Scripts: scripts, SegwitActive: active})
	if err != nil {
		return nil, hidden(ErrInternal, err)
	}
	return &types.ConstructionMetadataResponse{
		Metadata: metadata,
		// NYC payments confirm without a fee.
		SuggestedFee: []*types.Amount{{Value: "0", Currency: s.config.Currency}},
	}, nil
}

// ConstructionPayloads implements /construction/payloads.
func (s *ConstructionAPIService) ConstructionPayloads(
	_ context.Context, request *types.ConstructionPayloadsRequest,
) (*types.ConstructionPayloadsResponse, *types.Error) {
	p, err := s.parsePayment(request.Operations)
	if err != nil {
		return nil, wrapError(ErrUnclearIntent, err)
	}
	var metadata constructionMetadata
	if err := types.UnmarshalMap(request.Metadata, &metadata); err != nil || len(metadata.Scripts) != len(p.coins) {
		return nil, invalidf(ErrInvalidInput, "metadata must come from /construction/metadata")
	}
	if p.segwit && !metadata.SegwitActive {
		return nil, ErrSegwitNotActive
	}

	tx := wire.NewMsgTx(txVersion)
	for i := range p.points {
		tx.AddTxIn(wire.NewTxIn(&p.points[i], nil, nil))
	}
	for _, o := range p.outputs {
		tx.AddTxOut(o)
	}
	body := &unsignedTransaction{Scripts: metadata.Scripts, Values: p.values}
	spent, err := newSpentOutputs(tx, body, s.config.Params)
	if err != nil {
		return nil, wrapError(ErrInvalidTransaction, err)
	}

	payloads := make([]*types.SigningPayload, len(tx.TxIn))
	for i := range tx.TxIn {
		if spent.address[i] != p.coins[i].Address {
			return nil, invalidf(ErrCoinUnavailable, "coin %s belongs to another address", p.coins[i].ID)
		}
		hash, err := spent.sigHash(i)
		if err != nil {
			return nil, wrapError(ErrInvalidTransaction, fmt.Errorf("input %d: %w", i, err))
		}
		payloads[i] = &types.SigningPayload{
			AccountIdentifier: &types.AccountIdentifier{Address: spent.address[i]},
			Bytes:             hash,
			SignatureType:     types.Ecdsa,
		}
	}
	if body.Transaction, err = encodeTx(tx); err != nil {
		return nil, hidden(ErrInternal, err)
	}
	encoded, err := encodeBody(body)
	if err != nil {
		return nil, hidden(ErrInternal, err)
	}
	return &types.ConstructionPayloadsResponse{UnsignedTransaction: encoded, Payloads: payloads}, nil
}

// spentOutputs knows the coins a transaction spends.
type spentOutputs struct {
	tx      *wire.MsgTx
	outs    []*wire.TxOut
	address []string
	fetcher *txscript.MultiPrevOutFetcher
	hashes  *txscript.TxSigHashes
}

func newSpentOutputs(tx *wire.MsgTx, body *unsignedTransaction, params *nyc.Params) (*spentOutputs, error) {
	if len(tx.TxIn) == 0 || len(tx.TxOut) == 0 || len(body.Scripts) != len(tx.TxIn) || len(body.Values) != len(tx.TxIn) {
		return nil, errors.New("transaction is incomplete")
	}
	sp := &spentOutputs{tx: tx, fetcher: txscript.NewMultiPrevOutFetcher(nil)}
	for i, in := range tx.TxIn {
		script, err := hex.DecodeString(body.Scripts[i])
		if err != nil {
			return nil, fmt.Errorf("input %d: invalid script", i)
		}
		address, ok := nyc.ScriptToAddress(script, params)
		if !ok {
			return nil, fmt.Errorf("input %d: this kind of coin cannot be spent here", i)
		}
		out := wire.NewTxOut(body.Values[i], script)
		sp.outs = append(sp.outs, out)
		sp.address = append(sp.address, address)
		sp.fetcher.AddPrevOut(in.PreviousOutPoint, out)
	}
	sp.hashes = txscript.NewTxSigHashes(tx, sp.fetcher)
	return sp, nil
}

func (sp *spentOutputs) sigHash(i int) ([]byte, error) {
	script := sp.outs[i].PkScript
	switch class := txscript.GetScriptClass(script); class {
	case txscript.PubKeyHashTy, txscript.PubKeyTy:
		return txscript.CalcSignatureHash(script, txscript.SigHashAll, sp.tx, i)
	case txscript.WitnessV0PubKeyHashTy:
		return txscript.CalcWitnessSigHash(script, sp.hashes, txscript.SigHashAll, sp.tx, i, sp.outs[i].Value)
	default:
		return nil, fmt.Errorf("coins of type %s cannot be spent here", class)
	}
}

// verify runs the network's own script rules over every input.
func (sp *spentOutputs) verify() error {
	hashes := txscript.NewTxSigHashes(sp.tx, sp.fetcher)
	for i, out := range sp.outs {
		engine, err := txscript.NewEngine(out.PkScript, sp.tx, i, txscript.StandardVerifyFlags, nil, hashes, out.Value, sp.fetcher)
		if err == nil {
			err = engine.Execute()
		}
		if err != nil {
			return fmt.Errorf("input %d: signature does not match the coin: %w", i, err)
		}
	}
	return nil
}

// ConstructionCombine implements /construction/combine. The result is only
// returned if every signature is valid.
func (s *ConstructionAPIService) ConstructionCombine(
	_ context.Context, request *types.ConstructionCombineRequest,
) (*types.ConstructionCombineResponse, *types.Error) {
	body := &unsignedTransaction{}
	tx, err := decodeBody(request.UnsignedTransaction, body, &body.Transaction)
	if err != nil {
		return nil, wrapError(ErrInvalidTransaction, err)
	}
	spent, err := newSpentOutputs(tx, body, s.config.Params)
	if err != nil {
		return nil, wrapError(ErrInvalidTransaction, err)
	}
	if len(request.Signatures) != len(tx.TxIn) {
		return nil, invalidf(ErrInvalidSignature, "%d signatures for %d inputs", len(request.Signatures), len(tx.TxIn))
	}
	for i, sig := range request.Signatures {
		der, err := derSignature(sig)
		if err != nil {
			return nil, wrapError(ErrInvalidSignature, fmt.Errorf("input %d: %w", i, err))
		}
		switch class := txscript.GetScriptClass(spent.outs[i].PkScript); class {
		case txscript.PubKeyHashTy:
			tx.TxIn[i].SignatureScript, err = txscript.NewScriptBuilder().AddData(der).AddData(sig.PublicKey.Bytes).Script()
		case txscript.PubKeyTy:
			tx.TxIn[i].SignatureScript, err = txscript.NewScriptBuilder().AddData(der).Script()
		case txscript.WitnessV0PubKeyHashTy:
			tx.TxIn[i].Witness = wire.TxWitness{der, sig.PublicKey.Bytes}
		default:
			err = fmt.Errorf("coins of type %s cannot be spent here", class)
		}
		if err != nil {
			return nil, wrapError(ErrInvalidTransaction, fmt.Errorf("input %d: %w", i, err))
		}
	}
	if err := spent.verify(); err != nil {
		return nil, wrapError(ErrInvalidSignature, err)
	}
	if body.Transaction, err = encodeTx(tx); err != nil {
		return nil, hidden(ErrInternal, err)
	}
	encoded, err := encodeBody(&signedTransaction{unsignedTransaction: *body, Signed: true})
	if err != nil {
		return nil, hidden(ErrInternal, err)
	}
	return &types.ConstructionCombineResponse{SignedTransaction: encoded}, nil
}

// derSignature converts R and S into the network's format. Serialize also
// replaces a high S by its low equivalent, which nodes require.
func derSignature(sig *types.Signature) ([]byte, error) {
	if sig == nil || sig.PublicKey == nil || sig.SignatureType != types.Ecdsa || len(sig.Bytes) != compactSigLen {
		return nil, errors.New("a 64-byte ECDSA signature and its public key are required")
	}
	var r, s btcec.ModNScalar
	if r.SetByteSlice(sig.Bytes[:32]) || s.SetByteSlice(sig.Bytes[32:]) || r.IsZero() || s.IsZero() {
		return nil, errors.New("signature is out of range")
	}
	return append(ecdsa.NewSignature(&r, &s).Serialize(), byte(txscript.SigHashAll)), nil
}

func encodeTx(tx *wire.MsgTx) (string, error) {
	var buf bytes.Buffer
	if err := tx.Serialize(&buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf.Bytes()), nil
}

func encodeBody(v interface{}) (string, error) {
	b, err := json.Marshal(v)
	return hex.EncodeToString(b), err
}

// decodeBody reads a transaction produced by an earlier step. raw must point to
// the field of v that holds the network transaction.
func decodeBody(s string, v interface{}, raw *string) (*wire.MsgTx, error) {
	b, err := hex.DecodeString(s)
	if err != nil {
		return nil, errors.New("transaction is not valid hex")
	}
	if err := json.Unmarshal(b, v); err != nil {
		return nil, errors.New("transaction was not created by this service")
	}
	if b, err = hex.DecodeString(*raw); err != nil || len(b) == 0 {
		return nil, errors.New("transaction was not created by this service")
	}
	tx, r := &wire.MsgTx{}, bytes.NewReader(b)
	if err := tx.Deserialize(r); err != nil || r.Len() != 0 {
		return nil, errors.New("network transaction is damaged")
	}
	return tx, nil
}

func decodeSigned(s string) (*signedTransaction, error) {
	body := &signedTransaction{}
	if _, err := decodeBody(s, body, &body.Transaction); err != nil {
		return nil, err
	}
	if !body.Signed {
		return nil, errors.New("transaction is not signed")
	}
	return body, nil
}

// ConstructionParse implements /construction/parse.
func (s *ConstructionAPIService) ConstructionParse(
	_ context.Context, request *types.ConstructionParseRequest,
) (*types.ConstructionParseResponse, *types.Error) {
	body := &signedTransaction{}
	tx, err := decodeBody(request.Transaction, body, &body.Transaction)
	if err == nil && body.Signed != request.Signed {
		err = errors.New("transaction does not match the signed flag")
	}
	var spent *spentOutputs
	if err == nil {
		spent, err = newSpentOutputs(tx, &body.unsignedTransaction, s.config.Params)
	}
	if err != nil {
		return nil, wrapError(ErrInvalidTransaction, err)
	}

	signers := []*types.AccountIdentifier{}
	if request.Signed {
		// Valid signatures prove who signed; the surrounding data does not.
		if err := spent.verify(); err != nil {
			return nil, wrapError(ErrInvalidSignature, err)
		}
		for _, a := range spent.address {
			signers = append(signers, &types.AccountIdentifier{Address: a})
		}
	}

	ops := make([]*types.Operation, 0, len(tx.TxIn)+len(tx.TxOut))
	add := func(op *types.Operation, networkIndex int, value int64) {
		n := int64(networkIndex)
		op.OperationIdentifier = &types.OperationIdentifier{Index: int64(len(ops)), NetworkIndex: &n}
		op.Amount = &types.Amount{Value: strconv.FormatInt(value, 10), Currency: s.config.Currency}
		ops = append(ops, op)
	}
	for i, in := range tx.TxIn {
		add(&types.Operation{
			Type:    nyc.InputOpType,
			Account: &types.AccountIdentifier{Address: spent.address[i]},
			CoinChange: &types.CoinChange{
				CoinAction:     types.CoinSpent,
				CoinIdentifier: &types.CoinIdentifier{Identifier: in.PreviousOutPoint.String()},
			},
		}, i, -body.Values[i])
	}
	for i, out := range tx.TxOut {
		address, ok := nyc.ScriptToAddress(out.PkScript, s.config.Params)
		if !ok {
			return nil, invalidf(ErrInvalidTransaction, "output %d does not pay an address", i)
		}
		add(&types.Operation{Type: nyc.OutputOpType, Account: &types.AccountIdentifier{Address: address}}, i, out.Value)
	}
	return &types.ConstructionParseResponse{Operations: ops, AccountIdentifierSigners: signers}, nil
}

// ConstructionHash implements /construction/hash.
func (s *ConstructionAPIService) ConstructionHash(
	_ context.Context, request *types.ConstructionHashRequest,
) (*types.TransactionIdentifierResponse, *types.Error) {
	_, hash, err := signedHash(request.SignedTransaction)
	if err != nil {
		return nil, wrapError(ErrInvalidTransaction, err)
	}
	return &types.TransactionIdentifierResponse{TransactionIdentifier: &types.TransactionIdentifier{Hash: hash}}, nil
}

func signedHash(s string) (*signedTransaction, string, error) {
	body, err := decodeSigned(s)
	if err != nil {
		return nil, "", err
	}
	tx, err := decodeBody(s, &signedTransaction{}, &body.Transaction)
	if err != nil {
		return nil, "", err
	}
	return body, tx.TxHash().String(), nil
}

// ConstructionSubmit implements /construction/submit.
func (s *ConstructionAPIService) ConstructionSubmit(
	ctx context.Context, request *types.ConstructionSubmitRequest,
) (*types.TransactionIdentifierResponse, *types.Error) {
	if s.config.Mode != configuration.Online {
		return nil, ErrUnavailableOffline
	}
	body, hash, err := signedHash(request.SignedTransaction)
	if err != nil {
		return nil, wrapError(ErrInvalidTransaction, err)
	}
	if _, err := s.node.SendRawTransaction(ctx, body.Transaction); err != nil {
		var rejected *nyc.RPCError
		if errors.As(err, &rejected) {
			return nil, wrapError(ErrTransactionRejected, rejected)
		}
		return nil, hidden(ErrNodeConnection, err)
	}
	return &types.TransactionIdentifierResponse{TransactionIdentifier: &types.TransactionIdentifier{Hash: hash}}, nil
}

// ConstructionPreprocessOperations is an optional shortcut of newer toolkits.
// Callers describe a payment with the INPUT and OUTPUT operations instead.
func (s *ConstructionAPIService) ConstructionPreprocessOperations(
	context.Context, *types.ConstructionPreprocessOperationsRequest,
) (*types.ConstructionPreprocessOperationsResponse, *types.Error) {
	return nil, ErrUnimplemented
}
