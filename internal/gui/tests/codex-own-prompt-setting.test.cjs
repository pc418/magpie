// Run with Node's test runner and Playwright on the module path; see README.md.
// Settings › Models › Replies: "ChatGPT: agent's own prompt"
// (own/codex-own-prompt.md) sits right after Short Claude system prompt, is
// Off, says it names magpie instead of Codex CLI, and On saves
// codexOwnPrompt with the rest of the settings kept, the page not moved by
// the click. In English, Chinese, Traditional Chinese, Japanese and
// German, 1100 and 420 wide.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");
const { watchSettingsReads, settingsDrawn } = require("./reader.cjs");

const assets = path.resolve(__dirname, "../assets");
const words = {
  en: { name: "ChatGPT: agent's own prompt", head: "Replies", off: "Off", on: "On", sub: "in place of Codex's", risk: "name magpie instead of Codex CLI" },
  zh: { name: "ChatGPT：智能体自己的提示词", head: "回复", off: "关闭", on: "开启", sub: "代替 Codex 的", risk: "以 magpie 而非 Codex CLI 的名义" },
  "zh-TW": { name: "ChatGPT：代理自己的提示詞", head: "回覆", off: "關閉", on: "開啟", sub: "取代 Codex 的", risk: "以 magpie 而非 Codex CLI 的名義" },
  ja: { name: "ChatGPT: エージェント自身のプロンプト", head: "応答", off: "オフ", on: "オン", sub: "Codex のものの代わりに", risk: "Codex CLI ではなく magpie を名乗ります" },
  de: { name: "ChatGPT: eigener Prompt des Agenten", head: "Antworten", off: "Aus", on: "An", sub: "statt mit denen von Codex", risk: "nennen magpie statt Codex CLI" },
};

function serve(lang, saved) {
  const settings = { lang, theme: "light", redact: true };
  const state = { agents: [], profiles: [], settings };
  return async (r) => {
    const url = new URL(r.request().url());
    const json = (data) => r.fulfill({ json: data });
    if (url.pathname === "/boot.js") return r.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:true};` });
    if (url.pathname === "/wails/runtime.js") return r.fulfill({ contentType: "text/javascript", body: "export const Window = {};" });
    if (url.pathname === "/api/state") return json(state);
    if (url.pathname === "/api/settings") {
      if (r.request().method() === "POST") {
        saved.push(JSON.parse(r.request().postData()));
        Object.assign(settings, saved.at(-1));
      }
      return json(settings);
    }
    if (url.pathname === "/api/groups") return json({ models: [], groups: [], pools: [] });
    if (url.pathname === "/api/providers") return json({ providers: [], presets: [], excluded: [], gateway: { running: true, window: true, url: "http://127.0.0.1:3999" } });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    await r.fulfill({ body: await fs.readFile(file), contentType });
  };
}

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const lang of ["en", "zh", "zh-TW", "ja", "de"]) for (const width of [1100, 420]) {
    const w = words[lang];
    test(`${engine} ${lang} ${width}: the agent's own prompt on ChatGPT is offered`, async (t) => {
      const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
      t.after(() => browser.close());
      const page = await (await browser.newContext({ viewport: { width, height: 900 } })).newPage();
      page.setDefaultTimeout(5000);
      page.setDefaultNavigationTimeout(60000);
      const errors = [];
      page.on("pageerror", (e) => errors.push(e.message));
      const saved = [];
      await page.route("**/*", serve(lang, saved));
      await watchSettingsReads(page);
      await page.goto("http://magpie.test/?view=settings&tab=models");
      await settingsDrawn(page); // rows found are the ones that stay (#1659)
      const row = page.locator("#replyList #codexOwnRow");
      await row.waitFor();
      // the last of Replies' rows: upstream moved the Claude run's rows into
      // the Claude provider's editor (PROV_PREFS), so it follows Stop looping
      assert.equal(await row.evaluate((r) => r.previousElementSibling && r.previousElementSibling.id), "loopGuardRow", "right after Stop looping replies");
      // scrolled to as a reader does, with the wheel: WebKit at 420 put
      // back a scroll made from script
      await page.mouse.move(width / 2, 450);
      for (let i = 0; i < 40; i++) {
        const box = await row.boundingBox();
        if (box && box.y >= 0 && box.y + box.height <= 900) break;
        await page.mouse.wheel(0, 120);
        await page.waitForTimeout(50);
      }
      assert.equal(await row.locator(".name").textContent(), w.name);
      const sub = await row.locator(".sub").textContent();
      assert(sub.includes(w.sub) && sub.includes(w.risk), sub);
      // its explanation rests out of sight, shown whole in the row's hover
      // card, as upstream's rows (settings-hints.test.cjs)
      assert.equal(await row.locator(".sub").first().evaluate((e) => getComputedStyle(e).getPropertyValue("--hint").trim()), "1", "the explanation shows at rest");
      for (const part of [".name", ".segs"]) {
        const fit = await row.locator(part).first().evaluate((e) => {
          const r = e.getBoundingClientRect();
          return e.scrollWidth <= e.clientWidth + 1 && r.width > 0 && r.right <= innerWidth + 1;
        });
        assert(fit, `${part} fits at ${width}`);
      }
      assert.equal(await page.locator("#replyList").evaluate((l) => l.previousElementSibling.textContent.trim()), w.head);
      const on = row.locator(".segs button", { hasText: w.on });
      const off = row.locator(".segs button", { hasText: w.off });
      assert.equal(await off.getAttribute("aria-pressed"), "true", "Off at first");

      const before = await page.evaluate(() => [scrollX, scrollY, document.scrollingElement.scrollTop]);
      // the button at rest and in the open before the press, as a reader
      // scrolls on until it is: near the bottom at 420 the page's own
      // up/down buttons (view-ends) lay over it, and the press went to them
      let b = null;
      for (let i = 0; i < 40; i++) {
        const n = await on.boundingBox();
        const still = n && b && n.x === b.x && n.y === b.y;
        b = n;
        if (still && await on.evaluate((e, [x, y]) => e.contains(document.elementFromPoint(x, y)), [b.x + b.width / 2, b.y + b.height / 2])) break;
        if (still) await page.mouse.wheel(0, 120);
        await page.waitForTimeout(50);
      }
      await page.mouse.click(b.x + b.width / 2, b.y + b.height / 2);
      await page.waitForFunction(() => document.querySelector("#codexOwnRow"));
      for (let i = 0; i < 50 && !saved.length; i++) await page.waitForTimeout(50);
      assert.equal(saved.length, 1, "saved once");
      assert.equal(saved[0].codexOwnPrompt, true);
      assert.equal(saved[0].claudeLeanPrompt, false, "the row beside it kept");
      assert.equal(saved[0].redact, true, "the rest kept");
      assert.equal(saved[0].lang, lang);
      assert.deepEqual(await page.evaluate(() => [scrollX, scrollY, document.scrollingElement.scrollTop]), before, "the click moved nothing");
      assert.deepEqual(errors, []);
    });
  }
}
