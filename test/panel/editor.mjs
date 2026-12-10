import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { createHash, randomBytes } from "node:crypto";
import { once } from "node:events";
import { chmod, mkdtemp, readFile, rm, writeFile } from "node:fs/promises";
import { createServer as http } from "node:http";
import { createServer as unix } from "node:net";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { createInterface } from "node:readline";
import { after, before, test } from "node:test";
import { chromium } from "playwright";

const hostID = "Panel test host";
const binary = resolve(process.env.DAVISH_PANEL_BINARY ?? "./build/bin/davish");
const timeout = 5000;
const version = (content) => createHash("sha256").update(content).digest("hex");
let browser;

before(async () => {
  browser = await chromium.launch();
});
after(() => browser?.close());

// The test launcher holds only file.write for approval. Reads and commits
// access a disposable file through the same wire frames as a panel launch.
async function openEditor(t) {
  const directory = await mkdtemp(join(tmpdir(), "davish-editor-"));
  t.after(() => rm(directory, { recursive: true, force: true }));
  const socketPath = join(directory, "bridge.sock");
  const token = randomBytes(32).toString("hex");
  const file = join(directory, "config.txt");
  await writeFile(file, "original");

  const current = () => readFile(file, "utf8");
  const metadata = (content) => ({
    path: file,
    mode: 0o100644,
    uid: 0,
    gid: 0,
    size: Buffer.byteLength(content),
    modTime: 0,
  });

  let nextWrite;
  let peer;
  const bridge = unix((socket) => {
    peer = socket;
    const frames = createInterface({ input: socket });
    frames.on("line", async (line) => {
      const { op, id, args, ...hello } = JSON.parse(line);
      const send = (fields) =>
        socket.write(JSON.stringify({ op, id, ...fields }) + "\n");
      if (op === "hello") {
        assert.equal(hello.version, "davish-panel-v4");
        assert.equal(hello.token === token, true, "unexpected launch token");
        send({ version: hello.version, hostKind: "local" });
        return;
      }

      const old = await current();
      const info = metadata(old);
      switch (op) {
        case "file.home":
          send({ value: directory });
          break;
        case "file.list":
          assert.equal(args.path, directory);
          send({ value: [{ ...info, linkTarget: "", targetIsDir: false }] });
          break;
        case "file.access":
        case "file.stat":
        case "file.lstat":
        case "file.read":
        case "file.write": {
          assert.equal(args.path, file);
          if (op === "file.access") send({ value: true });
          else if (op === "file.stat" || op === "file.lstat")
            send({ value: info });
          else if (op === "file.read") {
            const bytes = Buffer.from(old).subarray(
              args.offset,
              args.offset + args.length,
            );
            send({
              value: {
                file: info,
                version: version(old),
                data: bytes.toString("base64"),
              },
            });
          } else if (args.expect !== version(old))
            send({ error: "version_conflict" });
          else {
            assert.ok(nextWrite, "unexpected write");
            nextWrite(async (approve) => {
              if (!approve) send({ error: "policy_denied" });
              else if (args.expect !== version(await current()))
                send({ error: "version_conflict" });
              else {
                const content = Buffer.from(args.data, "base64").toString(
                  "utf8",
                );
                await writeFile(file, content);
                send({
                  value: {
                    file: metadata(content),
                    version: version(content),
                    backup: "",
                  },
                });
              }
            });
            nextWrite = undefined;
          }
          break;
        }
        default:
          assert.fail("unexpected panel operation: " + op);
      }
    });
  });
  await once(bridge.listen(socketPath), "listening");
  t.after(() => {
    peer?.destroy();
    bridge.close();
  });
  await chmod(socketPath, 0o600);

  let panelURL;
  const host = http((_request, response) => {
    response.setHeader("Content-Type", "text/html");
    response.end(
      `<iframe src="${panelURL}" width="1100" height="700"></iframe>`,
    );
  });
  await once(host.listen(0, "127.0.0.1"), "listening");
  t.after(() => host.close());
  const origin = "http://127.0.0.1:" + host.address().port;
  const child = spawn(
    binary,
    ["panel", "--host", hostID, "--module", "files", "--origin", origin],
    {
      env: {
        ...process.env,
        DAVISH_PANEL_SOCKET: socketPath,
        DAVISH_PANEL_TOKEN: token,
      },
      stdio: ["ignore", "pipe", "inherit"],
    },
  );
  t.after(() => child.kill());
  const ready = createInterface({ input: child.stdout });
  panelURL = await Promise.race([
    once(ready, "line").then(([url]) => url),
    once(child, "exit").then(([code]) =>
      assert.fail("panel exited with " + code),
    ),
  ]);

  const page = await browser.newPage({ locale: "en-US" });
  t.after(() => page.close());
  page.setDefaultTimeout(timeout);
  await page.goto(origin);
  const frame = page.frameLocator("iframe");
  await frame.getByRole("option", { name: /config.txt/ }).dblclick();
  const editor = frame.locator(".cm-content");
  await editor.getByText("original", { exact: true }).waitFor();
  await editor.press("Control+End");
  await editor.press("a");
  return {
    editor,
    frame,
    current,
    changeOnHost: (content) => writeFile(file, content),
    async startWrite(action = () => editor.press("Control+s")) {
      const waiting = Promise.withResolvers();
      nextWrite = waiting.resolve;
      const timer = setTimeout(
        () =>
          waiting.reject(new Error("host did not receive a versioned write")),
        timeout,
      );
      try {
        const [, approve] = await Promise.all([action(), waiting.promise]);
        return approve;
      } finally {
        clearTimeout(timer);
      }
    },
  };
}

