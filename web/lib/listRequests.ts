/**
 * Bound fan-out for pages which need a project or canvas per row. A waiting
 * request owns no slot, so changing a filter can discard it without a fetch.
 * Single-item reads and mutations stay outside this queue.
 */
export function createListQueue(limit = 6) {
  if (!Number.isInteger(limit) || limit < 1) throw new RangeError("Expected a positive concurrency limit");
  let active = 0;
  const waiting = new Set<() => void>();

  return async function enqueue<T>(signal: AbortSignal, load: () => Promise<T>): Promise<T> {
    signal.throwIfAborted();
    if (active < limit) {
      active++;
    } else {
      await new Promise<void>((resolve, reject) => {
        const start = () => {
          signal.removeEventListener("abort", cancel);
          waiting.delete(start);
          resolve();
        };
        const cancel = () => {
          waiting.delete(start);
          reject(signal.reason);
        };
        waiting.add(start);
        signal.addEventListener("abort", cancel, { once: true });
      });
    }
    try {
      signal.throwIfAborted();
      return await load();
    } finally {
      // Transfer this slot directly to the oldest waiter before admitting new reads.
      const next = waiting.values().next();
      if (next.done) active--;
      else next.value();
    }
  };
}

export const listRequest = createListQueue();
