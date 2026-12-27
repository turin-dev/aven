"use client";

import { useMemo } from "react";
import { useQueries, type QueryObserverResult } from "@tanstack/react-query";
import { api, ApiError, type CanvasData, type ProjectDetail } from "./api";
import { canvasInterval, qk } from "./queries";
import { listRequest } from "./listRequests";

// useQueries returns a new array on every render. Selecting only displayed
// fields keeps the combined rows stable across keystrokes and background polls.
function listRows<T>(results: QueryObserverResult<T>[]) {
  return results.map(({ data, isPending, isError, error, refetch }) => ({
    data, isPending, isError, error, refetch,
    restricted: error instanceof ApiError && error.status === 403,
  }));
}

export function projectListQuery(id: string) {
  return {
    queryKey: qk.project(id),
    queryFn: ({ signal }: { signal: AbortSignal }) => listRequest(signal, () => api.getProject(id, signal)),
    staleTime: 10_000,
  };
}

export function canvasListQuery(id: string) {
  return {
    queryKey: qk.canvas(id),
    queryFn: ({ signal }: { signal: AbortSignal }) => listRequest(signal, () => api.canvas(id, signal)),
    staleTime: 10_000,
  };
}

export function useProjectDetails(ids: string[]) {
  const queries = useMemo(() => ids.map(projectListQuery), [ids]);
  return useQueries({ queries, combine: listRows<ProjectDetail> });
}

export function useCanvasList(ids: string[], poll = true) {
  const queries = useMemo(() => ids.map(id => ({
    ...canvasListQuery(id),
    enabled: !!id,
    retry: false,
    refetchInterval: poll ? canvasInterval : false as const,
  })), [ids, poll]);
  return useQueries({ queries, combine: listRows<CanvasData> });
}
