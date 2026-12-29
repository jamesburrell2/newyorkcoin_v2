package services

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"testing"

	"github.com/btcsuite/btcd/btcec/v2"
	"github.com/btcsuite/btcd/btcec/v2/ecdsa"
	"github.com/btcsuite/btcd/txscript"
	"github.com/btcsuite/btcd/wire"
	"github.com/coinbase/rosetta-sdk-go/types"
	"github.com/stretchr/testify/require"

	"github.com/NewYorkCoinNYC/mesh-newyorkcoin/configuration"
	"github.com/NewYorkCoinNYC/mesh-newyorkcoin/indexer"
	nyc "github.com/NewYorkCoinNYC/mesh-newyorkcoin/newyorkcoin"
)

type fakeIndex struct {
	Index  // panics if a test reaches anything not faked below
	height int64
	coins  map[string]*indexer.CoinInfo
}

func (f *fakeIndex) Status() indexer.Status { return indexer.Status{Height: f.height} }
func (f *fakeIndex) Coin(id string) (*indexer.CoinInfo, error) {
	if c, ok := f.coins[id]; ok {
		return c, nil
	}
	return nil, indexer.ErrCoinNotFound
}

type fakeNode struct {
	Node
	sent string
	err  error

	segwitActive bool
	segwitErr    error
	segwitAsked  int
}

func (f *fakeNode) SegwitActive(context.Context) (bool, error) {
	f.segwitAsked++
	return f.segwitActive, f.segwitErr
}

func (f *fakeNode) SendRawTransaction(_ context.Context, raw string) (string, error) {
	f.sent = raw
	return "", f.err
}

func key(b byte) *btcec.PrivateKey {
	k, _ := btcec.PrivKeyFromBytes(bytes.Repeat([]byte{b}, 32))
	return k
}
func keyAddr(k *btcec.PrivateKey) string {
	a, _ := nyc.PubKeyToAddress(k.PubKey().SerializeCompressed(), nyc.MainnetParams)
	return a
}
func coinID(n int) string { return fmt.Sprintf("%064x:%d", n+1, n) }

type fixture struct {
	online, offline *ConstructionAPIService
	index           *fakeIndex
	node            *fakeNode
	keys            []*btcec.PrivateKey
}

// newFixture holds three coins: an ordinary one, a mining reward paid to a raw
// public key, and a SegWit one. Each is worth 100 NYC.
func newFixture(height int64) *fixture {
	f := &fixture{keys: []*btcec.PrivateKey{key(1), key(2), key(3)}, node: &fakeNode{}}
	p2pkh, _ := nyc.AddressToScript(keyAddr(f.keys[0]), nyc.MainnetParams)
	p2pk := append(append([]byte{33}, f.keys[1].PubKey().SerializeCompressed()...), txscript.OP_CHECKSIG)
	kh, _ := nyc.AddressToScript(keyAddr(f.keys[2]), nyc.MainnetParams)
	p2wpkh := append([]byte{0, 20}, kh[3:23]...)
	f.index = &fakeIndex{height: height, coins: map[string]*indexer.CoinInfo{}}
	for i, s := range [][]byte{p2pkh, p2pk, p2wpkh} {
		a, _ := nyc.ScriptToAddress(s, nyc.MainnetParams)
		f.index.coins[coinID(i)] = &indexer.CoinInfo{PrevOut: nyc.PrevOut{Address: a, Value: 1e10}, Script: s}
	}
	cfg := func(m configuration.Mode) *configuration.Configuration {
		return &configuration.Configuration{Mode: m, Currency: nyc.MainnetCurrency, Params: nyc.MainnetParams}
	}
	f.online = &ConstructionAPIService{config: cfg(configuration.Online), node: f.node, index: f.index}
	f.offline = &ConstructionAPIService{config: cfg(configuration.Offline)}
	return f
}

