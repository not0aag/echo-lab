// A reader for server-sent events over fetch. EventSource would do in a
// browser, but it cannot be aborted per request, gives no status code on
// failure, and does not exist in Node, where the tests run.

export interface SSEEvent {
  id: string;
  event: string;
  data: string;
}

/**
 * Parses an event stream as it arrives, following the HTML spec's rules:
 * lines end in LF, CR or CRLF; a blank line ends an event; lines starting
 * with a colon are comments; "data" lines are joined with LF; an event with
 * no data is dropped; an id containing NUL is ignored.
 */
export class SSEParser {
  private buf = "";
  private data: string[] = [];
  private event = "";
  private lastID = "";
  private sawCR = false;
  private started = false;

  /** retry is the reconnection delay the stream last asked for, in ms. */
  retry: number | undefined;

  /** Feeds a chunk of text and returns the events it completed. */
  push(chunk: string): SSEEvent[] {
    if (!this.started) {
      this.started = true;
      if (chunk.startsWith("﻿")) chunk = chunk.slice(1);
    }
    // A CR at the end of the last chunk may be half of a CRLF.
    if (this.sawCR && chunk.startsWith("\n")) chunk = chunk.slice(1);
    this.sawCR = chunk.endsWith("\r");
    this.buf += chunk;
    const out: SSEEvent[] = [];
    const lines = this.buf.split(/\r\n|\r|\n/);
    this.buf = lines.pop() ?? "";
    for (const line of lines) {
      const ev = this.line(line);
      if (ev) out.push(ev);
    }
    return out;
  }

  private line(line: string): SSEEvent | undefined {
    if (line === "") {
      if (this.data.length === 0) {
        this.event = "";
        return undefined;
      }
      const ev = { id: this.lastID, event: this.event || "message", data: this.data.join("\n") };
      this.data = [];
      this.event = "";
      return ev;
    }
    if (line.startsWith(":")) return undefined;
    const colon = line.indexOf(":");
    const field = colon < 0 ? line : line.slice(0, colon);
    let value = colon < 0 ? "" : line.slice(colon + 1);
    if (value.startsWith(" ")) value = value.slice(1);
    switch (field) {
      case "data":
        this.data.push(value);
        break;
      case "event":
        this.event = value;
        break;
      case "id":
        if (!value.includes("\0")) this.lastID = value;
        break;
      case "retry":
        if (/^\d+$/.test(value)) this.retry = Number(value);
        break;
    }
    return undefined;
  }
}

/**
 * Reads the events of a fetch response body, calling onEvent for each,
 * until the stream ends or onEvent returns false.
 */
export async function readEvents(body: ReadableStream<Uint8Array>, onEvent: (e: SSEEvent) => boolean | void): Promise<void> {
  const parser = new SSEParser();
  const text = new TextDecoder();
  const reader = body.getReader();
  try {
    for (;;) {
      const { value, done } = await reader.read();
      if (done) return;
      for (const ev of parser.push(text.decode(value, { stream: true }))) {
        if (onEvent(ev) === false) return;
      }
    }
  } finally {
    await reader.cancel().catch(() => {});
  }
}
