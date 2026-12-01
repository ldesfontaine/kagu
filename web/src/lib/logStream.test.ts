import { expect, test } from "vitest";

import { openLogStream, type LogStreamSource } from "./logStream";

// Un EventSource sans navigateur : abortedByTheBrowser fait ce que fait le
// navigateur qui quitte la page, une erreur sur un flux resté ouvert.
class FakeSource implements LogStreamSource {
  closed = false;
  onerror: ((event: Event) => void) | null = null;
  private listeners = new Map<string, (event: MessageEvent<string>) => void>();
  addEventListener(type: string, listener: (event: MessageEvent<string>) => void) {
    this.listeners.set(type, listener);
  }
  close() {
    this.closed = true;
  }
  emit(type: string, data: string) {
    this.listeners.get(type)?.(new MessageEvent(type, { data }));
  }
  abortedByTheBrowser() {
    if (!this.closed) {
      this.onerror?.(new Event("error"));
    }
  }
}

function watch() {
  const source = new FakeSource();
  const page = new EventTarget();
  const seen: string[] = [];
  openLogStream(() => source, page, {
    line: (line) => seen.push(`line ${line.text}`),
    end: (payload) => seen.push(`end ${payload.error ?? ""}`),
    broken: () => seen.push("broken"),
  });
  return { source, page, seen };
}

test("leaving the page closes the stream: the browser's cut is not a failure", () => {
  const { source, page, seen } = watch();
  page.dispatchEvent(new Event("pagehide"));
  source.abortedByTheBrowser();
  expect(source.closed).toBe(true);
  expect(seen).toEqual([]);
});

test("a stream that breaks while the page stays falls back", () => {
  const { source, seen } = watch();
  source.emit("line", JSON.stringify({ text: "up", stream: "stdout", at: null }));
  source.abortedByTheBrowser();
  expect(seen).toEqual(["line up", "broken"]);
  expect(source.closed).toBe(true);
});

test("an end closes the stream and is said once", () => {
  const { source, page, seen } = watch();
  source.emit("end", JSON.stringify({ error: "machine.offline" }));
  page.dispatchEvent(new Event("pagehide"));
  source.abortedByTheBrowser();
  expect(seen).toEqual(["end machine.offline"]);
});
