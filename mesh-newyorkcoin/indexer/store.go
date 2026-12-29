// Copyright (c) 2024-2026 The NewYorkCoin Core developers
// Licensed under the Apache License, Version 2.0.

package indexer

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/cockroachdb/pebble"
)

// Key layout. Heights are big-endian so that keys sort by height.
//
//	m                      -> status (see encodeStatus)
//	h height               -> block hash
//	c txid index           -> coin: value, created, spent height, owner, script
//	u owner 0 txid index   -> value of an unspent coin
//	a owner                -> current balance
//	b owner 0 height       -> balance after the block at that height
//	s height txid          -> transaction without effect (duplicate reward)
//	r height               -> previous values of every key the block changed
const (
	prefixStatus  = 'm'
	prefixBlock   = 'h'
	prefixCoin    = 'c'
	prefixUnspent = 'u'
	prefixAccount = 'a'
	prefixBalance = 'b'
	prefixSkipped = 's'
	prefixUndo    = 'r'

	hashLen      = 32
	outpointLen  = hashLen + 4
	coinFixedLen = 8 + 4 + 4 + 1
)

var statusKey = []byte{prefixStatus}

type reader interface {
	Get(key []byte) ([]byte, error)
}

// pebbleReader is implemented by both a database and a snapshot of it.
type pebbleReader interface {
	pebble.Reader
}

type dbReader struct{ r pebbleReader }