test(
  "edits typed during Save remain unsaved and can be saved next",
  { timeout: 30000 },
  async (t) => {
    const { editor, frame, current, startWrite } = await openEditor(t);
    const approve = await startWrite();
    await editor.press("x");
    const saveReply = editor
      .page()
      .waitForResponse((r) => r.url().endsWith("/FilesSave"));
    await approve(true);
    await (await saveReply).finished();
    assert.equal(await current(), "originala");
    await frame.getByRole("button", { name: "Close config.txt" }).click();
    const dialog = frame.getByRole("dialog", { name: /Save changes to/ });
    await dialog.getByRole("button", { name: "Cancel" }).click();
    await (
      await startWrite()
    )(true);
    await frame.getByText("Saved", { exact: true }).waitFor();
    assert.equal(await current(), "originalax");
  },
);

test(
  "a declined Save leaves the editor writable for a retry",
  { timeout: 30000 },
  async (t) => {
    const { frame, current, startWrite } = await openEditor(t);
    await (
      await startWrite()
    )(false);
    await frame.getByText(/Not saved:/).waitFor();
    assert.equal(await current(), "original");
    await (
      await startWrite()
    )(true);
    await frame.getByText("Saved", { exact: true }).waitFor();
    assert.equal(await current(), "originala");
  },
);

test(
  "Overwrite uses a fresh version and detects another host change before commit",
  { timeout: 30000 },
  async (t) => {
    const { editor, frame, current, changeOnHost, startWrite } =
      await openEditor(t);
    const conflict = frame.getByRole("dialog", {
      name: /changed on the server/,
    });
    const overwrite = () =>
      conflict.getByRole("button", { name: "Overwrite" }).click();
    await changeOnHost("external first edit");
    await editor.press("Control+s");
    await conflict.waitFor();
    const approve = await startWrite(overwrite);
    await changeOnHost("external second edit");
    await approve(true);
    await conflict.waitFor();
    assert.equal(await current(), "external second edit");
    await (
      await startWrite(overwrite)
    )(true);
    await frame.getByText("Saved", { exact: true }).waitFor();
    assert.equal(await current(), "originala");
  },
);
