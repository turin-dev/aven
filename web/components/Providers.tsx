"use client";

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { useEffect, useState, type ReactNode } from "react";
import { ApiError } from "@/lib/api";
import { englishUnavailable, getLocale, LOCALES } from "@/lib/i18n";
import { AvenMark } from "./ui";
import { ThemeProvider } from "./ThemeProvider";

// Dev-only fake backend. Both checks are inlined at build time, so production builds drop the import.
const MOCK = process.env.NODE_ENV === "development" && process.env.NEXT_PUBLIC_AVEN_MOCK === "1";

/**
 * Shown until the client mounts (and in the static HTML). It has no text, so it is the same in every
 * locale, and it fills the viewport with the themed background, so the first paint is the logo on the
 * right theme instead of a blank page followed by a jump.
 */
export function BootSplash() {
  return (
    <div className="flex h-dvh items-center justify-center bg-background" aria-busy="true">
      <AvenMark className="!size-8 opacity-80 motion-safe:animate-pulse" />
    </div>
  );
}

function MockGate({ children }: { children: ReactNode }) {
  const [ready, setReady] = useState(!MOCK);
  useEffect(() => {
    // Keep the condition inline so the bundler can drop the dynamic import as dead code.
    if (process.env.NODE_ENV === "development" && process.env.NEXT_PUBLIC_AVEN_MOCK === "1") {
      import("@/lib/mock").then((m) => {
        m.install();
        setReady(true);
      });
    }
  }, []);
  return ready ? children : <BootSplash />;
}

// 미리 렌더된 HTML은 한국어라, 언어가 다르면 hydration이 어긋난다. 화면은 브라우저에서 마운트한 뒤에 그린다
// (대시보드는 어차피 API 응답을 받아야 내용이 나온다).
function LocaleGate({ children }: { children: ReactNode }) {
  const [mounted, setMounted] = useState(false);
  const [continueInKorean, setContinueInKorean] = useState(false);
  useEffect(() => {
    document.documentElement.lang = getLocale();
    setMounted(true);
  }, []);
  if (!mounted) return <BootSplash />;
  // A stale cached page can point at a removed chunk after an upgrade.
  // Offer a retry without changing the account or its language preference.
  if (englishUnavailable && !continueInKorean) {
    return (
      <main lang="en" className="grid min-h-dvh place-items-center bg-background px-5 text-foreground">
        <section className="max-w-sm space-y-4">
          <AvenMark className="!size-8" />
          <h1 className="text-xl font-semibold">English translations couldn’t load</h1>
          <div className="flex flex-wrap gap-2 text-sm">
            <button type="button" className="rounded-md bg-pink-500 px-4 py-2 text-white" onClick={() => window.location.reload()}>Retry</button>
            <button type="button" className="rounded-md border border-gray-200 px-4 py-2" onClick={() => setContinueInKorean(true)}>
              Continue in {LOCALES.find(locale => locale.value === "ko")?.label}
            </button>
          </div>
        </section>
      </main>
    );
  }
  return children;
}

export function Providers({ children }: { children: ReactNode }) {
  const [client] = useState(
    () =>
      new QueryClient({
        defaultOptions: {
          queries: {
            staleTime: 2000,
            refetchOnWindowFocus: true,
            retry: (count, err) => !(err instanceof ApiError && err.status >= 400 && err.status < 500) && count < 2,
          },
        },
      }),
  );
  return (
    <QueryClientProvider client={client}>
      <LocaleGate>
        <MockGate><ThemeProvider>{children}</ThemeProvider></MockGate>
      </LocaleGate>
    </QueryClientProvider>
  );
}
