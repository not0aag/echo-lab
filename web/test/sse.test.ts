import assert from "node:assert/strict";
import { test } from "node:test";
import { SSEParser, readEvents } from "../src/sse.ts";

test("events split across chunks at every position", () => {
  const stream = "retry: 2000\n\nid: 1\nevent: progress\ndata: {\"a\":1}\n\n: keepalive\n\nid: 2\nevent: done\ndata: x\ndata: y\n\n";
  for (let cut = 0; cut <= stream.length; cut++) {
    const p = new SSEParser();
    const got = [...p.push(stream.slice(0, cut)), ...p.push(stream.slice(cut))];
    assert.deepEqual(got, [
      { id: "1", event: "progress", data: '{"a":1}' },
      { id: "2", event: "done", data: "x\ny" },
    ], `cut at ${cut}`);
    assert.equal(p.retry, 2000);
  }
});

test("CR, LF and CRLF all end lines, even when a CRLF is split", () => {
  const p = new SSEParser();
  const got = [...p.push("data: a\r"), ...p.push("\n\r\ndata: b\r\rdata: c\n\n")];
  assert.deepEqual(got.map((e) => e.data), ["a", "b", "c"]);
});

test("the rules for fields", () => {
  const p = new SSEParser();
  const got = p.push("﻿data\n\nevent: x\n\ndata:no space\nid: bad\0id\n\nid\ndata: after\n\nretry: soon\n\n");
  // A bare "data" line is an empty data field; an event with no data is
  // dropped along with its name; an id with NUL is ignored; an empty id
  // resets the last id; a retry that is not a number is ignored.
  assert.deepEqual(got, [
    { id: "", event: "message", data: "" },
    { id: "", event: "message", data: "no space" },
    { id: "", event: "message", data: "after" },
  ]);
  assert.equal(p.retry, undefined);
});

test("readEvents stops when told to", async () => {
  const text = "data: 1\n\ndata: 2\n\ndata: 3\n\n";
  const bytes = new TextEncoder().encode(text);
  // Split a multi-byte boundary-free stream into one-byte chunks.
  const body = new ReadableStream<Uint8Array>({
    start(c) {
      for (const b of bytes) c.enqueue(new Uint8Array([b]));
      c.close();
    },
  });
  const seen: string[] = [];
  await readEvents(body, (e) => {
    seen.push(e.data);
    return e.data !== "2";
  });
  assert.deepEqual(seen, ["1", "2"]);
});

test("readEvents decodes characters split between chunks", async () => {
  const bytes = new TextEncoder().encode("data: café ↑\n\n");
  const body = new ReadableStream<Uint8Array>({
    start(c) {
      for (const b of bytes) c.enqueue(new Uint8Array([b]));
      c.close();
    },
  });
  const seen: string[] = [];
  await readEvents(body, (e) => void seen.push(e.data));
  assert.deepEqual(seen, ["café ↑"]);
});
