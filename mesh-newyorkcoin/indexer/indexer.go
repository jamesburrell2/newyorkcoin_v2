// Copyright (c) 2024-2026 The NewYorkCoin Core developers
// Licensed under the Apache License, Version 2.0.

package indexer

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"strconv"
	"sync"
	"time"

	"github.com/cockroachdb/pebble"
	"github.com/cockroachdb/pebble/bloom"
	"github.com/coinbase/rosetta-sdk-go/types"
	"go.uber.org/zap"
	"golang.org/x/sync/errgroup"

	nyc "github.com/NewYorkCoinNYC/mesh-newyorkcoin/newyorkcoin"
)

const (
	defaultUndoDepth   = 2000 // about 16 hours of blocks
	defaultBatchBlocks = 2000
	defaultWorkers     = 3
	defaultCacheBytes  = 128 << 20
	memTableBytes      = 32 << 20
	bloomBitsPerKey    = 10

	pollInterval  = time.Second
	retryInterval = 5 * time.Second
	logInterval   = 30 * time.Second
	formatVersion = 1
)

var (
	// ErrInconsistent means the chain data contradicts the index. Serving
	// balances after that would be wrong, so indexing stops.
	ErrInconsistent = errors.New("index is inconsistent with the chain")
	// ErrReorgTooDeep means the node replaced more blocks than can be undone.
	ErrReorgTooDeep = errors.New("chain reorganisation is deeper than the undo history")
	// ErrNotIndexed means a block is not part of the indexed chain (yet).
	ErrNotIndexed = errors.New("block is not indexed")
	// ErrCoinNotFound means no such spendable coin was ever created.
	ErrCoinNotFound = errors.New("coin not found")
)

// Node is the part of the NYC node the index needs.
type Node interface {
	GetBlockchainInfo(context.Context) (*nyc.BlockchainInfo, error)
	GetBlockHash(context.Context, int64) (string, error)
	GetBlock(context.Context, *types.PartialBlockIdentifier) (*nyc.Block, error)
}

// Options configures an Index. Zero values select the defaults.
type Options struct {
	Path        string
	Params      *nyc.Params
	Genesis     string // hash of block 0, to refuse an index of another network
	UndoDepth   int64
	BatchBlocks int64
	Workers     int
	CacheBytes  int64
	Logger      *zap.SugaredLogger
}

// Status describes how far the index is and what it holds.
type Status struct {
	Height int64 // -1 before the first block
	Hash   string
	Time   int64 // block time in seconds
	Coins  int64 // number of unspent coins
	// Total is the value of all unspent coins, modulo 2^64. nycd's
	// gettxoutsetinfo wraps in the same way, so the two can be compared.
	Total uint64
}

// Index stores coins and balances.
type Index struct {
	opts Options
	db   *pebble.DB
	node Node
	log  *zap.SugaredLogger

	mu     sync.RWMutex
	status Status
	target int64
}

// Open opens or creates an index.
func Open(opts Options, node Node) (*Index, error) {
	if opts.UndoDepth <= 0 {
		opts.UndoDepth = defaultUndoDepth
	}
	if opts.BatchBlocks <= 0 {
		opts.BatchBlocks = defaultBatchBlocks
	}
	if opts.Workers <= 0 {
		opts.Workers = defaultWorkers
	}
	if opts.CacheBytes <= 0 {
		opts.CacheBytes = defaultCacheBytes
	}
	if opts.Logger == nil {
		opts.Logger = zap.NewNop().Sugar()
	}
	cache := pebble.NewCache(opts.CacheBytes)
	defer cache.Unref()
	level := pebble.LevelOptions{FilterPolicy: bloom.FilterPolicy(bloomBitsPerKey), Compression: pebble.SnappyCompression}
	db, err := pebble.Open(opts.Path, &pebble.Options{
		Cache:        cache,
		MemTableSize: memTableBytes,
		Levels:       []pebble.LevelOptions{level},
		Logger:       quietLogger{opts.Logger},
	})
	if err != nil {
		return nil, fmt.Errorf("open index: %w", err)
	}
	x := &Index{opts: opts, db: db, node: node, log: opts.Logger}
	if x.status, err = loadStatus(dbReader{db}); err == nil {
		err = x.checkGenesis()
	}
	if err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return x, nil
}

