import { agentApi, createRunId, type AgentContext, type AgentMessage, type AgentRun, type AgentRunEvent } from "@/lib/agentApi";
import { ApiError } from "@/lib/api";
import { t } from "@/lib/i18n";

export type WorkspaceItem =
  | { kind: "user" | "assistant"; text: string }
  | { kind: "tool"; name: string; args?: Record<string, unknown>; result?: unknown; isError: boolean; declined: boolean };
type Phase = "ready" | "loading" | "starting" | "watching" | "syncing" | "deciding" | "cancelling" | "disconnected";
export type AgentView = {
  threadId: string | null;
  items: WorkspaceItem[];
  run: AgentRun | null;
  requestedRunId: string | null;
  phase: Phase;
  issue: string | null;
};
const empty: AgentView = { threadId: null, items: [], run: null, requestedRunId: null, phase: "ready", issue: null };
const errorText = (reason: unknown) => reason instanceof Error ? reason.message : String(reason);
export const isActive = (run: AgentRun | null) => run?.status === "running" || run?.status === "requires_action";
export const canStart = (view: AgentView) => view.phase === "ready" && !isActive(view.run);
const writing = (phase: Phase) => phase === "starting" || phase === "deciding" || phase === "cancelling";

function fromMessage(message: AgentMessage): WorkspaceItem {
  if (message.role === "tool") return { kind: "tool", name: message.tool ?? "", isError: message.is_error ?? false, declined: message.declined ?? false };
  return { kind: message.role, text: message.content ?? "" };
}

/** A done-only reply belongs after the last tool, even when the model wrote a preamble. */
export function visibleItems(view: AgentView): WorkspaceItem[] {
  if (view.phase === "watching" || view.phase === "syncing") return view.items;
  const response = view.run?.status === "completed" && view.run.response;
  const last = view.items.at(-1);
  if (!response || (last?.kind === "assistant" && last.text === response)) return view.items;
  return [...view.items, { kind: "assistant", text: response }];
}

/** One selected thread and one journal cursor. Replacing the selection retires all of its callbacks. */
export class AgentWorkspace {
  private view = empty;
  private listeners = new Set<() => void>();
  private operation = new AbortController();
  private attached = false;
  private cursor = 0;
  private checkpoint: AgentRunEvent | null = null;
  private historyChanged: () => void;
  private toolCompleted: (name: string) => void;

  constructor(historyChanged: () => void, toolCompleted: (name: string) => void) {
    this.historyChanged = historyChanged;
    this.toolCompleted = toolCompleted;
  }
  snapshot = () => this.view;
  subscribe = (listener: () => void) => {
    this.listeners.add(listener);
    return () => { this.listeners.delete(listener); };
  };
  private update(patch: Partial<AgentView>) {
    this.view = { ...this.view, ...patch };
    this.listeners.forEach((listener) => listener());
  }
  private begin() {
    this.operation.abort();
    this.operation = new AbortController();
    return this.operation.signal;
  }
  newThread() {
    this.begin();
    this.cursor = 0;
    this.checkpoint = null;
    this.update(empty);
  }
  attach() {
    if (this.attached) return;
    this.attached = true;
    return (this.view.threadId || this.view.requestedRunId) && !writing(this.view.phase) ? this.reconnect() : undefined;
  }
  detach() {
    this.attached = false;
    // An issued command can finish while the panel is closed.
    if (!writing(this.view.phase)) this.operation.abort();
  }
  dispose() {
    this.attached = false;
    this.operation.abort();
  }

