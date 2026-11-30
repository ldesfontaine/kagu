import { expect, test } from "vitest";

import shortenCases from "../../../internal/kit/shape/testdata/shorten.json";
import { shortenName } from "./names";

// R-C1-13 : la même table que shape.Shorten ; le front propose le nom que le
// serveur proposerait.
test.each(shortenCases)("R-C1-13 : shortenName($text, $max_length) = $want", ({ text, max_length, want }) => {
  expect(shortenName(text, max_length)).toBe(want);
});