type quietLogger struct{ l *zap.SugaredLogger }

func (q quietLogger) Infof(f string, a ...interface{})  { q.l.Debugf(f, a...) }
func (q quietLogger) Fatalf(f string, a ...interface{}) { q.l.Fatalf(f, a...) }

func (x *Index) checkGenesis() error {
	if x.status.Height < 0 {
		return nil
	}
	hash, err := dbReader{x.db}.Get(heightKey(prefixBlock, 0))
	if err != nil {
		return err
	}
	if hex.EncodeToString(hash) != x.opts.Genesis {
		return fmt.Errorf("index at %s belongs to another network", x.opts.Path)
	}
	return nil
}

// Close releases the index files.
func (x *Index) Close() error { return x.db.Close() }

// Status returns the last indexed block and totals.
func (x *Index) Status() Status {
	x.mu.RLock()
	defer x.mu.RUnlock()
	return x.status
}

// Target returns the height of the node's chain when it was last checked.
func (x *Index) Target() int64 {
	x.mu.RLock()
	defer x.mu.RUnlock()
	return x.target
}

func (x *Index) publish(s Status) {
	x.mu.Lock()
	x.status = s
	x.mu.Unlock()
}

func encodeStatus(s Status) ([]byte, error) {
	hash, err := decodeHash(s.Hash)
	if err != nil {
		return nil, err
	}
	b := append([]byte{formatVersion}, be32(s.Height)...)
	b = append(b, hash...)
	b = binary.BigEndian.AppendUint64(b, uint64(s.Time))
	b = binary.BigEndian.AppendUint64(b, uint64(s.Coins))
	return binary.BigEndian.AppendUint64(b, s.Total), nil
}

func loadStatus(r reader) (Status, error) {
	b, err := r.Get(statusKey)
	if err != nil {
		return Status{}, err
	}
	if b == nil {
		return Status{Height: -1}, nil
	}
	if len(b) != 1+4+hashLen+3*8 || b[0] != formatVersion {
		return Status{}, errors.New("index was written by an incompatible version")
	}
	n := b[5+hashLen:]
	return Status{
		Height: int64(binary.BigEndian.Uint32(b[1:])),
		Hash:   hex.EncodeToString(b[5 : 5+hashLen]),
		Time:   int64(binary.BigEndian.Uint64(n)),
		Coins:  int64(binary.BigEndian.Uint64(n[8:])),
		Total:  binary.BigEndian.Uint64(n[16:]),
	}, nil
}

// Run keeps the index up to date until the context ends. It returns early only
// for errors that would make balances wrong.
func (x *Index) Run(ctx context.Context) error {
	lastLog := time.Time{}
	for ctx.Err() == nil {
		more, err := x.step(ctx)
		if ctx.Err() != nil {
			break
		}
		if errors.Is(err, ErrInconsistent) || errors.Is(err, ErrReorgTooDeep) {
			return err
		}
		if err != nil {
			x.log.Warnw("indexing paused, will retry", "error", err)
			wait(ctx, retryInterval)
			continue
		}
		if s := x.Status(); time.Since(lastLog) > logInterval && more {
			x.log.Infow("indexing", "height", s.Height, "target", x.Target(), "coins", s.Coins, "total", s.Total)
			lastLog = time.Now()
		}
		if !more {
			wait(ctx, pollInterval)
		}
	}
	return ctx.Err()
}

func wait(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}

