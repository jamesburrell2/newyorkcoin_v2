// Copyright (c) 2024-2026 The NewYorkCoin Core developers
// Licensed under the Apache License, Version 2.0.
// Forked from coinbase/mesh-bitcoin.

package newyorkcoin

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"strings"

	"golang.org/x/sync/errgroup"
)

const (
	daemonLogger       = "nycd"
	daemonStdErrLogger = "nycd stderr"
)

func logPipe(ctx context.Context, pipe io.ReadCloser, identifier string) error {
	reader := bufio.NewReader(pipe)
	for {
		str, err := reader.ReadString('\n')
		if err != nil {
			log.Printf("[%s] closing logger: %v", identifier, err)
			return err
		}
		message := strings.ReplaceAll(str, "\n", "")
		messages := strings.SplitAfterN(message, " ", 2)
		if len(messages) > 1 {
			message = messages[1]
		}
		if identifier == daemonLogger {
			log.Printf("[%s] %s", identifier, message)
		} else {
			log.Printf("[%s] WARN: %s", identifier, message)
		}
	}
}

// StartDaemon starts the NYC daemon (nycd) in another goroutine
// and logs the results to the console.
func StartDaemon(ctx context.Context, configPath string, g *errgroup.Group) error {
	log.Printf("[nycd] starting daemon with config %s", configPath)

	cmd := exec.Command(
		"/app/nycd",
		fmt.Sprintf("--conf=%s", configPath),
	) // #nosec G204

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}

	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}

	g.Go(func() error {
		return logPipe(ctx, stdout, daemonLogger)
	})

	g.Go(func() error {
		return logPipe(ctx, stderr, daemonStdErrLogger)
	})

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("%w: unable to start nycd", err)
	}

	g.Go(func() error {
		<-ctx.Done()
		log.Println("[nycd] sending interrupt to daemon")
		return cmd.Process.Signal(os.Interrupt)
	})

	return cmd.Wait()
}
