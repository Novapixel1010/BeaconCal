export const VISITOR_PASSWORD_MIN = 8;
export const VISITOR_PASSWORD_MAX = 12;

/** Character count as the server counts it (Unicode code points, not UTF-16 units). */
export function charCount(s: string): number {
  return [...s].length;
}

export function isValidVisitorPassword(s: string): boolean {
  const n = charCount(s);
  return n >= VISITOR_PASSWORD_MIN && n <= VISITOR_PASSWORD_MAX;
}
