// Copyright (c) 2024-2026 The NewYorkCoin Core developers
// Licensed under the Apache License, Version 2.0.
// Forked from coinbase/mesh-bitcoin.

package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/coinbase/rosetta-sdk-go/asserter"
	"github.com/coinbase/rosetta-sdk-go/server"
	"github.com/coinbase/rosetta-sdk-go/types"
	"go.uber.org/zap"
	"golang.org/x/sync/errgroup"

	"github.com/NewYorkCoinNYC/mesh-newyorkcoin/configuration"
	"github.com/NewYorkCoinNYC/mesh-newyorkcoin/indexer"
	"github.com/NewYorkCoinNYC/mesh-newyorkcoin/newyorkcoin"
	"github.com/NewYorkCoinNYC/mesh-newyorkcoin/services"
)

const (
	readTimeout = 10 * time.Second
	// writeTimeout allows for addresses with hundreds of thousands of coins.
	writeTimeout    = 2 * time.Minute
	idleTimeout     = 30 * time.Second
	shutdownTimeout = 10 * time.Second
)

func main() {
	logger, err := zap.NewProduction()
	if err != nil {
		fmt.Fprintln(os.Stderr, "cannot start logging:", err)
		os.Exit(1)
	}
	zap.ReplaceGlobals(logger)
	err = run(logger.Sugar())
	if err != nil {
		logger.Error("stopped", zap.Error(err))
	}
	_ = logger.Sync()
	if err != nil {
		os.Exit(1)
	}
}

func run(log *zap.SugaredLogger) error {
	cfg, err := configuration.LoadConfiguration(configuration.DataDirectory)
	if err != nil {
		return fmt.Errorf("configuration: %w", err)
	}
	log.Infow("starting", "configuration", cfg.String())

	signals, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	g, ctx := errgroup.WithContext(signals)

	a, err := asserter.NewServer(newyorkcoin.OperationTypes, services.HistoricalBalanceLookup,
		[]*types.NetworkIdentifier{cfg.Network}, nil, services.MempoolCoins, "")
	if err != nil {
		return err
	}

	handler := services.NewRouter(cfg, nil, nil, a)
	if cfg.Mode == configuration.Online {
		node := newyorkcoin.NewClient(newyorkcoin.LocalhostURL(cfg.RPCPort), cfg.Currency, cfg.Params, cfg.RPCLogin)
		index, err := indexer.Open(indexer.Options{
			Path: cfg.IndexerPath, Params: cfg.Params, Genesis: cfg.GenesisBlockIdentifier.Hash,
			Workers: cfg.IndexWorkers, CacheBytes: int64(cfg.IndexCacheMB) << 20, Logger: log.Named("indexer"),
		}, node)
		if err != nil {
			return err
		}
		defer func() {
			if err := index.Close(); err != nil {
				log.Errorw("closing the index failed", "error", err)
			}
		}()
		if !cfg.ExternalRPC {
			g.Go(func() error { return newyorkcoin.StartDaemon(ctx, cfg.ConfigPath, g) })
		}
		g.Go(func() error { return index.Run(ctx) })
		handler = services.NewRouter(cfg, node, index, a)
	}

	srv := &http.Server{
		Addr:              net.JoinHostPort(cfg.ListenAddress, strconv.Itoa(cfg.Port)),
		Handler:           server.CorsMiddleware(handler),
		ReadHeaderTimeout: readTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleTimeout,
	}
	g.Go(func() error {
		log.Infow("listening", "address", srv.Addr)
		if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	})
	g.Go(func() error {
		<-ctx.Done()
		c, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		return srv.Shutdown(c)
	})

	err = g.Wait()
	if signals.Err() != nil {
		log.Info("stopped by signal")
		return nil
	}
	return err
}