  openThread(id: string, issue: string | null = null) {
    const signal = this.begin();
    this.cursor = 0;
    this.checkpoint = null;
    this.update({ ...empty, threadId: id, phase: "loading", issue });
    return this.loadThread(id, signal);
  }
  private async loadThread(id: string, signal: AbortSignal, settled?: AgentRun) {
    try {
      const thread = await agentApi.thread(id, signal);
      if (signal.aborted) return;
      const items = thread.messages.map(fromMessage);
      if (!thread.active_run_id) {
        this.update({ items, run: thread.latest_run ?? settled ?? null, phase: "ready" });
        return;
      }
      const cursor = thread.active_run_cursor;
      if (cursor === undefined || !Number.isSafeInteger(cursor) || cursor < 0) throw new Error(t("실행 기록의 이벤트 번호가 올바르지 않습니다."));
      this.cursor = cursor;
      const latest = thread.latest_run?.id === thread.active_run_id ? thread.latest_run : undefined;
      const pending = thread.pending_action ?? latest?.pending_action;
      this.checkpoint = pending ? { id: this.cursor, event: "confirmation_required", data: pending } : null;
      const run: AgentRun = {
        ...latest,
        id: thread.active_run_id,
        thread_id: id,
        status: latest?.status ?? (pending ? "requires_action" : "running"),
        ...(pending !== undefined && { pending_action: pending }),
      };
      this.update({ items, run });
      if (run.status === "requires_action" && !pending) this.update({ phase: "disconnected", issue: t("승인할 작업을 불러오지 못했습니다.") });
      else if (latest) await this.watch(run, signal);
      else await this.sync(run.id, signal);
    } catch (err) {
      if (!signal.aborted) this.update({ phase: settled ? "ready" : "disconnected", issue: errorText(err) });
    }
  }
  async removeThread(id: string) {
    const signal = this.operation.signal;
    try {
      await agentApi.deleteThread(id);
      if (this.view.threadId === id) this.newThread();
      this.historyChanged();
    } catch (err) {
      if (!signal.aborted) this.update({ issue: errorText(err) });
    }
  }
  async start(prompt: string, context: AgentContext) {
    const text = prompt.trim();
    if (!text || !canStart(this.view)) return;
    const signal = this.begin();
    const previous = this.view;
    const threadId = previous.threadId;
    const runId = createRunId();
    this.cursor = 0;
    this.checkpoint = null;
    const history = threadId ? visibleItems(this.view) : [];
    this.update({ items: [...history, { kind: "user", text }], run: null, requestedRunId: runId, phase: "starting", issue: null });
    let run: AgentRun;
    try {
      run = await agentApi.start({ ...context, run_id: runId, ...(threadId != null && { thread_id: threadId }), prompt: text });
    } catch (err) {
      if (signal.aborted) return;
      if (err instanceof ApiError && err.status >= 400 && err.status < 500) {
        if (threadId && err.status === 409) return this.openThread(threadId, err.message);
        this.update({ ...previous, issue: err.message });
        return;
      }
      return this.sync(runId, signal);
    } finally {
      this.historyChanged();
    }
    if (!signal.aborted) await this.watch(run, signal);
  }
  decide(runId: string, callId: string, approve: boolean) {
    const { run, phase } = this.view;
    if (phase !== "ready" || run?.id !== runId || run.status !== "requires_action" || run.pending_action?.call_id !== callId) return;
    return this.command(runId, "deciding", () => agentApi.decide(runId, callId, approve));
  }
  cancel(runId: string) {
    const { run, phase } = this.view;
    if (run?.id !== runId || !isActive(run) || writing(phase)) return;
    return this.command(runId, "cancelling", () => agentApi.cancel(runId));
  }
  private async command(id: string, phase: "deciding" | "cancelling", send: () => Promise<AgentRun>) {
    const signal = this.begin();
    this.update({ phase, issue: null });
    try {
      const run = await send();
      this.historyChanged();
      if (!signal.aborted) await this.watch(run, signal);
    } catch (err) {
      if (signal.aborted) return;
      this.update({ issue: errorText(err) });
      await this.sync(id, signal);
    }
  }
  reconnect() {
    const { run, threadId, requestedRunId, phase } = this.view;
    if (writing(phase)) return;
    const id = requestedRunId ?? run?.id;
    if (!id || (run && !isActive(run) && phase === "ready")) return threadId ? this.openThread(threadId) : undefined;
    this.update({ issue: null });
    return this.sync(id, this.begin());
  }
  private async readRun(id: string, signal: AbortSignal) {
    this.update({ phase: "syncing" });
    try {
      const run = await agentApi.run(id, signal);
      return signal.aborted ? null : run;
    } catch (err) {
      if (!signal.aborted) this.update({ phase: "disconnected", issue: errorText(err) });
      return null;
    }
  }
  private async sync(id: string, signal: AbortSignal) {
    const run = await this.readRun(id, signal);
    if (run && !signal.aborted) await this.watch(run, signal);
  }
  private caughtUp(run: AgentRun) {
    switch (this.checkpoint?.event) {
      case "confirmation_required": return run.status === "requires_action" && run.pending_action?.call_id === this.checkpoint.data.call_id;
      case "done": return run.status === "completed";
      case "error": return run.status === "failed";
      case "cancelled": return run.status === "cancelled";
      default: return false;
    }
  }
  private apply(event: AgentRunEvent) {
    this.cursor = event.id;
    this.checkpoint = event;
    if (event.event === "message") {
      this.update({ items: [...this.view.items, { kind: "assistant", text: event.data.text }] });
    } else if (event.event === "tool") {
      const tool = event.data;
      this.update({ items: [...this.view.items, { kind: "tool", name: tool.name, ...(tool.arguments && { args: tool.arguments }), result: tool.result, isError: tool.is_error, declined: tool.declined ?? false }] });
      if (!tool.is_error && !tool.declined) this.toolCompleted(tool.name);
    }
  }
  private async watch(initial: AgentRun, signal: AbortSignal) {
    let run = initial;
    let retried = false;
    while (!signal.aborted) {
      const ready = !this.attached || this.caughtUp(run);
      this.update({ threadId: run.thread_id, run, requestedRunId: null, phase: ready ? "ready" : "watching" });
      if (ready) return;

      const after = this.cursor;
      let end: Awaited<ReturnType<typeof agentApi.events>> = null;
      let failure: string | null = null;
      try {
        end = await agentApi.events(run.id, after, (event) => {
          if (!signal.aborted) this.apply(event);
        }, signal);
      } catch (err) {
        failure = errorText(err);
      }
      if (signal.aborted) return;
      if (!end) {
        const emptyEOF = failure === null && this.cursor === after;
        const issue = failure ?? t("실행 상태를 받기 전에 연결이 끊겼습니다.");
        if (!emptyEOF) this.update({ issue });
        const current = await this.readRun(run.id, signal);
        if (!current || signal.aborted) return;
        if (current.status !== "running" && (emptyEOF || retried)) {
          // A subscription at the final cursor can close without a frame. The thread snapshot also
          // fills in any tool or message a broken transport might have dropped before closing.
          this.update({ run: current });
          await this.loadThread(current.thread_id, signal, current);
          return;
        }
        this.update({ run: current, issue });
        if (retried) {
          this.update({ phase: "disconnected" });
          return;
        }
        retried = true;
        run = current;
        continue;
      }

      switch (end.event) {
        case "confirmation_required": {
          // Historical approvals also end a segment. Only the current pending call is actionable.
          const current = await this.readRun(run.id, signal);
          if (!current || signal.aborted) return;
          run = current;
          break;
        }
        case "done":
          run = { id: run.id, thread_id: run.thread_id, status: "completed", response: end.data.response };
          break;
        case "error":
          run = { id: run.id, thread_id: run.thread_id, status: "failed", error: end.data.message };
          break;
        case "cancelled":
          run = { id: run.id, thread_id: run.thread_id, status: "cancelled" };
          break;
      }
      this.historyChanged();
    }
  }
}
