package indexer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/coinbase/rosetta-sdk-go/types"
	"github.com/stretchr/testify/require"

	nyc "github.com/NewYorkCoinNYC/mesh-newyorkcoin/newyorkcoin"
)

func id(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }

// script returns a P2PKH script and its address for a named owner.
func owner(name string) (string, string) {
	h := sha256.Sum256([]byte(name))
	s := append(append([]byte{0x76, 0xa9, 0x14}, h[:20]...), 0x88, 0xac)
	a, _ := nyc.ScriptToAddress(s, nyc.MainnetParams)
	return hex.EncodeToString(s), a
}
func addr(name string) string { _, a := owner(name); return a }

func out(n int64, name, value string) *nyc.Output {
	s, _ := owner(name)
	return &nyc.Output{Index: n, Value: json.Number(value), ScriptPubKey: &nyc.ScriptPubKey{Hex: s, Type: "pubkeyhash"}}
}
func coinbase(tag, name, value string) *nyc.Transaction {
	return &nyc.Transaction{Hash: id(tag), Inputs: []*nyc.Input{{Coinbase: "00"}}, Outputs: []*nyc.Output{out(0, name, value)}}
}
func spend(tag, from string, vout int64, outs ...*nyc.Output) *nyc.Transaction {
	return &nyc.Transaction{Hash: id(tag), Inputs: []*nyc.Input{{TxHash: id(from), Vout: vout}}, Outputs: outs}
}

type fakeNode struct {
	mu     sync.Mutex
	blocks []*nyc.Block
}

func (f *fakeNode) add(branch string, txs ...*nyc.Transaction) {
	f.mu.Lock()
	defer f.mu.Unlock()
	h := int64(len(f.blocks))
	b := &nyc.Block{Height: h, Hash: id(fmt.Sprint(branch, h)), Time: 1394102925 + h, Txs: txs}
	if h > 0 {
		b.PreviousBlockHash = f.blocks[h-1].Hash
	}
	f.blocks = append(f.blocks, b)
}
func (f *fakeNode) cut(n int) { f.mu.Lock(); f.blocks = f.blocks[:n]; f.mu.Unlock() }
func (f *fakeNode) GetBlockchainInfo(context.Context) (*nyc.BlockchainInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := len(f.blocks) - 1
	return &nyc.BlockchainInfo{Blocks: int64(n), BestBlockHash: f.blocks[n].Hash}, nil
}
func (f *fakeNode) GetBlockHash(_ context.Context, h int64) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if h >= int64(len(f.blocks)) {
		return "", nyc.ErrBlockNotFound
	}
	return f.blocks[h].Hash, nil
}
func (f *fakeNode) GetBlock(_ context.Context, p *types.PartialBlockIdentifier) (*nyc.Block, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, b := range f.blocks {
		if (p.Hash == nil || *p.Hash == b.Hash) && (p.Index == nil || *p.Index == b.Height) {
			return b, nil
		}
	}
	return nil, nyc.ErrBlockNotFound
}

func open(t *testing.T, dir string, n Node) *Index {
	x, err := Open(Options{Path: dir, Params: nyc.MainnetParams, Genesis: id("a0")}, n)
	require.NoError(t, err)
	return x
}
func catchUp(t *testing.T, x *Index) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	for {
		more, err := x.step(ctx)
		require.NoError(t, err)
		if !more {
			return
		}
	}
}
func bal(t *testing.T, x *Index, name string, h int64) string {
	b, at, err := x.Balance(context.Background(), addr(name), &types.PartialBlockIdentifier{Index: &h})
	require.NoError(t, err)
	require.Equal(t, h, at.Index)
	return b
}

func sample() *fakeNode {
	f := &fakeNode{}
	f.add("a", coinbase("g", "satoshi", "88"))
	f.add("a", coinbase("c1", "alice", "50"))
	f.add("a", coinbase("c2", "miner", "50"), spend("t1", "c1", 0, out(0, "bob", "20.5"), out(1, "alice", "29.5")))
	f.add("a", coinbase("c3", "miner", "50"),
		spend("t2", "t1", 0, out(0, "carol", "20.5")), spend("t3", "t2", 0, out(0, "dave", "20.5")))
	return f
}

