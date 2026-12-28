package newyorkcoin

import (
	"encoding/hex"
	"testing"

	"github.com/btcsuite/btcd/btcutil/base58"
	"github.com/btcsuite/btcd/txscript"
	"github.com/stretchr/testify/require"
)

const testPubKey = "036ec68bba5e632871943fbadb2e346841aca27495a77fcdc14f9e45d1879b1134"

// Expected addresses were produced by nycd's own deriveaddresses RPC.
const (
	testP2PKH  = "RDB7BRDV69AewH3uqjdCkB5yTKWnqA9b87"
	testP2WPKH = "nyc1q92u7kfzrey8peuuzyt8rmn5w3q5xva9ua6u326"
	testP2SH   = "A5yJgiCrkup9aPfat6hEGw3wr2MTxjMuFU"
)

func unhex(t *testing.T, s string) []byte {
	b, err := hex.DecodeString(s)
	require.NoError(t, err)
	return b
}

func TestPubKeyToAddressMatchesNode(t *testing.T) {
	addr, err := PubKeyToAddress(unhex(t, testPubKey), MainnetParams)
	require.NoError(t, err)
	require.Equal(t, testP2PKH, addr)
}

func TestPubKeyToAddressRejectsInvalidKeys(t *testing.T) {
	bad := unhex(t, testPubKey)
	bad[0] = 0x05
	for _, k := range [][]byte{nil, make([]byte, 33), make([]byte, 65), bad, bad[:20]} {
		_, err := PubKeyToAddress(k, MainnetParams)
		require.Error(t, err)
	}
}

func TestAddressScriptRoundTrip(t *testing.T) {
	for _, a := range []string{testP2PKH, testP2WPKH, testP2SH} {
		script, err := AddressToScript(a, MainnetParams)
		require.NoError(t, err, a)
		got, ok := ScriptToAddress(script, MainnetParams)
		require.True(t, ok)
		require.Equal(t, a, got)
	}
}

func TestLegacyP2SHPrefixPaysSameScript(t *testing.T) {
	want, err := AddressToScript(testP2SH, MainnetParams)
	require.NoError(t, err)
	legacy, err := legacyP2SHAddress(want, MainnetParams)
	require.NoError(t, err)
	require.NotEqual(t, testP2SH, legacy)
	got, err := AddressToScript(legacy, MainnetParams)
	require.NoError(t, err)
	require.Equal(t, want, got)
}

func TestAddressToScriptRejectsForeignAndCorrupt(t *testing.T) {
	for _, a := range []string{
		"", "hello", "1BvBMSEYstWetqTFn5Au4m4GFg7xJaNVN2",
		"bc1qw508d6qejxtdg4y5r3zarvary0c5xw7kv8f3t4", testP2PKH[:33] + "9",
	} {
		_, err := AddressToScript(a, MainnetParams)
		require.Error(t, err, a)
	}
}

func TestRawPubKeyOutputBelongsToItsAddress(t *testing.T) {
	got, ok := ScriptToAddress(unhex(t, "21"+testPubKey+"ac"), MainnetParams)
	require.True(t, ok)
	require.Equal(t, testP2PKH, got)
}

func TestScriptWithoutSingleOwnerHasNoAddress(t *testing.T) {
	for _, s := range []string{"", "6a0401020304", "51", "5121" + testPubKey + "51ae"} {
		_, ok := ScriptToAddress(unhex(t, s), MainnetParams)
		require.False(t, ok, s)
	}
}

func TestIsWitnessScript(t *testing.T) {
	w, _ := AddressToScript(testP2WPKH, MainnetParams)
	p, _ := AddressToScript(testP2PKH, MainnetParams)
	require.True(t, txscript.IsWitnessProgram(w))
	require.False(t, txscript.IsWitnessProgram(p))
}

// legacyP2SHAddress re-encodes a P2SH script with nycd's older prefix.
func legacyP2SHAddress(script []byte, p *Params) (string, error) {
	return base58.CheckEncode(script[2:22], p.LegacyScriptHashID), nil
}
