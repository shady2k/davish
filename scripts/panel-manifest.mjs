#!/usr/bin/env node
// Writes the manifest nocx verifies before it runs the panel component.
//
// The shape is owned by nocx: internal/update/manifest.go declares the
// document and internal/update/component.go declares what a launchable
// component is (one executable, format "binary"). This producer mirrors those
// fields and nothing else — a field nocx does not read is a field nobody
// maintains. The protocol string and the version are checked against nocx's
// rules here, so a manifest that could never be accepted fails at release time
// instead of at the first person who presses "Download".
//
// Usage:
//   node scripts/panel-manifest.mjs --version VER --tag panel-vVER \
//        --dist DIR --out manifest.json
//
// Every artifact is named `davish-<os>-<arch>` inside DIR and is published at
// `releases/download/<tag>/<name>`. The tag only names the version: GitHub lets
// the bytes behind it be replaced, so what protects the download is the sha256
// recorded here, inside the document that gets signed — the consumer checks it
// before the component runs, and again before every launch.

import { createHash } from 'node:crypto'
import { readdirSync, readFileSync, statSync, writeFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'

const REPOSITORY = 'shady2k/davish'
const REPOSITORY_ROOT = dirname(dirname(fileURLToPath(import.meta.url)))

// The wire identifier is the binary's own constant, read from the Go source the
// build compiles: `davish-panel-v3` and `davish-panel-v4` mean different
// contracts, and a manifest that names one while the binary speaks the other is
// the one mistake the pair check cannot catch — nocx refuses it correctly, and
// the person who pressed "Download" gets a panel that never opens. Repeating the
// string here would be a second owner, and the two would drift exactly when a
// release is in a hurry.
function componentProtocol() {
  const source = readFileSync(join(REPOSITORY_ROOT, 'internal/panel/bridge.go'), 'utf8')
  const match = /bridgeVersion\s*=\s*"([^"]+)"/.exec(source)
  if (!match) {
    throw new Error('internal/panel/bridge.go no longer declares bridgeVersion; the manifest is built from it')
  }
  return match[1]
}

// The platforms nocx ships the panel for, in the order the manifest lists them:
// a universal macOS binary, which serves both Apple architectures, and the
// Linux build nocx packages (its AppImage is amd64). A binary the directory
// does not carry is a build that did not happen, so publishing refuses rather
// than shipping a channel with a hole in it.
const TARGETS = [
  { name: 'davish-darwin-universal', os: 'darwin', arch: 'universal' },
  { name: 'davish-linux-amd64', os: 'linux', arch: 'amd64' },
]

function argument(name) {
  const index = process.argv.indexOf(name)
  if (index === -1 || index + 1 >= process.argv.length) {
    throw new Error(`missing ${name}`)
  }
  return process.argv[index + 1]
}

function main() {
  const version = argument('--version')
  const tag = argument('--tag')
  const dist = argument('--dist')
  const out = argument('--out')

  // nocx names a cache directory after the version, so it must be a plain
  // name: no slashes, no traversal, and it may not begin with a dot.
  if (!/^[0-9A-Za-z][0-9A-Za-z._+-]*$/.test(version)) {
    throw new Error(`version ${JSON.stringify(version)} is not one nocx can name a directory with`)
  }
  if (tag !== `panel-v${version}`) {
    throw new Error(`tag ${tag} does not match version ${version}`)
  }

  const present = new Set(readdirSync(dist))
  const artifacts = TARGETS.map((target) => {
    if (!present.has(target.name)) {
      throw new Error(`${target.name} is missing from ${dist}`)
    }
    const path = join(dist, target.name)
    const body = readFileSync(path)
    if (body.length === 0) {
      throw new Error(`${target.name} is empty`)
    }
    const mode = statSync(path).mode
    if ((mode & 0o111) === 0) {
      throw new Error(`${target.name} is not executable; nocx launches it`)
    }
    return {
      os: target.os,
      arch: target.arch,
      format: 'binary',
      url: `https://github.com/${REPOSITORY}/releases/download/${tag}/${target.name}`,
      sha256: createHash('sha256').update(body).digest('hex'),
      size: body.length,
    }
  })

  const manifest = {
    componentProtocol: componentProtocol(),
    version,
    released: new Date().toISOString().replace(/\.\d{3}Z$/, 'Z'),
    notesUrl: `https://github.com/${REPOSITORY}/releases/tag/${tag}`,
    artifacts,
  }
  writeFileSync(out, `${JSON.stringify(manifest, null, 2)}\n`)
  console.log(`${out}: ${version}, ${artifacts.length} artifacts`)
}

main()