func TestBalancesNowAndInThePast(t *testing.T) {
	x := open(t, t.TempDir(), sample())
	defer x.Close()
	catchUp(t, x)
	require.Equal(t, "0", bal(t, x, "alice", 0))
	require.Equal(t, "5000000000", bal(t, x, "alice", 1))
	require.Equal(t, "2950000000", bal(t, x, "alice", 2))
	require.Equal(t, "2950000000", bal(t, x, "alice", 3))
	require.Equal(t, "2050000000", bal(t, x, "bob", 2))
	require.Equal(t, "0", bal(t, x, "bob", 3))
	require.Equal(t, "0", bal(t, x, "carol", 3), "coin received and spent in one block")
	require.Equal(t, "10000000000", bal(t, x, "miner", 3))
	require.Equal(t, "0", bal(t, x, "satoshi", 3), "genesis reward cannot be spent")
	require.Equal(t, "0", bal(t, x, "nobody", 3))
}

func TestCoinsListOnlyUnspent(t *testing.T) {
	x := open(t, t.TempDir(), sample())
	defer x.Close()
	catchUp(t, x)
	coins, at, err := x.Coins(addr("miner"))
	require.NoError(t, err)
	require.EqualValues(t, 3, at.Index)
	require.Len(t, coins, 2)
	coins, _, err = x.Coins(addr("bob"))
	require.NoError(t, err)
	require.Empty(t, coins)
	coins, _, err = x.Coins(addr("dave"))
	require.NoError(t, err)
	require.Equal(t, []Unspent{{ID: id("t3") + ":0", Value: 2050000000}}, coins)
}

func TestHydrateFindsCoinsAlreadySpent(t *testing.T) {
	f := sample()
	x := open(t, t.TempDir(), f)
	defer x.Close()
	catchUp(t, x)
	prev, skipped, err := x.Hydrate(f.blocks[3])
	require.NoError(t, err)
	require.Empty(t, skipped)
	require.Equal(t, map[string]*nyc.PrevOut{id("t1") + ":0": {Address: addr("bob"), Value: 2050000000}}, prev)
}

func TestHydrateRefusesBlocksNotOnTheIndexedChain(t *testing.T) {
	f := sample()
	x := open(t, t.TempDir(), f)
	defer x.Close()
	catchUp(t, x)
	f.add("a", coinbase("c4", "miner", "50"))
	_, _, err := x.Hydrate(f.blocks[4])
	require.ErrorIs(t, err, ErrNotIndexed)
	orphan := *f.blocks[2]
	orphan.Hash = id("other")
	_, _, err = x.Hydrate(&orphan)
	require.ErrorIs(t, err, ErrNotIndexed)
}

func TestReorganisationIsUndone(t *testing.T) {
	f := sample()
	x := open(t, t.TempDir(), f)
	defer x.Close()
	catchUp(t, x)
	f.cut(2)
	f.add("b", coinbase("d2", "eve", "50"))
	f.add("b", coinbase("d3", "eve", "50"), spend("u1", "c1", 0, out(0, "eve", "50")))
	f.add("b", coinbase("d4", "eve", "50"))
	catchUp(t, x)
	require.Equal(t, "0", bal(t, x, "bob", 2))
	require.Equal(t, "5000000000", bal(t, x, "alice", 2))
	require.Equal(t, "0", bal(t, x, "alice", 3))
	require.Equal(t, "0", bal(t, x, "miner", 4))
	require.Equal(t, "20000000000", bal(t, x, "eve", 4))

	fresh := open(t, t.TempDir(), f)
	defer fresh.Close()
	catchUp(t, fresh)
	require.Equal(t, fresh.Status(), x.Status(), "same totals as an index that never saw the other branch")
}

func TestShorterReplacementChain(t *testing.T) {
	f := sample()
	x := open(t, t.TempDir(), f)
	defer x.Close()
	catchUp(t, x)
	f.cut(2)
	f.add("b", coinbase("d2", "eve", "50"))
	catchUp(t, x)
	require.EqualValues(t, 2, x.Status().Height)
	require.Equal(t, "5000000000", bal(t, x, "eve", 2))
}

func TestDuplicateMiningTransactionCountsOnce(t *testing.T) {
	f := &fakeNode{}
	f.add("a", coinbase("g", "satoshi", "88"))
	f.add("a", coinbase("dup", "alice", "50"))
	f.add("a", coinbase("dup", "alice", "50"))
	x := open(t, t.TempDir(), f)
	defer x.Close()
	catchUp(t, x)
	require.Equal(t, "5000000000", bal(t, x, "alice", 2))
	_, skipped, err := x.Hydrate(f.blocks[2])
	require.NoError(t, err)
	require.True(t, skipped[id("dup")])
	_, skipped, err = x.Hydrate(f.blocks[1])
	require.NoError(t, err)
	require.Empty(t, skipped)
}

