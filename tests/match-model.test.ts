import assert from "node:assert/strict";
import test from "node:test";
import { createMatchSnapshot } from "../app/match-model";

test("keeps local and opponent participants in separate slots", () => {
  const snapshot = createMatchSnapshot(
    "playing",
    90,
    54,
    {
      displayName: "YOU",
      score: 420,
      combo: 4,
      typedPrefix: "gra",
      activeWordId: 12,
      connection: "local",
    },
    {
      displayName: "NOVA",
      score: 360,
      combo: 2,
      typedPrefix: "ro",
      activeWordId: 28,
      connection: "simulated",
    },
  );

  assert.equal(snapshot.participants.local.slot, "local");
  assert.equal(snapshot.participants.opponent.slot, "opponent");
  assert.equal(snapshot.participants.local.activeWordId, 12);
  assert.equal(snapshot.participants.opponent.activeWordId, 28);
  assert.notEqual(snapshot.participants.local, snapshot.participants.opponent);
});

test("the simulated opponent can be replaced by an online snapshot", () => {
  const snapshot = createMatchSnapshot(
    "playing",
    90,
    90,
    {
      displayName: "YOU",
      score: 0,
      combo: 0,
      typedPrefix: "",
      activeWordId: null,
      connection: "local",
    },
    {
      displayName: "PLAYER 2",
      score: 0,
      combo: 0,
      typedPrefix: "",
      activeWordId: null,
      connection: "online",
    },
  );

  assert.equal(snapshot.participants.opponent.connection, "online");
  assert.doesNotThrow(() => JSON.stringify(snapshot));
});
