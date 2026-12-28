/** Hours as people say them. */
export function span(hours: number): string {
  if (hours === 1) return "1 hour";
  return hours >= 48 && hours % 24 === 0 ? `${hours / 24} days` : `${hours} hours`;
}

const USUAL = [1, 2, 4, 8, 12, 24, 48, 72, 168, 336, 720, 2160, 8760];

/** The usual lengths of time up to a limit, with the limit itself and what is chosen already. */
export function lengths(most: number, chosen = most): number[] {
  return [...new Set([...USUAL, most, chosen])].filter((h) => h >= 1 && h <= most).sort((a, b) => a - b);
}
