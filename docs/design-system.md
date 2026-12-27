# Aven console design system

[Documentation](overview.md) · [한국어](design-system.ko.md) · [Contributing](../CONTRIBUTING.md)

**2026-12-27** The web console now follows the visual conventions established on Projects. The separate Laravel website remains outside this scope.

## Where to look today

- [Global styles](../web/app/globals.css) and [theme handling](../web/lib/theme.ts) support Aven Classic and Railway, with light, dark and system modes.
- [Shared UI](../web/components/ui.tsx), the [canvas](../web/components/canvas/) and [service panels](../web/components/panel/) show which interactions repeat and which vary by screen.
- The [website](../website/) is a separate Laravel app. How much it should share with the dashboard is open.

## Review criteria for further changes

1. Review [existing screens](screenshots.md) for finding a project, following a deployment and diagnosing a failure. Identify what works and where people get stuck.
2. Discuss density, hierarchy, status feedback and themes. Consider keyboard navigation, small screens and copy length in Korean and English.
3. Record agreed decisions with reasons and examples. Then choose the scope of shared styles and components, a first screen and a way to evaluate it.

## [Decision Log] From projects to deployment history

- Goal: compare service health and the latest deployments, then open the relevant service history.
- Constraints: [Projects](../web/app/projects/page.tsx) owns its own navigation. [Shell](../web/components/Shell.tsx) owns the project workspace. Preserve saved views, themes, permissions and canvas coordinates.
- Alternatives: shrink the existing cards or adopt a UI library.
- Decision: retain Next.js App Router and React. Use Tailwind and [console styles](../web/app/console.css) to align navigation, dividers and rows. Classic uses cobalt accents. Railway retains its palette. The list is the fallback when no view is saved.
- Rationale: reuse service shortcuts, dialogs and keyboard behavior while making room for comparisons.
- Consequences: [projectOverview](../web/lib/projectOverview.ts) consumes existing TanStack Query canvas results for default environments. It excludes buckets and flags incomplete totals. [ProjectOverview](../web/components/projects/ProjectOverview.tsx) shows the six most recent entries across each service’s latest deployment. Open the service panel for full history. Narrow layouts omit the source column. The HTTP and storage contracts remain unchanged.

### Run and verify

With Node 24, run `npm ci` and `NEXT_PUBLIC_AVEN_MOCK=1 npm run dev -- -H 127.0.0.1` in `web/`. At `/projects/?ws=ws_default`, check search, favorites, saved view on reload, and navigation from a deployment row to the service panel. Check Korean and English in light and dark modes from 320px through desktop widths.

Run `npm test` including [overview regression tests](../web/lib/__tests__/projectOverview.test.mjs), `npm run typecheck`, `npm run i18n:check` and `npm run build`. For release, unset the mock option and follow the [build guide](build-from-source.md) to embed the static export. The website ships separately.

## [Decision Log] Console rollout · 2026-12-27

- Goal: make titles, navigation and primary actions predictable across deployments, monitoring and operations.
- Constraints: logs scroll independently, settings search stays pinned and the service pane shares canvas geometry and URL state. Preserve access checks, authentication and usage calculations.
- Alternatives: per-page styles or a replacement component library would duplicate work on keyboard behavior, focus and menu placement.
- Decision: [UI primitives](../web/components/ui.tsx) and [console styles](../web/app/console.css) own shared spacing, page headings and list edges. [AuthKit](../web/components/AuthKit.tsx) shares branding across sign-in, invites and OAuth. [SettingsNav](../web/components/SettingsNav.tsx) serves account, project and admin sections. The rail, mobile menu and command palette discover Deployments from the same [route list](../web/lib/nav.ts).
- Rationale: React and the existing query responses support a single usage summary without additional requests. Below 1000px, traces lay out each request across multiple lines. Closing a service updates the URL immediately because a delayed navigation could override the next rail click.
- Consequences: the pane keeps its entrance transition and drops its 160ms exit animation. Mobile traces and variable rows take more vertical space. HTTP contracts, server operations and release steps are unchanged.

