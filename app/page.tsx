"use client";

import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type CSSProperties,
} from "react";
import { resolvePrefixMatch } from "./prefix-matching";
import { pickWeightedWord } from "./word-banks";

type Difficulty = "easy" | "normal" | "hard";
type GameStatus = "idle" | "countdown" | "playing" | "paused" | "finished";

type FlyingWord = {
  id: number;
  text: string;
  x: number;
  y: number;
  vx: number;
  vy: number;
  rotation: number;
  spin: number;
  points: number;
  bonus: boolean;
};

type Particle = {
  id: number;
  x: number;
  y: number;
  dx: number;
  dy: number;
  color: string;
};

const DIFFICULTIES = {
  easy: {
    label: "轻松",
    tag: "短词 65% · 混合",
    spawnMs: 1450,
    gravity: 9.8,
    maxWords: 6,
    rivalMs: [3100, 4200],
    basePoints: 80,
    accent: "#58e6c2",
    rival: "MOMO",
  },
  normal: {
    label: "标准",
    tag: "中词 55% · 混合",
    spawnMs: 1080,
    gravity: 13.5,
    maxWords: 8,
    rivalMs: [2200, 3100],
    basePoints: 100,
    accent: "#ffd166",
    rival: "NOVA",
  },
  hard: {
    label: "狂热",
    tag: "长词 65% · 混合",
    spawnMs: 760,
    gravity: 17.5,
    maxWords: 10,
    rivalMs: [1450, 2150],
    basePoints: 130,
    accent: "#ff6b6b",
    rival: "VOID",
  },
} as const;

const DECORATIVE_WORDS = [
  { word: "flash", x: 14, y: 23, r: -9, delay: "0s" },
  { word: "gravity", x: 76, y: 27, r: 7, delay: "-1.8s" },
  { word: "combo", x: 18, y: 66, r: 5, delay: "-0.7s" },
  { word: "rocket", x: 81, y: 72, r: -6, delay: "-2.7s" },
];

