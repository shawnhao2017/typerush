"use client";

import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type CSSProperties,
  type FormEvent,
} from "react";
import {
  activeWordsForSeat,
  authErrorMessage,
  countdownSeconds,
  estimatedServerNow,
  remainingSeconds,
  roomSocketURL,
  type Assignment,
  type Difficulty,
  type MatchTicket,
  type PlayerProfile,
  type RenderWord,
  type RoomHello,
  type RoomPlayerState,
  type RoomSnapshot,
} from "./online-model";

const PLATFORM_URL = process.env.NEXT_PUBLIC_PLATFORM_API_URL || "http://localhost:8080";
const MATCH_URL = process.env.NEXT_PUBLIC_MATCH_API_URL || "http://localhost:8081";
const SAVED_ROOM_KEY = "type-rush-room-assignment";

const DIFFICULTIES = {
  easy: { label: "轻松", tag: "慢速 · 短词 65%", accent: "#58e6c2" },
  normal: { label: "标准", tag: "均衡 · 中词 55%", accent: "#ffd166" },
  hard: { label: "狂热", tag: "快速 · 长词 65%", accent: "#ff6b6b" },
} as const;

const DECORATIVE_WORDS = [
  { word: "flash", x: 14, y: 23, r: -9, delay: "0s" },
  { word: "gravity", x: 76, y: 27, r: 7, delay: "-1.8s" },
  { word: "combo", x: 18, y: 66, r: 5, delay: "-0.7s" },
  { word: "rocket", x: 81, y: 72, r: -6, delay: "-2.7s" },
];

type AppStage = "boot" | "auth" | "lobby" | "queue" | "connecting" | "room";
type AuthMode = "login" | "register";
type PlayMode = "online" | "ai";

class ApiError extends Error {
  status: number;
  code: string;
  body: unknown;

  constructor(status: number, code: string, body: unknown) {
    super(code);
    this.status = status;
    this.code = code;
    this.body = body;
  }
}

async function jsonRequest<T>(url: string, init: RequestInit = {}) {
  const response = await fetch(url, {
    ...init,
    credentials: "include",
    headers: {
      ...(init.body ? { "content-type": "application/json" } : {}),
      ...init.headers,
    },
  });
  const text = await response.text();
  const body = text ? JSON.parse(text) : null;
  if (!response.ok) {
    throw new ApiError(response.status, body?.error ?? "request_failed", body);
  }
  return body as T;
}

function wait(milliseconds: number) {
  return new Promise((resolve) => window.setTimeout(resolve, milliseconds));
}

function emptyPlayer(seat: number, displayName: string): RoomPlayerState {
  return {
    playerId: "",
    displayName,
    seat,
    connected: false,
    ready: false,
    score: 0,
    combo: 0,
    bestCombo: 0,
    hits: 0,
    mistakes: 0,
    typed: "",
    lastInputSeq: 0,
    completedWordIds: [],
  };
}

type AuthPanelProps = {
  mode: AuthMode;
  busy: boolean;
  error: string;
  onModeChange: (mode: AuthMode) => void;
  onSubmit: (mode: AuthMode, username: string, password: string, displayName: string) => void;
};

function AuthPanel({ mode, busy, error, onModeChange, onSubmit }: AuthPanelProps) {
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [displayName, setDisplayName] = useState("");

  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    onSubmit(mode, username, password, displayName);
  };

  return (
    <div className="auth-screen">
      <section className="auth-card" aria-labelledby="auth-title">
        <div className="auth-brand-mark">T!</div>
        <span className="auth-kicker">ONLINE 1V1</span>
        <h1 id="auth-title">先建立你的玩家档案</h1>
        <p>注册或登录后才能进入匹配。游戏成绩由房间服实时判定。</p>

        <div className="auth-tabs" role="tablist" aria-label="账户入口">
          <button type="button" className={mode === "login" ? "selected" : ""} onClick={() => onModeChange("login")}>登录</button>
          <button type="button" className={mode === "register" ? "selected" : ""} onClick={() => onModeChange("register")}>注册</button>
        </div>

        <form className="auth-form" onSubmit={submit}>
          <label>
            <span>用户名</span>
            <input
              name="username"
              value={username}
              onChange={(event) => setUsername(event.target.value)}
              placeholder="3–20 位字母、数字或下划线"
              autoComplete="username"
              minLength={3}
              maxLength={20}
              pattern="[A-Za-z0-9_]+"
              required
              autoFocus
            />
          </label>
          {mode === "register" && (
            <label>
              <span>玩家昵称 <small>可选</small></span>
              <input
                name="displayName"
                value={displayName}
                onChange={(event) => setDisplayName(event.target.value)}
                placeholder="其他玩家看到的名字"
                autoComplete="nickname"
                maxLength={32}
              />
            </label>
          )}
          <label>
            <span>密码</span>
            <input
              name="password"
              type="password"
              value={password}
              onChange={(event) => setPassword(event.target.value)}
              placeholder="至少 8 位"
              autoComplete={mode === "login" ? "current-password" : "new-password"}
              minLength={8}
              maxLength={128}
              required
            />
          </label>
          {error && <div className="form-error" role="alert">{error}</div>}
          <button className="auth-submit" type="submit" disabled={busy}>
            <span>{busy ? "正在连接…" : mode === "login" ? "登录并进入大厅" : "创建账号"}</span>
            <i aria-hidden="true">→</i>
          </button>
        </form>

        <div className="auth-security"><span>●</span> HttpOnly 会话 · 房间短期凭证 · 服务端计分</div>
      </section>
    </div>
  );
}

