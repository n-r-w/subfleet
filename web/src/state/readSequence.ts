// The tab orders REST samples that can differ at the same durable cursor.
let sequence = 0;

// Allocate at request start so a slow response cannot outrank a newer sample.
export function nextReadSequence() {
  return ++sequence;
}