// step does one unit of work: undo one block, or index one batch. It returns
// false when the index matches the node's chain.
func (x *Index) step(ctx context.Context) (bool, error) {
	info, err := x.node.GetBlockchainInfo(ctx)
	if err != nil {
		return false, err
	}
	x.mu.Lock()
	x.target = info.Blocks
	x.mu.Unlock()

	tip := x.Status()
	if tip.Height >= 0 {
		onChain := false
		if tip.Height <= info.Blocks {
			hash, err := x.node.GetBlockHash(ctx, tip.Height)
			if err != nil && !errors.Is(err, nyc.ErrBlockNotFound) {
				return false, err
			}
			onChain = hash == tip.Hash
		}
		if !onChain {
			x.log.Infow("block was replaced, undoing it", "height", tip.Height, "hash", tip.Hash)
			return true, x.rollback()
		}
	}
	if tip.Height == info.Blocks {
		return false, nil
	}

	// Blocks deep enough to be final are written in large batches. Newer ones
	// are written one at a time, with what is needed to undo them.
	first := tip.Height + 1
	last := min(first+x.opts.BatchBlocks-1, info.Blocks-x.opts.UndoDepth)
	recordUndo := last < first
	if recordUndo {
		last = min(first+int64(x.opts.Workers)-1, info.Blocks)
	}
	return true, x.indexRange(ctx, first, last, recordUndo)
}

func (x *Index) indexRange(ctx context.Context, first, last int64, recordUndo bool) error {
	n := last - first + 1
	slots := make([]chan *nyc.Block, n)
	for i := range slots {
		slots[i] = make(chan *nyc.Block, 1)
	}
	g, ctx := errgroup.WithContext(ctx)
	fetch, fetchCtx := errgroup.WithContext(ctx)
	fetch.SetLimit(x.opts.Workers)
	g.Go(func() error {
		for i := int64(0); i < n && fetchCtx.Err() == nil; i++ {
			height, slot := first+i, slots[i]
			fetch.Go(func() error {
				b, err := x.node.GetBlock(fetchCtx, &types.PartialBlockIdentifier{Index: &height})
				if err != nil {
					return fmt.Errorf("block %d: %w", height, err)
				}
				slot <- b
				return nil
			})
		}
		return fetch.Wait()
	})
	g.Go(func() error {
		w, s := newWriter(dbReader{x.db}), x.Status()
		for i, slot := range slots {
			var b *nyc.Block
			select {
			case <-ctx.Done():
				return ctx.Err()
			case b = <-slot:
			}
			if b.Height > 0 && b.PreviousBlockHash != s.Hash {
				return nil // replaced while fetching; the next step sorts it out
			}
			var err error
			if s, err = x.apply(w, s, b, recordUndo); err != nil {
				return fmt.Errorf("block %d: %w", b.Height, err)
			}
			if recordUndo || i == len(slots)-1 {
				if err := w.commit(x.db); err != nil {
					return fmt.Errorf("write index: %w", err)
				}
				x.publish(s)
				w = newWriter(dbReader{x.db})
			}
		}
		return nil
	})
	return g.Wait()
}

type delta struct{ in, out uint64 }

