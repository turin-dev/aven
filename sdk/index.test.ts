// Run: node --test sdk/index.test.ts (Node >= 22.18 strips TypeScript types natively).
import assert from "node:assert/strict";
import { test, type TestContext } from "node:test";
import { createFlagClient, evaluateFlag, stableBucket, type FlagDefinition, type FlagSnapshot } from "./index.ts";
import * as sandbox from "./sandbox/index.ts";

const flag = (over: Partial<FlagDefinition>): FlagDefinition => ({
  id: "flag_1",
  project_id: "prj_1",
  name: "checkout-v2",
  type: "bool",
  environment_id: "env_1",
  default_value: false,
  rules: [],
  configured: true,
  ...over,
});

test("stable bucket matches the Go server vectors", () => {
  // Same vectors as internal/featureflags TestStableBucketVectors.
  assert.equal(stableBucket("checkout-v2", "user-42"), 0.84299246949562123);
  assert.equal(stableBucket("checkout-v2", "user_8f3a"), 0.92247836883631251);
  assert.equal(stableBucket("checkout-v2", "한글"), 0.88976060845657412);
  assert.equal(stableBucket("checkout-v2", "1234567"), 0.99082793061704921);
});

test("numeric bucket attributes hash like the server (String(value))", () => {
  // Go TestBucketNumericKeyMatchesStringKey: the server hashes 1234567 as "1234567" too.
  const rule = (when: string) => flag({ rules: [{ id: "r", when, value: true }] });
  assert.equal(evaluateFlag(rule("bucket(id) < 0.9908"), { id: 1234567 }).value, false);
  assert.equal(evaluateFlag(rule("bucket(id) < 0.9909"), { id: 1234567 }).value, true);
});

test("server and SDK agree on edge cases", () => {
  const ctx = { plan: "pro", age: 30, tags: ["a", "b"], one: ["a b"], pattern: "([" };
  const cases: [string, boolean][] = [
    ['tags == ["a", "b"]', true],
    ['one == ["a", "b"]', false],
    ['age == "30"', false],
    ['age contains "3" || plan == "pro"', true],
    ["plan matches pattern || age > 1", true],
    ['missing == 1 || plan == "pro"', true],
    ["!missing", false],
  ];
  for (const [when, want] of cases) {
    assert.equal(evaluateFlag(flag({ rules: [{ id: "r", when, value: true }] }), ctx).value, want, when);
  }
});

test("targeting expressions", () => {
  const ctx = { key: "user-42", plan: "enterprise", region: "eu-west", age: 24, tags: ["beta"] };
  const cases: [string, boolean][] = [
    ['plan == "enterprise"', true],
    ['plan == "enterprise" && (region == "eu-west" || age < 18)', true],
    ['!(plan == "free")', true],
    ['plan in ["free", "enterprise"]', true],
    ['region contains "west"', true],
    ['tags contains "beta"', true],
    ['region matches "^eu-.*"', true],
    ['missing == "yes"', false],
    ['!(missing == "yes")', false],
    ["bucket(key) < 0.9", true], // 0.843…
    ["bucket(key) < 0.8", false],
    ["bucket(accountId) < 1", false], // missing bucket attribute never rolls out
    ['plan = "x"', false], // malformed rules fail closed
  ];
  for (const [when, want] of cases) {
    const result = evaluateFlag(flag({ rules: [{ id: "r", when, value: true }] }), ctx);
    assert.equal(result.value, want, when);
  }
});

test("matching rules must agree, otherwise the default wins", () => {
  const f = flag({
    rules: [
      { id: "ent", when: 'plan == "enterprise"', value: true },
      { id: "all", when: "bucket(key) < 1", value: false },
    ],
    default_value: false,
  });
  assert.equal(evaluateFlag(f, { key: "u", plan: "enterprise" }).reason, "CONFLICT");
  assert.deepEqual(evaluateFlag(f, { key: "u", plan: "free" }), {
    value: false,
    reason: "SPLIT",
    trace: [
      { rule_id: "ent", when: 'plan == "enterprise"', matched: false },
      { rule_id: "all", when: "bucket(key) < 1", matched: true },
    ],
  });
  assert.equal(evaluateFlag(f, { plan: "free" }).reason, "NO_MATCH");
});

test("client caches the snapshot, polls with ETag, and types reads", async () => {
  const snapshot: FlagSnapshot = {
    project_id: "prj_1",
    environment_id: "env_1",
    flags: [
      flag({ rules: [{ id: "ent", when: 'plan == "enterprise"', value: true }] }),
      flag({ id: "flag_2", name: "theme", type: "string", default_value: "classic" }),
      flag({ id: "flag_3", name: "model", type: "json", default_value: { name: "small" } }),
    ],
  };
  const calls: { url: string; headers: Record<string, string> }[] = [];
  const fakeFetch = (async (url: string, init?: { headers?: Record<string, string> }) => {
    const headers = init?.headers ?? {};
    calls.push({ url, headers });
    if (headers["If-None-Match"] === '"v1"') return new Response(null, { status: 304 });
    return new Response(JSON.stringify(snapshot), { status: 200, headers: { ETag: '"v1"', "Content-Type": "application/json" } });
  }) as unknown as typeof fetch;

  const client = createFlagClient();
  assert.equal(client.getBoolean("checkout-v2", {}, true), true); // not synced yet → fallback
  await client.init({ baseUrl: "https://aven.example.com/", token: "aven_x", scope: { environmentId: "env_1" }, pollIntervalMs: 0, fetch: fakeFetch });
  assert.equal(calls[0].url, "https://aven.example.com/api/feature-flags?environment_id=env_1");
  assert.equal(calls[0].headers.Authorization, "Bearer aven_x");
  assert.equal(client.projectId, "prj_1");
  assert.equal(client.getBoolean("checkout-v2", { key: "u", plan: "enterprise" }), true);
  assert.equal(client.getBoolean("checkout-v2", { key: "u", plan: "free" }, true), false); // configured default, not fallback
  assert.equal(client.getString("theme", {}, "x"), "classic");
  assert.deepEqual(client.getJson("model"), { name: "small" });
  assert.equal(client.evaluateNumber("theme", {}, 7).reason, "TYPE_MISMATCH");
  assert.equal(client.evaluateBoolean("nope").reason, "NOT_FOUND");

  await client.refresh();
  assert.equal(calls[1].headers["If-None-Match"], '"v1"');
  assert.equal(client.getString("theme"), "classic"); // 304 keeps the cache
  client.close();

  const account = createFlagClient({ baseUrl: "https://aven.example.com", token: "aven_acct", scope: { projectId: "prj_1" }, pollIntervalMs: 0, fetch: fakeFetch });
  await account.init();
  assert.equal(calls[2].url, "https://aven.example.com/api/projects/prj_1/flags");
});