func (f *fixture) input(i int, value string) *types.Operation {
	return &types.Operation{
		OperationIdentifier: &types.OperationIdentifier{Index: int64(i)}, Type: nyc.InputOpType,
		Account:    &types.AccountIdentifier{Address: f.index.coins[coinID(i)].Address},
		Amount:     &types.Amount{Value: value, Currency: nyc.MainnetCurrency},
		CoinChange: &types.CoinChange{CoinAction: types.CoinSpent, CoinIdentifier: &types.CoinIdentifier{Identifier: coinID(i)}},
	}
}
func output(i int, a, value string) *types.Operation {
	return &types.Operation{
		OperationIdentifier: &types.OperationIdentifier{Index: int64(i)}, Type: nyc.OutputOpType,
		Account: &types.AccountIdentifier{Address: a}, Amount: &types.Amount{Value: value, Currency: nyc.MainnetCurrency},
	}
}

func (f *fixture) metadata(ops []*types.Operation) (map[string]interface{}, *types.Error) {
	ctx := context.Background()
	pre, e := f.offline.ConstructionPreprocess(ctx, &types.ConstructionPreprocessRequest{Operations: ops})
	if e != nil {
		return nil, e
	}
	m, e := f.online.ConstructionMetadata(ctx, &types.ConstructionMetadataRequest{Options: pre.Options})
	if e != nil {
		return nil, e
	}
	return m.Metadata, nil
}

func (f *fixture) sign(t *testing.T, p *types.ConstructionPayloadsResponse, highS bool) []*types.Signature {
	sigs := make([]*types.Signature, len(p.Payloads))
	for i, pl := range p.Payloads {
		k := f.keys[0]
		for _, c := range f.keys {
			for _, coin := range f.index.coins {
				if coin.Address == pl.AccountIdentifier.Address && bytes.Contains(coin.Script, c.PubKey().SerializeCompressed()) {
					k = c
				}
			}
			h, _ := nyc.AddressToScript(keyAddr(c), nyc.MainnetParams)
			s, _ := nyc.AddressToScript(pl.AccountIdentifier.Address, nyc.MainnetParams)
			if bytes.Contains(s, h[3:23]) {
				k = c
			}
		}
		compact := ecdsa.SignCompact(k, pl.Bytes, true)
		rs := append([]byte{}, compact[1:]...)
		if highS {
			var s btcec.ModNScalar
			s.SetByteSlice(rs[32:])
			s.Negate()
			b := s.Bytes()
			copy(rs[32:], b[:])
		}
		require.Equal(t, types.Ecdsa, pl.SignatureType)
		sigs[i] = &types.Signature{
			SigningPayload: pl, SignatureType: types.Ecdsa, Bytes: rs,
			PublicKey: &types.PublicKey{Bytes: k.PubKey().SerializeCompressed(), CurveType: types.Secp256k1},
		}
	}
	return sigs
}

func (f *fixture) payloads(t *testing.T, ops []*types.Operation) *types.ConstructionPayloadsResponse {
	m, e := f.metadata(ops)
	require.Nil(t, e)
	p, e := f.offline.ConstructionPayloads(context.Background(), &types.ConstructionPayloadsRequest{Operations: ops, Metadata: m})
	require.Nil(t, e)
	return p
}

func rawTx(t *testing.T, signed string) *wire.MsgTx {
	s, err := decodeSigned(signed)
	require.NoError(t, err)
	b, _ := hex.DecodeString(s.Transaction)
	tx := &wire.MsgTx{}
	require.NoError(t, tx.Deserialize(bytes.NewReader(b)))
	return tx
}

func TestDeriveGivesNYCAddress(t *testing.T) {
	pk, _ := hex.DecodeString("036ec68bba5e632871943fbadb2e346841aca27495a77fcdc14f9e45d1879b1134")
	r, e := newFixture(1).offline.ConstructionDerive(context.Background(), &types.ConstructionDeriveRequest{
		PublicKey: &types.PublicKey{Bytes: pk, CurveType: types.Secp256k1}})
	require.Nil(t, e)
	require.Equal(t, "RDB7BRDV69AewH3uqjdCkB5yTKWnqA9b87", r.AccountIdentifier.Address)
	_, e = newFixture(1).offline.ConstructionDerive(context.Background(), &types.ConstructionDeriveRequest{
		PublicKey: &types.PublicKey{Bytes: pk, CurveType: types.Edwards25519}})
	require.NotNil(t, e)
}