// apply adds one block to the pending changes and returns the new status.
func (x *Index) apply(w *writer, s Status, b *nyc.Block, recordUndo bool) (Status, error) {
	if b.Height != s.Height+1 || b.Height > math.MaxUint32 {
		return s, fmt.Errorf("%w: unexpected height", ErrInconsistent)
	}
	if b.Height == 0 && b.Hash != x.opts.Genesis {
		return s, errors.New("the node is on another network")
	}
	if recordUndo {
		w.record()
	}

	deltas := map[string]*delta{}
	account := func(owner string) *delta {
		d := deltas[owner]
		if d == nil {
			d = &delta{}
			deltas[owner] = d
		}
		return d
	}
	for i, tx := range b.Txs {
		if b.Height == 0 {
			break // the genesis reward never became a coin
		}
		if i == 0 {
			dup, err := isUnspentDuplicate(w, tx)
			if err != nil {
				return s, err
			}
			if dup {
				txid, err := decodeHash(tx.Hash)
				if err != nil {
					return s, err
				}
				if err := w.set(skippedKey(b.Height, txid), []byte{1}); err != nil {
					return s, err
				}
				continue
			}
		}
		if err := x.applyTx(w, &s, tx, b.Height, account); err != nil {
			return s, fmt.Errorf("tx %s: %w", tx.Hash, err)
		}
	}

	for owner, d := range deltas {
		key := ownerKey(prefixAccount, owner)
		have, err := getUint64(w, key)
		if err != nil {
			return s, err
		}
		if have > math.MaxUint64-d.in || have+d.in < d.out {
			return s, fmt.Errorf("%w: balance of %s out of range", ErrInconsistent, owner)
		}
		now := putUint64(have + d.in - d.out)
		if err := w.set(key, now); err != nil {
			return s, err
		}
		if err := w.set(append(ownerRange(prefixBalance, owner), be32(b.Height)...), now); err != nil {
			return s, err
		}
	}

	hash, err := decodeHash(b.Hash)
	if err != nil {
		return s, err
	}
	if err := w.set(heightKey(prefixBlock, b.Height), hash); err != nil {
		return s, err
	}
	s.Height, s.Hash, s.Time = b.Height, b.Hash, b.Time
	status, err := encodeStatus(s)
	if err != nil {
		return s, err
	}
	if err := w.set(statusKey, status); err != nil {
		return s, err
	}
	if recordUndo {
		undo := encodeUndo(w.undo)
		w.touched = nil
		if err := w.set(heightKey(prefixUndo, b.Height), undo); err != nil {
			return s, err
		}
		if old := b.Height - x.opts.UndoDepth; old >= 0 {
			return s, w.set(heightKey(prefixUndo, old), nil)
		}
	}
	return s, nil
}

// isUnspentDuplicate reports a mining transaction with the same ID as an
// earlier one that is still unspent. The node keeps a single coin for both.
func isUnspentDuplicate(w *writer, tx *nyc.Transaction) (bool, error) {
	for _, o := range tx.Outputs {
		op, err := outpoint(nyc.CoinIdentifier(tx.Hash, o.Index))
		if err != nil {
			return false, err
		}
		raw, err := w.Get(append([]byte{prefixCoin}, op...))
		if err != nil {
			return false, err
		}
		if raw == nil {
			continue
		}
		c, err := decodeCoin(raw)
		if err != nil {
			return false, err
		}
		if c.spent == 0 {
			return true, nil
		}
	}
	return false, nil
}

func (x *Index) applyTx(w *writer, s *Status, tx *nyc.Transaction, height int64, account func(string) *delta) error {
	for _, in := range tx.Inputs {
		if in.IsMWEB {
			return nyc.ErrMWEBUnsupported
		}
		if in.Coinbase != "" {
			continue
		}
		coinID := nyc.CoinIdentifier(in.TxHash, in.Vout)
		op, err := outpoint(coinID)
		if err != nil {
			return err
		}
		key := append([]byte{prefixCoin}, op...)
		raw, err := w.Get(key)
		if err != nil {
			return err
		}
		if raw == nil {
			return fmt.Errorf("%w: spends unknown coin %s", ErrInconsistent, coinID)
		}
		c, err := decodeCoin(raw)
		if err != nil {
			return err
		}
		if c.spent != 0 {
			return fmt.Errorf("%w: spends coin %s twice", ErrInconsistent, coinID)
		}
		c.spent = uint32(height)
		enc, err := c.encode()
		if err != nil {
			return err
		}
		if err := w.set(key, enc); err != nil {
			return err
		}
		if err := w.set(append(ownerRange(prefixUnspent, c.owner), op...), nil); err != nil {
			return err
		}
		if d := account(c.owner); d.out > math.MaxUint64-c.value {
			return fmt.Errorf("%w: amount overflow", ErrInconsistent)
		} else {
			d.out += c.value
		}
		s.Coins--
		s.Total -= c.value
	}

	for _, o := range tx.Outputs {
		coin, err := nyc.OutputCoin(tx.Hash, o, x.opts.Params)
		if err != nil {
			return err
		}
		value := uint64(coin.Value)
		if d := account(coin.Address); d.in > math.MaxUint64-value {
			return fmt.Errorf("%w: amount overflow", ErrInconsistent)
		} else {
			d.in += value
		}
		if !coin.Spendable {
			continue
		}
		op, err := outpoint(nyc.CoinIdentifier(tx.Hash, o.Index))
		if err != nil {
			return err
		}
		rec := &coinRecord{value: value, created: uint32(height), owner: coin.Address, script: coin.Script}
		enc, err := rec.encode()
		if err != nil {
			return err
		}
		if err := w.set(append([]byte{prefixCoin}, op...), enc); err != nil {
			return err
		}
		if err := w.set(append(ownerRange(prefixUnspent, coin.Address), op...), putUint64(value)); err != nil {
			return err
		}
		s.Coins++
		s.Total += value
	}
	return nil
}

