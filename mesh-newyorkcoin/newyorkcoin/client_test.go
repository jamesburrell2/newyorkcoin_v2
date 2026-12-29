package newyorkcoin

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/coinbase/rosetta-sdk-go/types"
	"github.com/stretchr/testify/require"
)

func loadBlock(t *testing.T, height string) *Block {
	raw, err := os.ReadFile("testdata/block_" + height + ".json")
	require.NoError(t, err)
	var r blockResponse
	require.NoError(t, json.Unmarshal(raw, &r))
	return r.Result
}

func testClient(url string) *Client {
	return NewClient(url, MainnetCurrency, MainnetParams, func() (string, string, error) { return "u", "secretpw", nil })
}

func TestParseBlockKeepsLargeAmountsExact(t *testing.T) {
	b := loadBlock(t, "8440194")
	coins := map[string]*PrevOut{}
	for _, in := range b.Txs[1].Inputs {
		coins[CoinIdentifier(in.TxHash, in.Vout)] = &PrevOut{Address: "R1", Value: 7}
	}
	rb, err := testClient("").ParseBlock(b, coins, nil)
	require.NoError(t, err)
	found := false
	for _, op := range rb.Transactions[1].Operations {
		if op.Type == InputOpType {
			require.Equal(t, "R1", op.Account.Address)
			require.Equal(t, "-7", op.Amount.Value)
			require.Equal(t, types.CoinSpent, op.CoinChange.CoinAction)
		}
		found = found || (op.Amount != nil && op.Amount.Value == "472315216520541288")
	}
	require.True(t, found)
}

func TestParseBlockMiningRewardGoesToOwnerAddress(t *testing.T) {
	rb, err := testClient("").ParseBlock(loadBlock(t, "1"), nil, nil)
	require.NoError(t, err)
	ops := rb.Transactions[0].Operations
	require.Equal(t, CoinbaseOpType, ops[0].Type)
	require.True(t, strings.HasPrefix(ops[1].Account.Address, "R"), ops[1].Account.Address)
	require.Equal(t, "90747700000000", ops[1].Amount.Value)
}

func TestParseBlockSpendInsideSameBlock(t *testing.T) {
	b := loadBlock(t, "7867495")
	created := map[string]bool{}
	coins := map[string]*PrevOut{}
	internal := 0
	for _, tx := range b.Txs {
		for _, in := range tx.Inputs {
			if in.Coinbase != "" {
				continue
			}
			id := CoinIdentifier(in.TxHash, in.Vout)
			if created[id] {
				internal++
			} else {
				coins[id] = &PrevOut{Address: "R1", Value: 1}
			}
		}
		for _, o := range tx.Outputs {
			created[CoinIdentifier(tx.Hash, o.Index)] = true
		}
	}
	require.Positive(t, internal)
	_, err := testClient("").ParseBlock(b, coins, nil)
	require.NoError(t, err)
}

func TestParseBlockFailsWhenSpentCoinUnknown(t *testing.T) {
	_, err := testClient("").ParseBlock(loadBlock(t, "8440194"), nil, nil)
	require.ErrorIs(t, err, ErrCoinUnknown)
}

func TestGenesisRewardIsNotSpendable(t *testing.T) {
	rb, err := testClient("").ParseBlock(loadBlock(t, "0"), nil, nil)
	require.NoError(t, err)
	require.Equal(t, rb.BlockIdentifier, rb.ParentBlockIdentifier)
	for _, op := range rb.Transactions[0].Operations {
		require.Equal(t, SkippedStatus, *op.Status)
	}
}

func TestDataCarrierOutputCreatesNoCoin(t *testing.T) {
	b := loadBlock(t, "486207")
	n := 0
	for _, tx := range b.Txs {
		for _, o := range tx.Outputs {
			if o.ScriptPubKey.Type == NullData {
				n++
				c, err := OutputCoin(tx.Hash, o, MainnetParams)
				require.NoError(t, err)
				require.False(t, c.Spendable)
				require.Equal(t, CoinIdentifier(tx.Hash, o.Index), c.Address)
			}
		}
	}
	require.Positive(t, n)
}

func TestRPCErrorsAreReportedWithoutCredentials(t *testing.T) {
	for name, h := range map[string]http.HandlerFunc{
		"unauthorised": func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(401) },
		"busy": func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(500)
			_, _ = io.WriteString(w, "Work queue depth exceeded")
		},
		"rpc error": func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(500)
			_, _ = io.WriteString(w, `{"result":null,"error":{"code":-28,"message":"Loading"}}`)
		},
	} {
		s := httptest.NewServer(h)
		_, err := testClient(s.URL).GetBlockchainInfo(context.Background())
		s.Close()
		require.Error(t, err, name)
		require.NotContains(t, err.Error(), "secretpw")
	}
}

func TestGetBlockUnknownHeightIsNotFound(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(500)
		_, _ = io.WriteString(w, `{"result":null,"error":{"code":-8,"message":"Block height out of range"}}`)
	}))
	defer s.Close()
	i := int64(99999999)
	_, err := testClient(s.URL).GetBlock(context.Background(), &types.PartialBlockIdentifier{Index: &i})
	require.True(t, errors.Is(err, ErrBlockNotFound))
}

func TestSegwitActiveFollowsTheNode(t *testing.T) {
	for name, c := range map[string]struct {
		params *Params
		forks  string
		want   bool
	}{
		"mainnet, waiting for miners": {MainnetParams, `{"csv_segwit":{"type":"bip8","bip8":{"status":"defined"},"active":false}}`, false},
		"mainnet, locked in":          {MainnetParams, `{"csv_segwit":{"type":"bip8","bip8":{"status":"locked_in"},"active":false}}`, false},
		"mainnet, active":             {MainnetParams, `{"csv_segwit":{"type":"bip8","bip8":{"status":"active"},"active":true}}`, true},
		"mainnet, v2.1.1 node":        {MainnetParams, `{"segwit":{"type":"buried","active":true,"height":13500000}}`, false},
		"mainnet, nothing reported":   {MainnetParams, `{}`, false},
		"testnet":                     {TestnetParams, `{"taproot":{"type":"bip8","active":true}}`, false},
		"regtest":                     {RegtestParams, `{"segwit":{"type":"buried","active":true,"height":0}}`, true},
	} {
		t.Run(name, func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = io.WriteString(w, `{"result":{"chain":"x","softforks":`+c.forks+`},"error":null}`)
			}))
			defer s.Close()
			client := testClient(s.URL)
			client.params = c.params
			got, err := client.SegwitActive(context.Background())
			require.NoError(t, err)
			require.Equal(t, c.want, got)
		})
	}
}

func TestSegwitActiveReportsNodeFailure(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, `{"result":null,"error":{"code":-28,"message":"Loading block index..."}}`)
	}))
	defer s.Close()
	active, err := testClient(s.URL).SegwitActive(context.Background())
	require.Error(t, err)
	require.False(t, active)
}
