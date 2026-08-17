export type MatchPhase = "idle" | "countdown" | "playing" | "paused" | "finished";
export type ParticipantSlot = "local" | "opponent";
export type ParticipantConnection = "local" | "simulated" | "online";

export type ParticipantSnapshot = {
  slot: ParticipantSlot;
  displayName: string;
  score: number;
  combo: number;
  typedPrefix: string;
  activeWordId: number | null;
  connection: ParticipantConnection;
};

export type MatchSnapshot = {
  phase: MatchPhase;
  durationSeconds: number;
  remainingSeconds: number;
  participants: Record<ParticipantSlot, ParticipantSnapshot>;
};

export function createMatchSnapshot(
  phase: MatchPhase,
  durationSeconds: number,
  remainingSeconds: number,
  local: Omit<ParticipantSnapshot, "slot">,
  opponent: Omit<ParticipantSnapshot, "slot">,
): MatchSnapshot {
  return {
    phase,
    durationSeconds,
    remainingSeconds,
    participants: {
      local: { slot: "local", ...local },
      opponent: { slot: "opponent", ...opponent },
    },
  };
}
