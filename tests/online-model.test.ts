import assert from "node:assert/strict";
import test from "node:test";
import {
  activeWordsForSeat,
  countdownSeconds,
  remainingSeconds,
  roomSocketURL,
  type RoomSnapshot,
} from "../app/online-model.ts";

const snapshot: RoomSnapshot = {
  protocolVersion: "1.0",
  matchId: "m_1",
  roomId: "r_1",
  phase: "playing",
  difficulty: "normal",
  durationSeconds: 60,
  seed: 42,
  serverTime: "2026-01-01T00:00:03.000Z",
  startAt: "2026-01-01T00:00:02.000Z",
  endAt: "2026-01-01T00:01:02.000Z",
  players: [{
    playerId: "p_1", displayName: "One", seat: 1, connected: true, ready: true,
    score: 80, combo: 1, bestCombo: 1, hits: 1, mistakes: 0, typed: "",
    lastInputSeq: 3, completedWordIds: ["done"],
  }],
  words: {
    "1": [
      { id: "live", text: "rocket", spawnMs: 0, expiresMs: 8000, x: 50, y: 101, vx: 2, vy: -40, gravity: 10, points: 100, bonus: false },
      { id: "done", text: "pixel", spawnMs: 0, expiresMs: 8000, x: 50, y: 101, vx: 0, vy: -40, gravity: 10, points: 100, bonus: false },
      { id: "future", text: "gravity", spawnMs: 3000, expiresMs: 11000, x: 50, y: 101, vx: 0, vy: -40, gravity: 10, points: 100, bonus: false },
    ],
  },
};

test("builds a room connection URL without discarding existing query params", () => {
  const url = new URL(roomSocketURL({
    matchId: "m_1", roomId: "r_1", endpoint: "ws://localhost:8082/v1/connect?transport=websocket",
    joinToken: "signed token", expiresAt: "2026-01-01T00:05:00Z", protocolVersion: "1.0",
  }));
  assert.equal(url.searchParams.get("transport"), "websocket");
  assert.equal(url.searchParams.get("token"), "signed token");
});

test("renders only active, unfinished words from the authoritative schedule", () => {
  const words = activeWordsForSeat(snapshot, 1, Date.parse("2026-01-01T00:00:03.000Z"));
  assert.deepEqual(words.map((word) => word.id), ["live"]);
  assert.equal(words[0].renderX, 52);
  assert.equal(words[0].renderY, 66);
});

test("derives countdown and match clock from server timestamps", () => {
  assert.equal(countdownSeconds(snapshot, Date.parse("2026-01-01T00:00:01.100Z")), 1);
  assert.equal(remainingSeconds(snapshot, Date.parse("2026-01-01T00:00:32.100Z")), 30);
});