### Browser regression check

With the fixture server running as described above, run `node scripts/console-browser.mjs` from `web/` in another terminal. This optional test requires Playwright and Chromium. For an external installation set `PLAYWRIGHT_MODULE` to the absolute module entry point, `CHROME_PATH` to the browser executable and `PORT` to the dev server port. The test checks for the local fixture flag and blocks network API requests. It covers service tabs, immediate navigation from pane close to deployment search, the template dialog and trace navigation at 320–1440px. Use separate working directories for concurrent dev and release builds to isolate Next.js generated route types.

The fixture preview includes missing-parameter states for invitations and OAuth. It does not exercise live invitation acceptance or external authorization.

## [Decision Log] Navigation, context and unsaved work · 2026-12-27

- Goal: find a failing service, open a deployment and get back to the same results. Prevent a stale link or accidental navigation from changing the target or discarding an edit.
- Constraints: Next.js static exports have several navigation paths. Sidebar links, commands and browser history can all leave a form. Disabled queries can remain pending in an empty workspace. Notifications carry environment IDs and other links can carry names.
- Alternatives: storing filters globally would leak them into unrelated tabs and workspaces. Adding dummy history entries would change the number of clicks needed to return, especially on deep links.
- Decision: [search state](../web/lib/useListSearch.ts) and [list history](../web/lib/listNavigation.ts) update filters on the current URL. Opening a template or trace from a list pushes one detail entry. [Workspace selection](../web/lib/workspaceSelection.ts) resolves an explicit environment by name or ID. [Shell](../web/components/Shell.tsx) offers creation, selection or retry when the target is unavailable. [The change registry](../web/components/SettingsGuard.tsx) holds dirty form IDs in memory. [Internal links](../web/components/IntentLink.tsx), settings, activity, inbox, commands and [sign-out](../web/lib/useLogout.ts) consult the registry.
- Rationale: URLs keep search and project context together on return. Cancelling a sign-out never calls the server. During a confirmed local sign-out the [inbox stream](../web/lib/useInboxStream.ts) pauses so its revocation event cannot trigger a competing redirect. A failed sign-out resumes delivery. A failed read receipt rolls back the optimistic update only if a live event has not superseded it, then refreshes the inbox.
- Consequences: closing a direct detail link stays in the list. Search terms can appear in browser history. Same-document Back and Forward protection depends on cancellable Navigation API events. Browser policy governs reload and close prompts. Draft values are never persisted by this registry. The existing endpoints remain `POST /api/notifications/read` and `POST /api/auth/logout`.

## [Decision Log] Startup and repeated work · 2026-12-27

- Goal: reduce eager downloads and request bursts for large workspaces. Keep keyboard and pointer interaction responsive while logs and charts update.
- Constraints: services and latest deployments come from environment canvases. Visibility varies by permission. Partial reads cannot establish a zero count. In the rolling log buffer, a timestamp for a continuation line can disappear when older lines are evicted.
- Alternatives: a new aggregate endpoint adds authorization and invalidation logic. A global network cap could delay writes and individual reads. A new chart package adds startup code and interaction migration costs.
- Decision: [list queries](../web/lib/listQueries.ts) share TanStack Query project and canvas keys and a [queue](../web/lib/listRequests.ts) that admits six concurrent list reads and drops cancelled waiters. [Node placement scans](../web/components/nodes/nodeApi.ts) leave in-flight cancellation to the shared cache so a new screen can reuse the query. The deployments list polls the selected projects and retries missing data. Next.js dynamic imports split larger panels. Common links prefetch on pointer or keyboard intent.
- Rationale: [service search](../web/lib/projectOverview.ts) and overview counts reuse the default environment. [Log processing](../web/lib/logRows.ts) uses weak keys for parsed records and recalculates inherited timestamps as needed. The [chart index](../web/lib/chartIndex.ts) sorts time slots and uses binary search to find the nearest sample. Keyboard and touch controls address the same data.
- Consequences: total request counts can stay unchanged. A first visit to a deferred panel needs another file. The concurrency limit applies to list reads only. The HTTP contracts, access policy, storage and release flow remain unchanged.

