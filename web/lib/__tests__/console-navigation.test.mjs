import { test } from "node:test";
import assert from "node:assert/strict";
import { CREATE_TERMS, SERVICE_TERMS } from "../i18n/search.ts";
import { listScope, listURL, replaceListParams, setListDetail } from "../listNavigation.ts";
import { placementCounts, serviceTargets, matchesService } from "../projectOverview.ts";
import { selectEnvironment } from "../workspaceSelection.ts";
import { canRollback, hasDumps } from "../serviceActions.ts";

test("only omitted environments default; notification IDs and environment names both resolve", () => {
  const envs = [{ id: "e1", name: "production" }, { id: "e2", name: "staging" }];
  assert.equal(selectEnvironment(envs, "staging", "e1"), envs[1]);
  assert.equal(selectEnvironment(envs, "e2", "e1"), envs[1]);
  assert.equal(selectEnvironment(envs, "old-name", "e1"), undefined);
  assert.equal(selectEnvironment(envs, null, "e1"), envs[0]);
  assert.equal(selectEnvironment([], null, "e1"), undefined);
});

test("list filters keep basePath, hash and workspace scope and encode search input", () => {
  const url = listURL("https://example.test/ui/deployments/?project=p&env=staging&ws=w&status=active#anchor", {
    status: null, filterProject: "p2", q: "메일 & api+worker",
  });
  const next = new URL(url);
  assert.equal(next.pathname, "/ui/deployments/");
  assert.equal(next.hash, "#anchor");
  assert.deepEqual(Object.fromEntries(next.searchParams), {
    project: "p", env: "staging", ws: "w", filterProject: "p2", q: "메일 & api+worker",
  });
});

test("a search draft belongs to one page, workspace, project and environment, whatever the filters", () => {
  const scope = (search, path = "/logs/") => listScope(path, new URLSearchParams(search));
  const base = scope("ws=w&project=p&env=production&q=error");
  assert.equal(scope("env=production&project=p&ws=w&type=dns&services=a&trace=t"), base);
  for (const other of ["ws=w&project=p&env=staging&q=error", "ws=w&project=p2&env=production&q=error", "ws=w2&project=p&env=production&q=error", "ws=w&project=p&q=error"]) {
    assert.notEqual(scope(other), base);
  }
  assert.notEqual(scope("ws=w&project=p&env=production", "/traces/"), base);
});

test("node placement counts keep readable environments and mark missing ones as partial", () => {
  const row = (...nodes) => ({ isPending: false, isError: false, data: { services: nodes.map(node_id => ({ instance: { node_id } })) } });
  const denied = { isPending: false, isError: true, data: undefined };
  assert.deepEqual(placementCounts([row("a", "b"), row("a", null)]), { counts: { a: 2, b: 1 }, partial: false });
  assert.deepEqual(placementCounts([row("a"), denied]), { counts: { a: 1 }, partial: true });
  // Data kept from before access was lost must not be counted.
  assert.deepEqual(placementCounts([row("a"), { ...row("b"), isError: true }]), { counts: { a: 1 }, partial: true });
  assert.equal(placementCounts([denied]), null);
  assert.equal(placementCounts([row("a"), { isPending: true, isError: false, data: undefined }]), null);
  assert.deepEqual(placementCounts([]), { counts: {}, partial: false });
});

test("detail close reverses a local open; deep links and modified filters stay on the list", (t) => {
  const list = "https://example.test/ui/traces/?ws=one";
  const operations = [];
  const set = (method, state, href) => {
    operations.push(method);
    globalThis.location.href = href;
    globalThis.history.state = state;
  };
  globalThis.location = { href: list };
  globalThis.history = {
    state: null,
    pushState: (state, _, href) => set("push", state, href),
    replaceState: (state, _, href) => set("replace", state, href),
    back: () => set("back", null, list),
  };
  t.after(() => { delete globalThis.location; delete globalThis.history; });
  setListDetail("trace", "A");
  setListDetail("trace", "B");
  setListDetail("trace", null);
  assert.deepEqual(operations, ["push", "replace", "back"]);
  globalThis.location.href = list + "&trace=direct";
  setListDetail("trace", null);
  assert.equal(operations.at(-1), "replace");
  setListDetail("trace", "A");
  replaceListParams({ q: "hello" });
  setListDetail("trace", null);
  assert.equal(globalThis.location.href, list + "&q=hello");
  assert.equal(operations.at(-1), "replace");
});

test("project and palette search uses loaded services and domains, excluding unavailable rows", () => {
  const project = { id: "a", default_environment_id: "prod" };
  const service = { name: "Billing-API", instance: { domains: [{ host: "api.example.test" }] } };
  const canvas = { isError: false, data: { environment: { name: "production" }, services: [service] } };
  const targets = serviceTargets([project, project, project], [canvas, { ...canvas, isError: true }]);
  assert.equal(targets.length, 1);
  assert.equal(matchesService(targets[0], " billing-api "), true);
  assert.equal(matchesService(targets[0], "EXAMPLE.TEST"), true);
  assert.equal(matchesService(targets[0], "unrelated"), false);
});

test("lazy panels retain the existing rollback and backup eligibility rules", () => {
  const prior = { image: "sample", id: "previous", status: "removed" };
  assert.ok(canRollback(prior, "current"));
  assert.ok(!canRollback(prior, prior.id));
  assert.ok(!canRollback({ ...prior, status: "failed" }, "current"));
  assert.ok(hasDumps({ source_type: "database", database_kind: "postgres" }));
  assert.ok(!hasDumps({ source_type: "database", database_kind: "bucket" }));
});

test("search keeps English and Korean aliases together across locales", () => {
  for (const [terms, en, ko] of [
    [CREATE_TERMS.database, "database", "데이터베이스"],
    [CREATE_TERMS.repository, "repo", "저장소"],
    [SERVICE_TERMS.branch, "deploy", "배포"],
    [SERVICE_TERMS.scheduling, "kubernetes", "레이블"],
  ]) {
    assert.ok(terms.includes(en));
    assert.ok(terms.includes(ko));
  }
});
