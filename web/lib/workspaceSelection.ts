import type { Project, Workspace } from "./api";
import { readStorage, removeStorage, writeStorage } from "./storage";

/** Resolve explicit links before remembered choices. Invalid explicit IDs never
 * silently open a different workspace or project. Shared by navigation and RBAC. */
export function selectWorkspaceID(
  workspaces: Workspace[], projects: Pick<Project, "id" | "workspace_id">[],
  projectID: string | null, workspaceID: string | null,
  rememberedWorkspace: string | null, rememberedProject: string | null,
): string | null {
  const known = (id: string | null | undefined) => id && workspaces.some((w) => w.id === id) ? id : null;
  if (projectID) return known(projects.find((p) => p.id === projectID)?.workspace_id);
  if (workspaceID) return known(workspaceID);
  const remembered = known(rememberedWorkspace) ?? known(projects.find((p) => p.id === rememberedProject)?.workspace_id);
  if (remembered) return remembered;
  const ordered = [...workspaces.filter((w) => w.personal), ...workspaces.filter((w) => w.default), ...workspaces.filter((w) => !w.personal && !w.default)];
  return ordered.find((w) => projects.some((p) => p.workspace_id === w.id))?.id ?? ordered[0]?.id ?? null;
}

export function rememberedSelection(key: "workspace" | "project"): string | null {
  return readStorage(`aven.${key}.v1`);
}

/** Persist the last explicit choice so a reload without `?ws=`/`?project=` reopens it. */
export function rememberSelection(key: "workspace" | "project", id: string | null) {
  const storageKey = `aven.${key}.v1`;
  if (id) writeStorage(storageKey, id);
  else removeStorage(storageKey);
}

/** An explicit environment can be a name or a notification's ID. Only an omitted
 * environment may fall back to the default, especially on mutation screens. */
export function selectEnvironment<T extends { id: string; name: string }>(
  environments: readonly T[], requested: string | null, defaultID: string | undefined,
): T | undefined {
  if (requested) return environments.find(e => e.name === requested) ?? environments.find(e => e.id === requested);
  return environments.find(e => e.id === defaultID) ?? environments[0];
}
