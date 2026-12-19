import assert from "node:assert/strict";
import { test } from "node:test";
import { api, ApiError } from "../api.ts";
import { releasePageUrl, reviewSelfUpdate, selfUpdateLabel } from "../selfUpdate.ts";

function available() {
  return {
    instance_id: "ins-default", channel: "stable", status: "available", repo: "git@github.com:owner/fork.git",
    current_tag: "v3-rc.1", current_sha: "", latest: { sha: "a".repeat(40) },
    release: { tag: "v2", name: "Stable two", notes: "First line\n\n<script>text</script>", url: "https://github.com/owner/fork/releases/tag/v2", published_at: "2026-09-01T12:00:00Z" },
  };
}

test("review pins the instance, channel, tag and full SHA across a new check or channel change", async (t) => {
  const update = available();
  const review = reviewSelfUpdate(update, "dev", "ins-default");
  update.release.tag = "v3-rc.2";
  update.release.notes = "Changed notes";
  update.channel = "prerelease";
  update.latest.sha = "b".repeat(40);
  update.instance_id = "ins-replaced";
  const target = { instance_id: "ins-default", channel: "stable", tag: "v2", sha: "a".repeat(40) };
  assert.deepEqual(review.target, target);
  assert.equal(review.version, "v3-rc.1");
  assert.equal(review.currentSha, "");
  assert.equal(review.release.tag, "v2");
  assert.match(review.release.notes, /<script>text<\/script>/);
  t.mock.method(globalThis, "fetch", async (url, init) => {
    assert.equal(url, "/api/owner/self-service/update");
    assert.equal(init.method, "POST");
    assert.deepEqual(JSON.parse(init.body), target);
    return Response.json({ id: "dep-pinned" }, { status: 202 });
  });
  assert.equal((await api.installSelfUpdate(review.target)).id, "dep-pinned");
});

test("only a published, resolved candidate in the selected instance can be installed", () => {
  const u = available();
  assert.equal(reviewSelfUpdate(u, "v1", "ins-preview"), null);
  assert.equal(reviewSelfUpdate({ ...u, latest: undefined }, "v1"), null);
  assert.equal(reviewSelfUpdate({ ...u, release: undefined }, "v1"), null);
  assert.equal(reviewSelfUpdate({ ...u, channel: undefined }, "v1"), null);
  assert.equal(reviewSelfUpdate({ ...u, instance_id: "" }, "v1"), null);
  const labels = new Set();
  for (const status of ["unchecked", "empty", "current", "error"]) {
    const checked = { ...u, status, available: true, current_sha: "" };
    assert.equal(reviewSelfUpdate(checked, "v2"), null);
    labels.add(selfUpdateLabel(checked));
  }
  assert.equal(labels.size, 4);
  assert.match(selfUpdateLabel({ ...u, status: "current", current_sha: "" }), /사용 중/);
  assert.match(selfUpdateLabel({ ...u, status: "error", error: "GitHub 503" }), /GitHub 503/);
  assert.equal(reviewSelfUpdate({ ...u, channel: "prerelease" }, "v1").target.channel, "prerelease");
});

test("channel changes use the owner endpoint and install conflicts reach the caller", async (t) => {
  const fetch = t.mock.method(globalThis, "fetch", async (url, init) => {
    assert.equal(url, "/api/owner/self-service/channel");
    assert.equal(init.method, "PUT");
    assert.deepEqual(JSON.parse(init.body), { channel: "prerelease" });
    return Response.json({ update: { channel: "prerelease" } });
  });
  assert.equal((await api.setSelfUpdateChannel("prerelease")).update.channel, "prerelease");
  fetch.mock.mockImplementation(() => Promise.resolve(Response.json({ error: "release changed" }, { status: 409 })));
  await assert.rejects(api.installSelfUpdate(reviewSelfUpdate(available(), "v1").target), (e) => e instanceof ApiError && e.status === 409 && e.message === "release changed");
});

test("release links accept GitHub HTTPS pages", () => {
  const url = available().release.url;
  assert.equal(releasePageUrl(url), url);
  for (const raw of ["", "javascript:alert(1)", "https://github.com.example.com/", "https://user@github.com/", "http://github.com/x"]) {
    assert.equal(releasePageUrl(raw), undefined);
  }
});