type BattleBoardProps = {
  player: RoomPlayerState;
  words: RenderWord[];
  local: boolean;
  inputDisplay: string;
  finished?: boolean;
  onClear?: () => void;
};

function BattleBoard({ player, words, local, inputDisplay, finished = false, onClear }: BattleBoardProps) {
  const hasInput = Boolean(player.typed);
  const opponentLabel = player.isBot ? "AI 对手" : "对手场地";
  return (
    <section className={`battle-board ${local ? "local-board" : "opponent-board"}`} aria-label={`${player.displayName} 的单词场地`}>
      <header className="board-header">
        <div className={`avatar ${local ? "" : "rival-avatar"}`}>{local ? "YOU" : player.isBot ? "AI" : "P2"}</div>
        <div className="board-player">
          <span className="player-label">{local ? "你的场地" : opponentLabel}</span>
          <strong>{player.displayName || (local ? "YOU" : "PLAYER 2")}</strong>
          <small><i className={`presence-dot ${player.connected && !finished ? "" : "offline"}`} />{finished ? "比赛已结束" : player.isBot ? "Room Server 驱动" : player.connected ? "已连接房间" : "连接中断"}</small>
        </div>
        <div className="board-score"><span>得分</span><strong>{player.score.toLocaleString()}</strong></div>
        <span className={`combo-pill ${local ? "" : "rival-combo"} ${player.combo >= 3 ? "is-hot" : ""}`}>×{Math.max(player.combo, 1)}</span>
      </header>

      <div className="board-word-layer" aria-live={local ? "polite" : "off"}>
        {words.map((word) => {
          const isLocked = word.id === player.lockedWordId;
          const isCandidate = Boolean(local && player.typed && !player.lockedWordId && word.text.startsWith(player.typed));
          const matched = isLocked || isCandidate ? player.typed.length : 0;
          return (
            <div
              className={`flying-word ${isLocked ? "is-locked" : ""} ${isCandidate ? "is-candidate" : ""} ${word.bonus ? "is-bonus" : ""} ${local ? "" : "opponent-word"}`}
              key={word.id}
              style={{
                left: `${word.renderX}%`,
                top: `${word.renderY}%`,
                transform: `translate(-50%, -50%) rotate(${word.rotation}deg)`,
              }}
            >
              {word.bonus && <span className="bonus-tag">×2</span>}
              <span className="word-progress">{word.text.slice(0, matched)}</span>
              <span>{word.text.slice(matched)}</span>
            </div>
          );
        })}
      </div>

      <div className={`typing-dock ${local ? "" : "opponent-dock"}`}>
          <span className="key-hint">{local ? "键盘" : player.isBot ? "AI" : "对手"}</span>
        <strong className={hasInput ? "has-input" : ""}>{inputDisplay}</strong>
        {local ? (
          <button type="button" onClick={(event) => { event.stopPropagation(); onClear?.(); }} disabled={!hasInput}>ESC 清除</button>
        ) : (
          <span className="sync-label">{player.isBot ? "权威模拟" : "服务端同步"}</span>
        )}
      </div>
    </section>
  );
}

