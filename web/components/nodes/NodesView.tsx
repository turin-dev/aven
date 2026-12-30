"use client";

import Link from "next/link";
import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { ArrowRightLeft, Box, CheckCircle2, ChevronDown, Cpu, Globe, HardDrive, House, Loader2, MemoryStick, MoreVertical, Network, Pencil, Plus, Power, Server, Tag, Trash2, Undo2, Unplug } from "lucide-react";
import { api, ApiError, type JoinToken, type AvenNode, type NodeIngressMode, type NodeIPv6Status } from "@/lib/api";
import { qk, useMe, useNodeMetrics, useNodes } from "@/lib/queries";
import { canvasHref } from "@/lib/nav";
import { lock, NO_PERM } from "../Perm";
import { STATUS_LABEL } from "../StatusBadge";
import { fmtBytes, fmtRelative, fmtTime } from "@/lib/format";
import { diskLevel, fmtPct, nodeUsage } from "@/lib/metrics";
import { t, tr } from "@/lib/i18n";
import { Button, CopyButton, Dialog, EmptyState, ErrorBox, Field, IconButton, Input, Menu, MenuItem, RowList, Select, Spinner, Textarea, Toggle, cx, errorMessage } from "../ui";
import { Gauge } from "./Gauge";
import { NodeGpus } from "./NodeGpus";
import { drainNode, invalidatePlacements, useNodePlacements, type DrainResult, type Placement } from "./nodeApi";
import { NodeCpuPlanDialog } from "./NodeCpuPlan";
import { draftToTraits, NodeTraitsBadges, NodeTraitsDialog, NodeTraitsFields, NodeUsageLine, traitsToDraft } from "./NodeTraits";
import { KubernetesStacksDialog } from "./KubernetesStacksDialog";
import { KubernetesHelmDialog } from "./KubernetesHelmDialog";

const NAME_RE = /^[a-z0-9]([a-z0-9-]*[a-z0-9])?$/;

/**
 * The node API answers in English for CLI users. Turn the messages an operator can act on into
 * Korean source strings (translated by t()) and keep anything unknown as it is.
 */
export function nodeError(e: unknown): unknown {
  const msg = errorMessage(e);
  const map: [RegExp, string][] = [
    [/still has instances/i, t("이 노드에 서비스가 남아 있습니다. 먼저 노드를 비우거나, 강제 제거로 그 서비스를 오프라인으로 만드세요.")],
    [/no other schedulable online node/i, t("서비스를 옮길 다른 노드가 없습니다. 배포를 받는 온라인 노드가 하나 이상 더 있어야 합니다.")],
    [/target node .* is not available/i, t("고른 노드로 옮길 수 없습니다. 연결되어 있고 새 배포를 받는 노드여야 합니다.")],
    [/target must be a different node/i, t("비우는 노드와 다른 노드를 고르세요.")],
    [/node has no paired Hyper-V host/i, t("이 노드에 Hyper-V 호스트가 연결되어 있지 않습니다.")],
    [/Hyper-V host is offline/i, t("Hyper-V 호스트가 Aven 서버에 연결되지 않았습니다.")],
    [/Hyper-V command is already pending/i, t("이 VM의 전원 명령을 처리 중입니다.")],
    [/local node cannot be (drained|deleted)/i, t("이 서버(로컬 노드)는 비우거나 제거할 수 없습니다.")],
    [/node not found/i, t("노드를 찾을 수 없습니다. 이미 제거되었을 수 있습니다.")],
    [/node still has Kubernetes stacks/i, t("Kubernetes 리소스 스택을 먼저 삭제하고 정리가 끝날 때까지 기다리세요.")],
  ];
  for (const [re, text] of map) if (re.test(msg)) return new Error(text);
  if (e instanceof ApiError && e.status === 403) return new Error(t("서버 관리자만 노드를 관리할 수 있습니다. 서버 owner가 이 기능을 막아 두었을 수도 있습니다."));
  return e;
}

/** What a remote node cannot do yet (kept in sync with docs/api-v1.md "v1.2 deviations"). */
function RemoteLimits({ className }: { className?: string }) {
  return (
    <div className={cx("rounded-md bg-gray-50 px-3.5 py-3 text-xs leading-relaxed text-gray-500", className)}>
      <div className="mb-1 font-semibold text-gray-600">{t("원격 노드에서 아직 안 되는 것")}</div>
      <ul className="list-disc space-y-0.5 pl-4">
        <li>{t("TCP 프록시, 유휴 시 잠자기(sleep), 볼륨 백업·복원")}</li>
        <li>{t("HTTP 접근 로그(서비스별 지표와 로그는 됩니다)")}</li>
        <li>{t("다른 노드에 있는 서비스와의 비공개 네트워크 연결")}</li>
        <li>{t("노드를 옮겨도 볼륨 데이터는 옮겨지지 않습니다(새 노드에서 빈 볼륨으로 시작)")}</li>
      </ul>
    </div>
  );
}

export const NODE_STATUS: Record<AvenNode["status"], { label: string; dot: string; text: string }> = {
  online: { label: t("온라인"), dot: "bg-green-500", text: "text-success" },
  offline: { label: t("오프라인"), dot: "bg-red-500", text: "text-danger" },
  draining: { label: t("비우는 중"), dot: "bg-yellow-500 animate-soft-pulse", text: "text-yellow-600" },
};

/** Tiny line chart without axes for list rows. */
export function Sparkline({ values, max, color = "var(--pink-600)", label }: { values: number[]; max?: number; color?: string; label: string }) {
  const w = 96;
  const h = 26;
  if (values.length < 2) return <span className="inline-block h-[26px] w-[96px]" aria-hidden="true" />;
  const top = Math.max(max ?? 0, ...values) || 1;
  const pts = values.map((v, i) => `${((i / (values.length - 1)) * w).toFixed(1)},${(h - 2 - (v / top) * (h - 4)).toFixed(1)}`).join(" ");
  return (
    <svg width={w} height={h} viewBox={`0 0 ${w} ${h}`} role="img" aria-label={label} className="shrink-0">
      <polyline points={`0,${h} ${pts} ${w},${h}`} fill={color} fillOpacity={0.12} stroke="none" />
      <polyline points={pts} fill="none" stroke={color} strokeWidth={1.25} strokeLinejoin="round" />
    </svg>
  );
}

function addr(n: AvenNode) {
  return n.address.ipv6 ?? n.address.ipv4 ?? n.address.private ?? t("주소 없음");
}

function runtimeLabel(n: AvenNode) {
  return n.runtime === "kubernetes" ? "Kubernetes" : "Docker";
}

/* ── add node ───────────────────────────────────────────────────────── */

function useCountdown(until: string | null) {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (!until) return;
    const timer = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(timer);
  }, [until]);
  if (!until) return null;
  const s = Math.max(0, Math.round((Date.parse(until) - now) / 1000));
  return { s, text: `${Math.floor(s / 60)}:${String(s % 60).padStart(2, "0")}` };
}