func TestPaymentFromEveryKindOfCoin(t *testing.T) {
	for _, highS := range []bool{false, true} {
		f, ctx := newFixture(14000000), context.Background()
		ops := []*types.Operation{f.input(0, "-10000000000"), f.input(1, "-10000000000"), f.input(2, "-10000000000"),
			output(3, keyAddr(key(9)), "25000000000"), output(4, keyAddr(f.keys[0]), "5000000000")}
		p := f.payloads(t, ops)
		require.Len(t, p.Payloads, 3)

		parsed, e := f.offline.ConstructionParse(ctx, &types.ConstructionParseRequest{Transaction: p.UnsignedTransaction})
		require.Nil(t, e)
		require.Empty(t, parsed.AccountIdentifierSigners)
		requireSameOps(t, ops, parsed.Operations)

		c, e := f.offline.ConstructionCombine(ctx, &types.ConstructionCombineRequest{UnsignedTransaction: p.UnsignedTransaction, Signatures: f.sign(t, p, highS)})
		require.Nil(t, e, "%v", e)

		tx := rawTx(t, c.SignedTransaction)
		verifyAll(t, f, tx)

		parsed, e = f.offline.ConstructionParse(ctx, &types.ConstructionParseRequest{Signed: true, Transaction: c.SignedTransaction})
		require.Nil(t, e)
		requireSameOps(t, ops, parsed.Operations)
		require.Len(t, parsed.AccountIdentifierSigners, 3)
		for i, s := range parsed.AccountIdentifierSigners {
			require.Equal(t, ops[i].Account.Address, s.Address)
		}

		h, e := f.offline.ConstructionHash(ctx, &types.ConstructionHashRequest{SignedTransaction: c.SignedTransaction})
		require.Nil(t, e)
		require.Equal(t, tx.TxHash().String(), h.TransactionIdentifier.Hash)
	}
}

func requireSameOps(t *testing.T, want, got []*types.Operation) {
	require.Len(t, got, len(want))
	for i := range want {
		require.Equal(t, want[i].Type, got[i].Type)
		require.Equal(t, want[i].Account.Address, got[i].Account.Address)
		require.Equal(t, want[i].Amount, got[i].Amount)
		require.Equal(t, want[i].CoinChange, got[i].CoinChange)
		require.Nil(t, got[i].Status)
	}
}

// verifyAll runs the script interpreter independently of the service.
func verifyAll(t *testing.T, f *fixture, tx *wire.MsgTx) {
	prev := map[wire.OutPoint]*wire.TxOut{}
	for i := range tx.TxIn {
		c := f.index.coins[tx.TxIn[i].PreviousOutPoint.String()]
		prev[tx.TxIn[i].PreviousOutPoint] = wire.NewTxOut(c.Value, c.Script)
	}
	fetch := txscript.NewMultiPrevOutFetcher(prev)
	for i := range tx.TxIn {
		o := prev[tx.TxIn[i].PreviousOutPoint]
		e, err := txscript.NewEngine(o.PkScript, tx, i, txscript.StandardVerifyFlags, nil, txscript.NewTxSigHashes(tx, fetch), o.Value, fetch)
		require.NoError(t, err)
		require.NoError(t, e.Execute())
	}
}

func TestSegwitPaymentRefusedBeforeActivation(t *testing.T) {
	to := "nyc1q92u7kfzrey8peuuzyt8rmn5w3q5xva9ua6u326"
	f := newFixture(13600000) // past the height that v2.0 to v2.1.1 used
	ops := []*types.Operation{f.input(0, "-10000000000"), output(1, to, "10000000000")}
	_, e := f.metadata(ops)
	require.NotNil(t, e)
	require.Equal(t, ErrSegwitNotActive.Code, e.Code)

	f.node.segwitActive, f.node.segwitErr = true, errors.New("dial tcp 10.0.0.1: refused")
	_, e = f.metadata(ops)
	require.Equal(t, ErrNodeConnection, e, "an unknown state must not allow the payment")

	f = newFixture(1) // the node decides, not the height
	f.node.segwitActive = true
	m, e := f.metadata(ops)
	require.Nil(t, e)
	delete(m, "segwit_active")
	_, e = f.offline.ConstructionPayloads(context.Background(), &types.ConstructionPayloadsRequest{Operations: ops, Metadata: m})
	require.NotNil(t, e)
	require.Equal(t, ErrSegwitNotActive.Code, e.Code)
}

