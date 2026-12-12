import { test } from "node:test";
import assert from "node:assert/strict";
import { AgentWorkspace, canStart, visibleItems } from "../../components/agentWorkspace.ts";

const runId = "run_000102030405060708090a0b0c0d0e0f";
const secondRunId = "run_101112131415161718191a1b1c1d1e1f";
const running = { id: runId, thread_id: "t", status: "running" };
const approval = { call_id: "a", name: "restart_service", arguments: { service_id: "svc" }, summary: "Restart web" };
const paused = { ...running, status: "requires_action", pending_action: approval };
const completed = { ...running, status: "completed", response: "Final reply" };
const cancelled = { ...running, status: "cancelled" };
const thread = { id: "t", messages: [{ role: "user", content: "Inspect" }] };
const activeThread = { ...thread, active_run_id: runId, active_run_cursor: 3, pending_action: approval, latest_run: { ...running, status: "requires_action" } };
const tool = { call_id: "read", name: "get_logs", is_error: false };
const start = "POST /api/ai/runs";
const run = "GET /api/ai/runs/" + runId;
const detail = "GET /api/ai/threads/t";
const decision = "POST /api/ai/runs/" + runId + "/decision";
const cancel = "POST /api/ai/runs/" + runId + "/cancel";
const events = (after, id = runId) => "GET /api/ai/runs/" + id + "/events?after=" + after;
const message = (id, text) => [id, "message", { text }];
const done = (id) => [id, "done", { response: completed.response }];
const failTransport = () => { throw new TypeError("connection reset"); };

function journal(...entries) {
  const body = entries.map(([id, event, data]) => ["id: " + id, "event: " + event, "data: " + JSON.stringify(data), "", ""].join("\n")).join("");
  return new Response(body, { headers: { "Content-Type": "text/event-stream" } });
}

// Exercise the same JSON requests, SSE parser and cursor transitions as the panel.
function setup(t, routes) {
  let nextByte = 0;
  t.mock.method(globalThis.crypto, "getRandomValues", (bytes) => {
    assert.ok(bytes instanceof Uint8Array);
    assert.equal(bytes.length, 16);
    for (let i = 0; i < bytes.length; i++) bytes[i] = nextByte++;
    return bytes;
  });
  const requests = [];
  t.mock.method(globalThis, "fetch", async (url, options) => {
    const index = requests.length;
    requests.push({ route: (options.method ?? "GET") + " " + url, body: options.body && JSON.parse(options.body) });
    const reply = routes[index]?.[1];
    if (reply === undefined) throw new Error("Unexpected request: " + url);
    const value = typeof reply === "function" ? await reply(options) : reply;
    return value instanceof Response ? value : Response.json(value);
  });
  t.after(() => assert.deepEqual(requests.map((req) => req.route), routes.map(([route]) => route)));
  const workspace = new AgentWorkspace(() => {}, () => {});
  workspace.attach();
  return { workspace, requests };
}

for (const finalMessage of [false, true]) {
  test("final response follows tools exactly once, final message event = " + finalMessage, async (t) => {
    const beforeDone = [message(1, "Checking"), [2, "tool", tool]];
    if (finalMessage) beforeDone.push(message(3, completed.response));
    const { workspace, requests } = setup(t, [[start, running], [events(0), journal(...beforeDone, done(finalMessage ? 4 : 3))]]);
    await workspace.start(" Inspect ", { project_id: "p", environment_id: "e", service_id: "s" });
    assert.deepEqual(requests[0].body, { run_id: runId, prompt: "Inspect", project_id: "p", environment_id: "e", service_id: "s" });
    assert.deepEqual(visibleItems(workspace.snapshot()).map((item) => item.text ?? item.name), ["Inspect", "Checking", "get_logs", completed.response]);
    assert.equal(workspace.snapshot().run.status, "completed");
  });
}

test("reopen seeds persisted outcomes and attaches strictly after the reflected cursor", async (t) => {
  const saved = { ...activeThread, pending_action: undefined, latest_run: running, active_run_cursor: 6,
    messages: [...thread.messages, { role: "assistant", content: "Checking" }, { role: "tool", tool: "one" },
      { role: "tool", tool: "two", is_error: true }, { role: "tool", tool: "three", declined: true }] };
  const { workspace } = setup(t, [[detail, saved], [events(6), journal([6, "tool", tool], message(7, "Recovered"), done(8))]]);
  await workspace.openThread("t");
  const items = visibleItems(workspace.snapshot());
  assert.deepEqual(items.map((item) => item.text ?? item.name), ["Inspect", "Checking", "one", "two", "three", "Recovered", completed.response]);
  assert.deepEqual(items.filter((item) => item.kind === "tool").map((item) => [item.isError, item.declined]), [[false, false], [true, false], [false, true]]);
});

