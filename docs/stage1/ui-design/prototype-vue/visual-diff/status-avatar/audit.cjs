const { chromium } = require('/Users/jinchao.chen/Desktop/agent/agent-group/test/e2e/node_modules/playwright');
const fs = require('fs');
const path = require('path');

const BASE = 'http://127.0.0.1:5199';
const OUT = '/tmp/status-avatar-evidence';
const checks = [];
function check(name, ok, detail) {
  checks.push({ name, ok: !!ok, detail: detail === undefined ? null : detail });
  console.log(`${ok ? 'PASS' : 'FAIL'}  ${name}${detail !== undefined ? '  ' + JSON.stringify(detail) : ''}`);
}

const ASSET_HEX = {
  sakura: '#e98aa6', mint: '#77c9b8', violet: '#a78bda', tangerine: '#eda15f',
  matcha: '#9fc46f', sky: '#79b8e8', coral: '#eb8b79', honey: '#e7c35e', secretary: '#5a6ea8',
};

async function classifyAll(page) {
  return page.evaluate((ASSET_HEX) => {
    function key(src) {
      const decoded = decodeURIComponent(src || '');
      for (const [name, hex] of Object.entries(ASSET_HEX)) if (decoded.includes(hex)) return name;
      return 'unknown:' + (src || '').slice(0, 60);
    }
    return [...document.querySelectorAll('img.avatar-img')].map((img) => ({
      key: key(img.getAttribute('src')),
      w: Math.round(img.getBoundingClientRect().width),
      h: Math.round(img.getBoundingClientRect().height),
      cls: img.parentElement?.className || '',
      ctx: (img.closest('.site-row, .msg, .ob-preview-agent, .leader-row, .boss-room-title, .secretary-identity, .meeting-avatar, .contextbar, .thread-reply')?.className || '') + ' :: ' + (img.closest('.site-row, .msg, .ob-preview-agent, .leader-row, .boss-room-title, .secretary-identity, .meeting-avatar, .contextbar, .thread-reply')?.innerText || '').replace(/\s+/g, ' ').slice(0, 70),
    }));
  }, ASSET_HEX);
}

async function leaderRows(page) {
  return page.evaluate(() => {
    return [...document.querySelectorAll('.leader-index .leader-row')].map((row) => {
      const wrap = row.querySelector('.leader-presence');
      const icon = wrap?.querySelector('svg');
      const av = row.querySelector('img.avatar-img');
      return {
        label: row.getAttribute('aria-label'),
        visibleText: row.innerText.replace(/\s+/g, ' ').trim(),
        presence: wrap?.getAttribute('data-presence') || null,
        statusIcon: wrap?.getAttribute('data-status-icon') || null,
        title: wrap?.getAttribute('title') || null,
        wrapAriaHidden: wrap?.getAttribute('aria-hidden') || null,
        svgAriaHidden: icon?.getAttribute('aria-hidden') || null,
        svgSize: icon ? Math.round(icon.getBoundingClientRect().width) + 'x' + Math.round(icon.getBoundingClientRect().height) : null,
        dotCount: row.querySelectorAll('.leader-presence .dot').length,
        presenceText: wrap ? wrap.innerText.trim() : null,
        color: wrap ? getComputedStyle(wrap).color : null,
        iconColor: icon ? getComputedStyle(icon).color : null,
        avatarSrc: av?.getAttribute('src') || null,
        avatarW: av ? Math.round(av.getBoundingClientRect().width) : null,
        rowBox: (() => { const r = row.getBoundingClientRect(); return { w: Math.round(r.width), h: Math.round(r.height), x: Math.round(r.x), y: Math.round(r.y) }; })(),
        topBox: (() => { const t = row.querySelector('.leader-top'); if (!t) return null; const r = t.getBoundingClientRect(); return { w: Math.round(r.width), h: Math.round(r.height) }; })(),
        wrapBox: (() => { if (!wrap) return null; const r = wrap.getBoundingClientRect(); return { w: Math.round(r.width), h: Math.round(r.height), right: Math.round(r.right) }; })(),
      };
    });
  });
}

function summarizeRows(rows) {
  return rows.map((r) => ({ presence: r.presence, statusIcon: r.statusIcon, title: r.title, visibleText: r.visibleText, aria: r.label, src: (r.avatarSrc || '').slice(0, 40), avatarW: r.avatarW, svgSize: r.svgSize, color: r.color }));
}

