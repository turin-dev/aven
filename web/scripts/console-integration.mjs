// Launched by TestConsoleBrowser. Exercise the export with the real API on a
// disposable database. Never use stored credentials or an operator profile.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";

const [baseURL, project, env] = process.argv.slice(2);
assert.match(baseURL, /^http:\/\/127\.0\.0\.1:\d+$/);
const password = readFileSync(0, "utf8");
assert.ok(password);
const { chromium } = await import(process.env.PLAYWRIGHT_MODULE || "playwright");
const browser = await chromium.launch({ executablePath: process.env.CHROME_PATH });
let stage = "initialization";
try {
  const page = await browser.newPage({ baseURL, locale: "ko-KR", viewport: { width: 1280, height: 860 } });
  page.setDefaultTimeout(12000);
  const problems = [];
  let queries = 0;
  let blocked = "";
  await page.route("**/*", route => {
    const url = route.request().url();
    return new URL(url).origin === baseURL && url !== blocked ? route.continue() : route.abort();
  });
  page.on("pageerror", err => problems.push(err.name));
  page.on("response", res => {
    const { pathname } = new URL(res.url());
    if (pathname.endsWith("/avenql/query")) queries++;
    if (res.status() >= 400) problems.push(res.status());
  });
  stage = "language selection and recovery";
  const koreanFiles = new Set();
  const rememberScript = req => {
    if (req.resourceType() === "script") koreanFiles.add(req.url());
  };
  page.on("request", rememberScript);
  await page.goto("/login/");
  const korean = page.getByRole("heading", { name: "Aven에 오신 것을 환영합니다" });
  const english = page.getByRole("heading", { name: "Welcome to Aven" });
  await korean.waitFor();
  page.off("request", rememberScript);

  // Discover the English chunk from this build rather than pinning a
  // content hash. Exercise a stale chunk after a server upgrade.
  const dictionary = page.waitForResponse(async res =>
    res.request().resourceType() === "script" &&
    !koreanFiles.has(res.url()) && (await res.text()).includes("Welcome to Aven"));
  const switchLanguage = async name => {
    await page.getByRole("combobox").click();
    await page.getByRole("option", { name, exact: true }).click();
  };
  await switchLanguage("English");
  await english.waitFor();
  blocked = (await dictionary).url();
  await page.reload();
  await page.getByRole("button", { name: "Continue in 한국어" }).click();
  await korean.waitFor();
  assert.equal(await page.evaluate(() => localStorage.getItem("aven.locale")), "en");
  await page.reload();
  await page.getByRole("button", { name: "Retry" }).waitFor();
  blocked = "";
  await page.getByRole("button", { name: "Retry" }).click();
  await english.waitFor();
  await switchLanguage("한국어");
  await korean.waitFor();

  stage = "sign in";
  await page.locator('input[type="password"]').fill(password);
  await page.locator('form button[type="submit"]').click();
  await page.waitForURL(url => url.pathname !== "/login/");
  await page.goto("/projects/");
  await page.locator("[data-project-id]").first().waitFor();
  assert.equal(await page.evaluate(() => !!window.__avenMock), false);
  // The setup and GitHub dialogs can appear in succession with the same label.
  const later = page.getByText("나중에", { exact: true }).first();
  await page.addLocatorHandler(later, () => later.click(), { noWaitAfter: true, times: 2 });

  stage = "query metrics";
  await page.goto("/query/?" + new URLSearchParams({ project, env }));
  const editor = page.getByLabel("avenQL 쿼리");
  for (const query of ["metric aven.memory.usage | sum by service | to MiB", "metric aven.memory.usage | to MiB"]) {
    await editor.fill(query);
    const response = page.waitForResponse(res => new URL(res.url()).pathname.endsWith("/avenql/query"));
    await editor.press("Control+Enter");
    const result = await (await response).json();
    assert.equal(result.resultType, "series");
    assert.equal(result.unit, "MiB");
    assert.ok(result.series.some(s => s.values.some(n => n >= 64 && n <= 81)));
    const chart = page.locator('main svg[role="img"][tabindex]').first();
    await chart.waitFor();
    await chart.press("End");
    await chart.press("ArrowLeft");
    await page.waitForFunction(() => document.querySelector("main [aria-live=polite]")?.textContent?.includes("MiB"));
    await page.waitForFunction(() => !document.querySelector('.query-editor [aria-busy="true"]'));
  }
  assert.equal(queries, 2);

  stage = "save profile and restore a draft";
  await page.goto("/account/");
  const name = page.getByRole("textbox", { name: "이름", exact: true });
  await name.fill("QA Operator");
  const saved = page.waitForResponse(res => res.request().method() === "PATCH" && res.url().endsWith("/auth/me"));
  await page.locator('.settings-content button[type="submit"]').first().click();
  assert.equal((await saved).status(), 200);
  await page.reload();
  assert.equal(await name.inputValue(), "QA Operator");
  await name.fill("Unsaved draft");
  const logs = page.locator('.console-sidebar a[href^="/logs/"]');
  await logs.click();
  await page.getByRole("dialog", { name: "저장하지 않은 변경 사항" }).waitFor();
  await page.keyboard.press("Escape");
  assert.equal(await name.inputValue(), "Unsaved draft");
  await logs.click();
  await page.getByText("저장하지 않고 나가기", { exact: true }).click();
  await page.waitForURL(url => url.pathname === "/logs/");

  stage = "create and rename project";
  await page.goto("/projects/");
  await page.locator(".console-create").click();
  const input = page.locator("#new-project input");
  await input.fill("console-evaluation");
  await input.press("Enter");
  await page.waitForURL(url => url.pathname === "/" && url.searchParams.has("project"));
  const id = new URL(page.url()).searchParams.get("project");
  assert.ok(id);
  await page.goto("/settings/?" + new URLSearchParams({ project: id }));
  const title = page.locator(".settings-content form input").first();
  assert.equal(await title.inputValue(), "console-evaluation");
  await title.fill("console-evaluation-2");
  const updated = page.waitForResponse(res => res.request().method() === "PATCH" && res.url().endsWith("/projects/" + id));
  await page.getByRole("button", { name: "업데이트", exact: true }).first().click();
  assert.equal((await updated).status(), 200);
  await page.reload();
  assert.equal(await title.inputValue(), "console-evaluation-2");
  stage = "sign out with a draft";
  await title.fill("temporary draft");
  let signOuts = 0, competingReads = 0;
  page.on("request", req => {
    if (req.method() === "POST" && req.url().endsWith("/auth/logout")) signOuts++;
    if (signOuts && req.url().endsWith("/auth/me")) competingReads++;
  });
  const requestLogout = async () => {
    await page.getByRole("button", { name: "계정 메뉴" }).first().click();
    await page.getByRole("menuitem", { name: "로그아웃" }).click();
    await page.getByRole("dialog", { name: "저장하지 않은 변경 사항" }).waitFor();
  };
  await requestLogout();
  await page.keyboard.press("Escape");
  assert.equal(await title.inputValue(), "temporary draft");
  assert.equal(signOuts, 0);
  await requestLogout();
  const logout = page.waitForResponse(res => res.url().endsWith("/auth/logout"));
  await page.getByText("저장하지 않고 나가기", { exact: true }).click();
  assert.equal((await logout).status(), 204);
  await page.waitForURL(url => url.pathname === "/login/");
  await page.locator('input[type="password"]').waitFor();
  assert.equal(signOuts, 1);
  assert.equal(competingReads, 0);
  assert.equal(new URL(page.url()).search, "");
  assert.deepEqual(problems, []);
} catch (error) {
  console.error(stage, String(error.message).replaceAll(password, "[redacted]").slice(0, 420));
  process.exitCode = 1;
} finally {
  await browser.close();
}