test("historical confirmations advance replay and only the current call can be decided", async (t) => {
  const old = { ...approval, call_id: "old" };
  const { workspace, requests } = setup(t, [
    [start, running], [events(0), journal([1, "confirmation_required", old])], [run, paused],
    [events(1), journal([2, "tool", { ...tool, call_id: old.call_id }], [3, "confirmation_required", approval])], [run, paused],
    [decision, completed], [events(3), journal([4, "tool", { ...tool, name: approval.name, call_id: approval.call_id, declined: true }], done(5))],
  ]);
  const actionable = new Set();
  workspace.subscribe(() => {
    const view = workspace.snapshot();
    if (view.phase === "ready" && view.run?.pending_action) actionable.add(view.run.pending_action.call_id);
  });
  await workspace.start("Inspect", {});
  assert.deepEqual([...actionable], [approval.call_id]);
  await workspace.decide(runId, old.call_id, true);
  await workspace.decide("another-run", approval.call_id, true);
  const pendingDecision = workspace.decide(runId, approval.call_id, false);
  await workspace.decide(runId, approval.call_id, false);
  await pendingDecision;
  assert.deepEqual(requests.filter((req) => req.route === decision).map((req) => req.body), [{ call_id: "a", approve: false }]);
  assert.equal(workspace.snapshot().items.at(-1).declined, true);
  assert.equal(workspace.snapshot().run.status, "completed");
});

test("premature EOF is visible and replay resumes after the last applied event", async (t) => {
  const { workspace } = setup(t, [[start, running], [events(0), journal(message(1, "Checking"))], [run, running],
    [events(1), journal(message(1, "Checking"), [2, "tool", tool], done(3))]]);
  await workspace.start("Inspect", {});
  assert.match(workspace.snapshot().issue, /연결이 끊겼습니다/);
  assert.deepEqual(visibleItems(workspace.snapshot()).map((item) => item.text ?? item.name), ["Inspect", "Checking", "get_logs", completed.response]);
});

test("a lost confirmation event can be recovered from the run even if replay is down", async (t) => {
  const { workspace } = setup(t, [[start, running], [events(0), failTransport], [run, paused], [events(0), failTransport], [run, paused], [detail, activeThread]]);
  await workspace.start("Inspect", {});
  const view = workspace.snapshot();
  assert.equal(view.phase, "ready");
  assert.deepEqual(view.run.pending_action, approval);
  assert.equal(canStart(view), false);
});

for (const accepted of [true, false]) {
  test("lost decision response reconciles without repeating the POST, accepted = " + accepted, async (t) => {
    const routes = [[detail, activeThread], [decision, failTransport], [run, accepted ? completed : paused]];
    if (accepted) routes.push([events(3), journal([4, "tool", { ...tool, name: approval.name }], done(5))]);
    const { workspace } = setup(t, routes);
    await workspace.openThread("t");
    await workspace.decide(runId, approval.call_id, true);
    const view = workspace.snapshot();
    assert.equal(view.phase, "ready");
    assert.equal(view.issue, "connection reset");
    assert.deepEqual(view.run, accepted ? completed : paused);
  });
}

test("a stale thread fetch cannot replace the selection or unlock a newer read", async (t) => {
  const old = Promise.withResolvers();
  const current = Promise.withResolvers();
  const { workspace } = setup(t, [["GET /api/ai/threads/old", () => old.promise], [detail, () => current.promise]]);
  const previousRead = workspace.openThread("old");
  const nextRead = workspace.openThread("t");
  old.resolve({ id: "old", messages: [] });
  await previousRead;
  assert.equal(workspace.snapshot().threadId, "t");
  assert.equal(canStart(workspace.snapshot()), false);
  current.resolve(thread);
  await nextRead;
  assert.equal(workspace.snapshot().items[0].text, "Inspect");
  assert.equal(canStart(workspace.snapshot()), true);
});

test("switching threads retires stream callbacks even if fetch resolves after abort", async (t) => {
  const started = Promise.withResolvers();
  const reply = Promise.withResolvers();
  const { workspace } = setup(t, [[start, running], [events(0), ({ signal }) => { started.resolve(signal); return reply.promise; }],
    ["GET /api/ai/threads/other", { id: "other", messages: [{ role: "user", content: "Other" }] }]]);
  const first = workspace.start("Inspect", {});
  const signal = await started.promise;
  await workspace.openThread("other");
  reply.resolve(journal(message(1, "Old"), done(2)));
  await first;
  assert.equal(signal.aborted, true);
  assert.deepEqual(workspace.snapshot().items, [{ kind: "user", text: "Other" }]);
  assert.equal(workspace.snapshot().run, null);
});

