/* Dev-only fake Git connections and deploy webhooks for the mock backend (NEXT_PUBLIC_AVEN_MOCK=1). */

import type { DeployHook, GitConnection, GitProvider } from "../api";
import { HttpError, route } from "./server";

const conns: GitConnection[] = [];
const hooks = new Map<string, DeployHook>();
const now = () => new Date().toISOString();
const random = (n: number) => Array.from(crypto.getRandomValues(new Uint8Array(n)), (b) => "abcdefghijkmnopqrstuvwxyz23456789"[b % 33]).join("");

function find(pid: string, id: string) {
  const c = conns.find((x) => x.id === id && x.project_id === pid);
  if (!c) throw new HttpError(404, "not found");
  return c;
}

route("GET", "/projects/{pid}/git-connections", ([pid]) => conns.filter((c) => c.project_id === pid));
route("POST", "/projects/{pid}/git-connections", ([pid], r) => {
  const b = (r.body ?? {}) as { provider?: GitProvider; base_url?: string; ssh_host?: string };
  if (!b.provider || !["gitlab", "gitea", "forgejo"].includes(b.provider)) throw new HttpError(400, "provider must be gitlab, gitea or forgejo");
  const base = (b.base_url ?? "").trim().replace(/\/+$/, "");
  if (!/^https?:\/\/[^/\s]+/.test(base)) throw new HttpError(400, "base_url must be an http:// or https:// address");
  if (conns.some((c) => c.project_id === pid && c.provider === b.provider && c.base_url === base)) throw new HttpError(409, "이 프로젝트에 같은 주소의 연결이 이미 있습니다");
  const id = "gcn_" + random(13);
  const c: GitConnection = {
    id, project_id: pid, provider: b.provider, base_url: base, ssh_host: b.ssh_host ?? "", created_by: "admin", created_at: now(), rotated_at: now(),
    last_delivery_at: null, last_delivery: "", webhook_url: `https://aven.example.com/api/webhooks/git/${id}`,
  };
  conns.push(c);
  return [201, { ...c, secret: random(48) }];
});
route("POST", "/projects/{pid}/git-connections/{cid}/rotate", ([pid, id]) => {
  const c = find(pid, id);
  c.rotated_at = now();
  return { ...c, secret: random(48) };
});
route("DELETE", "/projects/{pid}/git-connections/{cid}", ([pid, id]) => {
  conns.splice(conns.indexOf(find(pid, id)), 1);
  return 204;
});

const HOOK = "/services/{sid}/instances/{eid}/deploy-hook";
const issue = (h: DeployHook) => ({ ...h, url: `https://aven.example.com/api/webhooks/deploy/dh_${random(43)}` });
route("GET", HOOK, ([sid, eid]) => hooks.get(`${sid}${eid}`) ?? { enabled: false });
route("POST", HOOK, ([sid, eid]) => {
  if (hooks.has(`${sid}${eid}`)) throw new HttpError(409, "배포 웹훅이 이미 있습니다. 새 URL이 필요하면 교체하세요");
  const h: DeployHook = { enabled: true, created_by: "admin", created_at: now(), rotated_at: now(), last_used_at: null };
  hooks.set(`${sid}${eid}`, h);
  return [201, issue(h)];
});
route("POST", HOOK + "/rotate", ([sid, eid]) => {
  const h = hooks.get(`${sid}${eid}`);
  if (!h) throw new HttpError(404, "not found");
  h.rotated_at = now();
  return issue(h);
});
route("DELETE", HOOK, ([sid, eid]) => {
  if (!hooks.delete(`${sid}${eid}`)) throw new HttpError(404, "not found");
  return 204;
});
