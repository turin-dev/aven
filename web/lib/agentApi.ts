import { ApiError, request, type ID } from "./api";
import { t } from "@/lib/i18n";
import { createSSEParser } from "./sseParse";

export type AgentSettings = { endpoint: string; model: string; key_set: boolean; key_hint?: string; configured: boolean };
export type AgentContext = { project_id?: ID; environment_id?: ID; service_id?: ID };
export type AgentPendingAction = { call_id: string; name: string; arguments: Record<string, unknown>; summary: string };
export type AgentRun = {
  id: ID;
  thread_id: ID;
  status: "running" | "requires_action" | "completed" | "failed" | "cancelled";
  pending_action?: AgentPendingAction;
  response?: string;
  error?: string;
};
export type AgentMessage =
  | { role: "user" | "assistant"; content?: string }
  | { role: "tool"; tool?: string; is_error?: boolean; declined?: boolean };
export type AgentThreadItem = { id: ID; project_id?: ID; title: string; created_at: string; updated_at: string };
export type AgentThread = AgentThreadItem & {
  messages: AgentMessage[];
  active_run_id?: ID;
  active_run_cursor?: number;
  pending_action?: AgentPendingAction;
  latest_run?: AgentRun;
};

type ToolResult = { call_id: string; name: string; arguments?: Record<string, unknown>; result?: unknown; is_error: boolean; declined?: boolean };
export type AgentRunEvent = { id: number } & (
  | { event: "message"; data: { text: string } }
  | { event: "tool"; data: ToolResult }
  | { event: "confirmation_required"; data: AgentPendingAction }
  | { event: "done"; data: { response: string } }
  | { event: "error"; data: { message: string } }
  | { event: "cancelled"; data: Record<string, never> }
);
type Checkpoint = Exclude<AgentRunEvent, { event: "message" | "tool" }>;

export function createRunId(): ID {
  const bytes = crypto.getRandomValues(new Uint8Array(16));
  return "run_" + Array.from(bytes, (byte) => byte.toString(16).padStart(2, "0")).join("");
}

async function identifiedRun(id: ID, response: Promise<AgentRun>) {
  const run = await response;
  if (run?.id !== id || !run.thread_id) throw new Error(t("요청한 실행을 확인하지 못했습니다."));
  return run;
}

const runPath = (id: ID) => `/ai/runs/${encodeURIComponent(id)}`;
const threadPath = (id: ID) => `/ai/threads/${encodeURIComponent(id)}`;

async function read(path: string, signal: AbortSignal, accept: string) {
  const res = await fetch(`/api${path}`, { credentials: "include", cache: "no-store", headers: { Accept: accept }, signal });
  signal.throwIfAborted();
  if (res.ok) return res;
  if (res.status === 401 && typeof window !== "undefined" && !window.location.pathname.startsWith("/login")) {
    const next = window.location.pathname + window.location.search;
    window.location.href = `/login/?next=${encodeURIComponent(next)}`;
  }
  const body = await res.json().catch(() => null);
  throw new ApiError(res.status, body?.error || `${res.status} ${res.statusText}`);
}

async function get<T>(path: string, signal: AbortSignal): Promise<T> {
  const res = await read(path, signal, "application/json");
  return res.json();
}