// Get returns nil when the key does not exist.
func (d dbReader) Get(key []byte) ([]byte, error) {
	v, closer, err := d.r.Get(key)
	if errors.Is(err, pebble.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := append(make([]byte, 0, len(v)), v...)
	return out, closer.Close()
}

// change is a pending write. A nil value deletes the key.
type change struct {
	key, value []byte
}

// writer collects changes in memory so that later blocks of one batch see the
// changes of earlier ones. Nothing reaches the disk before commit.
type writer struct {
	db      reader
	pending map[string][]byte
	undo    []change // previous values, only while recording
	touched map[string]struct{}
}

func newWriter(db reader) *writer { return &writer{db: db, pending: map[string][]byte{}} }

func (w *writer) Get(key []byte) ([]byte, error) {
	if v, ok := w.pending[string(key)]; ok {
		return v, nil
	}
	return w.db.Get(key)
}

func (w *writer) record() { w.undo, w.touched = nil, map[string]struct{}{} }

func (w *writer) set(key, value []byte) error {
	if w.touched != nil {
		if _, seen := w.touched[string(key)]; !seen {
			prev, err := w.Get(key)
			if err != nil {
				return err
			}
			w.touched[string(key)] = struct{}{}
			w.undo = append(w.undo, change{key: key, value: prev})
		}
	}
	w.pending[string(key)] = value
	return nil
}

func (w *writer) commit(db *pebble.DB) error {
	b := db.NewBatch()
	defer b.Close()
	for k, v := range w.pending {
		var err error
		if v == nil {
			err = b.Delete([]byte(k), nil)
		} else {
			err = b.Set([]byte(k), v, nil)
		}
		if err != nil {
			return err
		}
	}
	return b.Commit(pebble.Sync)
}

func be32(h int64) []byte { return binary.BigEndian.AppendUint32(nil, uint32(h)) }

func heightKey(prefix byte, height int64) []byte { return append([]byte{prefix}, be32(height)...) }

func ownerKey(prefix byte, owner string) []byte { return append([]byte{prefix}, owner...) }

func ownerRange(prefix byte, owner string) []byte { return append(ownerKey(prefix, owner), 0) }

func skippedKey(height int64, txid []byte) []byte {
	return append(heightKey(prefixSkipped, height), txid...)
}

func decodeHash(s string) ([]byte, error) {
	b, err := hex.DecodeString(s)
	if err != nil || len(b) != hashLen {
		return nil, fmt.Errorf("invalid hash %q", s)
	}
	return b, nil
}

// outpoint converts "txid:index" into its fixed-length binary form.
func outpoint(coinID string) ([]byte, error) {
	hash, index, ok := strings.Cut(coinID, ":")
	if !ok {
		return nil, fmt.Errorf("invalid coin %q", coinID)
	}
	b, err := decodeHash(hash)
	if err != nil {
		return nil, err
	}
	n, err := strconv.ParseUint(index, 10, 32)
	if err != nil {
		return nil, fmt.Errorf("invalid coin %q", coinID)
	}
	return binary.BigEndian.AppendUint32(b, uint32(n)), nil
}

func outpointString(b []byte) string {
	return fmt.Sprintf("%x:%d", b[:hashLen], binary.BigEndian.Uint32(b[hashLen:]))
}

type coinRecord struct {
	value          uint64
	created, spent uint32 // spent is 0 while the coin is unspent
	owner          string
	script         []byte
}

func (c *coinRecord) encode() ([]byte, error) {
	if len(c.owner) > 0xff {
		return nil, fmt.Errorf("owner %q is too long", c.owner)
	}
	b := make([]byte, 0, coinFixedLen+len(c.owner)+len(c.script))
	b = binary.BigEndian.AppendUint64(b, c.value)
	b = binary.BigEndian.AppendUint32(b, c.created)
	b = binary.BigEndian.AppendUint32(b, c.spent)
	b = append(b, byte(len(c.owner)))
	b = append(b, c.owner...)
	return append(b, c.script...), nil
}

func decodeCoin(b []byte) (*coinRecord, error) {
	if len(b) < coinFixedLen || len(b) < coinFixedLen+int(b[coinFixedLen-1]) {
		return nil, fmt.Errorf("%w: damaged coin record", ErrInconsistent)
	}
	end := coinFixedLen + int(b[coinFixedLen-1])
	return &coinRecord{
		value:   binary.BigEndian.Uint64(b),
		created: binary.BigEndian.Uint32(b[8:]),
		spent:   binary.BigEndian.Uint32(b[12:]),
		owner:   string(b[coinFixedLen:end]),
		script:  b[end:],
	}, nil
}

func getUint64(r reader, key []byte) (uint64, error) {
	b, err := r.Get(key)
	if err != nil || b == nil {
		return 0, err
	}
	if len(b) != 8 {
		return 0, fmt.Errorf("%w: damaged number", ErrInconsistent)
	}
	return binary.BigEndian.Uint64(b), nil
}

func putUint64(v uint64) []byte { return binary.BigEndian.AppendUint64(nil, v) }

// encodeUndo writes a list of previous values. A length of zero marks a key
// that did not exist; stored values are therefore written with length+1.
func encodeUndo(list []change) []byte {
	var b []byte
	for _, c := range list {
		b = binary.AppendUvarint(b, uint64(len(c.key)))
		b = append(b, c.key...)
		if c.value == nil {
			b = binary.AppendUvarint(b, 0)
			continue
		}
		b = binary.AppendUvarint(b, uint64(len(c.value))+1)
		b = append(b, c.value...)
	}
	return b
}

func decodeUndo(b []byte) ([]change, error) {
	r := bytes.NewReader(b)
	next := func(extra uint64) ([]byte, bool, error) {
		n, err := binary.ReadUvarint(r)
		if err != nil || n > uint64(r.Len())+extra {
			return nil, false, fmt.Errorf("%w: damaged undo record", ErrInconsistent)
		}
		if n < extra {
			return nil, false, nil
		}
		out := make([]byte, n-extra)
		_, _ = r.Read(out)
		return out, true, nil
	}
	var list []change
	for r.Len() > 0 {
		key, _, err := next(0)
		if err != nil {
			return nil, err
		}
		value, _, err := next(1)
		if err != nil {
			return nil, err
		}
		list = append(list, change{key: key, value: value})
	}
	return list, nil
}
