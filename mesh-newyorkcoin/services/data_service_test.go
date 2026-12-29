package services

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/coinbase/rosetta-sdk-go/asserter"
	"github.com/coinbase/rosetta-sdk-go/types"
	"github.com/stretchr/testify/require"

	"github.com/NewYorkCoinNYC/mesh-newyorkcoin/configuration"
	"github.com/NewYorkCoinNYC/mesh-newyorkcoin/indexer"
	nyc "github.com/NewYorkCoinNYC/mesh-newyorkcoin/newyorkcoin"
)

type dataIndex struct {
	Index
	asked string
	err   error
}

func (d *dataIndex) Status() indexer.Status {
	return indexer.Status{Height: 7, Hash: "aa", Time: 1394102925}
}
func (d *dataIndex) Target() int64 { return 9 }
func (d *dataIndex) Balance(_ context.Context, a string, _ *types.PartialBlockIdentifier) (string, *types.BlockIdentifier, error) {
	d.asked = a
	return "18446744073709551615", &types.BlockIdentifier{Index: 7, Hash: "aa"}, d.err
}

type dataNode struct{ Node }

func (dataNode) GetPeers(context.Context) ([]*types.Peer, error) { return nil, nil }

func dataConfig(m configuration.Mode) *configuration.Configuration {
	return &configuration.Configuration{
		Mode: m, Currency: nyc.MainnetCurrency, Params: nyc.MainnetParams,
		GenesisBlockIdentifier: nyc.MainnetGenesisBlockIdentifier,
		Network:                &types.NetworkIdentifier{Blockchain: nyc.Blockchain, Network: nyc.MainnetNetwork},
	}
}

func TestBalanceValidatesAddress(t *testing.T) {
	x := &dataIndex{}
	s := &AccountAPIService{config: dataConfig(configuration.Online), index: x}
	ask := func(a string) *types.Error {
		_, e := s.AccountBalance(context.Background(), &types.AccountBalanceRequest{AccountIdentifier: &types.AccountIdentifier{Address: a}})
		return e
	}
	require.Nil(t, ask("RDB7BRDV69AewH3uqjdCkB5yTKWnqA9b87"))
	coin := strings.Repeat("a", 64) + ":1"
	require.Nil(t, ask(coin))
	require.Equal(t, coin, x.asked)
	for _, bad := range []string{"RDB7BRDV69AewH3uqjdCkB5yTKWnqA9b88", "x", strings.Repeat("a", 64) + ":x"} {
		require.Equal(t, ErrInvalidAddress.Code, ask(bad).Code)
	}
	x.err = indexer.ErrNotIndexed
	require.Equal(t, ErrBlockNotFound.Code, ask(coin).Code)
}

func TestStatusReportsIndexedBlockAndProgress(t *testing.T) {
	s := &NetworkAPIService{config: dataConfig(configuration.Online), node: dataNode{}, index: &dataIndex{}}
	r, e := s.NetworkStatus(context.Background(), nil)
	require.Nil(t, e)
	require.EqualValues(t, 7, r.CurrentBlockIdentifier.Index)
	require.EqualValues(t, 1394102925000, r.CurrentBlockTimestamp)
	require.False(t, *r.SyncStatus.Synced)
}

func TestInternalFailuresAreNotDisclosed(t *testing.T) {
	x := &dataIndex{err: errors.New("open /var/lib/secret/path: denied")}
	s := &AccountAPIService{config: dataConfig(configuration.Online), index: x}
	_, e := s.AccountBalance(context.Background(), &types.AccountBalanceRequest{AccountIdentifier: &types.AccountIdentifier{Address: "RDB7BRDV69AewH3uqjdCkB5yTKWnqA9b87"}})
	require.NotNil(t, e)
	require.NotContains(t, types.PrintStruct(e), "secret")
	for _, base := range Errors {
		require.Nil(t, base.Details)
	}
}

func post(t *testing.T, h http.Handler, path string, body io.Reader) (int, map[string]interface{}) {
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, path, body)
	r.Header.Set("Content-Type", "application/json")
	h.ServeHTTP(w, r)
	var m map[string]interface{}
	_ = json.Unmarshal(w.Body.Bytes(), &m)
	return w.Code, m
}

func TestOfflineServerRefusesDataEndpoints(t *testing.T) {
	cfg := dataConfig(configuration.Offline)
	a, err := asserter.NewServer(nyc.OperationTypes, true, []*types.NetworkIdentifier{cfg.Network}, nil, false, "")
	require.NoError(t, err)
	h := NewRouter(cfg, nil, nil, a)
	ni := `{"network_identifier":{"blockchain":"NewYorkCoin","network":"Mainnet"}`
	code, _ := post(t, h, "/network/options", strings.NewReader(ni+"}"))
	require.Equal(t, 200, code)
	for path, rest := range map[string]string{
		"/network/status": "}", "/mempool": "}",
		"/block":               `,"block_identifier":{"index":1}}`,
		"/block/transaction":   `,"block_identifier":{"index":1,"hash":"a"},"transaction_identifier":{"hash":"b"}}`,
		"/account/balance":     `,"account_identifier":{"address":"a"}}`,
		"/account/coins":       `,"account_identifier":{"address":"a"},"include_mempool":false}`,
		"/mempool/transaction": `,"transaction_identifier":{"hash":"b"}}`,
	} {
		code, m := post(t, h, path, strings.NewReader(ni+rest))
		require.Equal(t, 500, code, path)
		require.EqualValues(t, ErrUnavailableOffline.Code, m["code"], path)
	}
	code, _ = post(t, h, "/network/options", bytes.NewReader(bytes.Repeat([]byte("["), maxRequestBytes+10)))
	require.Equal(t, 500, code)
}
