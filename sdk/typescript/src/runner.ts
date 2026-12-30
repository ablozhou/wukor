import { stdin, stdout } from "node:process";
import {
  encodeFrame,
  encodeJsonValue,
  MAX_PAYLOAD,
  parseFrame,
  readFrames,
  type JsonObject,
  type JsonValue,
} from "./protocol.ts";

export type Handler = (
  input: JsonValue,
  settings: JsonObject,
  signal: AbortSignal,
) => JsonValue | Promise<JsonValue>;

export type Configure = (
  settings: JsonObject,
) => JsonObject | Promise<JsonObject>;

const MAX_TIMER_DELAY = 2_147_483_647;
const CAPABILITY = /^[a-zA-Z0-9_][a-zA-Z0-9_.-]*\.v[1-9][0-9]*$/;

function isJsonObject(value: unknown): value is JsonObject {
  return value !== null && typeof value === "object" && !Array.isArray(value);
}

function requireString(value: unknown, field: string): string {
  if (typeof value !== "string" || value.length === 0) {
    throw new Error(`invalid ${field}`);
  }
  return value;
}

function requirePositiveInteger(value: unknown, field: string): number {
  if (!Number.isSafeInteger(value) || (value as number) <= 0) {
    throw new Error(`invalid ${field}`);
  }
  return value as number;
}

async function nextFrame(
  frames: AsyncIterator<Buffer>,
): Promise<Record<string, unknown>> {
  const next = await frames.next();
  if (next.done) {
    throw new Error("unexpected end of protocol stream");
  }
  return parseFrame(next.value);
}

export async function serve(
  pluginId: string,
  release: string,
  handlers: Record<string, Handler>,
  configure?: Configure,
): Promise<void> {
  requireString(pluginId, "plugin ID");
  requireString(release, "plugin release");
  if (
    handlers === null ||
    typeof handlers !== "object" ||
    Object.values(handlers).some((handler) => typeof handler !== "function")
  ) {
    throw new Error("handlers must be an object of functions");
  }

  const capabilities = Object.keys(handlers).sort();
  for (const name of capabilities) {
    if (!CAPABILITY.test(name)) {
      throw new Error(`invalid capability ${name}, expected name.v1`);
    }
  }
  const frames = readFrames(stdin)[Symbol.asyncIterator]();
  const hello = await nextFrame(frames);
  const session = requireString(hello.session, "session");
  const generation = requirePositiveInteger(hello.generation, "generation");
  if (hello.type !== "hello" || hello.wire !== 1) {
    throw new Error("incompatible protocol handshake");
  }

  let outputTail = Promise.resolve();
  function send(message: object): Promise<void> {
    const write = outputTail.then(
      () =>
        new Promise<void>((resolve, reject) => {
          const frame = encodeFrame(message);
          stdout.write(frame, (error?: Error | null) => {
            if (error) {
              reject(error);
            } else {
              resolve();
            }
          });
        }),
    );
    outputTail = write;
    return write;
  }

  await send({
    type: "ready",
    wire: 1,
    plugin: pluginId,
    release,
    session,
    generation,
    provides: capabilities,
  });

  const configuration = await nextFrame(frames);
  if (configuration.type !== "configure" || !isJsonObject(configuration.settings)) {
    throw new Error("expected plugin settings");
  }
  const settings = configure
    ? await configure(configuration.settings)
    : configuration.settings;
  if (!isJsonObject(settings)) {
    throw new Error("configure must return an object");
  }
  encodeJsonValue(settings);
  await send({ type: "configured" });

  let active:
    | {
        id: string;
        controller: AbortController;
      }
    | undefined;
  let closing = false;
  let rejectFatal: (error: unknown) => void = () => {};
  const fatal = new Promise<never>((_resolve, reject) => {
    rejectFatal = reject;
  });

  while (!closing) {
    const next = await Promise.race([frames.next(), fatal]);
    if (next.done) {
      closing = true;
      active?.controller.abort();
      break;
    }

    const message = parseFrame(next.value);
    if (message.type === "cancel") {
      const id = requireString(message.id, "request ID");
      if (active?.id === id) {
        active.controller.abort();
      }
      continue;
    }
    if (message.type === "stop") {
      closing = true;
      active?.controller.abort();
      await send({ type: "stopped" });
      break;
    }
    if (message.type !== "call" || active !== undefined) {
      throw new Error("unexpected protocol message");
    }

    const id = requireString(message.id, "request ID");
    const capability = requireString(message.capability, "capability");
    const timeoutMs = requirePositiveInteger(message.timeout_ms, "timeout");
    if (!Object.prototype.hasOwnProperty.call(message, "input")) {
      throw new Error("missing call input");
    }
    const input = message.input as JsonValue;
    if (Buffer.byteLength(encodeJsonValue(input), "utf8") > MAX_PAYLOAD) {
      throw new Error("oversize call input");
    }

    const controller = new AbortController();
    const current = { id, controller };
    active = current;
    let remaining = timeoutMs;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const armTimeout = (): void => {
      const delay = Math.min(remaining, MAX_TIMER_DELAY);
      timer = setTimeout(() => {
        remaining -= delay;
        if (remaining <= 0) {
          controller.abort();
        } else {
          armTimeout();
        }
      }, delay);
    };
    armTimeout();

    const task = (async () => {
      let reply: Record<string, unknown>;
      try {
        const handler = Object.prototype.hasOwnProperty.call(handlers, capability)
          ? handlers[capability]
          : undefined;
        if (!handler) {
          throw new Error("unknown capability");
        }
        const output = await handler(input, settings, controller.signal);
        if (controller.signal.aborted) {
          reply = { type: "result", id, code: "CANCELED" };
        } else {
          const outputJson = encodeJsonValue(output);
          if (Buffer.byteLength(outputJson, "utf8") > MAX_PAYLOAD) {
            reply = { type: "result", id, code: "EXECUTION" };
          } else {
            reply = {
              type: "result",
              id,
              code: "OK",
              output: JSON.parse(outputJson) as JsonValue,
            };
          }
        }
      } catch {
        reply = { type: "result", id, code: "EXECUTION" };
      } finally {
        if (timer !== undefined) {
          clearTimeout(timer);
        }
      }

      if (!closing && active === current) {
        await send(reply);
        active = undefined;
      }
    })();
    void task.catch((error: unknown) => {
      if (!closing) {
        rejectFatal(error);
      }
    });
  }

  await outputTail;
}
