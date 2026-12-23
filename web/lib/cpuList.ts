/** Number of CPUs in a list such as "0-5,12-17"; null when the list is not valid. */
export function countCpus(list: string): number | null {
  const seen = new Set<number>();
  for (const part of list.split(",")) {
    const m = /^\s*(\d{1,5})(?:-(\d{1,5}))?\s*$/.exec(part);
    if (!m) return null;
    const from = Number(m[1]);
    const to = m[2] === undefined ? from : Number(m[2]);
    if (to < from) return null;
    for (let i = from; i <= to; i++) seen.add(i);
  }
  return seen.size;
}