test("cancel is explicit, retires the live reader and recovers a lost cancel response", async (t) => {
  const opened = Promise.withResolvers();
  const { workspace, requests } = setup(t, [[start, running], [events(0), () => {
    opened.resolve();
    return new Response(new ReadableStream({}));
  }], [cancel, failTransport], [run, cancelled], [events(0), journal([1, "cancelled", {}])]]);
  const watching = workspace.start("Inspect", {});
  await opened.promise;
  await workspace.cancel("another-run");
  const cancelling = workspace.cancel(runId);
  await workspace.cancel(runId);
  await Promise.all([watching, cancelling]);
  assert.equal(workspace.snapshot().run.status, "cancelled");
  assert.deepEqual(requests.find((req) => req.route === cancel).body, {});
});

test("closing during start retains the returned run ID and reopening only reads", async (t) => {
  const created = Promise.withResolvers();
  const { workspace } = setup(t, [[start, () => created.promise], [run, completed], [events(0), journal(done(1))]]);
  const starting = workspace.start("Inspect", {});
  workspace.detach();
  created.resolve(running);
  await starting;
  assert.equal(workspace.snapshot().run.id, runId);
  await workspace.attach();
  assert.deepEqual(workspace.snapshot().run, completed);
});

test("reopening terminal history restores the latest run and does not replay saved messages", async (t) => {
  const failed = { ...running, status: "failed", error: "model unavailable" };
  const { workspace } = setup(t, [[detail, { ...thread, latest_run: failed }], [detail, { ...thread, latest_run: cancelled }]]);
  await workspace.openThread("t");
  assert.deepEqual(workspace.snapshot().run, failed);
  workspace.detach();
  await workspace.attach();
  assert.deepEqual(workspace.snapshot().run, cancelled);
  assert.equal(workspace.snapshot().items.length, 1);
});

test("a sequence gap replays the missing step from the last contiguous cursor", async (t) => {
  const { workspace } = setup(t, [[start, running], [events(0), journal(message(1, "Checking"), done(3))],
    [run, completed], [events(1), journal([2, "tool", tool], done(3))]]);
  await workspace.start("Inspect", {});
  assert.match(workspace.snapshot().issue, /2.*3/);
  assert.deepEqual(visibleItems(workspace.snapshot()).map((item) => item.text ?? item.name), ["Inspect", "Checking", "get_logs", completed.response]);
});

for (const [event, data] of [
  ["message", { text: 42 }], ["tool", { ...tool, is_error: "false" }], ["confirmation_required", { ...approval, call_id: null }],
  ["done", {}], ["error", { message: [] }], ["cancelled", null],
]) {
  test("invalid " + event + " payload is not applied or acknowledged", async (t) => {
    const { workspace } = setup(t, [[start, running], [events(0), journal(message(1, "Checking"), [2, event, data])],
      [run, completed], [events(1), journal([2, "tool", tool], done(3))]]);
    await workspace.start("Inspect", {});
    assert.match(workspace.snapshot().issue, /데이터가 올바르지 않습니다/);
    assert.deepEqual(visibleItems(workspace.snapshot()).map((item) => item.text ?? item.name), ["Inspect", "Checking", "get_logs", completed.response]);
  });
}

test("an empty final EOF reconciles status and transcript without a spurious disconnect", async (t) => {
  const snapshot = { ...thread, messages: [...thread.messages, { role: "tool", tool: "get_logs" }] };
  const { workspace } = setup(t, [[detail, { ...snapshot, active_run_id: runId, active_run_cursor: 1, latest_run: running }],
    [events(1), journal()], [run, completed], [detail, { ...snapshot, latest_run: completed }]]);
  await workspace.openThread("t");
  assert.equal(workspace.snapshot().issue, null);
  assert.equal(workspace.snapshot().phase, "ready");
  assert.deepEqual(visibleItems(workspace.snapshot()).map((item) => item.text ?? item.name), ["Inspect", "get_logs", completed.response]);
});

test("repeated EOF on a running run leaves a visible interruption and a read-only reconnect", async (t) => {
  const { workspace } = setup(t, [[start, running], [events(0), journal()], [run, running], [events(0), journal()], [run, running],
    [run, running], [events(0), journal([1, "error", { message: "Model stopped" }])]]);
  await workspace.start("Inspect", {});
  assert.equal(workspace.snapshot().phase, "disconnected");
  assert.match(workspace.snapshot().issue, /연결이 끊겼습니다/);
  await workspace.reconnect();
  assert.equal(workspace.snapshot().run.status, "failed");
  assert.equal(workspace.snapshot().run.error, "Model stopped");
});

