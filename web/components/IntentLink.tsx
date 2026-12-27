"use client";

import Link from "next/link";
import { useRouter } from "next/navigation";
import { useLeaveGuard } from "@/lib/leaveGuard";
import { useState, type ComponentProps } from "react";

/** Static exports otherwise download every visible destination on first paint.
 * Warm just the destination the user points to or reaches with the keyboard. */
export function IntentLink({ href, onMouseEnter, onFocus, ...rest }: Omit<ComponentProps<typeof Link>, "prefetch" | "onNavigate">) {
  const { guard, hasChanges } = useLeaveGuard();
  const router = useRouter();
  const [target, setTarget] = useState<typeof href | null>(null);
  return (
    <Link
      {...rest}
      href={href}
      prefetch={target === href ? null : false}
      onNavigate={event => {
        // onNavigate only fires for same-tab internal navigation. Never block
        // opening a separate tab or downloading a file.
        if (!hasChanges() || typeof href !== "string") return;
        event.preventDefault();
        guard(() => {
          const options = rest.scroll === undefined ? {} : { scroll: rest.scroll };
          if (rest.replace) router.replace(href, options);
          else router.push(href, options);
        });
      }}
      onMouseEnter={event => { setTarget(href); onMouseEnter?.(event); }}
      onFocus={event => { setTarget(href); onFocus?.(event); }}
    />
  );
}
