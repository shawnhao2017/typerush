export type Difficulty = "easy" | "normal" | "hard";
export type RoomPhase = "waiting" | "countdown" | "playing" | "finished";

export type PlayerProfile = {
  id: string;
  username: string;
  displayName: string;
  rating: number;
};

export type Assignment = {
  matchId: string;
  roomId: string;
  endpoint: string;
  joinToken: string;
  expiresAt: string;
  protocolVersion: string;
  mode?: "classic" | "ai";
};

export type MatchTicket = {
  id: string;
  playerId: string;
  region: string;
  mode: string;
  difficulty: Difficulty;
  status: "waiting" | "matched";
  createdAt: string;
  assignment?: Assignment;
};

export type RoomWord = {
  id: string;
  text: string;
  spawnMs: number;
  expiresMs: number;
  x: number;
  y: number;
  vx: number;
  vy: number;
  gravity: number;
  points: number;
  bonus: boolean;
};

export type RoomPlayerState = {
  playerId: string;
  displayName: string;
  seat: number;
  isBot?: boolean;
  connected: boolean;
  ready: boolean;
  score: number;
  combo: number;
  bestCombo: number;
  hits: number;
  mistakes: number;
  typed: string;
  lockedWordId?: string;
  lastInputSeq: number;
  completedWordIds: string[];
};

export type RoomSnapshot = {
  protocolVersion: string;
  matchId: string;
  roomId: string;
  phase: RoomPhase;
  difficulty: Difficulty;
  durationSeconds: number;
  seed: number;
  serverTime: string;
  startAt?: string;
  endAt?: string;
  players: RoomPlayerState[];
  words?: Record<string, RoomWord[]>;
};

export type RoomHello = {
  playerId: string;
  roomId: string;
  matchId: string;
  seat: number;
  protocolVersion: string;
};

export type RenderWord = RoomWord & {
  renderX: number;
  renderY: number;
  rotation: number;
};

export function roomSocketURL(assignment: Assignment) {
  const url = new URL(assignment.endpoint);
  url.searchParams.set("token", assignment.joinToken);
  return url.toString();
}

export function estimatedServerNow(snapshot: RoomSnapshot, receivedAt: number, clientNow: number) {
  return Date.parse(snapshot.serverTime) + Math.max(0, clientNow - receivedAt);
}

export function remainingSeconds(snapshot: RoomSnapshot, serverNow: number) {
  if (!snapshot.endAt) return snapshot.durationSeconds;
  return Math.max(0, Math.ceil((Date.parse(snapshot.endAt) - serverNow) / 1000));
}

export function countdownSeconds(snapshot: RoomSnapshot, serverNow: number) {
  if (!snapshot.startAt) return 0;
  return Math.max(0, Math.ceil((Date.parse(snapshot.startAt) - serverNow) / 1000));
}

function reflectedX(value: number) {
  const minimum = 3;
  const maximum = 97;
  const width = maximum - minimum;
  const offset = ((value - minimum) % (width * 2) + width * 2) % (width * 2);
  return minimum + (offset <= width ? offset : width * 2 - offset);
}

function stableRotation(id: string, elapsedSeconds: number) {
  let hash = 0;
  for (const character of id) hash = (hash * 31 + character.charCodeAt(0)) | 0;
  const initial = (Math.abs(hash) % 17) - 8;
  const spin = ((Math.abs(hash >> 4) % 9) - 4) * 0.55;
  return initial + spin * elapsedSeconds;
}

export function activeWordsForSeat(snapshot: RoomSnapshot, seat: number, serverNow: number): RenderWord[] {
  if (!snapshot.startAt) return [];
  const elapsedMs = serverNow - Date.parse(snapshot.startAt);
  const player = snapshot.players.find((item) => item.seat === seat);
  const completed = new Set(player?.completedWordIds ?? []);
  const schedule = snapshot.words?.[String(seat)] ?? [];

  return schedule.flatMap((word) => {
    if (elapsedMs < word.spawnMs || elapsedMs > word.expiresMs || completed.has(word.id)) return [];
    const seconds = (elapsedMs - word.spawnMs) / 1000;
    return [{
      ...word,
      renderX: reflectedX(word.x + word.vx * seconds),
      renderY: word.y + word.vy * seconds + 0.5 * word.gravity * seconds * seconds,
      rotation: stableRotation(word.id, seconds),
    }];
  });
}

export function authErrorMessage(code: string, mode: "login" | "register") {
  const messages: Record<string, string> = {
    invalid_username: "用户名需为 3–20 位字母、数字或下划线",
    invalid_password: "密码长度不符合要求，请至少输入 8 位",
    invalid_display_name: "昵称不能超过 32 个字符",
    username_unavailable: "这个用户名已经被使用",
    invalid_credentials: "用户名或密码错误",
    try_again_later: "尝试次数过多，请稍后再试",
    unauthenticated: "登录状态已失效，请重新登录",
  };
  return messages[code] ?? (mode === "login" ? "登录失败，请稍后重试" : "注册失败，请稍后重试");
}
