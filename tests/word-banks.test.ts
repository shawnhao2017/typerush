import assert from "node:assert/strict";
import test from "node:test";
import {
  pickWeightedWord,
  selectWeightedBand,
  TOTAL_WORD_COUNT,
  WORD_LENGTH_WEIGHTS,
  WORD_POOLS,
  type GameDifficulty,
  type WordBand,
} from "../app/word-banks";

const bandForWord = (word: string): WordBand =>
  word.length <= 4 ? "short" : word.length <= 7 ? "medium" : "long";

test("shared word pool is large, unique, and clean", () => {
  const allWords = Object.values(WORD_POOLS).flat();
  assert.ok(TOTAL_WORD_COUNT >= 700);
  assert.equal(allWords.length, TOTAL_WORD_COUNT);
  assert.equal(new Set(allWords).size, allWords.length);
  assert.ok(allWords.every((word) => /^[a-z]+$/.test(word)));
  assert.ok(allWords.every((word) => word.length >= 3 && word.length <= 12));
  assert.ok(WORD_POOLS.short.length >= 150);
  assert.ok(WORD_POOLS.medium.length >= 300);
  assert.ok(WORD_POOLS.long.length >= 150);
});

test("every difficulty mixes all word lengths with weights totaling one", () => {
  for (const weights of Object.values(WORD_LENGTH_WEIGHTS)) {
    assert.ok(weights.short > 0);
    assert.ok(weights.medium > 0);
    assert.ok(weights.long > 0);
    assert.ok(Math.abs(weights.short + weights.medium + weights.long - 1) < 0.000001);
  }
  assert.equal(selectWeightedBand("easy", 0.1), "short");
  assert.equal(selectWeightedBand("easy", 0.8), "medium");
  assert.equal(selectWeightedBand("easy", 0.98), "long");
  assert.equal(selectWeightedBand("hard", 0.02), "short");
  assert.equal(selectWeightedBand("hard", 0.2), "medium");
  assert.equal(selectWeightedBand("hard", 0.8), "long");
});

test("weighted picker follows each difficulty profile", () => {
  const difficulties: GameDifficulty[] = ["easy", "normal", "hard"];

  for (const difficulty of difficulties) {
    let seed = 246813579;
    const random = () => {
      seed = (seed * 1664525 + 1013904223) >>> 0;
      return seed / 4294967296;
    };
    const counts: Record<WordBand, number> = { short: 0, medium: 0, long: 0 };
    const sampleSize = 12000;

    for (let index = 0; index < sampleSize; index += 1) {
      counts[bandForWord(pickWeightedWord(difficulty, [], random))] += 1;
    }

    for (const band of ["short", "medium", "long"] as WordBand[]) {
      const actual = counts[band] / sampleSize;
      assert.ok(Math.abs(actual - WORD_LENGTH_WEIGHTS[difficulty][band]) < 0.025);
    }
  }
});

test("weighted picker avoids words already on screen", () => {
  const excluded = new Set([...WORD_POOLS.short, ...WORD_POOLS.medium.slice(0, 20)]);
  const picked = pickWeightedWord("easy", excluded, () => 0);
  assert.ok(!excluded.has(picked));
});
