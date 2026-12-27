import type { CanvasData, CanvasService, Project } from "./api";

// Scheduled jobs and sleeping services are healthy, but neither is currently online.
export const HEALTHY = new Set(["online", "sleeping", "scheduled"]);
export const isBucket = (s: CanvasService) => s.database_kind === "bucket";
export const isFailed = (s: CanvasService) => s.instance.status === "crashed" || s.instance.status === "failed";

export type CanvasResult = {
  isError: boolean;
  data: Pick<CanvasData, "services" | "environment"> | undefined;
};

export function projectOverview(projects: Project[], canvases: CanvasResult[]) {
  let pending = false;
  let error = false;
  let buckets = 0;
  const services = projects.flatMap((project, index) => {
    const canvas = canvases[index];
    // A partial workspace must never report a reassuring zero failures.
    if (!project.default_environment_id || canvas?.isError) {
      error = true;
      return [];
    }
    if (!canvas?.data) {
      pending = true;
      return [];
    }
    return canvas.data.services.flatMap((service) => {
      if (isBucket(service)) {
        buckets++;
        return [];
      }
      return [{ project, service }];
    });
  });
  const recent = services
    .filter(({ service }) => service.latest_deployment)
    .sort((a, b) => (b.service.latest_deployment?.created_at ?? "").localeCompare(a.service.latest_deployment?.created_at ?? ""))
    .slice(0, 6);
  return {
    pending, error, buckets, recent,
    total: services.length,
    online: services.filter(({ service }) => service.instance.status === "online").length,
    healthy: services.filter(({ service }) => HEALTHY.has(service.instance.status)).length,
    failed: services.filter(({ service }) => isFailed(service)).length,
  };
}

export type ServiceTarget = { project: Project; service: CanvasService; environment: string };

/** Only index services already visible to this workspace. Never index variables,
 * deployment messages or cached data from a failed canvas refresh. */
export function serviceTargets(projects: Project[], canvases: CanvasResult[]): ServiceTarget[] {
  return projects.flatMap((project, i) => {
    const row = canvases[i];
    if (!row?.data || row.isError || !project.default_environment_id) return [];
    const { environment, services } = row.data;
    return services.map(service => ({ project, service, environment: environment.name }));
  });
}

export function matchesService(target: ServiceTarget, search: string) {
  const term = search.toLowerCase().trim();
  const { service } = target;
  return !!term && (service.name.toLowerCase().includes(term) ||
    service.instance.domains.some(d => d.host.toLowerCase().includes(term)));
}

/** Services per node in the environments that could be read. Null until every
 * request settles, or when none succeeded. */
export function placementCounts(canvases: (CanvasResult & { isPending: boolean })[]) {
  const loaded = canvases.filter(c => !c.isError);
  if (canvases.some(c => c.isPending) || (canvases.length > 0 && loaded.length === 0)) return null;
  const counts: Record<string, number> = {};
  for (const canvas of loaded) {
    for (const service of canvas.data?.services ?? []) {
      const id = service.instance.node_id;
      if (id) counts[id] = (counts[id] ?? 0) + 1;
    }
  }
  return { counts, partial: loaded.length < canvases.length };
}