// rollback removes the last block by restoring every value it changed.
func (x *Index) rollback() error {
	tip := x.Status()
	key := heightKey(prefixUndo, tip.Height)
	raw, err := dbReader{x.db}.Get(key)
	if err != nil {
		return err
	}
	if raw == nil {
		return fmt.Errorf("%w: at height %d", ErrReorgTooDeep, tip.Height)
	}
	list, err := decodeUndo(raw)
	if err != nil {
		return err
	}
	w := newWriter(dbReader{x.db})
	for _, c := range list {
		w.pending[string(c.key)] = c.value
	}
	w.pending[string(key)] = nil
	if err := w.commit(x.db); err != nil {
		return fmt.Errorf("write index: %w", err)
	}
	s, err := loadStatus(dbReader{x.db})
	if err != nil {
		return err
	}
	x.publish(s)
	return nil
}

func identifier(s Status) *types.BlockIdentifier {
	return &types.BlockIdentifier{Index: s.Height, Hash: s.Hash}
}

// resolve finds a block of the indexed chain. A nil request means the last one.
func (x *Index) resolve(ctx context.Context, r reader, tip Status, id *types.PartialBlockIdentifier) (*types.BlockIdentifier, error) {
	if tip.Height < 0 {
		return nil, ErrNotIndexed
	}
	if id == nil || (id.Index == nil && id.Hash == nil) {
		return identifier(tip), nil
	}
	var height int64
	if id.Index != nil {
		height = *id.Index
	} else {
		b, err := x.node.GetBlock(ctx, id)
		if err != nil {
			return nil, err
		}
		height = b.Height
	}
	if height < 0 || height > tip.Height {
		return nil, ErrNotIndexed
	}
	hash, err := r.Get(heightKey(prefixBlock, height))
	if err != nil {
		return nil, err
	}
	have := hex.EncodeToString(hash)
	if hash == nil || (id.Hash != nil && *id.Hash != have) {
		return nil, ErrNotIndexed
	}
	return &types.BlockIdentifier{Index: height, Hash: have}, nil
}

// view returns a consistent picture of the index that later writes don't affect.
func (x *Index) view() (*pebble.Snapshot, Status, error) {
	snap := x.db.NewSnapshot()
	s, err := loadStatus(dbReader{snap})
	if err != nil {
		return nil, s, errors.Join(err, snap.Close())
	}
	return snap, s, nil
}

// Balance returns an address's balance in nyoshis after a block.
func (x *Index) Balance(ctx context.Context, owner string, id *types.PartialBlockIdentifier) (string, *types.BlockIdentifier, error) {
	snap, tip, err := x.view()
	if err != nil {
		return "", nil, err
	}
	defer snap.Close()
	at, err := x.resolve(ctx, dbReader{snap}, tip, id)
	if err != nil {
		return "", nil, err
	}
	prefix := ownerRange(prefixBalance, owner)
	it, err := snap.NewIter(&pebble.IterOptions{
		LowerBound: prefix,
		UpperBound: append(ownerRange(prefixBalance, owner), be32(at.Index+1)...),
	})
	if err != nil {
		return "", nil, err
	}
	value := uint64(0)
	if it.Last() {
		if len(it.Value()) != 8 {
			return "", nil, errors.Join(ErrInconsistent, it.Close())
		}
		value = binary.BigEndian.Uint64(it.Value())
	}
	if err := it.Close(); err != nil {
		return "", nil, err
	}
	return strconv.FormatUint(value, 10), at, nil
}