func TestOrdinaryPaymentDoesNotDependOnSegwitState(t *testing.T) {
	f := newFixture(1)
	f.node.segwitErr = errors.New("no answer")
	_, e := f.metadata([]*types.Operation{f.input(0, "-10000000000"), output(1, keyAddr(key(9)), "1")})
	require.Nil(t, e)
	require.Zero(t, f.node.segwitAsked)
}

func TestMetadataRefusesCoinsThatCannotBeSpentAsStated(t *testing.T) {
	ops := func(f *fixture, v string) []*types.Operation {
		return []*types.Operation{f.input(0, v), output(1, keyAddr(key(9)), "1")}
	}
	f := newFixture(1)
	_, e := f.metadata(ops(f, "-9999999999"))
	require.NotNil(t, e, "wrong amount")
	in := ops(f, "-10000000000")
	in[0].Account.Address = keyAddr(key(9))
	_, e = f.metadata(in)
	require.NotNil(t, e, "wrong owner")
	f.index.coins[coinID(0)].Spent = true
	_, e = f.metadata(ops(f, "-10000000000"))
	require.NotNil(t, e, "already spent")
	in = ops(f, "-10000000000")
	delete(f.index.coins, coinID(0))
	_, e = f.metadata(in)
	require.NotNil(t, e, "unknown")
}

func TestUnclearOperationsAreRefused(t *testing.T) {
	f := newFixture(1)
	to := keyAddr(key(9))
	other := output(1, to, "5")
	other.Amount.Currency = &types.Currency{Symbol: "BTC", Decimals: 8}
	noCoin := f.input(0, "-10000000000")
	noCoin.CoinChange = nil
	for name, ops := range map[string][]*types.Operation{
		"none": {}, "no input": {output(0, to, "5")}, "no output": {f.input(0, "-10000000000")},
		"outputs exceed inputs": {f.input(0, "-10000000000"), output(1, to, "10000000001")},
		"same coin twice":       {f.input(0, "-10000000000"), f.input(0, "-10000000000"), output(2, to, "5")},
		"other currency":        {f.input(0, "-10000000000"), other},
		"positive input":        {f.input(0, "10000000000"), output(1, to, "5")},
		"negative output":       {f.input(0, "-10000000000"), output(1, to, "-5")},
		"zero output":           {f.input(0, "-10000000000"), output(1, to, "0")},
		"no coin":               {noCoin, output(1, to, "5")},
		"foreign address":       {f.input(0, "-10000000000"), output(1, "1BvBMSEYstWetqTFn5Au4m4GFg7xJaNVN2", "5")},
		"unknown type":          {f.input(0, "-10000000000"), output(1, to, "5"), {Type: "FEE", OperationIdentifier: &types.OperationIdentifier{Index: 2}}},
	} {
		_, e := f.offline.ConstructionPreprocess(context.Background(), &types.ConstructionPreprocessRequest{Operations: ops})
		require.NotNil(t, e, name)
	}
}

