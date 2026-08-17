import assert from "node:assert/strict";

const platformURL = process.env.PLATFORM_URL ?? "http://localhost:8080";
const matchURL = process.env.MATCH_URL ?? "http://localhost:8081";

async function requestJSON(url, options = {}) {
  const response = await fetch(url, options);
  const text = await response.text();
  const body = text ? JSON.parse(text) : null;
  if (!response.ok) throw new Error(`${options.method ?? "GET"} ${url} -> ${response.status}: ${text}`);
  return { response, body };
}

const username = `ai_${Date.now()}`.slice(0, 20);
const registered = await requestJSON(`${platformURL}/v1/auth/register`, {
  method: "POST",
  headers: { "content-type": "application/json" },
  body: JSON.stringify({ username, password: "local-test-password", displayName: "AI 验收玩家" }),
});
const cookie = registered.response.headers.get("set-cookie")?.split(";")[0];
assert.ok(cookie, "registration should return a session cookie");

const { body: ticket } = await requestJSON(`${matchURL}/v1/matchmaking/ai`, {
  method: "POST",
  headers: { "content-type": "application/json", cookie },
  body: JSON.stringify({ region: "cn-east", difficulty: "easy" }),
});
assert.equal(ticket.status, "matched");
assert.equal(ticket.mode, "ai");
assert.equal(ticket.assignment?.mode, "ai");

const roomURL = new URL(ticket.assignment.endpoint);
roomURL.searchParams.set("token", ticket.assignment.joinToken);
const socket = new WebSocket(roomURL);
const messages = [];
const waiters = [];

socket.addEventListener("message", (event) => {
  const message = JSON.parse(event.data);
  messages.push(message);
  for (const waiter of [...waiters]) {
    if (!waiter.predicate(message)) continue;
    waiters.splice(waiters.indexOf(waiter), 1);
    clearTimeout(waiter.timeout);
    waiter.resolve(message);
  }
});

function waitFor(predicate, timeoutMS, label) {
  const existing = messages.find(predicate);
  if (existing) return Promise.resolve(existing);
  return new Promise((resolve, reject) => {
    const waiter = {
      predicate,
      resolve,
      timeout: setTimeout(() => {
        waiters.splice(waiters.indexOf(waiter), 1);
        reject(new Error(`timed out waiting for ${label}`));
      }, timeoutMS),
    };
    waiters.push(waiter);
  });
}

await new Promise((resolve, reject) => {
  socket.addEventListener("open", resolve, { once: true });
  socket.addEventListener("error", reject, { once: true });
});
const hello = await waitFor((message) => message.type === "hello", 5_000, "hello");
socket.send(JSON.stringify({ type: "ready" }));
const playing = await waitFor(
  (message) => message.type === "snapshot" && message.data.phase === "playing",
  8_000,
  "playing snapshot",
);
const human = playing.data.players.find((player) => player.playerId === hello.data.playerId);
const bot = playing.data.players.find((player) => player.isBot);
assert.ok(human, "human should be present in room");
assert.ok(bot, "AI player should be present in room");
assert.equal(bot.ready, true);
assert.equal(bot.connected, true);

const firstWord = playing.data.words[String(human.seat)].find((word) => word.spawnMs === 0);
assert.ok(firstWord, "human should have an immediately active word");
let sequence = human.lastInputSeq;
for (const key of firstWord.text) {
  socket.send(JSON.stringify({ type: "key", seq: ++sequence, key }));
}

const scored = await waitFor(
  (message) => message.type === "snapshot" &&
    message.data.players.some((player) => player.playerId === human.playerId && player.score > 0) &&
    message.data.players.some((player) => player.isBot && player.score > 0),
  15_000,
  "both human and AI scoring",
);
const finalHuman = scored.data.players.find((player) => player.playerId === human.playerId);
const finalBot = scored.data.players.find((player) => player.isBot);
socket.close(1000, "AI E2E complete");

console.log(JSON.stringify({
  ok: true,
  matchId: ticket.assignment.matchId,
  roomId: ticket.assignment.roomId,
  humanScore: finalHuman.score,
  botScore: finalBot.score,
}));
