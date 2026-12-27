// Optional browser smoke test. Only use the built-in development fixtures, including for navigation.
import assert from "node:assert/strict";

const { chromium } = await import(process.env.PLAYWRIGHT_MODULE || "playwright");
const browser = await chromium.launch({ executablePath: process.env.CHROME_PATH });
const port = Number(process.env.PORT || 3000);
const baseURL = `http://127.0.0.1:${port}`;
const errors = [];
try {
  const page = await browser.newPage({ baseURL, locale: "ko-KR", viewport: { width: 1440, height: 940 } });
  page.setDefaultTimeout(12000);
  page.on("pageerror", (error) => errors.push(error.message));
  await page.addInitScript(() => {
    localStorage.setItem("aven.workspace.v1", "ws_default");
    localStorage.setItem("aven.locale", "ko");
  });
  // No request may fall through the mock to a real server.
  await page.route("**/api/**", (route) => route.abort());
  await page.goto("/projects/");
  assert.ok(await page.waitForFunction(() => window.__avenMock));
  await page.locator(".recent-deployments a").first().waitFor();
  const projectSearch = page.getByRole("textbox", { name: "프로젝트 또는 서비스 검색" });
  const health = page.getByRole("button", { name: "확인 필요" });
  await health.click();
  await page.locator('main section:not(.recent-deployments) a[href*="svc_billingapi"]').first().waitFor();
  assert.equal(await page.locator(".recent-deployments").count(), 0);
  await health.click();
  await projectSearch.fill("hello.example.com");
  await page.locator('main section:not(.recent-deployments) a[href*="svc_hello"]').first().waitFor();
  await projectSearch.press("Escape");
  await page.locator(".console-search").click();
  await page.getByRole("combobox", { name: "명령 검색" }).fill("billing-api");
  await page.getByRole("option").filter({ hasText: "billing-api" }).waitFor();
  await page.keyboard.press("Escape");
  await page.locator(".recent-deployments a").filter({ hasText: "hello" }).click();
  await page.getByTestId("close-metro-pane").first().waitFor();
  const later = page.getByText("나중에", { exact: true });
  await page.addLocatorHandler(later.first(), async () => later.first().click(), { noWaitAfter: true, times: 2 });
  await page.locator(".service-tabs [role=tab]").filter({ hasText: "변수" }).click();
  await page.locator(".variable-row").first().waitFor();
  await page.locator(".service-tabs [role=tab]").filter({ hasText: "지표" }).click();
  await page.locator('.service-tabs [role=tab][aria-selected=true]').filter({ hasText: "지표" }).waitFor();
  // No wait here. The previous exit timer could undo this second navigation.
  await page.getByTestId("close-metro-pane").first().click();
  await page.locator('.console-sidebar a[href^="/deployments/"]').click();
  const search = page.getByRole("searchbox", { name: "배포 검색" });
  await search.fill("billing-api");
  await page.locator(".console-rows li").first().waitFor();
  assert.ok((await page.locator(".console-rows li").allTextContents()).every(text => text.includes("billing-api")));
  await page.locator(".console-rows li a").first().click();
  await page.waitForURL(url => url.searchParams.has("dep"));
  await page.goBack();
  await search.waitFor();
  assert.equal(await search.inputValue(), "billing-api");
  await page.getByRole("button", { name: "필터 지우기" }).click();
  await page.waitForURL(url => !url.searchParams.has("q"));
  await page.locator('.console-sidebar a[href^="/templates/"]').click();
  await page.locator("button.template-record").first().click();
  await page.getByRole("dialog").first().waitFor();
  await page.goBack();
  await page.waitForURL(url => url.pathname === "/templates/" && !url.searchParams.has("template"));
  await page.getByRole("dialog").first().waitFor({ state: "hidden" });
  await page.locator('.console-sidebar a[href^="/traces/"]').click();
  const first = page.locator("button.trace-row").first();
  await first.waitFor();
  for (const width of [1440, 1024, 820, 640, 390, 320]) {
    await page.setViewportSize({ width, height: 844 });
    const fits = await first.evaluate((row) => {
      const root = row.querySelector(".trace-root");
      return root.clientWidth >= 80 && row.scrollWidth <= row.clientWidth + 1 &&
        [...row.children].every(el => el.getBoundingClientRect().right <= window.innerWidth);
    });
    assert.ok(fits, `Trace columns overlap at ${width}px`);
  }
  await first.click();
  await page.waitForURL(url => url.searchParams.has("trace"));
  await page.goBack();
  await page.waitForURL(url => url.pathname === "/traces/" && !url.searchParams.has("trace"));
  await page.waitForFunction(() => document.activeElement?.matches("button.trace-row"));

  // A pending search must not follow the user into another environment.
  for (const route of ["logs", "traces"]) {
    await page.goto("/" + route + "/?project=prj_sample&env=production");
    const field = page.getByLabel("로그 필터", { exact: true });
    await field.fill("draft");
    await page.evaluate(() => history.pushState(null, "", location.pathname + "?project=prj_sample&env=staging"));
    await page.waitForTimeout(700);
    assert.equal(new URL(page.url()).searchParams.get("q"), null);
    assert.equal(await field.inputValue(), "");
    await field.fill("kept");
    await page.waitForURL(url => url.searchParams.get("q") === "kept" && url.searchParams.get("env") === "staging");
  }

  // The palette refreshes a canvas that was cached by an earlier page.
  await page.setViewportSize({ width: 1440, height: 940 });
  await page.goto("/?project=prj_sample&env=production");
  await page.locator('[data-svc-id="svc_hello"]').first().waitFor();
  await page.locator('.console-sidebar a[href^="/templates/"]').click();
  await page.locator("button.template-record").first().waitFor();
  await page.evaluate(async () => {
    if (!window.__avenMock) throw new Error("Expected development fixtures");
    const response = await fetch("/api/services/svc_hello", { method: "PATCH", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ name: "renamed-service" }) });
    if (!response.ok) throw new Error("Rename failed");
  });
  await page.waitForTimeout(2200);
  await page.keyboard.press("Control+k");
  await page.getByRole("combobox", { name: "명령 검색" }).fill("renamed-service");
  await page.getByRole("option").filter({ hasText: "renamed-service" }).waitFor();
  await page.keyboard.press("Escape");

  // One restricted environment must not hide the counts of the others.
  await page.evaluate(() => {
    const original = window.fetch;
    window.fetch = (...args) => String(args[0]).includes("/environments/env_stg/canvas")
      ? Promise.resolve(Response.json({ error: "forbidden" }, { status: 403 })) : original(...args);
  });
  await page.locator('.console-sidebar a[href^="/nodes/"]').click();
  await page.getByText("접근 권한이 없는 환경 1개의 서비스는 노드별 개수에 포함되지 않습니다.", { exact: true }).waitFor();
  await page.getByText(/^확인된 서비스 [1-9][0-9]*개$/).first().waitFor();

  // Disabled queries do not become successful on their own in empty workspaces.
  for (const route of ["logs", "observability", "traces", "query", "sandboxes"]) {
    await page.goto(`/${route}/?ws=ws_team_acme`);
    await page.getByRole("heading", { name: "프로젝트가 없습니다" }).waitFor();
    await page.locator("main a[href*='ws_team_acme']").first().waitFor();
  }
  await page.goto("/?project=prj_sample&env=missing");
  await page.getByRole("heading", { name: "환경을 찾을 수 없습니다" }).waitFor();
  assert.equal(await page.locator("[data-svc-id]").count(), 0);
  await page.locator("main").getByRole("button", { name: "staging", exact: true }).click();
  await page.waitForURL(url => url.searchParams.get("env") === "staging");

  await page.setViewportSize({ width: 1280, height: 850 });
  await page.goto("/account/");
  const name = page.getByRole("textbox", { name: "이름", exact: true });
  const sections = page.locator(".settings-frame nav");
  await sections.getByText("테마 및 언어", { exact: true }).first().click();
  await page.waitForURL(url => url.searchParams.get("section") === "appearance");
  await sections.getByText("프로필", { exact: true }).first().click();
  await name.fill("QA draft");
  const warning = page.getByRole("dialog", { name: "저장하지 않은 변경 사항" });
  const cancel = async () => {
    await warning.waitFor();
    await page.keyboard.press("Escape");
    await warning.waitFor({ state: "hidden" });
    assert.equal(await name.inputValue(), "QA draft");
  };
  await page.locator('.console-sidebar a[href^="/logs/"]').click();
  await cancel();
  await page.getByRole("button", { name: "활동", exact: true }).first().click();
  await cancel();
  const bell = page.locator('header button[title="알림"]').first();
  await bell.click();
  await page.getByText("환경설정 편집", { exact: true }).click();
  await cancel();
  await page.getByRole("button", { name: "계정 메뉴" }).first().click();
  await page.getByRole("menuitem", { name: "로그아웃" }).click();
  await cancel();
  assert.equal(await page.getByRole("menuitem", { name: "로그아웃" }).count(), 0);
  // A failed update must leave the original draft and unread count intact.
  await page.evaluate(() => {
    if (!window.__avenMock) throw new Error("Expected development fixtures");
    const original = window.fetch;
    window.fetch = (...args) => /\/(notifications\/read|auth\/logout)$/.test(String(args[0]))
      ? Promise.resolve(new Response("", { status: 503 }))
      : original(...args);
  });
  await bell.click();
  const markAll = page.getByRole("button", { name: "모두 읽음" });
  await markAll.click();
  await page.getByText("알림을 읽음으로 표시하지 못했습니다. 다시 시도하세요.").waitFor();
  await markAll.waitFor();
  await page.keyboard.press("Escape");
  await page.getByRole("button", { name: "계정 메뉴" }).first().click();
  await page.getByRole("menuitem", { name: "로그아웃" }).click();
  await warning.getByText("저장하지 않고 나가기", { exact: true }).click();
  await page.getByText("로그아웃을 확인할 수 없습니다. 다시 시도하세요.").waitFor();
  assert.equal(await name.inputValue(), "QA draft");
  if (await page.evaluate(() => !!window.navigation?.traverseTo)) {
    await page.evaluate(() => history.back());
    await cancel();
    await page.evaluate(() => history.back());
    await warning.getByText("저장하지 않고 나가기", { exact: true }).click();
    await page.waitForURL(url => url.searchParams.get("section") === "appearance");
    await page.goForward();
    await name.waitFor();
    await name.fill("QA draft");
  }
  await page.getByRole("button", { name: "저장", exact: true }).first().click();
  await page.waitForFunction(() => document.querySelector('.settings-content button[type="submit"]')?.disabled);

  // Count calls to the in-memory fixture, never a real server. A second,
  // different query previously repeated the first request as well.
  await page.goto("/query/");
  const editor = page.getByLabel("avenQL 쿼리");
  await editor.waitFor();
  await page.evaluate(() => {
    if (!window.__avenMock) throw new Error("Expected development fixtures");
    const original = window.fetch;
    window.queryCount = 0;
    window.fetch = (...args) => {
      if (String(args[0]).includes("/avenql/query")) window.queryCount++;
      return original(...args);
    };
  });
  for (const query of ["traces{status=error}", "logs{level=error}"]) {
    await editor.fill(query);
    await editor.press("Control+Enter");
    await page.waitForURL(url => url.searchParams.get("q") === query);
    await page.waitForFunction(() => !document.querySelector('.query-editor [aria-busy="true"]'));
  }
  assert.equal(await page.evaluate(() => window.queryCount), 2);
  await editor.press("Control+Enter");
  await page.waitForFunction(() => window.queryCount === 3);

  // The SVG can clip text even when its parent has no horizontal overflow.
  await page.goto("/observability/");
  const chart = page.locator('main svg[role="img"][tabindex]').first();
  await chart.waitFor();
  for (const width of [1366, 768, 390, 320]) {
    await page.setViewportSize({ width, height: 844 });
    await page.waitForFunction(() => {
      const charts = document.querySelectorAll('main svg[role="img"][tabindex]');
      return charts.length > 0 && [...charts].every(svg => {
        const box = svg.getBoundingClientRect();
        return box.width === svg.parentElement.clientWidth &&
          [...svg.querySelectorAll("text")].every(label => {
            const r = label.getBoundingClientRect();
            return r.left >= box.left - 1 && r.right <= box.right + 1 &&
              r.top >= box.top - 1 && r.bottom <= box.bottom + 1;
          });
      });
    });
  }
  const touch = await page.context().newCDPSession(page);
  await touch.send("Emulation.setTouchEmulationEnabled", { enabled: true });
  await chart.evaluate(el => el.scrollIntoView({ block: "center", behavior: "instant" }));
  const rect = await chart.boundingBox();
  const finger = { x: rect.x + rect.width / 2, y: rect.y + rect.height / 2 };
  await touch.send("Input.dispatchTouchEvent", { type: "touchStart", touchPoints: [finger] });
  await touch.send("Input.dispatchTouchEvent", { type: "touchEnd", touchPoints: [] });
  await page.waitForFunction(() => {
    const tip = document.querySelector('main svg[role="img"][tabindex] + [aria-live]');
    const box = tip?.getBoundingClientRect();
    return box && box.left >= 0 && box.right <= innerWidth && tip.textContent.includes("%");
  });
  // A live update shifts the sample window. The tapped time stays selected
  // until it leaves the window, then the tooltip closes.
  const tip = page.locator('main svg[role="img"][tabindex] + [aria-live]').first();
  const tapped = await tip.locator("> div").first().textContent();
  await page.evaluate(() => {
    if (!window.__avenMock) throw new Error("Expected development fixtures");
    const original = window.fetch;
    window.metricReads = 0;
    window.keepSamples = 5;
    window.fetch = async (...args) => {
      const response = await original(...args);
      if (!/\/environments\/[^/]+\/metrics/.test(String(args[0]))) return response;
      const body = await response.json();
      for (const service of body.services) service.points = service.points.slice(window.keepSamples);
      window.metricReads++;
      return Response.json(body);
    };
  });
  const beforeShift = await chart.locator("path[stroke]").first().getAttribute("d");
  await page.waitForFunction(() => window.metricReads > 0, null, { timeout: 25000 });
  await page.waitForFunction(old => document.querySelector('main svg[role="img"][tabindex] path[stroke]')?.getAttribute("d") !== old, beforeShift);
  assert.equal(await tip.locator("> div").first().textContent(), tapped);
  await page.evaluate(() => { window.keepSamples = -5; });
  await tip.waitFor({ state: "hidden", timeout: 25000 });
  await touch.send("Emulation.setTouchEmulationEnabled", { enabled: false });
  await touch.detach();
  await chart.press("Escape");
  await page.locator('main svg[role="img"][tabindex] + [aria-live]').first().waitFor({ state: "hidden" });

  // Ensure the DNS table cannot expand the entire service pane on phones.
  await page.goto("/?project=prj_sample&env=env_prod&svc=svc_hello&tab=settings");
  const dns = page.getByTestId("dns-records").first();
  await dns.waitFor();
  for (const width of [1280, 1024, 768, 390, 320]) {
    await page.setViewportSize({ width, height: 844 });
    await page.waitForFunction(() => {
      const box = document.querySelector(".metro-pane-content");
      return box && box.clientWidth > 0 && box.scrollWidth <= box.clientWidth + 1;
    });
    assert.ok(await dns.evaluate(el => el.scrollWidth <= el.clientWidth + 1), `DNS overflow at ${width}px`);
  }
  await page.evaluate(() => Object.defineProperty(navigator, "clipboard", {
    configurable: true, value: { writeText: () => Promise.reject(new Error("blocked")) },
  }));
  const copy = dns.getByRole("button", { name: "이름 복사" }).first();
  await copy.click();
  await page.getByText("클립보드에 복사하지 못했습니다", { exact: true }).first().waitFor();
  assert.equal(await copy.getAttribute("title"), "이름 복사");

  // Exercise legacy bookmarks and the phone overlay. Settings links and
  // refresh actions must remain separate from the arrow-key choices.
  await page.goto("/apps/new/");
  const create = page.getByRole("dialog").first();
  const combo = create.getByRole("combobox");
  await combo.waitFor();
  // The options are not tab stops, so the search field is the only one here.
  for (const key of ["Tab", "Shift+Tab"]) {
    await combo.focus();
    await page.keyboard.press(key);
    assert.ok(await combo.evaluate(el => el === document.activeElement), key + " left the creation dialog");
    await create.getByRole("option").first().focus();
    await page.keyboard.press(key);
    assert.ok(await combo.evaluate(el => el === document.activeElement), key + " from an option left the creation dialog");
  }
  await combo.fill("database");
  await combo.dispatchEvent("keydown", { key: "Enter", isComposing: true, bubbles: true });
  assert.equal(new URL(page.url()).searchParams.get("new"), "1");
  await combo.press("Enter");
  await page.waitForURL(url => url.searchParams.get("new") === "database");
  await page.keyboard.press("Escape");
  await page.waitForURL(url => url.searchParams.get("new") === "1");
  await page.goto("/?project=prj_sample&env=env_prod&new=template");
  await combo.waitFor();
  await page.evaluate(() => {
    if (!window.__avenMock) throw new Error("Expected development fixtures");
    const original = window.fetch;
    window.creations = 0;
    window.fetch = (input, init) => {
      if (init?.method === "POST" && String(input).includes("/templates/")) window.creations++;
      return original(input, init);
    };
  });
  await create.getByRole("option").filter({ hasText: "PostgreSQL" }).first().click();
  const review = create.locator("form");
  await review.getByText("example.com · production", { exact: true }).waitFor();
  await review.getByRole("button", { name: "배포", exact: true }).waitFor();
  await page.keyboard.press("Escape");
  await combo.waitFor();
  assert.equal(await page.evaluate(() => window.creations), 0);
  await create.getByRole("option").filter({ hasText: "PostgreSQL" }).first().click();
  await review.getByRole("button", { name: "배포", exact: true }).click();
  await page.waitForURL(url => !!url.searchParams.get("svc") && !url.searchParams.has("new"));
  await page.locator(".service-tabs [role=tab][aria-selected=true]").first().waitFor();
  assert.equal(await page.evaluate(() => window.creations), 1);
  await page.goto("/?project=prj_sample&env=env_prod&new=repo");
  await combo.waitFor();
  assert.equal(await create.locator('[role="listbox"] a, [role="listbox"] button:not([role="option"])').count(), 0);
  for (let i = 0; i < 6; i++) {
    await page.keyboard.press("Tab");
    assert.ok(await create.evaluate(el => el.contains(document.activeElement)));
  }
  assert.ok(await page.evaluate(() => !document.elementFromPoint(15, innerHeight - 20)?.closest("nav")));

  await page.goto("/?project=prj_sandbox&env=env_sb_prod&svc=svc_files&tab=bucket");
  const bucketFile = page.getByRole("button", { name: "README.txt", exact: true });
  await bucketFile.waitFor();
  assert.ok(await bucketFile.evaluate(el => el.clientWidth >= el.scrollWidth));
  const bucketPane = page.locator(".metro-pane-content").first();
  assert.ok(await bucketPane.evaluate(el => el.scrollWidth <= el.clientWidth + 1));
  await page.getByRole("button", { name: "폴더", exact: true }).click();
  await page.getByLabel("폴더 이름", { exact: true }).fill("folder");
  await page.keyboard.press("Escape");
  await bucketFile.waitFor();

  await page.goto("/deployments/?id=dep_hellop0");
  await page.waitForURL(url => url.pathname === "/" && url.searchParams.get("dep") === "dep_hellop0");
  await page.locator('[role="tab"][data-tab="http"]').click();
  const stream = page.locator(".stream-table");
  await stream.locator(".stream-record").first().waitFor();
  for (const width of [1366, 1024, 768, 390, 320]) {
    await page.setViewportSize({ width, height: 844 });
    await page.waitForFunction(() => {
      const list = document.querySelector(".stream-table [role=rowgroup]");
      const last = list?.querySelector(".stream-record:last-child");
      const tab = document.querySelector('[role="tab"][data-tab="http"]');
      if (!list || !last || !tab) return false;
      const bounds = list.getBoundingClientRect();
      const tabRect = tab.getBoundingClientRect();
      const menu = document.querySelector(".project-tabbar")?.getBoundingClientRect();
      return list.clientWidth > 0 && list.scrollWidth <= list.clientWidth + 1 &&
        last.querySelector('[data-col="path"]').clientWidth > 60 &&
        last.offsetHeight === (list.clientWidth < 740 ? 60 : 28) &&
        Math.abs(last.getBoundingClientRect().bottom - bounds.bottom) <= 2 &&
        bounds.bottom <= (menu?.height ? menu.top : innerHeight) + 1 &&
        tabRect.right <= tab.parentElement.getBoundingClientRect().right + 1;
    });
  }
  await stream.getByRole("button", { name: "맨 위로" }).click();
  await page.waitForFunction(() => document.querySelector(".stream-table [role=rowgroup]")?.scrollTop === 0);
  await stream.getByRole("button", { name: "맨 아래로" }).click();
  await page.waitForFunction(() => {
    const el = document.querySelector(".stream-table [role=rowgroup]");
    return el && el.scrollHeight - el.clientHeight - el.scrollTop <= 1;
  });
  for (const kind of ["http", "dns", "network"]) {
    await page.getByRole("radio", { name: kind === "network" ? "Network Flow" : kind.toUpperCase(), exact: true }).press("ArrowRight");
  }
  await page.locator('.stream-table[data-kind="http"]').waitFor();

  // Check actual painted tokens. The secondary text on Railway light used to
  // fall below 4.5:1 on both the canvas and the card behind its small labels.
  await page.evaluate(() => {
    if (!window.__avenMock) throw new Error("Expected development fixtures");
    localStorage.setItem("aven.mock.appearance.explicit.usr_admin", JSON.stringify({ theme: "railway", mode: "light" }));
  });
  await page.goto("/?project=prj_sample&env=env_prod");
  await page.waitForFunction(() => document.documentElement.matches('[data-theme="railway"].light'));
  const ratios = await page.evaluate(() => {
    const sample = document.createElement("span");
    document.body.append(sample);
    const luminance = token => {
      sample.style.color = "var(--" + token + ")";
      const rgb = getComputedStyle(sample).color.match(/[0-9.]+/g).slice(0, 3).map(s => Number(s) / 255);
      const [r, g, b] = rgb.map(n => n <= .04045 ? n / 12.92 : ((n + .055) / 1.055) ** 2.4);
      return .2126 * r + .7152 * g + .0722 * b;
    };
    const ink = luminance("gray-400");
    const contrast = ["background", "secondaryBg", "gray-50"].map(surface => (luminance(surface) + .05) / (ink + .05));
    sample.remove();
    return contrast;
  });
  assert.ok(ratios.every(ratio => ratio >= 4.5), "Railway secondary labels need adequate contrast");

  assert.deepEqual(errors, []);
  console.log("Passed project and command search, service tabs, filters, Back, empty workspaces, invalid links, dirty forms, query calls, chart labels, touch, creation, bucket, DNS, network logs and Railway contrast");
} finally {
  await browser.close();
}