function isObject(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function decodeEvent(id: number, event: string, raw: string): AgentRunEvent {
  const invalid = () => new Error(t("실행 이벤트의 데이터가 올바르지 않습니다."));
  let data: unknown;
  try {
    data = JSON.parse(raw);
  } catch {
    throw invalid();
  }
  if (!isObject(data)) throw invalid();
  const { call_id, name } = data;
  switch (event) {
    case "message":
      if (typeof data["text"] !== "string") throw invalid();
      return { id, event, data: { text: data["text"] } };
    case "tool": {
      if (typeof call_id !== "string" || !call_id || typeof name !== "string" || !name || typeof data["is_error"] !== "boolean") throw invalid();
      if (data["arguments"] !== undefined && !isObject(data["arguments"])) throw invalid();
      if (data["declined"] !== undefined && typeof data["declined"] !== "boolean") throw invalid();
      return {
        id, event, data: {
          call_id, name, result: data["result"], is_error: data["is_error"],
          ...(data["arguments"] !== undefined && { arguments: data["arguments"] }),
          ...(data["declined"] !== undefined && { declined: data["declined"] }),
        },
      };
    }
    case "confirmation_required":
      if (typeof call_id !== "string" || !call_id || typeof name !== "string" || !name || !isObject(data["arguments"]) || typeof data["summary"] !== "string") throw invalid();
      return { id, event, data: { call_id, name, arguments: data["arguments"], summary: data["summary"] } };
    case "done":
      if (typeof data["response"] !== "string") throw invalid();
      return { id, event, data: { response: data["response"] } };
    case "error":
      if (typeof data["message"] !== "string") throw invalid();
      return { id, event, data: { message: data["message"] } };
    case "cancelled":
      return { id, event, data: {} };
    default:
      throw new Error(t("알 수 없는 실행 이벤트입니다."));
  }
}

/** Read one journal segment. An empty EOF is meaningful only with a settled run snapshot. */
async function events(id: ID, after: number, onEvent: (event: AgentRunEvent) => void, signal: AbortSignal): Promise<Checkpoint | null> {
  const res = await read(`${runPath(id)}/events?after=${after}`, signal, "text/event-stream");
  if (!res.body) throw new Error(t("스트림 응답을 읽을 수 없습니다."));
  const reader = res.body.getReader();
  const decoder = new TextDecoder();
  let cursor = after;
  let checkpoint: Checkpoint | null = null;
  const parser = createSSEParser((frame) => {
    if (signal.aborted || checkpoint) return;
    const id = Number(frame.id);
    if (!/^[0-9]+$/.test(frame.id ?? "") || !Number.isSafeInteger(id) || id < 1) throw new Error(t("실행 기록의 이벤트 번호가 올바르지 않습니다."));
    if (id <= cursor) return;
    if (id !== cursor + 1) {
      throw new Error(t("실행 기록이 이어지지 않습니다 (예상 {expected}, 수신 {received}).", { expected: cursor + 1, received: id }));
    }
    const event = decodeEvent(id, frame.event, frame.data);
    onEvent(event);
    cursor = id;
    if (event.event !== "message" && event.event !== "tool") checkpoint = event;
  });
  const cancel = () => { void reader.cancel().catch(() => undefined); };
  signal.addEventListener("abort", cancel, { once: true });
  try {
    signal.throwIfAborted();
    while (!checkpoint) {
      const { value, done } = await reader.read();
      signal.throwIfAborted();
      if (done) {
        parser.push(decoder.decode());
        parser.end();
        break;
      }
      parser.push(decoder.decode(value, { stream: true }));
    }
    return checkpoint;
  } finally {
    signal.removeEventListener("abort", cancel);
    cancel();
    reader.releaseLock();
  }
}

export const agentApi = {
  settings: () => request<AgentSettings>("GET", "/ai/settings"),
  updateSettings: (input: { endpoint: string; model: string; api_key?: string; clear_api_key?: boolean }) =>
    request<AgentSettings>("PUT", "/ai/settings", input),
  testSettings: () => request<{ ok: boolean; reply?: string; error?: string }>("POST", "/ai/settings/test"),
  threads: (projectId: ID | null | undefined, signal: AbortSignal) =>
    get<AgentThreadItem[]>(projectId ? `/ai/threads?project_id=${encodeURIComponent(projectId)}` : "/ai/threads", signal),
  thread: (id: ID, signal: AbortSignal) => get<AgentThread>(threadPath(id), signal),
  deleteThread: (id: ID) => request<void>("DELETE", threadPath(id)),
  start: (input: AgentContext & { run_id: ID; prompt: string; thread_id?: ID }) =>
    identifiedRun(input.run_id, request<AgentRun>("POST", "/ai/runs", input)),
  run: (id: ID, signal: AbortSignal) => identifiedRun(id, get<AgentRun>(runPath(id), signal)),
  events,
  decide: (id: ID, call_id: string, approve: boolean) => request<AgentRun>("POST", `${runPath(id)}/decision`, { call_id, approve }),
  cancel: (id: ID) => request<AgentRun>("POST", `${runPath(id)}/cancel`, {}),
};
