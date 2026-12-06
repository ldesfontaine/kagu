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
