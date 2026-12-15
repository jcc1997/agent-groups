const { chromium } = require('/Users/jinchao.chen/Desktop/agent/agent-group/test/e2e/node_modules/playwright');
(async () => {
  const browser = await chromium.launch();
  const ctx = await browser.newContext({ viewport: { width: 1440, height: 1000 } });
  const page = await ctx.newPage();
  await page.goto('http://127.0.0.1:5199/?token=demo-token&onboarded=1#/leaders', { waitUntil: 'networkidle' });
  await page.waitForSelector('.leader-index .leader-row');
  for (const p of ['idle', 'working', 'meeting']) {
    const n = await page.getByRole('button', { name: new RegExp('\\b' + p + '\\b') }).count();
    console.log('button accessible name contains', p, '=>', n);
  }
  const row = page.locator('.leader-index .leader-row').first();
  if (row.ariaSnapshot) console.log(await row.ariaSnapshot());
  console.log('title:', await row.locator('.leader-presence').getAttribute('title'));
  console.log('icons aria-hidden:', await page.locator('.leader-presence svg[aria-hidden="true"]').count(), '/', await page.locator('.leader-presence svg').count());
  await browser.close();
})();
