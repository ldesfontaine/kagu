import { expect, test } from "vitest";

import { diffLines } from "./lineDiff";

test("a file added is all added lines, a file removed all removed lines", () => {
  expect(diffLines("", "a\nb\n")).toEqual([
    { kind: "added", text: "a" },
    { kind: "added", text: "b" },
  ]);
  expect(diffLines("a\nb\n", "")).toEqual([
    { kind: "removed", text: "a" },
    { kind: "removed", text: "b" },
  ]);
});

test("a changed line is shown removed then added, the others stay", () => {
  expect(diffLines("one\ntwo\nthree\n", "one\n2\nthree\n")).toEqual([
    { kind: "same", text: "one" },
    { kind: "removed", text: "two" },
    { kind: "added", text: "2" },
    { kind: "same", text: "three" },
  ]);
});

test("the same text has no difference, and carriage returns do not count", () => {
  expect(diffLines("a\r\nb\r\n", "a\nb\n").every((line) => line.kind === "same")).toBe(true);
});

// Un fichier à la borne agentwire.MaxConfFileBytes (64 Kio) en lignes courtes.
const maxFileLines = 32768;

test("two files at the size bound, entirely different, compare quickly", () => {
  const before = "a\n".repeat(maxFileLines);
  const after = "b\n".repeat(maxFileLines);
  const started = performance.now();
  const diff = diffLines(before, after);
  expect(performance.now() - started).toBeLessThan(1000);
  expect(diff.filter((line) => line.kind === "removed")).toHaveLength(maxFileLines);
  expect(diff.filter((line) => line.kind === "added")).toHaveLength(maxFileLines);
});

test("two files at the size bound, one line apart, compare quickly and show only that line", () => {
  const lines = Array.from({ length: maxFileLines }, (_, index) => String(index % 10));
  const changed = [...lines];
  changed[maxFileLines / 2] = "x";
  const started = performance.now();
  const diff = diffLines(lines.join("\n") + "\n", changed.join("\n") + "\n");
  expect(performance.now() - started).toBeLessThan(1000);
  expect(diff.filter((line) => line.kind !== "same")).toEqual([
    { kind: "removed", text: lines[maxFileLines / 2] },
    { kind: "added", text: "x" },
  ]);
});