export default function Home() {
  const [stage, setStage] = useState<AppStage>("boot");
  const [authMode, setAuthMode] = useState<AuthMode>("register");
  const [authBusy, setAuthBusy] = useState(false);
  const [authError, setAuthError] = useState("");
  const [player, setPlayer] = useState<PlayerProfile | null>(null);
  const [difficulty, setDifficulty] = useState<Difficulty>("normal");
  const [playMode, setPlayMode] = useState<PlayMode>("online");
  const [ticket, setTicket] = useState<MatchTicket | null>(null);
  const [queueSeconds, setQueueSeconds] = useState(0);
  const [networkError, setNetworkError] = useState("");
  const [assignment, setAssignment] = useState<Assignment | null>(null);
  const [hello, setHello] = useState<RoomHello | null>(null);
  const [snapshot, setSnapshot] = useState<RoomSnapshot | null>(null);
  const [connected, setConnected] = useState(false);
  const [renderNow, setRenderNow] = useState(() => Date.now());
  const [snapshotReceivedAt, setSnapshotReceivedAt] = useState(0);
  const [settingsOpen, setSettingsOpen] = useState(false);
  const [soundOn, setSoundOn] = useState(true);
  const [effectsOn, setEffectsOn] = useState(true);
  const [callout, setCallout] = useState("");

  const socketRef = useRef<WebSocket | null>(null);
  const helloRef = useRef<RoomHello | null>(null);
  const connectRoomRef = useRef<(nextAssignment: Assignment) => void>(() => {});
  const assignmentRef = useRef<Assignment | null>(null);
  const reconnectTimerRef = useRef<number | null>(null);
  const reconnectAttemptRef = useRef(0);
  const intentionalCloseRef = useRef(false);
  const matchRunRef = useRef(0);
  const seqRef = useRef(0);
  const arenaRef = useRef<HTMLElement>(null);
  const inputRef = useRef<HTMLInputElement>(null);
  const audioRef = useRef<AudioContext | null>(null);
  const previousScoreRef = useRef(0);
  const previousMistakesRef = useRef(0);

  const tone = useCallback((frequency: number, length = 0.08, type: OscillatorType = "sine", volume = 0.07) => {
    if (!soundOn) return;
    try {
      const audio = audioRef.current ?? new window.AudioContext();
      audioRef.current = audio;
      if (audio.state === "suspended") void audio.resume();
      const oscillator = audio.createOscillator();
      const gain = audio.createGain();
      const startAt = audio.currentTime + 0.005;
      oscillator.type = type;
      oscillator.frequency.setValueAtTime(frequency, startAt);
      gain.gain.setValueAtTime(volume, startAt);
      gain.gain.exponentialRampToValueAtTime(0.001, startAt + length);
      oscillator.connect(gain);
      gain.connect(audio.destination);
      oscillator.start(startAt);
      oscillator.stop(startAt + length);
    } catch {
      // Sound is optional and must never block online play.
    }
  }, [soundOn]);

  const closeRoom = useCallback(() => {
    inputRef.current?.blur();
    arenaRef.current?.scrollTo(0, 0);
    intentionalCloseRef.current = true;
    if (reconnectTimerRef.current !== null) window.clearTimeout(reconnectTimerRef.current);
    reconnectTimerRef.current = null;
    const socket = socketRef.current;
    socketRef.current = null;
    socket?.close(1000, "leaving room");
    assignmentRef.current = null;
    sessionStorage.removeItem(SAVED_ROOM_KEY);
    setAssignment(null);
    setHello(null);
    helloRef.current = null;
    setSnapshot(null);
    setConnected(false);
    seqRef.current = 0;
    previousMistakesRef.current = 0;
  }, []);

  useEffect(() => {
    if (stage === "room") return;
    inputRef.current?.blur();
    arenaRef.current?.scrollTo(0, 0);
  }, [stage]);

  const connectRoom = useCallback((nextAssignment: Assignment) => {
    if (Date.parse(nextAssignment.expiresAt) <= Date.now()) {
      sessionStorage.removeItem(SAVED_ROOM_KEY);
      setNetworkError("房间凭证已过期，请重新匹配");
      setStage("lobby");
      return;
    }

    intentionalCloseRef.current = false;
    if (nextAssignment.mode === "ai") setPlayMode("ai");
    if (nextAssignment.mode === "classic") setPlayMode("online");
    assignmentRef.current = nextAssignment;
    setAssignment(nextAssignment);
    setStage("connecting");
    setNetworkError("");
    sessionStorage.setItem(SAVED_ROOM_KEY, JSON.stringify(nextAssignment));

    const previous = socketRef.current;
    socketRef.current = null;
    previous?.close(1000, "connection replaced");

    let socket: WebSocket;
    try {
      socket = new WebSocket(roomSocketURL(nextAssignment));
    } catch {
      setNetworkError("无法建立房间连接");
      setStage("lobby");
      return;
    }
    socketRef.current = socket;
    let readySent = false;

    socket.addEventListener("open", () => {
      if (socketRef.current !== socket) return;
      reconnectAttemptRef.current = 0;
      setConnected(true);
    });

    socket.addEventListener("message", (event) => {
      if (socketRef.current !== socket) return;
      let message: { type?: string; data?: unknown; error?: string };
      try {
        message = JSON.parse(String(event.data));
      } catch {
        return;
      }
      if (message.type === "hello") {
        const nextHello = message.data as RoomHello;
        helloRef.current = nextHello;
        setHello(nextHello);
        return;
      }
      if (message.type === "snapshot") {
        const nextSnapshot = message.data as RoomSnapshot;
        setSnapshotReceivedAt(Date.now());
        setSnapshot(nextSnapshot);
        const localState = nextSnapshot.players.find((item) => item.playerId === helloRef.current?.playerId);
        if (localState) seqRef.current = Math.max(seqRef.current, localState.lastInputSeq);
        setStage("room");
        if (nextSnapshot.phase === "finished") {
          assignmentRef.current = null;
          sessionStorage.removeItem(SAVED_ROOM_KEY);
        }
        if (nextSnapshot.phase === "waiting" && !readySent && socket.readyState === WebSocket.OPEN) {
          readySent = true;
          socket.send(JSON.stringify({ type: "ready" }));
        }
        if (nextSnapshot.phase === "playing") window.setTimeout(() => inputRef.current?.focus(), 0);
        return;
      }
      if (message.type === "error") setNetworkError(message.error ?? "房间服返回错误");
    });

    socket.addEventListener("close", () => {
      if (socketRef.current !== socket) return;
      socketRef.current = null;
      setConnected(false);
      if (intentionalCloseRef.current || assignmentRef.current?.roomId !== nextAssignment.roomId) return;
      if (Date.parse(nextAssignment.expiresAt) <= Date.now()) {
        sessionStorage.removeItem(SAVED_ROOM_KEY);
        setNetworkError("房间连接凭证已过期，无法继续重连");
        setStage("lobby");
        return;
      }
      setStage("connecting");
      const delay = Math.min(3000, 350 * 2 ** reconnectAttemptRef.current++);
      reconnectTimerRef.current = window.setTimeout(() => connectRoomRef.current(nextAssignment), delay);
    });

    socket.addEventListener("error", () => {
      if (socketRef.current === socket) setNetworkError("房间连接暂时中断，正在尝试重连…");
    });
  }, []);

  useEffect(() => {
    connectRoomRef.current = connectRoom;
  }, [connectRoom]);

  useEffect(() => {
    let cancelled = false;
    jsonRequest<PlayerProfile>(`${PLATFORM_URL}/v1/auth/me`)
      .then((profile) => {
        if (cancelled) return;
        setPlayer(profile);
        const saved = sessionStorage.getItem(SAVED_ROOM_KEY);
        if (saved) {
          try {
            const restored = JSON.parse(saved) as Assignment;
            if (restored.roomId && Date.parse(restored.expiresAt) > Date.now()) {
              connectRoomRef.current(restored);
              return;
            }
          } catch {
            sessionStorage.removeItem(SAVED_ROOM_KEY);
          }
        }
        setStage("lobby");
      })
      .catch(() => {
        if (!cancelled) setStage("auth");
      });
    return () => {
      cancelled = true;
      intentionalCloseRef.current = true;
      if (reconnectTimerRef.current !== null) window.clearTimeout(reconnectTimerRef.current);
      socketRef.current?.close(1000, "page closed");
    };
  }, []);

  useEffect(() => {
    if (stage !== "queue") return;
    const started = Date.now();
    const timer = window.setInterval(() => setQueueSeconds(Math.floor((Date.now() - started) / 1000)), 1000);
    return () => window.clearInterval(timer);
  }, [stage]);

  useEffect(() => {
    if (stage !== "room") return;
    const timer = window.setInterval(() => setRenderNow(Date.now()), 32);
    return () => window.clearInterval(timer);
  }, [stage]);

  const localSeat = hello?.seat ?? (snapshot?.players.find((item) => item.playerId === player?.id)?.seat ?? 1);
  const opponentSeat = localSeat === 1 ? 2 : 1;
  const localPlayer = snapshot?.players.find((item) => item.seat === localSeat) ?? emptyPlayer(localSeat, player?.displayName ?? "YOU");
  const opponentPlayer = snapshot?.players.find((item) => item.seat === opponentSeat) ?? emptyPlayer(opponentSeat, "PLAYER 2");

  useEffect(() => {
    if (localPlayer.score > previousScoreRef.current) {
      const gained = localPlayer.score - previousScoreRef.current;
      setCallout(`+${gained}`);
      tone(720, 0.11, "triangle");
      const timer = window.setTimeout(() => setCallout(""), effectsOn ? 520 : 180);
      previousScoreRef.current = localPlayer.score;
      return () => window.clearTimeout(timer);
    }
    previousScoreRef.current = localPlayer.score;
  }, [effectsOn, localPlayer.score, tone]);

  useEffect(() => {
    if (localPlayer.mistakes > previousMistakesRef.current) {
      tone(145, 0.11, "sawtooth", 0.045);
    }
    previousMistakesRef.current = localPlayer.mistakes;
  }, [localPlayer.mistakes, tone]);

  const serverNow = snapshot ? estimatedServerNow(snapshot, snapshotReceivedAt, renderNow) : renderNow;
  const timeLeft = snapshot ? remainingSeconds(snapshot, serverNow) : 60;
  const countdown = snapshot ? countdownSeconds(snapshot, serverNow) : 0;
  const localWords = useMemo(
    () => snapshot ? activeWordsForSeat(snapshot, localSeat, serverNow) : [],
    [localSeat, serverNow, snapshot],
  );
  const opponentWords = useMemo(
    () => snapshot ? activeWordsForSeat(snapshot, opponentSeat, serverNow) : [],
    [opponentSeat, serverNow, snapshot],
  );
  const timerProgress = snapshot ? Math.max(0, (timeLeft / snapshot.durationSeconds) * 360) : 360;

  const localInputDisplay = useMemo(() => {
    if (!localPlayer.typed) return "开始输入来锁定单词";
    const candidates = localWords.filter((word) => word.text.startsWith(localPlayer.typed));
    const target = localWords.find((word) => word.id === localPlayer.lockedWordId) ?? (candidates.length === 1 ? candidates[0] : null);
    if (!target) return candidates.length > 1 ? `${localPlayer.typed}… · ${candidates.length} 个候选` : localPlayer.typed;
    return `${localPlayer.typed}${target.text.slice(localPlayer.typed.length).replaceAll(/./g, "·")}`;
  }, [localPlayer.lockedWordId, localPlayer.typed, localWords]);

  const opponentInputDisplay = useMemo(() => {
    if (!opponentPlayer.typed) return "等待对手输入…";
    const target = opponentWords.find((word) => word.id === opponentPlayer.lockedWordId);
    return target ? `${opponentPlayer.typed}${target.text.slice(opponentPlayer.typed.length).replaceAll(/./g, "·")}` : opponentPlayer.typed;
  }, [opponentPlayer.lockedWordId, opponentPlayer.typed, opponentWords]);

  const sendKey = useCallback((key: string) => {
    const socket = socketRef.current;
    if (snapshot?.phase !== "playing" || !socket || socket.readyState !== WebSocket.OPEN) return;
    seqRef.current = Math.max(seqRef.current, localPlayer.lastInputSeq) + 1;
    socket.send(JSON.stringify({ type: "key", seq: seqRef.current, key }));
    if (/^[a-z]$/.test(key)) {
      tone(330 + Math.min(localPlayer.typed.length + 1, 9) * 24, 0.035, "square", 0.028);
    } else if (key === "Backspace") {
      tone(230, 0.035, "sine", 0.022);
    } else if (key === "Escape") {
      tone(175, 0.055, "triangle", 0.026);
    }
  }, [localPlayer.lastInputSeq, localPlayer.typed.length, snapshot?.phase, tone]);

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      const target = event.target as HTMLElement | null;
      if (target?.tagName === "INPUT" || target?.tagName === "TEXTAREA") return;
      if (event.key === "Escape") sendKey("Escape");
      else if (event.key === "Backspace") { event.preventDefault(); sendKey("Backspace"); }
      else if (/^[a-zA-Z]$/.test(event.key)) sendKey(event.key.toLowerCase());
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [sendKey]);

  const submitAuth = async (mode: AuthMode, username: string, password: string, displayName: string) => {
    setAuthBusy(true);
    setAuthError("");
    try {
      const profile = await jsonRequest<PlayerProfile>(`${PLATFORM_URL}/v1/auth/${mode}`, {
        method: "POST",
        body: JSON.stringify({ username, password, ...(mode === "register" ? { displayName } : {}) }),
      });
      setPlayer(profile);
      setStage("lobby");
    } catch (error) {
      const code = error instanceof ApiError ? error.code : "request_failed";
      setAuthError(authErrorMessage(code, mode));
    } finally {
      setAuthBusy(false);
    }
  };

  const logout = async () => {
    matchRunRef.current += 1;
    closeRoom();
    try {
      await jsonRequest(`${PLATFORM_URL}/v1/auth/logout`, { method: "POST" });
    } catch {
      // The local session is cleared even if the logout request cannot reach the API.
    }
    setTicket(null);
    setPlayer(null);
    setAuthError("");
    setStage("auth");
  };

  const startMatching = async () => {
    const run = ++matchRunRef.current;
    setPlayMode("online");
    setNetworkError("");
    setTicket(null);
    setQueueSeconds(0);
    setStage("queue");
    try {
      let nextTicket: MatchTicket;
      try {
        nextTicket = await jsonRequest<MatchTicket>(`${MATCH_URL}/v1/matchmaking/tickets`, {
          method: "POST",
          body: JSON.stringify({ region: "cn-east", mode: "classic", difficulty }),
        });
      } catch (error) {
        if (error instanceof ApiError && error.status === 409 && (error.body as MatchTicket)?.id) {
          nextTicket = error.body as MatchTicket;
        } else {
          throw error;
        }
      }
      if (run !== matchRunRef.current) return;
      setTicket(nextTicket);

      while (run === matchRunRef.current) {
        const current = nextTicket.status === "matched"
          ? nextTicket
          : await jsonRequest<MatchTicket>(`${MATCH_URL}/v1/matchmaking/tickets/${nextTicket.id}`);
        if (run !== matchRunRef.current) return;
        setTicket(current);
        if (current.status === "matched" && current.assignment) {
          connectRoomRef.current(current.assignment);
          return;
        }
        await wait(400);
      }
    } catch (error) {
      if (run !== matchRunRef.current) return;
      if (error instanceof ApiError && error.status === 401) {
        setPlayer(null);
        setStage("auth");
        setAuthError("登录状态已失效，请重新登录");
      } else {
        setNetworkError("匹配服务暂时不可用，请稍后重试");
        setStage("lobby");
      }
    }
  };

  const startAIChallenge = async () => {
    const run = ++matchRunRef.current;
    setPlayMode("ai");
    setNetworkError("");
    setTicket(null);
    setStage("connecting");
    try {
      let nextTicket: MatchTicket;
      try {
        nextTicket = await jsonRequest<MatchTicket>(`${MATCH_URL}/v1/matchmaking/ai`, {
          method: "POST",
          body: JSON.stringify({ region: "cn-east", difficulty }),
        });
      } catch (error) {
        if (error instanceof ApiError && error.status === 409 && (error.body as MatchTicket)?.assignment) {
          nextTicket = error.body as MatchTicket;
        } else {
          throw error;
        }
      }
      if (run !== matchRunRef.current) return;
      setTicket(nextTicket);
      if (!nextTicket.assignment) throw new Error("AI room assignment missing");
      connectRoomRef.current(nextTicket.assignment);
    } catch (error) {
      if (run !== matchRunRef.current) return;
      if (error instanceof ApiError && error.status === 401) {
        setPlayer(null);
        setStage("auth");
        setAuthError("登录状态已失效，请重新登录");
      } else {
        setNetworkError("AI 房间暂时不可用，请稍后重试");
        setStage("lobby");
      }
    }
  };

  const startSelectedMode = () => {
    if (playMode === "ai") void startAIChallenge();
    else void startMatching();
  };

  const cancelMatching = async () => {
    matchRunRef.current += 1;
    const current = ticket;
    setTicket(null);
    setStage("lobby");
    if (current?.status === "waiting") {
      try {
        await jsonRequest(`${MATCH_URL}/v1/matchmaking/tickets/${current.id}`, { method: "DELETE" });
      } catch {
        setNetworkError("匹配已在本地取消，服务端队列稍后会自动清理");
      }
    }
  };

  const leaveFinishedRoom = () => {
    closeRoom();
    setTicket(null);
    setNetworkError("");
    previousScoreRef.current = 0;
    setStage("lobby");
  };

  const isAIMatch = playMode === "ai" || Boolean(opponentPlayer.isBot);
  const winner = localPlayer.score === opponentPlayer.score
    ? "平局！"
    : localPlayer.score > opponentPlayer.score
      ? "你赢了！"
      : `${opponentPlayer.displayName || "对手"} 获胜`;
  const accuracy = localPlayer.hits + localPlayer.mistakes === 0
    ? 100
    : Math.round((localPlayer.hits / (localPlayer.hits + localPlayer.mistakes)) * 100);
  const roomVisible = stage === "room" && Boolean(snapshot);

  return (
    <main className="game-shell">
      <div className="noise" />
      <header className="topbar">
        <button className="brand" type="button" onClick={() => player && snapshot?.phase !== "playing" && setStage("lobby")} aria-label="返回游戏大厅">
          <span className="brand-mark">T!</span>
          <span><strong>TYPE RUSH</strong><small>重力打字对决</small></span>
        </button>
        <div className="mode-chip">
          <span className={`live-dot ${connected || stage === "lobby" ? "" : "waiting"}`} />
          {roomVisible ? `${isAIMatch ? "AI 训练房" : "房间"} ${snapshot?.roomId.slice(-6)}` : stage === "queue" ? "正在寻找真实玩家" : stage === "connecting" && playMode === "ai" ? "正在创建 AI 房间" : player ? "对战大厅" : "玩家入口"}
        </div>
        <div className="topbar-actions">
          {player && <div className="player-chip"><span>{player.displayName.slice(0, 1).toUpperCase()}</span><div><strong>{player.displayName}</strong><small>{player.rating} RATING</small></div></div>}
          {player && <button className="logout-button" type="button" onClick={logout}>退出</button>}
          <button className="icon-button" type="button" onClick={() => setSettingsOpen(true)} aria-label="打开游戏设置"><span aria-hidden="true">⚙</span></button>
        </div>
      </header>

      <section ref={arenaRef} className={`arena ${roomVisible ? "arena-live" : ""}`} aria-label="单词对战场" onClick={() => snapshot?.phase === "playing" && inputRef.current?.focus()}>
        <div className="arena-grid" />
        <div className="horizon-glow" />
        {!roomVisible && DECORATIVE_WORDS.map((item) => (
          <span className="demo-word" key={item.word} style={{ left: `${item.x}%`, top: `${item.y}%`, transform: `rotate(${item.r}deg)`, animationDelay: item.delay }}>{item.word}</span>
        ))}

        {stage === "boot" && <div className="connection-screen"><div className="match-spinner" /><h1>正在检查登录状态</h1><p>连接玩家平台…</p></div>}

        {stage === "auth" && <AuthPanel mode={authMode} busy={authBusy} error={authError} onModeChange={(mode) => { setAuthMode(mode); setAuthError(""); }} onSubmit={submitAuth} />}

        {stage === "lobby" && (
          <div className="start-panel lobby-panel">
            <div className="eyebrow"><span /> CHOOSE YOUR BATTLE</div>
            <h1>选择模式，<em>打出你的节奏。</em></h1>
            <p className="lead">匹配真人，或立即挑战由 Room Server 驱动的 AI。两种模式都使用 60 秒权威计时与服务端计分。</p>
            <div className="mode-picker" aria-label="选择游戏模式">
              <button type="button" className={playMode === "online" ? "selected" : ""} onClick={() => setPlayMode("online")}>
                <span className="mode-icon">VS</span><span><strong>真人对战</strong><small>在线匹配一名玩家</small></span>
              </button>
              <button type="button" className={playMode === "ai" ? "selected ai-selected" : ""} onClick={() => setPlayMode("ai")}>
                <span className="mode-icon ai-icon">AI</span><span><strong>个人模式</strong><small>立即挑战智能对手</small></span><b>NEW</b>
              </button>
            </div>
            <div className="difficulty-picker" aria-label="选择难度">
              {(Object.keys(DIFFICULTIES) as Difficulty[]).map((level) => (
                <button type="button" key={level} className={difficulty === level ? "selected" : ""} onClick={() => setDifficulty(level)}>
                  <span className="difficulty-dot" style={{ background: DIFFICULTIES[level].accent }} />
                  <span><strong>{DIFFICULTIES[level].label}</strong><small>{DIFFICULTIES[level].tag}</small></span>
                  {level === "normal" && <b>推荐</b>}
                </button>
              ))}
            </div>
            {networkError && <div className="lobby-error" role="alert">{networkError}</div>}
            <button className={`start-button ${playMode === "ai" ? "ai-start" : ""}`} type="button" onClick={startSelectedMode}><span>{playMode === "ai" ? "挑战 AI" : "寻找真人对手"}</span><kbd>{playMode === "ai" ? "SOLO" : "1V1"}</kbd><i aria-hidden="true">→</i></button>
            <div className="quick-rules">{playMode === "ai" ? <><span><b>01</b> 选择难度</span><span><b>02</b> AI 即刻就绪</span><span><b>03</b> 战绩正常记录</span></> : <><span><b>01</b> 进入匹配队列</span><span><b>02</b> 匹配真实玩家</span><span><b>03</b> 凭证直达房间</span></>}</div>
          </div>
        )}

        {stage === "queue" && (
          <div className="connection-screen queue-screen">
            <div className="match-radar"><span /><i /></div>
            <span className="connection-kicker">MATCHMAKING</span>
            <h1>正在寻找对手</h1>
            <p>{DIFFICULTIES[difficulty].label}难度 · 中国东部 · 已等待 {queueSeconds} 秒</p>
            <div className="queue-ticket">匹配票据 <code>{ticket?.id?.slice(-10) ?? "正在创建"}</code></div>
            <button className="secondary-button queue-cancel" type="button" onClick={cancelMatching}>取消匹配</button>
          </div>
        )}

        {stage === "connecting" && (
          <div className="connection-screen">
            <div className="match-spinner" />
            <span className="connection-kicker">ROOM ASSIGNED</span>
            <h1>{connected ? "正在同步房间" : playMode === "ai" ? "正在唤醒 AI 对手" : "正在连接房间服"}</h1>
            <p>{assignment ? `${isAIMatch ? "AI 房间" : "房间"} ${assignment.roomId.slice(-10)} · 自动重连已开启` : playMode === "ai" ? "正在分配个人挑战房间" : "正在获取房间凭证"}</p>
            {networkError && <div className="lobby-error" role="alert">{networkError}</div>}
          </div>
        )}

        {roomVisible && (
          <>
            <div className="shared-match-clock">
              <span className="match-format">{isAIMatch ? "SOLO" : "1V1"}</span>
              <div className={`timer-ring ${timeLeft <= 10 ? "urgent" : ""}`} style={{ "--timer-progress": `${timerProgress}deg` } as CSSProperties} aria-label={`剩余 ${timeLeft} 秒`}>
                <div><strong>{timeLeft}</strong><span>秒</span></div>
              </div>
              <span className="match-format">{isAIMatch ? "AI 权威模拟" : "服务端计时"}</span>
            </div>
            <div className="duel-stage">
              <BattleBoard player={localPlayer} words={localWords} local inputDisplay={localInputDisplay} finished={snapshot?.phase === "finished"} onClear={() => sendKey("Escape")} />
              <div className="duel-divider" aria-hidden="true"><span>VS</span></div>
              <BattleBoard player={opponentPlayer} words={opponentWords} local={false} inputDisplay={opponentInputDisplay} finished={snapshot?.phase === "finished"} />
            </div>
            {callout && effectsOn && <div className="score-callout">{callout}</div>}
            {!connected && snapshot?.phase !== "finished" && <div className="reconnect-banner">连接中断，正在返回原房间…</div>}

            {snapshot?.phase === "waiting" && (
              <div className="room-state-screen"><div className="match-spinner" /><span className="connection-kicker">ROOM READY</span><h2>{isAIMatch ? "AI 已经就绪" : "等待双方进入"}</h2><p>{isAIMatch ? "正在同步你的准备状态" : "已自动发送准备状态"}</p></div>
            )}
            {snapshot?.phase === "countdown" && (
              <div className="countdown-screen"><span>GET READY</span><strong key={countdown}>{countdown || "GO!"}</strong><p>双方已就绪，房间服即将开局</p></div>
            )}
            {snapshot?.phase === "finished" && (
              <div className="result-screen">
                <div className={`result-badge ${localPlayer.score >= opponentPlayer.score ? "winner" : ""}`}>{localPlayer.score >= opponentPlayer.score ? "★" : "↻"}</div>
                <span className="result-kicker">{isAIMatch ? "AI CHALLENGE COMPLETE" : "MATCH COMPLETE"}</span>
                <h2>{winner}</h2>
                <div className="final-score"><div><span>{localPlayer.displayName}</span><strong>{localPlayer.score.toLocaleString()}</strong></div><b>:</b><div><span>{opponentPlayer.displayName}</span><strong>{opponentPlayer.score.toLocaleString()}</strong></div></div>
                <div className="match-stats"><span><strong>{localPlayer.hits}</strong> 击中</span><span><strong>{accuracy}%</strong> 准确率</span><span><strong>×{localPlayer.bestCombo}</strong> 最高连击</span></div>
                <div className="result-actions"><button className="start-button compact" type="button" onClick={() => { leaveFinishedRoom(); window.setTimeout(startSelectedMode, 0); }}>{isAIMatch ? "再挑战一局" : "再匹配一局"} <i>→</i></button><button className="secondary-button" type="button" onClick={leaveFinishedRoom}>返回大厅</button></div>
              </div>
            )}
          </>
        )}

        <input
          ref={inputRef}
          className="keyboard-capture"
          aria-label="输入下落的英文单词"
          autoCapitalize="none"
          autoComplete="off"
          spellCheck={false}
          onInput={(event) => {
            const value = event.currentTarget.value.toLowerCase().replace(/[^a-z]/g, "");
            for (const letter of value) sendKey(letter);
            event.currentTarget.value = "";
          }}
          onKeyDown={(event) => {
            if (event.key === "Escape") sendKey("Escape");
            if (event.key === "Backspace") { event.preventDefault(); sendKey("Backspace"); }
          }}
        />
      </section>

      <footer>
        <span><kbd>A–Z</kbd> 输入</span><span><kbd>⌫</kbd> 退格</span><span><kbd>ESC</kbd> 清除目标</span>
        <p>{roomVisible ? `ROOM ${snapshot?.roomId.slice(-8)} · ${snapshot?.phase === "finished" ? "比赛已结束" : connected ? "实时连接" : "重连中"}` : "TIP：相同首字母会保持候选，继续输入即可锁定"}</p>
      </footer>

      {settingsOpen && (
        <div className="settings-backdrop" role="presentation" onMouseDown={() => setSettingsOpen(false)}>
          <section className="settings-panel" role="dialog" aria-modal="true" aria-labelledby="settings-title" onMouseDown={(event) => event.stopPropagation()}>
            <button className="settings-close" type="button" onClick={() => setSettingsOpen(false)} aria-label="关闭设置">×</button>
            <span className="settings-kicker">GAME SETUP</span><h2 id="settings-title">游戏设置</h2>
            <div className="setting-row"><div><strong>音效</strong><small>输入、得分与倒计时提示</small></div><button className={`toggle ${soundOn ? "on" : ""}`} type="button" onClick={() => setSoundOn((value) => !value)} aria-pressed={soundOn}><span /></button></div>
            <div className="setting-row"><div><strong>视觉特效</strong><small>得分反馈与动效</small></div><button className={`toggle ${effectsOn ? "on" : ""}`} type="button" onClick={() => setEffectsOn((value) => !value)} aria-pressed={effectsOn}><span /></button></div>
            <div className="server-rule-note"><strong>线上对局规则</strong><p>时长固定为 60 秒。倒计时、单词计划和分数均由 Room Server 控制，客户端设置无法改变比赛结果。</p></div>
            <button className="save-settings" type="button" onClick={() => setSettingsOpen(false)}>完成</button>
          </section>
        </div>
      )}
    </main>
  );
}