func TestInconsistentChainDataStopsTheIndex(t *testing.T) {
	for name, tx := range map[string]*nyc.Transaction{
		"double spend": spend("z", "c1", 0, out(0, "eve", "50")),
		"unknown coin": spend("z", "nope", 0, out(0, "eve", "50")),
	} {
		f := sample()
		f.add("a", coinbase("c4", "miner", "50"), tx)
		x := open(t, t.TempDir(), f)
		var err error
		for more := true; more && err == nil; {
			more, err = x.step(context.Background())
		}
		require.ErrorIs(t, err, ErrInconsistent, name)
		require.EqualValues(t, 3, x.Status().Height, name)
		require.NoError(t, x.Close())
	}
}

func TestRestartResumes(t *testing.T) {
	f, dir := sample(), t.TempDir()
	x := open(t, dir, f)
	catchUp(t, x)
	want := x.Status()
	require.NoError(t, x.Close())
	f.add("a", coinbase("c4", "miner", "50"))
	x = open(t, dir, f)
	defer x.Close()
	require.Equal(t, want, x.Status())
	catchUp(t, x)
	require.Equal(t, "15000000000", bal(t, x, "miner", 4))
}

func TestIndexOfAnotherNetworkIsRefused(t *testing.T) {
	dir := t.TempDir()
	x := open(t, dir, sample())
	catchUp(t, x)
	require.NoError(t, x.Close())
	_, err := Open(Options{Path: dir, Params: nyc.RegtestParams, Genesis: id("elsewhere")}, sample())
	require.Error(t, err)
}

func TestTotalsAndBulkModeMatchTipMode(t *testing.T) {
	f := &fakeNode{}
	f.add("a", coinbase("g", "satoshi", "88"))
	for i := 1; i <= 400; i++ {
		txs := []*nyc.Transaction{coinbase(fmt.Sprint("m", i), fmt.Sprint("o", i%7), "50")}
		if i > 1 {
			txs = append(txs, spend(fmt.Sprint("s", i), fmt.Sprint("m", i-1), 0, out(0, fmt.Sprint("o", i%5), "49.99999999")))
		}
		f.add("a", txs...)
	}
	bulk, err := Open(Options{Path: t.TempDir(), Params: nyc.MainnetParams, Genesis: id("a0"), UndoDepth: 20, BatchBlocks: 37}, f)
	require.NoError(t, err)
	defer bulk.Close()
	tip := open(t, t.TempDir(), f)
	defer tip.Close()
	catchUp(t, bulk)
	catchUp(t, tip)
	require.Equal(t, tip.Status(), bulk.Status())
	require.EqualValues(t, 400, tip.Status().Coins)
	require.EqualValues(t, uint64(5000000000)+399*4999999999, tip.Status().Total)
	for i := 0; i < 7; i++ {
		for _, h := range []int64{1, 50, 199, 400} {
			require.Equal(t, bal(t, tip, fmt.Sprint("o", i), h), bal(t, bulk, fmt.Sprint("o", i), h))
		}
	}
}

func TestReorganisationDeeperThanUndoStops(t *testing.T) {
	f := &fakeNode{}
	f.add("a", coinbase("g", "satoshi", "88"))
	for i := 1; i <= 60; i++ {
		f.add("a", coinbase(fmt.Sprint("m", i), "a", "50"))
	}
	x, err := Open(Options{Path: t.TempDir(), Params: nyc.MainnetParams, Genesis: id("a0"), UndoDepth: 5}, f)
	require.NoError(t, err)
	defer x.Close()
	catchUp(t, x)
	f.cut(10)
	f.add("b", coinbase("n", "b", "50"))
	for err = nil; err == nil; {
		_, err = x.step(context.Background())
	}
	require.ErrorIs(t, err, ErrReorgTooDeep)
}

func TestCoinLookup(t *testing.T) {
	x := open(t, t.TempDir(), sample())
	defer x.Close()
	catchUp(t, x)
	s, _ := owner("dave")
	c, err := x.Coin(id("t3") + ":0")
	require.NoError(t, err)
	require.Equal(t, s, hex.EncodeToString(c.Script))
	require.False(t, c.Spent)
	c, err = x.Coin(id("t1") + ":0")
	require.NoError(t, err)
	require.True(t, c.Spent)
	for _, bad := range []string{"", "x", id("t3"), id("t3") + ":9", id("t3") + ":-1", "zz:0"} {
		_, err = x.Coin(bad)
		require.ErrorIs(t, err, ErrCoinNotFound, bad)
	}
}
