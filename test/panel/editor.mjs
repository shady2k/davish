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
async function openEditor(t, { edit = true } = {}) {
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
  let pendingUpload;
  let expectedTicket;
  let transferred;
  let peer;
  const bridge = unix((socket) => {
    peer = socket;
    const frames = createInterface({ input: socket });
    frames.on("line", async (line) => {
      const { op, id, args, kind, ...hello } = JSON.parse(line);
      const send = (fields) =>
        socket.write(JSON.stringify({ op, id, ...fields }) + "\n");
      if (op === "hello") {
        assert.equal(hello.version, "davish-panel-v5");
        assert.equal(hello.token === token, true, "unexpected launch token");
        send({ version: hello.version, hostKind: "local" });
        return;
      }

      const old = await current();
      const info = metadata(old);
      switch (op) {
        case "stream.open":
          assert.equal(args.path, file);
          if (kind === "file.download") {
            expectedTicket = randomBytes(32).toString("hex");
            send({ value: { ticket: expectedTicket } });
          } else {
            assert.equal(kind, "file.upload");
            pendingUpload = { id, size: args.size, chunks: [], accepted: 0 };
            send({ accepted: 0 });
          }
          break;
        case "stream.write": {
          assert.equal(args.stream, pendingUpload.id);
          const data = Buffer.from(args.data, "base64");
          assert.ok(data.length <= 32 * 1024);
          pendingUpload.chunks.push(data);
          pendingUpload.accepted += data.length;
          send({ accepted: pendingUpload.accepted });
          break;
        }
        case "stream.finish":
          assert.equal(args.stream, pendingUpload.id);
          assert.equal(pendingUpload.accepted, pendingUpload.size);
          transferred = Buffer.concat(pendingUpload.chunks);
          await writeFile(file, transferred);
          send({ accepted: pendingUpload.accepted });
          break;
        case "stream.cancel":
          if (pendingUpload?.id === id) pendingUpload = undefined;
          break;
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
      `<iframe src="${panelURL}" width="1100" height="700"></iframe>
       <script>
         const frame = document.querySelector('iframe');
         const origin = new URL(frame.src).origin;
         window.addEventListener('message', (event) => {
           if (event.source !== frame.contentWindow || event.origin !== origin ||
               event.data?.type !== 'davish.panel.save-download') return;
           window.preparedDownload = event.data;
           window.cancelPreparedDownload = () => frame.contentWindow.postMessage(
             { type: 'davish.panel.download-result', outcome: 'cancelled' }, origin);
         });
       </script>`,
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
  const row = frame.getByRole("option", { name: /config.txt/ });
  if (!edit) {
    await row.click();
    return {
      frame,
      page,
      expectedTicket: () => expectedTicket,
      receivedUpload: () => transferred,
    };
  }
  await row.dblclick();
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

test("embedded Files hands a download ticket to its parent and handles cancellation", async (t) => {
  const { frame, page, expectedTicket } = await openEditor(t, { edit: false });
  const gets = [];
  page.on("request", (request) => {
    if (request.method() === "GET") gets.push(request.url());
  });
  const download = frame.getByRole("button", { name: "Download", exact: true });
  await download.click();
  await page.waitForFunction(() => window.preparedDownload?.ticket);
  assert.deepEqual(await page.evaluate(() => window.preparedDownload), {
    type: "davish.panel.save-download",
    ticket: expectedTicket(),
  });
  const progress = frame.getByRole("status").filter({ hasText: /Downloading/ });
  await progress.waitFor();
  assert.equal(await download.isDisabled(), true);
  await page.evaluate(() => window.cancelPreparedDownload());
  await progress.waitFor({ state: "hidden" });
  await download.click({ trial: true });
  assert.deepEqual(gets, [], "the frame must leave fetching to the parent");
});

test(
  "embedded Files streams an upload above 1 MiB",
  { timeout: 30000 },
  async (t) => {
    const { frame, page, receivedUpload } = await openEditor(t, {
      edit: false,
    });
    const bytes = Buffer.alloc(1536 * 1024, 97);
    const picker = page.waitForEvent("filechooser");
    await frame.getByRole("button", { name: "Upload" }).click();
    const input = await picker;
    const upload = page.waitForResponse((response) =>
      response.url().endsWith("/FilesUpload"),
    );
    await input.setFiles({
      name: "config.txt",
      mimeType: "text/plain",
      buffer: bytes,
    });
    const response = await upload;
    assert.equal(response.ok(), true);
    const updates = (await response.text())
      .trim()
      .split("\n")
      .map((line) => JSON.parse(line));
    assert.ok(
      updates.some(
        (update) => update.accepted > 0 && update.accepted < bytes.length,
      ),
    );
    assert.deepEqual(updates.at(-1), { done: true });
    assert.equal(receivedUpload().length, bytes.length);
    assert.equal(version(receivedUpload()), version(bytes));
  },
);