export default function Home() {
  const [status, setStatus] = useState<GameStatus>("idle");
  const [difficulty, setDifficulty] = useState<Difficulty>("normal");
  const [duration, setDuration] = useState(90);
  const [timeLeft, setTimeLeft] = useState(90);
  const [countdown, setCountdown] = useState(3);
  const [words, setWords] = useState<FlyingWord[]>([]);
  const [typed, setTyped] = useState("");
  const [lockedId, setLockedId] = useState<number | null>(null);
  const [playerScore, setPlayerScore] = useState(0);
  const [rivalScore, setRivalScore] = useState(0);
  const [playerCombo, setPlayerCombo] = useState(0);
  const [rivalCombo, setRivalCombo] = useState(0);
  const [bestCombo, setBestCombo] = useState(0);
  const [hits, setHits] = useState(0);
  const [mistakes, setMistakes] = useState(0);
  const [particles, setParticles] = useState<Particle[]>([]);
  const [callout, setCallout] = useState("");
  const [soundOn, setSoundOn] = useState(true);
  const [effectsOn, setEffectsOn] = useState(true);
  const [settingsOpen, setSettingsOpen] = useState(false);
  const [wrongPulse, setWrongPulse] = useState(false);

  const inputRef = useRef<HTMLInputElement>(null);
  const audioRef = useRef<AudioContext | null>(null);
  const wordsRef = useRef<FlyingWord[]>([]);
  const statusRef = useRef<GameStatus>("idle");
  const typedRef = useRef("");
  const lockedRef = useRef<number | null>(null);
  const idRef = useRef(1);
  const particleIdRef = useRef(1);
  const comboRef = useRef(0);
  const rivalComboRef = useRef(0);
  const lastSpawnRef = useRef(0);

  const config = DIFFICULTIES[difficulty];
  const accuracy = hits + mistakes === 0 ? 100 : Math.round((hits / (hits + mistakes)) * 100);
  const winner =
    playerScore === rivalScore ? "平局！" : playerScore > rivalScore ? "你赢了！" : `${config.rival} 获胜`;

  const syncWords = useCallback((next: FlyingWord[]) => {
    wordsRef.current = next;
    setWords(next);
  }, []);

  useEffect(() => {
    statusRef.current = status;
  }, [status]);

  useEffect(() => {
    typedRef.current = typed;
  }, [typed]);

  useEffect(() => {
    lockedRef.current = lockedId;
  }, [lockedId]);

  const tone = useCallback(
    (frequency: number, length = 0.08, type: OscillatorType = "sine") => {
      if (!soundOn || typeof window === "undefined") return;
      try {
        const AudioCtor = window.AudioContext;
        const audio = audioRef.current ?? new AudioCtor();
        audioRef.current = audio;
        const oscillator = audio.createOscillator();
        const gain = audio.createGain();
        oscillator.type = type;
        oscillator.frequency.setValueAtTime(frequency, audio.currentTime);
        gain.gain.setValueAtTime(0.08, audio.currentTime);
        gain.gain.exponentialRampToValueAtTime(0.001, audio.currentTime + length);
        oscillator.connect(gain);
        gain.connect(audio.destination);
        oscillator.start();
        oscillator.stop(audio.currentTime + length);
      } catch {
        // Audio is an enhancement; gameplay remains fully functional without it.
      }
    },
    [soundOn],
  );

  const createWord = useCallback((): FlyingWord => {
    const existing = new Set(wordsRef.current.map((word) => word.text));
    const text = pickWeightedWord(difficulty, existing);
    const edge = Math.floor(Math.random() * 3);
    let x = 10 + Math.random() * 80;
    let y = -8;
    let vx = -4 + Math.random() * 8;
    let vy = -2 + Math.random() * 4;

    if (edge === 1) {
      x = -12;
      y = 12 + Math.random() * 29;
      vx = 19 + Math.random() * 9;
      vy = -7 + Math.random() * 5;
    } else if (edge === 2) {
      x = 112;
      y = 12 + Math.random() * 29;
      vx = -19 - Math.random() * 9;
      vy = -7 + Math.random() * 5;
    }

    const bonus = Math.random() < 0.13;
    return {
      id: idRef.current++,
      text,
      x,
      y,
      vx,
      vy,
      rotation: -10 + Math.random() * 20,
      spin: -5 + Math.random() * 10,
      points: config.basePoints * (bonus ? 2 : 1),
      bonus,
    };
  }, [config.basePoints, difficulty]);

  const clearTarget = useCallback(() => {
    typedRef.current = "";
    lockedRef.current = null;
    setTyped("");
    setLockedId(null);
  }, []);

  const burst = useCallback(
    (word: FlyingWord, color: string) => {
      if (!effectsOn) return;
      const next = Array.from({ length: 12 }, (_, index) => ({
        id: particleIdRef.current++,
        x: word.x,
        y: word.y,
        dx: Math.cos((index / 12) * Math.PI * 2) * (34 + Math.random() * 42),
        dy: Math.sin((index / 12) * Math.PI * 2) * (34 + Math.random() * 42),
        color,
      }));
      setParticles((current) => [...current.slice(-24), ...next]);
      window.setTimeout(() => {
        const ids = new Set(next.map((particle) => particle.id));
        setParticles((current) => current.filter((particle) => !ids.has(particle.id)));
      }, 650);
    },
    [effectsOn],
  );

  const playerHit = useCallback(
    (word: FlyingWord) => {
      const liveWord = wordsRef.current.find((item) => item.id === word.id);
      if (!liveWord) {
        clearTarget();
        return;
      }
      syncWords(wordsRef.current.filter((item) => item.id !== word.id));
      const nextCombo = comboRef.current + 1;
      comboRef.current = nextCombo;
      const comboBonus = Math.min(nextCombo - 1, 10) * 10;
      setPlayerScore((score) => score + word.points + comboBonus);
      setPlayerCombo(nextCombo);
      setBestCombo((best) => Math.max(best, nextCombo));
      setHits((count) => count + 1);
      setCallout(word.bonus ? "BONUS ×2" : nextCombo >= 3 ? `${nextCombo} COMBO` : `+${word.points + comboBonus}`);
      window.setTimeout(() => setCallout(""), 520);
      tone(word.bonus ? 880 : 620 + Math.min(nextCombo, 8) * 32, 0.11, "triangle");
      burst(word, word.bonus ? "#ffd166" : "#58e6c2");
      clearTarget();
    },
    [burst, clearTarget, syncWords, tone],
  );

  const registerMistake = useCallback(() => {
    comboRef.current = 0;
    setPlayerCombo(0);
    setMistakes((count) => count + 1);
    setWrongPulse(true);
    window.setTimeout(() => setWrongPulse(false), 180);
    tone(145, 0.12, "sawtooth");
  }, [tone]);

  const stepBack = useCallback(() => {
    if (statusRef.current !== "playing") return;
    const nextPrefix = typedRef.current.slice(0, -1);
    typedRef.current = nextPrefix;
    setTyped(nextPrefix);

    if (!nextPrefix) {
      lockedRef.current = null;
      setLockedId(null);
      return;
    }

    const { lockId } = resolvePrefixMatch(wordsRef.current, nextPrefix);
    lockedRef.current = lockId;
    setLockedId(lockId);
  }, []);

  const processLetter = useCallback(
    (letter: string) => {
      if (statusRef.current !== "playing") return;
      const currentWords = wordsRef.current;
      const nextTyped = `${typedRef.current}${letter}`;
      const lockedTarget = currentWords.find((word) => word.id === lockedRef.current);

      if (lockedTarget) {
        if (!lockedTarget.text.startsWith(nextTyped)) {
          registerMistake();
          clearTarget();
          return;
        }
        typedRef.current = nextTyped;
        setTyped(nextTyped);
        tone(330 + nextTyped.length * 24, 0.035, "square");
        if (nextTyped === lockedTarget.text) playerHit(lockedTarget);
        return;
      }

      const resolution = resolvePrefixMatch(currentWords, nextTyped);
      const candidates = resolution.candidates.sort((a, b) => b.y - a.y);

      if (!candidates.length) {
        registerMistake();
        clearTarget();
        return;
      }

      typedRef.current = nextTyped;
      setTyped(nextTyped);
      tone(330 + nextTyped.length * 24, 0.035, "square");

      if (resolution.exactMatch) {
        playerHit(resolution.exactMatch);
        return;
      }

      lockedRef.current = resolution.lockId;
      setLockedId(resolution.lockId);
    },
    [clearTarget, playerHit, registerMistake, tone],
  );

  const finishGame = useCallback(() => {
    statusRef.current = "finished";
    setStatus("finished");
    clearTarget();
    tone(392, 0.26, "triangle");
  }, [clearTarget, tone]);

  const startGame = useCallback(() => {
    syncWords([]);
    setPlayerScore(0);
    setRivalScore(0);
    comboRef.current = 0;
    rivalComboRef.current = 0;
    setPlayerCombo(0);
    setRivalCombo(0);
    setBestCombo(0);
    setHits(0);
    setMistakes(0);
    setTimeLeft(duration);
    setCountdown(3);
    setCallout("");
    clearTarget();
    statusRef.current = "countdown";
    setStatus("countdown");
    tone(320, 0.08, "square");
    window.setTimeout(() => inputRef.current?.focus(), 40);
  }, [clearTarget, duration, syncWords, tone]);

  useEffect(() => {
    if (status !== "countdown") return;
    const timer = window.setTimeout(() => {
      if (countdown <= 1) {
        const initial = [createWord(), createWord(), createWord()];
        syncWords(initial);
        lastSpawnRef.current = performance.now();
        statusRef.current = "playing";
        setCountdown(0);
        setStatus("playing");
        tone(720, 0.16, "triangle");
        inputRef.current?.focus();
      } else {
        setCountdown((value) => value - 1);
        tone(360, 0.08, "square");
      }
    }, 700);
    return () => window.clearTimeout(timer);
  }, [countdown, createWord, status, syncWords, tone]);

  useEffect(() => {
    if (status !== "playing") return;
    const timer = window.setInterval(() => {
      setTimeLeft((current) => {
        if (current <= 1) {
          window.clearInterval(timer);
          finishGame();
          return 0;
        }
        return current - 1;
      });
    }, 1000);
    return () => window.clearInterval(timer);
  }, [finishGame, status]);

  useEffect(() => {
    if (status !== "playing") return;
    let lastFrame = performance.now();
    const physics = window.setInterval(() => {
      const now = performance.now();
      const dt = Math.min((now - lastFrame) / 1000, 0.06);
      lastFrame = now;
      let missedTarget = false;
      const next: FlyingWord[] = [];

      for (const word of wordsRef.current) {
        let x = word.x + word.vx * dt;
        let vx = word.vx;
        const vy = word.vy + config.gravity * dt;
        const y = word.y + vy * dt;

        if (x < 3 && vx < 0) {
          x = 3;
          vx *= -0.72;
        } else if (x > 97 && vx > 0) {
          x = 97;
          vx *= -0.72;
        }

        if (y > 108) {
          if (word.id === lockedRef.current) missedTarget = true;
          continue;
        }
        next.push({
          ...word,
          x,
          y,
          vx,
          vy,
          rotation: word.rotation + word.spin * dt,
        });
      }

      if (now - lastSpawnRef.current >= config.spawnMs && next.length < config.maxWords) {
        lastSpawnRef.current = now;
        wordsRef.current = next;
        next.push(createWord());
      }
      syncWords(next);

      if (typedRef.current && lockedRef.current === null) {
        const { candidates: remainingCandidates, lockId } = resolvePrefixMatch(next, typedRef.current);
        if (remainingCandidates.length === 1) {
          lockedRef.current = lockId;
          setLockedId(lockId);
        } else if (remainingCandidates.length === 0) {
          missedTarget = true;
        }
      }

      if (missedTarget) {
        clearTarget();
        registerMistake();
        setCallout("TOO LATE");
        window.setTimeout(() => setCallout(""), 480);
      }
    }, 32);
    return () => window.clearInterval(physics);
  }, [clearTarget, config.gravity, config.maxWords, config.spawnMs, createWord, registerMistake, status, syncWords]);

  useEffect(() => {
    if (status !== "playing") return;
    let cancelled = false;
    let timer = 0;
    const schedule = () => {
      const [minimum, maximum] = config.rivalMs;
      timer = window.setTimeout(() => {
        if (cancelled || statusRef.current !== "playing") return;
        const candidates = wordsRef.current.filter((word) => word.id !== lockedRef.current);
        if (candidates.length) {
          const target = [...candidates].sort((a, b) => b.y - a.y)[0];
          const remainingWords = wordsRef.current.filter((word) => word.id !== target.id);
          syncWords(remainingWords);
          if (typedRef.current && lockedRef.current === null) {
            const { candidates: remainingCandidates, lockId } = resolvePrefixMatch(remainingWords, typedRef.current);
            if (remainingCandidates.length === 1) {
              lockedRef.current = lockId;
              setLockedId(lockId);
            }
          }
          const nextCombo = rivalComboRef.current + 1;
          rivalComboRef.current = nextCombo;
          setRivalCombo(nextCombo);
          setRivalScore((score) => score + target.points + Math.min(nextCombo - 1, 8) * 6);
          burst(target, "#ff6b6b");
          tone(205, 0.055, "sine");
        } else {
          rivalComboRef.current = 0;
          setRivalCombo(0);
        }
        schedule();
      }, minimum + Math.random() * (maximum - minimum));
    };
    schedule();
    return () => {
      cancelled = true;
      window.clearTimeout(timer);
    };
  }, [burst, config.rivalMs, status, syncWords, tone]);

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.target === inputRef.current) return;
      if (event.key === "Enter" && (statusRef.current === "idle" || statusRef.current === "finished")) {
        startGame();
        return;
      }
      if (event.key === "Escape") clearTarget();
      if (event.key === "Backspace") {
        event.preventDefault();
        stepBack();
      }
      if (/^[a-zA-Z]$/.test(event.key)) processLetter(event.key.toLowerCase());
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [clearTarget, processLetter, startGame, stepBack]);

  const timerProgress = Math.max(0, (timeLeft / duration) * 360);
  const visibleStatus = status === "playing" || status === "paused";

  const inputDisplay = useMemo(() => {
    const { candidates } = resolvePrefixMatch(words, typed);
    const target = words.find((word) => word.id === lockedId) ?? (candidates.length === 1 ? candidates[0] : null);
    if (!target && candidates.length > 1) return `${typed}… · ${candidates.length} 个候选`;
    if (!target) return "开始输入来锁定单词";
    return `${typed}${target.text.slice(typed.length).replaceAll(/./g, "·")}`;
  }, [lockedId, typed, words]);

  return (
    <main className="game-shell">
      <div className="noise" />
      <header className="topbar">
        <button className="brand" type="button" onClick={() => status !== "playing" && setStatus("idle")} aria-label="返回开始页">
          <span className="brand-mark">T!</span>
          <span>
            <strong>TYPE RUSH</strong>
            <small>重力打字对决</small>
          </span>
        </button>
        <div className="mode-chip">
          <span className="live-dot" />
          1V1 对战电脑
        </div>
        <button className="icon-button" type="button" onClick={() => setSettingsOpen(true)} aria-label="打开游戏设置">
          <span aria-hidden="true">⚙</span>
        </button>
      </header>

      <section
        className={`arena ${wrongPulse ? "arena-wrong" : ""} ${visibleStatus ? "arena-live" : ""}`}
        aria-label="单词对战场"
        onClick={() => inputRef.current?.focus()}
      >
        <div className="arena-grid" />
        <div className="horizon-glow" />
        {!visibleStatus && status !== "countdown" &&
          DECORATIVE_WORDS.map((item) => (
            <span
              className="demo-word"
              key={item.word}
              style={{
                left: `${item.x}%`,
                top: `${item.y}%`,
                transform: `rotate(${item.r}deg)`,
                animationDelay: item.delay,
              }}
            >
              {item.word}
            </span>
          ))}

        {visibleStatus && (
          <>
            <div className="match-hud">
              <div className="player-card player-you">
                <div className="avatar">YOU</div>
                <div>
                  <span className="player-label">你</span>
                  <strong>{playerScore.toLocaleString()}</strong>
                </div>
                <span className={`combo-pill ${playerCombo >= 3 ? "is-hot" : ""}`}>×{Math.max(playerCombo, 1)}</span>
              </div>
              <div
                className={`timer-ring ${timeLeft <= 10 ? "urgent" : ""}`}
                style={{ "--timer-progress": `${timerProgress}deg` } as CSSProperties}
                aria-label={`剩余 ${timeLeft} 秒`}
              >
                <div>
                  <strong>{timeLeft}</strong>
                  <span>秒</span>
                </div>
              </div>
              <div className="player-card player-rival">
                <span className={`combo-pill rival-combo ${rivalCombo >= 3 ? "is-hot" : ""}`}>×{Math.max(rivalCombo, 1)}</span>
                <div>
                  <span className="player-label">{config.rival}</span>
                  <strong>{rivalScore.toLocaleString()}</strong>
                </div>
                <div className="avatar rival-avatar">AI</div>
              </div>
            </div>

            <div className="word-layer" aria-live="polite">
              {words.map((word) => {
                const isLocked = word.id === lockedId;
                const isCandidate = Boolean(typed && lockedId === null && word.text.startsWith(typed));
                const matched = isLocked || isCandidate ? typed.length : 0;
                return (
                  <div
                    className={`flying-word ${isLocked ? "is-locked" : ""} ${isCandidate ? "is-candidate" : ""} ${word.bonus ? "is-bonus" : ""}`}
                    key={word.id}
                    style={{
                      left: `${word.x}%`,
                      top: `${word.y}%`,
                      transform: `translate(-50%, -50%) rotate(${word.rotation}deg)`,
                    }}
                  >
                    {word.bonus && <span className="bonus-tag">×2</span>}
                    <span className="word-progress">{word.text.slice(0, matched)}</span>
                    <span>{word.text.slice(matched)}</span>
                  </div>
                );
              })}
              {particles.map((particle) => (
                <span
                  className="particle"
                  key={particle.id}
                  style={{
                    left: `${particle.x}%`,
                    top: `${particle.y}%`,
                    background: particle.color,
                    "--dx": `${particle.dx}px`,
                    "--dy": `${particle.dy}px`,
                  } as CSSProperties}
                />
              ))}
            </div>

            {callout && <div className="score-callout">{callout}</div>}

            <div className="typing-dock">
              <span className="key-hint">键盘</span>
              <strong className={typed ? "has-input" : ""}>{inputDisplay}</strong>
              <button type="button" onClick={(event) => { event.stopPropagation(); clearTarget(); }} disabled={!typed}>
                ESC 清除
              </button>
            </div>

            <button
              className="pause-button"
              type="button"
              onClick={(event) => {
                event.stopPropagation();
                const next = status === "paused" ? "playing" : "paused";
                statusRef.current = next;
                setStatus(next);
                window.setTimeout(() => inputRef.current?.focus(), 30);
              }}
              aria-label={status === "paused" ? "继续游戏" : "暂停游戏"}
            >
              {status === "paused" ? "▶" : "Ⅱ"}
            </button>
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
            for (const letter of value) processLetter(letter);
            event.currentTarget.value = "";
          }}
          onKeyDown={(event) => {
            if (event.key === "Escape") clearTarget();
            if (event.key === "Backspace") {
              event.preventDefault();
              stepBack();
            }
          }}
        />

        {status === "idle" && (
          <div className="start-panel">
            <div className="eyebrow"><span /> 键盘即武器</div>
            <h1>
              抢在重力之前，
              <em>敲碎单词。</em>
            </h1>
            <p className="lead">单词会从不同方向飞入。输入完整单词即可抢分，90 秒内击败电脑对手。</p>

            <div className="difficulty-picker" aria-label="选择难度">
              {(Object.keys(DIFFICULTIES) as Difficulty[]).map((level) => (
                <button
                  type="button"
                  key={level}
                  className={difficulty === level ? "selected" : ""}
                  onClick={() => setDifficulty(level)}
                >
                  <span className="difficulty-dot" style={{ background: DIFFICULTIES[level].accent }} />
                  <span>
                    <strong>{DIFFICULTIES[level].label}</strong>
                    <small>{DIFFICULTIES[level].tag}</small>
                  </span>
                  {level === "normal" && <b>推荐</b>}
                </button>
              ))}
            </div>

            <button className="start-button" type="button" onClick={startGame}>
              <span>开始对决</span>
              <kbd>ENTER</kbd>
              <i aria-hidden="true">→</i>
            </button>

            <div className="quick-rules">
              <span><b>01</b> 输入字母锁定目标</span>
              <span><b>02</b> 连击获得额外分数</span>
              <span><b>03</b> 金色单词分数翻倍</span>
            </div>
          </div>
        )}

        {status === "countdown" && (
          <div className="countdown-screen">
            <span>GET READY</span>
            <strong key={countdown}>{countdown || "GO!"}</strong>
            <p>双手放在键盘上</p>
          </div>
        )}

        {status === "paused" && (
          <div className="pause-screen">
            <span className="pause-symbol">Ⅱ</span>
            <h2>比赛暂停</h2>
            <p>节奏先停一下，分数不会跑掉。</p>
            <button type="button" onClick={() => { statusRef.current = "playing"; setStatus("playing"); inputRef.current?.focus(); }}>
              继续比赛
            </button>
          </div>
        )}

        {status === "finished" && (
          <div className="result-screen">
            <div className={`result-badge ${playerScore >= rivalScore ? "winner" : ""}`}>
              {playerScore >= rivalScore ? "★" : "↻"}
            </div>
            <span className="result-kicker">MATCH COMPLETE</span>
            <h2>{winner}</h2>
            <div className="final-score">
              <div><span>YOU</span><strong>{playerScore.toLocaleString()}</strong></div>
              <b>:</b>
              <div><span>{config.rival}</span><strong>{rivalScore.toLocaleString()}</strong></div>
            </div>
            <div className="match-stats">
              <span><strong>{hits}</strong> 击中</span>
              <span><strong>{accuracy}%</strong> 准确率</span>
              <span><strong>×{bestCombo}</strong> 最高连击</span>
            </div>
            <div className="result-actions">
              <button className="start-button compact" type="button" onClick={startGame}>再来一局 <i>→</i></button>
              <button className="secondary-button" type="button" onClick={() => setStatus("idle")}>调整难度</button>
            </div>
          </div>
        )}
      </section>

      <footer>
        <span><kbd>A–Z</kbd> 输入</span>
        <span><kbd>⌫</kbd> 退格</span>
        <span><kbd>ESC</kbd> 切换目标</span>
        <p>TIP：优先输入靠近底部的单词</p>
      </footer>

      {settingsOpen && (
        <div className="settings-backdrop" role="presentation" onMouseDown={() => setSettingsOpen(false)}>
          <section className="settings-panel" role="dialog" aria-modal="true" aria-labelledby="settings-title" onMouseDown={(event) => event.stopPropagation()}>
            <button className="settings-close" type="button" onClick={() => setSettingsOpen(false)} aria-label="关闭设置">×</button>
            <span className="settings-kicker">GAME SETUP</span>
            <h2 id="settings-title">游戏设置</h2>
            <div className="setting-row">
              <div><strong>音效</strong><small>输入、得分与倒计时提示</small></div>
              <button className={`toggle ${soundOn ? "on" : ""}`} type="button" onClick={() => setSoundOn((value) => !value)} aria-pressed={soundOn}>
                <span />
              </button>
            </div>
            <div className="setting-row">
              <div><strong>视觉特效</strong><small>粒子爆发与失误震动</small></div>
              <button className={`toggle ${effectsOn ? "on" : ""}`} type="button" onClick={() => setEffectsOn((value) => !value)} aria-pressed={effectsOn}>
                <span />
              </button>
            </div>
            <div className="setting-block">
              <strong>单局时长</strong>
              <div className="duration-options">
                {[60, 90, 120].map((seconds) => (
                  <button
                    type="button"
                    key={seconds}
                    className={duration === seconds ? "selected" : ""}
                    onClick={() => { setDuration(seconds); setTimeLeft(seconds); }}
                    disabled={status === "playing" || status === "paused"}
                  >
                    {seconds} 秒
                  </button>
                ))}
              </div>
            </div>
            <button className="save-settings" type="button" onClick={() => setSettingsOpen(false)}>完成</button>
          </section>
        </div>
      )}
    </main>
  );
}
