"use client";

import { Check } from "lucide-react";
import { useRegistries } from "@/lib/queries";
import { tr } from "@/lib/i18n";
import { imageHost } from "../nodes/RegistriesView";

export function RegistryHint({ pid, image }: { pid: string; image: string }) {
  const regs = useRegistries(pid);
  const host = imageHost(image);
  if (!host) return null;
  if (regs.isPending || regs.error) return null;
  const hit = regs.data?.find((r) => r.host === host || (host === "docker.io" && ["index.docker.io", "registry-1.docker.io"].includes(r.host)));
  return hit ? (
    <p className="mt-2 flex items-center gap-1.5 text-xs text-success">
      <Check className="size-3.5" />{" "}
      {tr("{host} 레지스트리의 {username} 계정으로 받습니다.", { host: <span className="font-mono">{host}</span>, username: hit.username })}
    </p>
  ) : (
    <p className="mt-2 text-xs text-gray-400">
      {tr("비공개 이미지라면 프로젝트 설정 › 레지스트리에 {host}을 추가하세요.", { host: <span className="font-mono text-gray-500">{host}</span> })}
    </p>
  );
}
