/** Identifies the daemon that produced a REST continuity proof. */
export function bootIdFromCut(cut?: string): string | undefined {
  const end = cut?.indexOf(':') ?? -1;
  return end > 0 ? cut?.slice(0, end) : undefined;
}
