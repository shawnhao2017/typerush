export type PrefixWord = {
  id: number;
  text: string;
};

export function resolvePrefixMatch<T extends PrefixWord>(words: T[], prefix: string) {
  const candidates = prefix ? words.filter((word) => word.text.startsWith(prefix)) : [];
  const exactMatch = candidates.find((word) => word.text === prefix) ?? null;

  return {
    candidates,
    exactMatch,
    lockId: !exactMatch && candidates.length === 1 ? candidates[0].id : null,
  };
}