(async () => {
  const browser = await chromium.launch();
  const errors = [];

  // ---------- A. Desktop 1440 leader list ----------
  {
    const ctx = await browser.newContext({ viewport: { width: 1440, height: 1000 }, deviceScaleFactor: 1 });
    const page = await ctx.newPage();
    page.on('pageerror', (e) => errors.push('desktop: ' + e));
    page.on('console', (m) => { if (m.type() === 'error') errors.push('desktop console: ' + m.text()); });
    await page.goto(`${BASE}/?token=demo-token&onboarded=1#/leaders`, { waitUntil: 'networkidle' });
    await page.waitForSelector('.leader-index .leader-row');
    await page.waitForTimeout(350);
    const rows = await leaderRows(page);
    const all = await classifyAll(page);
    fs.writeFileSync(path.join(OUT, 'leader-rows-1440.json'), JSON.stringify({ rows, allImgs: all }, null, 2));
    console.log('--- 1440 rows summary ---');
    console.log(JSON.stringify(summarizeRows(rows), null, 2));
    console.log('--- 1440 all imgs ---');
    console.log(JSON.stringify(all, null, 2));

    check('1440: 5 leader rows (secretary + 4 leaders)', rows.length === 5, rows.length);
    const [sec, ...leaders] = rows;
    check('1440: secretary row presence = idle', sec.presence === 'idle', sec.presence);
    check('1440: secretary row icon = status-idle', sec.statusIcon === 'status-idle', sec.statusIcon);
    check('1440: secretary row title = 状态：空闲', sec.title === '状态：空闲', sec.title);
    check('1440: secretary row visible text has no idle label', !/idle|working|meeting|stopped/i.test(sec.visibleText), sec.visibleText);
    check('1440: secretary avatar is dedicated secretary asset', (sec.avatarSrc || '').includes('5a6ea8'), (sec.avatarSrc || '').slice(0, 50));
    check('1440: no dot elements in presence wrappers', rows.every((r) => r.dotCount === 0));
    check('1440: presence wrapper/svg are aria-hidden', rows.every((r) => r.wrapAriaHidden === 'true' && r.svgAriaHidden === 'true'));
    check('1440: row aria-label keeps presence', rows.every((r) => r.label.includes(r.presence)), rows.map((r) => r.label));
    check('1440: presence text is empty in every row', rows.every((r) => r.presenceText === ''), rows.map((r) => r.presenceText));
    check('1440: leaders presence covers working/idle/meeting', new Set(leaders.map((r) => r.presence)).size === 3, leaders.map((r) => r.presence));
    check('1440: idle/working/meeting icons are distinct', new Set(rows.map((r) => r.statusIcon)).size === 3, rows.map((r) => r.statusIcon));
    const leaderAvatars = rows.slice(1).map((r) => (r.avatarSrc || '').match(/%23[0-9a-f]{6}/i)?.[0] || '');
    check('1440: no leader uses secretary avatar', rows.slice(1).every((r) => !(r.avatarSrc || '').includes('5a6ea8')), leaderAvatars);
    check('1440: all five list avatars distinct', new Set(rows.map((r) => r.avatarSrc)).size === 5, new Set(rows.map((r) => r.avatarSrc)).size);
    check('1440: idle/working/meeting colors are distinct', new Set(rows.map((r) => r.color)).size === 3, rows.map((r) => r.color));
    const maxRight = Math.max(...rows.map((r) => r.wrapBox.right));
    const rowRight = Math.max(...rows.map((r) => r.rowBox.x + r.rowBox.w));
    check('1440: status icons stay inside row width', maxRight <= rowRight + 1, { maxRight, rowRight });
    check('1440: no horizontal document overflow', await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth));
    await page.screenshot({ path: path.join(OUT, '1440-leaders.png') });
    const idx = await page.locator('.leader-index').boundingBox();
    if (idx) await page.screenshot({ path: path.join(OUT, '1440-leaders-index.png'), clip: { x: idx.x, y: idx.y, width: idx.width, height: Math.min(idx.height, 500) } });
    await ctx.close();
  }

  // ---------- A2. Desktop 1440 leader list @2x closeup ----------
  {
    const ctx = await browser.newContext({ viewport: { width: 1440, height: 1000 }, deviceScaleFactor: 2 });
    const page = await ctx.newPage();
    await page.goto(`${BASE}/?token=demo-token&onboarded=1#/leaders`, { waitUntil: 'networkidle' });
    await page.waitForSelector('.leader-index .leader-row');
    await page.waitForTimeout(300);
    const idx = await page.locator('.leader-index').boundingBox();
    if (idx) await page.screenshot({ path: path.join(OUT, '1440-leaders-index@2x.png'), clip: { x: idx.x, y: idx.y, width: idx.width, height: 400 } });
    await ctx.close();
  }

  // ---------- B. Mobile 390 leader list ----------
  {
    const ctx = await browser.newContext({ viewport: { width: 390, height: 844 }, deviceScaleFactor: 2 });
    const page = await ctx.newPage();
    page.on('pageerror', (e) => errors.push('mobile: ' + e));
    await page.goto(`${BASE}/?token=demo-token&onboarded=1#/leaders`, { waitUntil: 'networkidle' });
    await page.waitForSelector('.leader-row');
    await page.waitForTimeout(350);
    const rows = await leaderRows(page);
    const all = await classifyAll(page);
    fs.writeFileSync(path.join(OUT, 'leader-rows-390.json'), JSON.stringify({ rows, allImgs: all }, null, 2));
    console.log('--- 390 rows summary ---');
    console.log(JSON.stringify(summarizeRows(rows), null, 2));
    check('390: 5 leader rows', rows.length === 5, rows.length);
    check('390: all five list avatars distinct', new Set(rows.map((r) => r.avatarSrc)).size === 5);
    check('390: secretary avatar is dedicated asset', (rows[0].avatarSrc || '').includes('5a6ea8'));
    check('390: no leader uses secretary avatar', rows.slice(1).every((r) => !(r.avatarSrc || '').includes('5a6ea8')));
    check('390: idle/working/meeting icons distinct & no labels', new Set(rows.map((r) => r.statusIcon)).size === 3 && rows.every((r) => r.presenceText === ''), rows.map((r) => r.statusIcon));
    check('390: presence wrappers aria-hidden', rows.every((r) => r.wrapAriaHidden === 'true' && r.svgAriaHidden === 'true'));
    check('390: no horizontal document overflow', await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth), await page.evaluate(() => ({ sw: document.documentElement.scrollWidth, iw: window.innerWidth })));
    const maxRight = Math.max(...rows.map((r) => r.wrapBox.right));
    const rowRight = Math.max(...rows.map((r) => r.rowBox.x + r.rowBox.w));
    check('390: status icons stay inside row width', maxRight <= rowRight + 1, { maxRight, rowRight });
    await page.screenshot({ path: path.join(OUT, '390-leaders.png') });
    await ctx.close();
  }

  // ---------- C. Stopped state (secretary stopped via settings) ----------
  {
    const ctx = await browser.newContext({ viewport: { width: 1440, height: 1000 }, deviceScaleFactor: 1 });
    const page = await ctx.newPage();
    await page.goto(`${BASE}/?token=demo-token&onboarded=1#/settings/secretary`, { waitUntil: 'networkidle' });
    await page.waitForSelector('.secretary-identity-avatar img');
    await page.waitForTimeout(250);
    const settingsImgs = await classifyAll(page);
    const identity = settingsImgs.filter((i) => i.ctx.includes('secretary-identity'));
    check('settings: identity avatar is dedicated secretary asset', identity.length === 1 && identity[0].key === 'secretary', identity);
    await page.screenshot({ path: path.join(OUT, '1440-settings-secretary.png') });
    await page.getByRole('button', { name: '停止秘书' }).click();
    await page.waitForTimeout(250);
    check('stopped: settings shows 已停止', (await page.locator('.secretary-identity').innerText()).includes('已停止'));
    await page.goto(`${BASE}/?token=demo-token&onboarded=1#/leaders`);
    await page.waitForSelector('.leader-index .leader-row');
    await page.waitForTimeout(300);
    const rows = await leaderRows(page);
    check('stopped: secretary row data-presence = stopped', rows[0].presence === 'stopped', rows[0]);
    check('stopped: secretary row icon = status-stopped', rows[0].statusIcon === 'status-stopped', rows[0].statusIcon);
    check('stopped: secretary row title = 状态：已停止', rows[0].title === '状态：已停止', rows[0].title);
    check('stopped: stopped row visible text has no label', !/stopped|停止/i.test(rows[0].visibleText), rows[0].visibleText);
    check('stopped: stopped icon colour is muted', rows[0].color === 'rgb(110, 106, 98)', rows[0].color);
    await page.screenshot({ path: path.join(OUT, '1440-leaders-stopped.png') });
    const idx = await page.locator('.leader-index').boundingBox();
    if (idx) await page.screenshot({ path: path.join(OUT, '1440-leaders-stopped-index.png'), clip: { x: idx.x, y: idx.y, width: idx.width, height: 260 } });
    await ctx.close();
  }

  // ---------- D. Boss room, messages, typing, site panel ----------
  {
    const ctx = await browser.newContext({ viewport: { width: 1440, height: 1000 }, deviceScaleFactor: 1 });
    const page = await ctx.newPage();
    page.on('pageerror', (e) => errors.push('boss: ' + e));
    await page.goto(`${BASE}/?token=demo-token&onboarded=1#/secretary`, { waitUntil: 'networkidle' });
    await page.waitForSelector('.boss-room-avatar img.avatar-img');
    await page.waitForTimeout(300);
    const header = await page.evaluate(() => {
      const img = document.querySelector('.boss-room-avatar img.avatar-img');
      return { src: img?.getAttribute('src'), w: img ? Math.round(img.getBoundingClientRect().width) : null, title: img?.parentElement?.getAttribute('title') };
    });
    check('boss room header: dedicated secretary avatar', (header.src || '').includes('5a6ea8'), header);
    const before = await classifyAll(page);
    fs.writeFileSync(path.join(OUT, 'boss-room-imgs.json'), JSON.stringify(before, null, 2));
    const msgImgs = before.filter((i) => i.ctx.includes('msg ') || i.ctx.includes('msg boss') || i.ctx.includes('msg secretary') || i.cls.includes('msg-avatar'));
    console.log('--- boss room imgs before send ---');
    console.log(JSON.stringify(before, null, 2));
    check('boss room: secretary message avatars use dedicated asset', before.filter((i) => i.ctx.includes('secretary')).length > 0 && before.filter((i) => i.ctx.includes('secretary')).every((i) => i.key === 'secretary'), before.filter((i) => i.ctx.includes('secretary')).map((i) => i.key));
    check('boss room: boss message avatar is not secretary asset', before.filter((i) => i.ctx.startsWith('msg ui-message boss')).length === 1 && before.filter((i) => i.ctx.startsWith('msg ui-message boss')).every((i) => i.key !== 'secretary'), before.filter((i) => i.ctx.startsWith('msg ui-message boss')).map((i) => i.key));
    await page.screenshot({ path: path.join(OUT, '1440-boss-room.png') });

    // typing avatar
    await page.locator('.boss-room .composer-editor').click();
    await page.locator('.boss-room .composer-editor').fill('现在有哪些 leader 在忙？');
    await page.locator('.boss-room .composer-send').click();
    await page.waitForSelector('.secretary-typing', { timeout: 2000 });
    const typing = await page.evaluate(() => {
      const img = document.querySelector('.secretary-typing img.avatar-img');
      return { src: img?.getAttribute('src'), hidden: document.querySelector('.secretary-typing')?.getAttribute('aria-live') };
    });
    check('boss room typing: dedicated secretary avatar', (typing.src || '').includes('5a6ea8'), typing);
    await page.screenshot({ path: path.join(OUT, '1440-boss-room-typing.png') });
    await page.waitForTimeout(900);

    // site panel
    await page.locator('.site-trigger').click();
    await page.waitForSelector('.site-panel');
    await page.waitForTimeout(200);
    const site = await page.evaluate(() => [...document.querySelectorAll('.site-panel .site-row')].map((row) => {
      const img = row.querySelector('img.avatar-img');
      const decoded = decodeURIComponent(img?.getAttribute('src') || '');
      return { role: row.className, name: row.querySelector('b')?.textContent, secretaryAsset: decoded.includes('#5a6ea8'), w: img ? Math.round(img.getBoundingClientRect().width) : null };
    }));
    console.log('--- site panel rows ---'); console.log(JSON.stringify(site, null, 2));
    check('site panel: secretary row uses dedicated avatar', site.some((r) => r.role.includes('site-row--secretary') && r.secretaryAsset), site);
    check('site panel: no leader uses secretary avatar', site.filter((r) => r.role.includes('site-row--leader')).every((r) => !r.secretaryAsset), site);
    await page.screenshot({ path: path.join(OUT, '1440-site-panel.png') });
    await page.keyboard.press('Escape');
    await ctx.close();
  }

  // ---------- E. Meeting room (secretary messages) ----------
  {
    const ctx = await browser.newContext({ viewport: { width: 1440, height: 1000 }, deviceScaleFactor: 1 });
    const page = await ctx.newPage();
    await page.goto(`${BASE}/?token=demo-token&onboarded=1#/meetings/mtg-3`, { waitUntil: 'networkidle' });
    await page.waitForSelector('.msg');
    await page.waitForTimeout(300);
    const imgs = await classifyAll(page);
    console.log('--- meeting imgs ---'); console.log(JSON.stringify(imgs, null, 2));
    const sec = imgs.filter((i) => i.ctx.includes('secretary'));
    check('meeting: secretary messages use dedicated avatar', sec.length > 0 && sec.every((i) => i.key === 'secretary'), sec.map((i) => i.key));
    check('meeting: no leader uses secretary avatar', imgs.filter((i) => i.ctx.includes('msg leader')).every((i) => i.key !== 'secretary'), imgs.map((i) => i.key));
    await page.screenshot({ path: path.join(OUT, '1440-meeting-secretary.png') });
    await ctx.close();
  }

  // ---------- F. Onboarding step 06 preview ----------
  {
    const ctx = await browser.newContext({ viewport: { width: 1440, height: 1000 }, deviceScaleFactor: 1 });
    const page = await ctx.newPage();
    page.on('pageerror', (e) => errors.push('onboarding: ' + e));
    await page.goto(`${BASE}/?token=demo-token`, { waitUntil: 'networkidle' });
    await page.waitForSelector('.ob-foot');
    for (let i = 0; i < 4; i++) {
      await page.getByRole('button', { name: '下一步' }).click();
      await page.waitForTimeout(150);
    }
    await page.getByRole('button', { name: '继续' }).click();
    await page.waitForSelector('.ob-secretary-plate');
    await page.waitForTimeout(300);
    const preview = await page.evaluate(() => {
      const img = document.querySelector('.ob-secretary-plate .ob-preview-agent img.avatar-img');
      const span = img?.closest('.avatar');
      return {
        src: img?.getAttribute('src'),
        w: img ? Math.round(img.getBoundingClientRect().width) : null,
        h: img ? Math.round(img.getBoundingClientRect().height) : null,
        title: span?.getAttribute('title'),
        spanW: span ? Math.round(span.getBoundingClientRect().width) : null,
        spanH: span ? Math.round(span.getBoundingClientRect().height) : null,
        placeholderInitial: !!document.querySelector('.ob-secretary-plate .ob-preview-agent > .avatar:not(.ui-avatar)'),
        name: document.querySelector('.ob-secretary-plate .ob-preview-agent b')?.textContent,
      };
    });
    console.log('--- onboarding preview ---', preview);
    check('onboarding: secretary preview is the dedicated Avatar asset', (preview.src || '').includes('5a6ea8'), preview);
    check('onboarding: preview avatar keeps 38px size', preview.spanW === 38 && preview.spanH === 38 && preview.w === 36, { wrap: [preview.spanW, preview.spanH], img: [preview.w, preview.h] });
    check('onboarding: old "S" placeholder replaced', preview.placeholderInitial === false);
    await page.screenshot({ path: path.join(OUT, '1440-onboarding-secretary.png') });
    await ctx.close();
  }

  // ---------- G. Dark mode leader list ----------
  {
    const ctx = await browser.newContext({ viewport: { width: 1440, height: 1000 }, deviceScaleFactor: 1 });
    const page = await ctx.newPage();
    await page.goto(`${BASE}/?token=demo-token&onboarded=1#/leaders`, { waitUntil: 'networkidle' });
    await page.waitForSelector('.leader-index .leader-row');
    await page.waitForTimeout(350);
    await page.locator('button[title="切换主题"]').click();
    await page.waitForFunction(() => document.documentElement.dataset.theme === 'dark');
    await page.waitForTimeout(250);
    const rows = await leaderRows(page);
    const theme = await page.evaluate(() => document.documentElement.dataset.theme);
    console.log('--- dark rows ---', JSON.stringify(summarizeRows(rows), null, 2));
    check('dark: theme applied', theme === 'dark', theme);
    check('dark: idle/working/meeting colours distinct', new Set(rows.map((r) => r.color)).size === 3, rows.map((r) => r.color));
    check('dark: token colours differ from light (theme applied)', rows[0].color === 'rgb(127, 189, 160)', rows[0].color);
    check('dark: secretary avatar still dedicated', (rows[0].avatarSrc || '').includes('5a6ea8'));
    await page.screenshot({ path: path.join(OUT, '1440-leaders-dark.png') });
    await ctx.close();
  }

  fs.writeFileSync(path.join(OUT, 'audit-report.json'), JSON.stringify({ checks, errors }, null, 2));
  console.log('\n==== SUMMARY ====');
  console.log(`${checks.filter((c) => c.ok).length}/${checks.length} checks passed`);
  if (checks.some((c) => !c.ok)) console.log('FAILED:', checks.filter((c) => !c.ok).map((c) => c.name));
  console.log('page errors:', errors.length ? errors : 'none');
  await browser.close();
})().catch((e) => { console.error(e); process.exit(1); });
