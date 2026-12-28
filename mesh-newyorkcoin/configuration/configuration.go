// Copyright (c) 2024-2026 The NewYorkCoin Core developers
// Licensed under the Apache License, Version 2.0.
// Forked from coinbase/mesh-bitcoin.

// Package configuration reads the service settings from the environment.
package configuration

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/coinbase/rosetta-sdk-go/types"

	"github.com/NewYorkCoinNYC/mesh-newyorkcoin/newyorkcoin"
)

// Mode determines whether the service may contact the node.
type Mode string

const (
	// Online serves every endpoint.
	Online Mode = "ONLINE"
	// Offline serves only the endpoints that need no node.
	Offline Mode = "OFFLINE"

	// Mainnet is the real NYC network.
	Mainnet = "MAINNET"
	// Testnet is the public test network.
	Testnet = "TESTNET"
	// Regtest is a private test network.
	Regtest = "REGTEST"

	// DataDirectory is the default location for all persistent data.
	DataDirectory = "/data"

	privateFolder = 0o700
	maxPort       = 65535

	defaultIndexWorkers = 3
	defaultIndexCacheMB = 128
)

// Configuration holds the service settings. The node login is excluded from
// every printed form.
type Configuration struct {
	Mode                   Mode
	Network                *types.NetworkIdentifier
	Currency               *types.Currency
	GenesisBlockIdentifier *types.BlockIdentifier
	Params                 *newyorkcoin.Params `json:"-"`
	ListenAddress          string
	Port                   int
	RPCPort                int
	RPCUser                string `json:"-"`
	RPCPassword            string `json:"-"`
	RPCCookieFile          string
	ExternalRPC            bool // connect to a running nycd instead of starting one
	ConfigPath             string
	IndexerPath            string
	NycdPath               string
	IndexWorkers           int
	IndexCacheMB           int
}

// String omits the node login, also for %v and %+v.
func (c *Configuration) String() string { return types.PrintStruct(c) }

// GoString omits the node login for %#v.
func (c *Configuration) GoString() string { return c.String() }

// RPCLogin returns the node login. A cookie file is read every time, because
// the node replaces it whenever it starts.
func (c *Configuration) RPCLogin() (string, string, error) {
	if c.RPCCookieFile == "" {
		return c.RPCUser, c.RPCPassword, nil
	}
	b, err := os.ReadFile(c.RPCCookieFile)
	if err != nil {
		return "", "", fmt.Errorf("read node cookie: %w", err)
	}
	user, password, ok := strings.Cut(strings.TrimSpace(string(b)), ":")
	if !ok {
		return "", "", errors.New("node cookie file is malformed")
	}
	return user, password, nil
}

func number(name string, fallback, low, high int) (int, error) {
	s := os.Getenv(name)
	if s == "" && fallback != 0 {
		return fallback, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < low || n > high {
		return 0, fmt.Errorf("%s must be a number from %d to %d", name, low, high)
	}
	return n, nil
}

// LoadConfiguration reads the environment. baseDirectory holds persistent data
// unless DATA_DIR names another folder.
func LoadConfiguration(baseDirectory string) (*Configuration, error) {
	c := &Configuration{
		Mode:          Mode(os.Getenv("MODE")),
		ListenAddress: os.Getenv("LISTEN_ADDRESS"),
		RPCUser:       os.Getenv("RPC_USER"),
		RPCPassword:   os.Getenv("RPC_PASSWORD"),
		RPCCookieFile: os.Getenv("RPC_COOKIE_FILE"),
		ExternalRPC:   os.Getenv("EXTERNAL_RPC") == "true",
	}
	if dir := os.Getenv("DATA_DIR"); dir != "" {
		baseDirectory = dir
	}

	var network, cookieFolder string
	var rpcPort int
	switch name := os.Getenv("NETWORK"); name {
	case Mainnet:
		network, rpcPort = newyorkcoin.MainnetNetwork, 17021
		c.GenesisBlockIdentifier, c.Currency = newyorkcoin.MainnetGenesisBlockIdentifier, newyorkcoin.MainnetCurrency
		c.Params, c.ConfigPath = newyorkcoin.MainnetParams, "/app/newyorkcoin-mainnet.conf"
	case Testnet:
		network, rpcPort, cookieFolder = newyorkcoin.TestnetNetwork, 27021, "testnet4"
		c.GenesisBlockIdentifier, c.Currency = newyorkcoin.TestnetGenesisBlockIdentifier, newyorkcoin.TestnetCurrency
		c.Params, c.ConfigPath = newyorkcoin.TestnetParams, "/app/newyorkcoin-testnet.conf"
	case Regtest:
		network, rpcPort, cookieFolder = newyorkcoin.RegtestNetwork, 18443, "regtest"
		c.GenesisBlockIdentifier, c.Currency = newyorkcoin.RegtestGenesisBlockIdentifier, newyorkcoin.TestnetCurrency
		c.Params, c.ConfigPath = newyorkcoin.RegtestParams, "/app/newyorkcoin-regtest.conf"
	default:
		return nil, fmt.Errorf("NETWORK must be %s, %s or %s", Mainnet, Testnet, Regtest)
	}
	c.Network = &types.NetworkIdentifier{Blockchain: newyorkcoin.Blockchain, Network: network}

	var err error
	if c.Port, err = number("PORT", 0, 1, maxPort); err != nil {
		return nil, err
	}
	if c.RPCPort, err = number("RPC_PORT", rpcPort, 1, maxPort); err != nil {
		return nil, err
	}
	if c.IndexWorkers, err = number("INDEX_WORKERS", defaultIndexWorkers, 1, 64); err != nil {
		return nil, err
	}
	if c.IndexCacheMB, err = number("INDEX_CACHE_MB", defaultIndexCacheMB, 8, 65536); err != nil {
		return nil, err
	}

	switch c.Mode {
	case Offline:
		return c, nil
	case Online:
	default:
		return nil, fmt.Errorf("MODE must be %s or %s", Online, Offline)
	}
	c.IndexerPath = filepath.Join(baseDirectory, "indexer")
	folders := []string{c.IndexerPath}
	if !c.ExternalRPC {
		c.NycdPath = filepath.Join(baseDirectory, "nycd")
		folders = append(folders, c.NycdPath)
		if c.RPCUser == "" && c.RPCCookieFile == "" {
			c.RPCCookieFile = filepath.Join(c.NycdPath, cookieFolder, ".cookie")
		}
	}
	for _, f := range folders {
		if err := os.MkdirAll(f, privateFolder); err != nil {
			return nil, fmt.Errorf("create data folder: %w", err)
		}
	}
	return c, nil
}
