import assert from "node:assert/strict";

const platformURL = process.env.PLATFORM_URL ?? "http://localhost:8080";
const matchURL = process.env.MATCH_URL ?? "http://localhost:8081";

async function jsonRequest(url, options = {}) {
  const response = await fetch(url, options);
  const text = await response.text();
  const body = text ? JSON.parse(text) : null;
  if (!response.ok) {
    throw new Error(`${options.method ?? "GET"} ${url} -> ${response.status}: ${text}`);
  }
  return { response, body };
}

async function register(suffix) {
  const username = `test_${suffix}_${Date.now()}`.slice(0, 20);
  const { response, body } = await jsonRequest(`${platformURL}/v1/auth/register`, {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({
      username,
      password: "local-test-password",
      displayName: username,
    }),
  });
  const cookie = response.headers.get("set-cookie")?.split(";")[0];
  assert.ok(cookie, "registration should set a session cookie");
  return { player: body, cookie };
}

async function createTicket(cookie) {
  const { body } = await jsonRequest(`${matchURL}/v1/matchmaking/tickets`, {
    method: "POST",
    headers: {
      "content-type": "application/json",
      cookie,
    },
    body: JSON.stringify({
      region: "cn-east",
      mode: "classic",
      difficulty: "normal",
    }),
  });
  return body;
}

async function waitForAssignment(cookie, ticketID) {
  const deadline = Date.now() + 15_000;
  while (Date.now() < deadline) {
    const { body } = await jsonRequest(`${matchURL}/v1/matchmaking/tickets/${ticketID}`, {
      headers: { cookie },
    });
    if (body.status === "matched") return body.assignment;
    await new Promise((resolve) => setTimeout(resolve, 150));
  }
  throw new Error(`ticket ${ticketID} was not matched`);
}

function openRoom(assignment) {
  const url = new URL(assignment.endpoint);
  url.searchParams.set("token", assignment.joinToken);
  const socket = new WebSocket(url);
  const messages = [];
  const waiters = [];

  socket.addEventListener("message", (event) => {
    const message = JSON.parse(event.data);
    messages.push(message);
    for (const waiter of [...waiters]) {
      if (waiter.predicate(message)) {
        waiters.splice(waiters.indexOf(waiter), 1);
        clearTimeout(waiter.timeout);
        waiter.resolve(message);
      }
    }
  });
  socket.addEventListener("close", (event) => {
    for (const waiter of [...waiters]) {
      waiters.splice(waiters.indexOf(waiter), 1);
      clearTimeout(waiter.timeout);
      waiter.reject(new Error(`WebSocket closed: ${event.code} ${event.reason}`));
    }
  });

  const opened = new Promise((resolve, reject) => {
    socket.addEventListener("open", resolve, { once: true });
    socket.addEventListener("error", reject, { once: true });
  });

  function waitFor(predicate, timeoutMS = 10_000, label = "message") {
    const existing = messages.find(predicate);
    if (existing) return Promise.resolve(existing);
    return new Promise((resolve, reject) => {
      const waiter = {
        predicate,
        resolve,
        reject,
        timeout: setTimeout(() => {
          waiters.splice(waiters.indexOf(waiter), 1);
          const recent = messages.slice(-5).map((message) => ({
            type: message.type,
            phase: message.data?.phase,
          }));
          reject(new Error(`timed out waiting for ${label}; recent=${JSON.stringify(recent)}`));
        }, timeoutMS),
      };
      waiters.push(waiter);
    });
  }

  return { socket, opened, waitFor };
}

const first = await register("one");
const second = await register("two");
const [firstTicket, secondTicket] = await Promise.all([
  createTicket(first.cookie),
  createTicket(second.cookie),
]);
const [firstAssignment, secondAssignment] = await Promise.all([
  waitForAssignment(first.cookie, firstTicket.id),
  waitForAssignment(second.cookie, secondTicket.id),
]);

assert.equal(firstAssignment.matchId, secondAssignment.matchId);
assert.equal(firstAssignment.roomId, secondAssignment.roomId);

const firstRoom = openRoom(firstAssignment);
const secondRoom = openRoom(secondAssignment);
await Promise.all([firstRoom.opened, secondRoom.opened]);
const [firstHello, secondHello] = await Promise.all([
  firstRoom.waitFor((message) => message.type === "hello", 10_000, "first hello"),
  secondRoom.waitFor((message) => message.type === "hello", 10_000, "second hello"),
]);
assert.notEqual(firstHello.data.seat, secondHello.data.seat);
firstRoom.socket.send(JSON.stringify({ type: "ready" }));
secondRoom.socket.send(JSON.stringify({ type: "ready" }));

const playing = await firstRoom.waitFor(
  (message) => message.type === "snapshot" && message.data.phase === "playing",
  10_000,
  "playing snapshot",
);
const firstWord = playing.data.words[String(firstHello.data.seat)].find((word) => word.spawnMs === 0);
assert.ok(firstWord, "seat one should have an initial word");
let sequence = 1;
for (const key of firstWord.text) {
  firstRoom.socket.send(JSON.stringify({ type: "key", seq: sequence++, key }));
}
const scored = await firstRoom.waitFor(
  (message) =>
    message.type === "snapshot" &&
    message.data.players.some((player) => player.playerId === first.player.id && player.score > 0),
  10_000,
  "scored snapshot",
);
const scoreBeforeReconnect = scored.data.players.find((player) => player.playerId === first.player.id).score;

firstRoom.socket.close();
await new Promise((resolve) => setTimeout(resolve, 150));
const resumedRoom = openRoom(firstAssignment);
await resumedRoom.opened;
const resumed = await resumedRoom.waitFor(
  (message) => message.type === "snapshot",
  10_000,
  "reconnect snapshot",
);
const resumedPlayer = resumed.data.players.find((player) => player.playerId === first.player.id);
assert.equal(resumed.data.roomId, firstAssignment.roomId);
assert.equal(resumedPlayer.score, scoreBeforeReconnect);

resumedRoom.socket.close();
secondRoom.socket.close();

console.log(JSON.stringify({
  ok: true,
  matchId: firstAssignment.matchId,
  roomId: firstAssignment.roomId,
  scorePreservedAfterReconnect: scoreBeforeReconnect,
}));
