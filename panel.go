package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"syscall"

	"davish/internal/panel"
)

func runPanel(args []string) error {
	flags := flag.NewFlagSet("panel", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	host := flags.String("host", "", "fixed host label")
	module := flags.String("module", "", "module to open")
	var origin string
	var originSet bool
	flags.Func("origin", "trusted embedding origin", func(value string) error {
		if originSet {
			return errors.New("specify one embedding origin")
		}
		originSet = true
		origin = value
		return nil
	})
	if err := flags.Parse(args); err != nil || flags.NArg() != 0 || !originSet {
		return errors.New("usage: davish panel --host HOST --module services --origin ORIGIN")
	}
	socket := os.Getenv("DAVISH_PANEL_SOCKET")
	token := os.Getenv("DAVISH_PANEL_TOKEN")
	if err := os.Unsetenv("DAVISH_PANEL_TOKEN"); err != nil {
		return errors.New("could not clear the panel launch token")
	}
	dist, err := fs.Sub(assets, "frontend/dist")
	if err != nil {
		return errors.New("could not load panel assets")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return panel.ServeBridge(ctx, *host, *module, origin, socket, token, dist, func(url string) error {
		_, err := fmt.Fprintln(os.Stdout, url)
		return err
	})
}
