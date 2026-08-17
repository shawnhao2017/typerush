const platformURL = process.env.PLATFORM_URL ?? "http://localhost:8080";
const matchURL = process.env.MATCH_URL ?? "http://localhost:8081";
const difficulty = process.env.DIFFICULTY ?? "normal";
const holdMS = Number(process.env.PEER_HOLD_MS ?? 20_000);

async function requestJSON(url, options = {}) {
  const response = await fetch(url, options);
  const text = await response.text();
  const body = text ? JSON.parse(text) : null;
  if (!response.ok) throw new Error(`${options.method ?? "GET"} ${url} -> ${response.status}: ${text}`);
  return { response, body };
}

const username = `peer_${Date.now()}`.slice(0, 20);
const registered = await requestJSON(`${platformURL}/v1/auth/register`, {
  method: "POST",
  headers: { "content-type": "application/json" },
  body: JSON.stringify({ username, password: "local-test-password", displayName: "自动测试对手" }),
});
const cookie = registered.response.headers.get("set-cookie")?.split(";")[0];
if (!cookie) throw new Error("registration did not return a session cookie");

const ticket = await requestJSON(`${matchURL}/v1/matchmaking/tickets`, {
  method: "POST",
  headers: { "content-type": "application/json", cookie },
  body: JSON.stringify({ region: "cn-east", mode: "classic", difficulty }),
});

let assignment;
const deadline = Date.now() + 15_000;
while (Date.now() < deadline) {
  const current = await requestJSON(`${matchURL}/v1/matchmaking/tickets/${ticket.body.id}`, { headers: { cookie } });
  if (current.body.status === "matched") {
    assignment = current.body.assignment;
    break;
  }
  await new Promise((resolve) => setTimeout(resolve, 150));
}
if (!assignment) throw new Error("peer was not matched before deadline");

const roomURL = new URL(assignment.endpoint);
roomURL.searchParams.set("token", assignment.joinToken);
const socket = new WebSocket(roomURL);
let seat = 0;
let readySent = false;
let typed = false;
let scoreReported = false;
let sequence = 0;

socket.addEventListener("message", (event) => {
  const message = JSON.parse(event.data);
  if (message.type === "hello") seat = message.data.seat;
  if (message.type !== "snapshot") return;
  const ownState = message.data.players.find((player) => player.seat === seat);
  if (ownState) sequence = Math.max(sequence, ownState.lastInputSeq);
  if (message.data.phase === "waiting" && !readySent) {
    readySent = true;
    socket.send(JSON.stringify({ type: "ready" }));
  }
  if (message.data.phase === "playing" && !typed) {
    const firstWord = message.data.words[String(seat)].find((word) => word.spawnMs === 0);
    if (!firstWord) return;
    typed = true;
    for (const key of firstWord.text) {
      socket.send(JSON.stringify({ type: "key", seq: ++sequence, key }));
    }
  }
  if (typed && ownState?.score > 0 && !scoreReported) {
    scoreReported = true;
    console.log(JSON.stringify({ status: "scored", username, roomId: assignment.roomId, seat, score: ownState.score }));
  }
});

await new Promise((resolve, reject) => {
  socket.addEventListener("open", resolve, { once: true });
  socket.addEventListener("error", reject, { once: true });
});
console.log(JSON.stringify({ status: "connected", username, roomId: assignment.roomId }));
await new Promise((resolve) => setTimeout(resolve, holdMS));
socket.close(1000, "browser peer test complete");
