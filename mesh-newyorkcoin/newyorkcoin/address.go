// Copyright (c) 2024-2026 The NewYorkCoin Core developers
// Licensed under the Apache License, Version 2.0.

package newyorkcoin

import (
	"errors"
	"fmt"
	"regexp"

	"github.com/btcsuite/btcd/btcec/v2"
	"github.com/btcsuite/btcd/btcutil"
	"github.com/btcsuite/btcd/btcutil/base58"
	"github.com/btcsuite/btcd/chaincfg"
	"github.com/btcsuite/btcd/txscript"
	"github.com/btcsuite/btcd/wire"
	"golang.org/x/crypto/ripemd160" //nolint:staticcheck // required by the address format
)

// ErrInvalidAddress is returned for anything that is not an address of the
// configured NewYorkCoin network.
var ErrInvalidAddress = errors.New("invalid NewYorkCoin address")

// Params describes how addresses are encoded on one NewYorkCoin network and
// when SegWit becomes active there. Values mirror nycd's chainparams.cpp.
type Params struct {
	Chain *chaincfg.Params
	// LegacyScriptHashID is the older pay-to-script-hash prefix that nycd still
	// accepts (SCRIPT_ADDRESS). New addresses use Chain.ScriptHashAddrID.
	LegacyScriptHashID byte
	// SegwitHeight is the first block where SegWit rules are enforced. Before
	// it, a SegWit output can be spent by anyone. Negative means never.
	SegwitHeight int64
}

func newParams(name string, net uint32, pubKeyHash, scriptHash, legacyScriptHash byte, hrp string, segwit int64) *Params {
	c := chaincfg.MainNetParams
	c.Name = name
	c.Net = wire.BitcoinNet(net)
	c.PubKeyHashAddrID = pubKeyHash
	c.ScriptHashAddrID = scriptHash
	c.Bech32HRPSegwit = hrp
	if err := chaincfg.Register(&c); err != nil {
		panic(fmt.Sprintf("register %s: %v", name, err)) // programming error at start-up only
	}
	return &Params{Chain: &c, LegacyScriptHashID: legacyScriptHash, SegwitHeight: segwit}
}

// The net values only have to be unique inside this process; this program
// never speaks the peer-to-peer protocol.
var (
	MainnetParams = newParams("nyc-mainnet", 0x4e594301, 60, 22, 52, "nyc", 13500000)
	TestnetParams = newParams("nyc-testnet", 0x4e594302, 113, 58, 196, "tnyc", -1)
	RegtestParams = newParams("nyc-regtest", 0x4e594303, 111, 58, 196, "rnyc", 0)
)

// SegwitActiveAt reports whether SegWit rules protect outputs in a block.
func (p *Params) SegwitActiveAt(height int64) bool {
	return p.SegwitHeight >= 0 && height >= p.SegwitHeight
}

// PubKeyToAddress returns the pay-to-public-key-hash address of a public key.
func PubKeyToAddress(pubKey []byte, p *Params) (string, error) {
	if _, err := btcec.ParsePubKey(pubKey); err != nil {
		return "", fmt.Errorf("invalid public key: %w", err)
	}
	addr, err := btcutil.NewAddressPubKeyHash(btcutil.Hash160(pubKey), p.Chain)
	if err != nil {
		return "", err
	}
	return addr.EncodeAddress(), nil
}

// AddressToScript returns the output script that pays an address.
func AddressToScript(address string, p *Params) ([]byte, error) {
	addr, err := decodeAddress(address, p)
	if err != nil {
		return nil, err
	}
	return txscript.PayToAddrScript(addr)
}

func decodeAddress(address string, p *Params) (btcutil.Address, error) {
	if hash, version, err := base58.CheckDecode(address); err == nil && len(hash) == ripemd160.Size {
		switch version {
		case p.Chain.PubKeyHashAddrID:
			return btcutil.NewAddressPubKeyHash(hash, p.Chain)
		case p.Chain.ScriptHashAddrID, p.LegacyScriptHashID:
			return btcutil.NewAddressScriptHashFromHash(hash, p.Chain)
		}
		return nil, fmt.Errorf("%w: wrong network prefix", ErrInvalidAddress)
	}
	addr, err := btcutil.DecodeAddress(address, p.Chain)
	if err != nil || !addr.IsForNet(p.Chain) {
		return nil, ErrInvalidAddress
	}
	switch addr.(type) {
	case *btcutil.AddressWitnessPubKeyHash, *btcutil.AddressWitnessScriptHash, *btcutil.AddressTaproot:
		return addr, nil
	}
	// DecodeAddress also accepts raw hex public keys, which are not addresses.
	return nil, ErrInvalidAddress
}

// ScriptToAddress returns the address that owns an output script. Outputs that
// pay a raw public key, as most NYC mining rewards do, belong to that key's
// ordinary address. It returns false when there is no single owner.
func ScriptToAddress(script []byte, p *Params) (string, bool) {
	class, addrs, _, err := txscript.ExtractPkScriptAddrs(script, p.Chain)
	if err != nil || len(addrs) != 1 {
		return "", false
	}
	switch class {
	case txscript.PubKeyTy:
		// The first byte is the push length and the last is OP_CHECKSIG.
		a, err := PubKeyToAddress(script[1:len(script)-1], p)
		return a, err == nil
	case txscript.PubKeyHashTy, txscript.ScriptHashTy, txscript.WitnessV0PubKeyHashTy,
		txscript.WitnessV0ScriptHashTy, txscript.WitnessV1TaprootTy:
		return addrs[0].EncodeAddress(), true
	}
	return "", false
}

var coinIdentifierPattern = regexp.MustCompile(`^[0-9a-f]{64}:(0|[1-9][0-9]{0,9})$`)

// IsCoinIdentifier reports whether s has the form "txid:index".
func IsCoinIdentifier(s string) bool { return coinIdentifierPattern.MatchString(s) }