### Additional checks

1. Run `node scripts/console-browser.mjs` against development fixtures. It exercises project and command search, filters on return, missing environments, empty workspaces, cancelled edits, failed inbox and sign-out requests, query counts, DNS layout and clipboard failure. [Navigation tests](../web/lib/__tests__/console-navigation.test.mjs) and [performance regression tests](../web/lib/__tests__/console-performance.test.mjs) run under `npm test`.
2. Unset `NEXT_PUBLIC_AVEN_MOCK` and run `npm run build` in `web/`. From the repository root, run `AVEN_CONSOLE_E2E=1 go test -count=1 -run '^TestConsoleBrowser$' -v ./internal/api`. Set `AVEN_CONSOLE_OUT` to the absolute export directory for a separate build. The Playwright and Chromium overrides above are supported.
3. [The Go fixture](../internal/api/console_browser_test.go) starts temporary SQLite and HTTP on loopback. [The browser scenario](../web/scripts/console-integration.mjs) blocks external requests and verifies sign-in, two metric queries with MiB output, profile persistence, project creation and renaming, reload and sign-out through the real handlers. The one-time credential travels only over stdin. The deployment dispatcher and proxy health response are test doubles.

The local review on 2026-12-27 checked 100 screens and states at 1366, 1024, 768, 390 and 320px. The 97 signed-in states use all eight combinations of Korean/English, Classic/Railway and light/dark. Login, invitation and OAuth use the four combinations of the default theme before an account loads. This gives 788 combinations and 3,940 width checks. Width checks cover unintended horizontal overflow in major containers. axe-core ran at 1366px for each combination. The browser test also checks the adjusted Railway light secondary label color on the canvas, card and tinted backgrounds. A separate walk exercised loading and error states on 49 regular, admin, account and settings routes and six service tabs with Go handlers. This walk is wider than the regression scripts. Physical devices, screen readers, external identity providers, actual deployments and restores were outside this run.

## [Decision Log] Compact panes and creation review · 2026-12-27

- Goal: keep the last log entry, request paths, axis labels, object names and actions readable in narrow panes. Avoid deploying a template with Enter while searching for a service.
- Constraints: a stacked deployment pane inherited the underlying service height, pushing the last log past the mobile menu. Virtual scrolling relies on a known row height. A template without inputs can create multiple services.
- Alternatives: viewport breakpoints miss narrow widgets on large monitors. Per-row measurement adds layout work to live updates. Deploying on selection only when a template lacks inputs gives Enter inconsistent effects.
- Decision: [Service panels](../web/components/panel/ServicePanel.tsx) keep the tabs in view while the body scrolls. [StreamTable](../web/components/StreamTable.tsx) and [virtual scrolling](../web/components/useTailWindow.ts) share a 740px container breakpoint, 28px single rows and 60px compact rows. HTTP, DNS and network flows share this viewport and its jump controls. [Charts](../web/components/charts/LineChart.tsx) derive bounds and labels together and keep a tapped sample visible after release. [CreatePalette](../web/components/CreatePalette.tsx) shows the project, environment and affected services before deployment.
- Rationale: resizing preserves the user's reading position or follows the latest entry. Template review reuses the existing input validation and `POST /api/projects/{pid}/templates/{key}`. Searching and cancelling send no deployment request.
- Consequences: fewer records fit vertically in compact mode and templates without inputs now take one extra confirmation. Small panes omit secondary columns. The keyboard can navigate tabs and log kinds, and Tab stays inside the creation dialog. Authorization and deployment source policy remain unchanged.

The fixture check also covers legacy app and deployment links, Enter during composition, cancelling and accepting a template review, bucket filenames and folder entry, log scrolling and resizing. Additional checks injected 240 synthetic DNS and connection records per stream in the browser without running traffic capture. The 100 states comprise 15 main screens, 40 settings/admin/account sections, 11 empty workspaces, 11 service tab and folder states, eight creation and review states, eight deployment and network log states, and seven legacy and missing links.