function kubernetesInstallCommand(token: JoinToken) {
  const shQuote = (value: string) => "'" + value.replace(/'/g, "'\\''") + "'";
  const chart = token.chart_url || "deploy/charts/aven-kubernetes-agent";
  const serverURL = token.server_url || "https://aven.example.com";
  const devImageTag = token.chart_url ? "" : " --set-string image.tag=latest";
  return [
    "set -euo pipefail",
    "printf 'Paste the one-time Aven join token, then press Enter: '",
    "IFS= read -r -s AVEN_JOIN_TOKEN",
    "printf '\\n'",
    "umask 077",
    "token_file=\"$(mktemp)\"",
    "trap 'rm -f \"$token_file\"' EXIT",
    "printf '%s' \"$AVEN_JOIN_TOKEN\" > \"$token_file\"",
    "unset AVEN_JOIN_TOKEN",
    "kubectl create namespace aven-system --dry-run=client -o yaml | kubectl apply -f -",
    "kubectl --namespace aven-system create secret generic aven-kubernetes-agent-join --from-file=token=\"$token_file\" --dry-run=client -o yaml | kubectl apply -f -",
    `helm upgrade --install aven-kubernetes-agent ${shQuote(chart)} --namespace aven-system --create-namespace --set-string serverURL=${shQuote(serverURL)} --set-string joinTokenSecretName=aven-kubernetes-agent-join${devImageTag}`,
  ].join("\n");
}

export function AddNodeDialog({ open, onClose }: { open: boolean; onClose: () => void }) {
  const qc = useQueryClient();
  const nodes = useNodes(open);
  const [name, setName] = useState("");
  const [platform, setPlatform] = useState<"docker" | "windows" | "windows-server" | "kubernetes">("docker");
  // Windows computers are Docker nodes too: in Docker Desktop, or in a Hyper-V VM on Windows Server.
  const runtime = platform === "kubernetes" ? "kubernetes" : "docker";
  const [traits, setTraits] = useState(() => traitsToDraft());
  const [tok, setTok] = useState<JoinToken | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const known = useRef<Set<string> | null>(null);
  const left = useCountdown(tok?.expires_at ?? null);

  const joined = useMemo(() => {
    if (!tok || !known.current) return null;
    return (nodes.data ?? []).find((n) => !known.current!.has(n.id) && n.status === "online" && n.runtime === runtime && (!name.trim() || n.name === name.trim())) ?? null;
  }, [nodes.data, tok, name, runtime]);

  const close = () => {
    setTok(null);
    setName("");
    setPlatform("docker");
    setTraits(traitsToDraft());
    setError(null);
    known.current = null;
    onClose();
  };

  const generate = async () => {
    if (busy) return;
    if (name.trim() && !NAME_RE.test(name.trim())) return setError(t("이름에는 영문 소문자, 숫자, 하이픈(-)만 쓸 수 있습니다."));
    let parsed;
    try {
      parsed = draftToTraits(traits);
    } catch (e) {
      return setError(e);
    }
    setBusy(true);
    setError(null);
    try {
      const snapshot = await api.nodes();
      known.current = new Set(snapshot.map((n) => n.id));
      qc.setQueryData(qk.nodes, snapshot);
      setTok(await api.createJoinToken({ ...(name.trim() && { name: name.trim() }), runtime, ...((platform === "windows" || platform === "windows-server") && { host_os: platform }), ...(parsed && { traits: parsed }) }));
    } catch (e) {
      setError(e);
    } finally {
      setBusy(false);
    }
  };

  const expired = left !== null && left.s === 0 && !joined;

  return (
    <Dialog
      open={open}
      onClose={() => !busy && close()}
      title={t("노드 추가")}
      wide
      footer={
        !tok ? (
          <>
            <Button variant="ghost" onClick={close} disabled={busy}>
              {t("취소")}
            </Button>
            <Button variant="primary" loading={busy} onClick={generate}>
              {t("설치 명령 만들기")}
            </Button>
          </>
        ) : (
          <Button
            disabled={busy}
            variant={joined ? "primary" : "ghost"}
            onClick={() => {
              qc.invalidateQueries({ queryKey: qk.nodes });
              close();
            }}
          >
            {joined ? t("완료") : t("닫기")}
          </Button>
        )
      }
    >
      <div className="space-y-5">
        {!tok ? (
          <>
            <p>{platform === "windows"
              ? t("Windows 10·11 PC를 노드로 연결합니다. Docker Desktop이 Linux 컨테이너 모드로 실행 중이어야 하고, 에이전트와 앱은 그 안의 컨테이너로 돕니다. 관리자 권한은 필요 없습니다. 이 PC에서 Aven 서버로 HTTPS 연결이 되어야 하고, 노드의 aven-proxy가 80/443 포트를 씁니다.")
              : platform === "windows-server"
              ? t("Windows Server를 노드로 연결합니다. Docker Desktop은 Windows Server를 지원하지 않으므로 Hyper-V로 Ubuntu VM을 만들고 그 안에서 앱을 돌립니다. x64 Windows Server와 관리자 권한이 필요하고, VM에서 이 Aven 서버로 HTTPS 연결이 되어야 합니다.")
              : platform === "docker"
              ? t("다른 서버를 노드로 연결하면 서비스를 그 서버에 배포할 수 있습니다. 새 서버에서 실행할 설치 명령을 만들어 드립니다. Docker와 systemd가 있는 Linux(amd64, arm64)가 필요하고, 그 서버에서 이 Aven 서버로 HTTPS 연결이 되어야 합니다. 노드의 aven-proxy가 그 서버의 80/443 포트를 씁니다.")
              : t("Kubernetes 클러스터를 Aven에 추가합니다. 클러스터 안에 Aven controller를 Helm chart로 설치하며, Docker 노드와 함께 사용할 수 있습니다. kubectl과 Helm이 설정된 터미널이 필요하고 controller에서 Aven 서버로 HTTPS 연결이 되어야 합니다.")}</p>
            {runtime === "docker" ? <RemoteLimits /> : null}
            <Field label={t("런타임")}>
              <Select value={platform} onChange={(e) => setPlatform(e.target.value as typeof platform)}>
                <option value="docker">{t("Docker 노드")}</option>
                <option value="windows">{t("Windows (Docker Desktop)")}</option>
                <option value="windows-server">{t("Windows Server (Hyper-V VM)")}</option>
                <option value="kubernetes">{t("Kubernetes 클러스터")}</option>
              </Select>
            </Field>
            <Field label={t("노드 이름")} hint={t("비워 두면 서버의 hostname을 씁니다.")}>
              <Input mono autoFocus value={name} onChange={(e) => setName(e.target.value.toLowerCase())} placeholder="hel-2" onKeyDown={(e) => e.key === "Enter" && generate()} />
            </Field>
            <section className="space-y-3 border-t border-gray-200 pt-4">
              <div>
                <h4 className="text-sm font-semibold text-foreground">{t("어떤 기계인가요?")}</h4>
                <p className="mt-0.5 text-xs text-gray-500">
                  {t("전기요금, 회선 같은 사정을 적어 두면 노드 목록에 함께 보입니다. 모두 선택이고 나중에 고칠 수 있습니다.")}
                </p>
              </div>
              <NodeTraitsFields draft={traits} onChange={setTraits} />
            </section>
            {error ? <ErrorBox error={error} /> : null}
          </>
        ) : (
          <>
            <ol className="space-y-5">
              {tok.windows_command ? (
                <li>
                  <StepTitle n={1}>{t("관리자 권한 PowerShell에서 이 명령을 실행해 Ubuntu VM을 만드세요")}</StepTitle>
                  <div className="relative rounded-md border border-gray-200 bg-background">
                    <pre className="max-h-[120px] overflow-auto whitespace-pre-wrap break-all px-3.5 py-3 pr-12 font-mono text-xs leading-relaxed text-foreground">{tok.windows_command}</pre>
                    <CopyButton value={tok.windows_command} label={t("VM 생성 명령 복사")} className="absolute right-1.5 top-1.5" />
                  </div>
                  <p className="mt-2 text-xs text-gray-500">{t("Hyper-V 역할이 없으면 설치하는 명령을 알려 줍니다. 설치하고 서버를 재시작한 뒤 다시 실행하세요. VM 창에서 Ubuntu 설치를 마치세요. 설치 중 OpenSSH 서버를 선택하면 다음 명령을 SSH로 붙여 넣을 수 있습니다.")}</p>
                </li>
              ) : null}
              <li>
                {runtime === "docker" ? (
                  <>
                    <StepTitle n={tok.windows_command ? 2 : 1}>{tok.windows_command ? t("Ubuntu VM 안에서 이 명령을 실행하세요 (sudo 권한 필요)") : platform === "windows" ? t("Docker Desktop을 켠 Windows PC의 PowerShell에서 이 명령을 실행하세요") : t("새 서버에서 이 명령을 실행하세요 (sudo 권한 필요)")}</StepTitle>
                    <div className="relative rounded-md border border-gray-200 bg-background">
                      <pre className="max-h-[120px] overflow-auto whitespace-pre-wrap break-all px-3.5 py-3 pr-12 font-mono text-xs leading-relaxed text-foreground">{tok.command}</pre>
                      <CopyButton value={tok.command} label={t("설치 명령 복사")} className="absolute right-1.5 top-1.5" />
                    </div>
                  </>
                ) : (
                  <>
                    <StepTitle n={1}>{t("가입 토큰을 Secret으로 저장하고 Helm chart를 설치하세요")}</StepTitle>
                    <p className="mb-2 text-xs text-gray-500">{t("먼저 토큰을 복사하세요. 아래 명령을 실행하면 토큰 입력을 요청하며, 토큰을 셸 명령 기록이나 프로세스 인자에 넣지 않습니다.")}</p>
                    <div className="relative rounded-md border border-gray-200 bg-gray-50 px-3.5 py-3 pr-12 font-mono text-xs break-all">
                      {tok.token}
                      <CopyButton value={tok.token} label={t("가입 토큰 복사")} className="absolute right-1.5 top-1.5" />
                    </div>
                    {!tok.chart_url ? <p className="mt-2 text-xs text-amber-700">{t("개발 버전에서는 Aven 저장소를 checkout한 뒤 chart 경로를 사용합니다.")}</p> : null}
                    <div className="relative mt-2 rounded-md border border-gray-200 bg-background">
                      <pre className="max-h-[220px] overflow-auto whitespace-pre-wrap break-all px-3.5 py-3 pr-12 font-mono text-xs leading-relaxed text-foreground">{kubernetesInstallCommand(tok)}</pre>
                      <CopyButton value={kubernetesInstallCommand(tok)} label={t("Helm 설치 명령 복사")} className="absolute right-1.5 top-1.5" />
                    </div>
                  </>
                )}
                <div className={cx("mt-2 text-xs", expired ? "text-danger" : "text-gray-500")}>
                  {expired ? (
                    <>
                      {tr("토큰이 만료되었습니다. {action}", {
                        action: (
                          <button type="button" onClick={generate} disabled={busy} className="cursor-pointer underline underline-offset-2 hover:text-foreground disabled:opacity-50">
                            {t("새로 만들기")}
                          </button>
                        ),
                      })}
                    </>
                  ) : (
                    <>
                      {runtime === "docker"
                        ? tr("명령에 한 번만 쓸 수 있는 가입 토큰이 들어 있습니다. 다른 사람과 공유하지 마세요 · {left} 후 만료 ({time})", {
                            left: <span className="tabular-nums">{left?.text}</span>,
                            time: fmtTime(tok.expires_at),
                          })
                        : tr("가입 토큰은 한 번만 쓸 수 있습니다. 다른 사람과 공유하지 마세요 · {left} 후 만료 ({time})", {
                            left: <span className="tabular-nums">{left?.text}</span>,
                            time: fmtTime(tok.expires_at),
                          })}
                    </>
                  )}
                </div>
              </li>
              <li>
                <StepTitle n={tok.windows_command ? 3 : 2}>{t("노드가 연결되기를 기다리는 중")}</StepTitle>
                {joined ? (
                  <div className="flex items-center gap-3 rounded-md bg-success-surface px-3.5 py-3 text-sm">
                    <CheckCircle2 className="size-5 shrink-0 text-success" />
                    <div className="min-w-0 flex-1">
                      <div className="font-semibold text-foreground">{t("{name} 연결됨", { name: joined.name })}</div>
                      <div className="text-gray-600">
                        {tr("{cores}코어 · {memory} 메모리 · {addr}", {
                          cores: joined.cpu_cores,
                          memory: fmtBytes(joined.memory_bytes),
                          addr: <span className="font-mono text-xs">{addr(joined)}</span>,
                        })}
                      </div>
                      <div className="mt-1.5 space-y-1.5">
                        <NodeGpus n={joined} />
                        <NodeTraitsBadges n={joined} />
                      </div>
                    </div>
                  </div>
                ) : (
                  <div className="flex items-center gap-3 rounded-md bg-gray-50 px-3.5 py-3 text-sm text-gray-600">
                    <Loader2 className="size-4 shrink-0 animate-spin text-pink-600" />
                    <span>
                      {platform === "windows"
                        ? tr("에이전트가 서버에 접속하면 자동으로 표시됩니다. 문제가 있으면 이 PC에서 {cmd}를 확인하세요.", {
                            cmd: <code className="font-mono text-xs">docker logs aven-agent</code>,
                          })
                        : tr("에이전트가 서버에 접속하면 자동으로 표시됩니다. 문제가 있으면 새 서버에서 {cmd}를 확인하세요.", {
                            cmd: <code className="font-mono text-xs">journalctl -u aven-agent</code>,
                          })}
                    </span>
                  </div>
                )}
              </li>
            </ol>
            {tok.windows_command ? <p className="text-xs text-gray-500">{joined ? t("대시보드에서 VM을 켜고 끄려면 노드 메뉴에서 Hyper-V 호스트를 연결하세요.") : t("외부에서 앱에 접속하려면 방화벽이나 공유기에서 TCP 80·443을 VM으로 전달하세요.")}</p> : platform === "windows" ? <p className="text-xs text-gray-500">{t("Docker Desktop 설정에서 로그인할 때 시작하도록 켜고, Windows의 자동 절전을 끄세요. PC가 꺼지거나 절전 모드로 들어가면 노드도 오프라인이 됩니다. 외부에서 앱에 접속하려면 공유기에서 TCP 80·443을 이 PC로 전달하세요.")}</p> : null}
            {error || nodes.error ? <ErrorBox error={error ?? nodes.error} /> : null}
          </>
        )}
      </div>
    </Dialog>
  );
}

function StepTitle({ n, children }: { n: number; children: ReactNode }) {
  return (
    <div className="mb-2 flex items-center gap-2 text-sm font-medium text-foreground">
      <span className="flex size-5 shrink-0 items-center justify-center rounded-full bg-gray-100 text-xs text-gray-600">{n}</span>
      {children}
    </div>
  );
}

function PairHyperVHostDialog({ node, onClose }: { node: AvenNode | null; onClose: () => void }) {
  const [vmName, setVmName] = useState("AvenRegion");
  const [token, setToken] = useState<JoinToken | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const left = useCountdown(token?.expires_at ?? null);
  const close = () => {
    if (busy) return;
    setVmName("AvenRegion");
    setToken(null);
    setError(null);
    onClose();
  };
  const generate = async () => {
    if (!node || busy) return;
    if (!/^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$/.test(vmName.trim())) return setError(new Error(t("VM 이름은 영문자, 숫자, 점, 하이픈, 밑줄만 쓸 수 있습니다.")));
    setBusy(true);
    setError(null);
    try {
      setToken(await api.createHyperVNodePairToken(node.id, vmName.trim()));
    } catch (e) {
      setError(e);
    } finally {
      setBusy(false);
    }
  };
  const expired = left !== null && left.s === 0;
  return (
    <Dialog
      open={!!node}
      onClose={close}
      title={t("Hyper-V 호스트 연결")}
      wide
      footer={
        token ? (
          <Button variant="ghost" onClick={close}>{t("닫기")}</Button>
        ) : (
          <>
            <Button variant="ghost" onClick={close} disabled={busy}>{t("취소")}</Button>
            <Button variant="primary" loading={busy} onClick={generate}>{t("연결 명령 만들기")}</Button>
          </>
        )
      }
    >
      <div className="space-y-4">
        {!token ? (
          <>
            <p>{t("Windows Server에서 이 노드의 Ubuntu VM 전원을 제어할 Hyper-V 호스트를 연결합니다. 토큰은 한 번만 쓸 수 있고 15분 후 만료됩니다.")}</p>
            <Field label={t("Hyper-V VM 이름")}>
              <Input mono autoFocus value={vmName} onChange={(e) => setVmName(e.target.value)} onKeyDown={(e) => e.key === "Enter" && void generate()} />
            </Field>
            {error ? <ErrorBox error={error} /> : null}
          </>
        ) : (
          <>
            <p>{t("Windows Server의 관리자 PowerShell에서 이 명령을 실행하세요. 토큰은 한 번만 쓸 수 있으므로 다른 사람과 공유하지 마세요.")}</p>
            <div className="relative rounded-md border border-gray-200 bg-background">
              <pre className="max-h-[180px] overflow-auto whitespace-pre-wrap break-all px-3.5 py-3 pr-12 font-mono text-xs leading-relaxed text-foreground">{token.command}</pre>
              <CopyButton value={token.command} label={t("연결 명령 복사")} className="absolute right-1.5 top-1.5" />
            </div>
            <p className={cx("text-xs", expired ? "text-danger" : "text-gray-500")}>
              {expired ? t("토큰이 만료되었습니다. 창을 닫고 새 연결 명령을 만드세요.") : t("{left} 후 만료", { left: left?.text ?? "15:00" })}
            </p>
          </>
        )}
      </div>
    </Dialog>
  );
}

/* ── edit dialogs ───────────────────────────────────────────────────── */

function RenameNode({ node, onClose }: { node: AvenNode | null; onClose: () => void }) {
  const qc = useQueryClient();
  const [name, setName] = useState(node?.name ?? "");
  const [prev, setPrev] = useState(node);
  const [error, setError] = useState<unknown>(null);
  const [busy, setBusy] = useState(false);
  if (prev !== node) {
    setPrev(node);
    setName(node?.name ?? "");
    setError(null);
  }
  const save = async () => {
    if (!node || busy) return;
    if (!NAME_RE.test(name.trim())) return setError(t("이름에는 영문 소문자, 숫자, 하이픈(-)만 쓸 수 있습니다."));
    if (name.trim().length > 63) return setError(t("이름은 63자 이하로 적으세요."));
    setBusy(true);
    try {
      await api.updateNode(node.id, { name: name.trim() });
      await qc.invalidateQueries({ queryKey: qk.nodes });
      onClose();
    } catch (e) {
      setError(nodeError(e));
    } finally {
      setBusy(false);
    }
  };
  return (
    <Dialog
      open={!!node}
      onClose={() => !busy && onClose()}
      title={t("노드 이름 바꾸기")}
      footer={
        <>
          <Button variant="ghost" onClick={onClose}>
            {t("취소")}
          </Button>
          <Button variant="primary" loading={busy} onClick={save}>
            {t("저장")}
          </Button>
        </>
      }
    >
      <div className="space-y-3 pt-1">
        <Input mono autoFocus value={name} onChange={(e) => setName(e.target.value.toLowerCase())} onKeyDown={(e) => e.key === "Enter" && save()} aria-label={t("노드 이름")} />
        {error ? <ErrorBox error={error} /> : null}
      </div>
    </Dialog>
  );
}

function LabelsNode({ node, onClose }: { node: AvenNode | null; onClose: () => void }) {
  const qc = useQueryClient();
  const toText = (l: Record<string, string>) =>
    Object.entries(l)
      .map(([k, v]) => `${k}=${v}`)
      .join("\n");
  const [text, setText] = useState(toText(node?.labels ?? {}));
  const [prev, setPrev] = useState(node);
  const [error, setError] = useState<unknown>(null);
  const [busy, setBusy] = useState(false);
  if (prev !== node) {
    setPrev(node);
    setText(toText(node?.labels ?? {}));
    setError(null);
  }
  const save = async () => {
    if (!node || busy) return;
    const labels: Record<string, string> = {};
    for (const line of text.split("\n").map((l) => l.trim()).filter(Boolean)) {
      const i = line.indexOf("=");
      if (i <= 0) return setError(t("\"{line}\": 키=값 형식으로 적으세요.", { line }));
      const key = line.slice(0, i).trim();
      if (key in labels) return setError(t("\"{key}\" 키가 두 번 있습니다.", { key }));
      labels[key] = line.slice(i + 1).trim();
    }
    setBusy(true);
    try {
      await api.updateNode(node.id, { labels });
      await qc.invalidateQueries({ queryKey: qk.nodes });
      onClose();
    } catch (e) {
      setError(e);
    } finally {
      setBusy(false);
    }
  };
  return (
    <Dialog
      open={!!node}
      onClose={() => !busy && onClose()}
      title={t("{name} 라벨", { name: node?.name ?? "" })}
      footer={
        <>
          <Button variant="ghost" onClick={onClose}>
            {t("취소")}
          </Button>
          <Button variant="primary" loading={busy} onClick={save}>
            {t("저장")}
          </Button>
        </>
      }
    >
      <div className="space-y-3 pt-1">
        <p>{t("한 줄에 하나씩 키=값으로 적으세요. 노드를 구분하는 메모로 쓰입니다.")}</p>
        <p className="text-xs text-gray-500">{tr("{key}는 Cloudflare Load Balancing이 가까운 노드를 고를 때 쓰는 위치입니다(위도,경도, 예: 37.57,126.98).", { key: <code className="font-mono">geo</code> })}</p>
        <Textarea mono rows={5} value={text} onChange={(e) => setText(e.target.value)} placeholder={"region=example-region\ndisk=nvme"} aria-label={t("라벨")} />
        {error ? <ErrorBox error={error} /> : null}
      </div>
    </Dialog>
  );
}

const HOST_RE = /^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$/;

/** 공개 진입(ingress) 설정: 방식, CNAME 대상 이름, TCP 프록시 호스트. 로컬 노드는 서버 env(AVEN_INGRESS_*)가 있으면 그 값이 우선한다. */
function IngressNode({ node, onClose }: { node: AvenNode | null; onClose: () => void }) {
  const qc = useQueryClient();
  const [mode, setMode] = useState<NodeIngressMode>(node?.ingress_mode ?? "direct");
  const [host, setHost] = useState(node?.ingress_hostname ?? "");
  const [tcp, setTcp] = useState(node?.tcp_hostname ?? "");
  const [pool, setPool] = useState(node?.ipv6_pool ?? "");
  const [prev, setPrev] = useState(node);
  const [error, setError] = useState<unknown>(null);
  const [busy, setBusy] = useState(false);
  if (prev !== node) {
    setPrev(node);
    setMode(node?.ingress_mode ?? "direct");
    setHost(node?.ingress_hostname ?? "");
    setTcp(node?.tcp_hostname ?? "");
    setPool(node?.ipv6_pool ?? "");
    setError(null);
  }
  const save = async () => {
    if (!node || busy) return;
    const h = host.trim().toLowerCase().replace(/\.$/, "");
    const tcpHost = tcp.trim().toLowerCase().replace(/\.$/, "");
    for (const v of [h, tcpHost]) if (v && !HOST_RE.test(v)) return setError(t("\"{host}\": 올바른 호스트 이름이 아닙니다.", { host: v }));
    const p = pool.trim().toLowerCase();
    const pm = /^([0-9a-f:]+)\/(\d{1,3})$/.exec(p);
    if (p && (!pm?.[1]?.includes(":") || !pm[2] || +pm[2] < 64 || +pm[2] > 120)) return setError(t("\"{pool}\": IPv6 풀은 /64 ~ /120 IPv6 CIDR이어야 합니다.", { pool: p }));
    setBusy(true);
    try {
      // 풀은 바뀐 경우에만 보낸다(서버가 노드의 주소와 겹치는지 확인한다).
      await api.updateNode(node.id, { ingress_mode: mode, ingress_hostname: h, tcp_hostname: tcpHost, ...(p !== (node.ipv6_pool ?? "") ? { ipv6_pool: p } : {}) });
      await qc.invalidateQueries({ queryKey: qk.nodes });
      onClose();
    } catch (e) {
      setError(e);
    } finally {
      setBusy(false);
    }
  };
  return (
    <Dialog
      open={!!node}
      onClose={() => !busy && onClose()}
      title={t("{name} 공개 진입", { name: node?.name ?? "" })}
      footer={
        <>
          <Button variant="ghost" onClick={onClose}>
            {t("취소")}
          </Button>
          <Button variant="primary" loading={busy} onClick={save}>
            {t("저장")}
          </Button>
        </>
      }
    >
      <div className="space-y-3 pt-1">
        <Field label={t("진입 방식")} hint={t("Cloudflare 터널 노드에 새로 만드는 도메인은 TLS 끔과 X-Forwarded-Proto 신뢰로 만들어집니다.")}>
          <Select value={mode} onChange={(e) => setMode(e.target.value as NodeIngressMode)} aria-label={t("진입 방식")}>
            <option value="direct">{t("직접(공인 IP)")}</option>
            <option value="cloudflare_tunnel">{t("Cloudflare 터널")}</option>
          </Select>
        </Field>
        <Field label={t("Ingress 호스트 이름")} hint={t("커스텀 도메인이 CNAME으로 가리킬 이름입니다. 비우면 A/AAAA 레코드를 안내합니다.")}>
          <Input mono value={host} onChange={(e) => setHost(e.target.value)} placeholder="main.edge.example.com" aria-label={t("Ingress 호스트 이름")} />
        </Field>
        <Field label={t("TCP 프록시 호스트")} hint={t("TCP 프록시 접속 주소의 호스트입니다. 비우면 기존 방식으로 정합니다.")}>
          <Input mono value={tcp} onChange={(e) => setTcp(e.target.value)} placeholder="tcp.example.com" aria-label={t("TCP 프록시 호스트")} />
        </Field>
        <Field
          label={t("IPv6 풀")}
          hint={t("도메인마다 이 대역에서 전용 공개 IPv6(/128)를 하나씩 배정해 노드 인터페이스에 붙입니다. /64 ~ /120, 노드의 기본 IPv6와 겹치면 안 됩니다. 비우면 모든 도메인이 노드 기본 IPv6를 같이 씁니다.")}
        >
          <Input mono value={pool} onChange={(e) => setPool(e.target.value)} placeholder="2001:db8:1:d::/80" aria-label={t("IPv6 풀")} />
        </Field>
        {node?.ipv6_status ? <IPv6PoolStatus st={node.ipv6_status} /> : null}
        {node?.is_local ? (
          <p className="text-xs text-gray-500">
            {t("로컬 노드는 서버 환경 변수(AVEN_INGRESS_MODE, AVEN_INGRESS_HOSTNAME, AVEN_TCP_PROXY_DOMAIN, AVEN_IPV6_POOL)가 있으면 그 값이 우선합니다.")}
          </p>
        ) : null}
        {error ? <ErrorBox error={error} /> : null}
      </div>
    </Dialog>
  );
}

/** 도메인별 IPv6 반영 상태 한 줄. */
function IPv6PoolStatus({ st }: { st: NodeIPv6Status }) {
  const text =
    st.supported === false
      ? t("이 노드에서는 주소를 붙이지 못합니다: {reason}", { reason: st.reason ?? t("지원하지 않음") })
      : st.supported === null
        ? t("아직 반영 전이거나 노드가 오프라인입니다.")
        : t("{iface}에 {present}/{desired}개 주소가 붙어 있습니다.", { iface: st.iface ?? "", present: st.present, desired: st.desired });
  return (
    <div className={cx("text-xs", st.supported === false || st.last_error ? "text-yellow-700" : "text-gray-500")} data-testid="ipv6-pool-status">
      <p>{text}</p>
      {st.last_error ? <p>{t("오류: {error}", { error: st.last_error })}</p> : null}
      {st.foreign?.length ? <p>{t("풀 안의 다른 주소(건드리지 않음): {addrs}", { addrs: st.foreign.join(", ") })}</p> : null}
    </div>
  );
}

/** Type-to-confirm removal. Nodes with services need a drain first or an explicit force (services go offline). */
function RemoveNode({ node, placed, onClose, onDrain }: { node: AvenNode | null; placed?: number | undefined; onClose: () => void; onDrain: (n: AvenNode) => void }) {
  const qc = useQueryClient();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const [typed, setTyped] = useState("");
  const [force, setForce] = useState(false);
  // The server refused because services are still placed there (409), even if we could not count them.
  const [hasInstances, setHasInstances] = useState(false);
  const [prev, setPrev] = useState(node);
  if (prev !== node) {
    setPrev(node);
    setError(null);
    setTyped("");
    setForce(false);
    setHasInstances(false);
  }
  const count = placed ?? 0;
  const needsForce = count > 0 || hasInstances;
  const run = async () => {
    if (!node || busy) return;
    setBusy(true);
    setError(null);
    try {
      await api.deleteNode(node.id, needsForce && force);
      await qc.invalidateQueries({ queryKey: qk.nodes });
      await Promise.all([
        qc.invalidateQueries({ queryKey: ["canvas"] }),
        qc.invalidateQueries({ queryKey: ["instance"] }),
        qc.invalidateQueries({ queryKey: ["resolved"] }),
        qc.invalidateQueries({ queryKey: qk.instanceOverview }),
        invalidatePlacements(qc),
      ]);
      onClose();
    } catch (e) {
      if (e instanceof ApiError && e.status === 409 && /still has instances/i.test(e.message)) {
        setHasInstances(true);
        setError(null);
      } else setError(nodeError(e));
    } finally {
      setBusy(false);
    }
  };
  const online = node?.status !== "offline";
  const ready = !!node && typed === node.name && (!needsForce || force);
  return (
    <Dialog
      open={!!node}
      onClose={() => !busy && onClose()}
      title={t("{name} 노드 제거", { name: node?.name ?? "" })}
      footer={
        <>
          <Button variant="ghost" onClick={onClose} disabled={busy}>
            {t("취소")}
          </Button>
          <Button variant="danger" loading={busy} disabled={!ready} onClick={run}>
            {needsForce ? t("강제 제거") : t("제거")}
          </Button>
        </>
      }
    >
      <div className="space-y-3 pt-1">
        <p>{t("노드의 인증 정보가 지워지고 이 노드에는 더 이상 배포하지 않습니다. 그 서버의 컨테이너와 aven-proxy는 직접 정리해야 합니다.")}</p>
        {needsForce && node && (
          <div className="space-y-2.5 rounded-md bg-danger-surface px-3 py-2.5 text-sm text-danger">
            <p>
              {count > 0
                ? t("이 노드에 배치된 서비스가 {count}개 있습니다. 먼저 노드를 비워 다른 노드로 옮기는 것이 안전합니다.", { count })
                : t("서버가 이 노드에 아직 서비스가 남아 있다고 응답했습니다. 먼저 노드를 비워 다른 노드로 옮기는 것이 안전합니다.")}
            </p>
            <div className="flex flex-wrap items-center gap-3">
              <Button size="sm" variant="outline" disabled={busy} onClick={() => { onClose(); onDrain(node); }}>
                <ArrowRightLeft className="size-3.5" />
                {t("노드 비우기")}
              </Button>
            </div>
            <label className="flex items-start gap-2">
              <input type="checkbox" className="mt-0.5 accent-red-600" checked={force} onChange={(e) => setForce(e.target.checked)} disabled={busy} />
              <span>{t("그래도 제거합니다. 남은 서비스는 멈추고 오프라인이 되며, 배치는 이 서버로 돌아갑니다. 다시 배포할 때까지 실행되지 않습니다.")}</span>
            </label>
          </div>
        )}
        {online && (
          <p className="rounded-md bg-gray-50 px-3 py-2 text-sm text-gray-600">
            {tr("에이전트가 아직 연결되어 있습니다. 제거하면 연결이 끊기고 다시 접속할 수 없습니다. 그 서버에서 {cmd}로 에이전트도 멈추세요.", {
              cmd: <code className="font-mono">sudo systemctl disable --now aven-agent</code>,
            })}
          </p>
        )}
        <p>{tr("확인을 위해 노드 이름 {name}을 입력하세요.", { name: <span className="font-mono text-foreground">{node?.name}</span> })}</p>
        <Input mono value={typed} onChange={(e) => setTyped(e.target.value)} aria-label={t("노드 이름 확인")} autoComplete="off" autoFocus onKeyDown={(e) => e.key === "Enter" && ready && run()} />
        {error ? <ErrorBox error={error} /> : null}
      </div>
    </Dialog>
  );
}

/** Drain: stop new deploys on the node and redeploy its services on other nodes (POST /nodes/{nid}/drain). */
function DrainNodeDialog({ node, placements, onClose }: { node: AvenNode | null; placements?: Placement[] | undefined; onClose: () => void }) {
  const qc = useQueryClient();
  const nodes = useNodes();
  const [target, setTarget] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const [result, setResult] = useState<DrainResult | null>(null);
  const [prev, setPrev] = useState(node);
  if (prev !== node) {
    setPrev(node);
    setTarget("");
    setError(null);
    setResult(null);
  }
  const targets = (nodes.data ?? []).filter((n) => node && n.id !== node.id && n.status === "online" && n.schedulable);
  const svcName = (id: string) => placements?.find((p) => p.serviceId === id)?.serviceName ?? id;
  const nodeName = (id: string) => nodes.data?.find((n) => n.id === id)?.name ?? id;
  const run = async () => {
    if (!node || busy) return;
    setBusy(true);
    setError(null);
    try {
      const r = await drainNode(node.id, target || undefined);
      setResult(r);
      await Promise.all([
        qc.invalidateQueries({ queryKey: qk.nodes }),
        qc.invalidateQueries({ queryKey: ["canvas"] }),
        qc.invalidateQueries({ queryKey: qk.instanceOverview }),
        invalidatePlacements(qc),
      ]);
    } catch (e) {
      setError(nodeError(e));
    } finally {
      setBusy(false);
    }
  };
  return (
    <Dialog
      open={!!node}
      onClose={() => !busy && onClose()}
      title={t("{name} 노드 비우기", { name: node?.name ?? "" })}
      footer={
        result ? (
          <Button variant="primary" onClick={onClose}>{t("닫기")}</Button>
        ) : (
          <>
            <Button variant="ghost" onClick={onClose} disabled={busy}>{t("취소")}</Button>
            <Button variant="danger" loading={busy} disabled={targets.length === 0} onClick={run}>
              {t("비우기 시작")}
            </Button>
          </>
        )
      }
    >
      {result ? (
        <div className="space-y-3 pt-1 text-sm" role="status">
          <p className="flex items-center gap-2 font-medium text-foreground">
            <CheckCircle2 className="size-4 text-success" />
            {t("서비스 {moved}개를 옮기기 시작했습니다. 건너뛴 서비스 {skipped}개.", { moved: result.moved.length, skipped: result.skipped.length })}
          </p>
          {result.moved.length > 0 && (
            <ul className="space-y-1 text-gray-600" aria-label={t("옮기는 서비스")}>
              {result.moved.map((m) => (
                <li key={m.instance_id} className="flex flex-wrap gap-x-2">
                  <span className="font-medium text-foreground">{svcName(m.service_id)}</span>
                  <span>→ {nodeName(m.to)}</span>
                  {!m.deployment_id && <span className="text-gray-500">{t("(배치만 바꿈, 다음 배포 때 옮겨짐)")}</span>}
                </li>
              ))}
            </ul>
          )}
          {result.skipped.length > 0 && (
            <ul className="space-y-1 rounded-md bg-warn-surface px-3 py-2 text-warn" aria-label={t("건너뛴 서비스")}>
              {result.skipped.map((k) => (
                <li key={k.instance_id}><span className="font-medium">{svcName(k.service_id)}</span>: {k.reason}</li>
              ))}
            </ul>
          )}
          <p className="text-xs text-gray-500">{t("노드는 새 배포를 받지 않습니다. 다시 받으려면 노드 목록에서 \"배포 받기\"를 켜세요.")}</p>
        </div>
      ) : (
        <div className="space-y-3 pt-1">
          <p>{t("이 노드가 새 배포를 받지 않게 하고, 배치된 서비스를 다른 노드에 다시 배포합니다. 새 노드에서는 볼륨 데이터가 옮겨지지 않아 빈 볼륨으로 시작합니다.")}</p>
          {placements && placements.length > 0 && (
            <p className="text-sm text-gray-600">{t("옮길 서비스: {list}", { list: placements.map((p) => p.serviceName).join(", ") })}</p>
          )}
          {targets.length === 0 ? (
            <p className="rounded-md bg-warn-surface px-3 py-2 text-sm text-warn">{t("서비스를 옮길 다른 노드가 없습니다. 배포를 받는 온라인 노드가 하나 이상 더 있어야 합니다.")}</p>
          ) : (
            <Field label={t("옮길 노드")} hint={t("자동으로 두면 서비스가 적은 노드부터 고르게 나눕니다.")}>
              <Select value={target} onChange={(e) => setTarget(e.target.value)} aria-label={t("옮길 노드")}>
                <option value="">{t("자동(고르게 나누기)")}</option>
                {targets.map((n) => <option key={n.id} value={n.id}>{n.name}{n.is_local ? ` · ${t("이 서버")}` : ""}</option>)}
              </Select>
            </Field>
          )}
          {error ? <ErrorBox error={error} /> : null}
        </div>
      )}
    </Dialog>
  );
}

/* ── list ───────────────────────────────────────────────────────────── */

const PEER_DOT = { ok: "bg-green-500", pending: "bg-gray-400", down: "bg-yellow-500" } as const;

/** Cross-node private networking (mesh gateway) status: listen address and per-peer health (mTLS ping every 30 s). */
function MeshLine({ n }: { n: AvenNode }) {
  const nodes = useNodes();
  const mesh = n.mesh;
  if (!mesh) return null;
  const name = (id: string) => nodes.data?.find((x) => x.id === id)?.name ?? id;
  if (!mesh.enabled) {
    return (
      <div className="flex items-center gap-1.5 text-xs text-gray-500" title={mesh.reason}>
        <Network className="size-3.5 shrink-0" aria-hidden />
        {t("노드 간 사설 네트워크 꺼짐")}{mesh.reason ? ` · ${mesh.reason}` : ""}
      </div>
    );
  }
  return (
    <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-gray-500">
      <span className="flex items-center gap-1.5">
        <Network className="size-3.5 shrink-0" aria-hidden />
        {t("노드 간 사설 네트워크")} <span className="font-mono text-gray-600">{mesh.listen}</span>
      </span>
      {mesh.peers.map((p) => (
        <span key={p.node_id} className="flex items-center gap-1.5" title={p.error ?? (p.last_ok_at ? t("마지막 응답 {time}", { time: fmtTime(p.last_ok_at) }) : undefined)}>
          <span aria-hidden className={cx("size-1.5 rounded-full", PEER_DOT[p.status === "ok" ? "ok" : p.status === "pending" ? "pending" : "down"])} />
          <span className="text-gray-600">{name(p.node_id)}</span>
          <span className={cx(p.status === "ok" ? "tabular-nums" : p.status === "pending" ? "" : "text-warn")}>
            {p.status === "ok" && p.rtt_ms != null ? `${p.rtt_ms.toFixed(1)}ms` : p.status === "ok" ? t("연결됨") : p.status === "pending" ? t("확인 중") : t("연결 안 됨")}
          </span>
        </span>
      ))}
      {mesh.error ? (
        <span className="text-warn" title={mesh.error}>
          {t("오류")}
        </span>
      ) : null}
    </div>
  );
}

/** Services placed on a node (admin view), linked to their canvas. */
function PlacedList({ list }: { list: Placement[] }) {
  if (list.length === 0) return <p className="text-xs text-gray-500">{t("이 노드에 배치된 서비스가 없습니다.")}</p>;
  return (
    <ul className="divide-y divide-gray-100 rounded-md border border-gray-200 text-sm">
      {list.map((p) => (
        <li key={`${p.envId}:${p.serviceId}`} className="flex min-w-0 items-center gap-3 px-3 py-1.5">
          <Box className="size-3.5 shrink-0 text-gray-400" aria-hidden />
          <Link
            href={canvasHref({ svc: p.serviceId }, { project: p.projectId, env: p.envId, ws: p.workspaceId })}
            className="min-w-0 truncate font-medium hover:underline"
          >
            {p.serviceName}
          </Link>
          <span className="min-w-0 flex-1 truncate text-xs text-gray-500">{p.projectName} · {p.envName}</span>
          <span className={cx("shrink-0 text-xs", p.status === "crashed" || p.status === "failed" ? "text-danger" : "text-gray-500")}>{STATUS_LABEL[p.status] ?? p.status}</span>
        </li>
      ))}
    </ul>
  );
}

function NodeRow({
  n,
  placed,
  partial = false,
  scope,
  placements,
  placementsLoading,
  admin,
  onRename,
  onLabels,
  onTraits,
  onCpuPlan,
  onIngress,
  onKubernetesStacks,
  onKubernetesHelm,
  onDrain,
  onRemove,
}: {
  n: AvenNode;
  placed?: number | undefined;
  /** Some environments could not be read, so the count is not a total. */
  partial?: boolean;
  /** "project": `placed` counts this project only; "all": every project the caller can open. */
  scope: "project" | "all";
  placements?: Placement[] | undefined;
  placementsLoading?: boolean;
  admin: boolean;
  onRename: () => void;
  onLabels: () => void;
  onTraits: () => void;
  onCpuPlan: () => void;
  onIngress: () => void;
  onKubernetesStacks: () => void;
  onKubernetesHelm: () => void;
  onDrain: () => void;
  onRemove: () => void;
}) {
  const qc = useQueryClient();
  const m = useNodeMetrics(n.id, "1h");
  const pts = m.data?.points ?? [];
  const usage = n.status === "offline" ? null : nodeUsage(pts, n.memory_bytes);
  const st = NODE_STATUS[n.status];
  const [busy, setBusy] = useState(false);
  const [vmBusy, setVmBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const [open, setOpen] = useState(false);
  const [pairHost, setPairHost] = useState(false);
  const [powerAction, setPowerAction] = useState<"start" | "stop" | null>(null);
  const [disconnectHost, setDisconnectHost] = useState(false);
  const labels = Object.entries(n.labels);
  const draining = n.status === "draining";
  const vmCommandPending = n.hyperv?.last_command?.status === "queued" || n.hyperv?.last_command?.status === "running";
  useEffect(() => {
    if (!vmCommandPending) return;
    const timer = setInterval(() => void qc.invalidateQueries({ queryKey: qk.nodes }), 2500);
    return () => clearInterval(timer);
  }, [qc, vmCommandPending]);
  const setSchedulable = async (v: boolean) => {
    setBusy(true);
    setError(null);
    try {
      await api.updateNode(n.id, { schedulable: v });
      await qc.invalidateQueries({ queryKey: qk.nodes });
    } catch (e) {
      setError(nodeError(e));
    } finally {
      setBusy(false);
    }
  };
  const requestVmPower = async () => {
    if (!powerAction || vmBusy) return;
    setVmBusy(true);
    setError(null);
    try {
      await api.requestHyperVNodePower(n.id, powerAction);
      setPowerAction(null);
      await qc.invalidateQueries({ queryKey: qk.nodes });
    } catch (e) {
      setError(nodeError(e));
    } finally {
      setVmBusy(false);
    }
  };
  const disconnectHyperV = async () => {
    if (vmBusy) return;
    setVmBusy(true);
    setError(null);
    try {
      await api.disconnectHyperVHost(n.id);
      setDisconnectHost(false);
      await qc.invalidateQueries({ queryKey: qk.nodes });
    } catch (e) {
      setError(nodeError(e));
    } finally {
      setVmBusy(false);
    }
  };
  const diskFree = usage?.diskFree ?? n.disk_free_bytes;
  const dl = diskLevel(diskFree);
  const count = placed;
  return (
    <li className="node-record py-5">
      <div className="flex items-center gap-3">
        <span className="relative flex size-9 shrink-0 items-center justify-center rounded-md bg-gray-100 text-gray-600">
          <Server className="size-4" />
          <span className={cx("absolute -bottom-0.5 -right-0.5 size-2.5 rounded-full border-2 border-secondaryBg", st.dot)} />
        </span>
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center gap-x-2.5 gap-y-1">
            <span className="truncate font-medium">{n.name}</span>
            {n.is_local && <span className="rounded-md bg-pink-100 px-1.5 py-0.5 text-xs font-medium text-pink-700">{t("이 서버")}</span>}
            <span className={cx("flex items-center gap-1.5 text-xs", st.text)}>
              <span aria-hidden className={cx("size-1.5 rounded-full", st.dot)} />
              {st.label}
            </span>
            {n.hyperv && <span className="rounded-md bg-gray-100 px-1.5 py-0.5 text-xs text-gray-600">Hyper-V · {!n.hyperv.host_online ? t("호스트 연결 끊김") : n.hyperv.power_state === "running" ? t("실행 중") : n.hyperv.power_state === "off" ? t("꺼짐") : n.hyperv.power_state === "paused" ? t("일시 중지") : t("상태 확인 중")}</span>}
            {n.runtime === "kubernetes" && !n.runtime_capabilities?.includes("aven.workloads") && (
              <span className="rounded-md bg-blue-50 px-1.5 py-0.5 text-xs text-blue-700" title={t("현재 이 노드는 Kubernetes 리소스 관리는 지원하지만 Aven 서비스 배포 기능은 지원하지 않습니다.")}>{t("Kubernetes 리소스 관리")}</span>
            )}
            {n.runtime === "kubernetes" && n.runtime_capabilities?.includes("aven.workloads") && (
              <span className="rounded-md bg-blue-50 px-1.5 py-0.5 text-xs text-blue-700" title={t("서비스를 이 클러스터에 배포할 수 있습니다. 다른 노드와 replica를 나누거나 사설 DNS로 연결할 수는 없습니다.")}>Kubernetes</span>
            )}
            {!n.schedulable && !draining && <span className="rounded-md bg-gray-100 px-1.5 py-0.5 text-xs text-gray-500">{t("새 배포 안 받음")}</span>}
            {n.ingress_mode === "cloudflare_tunnel" && <span className="rounded-md bg-gray-100 px-1.5 py-0.5 text-xs text-gray-500">{t("Cloudflare 터널")}</span>}
          </div>
          <div className="mt-0.5 truncate font-mono text-xs text-gray-500" title={[n.address.ipv6, n.address.ipv4, n.address.private].filter(Boolean).join(" · ")}>
            {addr(n)}
            {n.address.private && <span className="text-gray-500"> · {t("사설 {address}", { address: n.address.private })}</span>}
          </div>
          {n.runtime === "kubernetes" && (n.storage_classes?.length ?? 0) > 0 && (
            <ul className="mt-1 flex flex-wrap gap-x-3 gap-y-0.5 text-xs text-gray-500" aria-label="StorageClass">
              {n.storage_classes!.map((c) => (
                <li key={c.name} title={c.provisioner}>
                  <span className="font-mono">{c.name}</span>
                  {c.default && <span> ({t("기본")})</span>}
                  <span> · {c.allow_volume_expansion ? t("볼륨 확장 가능") : t("볼륨 확장 불가")}</span>
                  <span> · {c.snapshots ? t("스냅샷 지원") : t("스냅샷 없음")}</span>
                  {c.read_write_many === "supported" && <span> · {t("ReadWriteMany 가능")}</span>}
                  {c.read_write_many === "unsupported" && <span> · {t("ReadWriteMany 불가")}</span>}
                </li>
              ))}
            </ul>
          )}
        </div>
        <div className="flex shrink-0 items-center gap-1">
          <label className="flex items-center gap-2.5 pr-2 text-sm text-gray-600" title={!admin ? NO_PERM : draining ? t("켜면 비우기를 멈추고 다시 새 배포를 받습니다") : t("끄면 새 배포가 이 노드로 가지 않습니다")}>
            <span className="hidden sm:inline">{t("배포 받기")}</span>
            <Toggle label={t("{name} 새 배포 받기", { name: n.name })} checked={n.schedulable} disabled={busy || !admin} onChange={(v) => void setSchedulable(v)} />
          </label>
          <Menu
            label={t("{name} 작업", { name: n.name })}
            trigger={(p) => (
              <IconButton {...p} label={t("{name} 작업 더 보기", { name: n.name })}>
                <MoreVertical className="size-4" />
              </IconButton>
            )}
          >
            {(close) => (
              <>
                <MenuItem icon={<Pencil className="size-3.5" />} disabled={!admin} reason={NO_PERM} onSelect={() => (close(), onRename())}>
                  {t("이름 바꾸기")}
                </MenuItem>
                <MenuItem icon={<Tag className="size-3.5" />} disabled={!admin} reason={NO_PERM} onSelect={() => (close(), onLabels())}>
                  {t("라벨 편집")}
                </MenuItem>
                <MenuItem icon={<House className="size-3.5" />} disabled={!admin} reason={NO_PERM} onSelect={() => (close(), onTraits())}>
                  {t("기계 정보")}
                </MenuItem>
                {(n.cpu_sockets?.length ?? 0) > 0 && (
                  <MenuItem icon={<Cpu className="size-3.5" />} disabled={!admin} reason={NO_PERM} onSelect={() => (close(), onCpuPlan())}>
                    {t("CPU 나누기")}
                  </MenuItem>
                )}
                <MenuItem icon={<Globe className="size-3.5" />} disabled={!admin} reason={NO_PERM} onSelect={() => (close(), onIngress())}>
                  {t("공개 진입 설정")}
                </MenuItem>
                {n.runtime === "kubernetes" && (
                  <MenuItem icon={<Box className="size-3.5" />} disabled={!admin} reason={NO_PERM} onSelect={() => (close(), onKubernetesStacks())}>
                    {t("Kubernetes 리소스")}
                  </MenuItem>
                )}
                {n.runtime === "kubernetes" && (
                  <MenuItem icon={<Box className="size-3.5" />} disabled={!admin} reason={NO_PERM} onSelect={() => (close(), onKubernetesHelm())}>
                    {t("Kubernetes Helm 릴리스")}
                  </MenuItem>
                )}
                {!n.is_local && (
                  <>
                    <div className="my-2 h-px w-full bg-gray-100" />
                    <MenuItem icon={<Power className="size-3.5" />} disabled={!admin} reason={NO_PERM} onSelect={() => (close(), setPairHost(true))}>
                      {n.hyperv ? t("Hyper-V 호스트 다시 연결") : t("Hyper-V 호스트 연결")}
                    </MenuItem>
                    {n.hyperv && (
                      <>
                        <MenuItem icon={<Power className="size-3.5" />} disabled={!admin || vmBusy || vmCommandPending || !n.hyperv.host_online} reason={!admin ? NO_PERM : !n.hyperv.host_online ? t("Hyper-V 호스트가 연결되지 않았습니다") : vmCommandPending ? t("Hyper-V 명령 처리 중") : undefined} onSelect={() => (close(), setPowerAction("start"))}>
                          {t("VM 시작")}
                        </MenuItem>
                        <MenuItem danger icon={<Power className="size-3.5" />} disabled={!admin || vmBusy || vmCommandPending || !n.hyperv.host_online} reason={!admin ? NO_PERM : !n.hyperv.host_online ? t("Hyper-V 호스트가 연결되지 않았습니다") : vmCommandPending ? t("Hyper-V 명령 처리 중") : undefined} onSelect={() => (close(), setPowerAction("stop"))}>
                          {t("VM 종료")}
                        </MenuItem>
                        <MenuItem danger icon={<Unplug className="size-3.5" />} disabled={!admin || vmBusy} reason={!admin ? NO_PERM : undefined} onSelect={() => (close(), setDisconnectHost(true))}>
                          {t("Hyper-V 호스트 연결 끊기")}
                        </MenuItem>
                      </>
                    )}
                    {draining ? (
                      <MenuItem icon={<Undo2 className="size-3.5" />} disabled={!admin || busy} reason={NO_PERM} onSelect={() => (close(), void setSchedulable(true))}>
                        {t("비우기 취소")}
                      </MenuItem>
                    ) : (
                      <MenuItem
                        icon={<ArrowRightLeft className="size-3.5" />}
                        disabled={!admin || n.status === "offline"}
                        reason={!admin ? NO_PERM : t("오프라인 노드는 비울 수 없습니다. 강제 제거를 쓰세요.")}
                        onSelect={() => (close(), onDrain())}
                      >
                        {t("노드 비우기")}
                      </MenuItem>
                    )}
                    <MenuItem danger icon={<Trash2 className="size-3.5" />} disabled={!admin} reason={NO_PERM} onSelect={() => (close(), onRemove())}>
                      {t("노드 제거")}
                    </MenuItem>
                  </>
                )}
              </>
            )}
          </Menu>
        </div>
      </div>

      {draining && (
        <p className="mt-3 rounded-md bg-warn-surface px-3 py-2 text-xs text-warn sm:ml-12">
          {t("비우는 중입니다. 새 배포를 받지 않고, 배치된 서비스는 다른 노드로 옮겨집니다. 다 옮겨지면 노드를 제거할 수 있습니다.")}
        </p>
      )}

      <div className="node-metrics mt-4 grid grid-cols-2 gap-y-4 sm:ml-12 xl:grid-cols-4">
        <div className="min-w-0">
          <Gauge
            icon={<Cpu className="size-3.5" />}
            label="CPU"
            pct={usage?.cpu ?? null}
            value={usage?.cpu != null ? fmtPct(usage.cpu) : "—"}
            sub={(n.cpu_sockets?.length ?? 0) > 1 ? t("CPU {sockets}개 · {cores}코어", { sockets: n.cpu_sockets!.length, cores: n.cpu_cores }) : t("{cores}코어", { cores: n.cpu_cores })}
          />
          {usage && pts.length > 1 && <div className="mt-1"><Sparkline values={pts.map((p) => p.cpu_percent)} max={25} label={t("{name} CPU 1시간", { name: n.name })} /></div>}
        </div>
        <div className="min-w-0">
          <Gauge
            icon={<MemoryStick className="size-3.5" />}
            label={t("메모리")}
            pct={usage?.memoryPct ?? null}
            value={usage?.memoryPct != null ? fmtPct(usage.memoryPct) : "—"}
            sub={usage ? t("{used} / {total} 사용", { used: fmtBytes(usage.memory), total: fmtBytes(n.memory_bytes) }) : t("전체 {total}", { total: fmtBytes(n.memory_bytes) })}
          />
          {usage && pts.length > 1 && <div className="mt-1"><Sparkline values={pts.map((p) => p.memory_bytes)} max={n.memory_bytes} color="var(--blue-500)" label={t("{name} 메모리 1시간", { name: n.name })} /></div>}
        </div>
        <Gauge
          icon={<HardDrive className="size-3.5" />}
          label={t("디스크 여유")}
          pct={null}
          bar={false}
          level={dl}
          value={fmtBytes(diskFree)}
          sub={dl === "danger" ? t("디스크가 거의 찼습니다. 이미지와 볼륨을 정리하세요.") : dl === "warn" ? t("10 GB 미만 남았습니다") : t("데이터 디렉터리 기준")}
        />
        <div className="min-w-0">
          <div className="flex items-center gap-1.5 text-xs text-gray-500">
            <Box className="size-3.5" />
            {scope === "project" ? t("이 프로젝트의 서비스") : t("배치된 서비스")}
          </div>
          {scope === "all" && admin ? (
            <button
              type="button"
              onClick={() => setOpen((v) => !v)}
              aria-expanded={open}
              aria-label={count === undefined ? t("{name} 배치된 서비스", { name: n.name }) : t("{name} 배치된 서비스 {count}개", { name: n.name, count })}
              className="mt-1 inline-flex items-center gap-1 rounded text-sm tabular-nums text-foreground hover:underline focus-visible:outline-2 focus-visible:outline-pink-500"
            >
              {placementsLoading && count === undefined ? <Loader2 className="size-3.5 animate-spin" /> : count === undefined ? "—" : t("{count}개", { count })}
              <ChevronDown className={cx("size-3.5 text-gray-500 transition-transform motion-reduce:transition-none", open && "rotate-180")} aria-hidden />
            </button>
          ) : (
            <div className="mt-1 text-sm tabular-nums">{count === undefined ? "—" : partial ? t("확인된 서비스 {count}개", { count }) : t("{count}개", { count })}</div>
          )}
        </div>
      </div>

      {open && scope === "all" && (
        <div className="mt-3 sm:ml-12">
          {placements ? <PlacedList list={placements} /> : placementsLoading ? <Spinner /> : <p className="text-xs text-gray-500">{t("배치 정보를 불러오지 못했습니다.")}</p>}
        </div>
      )}

      <div className="mt-4 space-y-2 sm:ml-12">
        <NodeGpus n={n} />
        <NodeTraitsBadges n={n} />
        <NodeUsageLine n={n} />
        <div className="flex flex-wrap items-center gap-1.5 text-xs text-gray-500">
          {labels.map(([k, v]) => (
            <span key={k} className="rounded-md bg-gray-100 px-1.5 py-0.5 font-mono text-gray-600">
              {k}={v}
            </span>
          ))}
          <span className={cx(labels.length > 0 && "ml-1")}>
            aven <span className="font-mono">{n.version || "?"}</span> · {runtimeLabel(n)} <span className="font-mono">{n.runtime_version || n.docker_version || "?"}</span>
            {n.status !== "online" && ` · ${t("마지막 응답 {time}", { time: fmtRelative(n.last_seen_at) })}`}
            {usage && n.status === "online" && ` · ${t("지표 {time}", { time: fmtRelative(usage.at) })}`}
          </span>
        </div>
        <MeshLine n={n} />
        {n.hyperv?.last_command?.status === "failed" && n.hyperv.last_command.error ? <p className="text-xs text-danger">{t("Hyper-V 명령 실패: {error}", { error: n.hyperv.last_command.error })}</p> : null}
        {error ? <ErrorBox error={error} /> : null}
        {m.error ? <p className="text-xs text-warn">{t("노드 지표를 가져오지 못했습니다: {error}", { error: errorMessage(m.error) })}</p> : null}
      </div>
      <PairHyperVHostDialog node={pairHost ? n : null} onClose={() => setPairHost(false)} />
      <Dialog
        open={powerAction !== null}
        onClose={() => !vmBusy && setPowerAction(null)}
        title={powerAction === "start" ? t("Hyper-V VM 시작") : t("Hyper-V VM 종료")}
        footer={
          <>
            <Button variant="ghost" onClick={() => setPowerAction(null)} disabled={vmBusy}>{t("취소")}</Button>
            <Button variant={powerAction === "stop" ? "danger" : "primary"} loading={vmBusy} onClick={() => void requestVmPower()}>{powerAction === "start" ? t("VM 시작") : t("VM 종료")}</Button>
          </>
        }
      >
        <p>{powerAction === "start" ? t("Windows Server의 Hyper-V 호스트에 VM 시작 명령을 보냅니다.") : t("VM을 종료하면 이 리전에 배포된 앱이 중단됩니다. Ubuntu에 정상 종료를 요청하며 강제 전원 차단은 하지 않습니다.")}</p>
        {n.hyperv?.last_command?.status === "failed" && n.hyperv.last_command.error ? <p className="mt-3 text-sm text-danger">{n.hyperv.last_command.error}</p> : null}
      </Dialog>
      <Dialog
        open={disconnectHost}
        onClose={() => !vmBusy && setDisconnectHost(false)}
        title={t("Hyper-V 호스트 연결 끊기")}
        footer={
          <>
            <Button variant="ghost" onClick={() => setDisconnectHost(false)} disabled={vmBusy}>{t("취소")}</Button>
            <Button variant="danger" loading={vmBusy} onClick={() => void disconnectHyperV()}>{t("연결 끊기")}</Button>
          </>
        }
      >
        <p>{t("대시보드에서 이 VM의 전원을 더 이상 제어하지 않습니다. Ubuntu VM은 지워지지 않습니다. Windows에서는 관리자 PowerShell로 aven-hyperv-host.ps1 -Uninstall -NodeId 를 실행해 예약 작업과 자격 증명을 지우세요.")}</p>
      </Dialog>
    </li>
  );
}

/**
 * Node list with add/rename/labels/drain/remove. `placedCount` maps node id → instances placed there in the
 * current project (partial when some environments could not be read); without it (어드민 › 서버 노드) the view counts services across every project the caller can open.
 */
export function NodesView({ placedCount, partial = false, titled = true }: { placedCount?: Record<string, number> | null; partial?: boolean; titled?: boolean }) {
  const nodes = useNodes();
  const admin = useMe().data?.instance_admin === true;
  const [adding, setAdding] = useState(false);
  const [renaming, setRenaming] = useState<AvenNode | null>(null);
  const [labeling, setLabeling] = useState<AvenNode | null>(null);
  const [traiting, setTraiting] = useState<AvenNode | null>(null);
  const [cpuPlanning, setCpuPlanning] = useState<AvenNode | null>(null);
  const [ingressing, setIngressing] = useState<AvenNode | null>(null);
  const [kubernetesNode, setKubernetesNode] = useState<AvenNode | null>(null);
  const [helmNode, setHelmNode] = useState<AvenNode | null>(null);
  const [draining, setDraining] = useState<AvenNode | null>(null);
  const [removing, setRemoving] = useState<AvenNode | null>(null);
  const scope = placedCount !== undefined ? "project" : "all";
  const placements = useNodePlacements(scope === "all" && admin && !!nodes.data);
  const list = [...(nodes.data ?? [])].sort((a, b) => Number(b.is_local) - Number(a.is_local) || a.name.localeCompare(b.name));
  const byNode = placements.data?.byNode;
  const placedOf = (id: string) => {
    if (scope === "project") return placedCount ? placedCount[id] ?? 0 : undefined;
    return byNode && !placements.data?.incomplete ? byNode[id]?.length ?? 0 : undefined;
  };
  const offline = list.filter((n) => n.status === "offline").length;
  return (
    <section className="min-w-0">
      <div className="mb-4 flex flex-wrap items-start gap-x-6 gap-y-3">
        <div className="min-w-0 flex-1">
          <h2 className="text-[17px] font-semibold leading-6">
            {titled ? t("노드") : nodes.data ? t("노드 {count}개", { count: list.length }) : t("노드")}
            {titled && nodes.data ? <span className="ml-2 font-normal tabular-nums text-gray-500">{list.length}</span> : null}
            {offline > 0 && <span className="ml-2 text-sm font-normal text-danger">{t("연결 끊김 {count}개", { count: offline })}</span>}
          </h2>
          <p className="mt-1 text-sm text-gray-600">
            {t("서비스를 배포할 수 있는 서버입니다.")}
          </p>
        </div>
        <Button variant="primary" size="sm" onClick={() => setAdding(true)} {...lock(admin)}>
          <Plus className="size-3.5" /> {t("노드 추가")}
        </Button>
      </div>
      {scope === "all" && (placements.isError || placements.data?.incomplete) && (
        <div role="alert" className="mb-4 flex flex-wrap items-center justify-between gap-2 text-sm">
          {t("배치 정보를 불러오지 못했습니다.")}
          <Button loading={placements.isFetching} onClick={() => void placements.refetch()}>{t("다시 시도")}</Button>
        </div>
      )}
      {nodes.error ? (
        <div className="space-y-3">
          <ErrorBox error={nodeError(nodes.error)} />
          <Button loading={nodes.isFetching} onClick={() => void nodes.refetch()}>{t("다시 시도")}</Button>
        </div>
      ) : nodes.isPending ? (
        <Spinner />
      ) : list.length === 0 ? (
        <EmptyState icon={<Server className="size-6" />} title={t("노드가 없습니다")} />
      ) : (
        <RowList>
          {list.map((n) => (
            <NodeRow
              key={n.id}
              n={n}
              scope={scope}
              placed={placedOf(n.id)}
              partial={partial}
              placements={scope === "all" && byNode && !placements.data?.incomplete ? byNode[n.id] ?? [] : undefined}
              placementsLoading={placements.isFetching}
              admin={admin}
              onRename={() => setRenaming(n)}
              onLabels={() => setLabeling(n)}
              onTraits={() => setTraiting(n)}
              onCpuPlan={() => setCpuPlanning(n)}
              onIngress={() => setIngressing(n)}
              onKubernetesStacks={() => setKubernetesNode(n)}
              onKubernetesHelm={() => setHelmNode(n)}
              onDrain={() => setDraining(n)}
              onRemove={() => setRemoving(n)}
            />
          ))}
        </RowList>
      )}
      {scope === "all" && admin && placements.data && (
        <p className="mt-2 text-xs text-gray-500">{t("배치된 서비스는 내가 열 수 있는 프로젝트를 기준으로 셉니다.")}</p>
      )}
      <AddNodeDialog open={adding} onClose={() => setAdding(false)} />
      <RenameNode node={renaming} onClose={() => setRenaming(null)} />
      <LabelsNode node={labeling} onClose={() => setLabeling(null)} />
      <NodeTraitsDialog node={traiting} onClose={() => setTraiting(null)} />
      <NodeCpuPlanDialog node={cpuPlanning} onClose={() => setCpuPlanning(null)} />
      <IngressNode node={ingressing} onClose={() => setIngressing(null)} />
      <KubernetesStacksDialog node={kubernetesNode} onClose={() => setKubernetesNode(null)} />
      <KubernetesHelmDialog node={helmNode} onClose={() => setHelmNode(null)} />
      <DrainNodeDialog node={draining} placements={draining && !placements.data?.incomplete ? byNode?.[draining.id] : undefined} onClose={() => setDraining(null)} />
      <RemoveNode node={removing} placed={removing && !partial ? placedOf(removing.id) : undefined} onClose={() => setRemoving(null)} onDrain={(n) => setDraining(n)} />
    </section>
  );
}
