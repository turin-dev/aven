import { test } from "node:test";
import assert from "node:assert/strict";
import { jsonPayload } from "../api.ts";
import { pts, rate } from "../metrics.ts";
import { createListQueue } from "../listRequests.ts";
import { chartScale, indexChart, nearestSlot } from "../chartIndex.ts";
import { createRowReader, logHistogram, streamLogLine } from "../logRows.ts";

test("a list load limits fan-out, skips cancelled waiters and hands slots back on error", async () => {
  const queue = createListQueue(2);
  const requests = Array.from({ length: 6 }, () => new AbortController());
  const started = [];
  let peak = 0, active = 0;
  const work = requests.map((controller, i) => queue(controller.signal, async () => {
    started.push(i);
    peak = Math.max(peak, ++active);
    await new Promise(resolve => setImmediate(resolve));
    active--;
    if (i === 1) throw new Error("failed");
    return i;
  }));
  requests[2].abort();
  requests[4].abort();
  const done = await Promise.allSettled(work);
  assert.equal(peak, 2);
  assert.deepEqual(started, [0, 1, 3, 5]);
  assert.deepEqual(done.map(r => r.status), ["fulfilled", "rejected", "rejected", "fulfilled", "rejected", "fulfilled"]);
  assert.equal(done[2].reason.name, "AbortError");
  assert.equal(await queue(new AbortController().signal, async () => 12), 12);
});

test("a cancelled read never reaches the HTTP client, even before it enters the queue", async () => {
  const controller = new AbortController();
  controller.abort();
  await assert.rejects(createListQueue(1)(controller.signal, async () => assert.fail()), { name: "AbortError" });
  assert.throws(() => createListQueue(0), RangeError);
});

test("chart cursor matches the nearest time slot, clamps both ends and prefers the earlier sample", () => {
  const pts = [{ t: 20, v: 3 }, { t: 10, v: 5 }, { t: 20, v: 4 }];
  const { times, values, max } = indexChart([{ points: pts }, { points: [{ t: 45, v: 2 }] }]);
  assert.deepEqual(times, [10, 20, 45]);
  assert.equal(values[0].get(20), pts[0]);
  assert.equal(max, 5);
  assert.equal(nearestSlot([], 1), null);
  assert.deepEqual([-1, 15, 16, 20, 100].map(v => nearestSlot(times, v)), [0, 0, 1, 1, 2]);
});

test("chart labels stay within the plotted extent across empty, fractional and signed data", () => {
  for (const [min, max] of [[0, 0], [0, 36.5], [0, 0.0017], [-40, 0], [-0.1, 0.75], [-120, 900]]) {
    for (const height of [54, 180, 260]) {
      const { ticks, gridTicks, lower, upper } = chartScale(min, max, height);
      assert.ok(lower <= min && upper >= max && upper > lower);
      assert.ok(ticks.includes(0));
      assert.ok(ticks.includes(gridTicks[0]) && ticks.includes(gridTicks.at(-1)));
      assert.ok(gridTicks.every(tick => tick >= lower - 1e-9 && tick <= upper + 1e-9));
      assert.equal(new Set(gridTicks).size, gridTicks.length);
    }
  }
  assert.ok(chartScale(0, 0.3, 240, 1).upper >= 1);
  assert.equal(indexChart([{ points: [{ t: 1, v: -4 }] }]).min, -4);
});

test("chart extent calculation does not pass unbounded input as function arguments", () => {
  const points = Array.from({ length: 150000 }, (_, t) => ({ t, v: t % 15 }));
  const { max, times } = indexChart([{ points }]);
  assert.equal(max, 14);
  assert.equal(nearestSlot(times, 124912.75), 124913);
});

test("a rolling stream reuses retained rows but never carries timestamps across discarded lines", () => {
  const base = new Date("2026-12-01T23:59:00Z");
  const first = { text: "00:00:03 first" };
  const continuation = { text: "  at worker" };
  const entry = { msg: "\u001b[31merror\u001b[0m from worker", t: "2026-12-02T00:00:04Z", replica: "1", stream: "stderr" };
  const last = streamLogLine(entry, "worker");
  const read = createRowReader();
  const initial = read([first, continuation, last], base);
  assert.equal(initial[0].ts, Date.parse("2026-12-02T00:00:03Z"));
  assert.equal(initial[1].ts, initial[0].ts);
  assert.equal(initial[1].carried, true);
  assert.equal(initial[2].plain, "error from worker");
  assert.equal(initial[2].level, "error");
  const rolled = read([continuation, streamLogLine(entry, "worker")], base);
  assert.equal(rolled[0].ts, null);
  assert.equal(rolled[1], initial[2]);
  const renamed = read([streamLogLine(entry, "other")], base);
  assert.equal(renamed[0].service, "other");
  assert.equal(read([first], new Date("2026-12-04T00:00:00Z"))[0].ts, Date.parse("2026-12-04T00:00:03Z"));
});

test("histogram handles empty, unordered, duplicate and malformed times", () => {
  assert.equal(logHistogram([{ text: "x" }], 4), null);
  const old = { at: 100, text: "error" };
  const end = { at: 200, text: "ping" };
  const result = logHistogram([end, old, { at: NaN, text: "ignored" }, { ...end, stream: "stderr" }], 2);
  assert.deepEqual(result.bins, [{ n: 1, err: 1 }, { n: 2, err: 1 }]);
  assert.equal(result.max, 2);
  assert.equal(logHistogram([old, old], 3).bins[0].err, 2);
});

test("request bodies distinguish an omitted payload from an explicit reset", () => {
  assert.deepEqual(jsonPayload(undefined), {});
  assert.deepEqual(jsonPayload(null), { headers: { "Content-Type": "application/json" }, body: "null" });
  assert.equal(jsonPayload({ remove: null, count: 0, live: false, optional: undefined }).body,
    '{"remove":null,"count":0,"live":false}');
});

test("metric transforms visit each sample once and retain zeros across counter resets", () => {
  const values = [0, 8, 5, 17].map((value, i) => ({ t: new Date(i * 2000).toISOString(), value }));
  let count = 0;
  const changes = rate(values, p => { count++; return p.value; });
  assert.deepEqual(changes, [{ t: 2000, v: 4 }, { t: 4000, v: 0 }, { t: 6000, v: 6 }]);
  assert.equal(count, values.length);
  assert.deepEqual(pts(values, p => p.value ? null : 0), [{ t: 0, v: 0 }]);
  assert.deepEqual(rate([], p => p.value), []);
});
