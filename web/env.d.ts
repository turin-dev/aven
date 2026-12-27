// Keep public environment accesses statically visible to Next.js so
// fixture imports can be pruned from the production export.
declare namespace NodeJS {
  interface ProcessEnv {
    readonly NEXT_PUBLIC_AVEN_MOCK?: string;
    readonly AVEN_DEV_API_URL?: string;
    readonly AVEN_WEB_BASE_PATH?: string;
  }
}
