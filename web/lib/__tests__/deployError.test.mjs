// Real error strings from a v0.4.0 server: each maps to a sentence a person can act on.
import test from "node:test";
import assert from "node:assert/strict";
import { explainDeployError } from "@/lib/deployError";

const cases = [
  [`docker pull: exit status 1: Error response from daemon: failed to resolve reference "docker.io/library/nginx:this-tag-does-not-exist": docker.io/library/nginx:this-tag-does-not-exist: not found`, /docker\.io\/library\/nginx:this-tag-does-not-exist를 찾을 수 없습니다/],
  [`git clone: exit status 128: Cloning into '/var/lib/aven/work/dep_x/src'... | warning: Could not find remote branch no-such-branch to clone. | fatal: Remote branch no-such-branch not found in upstream origin`, /브랜치 no-such-branch가 저장소에 없습니다/],
  [`git clone: exit status 128: Cloning into '/var/lib/aven/work/dep_x/src'... | remote: Repository not found. | fatal: Authentication failed for 'https://github.com/o/r/'`, /저장소에 접근할 수 없습니다/],
  [`/usr/local/bin/railpack prepare: exit status 1: ✖ Railpack could not determine how to build the app. | Check out the docs`, /어떻게 빌드할지/],
  [`컨테이너 aven-busybox-1가 시작 직후 종료되었습니다 (status=exited, exit=0, restarts=0)`, /시작하자마자 종료/],
  [`healthcheck timed out after 5m0s: GET / → 502`, /헬스체크/],
  [`docker pull: exit status 1: Error response from daemon: pull access denied for ghcr.io/o/private, repository does not exist or may require 'docker login'`, /권한이 없습니다/],
];

test("explains common failures", () => {
  for (const [raw, want] of cases) {
    const got = explainDeployError(raw);
    assert.ok(got, raw);
    assert.match(got.summary, want, raw);
    assert.ok(got.hint, raw);
  }
});

test("leaves unknown errors alone", () => {
  assert.equal(explainDeployError("something odd happened"), null);
  assert.equal(explainDeployError(null), null);
});
