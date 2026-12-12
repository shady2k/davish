//go:build panel

package main

import (
	"embed"
	"log"
	"os"
)

//go:embed all:frontend/dist/panel
var panelAssets embed.FS

func main() {
	if len(os.Args) < 2 || os.Args[1] != "panel" {
		log.Fatal("usage: davish panel --host LABEL --module ID --origin ORIGIN")
	}
	if err := runPanel(os.Args[2:]); err != nil {
		log.Fatal(err)
	}
}