func TestCombineRefusesWrongSignatures(t *testing.T) {
	f, ctx := newFixture(1), context.Background()
	p := f.payloads(t, []*types.Operation{f.input(0, "-10000000000"), output(1, keyAddr(key(9)), "10000000000")})
	try := func(name string, change func(*types.Signature)) {
		s := f.sign(t, p, false)
		change(s[0])
		_, e := f.offline.ConstructionCombine(ctx, &types.ConstructionCombineRequest{UnsignedTransaction: p.UnsignedTransaction, Signatures: s})
		require.NotNil(t, e, name)
		require.Equal(t, ErrInvalidSignature.Code, e.Code, name)
	}
	try("corrupt", func(s *types.Signature) { s.Bytes[5] ^= 1 })
	try("short", func(s *types.Signature) { s.Bytes = s.Bytes[:10] })
	try("other key", func(s *types.Signature) { s.PublicKey.Bytes = key(9).PubKey().SerializeCompressed() })
	_, e := f.offline.ConstructionCombine(ctx, &types.ConstructionCombineRequest{UnsignedTransaction: p.UnsignedTransaction})
	require.NotNil(t, e)
}

func TestMalformedTransactionsAreRefused(t *testing.T) {
	f, ctx := newFixture(1), context.Background()
	p := f.payloads(t, []*types.Operation{f.input(0, "-10000000000"), output(1, keyAddr(key(9)), "10000000000")})
	for _, bad := range []string{"", "zz", "00", hex.EncodeToString([]byte(`{}`)), hex.EncodeToString([]byte(`{"transaction":"0100"}`)), p.UnsignedTransaction[:40]} {
		_, e := f.offline.ConstructionParse(ctx, &types.ConstructionParseRequest{Transaction: bad})
		require.NotNil(t, e, bad)
		_, e = f.offline.ConstructionParse(ctx, &types.ConstructionParseRequest{Transaction: bad, Signed: true})
		require.NotNil(t, e, bad)
		_, e = f.offline.ConstructionCombine(ctx, &types.ConstructionCombineRequest{UnsignedTransaction: bad})
		require.NotNil(t, e, bad)
		_, e = f.offline.ConstructionHash(ctx, &types.ConstructionHashRequest{SignedTransaction: bad})
		require.NotNil(t, e, bad)
		_, e = f.online.ConstructionSubmit(ctx, &types.ConstructionSubmitRequest{SignedTransaction: bad})
		require.NotNil(t, e, bad)
	}
	_, e := f.offline.ConstructionParse(ctx, &types.ConstructionParseRequest{Transaction: p.UnsignedTransaction, Signed: true})
	require.NotNil(t, e, "an unsigned transaction is not a signed one")
	require.Empty(t, f.node.sent)
}

func TestSubmitSendsTheNetworkTransaction(t *testing.T) {
	f, ctx := newFixture(1), context.Background()
	p := f.payloads(t, []*types.Operation{f.input(0, "-10000000000"), output(1, keyAddr(key(9)), "10000000000")})
	c, e := f.offline.ConstructionCombine(ctx, &types.ConstructionCombineRequest{UnsignedTransaction: p.UnsignedTransaction, Signatures: f.sign(t, p, false)})
	require.Nil(t, e)
	r, e := f.online.ConstructionSubmit(ctx, &types.ConstructionSubmitRequest{SignedTransaction: c.SignedTransaction})
	require.Nil(t, e)
	require.Equal(t, rawTx(t, c.SignedTransaction).TxHash().String(), r.TransactionIdentifier.Hash)
	s, _ := decodeSigned(c.SignedTransaction)
	require.Equal(t, s.Transaction, f.node.sent)

	f.node.err = &nyc.RPCError{Method: "sendrawtransaction", Code: -26, Message: "txn-mempool-conflict"}
	_, e = f.online.ConstructionSubmit(ctx, &types.ConstructionSubmitRequest{SignedTransaction: c.SignedTransaction})
	require.Equal(t, ErrTransactionRejected.Code, e.Code)
	f.node.err = fmt.Errorf("Post \"http://10.0.0.5:17021\": refused")
	_, e = f.online.ConstructionSubmit(ctx, &types.ConstructionSubmitRequest{SignedTransaction: c.SignedTransaction})
	require.Equal(t, ErrNodeConnection.Code, e.Code)
	require.NotContains(t, types.PrintStruct(e), "10.0.0.5")
	_, e = f.offline.ConstructionSubmit(ctx, &types.ConstructionSubmitRequest{SignedTransaction: c.SignedTransaction})
	require.Equal(t, ErrUnavailableOffline.Code, e.Code)
}
