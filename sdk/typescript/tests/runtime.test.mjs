import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { once } from "node:events";
import { createInterface } from "node:readline";
import { fileURLToPath } from "node:url";
import { test } from "node:test";
import { serve } from "../src/index.ts";

const workerPath = fileURLToPath(new URL("./worker.mjs", import.meta.url));

async function startWorker() {
  const child = spawn(
    process.execPath,
    ["--experimental-strip-types", workerPath],
    { stdio: ["pipe", "pipe", "pipe"] },
  );
  const lines = createInterface({ input: child.stdout });
  const output = lines[Symbol.asyncIterator]();
  let stderr = "";
  child.stderr.setEncoding("utf8");
  child.stderr.on("data", (chunk) => {
    stderr += chunk;
  });
  return {
    child,
    output,
    get stderr() {
      return stderr;
    },
  };
}

function send(child, message) {
  child.stdin.write(`${JSON.stringify(message)}\n`);
}

async function receive(worker) {
  const line = await worker.output.next();
  assert.equal(line.done, false, `worker exited unexpectedly: ${worker.stderr}`);
  return JSON.parse(line.value);
}

async function handshake(worker) {
  send(worker.child, {
    type: "hello",
    wire: 1,
    session: "test-session",
    instance: "/test",
    generation: 3,
  });
  assert.deepEqual(await receive(worker), {
    type: "ready",
    wire: 1,
    plugin: "example.test-ts",
    release: "1.0.0",
    session: "test-session",
    generation: 3,
    provides: ["test.echo.v1", "test.large.v1", "test.wait.v1"],
  });
  send(worker.child, { type: "configure", settings: { prefix: "✓" } });
  assert.deepEqual(await receive(worker), { type: "configured" });
}

test("rejects invalid capabilities before the handshake", async () => {
  for (const name of ["echo@1", "echo", ".v1", "echoXv1", "echo.v0", "echo.v01", "echo.v1.0", "echo.v1\n"]) {
    await assert.rejects(serve("demo", "1.0.0", { [name]: () => null }), /invalid capability/);
  }
});

test("handshakes, handles JSON calls, cancels, and stops", async () => {
  const worker = await startWorker();
  try {
    await handshake(worker);

    send(worker.child, {
      type: "call",
      id: "echo-1",
      capability: "test.echo.v1",
      timeout_ms: 1000,
      input: { text: "中文\n" },
    });
    assert.deepEqual(await receive(worker), {
      type: "result",
      id: "echo-1",
      code: "OK",
      output: { input: { text: "中文\n" }, prefix: "✓" },
    });

    send(worker.child, {
      type: "call",
      id: "wait-1",
      capability: "test.wait.v1",
      timeout_ms: 5000,
      input: null,
    });
    send(worker.child, { type: "cancel", id: "wait-1" });
    assert.deepEqual(await receive(worker), {
      type: "result",
      id: "wait-1",
      code: "CANCELED",
    });

    send(worker.child, {
      type: "call",
      id: "wait-timeout",
      capability: "test.wait.v1",
      timeout_ms: 20,
      input: null,
    });
    assert.deepEqual(await receive(worker), {
      type: "result",
      id: "wait-timeout",
      code: "CANCELED",
    });

    send(worker.child, {
      type: "call",
      id: "large-1",
      capability: "test.large.v1",
      timeout_ms: 1000,
      input: null,
    });
    assert.deepEqual(await receive(worker), {
      type: "result",
      id: "large-1",
      code: "EXECUTION",
    });

    send(worker.child, { type: "stop" });
    assert.deepEqual(await receive(worker), { type: "stopped" });
    worker.child.stdin.end();
    const [code] = await once(worker.child, "close");
    assert.equal(code, 0, worker.stderr);
  } finally {
    worker.child.kill();
  }
});

test("rejects duplicate object keys and invalid UTF-8 frames", async () => {
  for (const frame of [
    Buffer.from('{"type":"hello","type":"hello","wire":1,"session":"s","generation":1}\n'),
    Buffer.from('\uFEFF{"type":"hello","wire":1,"session":"s","generation":1}\n'),
    Buffer.concat([
      Buffer.from('{"type":"hello","wire":1,"session":"'),
      Buffer.from([0xff]),
      Buffer.from('","generation":1}\n'),
    ]),
  ]) {
    const worker = await startWorker();
    worker.child.stdin.write(frame);
    worker.child.stdin.end();
    const [code] = await once(worker.child, "close");
    assert.notEqual(code, 0);
  }
});
