import { test } from "node:test";
import assert from "node:assert/strict";
import { handle } from "../mock/server.ts";
import "../mock/traces.ts";

const request = (method, path, body, query = {}) =>
  handle(method, path, new URLSearchParams(query), body);

test("the fixture table keeps its columns and can accept a row after the last deletion", () => {
  const table = "/services/svc_postgres/instances/env_prod/data/tables/orders";
  const read = () => request("GET", table, undefined, { limit: "500" });
  const initial = read();
  assert.equal(initial.status, 200);
  const { columns, rows } = initial.body;
  const id = columns.indexOf("id");
  assert.ok(id >= 0 && rows.length > 0);
  for (const row of rows) {
    const result = request("DELETE", table + "/rows", { pk: { id: row[id] } });
    assert.equal(result.status, 200);
  }
  const empty = read();
  assert.equal(empty.status, 200);
  assert.deepEqual(empty.body.columns, columns);
  assert.deepEqual(empty.body.rows, []);
  assert.equal(request("POST", table + "/rows", { set: { unknown_column: 5 } }).status, 400);
  assert.equal(request("POST", table + "/rows", { set: { status: "pending" } }).status, 201);
  const inserted = read().body.rows;
  assert.equal(inserted.length, 1);
  assert.equal(inserted[0][id], "1");
  assert.equal(inserted[0][columns.indexOf("status")], "pending");
});

test("mock route parameters resolve the selected service and trace in the right order", () => {
  const prefix = "/environments/env_prod/traces";
  const traces = request("GET", prefix, undefined, { since: "7d", filter: "@duration:>0" });
  assert.equal(traces.status, 200);
  const [trace] = traces.body;
  assert.ok(trace.service_id && trace.trace_id);
  const spans = request("GET", prefix + "/" + trace.trace_id);
  assert.equal(spans.status, 200);
  assert.equal(spans.body[0].component, "edge");
  assert.equal(Object.hasOwn(spans.body[0], "service_id"), false);
  assert.equal(spans.body[1].service_id, trace.service_id);
  assert.equal(request("GET", prefix + "/not-a-trace").status, 404);
  assert.equal(request("PUT", "/services/missing/instances/env_prod/tracing", { enabled: true }).status, 404);
});
