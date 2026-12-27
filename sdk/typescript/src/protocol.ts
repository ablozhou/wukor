import { TextDecoder } from "node:util";

export const MAX_FRAME = 1 << 20;
export const MAX_PAYLOAD = 256 << 10;

export type JsonValue =
  | null
  | boolean
  | number
  | string
  | JsonValue[]
  | { [key: string]: JsonValue };

export type JsonObject = { [key: string]: JsonValue };

const decoder = new TextDecoder("utf-8", { fatal: true, ignoreBOM: true });

function skipWhitespace(text: string, offset: number): number {
  while (
    text[offset] === " " ||
    text[offset] === "\t" ||
    text[offset] === "\r" ||
    text[offset] === "\n"
  ) {
    offset += 1;
  }
  return offset;
}

function scanString(text: string, offset: number): number {
  if (text[offset] !== '"') {
    throw new Error("invalid JSON string");
  }
  offset += 1;
  while (offset < text.length) {
    const character = text[offset];
    if (character === '"') {
      return offset + 1;
    }
    if (character === "\\") {
      offset += 2;
    } else {
      offset += 1;
    }
  }
  throw new Error("invalid JSON string");
}

function rejectDuplicateKeys(text: string): void {
  function scanValue(start: number): number {
    let offset = skipWhitespace(text, start);
    const character = text[offset];

    if (character === '"') {
      return scanString(text, offset);
    }

    if (character === "{") {
      offset = skipWhitespace(text, offset + 1);
      const keys = new Set<string>();
      if (text[offset] === "}") {
        return offset + 1;
      }
      while (offset < text.length) {
        const keyStart = offset;
        offset = scanString(text, offset);
        const key = JSON.parse(text.slice(keyStart, offset)) as string;
        if (keys.has(key)) {
          throw new Error("duplicate JSON object key");
        }
        keys.add(key);
        offset = skipWhitespace(text, offset);
        if (text[offset] !== ":") {
          return offset;
        }
        offset = skipWhitespace(text, offset + 1);
        offset = scanValue(offset);
        offset = skipWhitespace(text, offset);
        if (text[offset] === "}") {
          return offset + 1;
        }
        if (text[offset] !== ",") {
          return offset;
        }
        offset = skipWhitespace(text, offset + 1);
      }
      return offset;
    }

    if (character === "[") {
      offset = skipWhitespace(text, offset + 1);
      if (text[offset] === "]") {
        return offset + 1;
      }
      while (offset < text.length) {
        offset = scanValue(offset);
        offset = skipWhitespace(text, offset);
        if (text[offset] === "]") {
          return offset + 1;
        }
        if (text[offset] !== ",") {
          return offset;
        }
        offset = skipWhitespace(text, offset + 1);
      }
      return offset;
    }

    while (
      offset < text.length &&
      text[offset] !== "," &&
      text[offset] !== "]" &&
      text[offset] !== "}" &&
      text[offset] !== " " &&
      text[offset] !== "\t" &&
      text[offset] !== "\r" &&
      text[offset] !== "\n"
    ) {
      offset += 1;
    }
    return offset;
  }

  const end = skipWhitespace(text, scanValue(0));
  if (end !== text.length) {
    throw new Error("invalid JSON");
  }
}

export function parseFrame(frame: Buffer): Record<string, unknown> {
  if (
    frame.length === 0 ||
    frame.length > MAX_FRAME ||
    frame[frame.length - 1] !== 0x0a
  ) {
    throw new Error("invalid protocol frame");
  }

  let text: string;
  try {
    text = decoder.decode(frame.subarray(0, frame.length - 1));
    rejectDuplicateKeys(text);
  } catch {
    throw new Error("invalid protocol frame");
  }

  let value: unknown;
  try {
    value = JSON.parse(text);
  } catch {
    throw new Error("invalid protocol frame");
  }
  if (
    value === null ||
    typeof value !== "object" ||
    Array.isArray(value) ||
    typeof (value as Record<string, unknown>).type !== "string"
  ) {
    throw new Error("invalid protocol frame");
  }
  return value as Record<string, unknown>;
}

export async function* readFrames(
  stream: AsyncIterable<Buffer | string>,
): AsyncGenerator<Buffer> {
  let parts: Buffer[] = [];
  let pendingLength = 0;

  for await (const chunk of stream) {
    const data = Buffer.isBuffer(chunk) ? chunk : Buffer.from(chunk, "utf8");
    let start = 0;
    while (start < data.length) {
      const newline = data.indexOf(0x0a, start);
      const end = newline === -1 ? data.length : newline + 1;
      const segment = data.subarray(start, end);
      const length = pendingLength + segment.length;
      if (
        length > MAX_FRAME ||
        (newline === -1 && length >= MAX_FRAME)
      ) {
        throw new Error("oversize protocol frame");
      }
      parts.push(segment);
      pendingLength = length;
      start = end;
      if (newline !== -1) {
        yield Buffer.concat(parts, pendingLength);
        parts = [];
        pendingLength = 0;
      }
    }
  }

  if (pendingLength !== 0) {
    throw new Error("incomplete protocol frame");
  }
}

export function encodeFrame(value: unknown): Buffer {
  let json: string | undefined;
  try {
    json = JSON.stringify(value);
  } catch {
    throw new Error("invalid protocol message");
  }
  if (json === undefined) {
    throw new Error("invalid protocol message");
  }

  const frame = Buffer.from(`${json}\n`, "utf8");
  if (frame.length > MAX_FRAME) {
    throw new Error("oversize protocol frame");
  }
  return frame;
}

export function encodeJsonValue(value: unknown): string {
  const visiting = new Set<object>();

  function validate(candidate: unknown): void {
    if (
      candidate === null ||
      typeof candidate === "string" ||
      typeof candidate === "boolean"
    ) {
      return;
    }
    if (typeof candidate === "number") {
      if (!Number.isFinite(candidate)) {
        throw new Error("invalid JSON value");
      }
      return;
    }
    if (typeof candidate !== "object") {
      throw new Error("invalid JSON value");
    }
    if (visiting.has(candidate)) {
      throw new Error("cyclic JSON value");
    }

    visiting.add(candidate);
    if (Array.isArray(candidate)) {
      for (const item of candidate) {
        validate(item);
      }
    } else {
      const prototype = Object.getPrototypeOf(candidate);
      if (prototype !== Object.prototype && prototype !== null) {
        throw new Error("invalid JSON object");
      }
      for (const item of Object.values(candidate)) {
        validate(item);
      }
    }
    visiting.delete(candidate);
  }

  validate(value);
  const json = JSON.stringify(value);
  if (json === undefined) {
    throw new Error("invalid JSON value");
  }
  return json;
}