test("a lost create response recovers the exact generated ID and replays from zero", async (t) => {
  const { workspace, requests } = setup(t, [[start, failTransport], [run, completed], [events(0), journal([1, "tool", tool], done(2))]]);
  await workspace.start("Inspect", {});
  assert.deepEqual(requests[0].body, { run_id: runId, prompt: "Inspect" });
  assert.deepEqual(workspace.snapshot().run, completed);
  assert.equal(workspace.snapshot().issue, null);
  assert.deepEqual(visibleItems(workspace.snapshot()).map((item) => item.text ?? item.name), ["Inspect", "get_logs", completed.response]);
});

test("a failed create lookup keeps the ID available for read-only reconnect", async (t) => {
  const { workspace, requests } = setup(t, [[start, Response.json({ error: "gateway timeout" }, { status: 504 })],
    [run, Response.json({ error: "not found" }, { status: 404 })], [run, completed], [events(0), journal(done(1))]]);
  await workspace.start("Inspect", {});
  assert.equal(workspace.snapshot().requestedRunId, requests[0].body.run_id);
  assert.equal(workspace.snapshot().threadId, null);
  assert.equal(workspace.snapshot().phase, "disconnected");
  assert.equal(canStart(workspace.snapshot()), false);
  workspace.detach();
  await workspace.attach();
  assert.deepEqual(workspace.snapshot().run, completed);
  assert.equal(workspace.snapshot().requestedRunId, null);
});

test("a definite 4xx shows the server error and the next explicit start gets a fresh ID", async (t) => {
  const { workspace, requests } = setup(t, [[start, Response.json({ error: "prompt too long" }, { status: 400 })],
    [start, { ...running, id: secondRunId }], [events(0, secondRunId), journal(done(1))]]);
  await workspace.start("Unsent task", {});
  assert.equal(workspace.snapshot().issue, "prompt too long");
  assert.equal(workspace.snapshot().requestedRunId, null);
  assert.equal(workspace.snapshot().phase, "ready");
  await workspace.start("New task", {});
  assert.deepEqual(requests.filter((req) => req.route === start).map((req) => req.body.run_id), [runId, secondRunId]);
  assert.deepEqual(visibleItems(workspace.snapshot()).map((item) => item.text), ["New task", completed.response]);
});

test("a lost create on an existing thread recovers that exact run and its pending action", async (t) => {
  const { workspace, requests } = setup(t, [[detail, thread], [start, failTransport], [run, paused],
    [events(0), journal([1, "confirmation_required", approval])], [run, paused]]);
  await workspace.openThread("t");
  await workspace.start("Follow up", {});
  assert.deepEqual(requests[1].body, { run_id: runId, prompt: "Follow up", thread_id: "t" });
  assert.deepEqual(workspace.snapshot().run, paused);
  assert.deepEqual(workspace.snapshot().items.map((item) => item.text), ["Inspect", "Follow up"]);
});

test("a late create lookup cannot attach to the thread the user switched to", async (t) => {
  const looking = Promise.withResolvers();
  const lookup = Promise.withResolvers();
  const { workspace } = setup(t, [[start, failTransport], [run, () => { looking.resolve(); return lookup.promise; }],
    ["GET /api/ai/threads/other", { id: "other", messages: [] }]]);
  const starting = workspace.start("Inspect", {});
  await looking.promise;
  await workspace.openThread("other");
  lookup.resolve(completed);
  await starting;
  assert.equal(workspace.snapshot().threadId, "other");
  assert.equal(workspace.snapshot().run, null);
  assert.equal(workspace.snapshot().requestedRunId, null);
});

test("detaching a live reader preserves its cursor and checks current approval on reattach", async (t) => {
  const firstStep = Promise.withResolvers();
  const { workspace } = setup(t, [[start, running], [events(0), () => new Response(new ReadableStream({
    start(controller) {
      controller.enqueue(new TextEncoder().encode('id: 1\nevent: message\ndata: {"text":"Checking"}\n\n'));
    },
  }))], [run, paused], [events(1), journal(message(1, "Checking"), [2, "confirmation_required", approval])], [run, paused]]);
  const unsubscribe = workspace.subscribe(() => {
    if (workspace.snapshot().items.length === 2) firstStep.resolve();
  });
  const watching = workspace.start("Inspect", {});
  await firstStep.promise;
  unsubscribe();
  workspace.detach();
  await watching;
  await workspace.attach();
  assert.deepEqual(workspace.snapshot().run, paused);
  assert.deepEqual(workspace.snapshot().items.map((item) => item.text), ["Inspect", "Checking"]);
});
