import assert from "node:assert/strict";
import test from "node:test";
import { resolvePrefixMatch } from "../app/prefix-matching";

const words = [
  { id: 1, text: "sun" },
  { id: 2, text: "splash" },
  { id: 3, text: "pixel" },
  { id: 4, text: "planet" },
  { id: 5, text: "puzzle" },
];

test("keeps shared first letters as multiple candidates", () => {
  const result = resolvePrefixMatch(words, "s");
  assert.deepEqual(result.candidates.map((word) => word.id), [1, 2]);
  assert.equal(result.lockId, null);
  assert.equal(result.exactMatch, null);
});

test("locks only after the prefix identifies one word", () => {
  assert.equal(resolvePrefixMatch(words, "su").lockId, 1);
  assert.equal(resolvePrefixMatch(words, "sp").lockId, 2);
  assert.equal(resolvePrefixMatch(words, "pi").lockId, 3);
});

test("completes an exact word even when another word shares its prefix", () => {
  const result = resolvePrefixMatch(
    [
      { id: 10, text: "star" },
      { id: 11, text: "starter" },
    ],
    "star",
  );
  assert.equal(result.exactMatch?.id, 10);
  assert.equal(result.lockId, null);
});

test("returns no target for an invalid prefix", () => {
  const result = resolvePrefixMatch(words, "zx");
  assert.equal(result.candidates.length, 0);
  assert.equal(result.lockId, null);
});
