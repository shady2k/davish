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
	theme := flags.String("theme", "", "initial launcher theme (light or dark)")
	var origin string
	var originSet bool
	flags.Func("origin", "trusted embedding origin", func(value string) error {
		if originSet {
			return errors.New("specify one embedding origin")
		}
		origin = value
		return nil
	})
	if err := flags.Parse(args); err != nil || flags.NArg() != 0 {
		return errors.New("usage: davish panel --host LABEL --module ID --origin ORIGIN [--theme light|dark]")
	}
	socket := os.Getenv("DAVISH_PANEL_SOCKET")
	token := os.Getenv("DAVISH_PANEL_TOKEN")
	if err := os.Unsetenv("DAVISH_PANEL_TOKEN"); err != nil {
		return errors.New("could not clear the panel launch token")
	}
	dist, err := fs.Sub(assets, "frontend/dist/panel")
	if err != nil {
		return errors.New("could not load panel assets")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return panel.Serve(ctx, *host, *module, origin, *theme, socket, token, dist, func(url string) error {
		_, err := fmt.Fprintln(os.Stdout, url)
		return err
	})
}