### Interpreting local performance numbers

Build static exports for `0b85a65` and the revised console with mock mode disabled. For each screen and locale, open a new 1366px Chromium context and route API reads to the same local fixture. Sum uncompressed bytes of distinct JavaScript files requested through 2.2 seconds after the first screen element appears, including prefetches. Actual transfer sizes and load times depend on compression, cache state and the network.

| Screen | Previous, both locales | Korean | English |
| --- | ---: | ---: | ---: |
| Projects | 2,502,155 | 832,548 | 1,212,805 |
| Canvas | 2,704,876 | 943,417 | 1,323,674 |
| Login | 1,001,489 | 615,716 | 995,973 |

In an earlier, separate check with 30 sample projects the initial 35 requests peaked at 31 in flight before the change and 7–8 afterwards. For a rolling 20,000-line sample, replace one record per iteration and measure conversion, parsing and histogram calculations in Node for 30 iterations after five warm-ups. The median fell from 22.65ms to 6.45ms. This measurement excludes browser rendering.

## [Decision Log] Optional values and boundary checks · 2026-12-27

- Goal: catch stale indices and missing fields before an empty or refreshed table loses keyboard focus or stages a change against the wrong row.
- Constraints: TypeScript strict mode alone left indexed reads and optional properties unchecked. Development routes with known path parameters exposed a variable-length array to every handler. The server distinguishes an omitted payload from an explicit JSON null.
- Alternatives: a diagnostic baseline or per-folder rollout could prevent new issues while leaving the old ones unresolved. Many views rely on the same shared types and need the same empty-state behavior.
- Decision: extend the [existing web configuration](../web/tsconfig.json) to check indexed access, exact optional properties, return paths, overrides, unused code and dependency declarations. The [fixture router](../web/lib/mock/server.ts) checks parameter counts in types and at runtime. Column metadata survives removal of the last row. The [shared JSON helper](../web/lib/api.ts) preserves the difference between absent bodies and JSON null.
- Rationale: the existing TypeScript and Node tools can enforce these checks without new dependencies. Props whose React defaults apply to undefined accept that explicitly. HTTP calls construct only the fields they intend to send. [Search aliases](../web/lib/i18n/search.ts) remain bilingual whichever display language is active.
- Consequences: regular builds catch regressions under these options. Dependency updates now require checking declarations too. API contracts, storage, SDKs and authentication semantics are unchanged.

With Node 24 run `npm run typecheck`, `npm run i18n:check -- --strict`, `npm test` and `npm run build`. The suite covers reinserting into an empty table, row indices after filtering and sorting, QR rendering, log highlighting and metric transforms. For Go tests this review used `umask 0022` inside the test process only. The existing `internal/tarx` test expects modes 0644 for files and 0755 for executables.

## [Decision Log] Loading translations by locale · 2026-12-27

- Goal: avoid downloading and initializing English strings for Korean readers while showing English menus correctly on the first render.
- Constraints: Korean source strings are the lookup keys. Some menu and notification labels are evaluated before React renders. After a deployment, a cached page may reference a dictionary file that no longer exists.
- Alternatives: loading after mount would leave module constants in the wrong language. Splitting by screen would spread loading logic across consumers of shared labels.
- Decision: extend the [translation module](../web/lib/i18n.tsx) to resolve the stored preference or browser language and await a dynamic import only for English. Move repeated entries to the [shared dictionary](../web/lib/i18n/en/common.ts). On failure, the [locale gate](../web/components/Providers.tsx) offers a retry or temporary access in Korean.
- Rationale: this preserves synchronous translation lookups and the existing reload on language change. Continuing in Korean leaves the saved English preference intact.
- Consequences: the first English visit waits for one extra request. All 4,539 keys and values were compared before and after deduplication. The [export integration check](../web/scripts/console-integration.mjs) switches languages, blocks the dictionary, checks the temporary fallback and stored preference, and retries.
