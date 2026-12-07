import { expect, test } from "vitest";

import { bytesToBase64 } from "./base64";

test("des octets, même hors ASCII, se lisent en base64", () => {
  expect(bytesToBase64(new Uint8Array([0x89, 0x50, 0x4e, 0x47]))).toBe("iVBORw==");
  expect(bytesToBase64(new Uint8Array([]))).toBe("");
});

test("une archive plus longue qu'une tranche garde tous ses octets", () => {
  const bytes = new Uint8Array(0x8000 * 2 + 5).fill(0xff);
  expect(atob(bytesToBase64(bytes))).toHaveLength(bytes.length);
});
