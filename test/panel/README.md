# Embedded editor browser tests

Build the desktop binary with its panel assets (Linux with WebKitGTK 4.1 shown).
Run from the repository root with Node 26.

```sh
npm ci --prefix frontend
npm run build --prefix frontend
go build -tags webkit2_41 -o build/bin/davish .
npm install --prefix test/panel --no-save --no-package-lock playwright
test/panel/node_modules/.bin/playwright install chromium
node --test test/panel/editor.mjs
```

To compare revisions, build each binary from its own checkout, then set
`DAVISH_PANEL_BINARY` to its path when running the same tests. The tests use
Chromium, the built panel and a local test launcher with a disposable file.