// Unspent is a coin that can still be spent.
type Unspent struct {
	ID    string
	Value uint64
}

// Coins returns all unspent coins of an address at the last indexed block.
func (x *Index) Coins(owner string) ([]Unspent, *types.BlockIdentifier, error) {
	snap, tip, err := x.view()
	if err != nil {
		return nil, nil, err
	}
	defer snap.Close()
	if tip.Height < 0 {
		return nil, nil, ErrNotIndexed
	}
	prefix := ownerRange(prefixUnspent, owner)
	upper := append(ownerKey(prefixUnspent, owner), 1)
	it, err := snap.NewIter(&pebble.IterOptions{LowerBound: prefix, UpperBound: upper})
	if err != nil {
		return nil, nil, err
	}
	coins := []Unspent{}
	for ok := it.First(); ok; ok = it.Next() {
		op := it.Key()[len(prefix):]
		if len(op) != outpointLen || len(it.Value()) != 8 {
			return nil, nil, errors.Join(ErrInconsistent, it.Close())
		}
		coins = append(coins, Unspent{ID: outpointString(op), Value: binary.BigEndian.Uint64(it.Value())})
	}
	if err := it.Close(); err != nil {
		return nil, nil, err
	}
	return coins, identifier(tip), nil
}

// CoinInfo describes any coin ever created.
type CoinInfo struct {
	nyc.PrevOut
	Script  []byte
	Created int64
	Spent   bool
}

// Coin looks up a coin by "txid:index", whether or not it was spent.
func (x *Index) Coin(coinID string) (*CoinInfo, error) {
	return coinInfo(dbReader{x.db}, coinID)
}

func coinInfo(r reader, coinID string) (*CoinInfo, error) {
	op, err := outpoint(coinID)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrCoinNotFound, err)
	}
	raw, err := r.Get(append([]byte{prefixCoin}, op...))
	if err != nil {
		return nil, err
	}
	if raw == nil {
		return nil, fmt.Errorf("%w: %s", ErrCoinNotFound, coinID)
	}
	c, err := decodeCoin(raw)
	if err != nil {
		return nil, err
	}
	return &CoinInfo{
		PrevOut: nyc.PrevOut{Address: c.owner, Value: int64(c.value)},
		Script:  c.script, Created: int64(c.created), Spent: c.spent != 0,
	}, nil
}

// Hydrate returns what ParseBlock needs besides the block itself: the coins it
// spends from earlier blocks, and its transactions without effect.
func (x *Index) Hydrate(b *nyc.Block) (map[string]*nyc.PrevOut, map[string]bool, error) {
	snap, tip, err := x.view()
	if err != nil {
		return nil, nil, err
	}
	defer snap.Close()
	r := dbReader{snap}
	if _, err := x.resolve(context.Background(), r, tip, &types.PartialBlockIdentifier{Index: &b.Height, Hash: &b.Hash}); err != nil {
		return nil, nil, err
	}

	created := make(map[string]struct{}, len(b.Txs))
	coins, skipped := map[string]*nyc.PrevOut{}, map[string]bool{}
	for i, tx := range b.Txs {
		for _, in := range tx.Inputs {
			if _, here := created[in.TxHash]; here || in.Coinbase != "" {
				continue
			}
			coinID := nyc.CoinIdentifier(in.TxHash, in.Vout)
			c, err := coinInfo(r, coinID)
			if err != nil {
				return nil, nil, err
			}
			coins[coinID] = &c.PrevOut
		}
		created[tx.Hash] = struct{}{}
		if i == 0 {
			txid, err := decodeHash(tx.Hash)
			if err != nil {
				return nil, nil, err
			}
			mark, err := r.Get(skippedKey(b.Height, txid))
			if err != nil {
				return nil, nil, err
			}
			if mark != nil {
				skipped[tx.Hash] = true
			}
		}
	}
	return coins, skipped, nil
}
