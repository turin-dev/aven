import test from "node:test";
import assert from "node:assert/strict";
import { projectOverview } from "../projectOverview.ts";

const project = { id: "one", default_environment_id: "prod" };
const canvas = (...services) => ({ data: { services }, isError: false });
const service = (status, date) => ({
  instance: { status },
  latest_deployment: date ? { created_at: date } : null,
});

test("workspace totals count buckets separately and distinguish healthy from online", () => {
  const overview = projectOverview([project], [canvas(
    ...["online", "sleeping", "scheduled", "failed", "crashed", "idle"].map(s => service(s)),
    { ...service("online"), database_kind: "bucket" },
  )]);
  assert.deepEqual(overview, { total: 6, online: 1, healthy: 3, failed: 2, buckets: 1, recent: [], pending: false, error: false });
});

test("incomplete totals are flagged, including failed refreshes with cached data", () => {
  assert.equal(projectOverview([project], []).pending, true);
  assert.equal(projectOverview([project], [{ ...canvas(service("online")), isError: true }]).error, true);
  assert.equal(projectOverview([{ ...project, default_environment_id: "" }], []).error, true);
});

test("latest deployments keep the correct project across the six-row cutoff", () => {
  const other = { id: "two", default_environment_id: "staging" };
  const dates = Array.from({ length: 7 }, (_, i) => service("online", "2026-12-0" + (i + 1)));
  const { recent } = projectOverview([project, other], [canvas(...dates), canvas(service("failed", "2026-12-08"))]);
  assert.equal(recent.length, 6);
  assert.equal(recent[0].project, other);
  assert.equal(recent[5].service, dates[2]);
});
