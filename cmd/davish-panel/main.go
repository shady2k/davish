// Command davish-panel serves one Server Panel applet for nocx.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"davish/frontend"
	"davish/internal/app"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 || args[0] != "panel" {
		return errors.New("usage: davish-panel panel --host LABEL --module ID --origin ORIGIN")
	}
	flags := flag.NewFlagSet("davish-panel panel", flag.ContinueOnError)
	host := flags.String("host", "", "bound host label")
	module := flags.String("module", "", "applet to open")
	var origin string
	flags.Func("origin", "trusted embedding origin", func(value string) error {
		if value == "" || origin != "" {
			return errors.New("specify exactly one embedding origin")
		}
		origin = value
		return nil
	})
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 || *host == "" || *module == "" || origin == "" {
		return errors.New("usage: davish-panel panel --host LABEL --module ID --origin ORIGIN")
	}
	dist, err := frontend.PanelAssets()
	if err != nil {
		return err
	}
	token := os.Getenv("DAVISH_PANEL_TOKEN")
	if err := os.Unsetenv("DAVISH_PANEL_TOKEN"); err != nil {
		return errors.New("could not clear the panel launch token")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return app.ServePanel(ctx, app.PanelLaunch{
		Host: *host, Module: *module, Origin: origin,
		Theme:  os.Getenv("DAVISH_PANEL_THEME"),
		Socket: os.Getenv("DAVISH_PANEL_SOCKET"), Token: token,
	}, dist, func(url string) error {
		_, err := fmt.Fprintln(os.Stdout, url)
		return err
	})
}
