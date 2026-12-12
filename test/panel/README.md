# Embedded editor browser tests

Build the panel binary (Linux shown).
Run from the repository root with Node 26.

```sh
make frontend-install panel-linux
npm install --prefix test/panel --no-save --no-package-lock playwright
test/panel/node_modules/.bin/playwright install chromium
DAVISH_PANEL_BINARY=build/bin/davish-linux-amd64 node --test test/panel/editor.mjs
```

To compare revisions, build each binary from its own checkout, then set
`DAVISH_PANEL_BINARY` to its path when running the same tests. The tests use
Chromium, the built panel and a local test launcher with a disposable file.