test("re-init ignores a refresh that was still in flight for the old scope", async () => {
  const snap = (project: string): FlagSnapshot => ({ project_id: project, environment_id: "env", flags: [] });
  let releaseOld: (() => void) | undefined;
  const fakeFetch = (async (url: string) => {
    if (url.includes("old")) {
      await new Promise<void>((resolve) => { releaseOld = resolve; });
      return new Response(JSON.stringify(snap("prj_old")), { status: 200 });
    }
    return new Response(JSON.stringify(snap("prj_new")), { status: 200 });
  }) as unknown as typeof fetch;
  const client = createFlagClient({ token: "t", pollIntervalMs: 0, fetch: fakeFetch });
  const first = client.init({ baseUrl: "http://old" });
  await new Promise((resolve) => setTimeout(resolve, 0));
  await client.init({ baseUrl: "http://new" });
  releaseOld?.();
  await first;
  assert.equal(client.projectId, "prj_new");
  client.close();
});

function useKeelEnvironment(t: TestContext) {
  const previous = process.env;
  process.env = {
    KEEL_URL: "https://old.example.com",
    KEEL_TOKEN: "old-project-token",
    KEEL_API_TOKEN: "old-account-token",
    KEEL_PROJECT_ID: "old-project",
    KEEL_ENVIRONMENT_ID: "old-environment",
  };
  t.after(() => { process.env = previous; });
  return process.env;
}

test("flags use only Aven environment settings for credentials, endpoint and scope", async (t) => {
  const env = useKeelEnvironment(t);
  const requests: Array<[string, string | null]> = [];
  const client = createFlagClient({
    pollIntervalMs: 0,
    fetch: async (url, init) => {
      requests.push([String(url), new Headers(init?.headers).get("Authorization")]);
      return Response.json({ project_id: "prj_1", environment_id: "env_1", flags: [] });
    },
  });
  t.after(() => client.close());

  await assert.rejects(client.init(), /AVEN_URL is required$/);
  env.AVEN_URL = "https://aven.example.com";
  await assert.rejects(client.init(), /AVEN_API_TOKEN is required$/);
  env.AVEN_API_TOKEN = "aven_account";
  await assert.rejects(client.init(), /needs scope.projectId or AVEN_PROJECT_ID$/);
  assert.deepEqual(requests, []);

  env.AVEN_PROJECT_ID = "prj_1";
  await client.init();
  env.AVEN_TOKEN = "aven_project";
  env.AVEN_ENVIRONMENT_ID = "env_2";
  await client.init();
  assert.deepEqual(requests, [
    ["https://aven.example.com/api/projects/prj_1/flags", "Bearer aven_account"],
    ["https://aven.example.com/api/feature-flags?environment_id=env_2", "Bearer aven_project"],
  ]);
});

test("sandbox uses Aven options and environment and exposes the Aven client and errors", async (t) => {
  const env = useKeelEnvironment(t);
  const requests: Array<[string, string | null]> = [];
  t.mock.method(globalThis, "fetch", async (url: string, init: RequestInit) => {
    requests.push([url, new Headers(init.headers).get("Authorization")]);
    return Response.json([]);
  });

  await assert.rejects(sandbox.Sandbox.list(), /options.url or AVEN_URL\)/);
  env.AVEN_URL = "https://aven.example.com/";
  await assert.rejects(sandbox.Sandbox.list(), /options.token or AVEN_TOKEN\)/);
  env.AVEN_TOKEN = "aven_member";
  await assert.rejects(sandbox.Sandbox.list(), /options.environmentId or AVEN_ENVIRONMENT_ID\)/);
  assert.deepEqual(requests, []);

  env.AVEN_ENVIRONMENT_ID = "env_1";
  assert.deepEqual(await sandbox.Sandbox.list(), []);
  assert.deepEqual(await sandbox.Sandbox.list({ url: "https://other.example.com", token: "aven_other", environmentId: "env_2" }), []);
  assert.deepEqual(requests, [
    ["https://aven.example.com/api/environments/env_1/sandboxes", "Bearer aven_member"],
    ["https://other.example.com/api/environments/env_2/sandboxes", "Bearer aven_other"],
  ]);
  assert.equal(new sandbox.AvenClient().requireEnvironment(), "env_1");
  assert.ok(new sandbox.SandboxNotFoundError("missing") instanceof sandbox.AvenError);
  assert.equal("KeelClient" in sandbox, false);
  assert.equal("KeelError" in sandbox, false);
});
