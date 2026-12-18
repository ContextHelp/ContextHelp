import type { Page } from '@playwright/test';
import { ARTICLE_TITLE, GRANTED_TIMEOUT_MS, captureGrants, clipPage, configure, expect, openPanel, startSite, test as base } from './fixtures';
import type { Server } from './dpkms';
import { savePage, settingsPage } from './settings';

// What a page capture carries to the server under each redaction preset,
// read at the proxy in front of dpkms. These tests state the requirement;
// a test named `known gap:` is one Strict does not meet: no reliable rule
// exists for it, and Strict does not promise it. It is marked as an
// expected failure (`test.fail()`), never skipped: it passes while the gap
// is open and turns red the day the gap closes. Then drop `test.fail()`
// so it guards the rule from then on.

const EMAIL = 'ada.lovelace@example.com';
const PHONE_US = '(415) 555-0132';
const PHONE_E164 = '+442071838750';
const IPV4 = '203.0.113.42';
const IPV6_FULL = '2001:0db8:85a3:0000:0000:8a2e:0370:7334';
const IPV6_SHORT = '2001:db8::8a2e:370:7334';
const POSTAL = '1600 Amphitheatre Parkway, Mountain View, CA 94043';
const AWS_KEY = 'AKIAIOSFODNN7EXAMPLE';
const CARD = '4111 1111 1111 1111';

const ARTICLE = `<!doctype html><html lang="en"><head><meta charset="utf-8"><title>${ARTICLE_TITLE}</title></head>
<body><article><h1>${ARTICLE_TITLE}</h1>
<p>Apples grow on trees. Write to ${EMAIL} or call ${PHONE_US} or ${PHONE_E164} for orchard visits.</p>
<p>The orchard server answers on ${IPV4} and on ${IPV6_FULL} and also on ${IPV6_SHORT} for the inventory.</p>
<p>Visit the orchard office at ${POSTAL} during opening hours.</p>
<p>The old inventory key was ${AWS_KEY} and the old card was ${CARD} before they were replaced.</p>
<p>A last paragraph, so readability finds an article body worth keeping.</p></article></body></html>`;

const test = base.extend({
  site: async ({}, use) => {
    const { site, close } = await startSite({
      pages: { '/article': ARTICLE, '/other': '<!doctype html><html><body><p>Elsewhere.</p></body></html>' },
    });
    try {
      await use(site);
    } finally {
      await close();
    }
  },
});

test.use({ exoGrants: captureGrants('tabs', 'scripting') });
test.describe.configure({ timeout: GRANTED_TIMEOUT_MS });

type Preset = 'Default' | 'Strict' | 'Minimal' | 'Off';

/** Choose `preset` on the Privacy page and save, as a user does. */
async function choosePreset(extension: { context: { newPage(): Promise<Page> }; getURL(p: string): string }, preset: Preset) {
  const options = await extension.context.newPage();
  await options.goto(extension.getURL('options.html'));
  await settingsPage(options, 'Privacy');
  await options.getByRole('radiogroup', { name: 'Redact before sending' }).getByRole('radio', { name: preset }).click();
  await savePage(options);
  await options.close();
}

/** The `content` of the one page capture the server received. */
async function clippedContent(server: Server): Promise<string> {
  await expect.poll(() => server.proxy.count('POST', '/api/v1/capture/page')).toBe(1);
  const [post] = server.proxy.requests('POST', '/api/v1/capture/page');
  return (JSON.parse(post.body) as { content: string }).content;
}

test('Strict: email, phone numbers and IP addresses in page text reach the server replaced', async ({ extension, server, site, page }) => {
  await configure(extension, server, { lookups: false });
  await choosePreset(extension, 'Strict');
  await page.goto(site.article);
  await clipPage(await openPanel(extension, page));

  const content = await clippedContent(server);
  for (const typed of [EMAIL, PHONE_US, PHONE_E164, IPV4, IPV6_FULL, IPV6_SHORT]) expect.soft(content).not.toContain(typed);
  expect.soft(content).toContain('Write to <EMAIL> or call <PHONE> or <PHONE> for');
  // A compressed IPv6 address goes whole, the groups after :: included.
  expect.soft(content).toContain('answers on <IP> and on <IP> and also on <IP> for');
  // Strict keeps every secret rule of Default.
  expect.soft(content).not.toContain(AWS_KEY);
  expect.soft(content).not.toContain(CARD);
});

test('known gap: Strict: a postal address in page text reaches the server in clear (no rule for it)', async ({
  extension,
  server,
  site,
  page,
}) => {
  test.fail(true, 'no rule for a postal address: drop this line once Strict replaces it');
  await configure(extension, server, { lookups: false });
  await choosePreset(extension, 'Strict');
  await page.goto(site.article);
  await clipPage(await openPanel(extension, page));

  const content = await clippedContent(server);
  expect(content).not.toContain(POSTAL);
});

test('Default: secrets in page text are replaced, personal data leaves as written', async ({ extension, server, site, page }) => {
  await configure(extension, server, { lookups: false });
  // Default is the preset a fresh install has: nothing to choose or save.
  await page.goto(site.article);
  await clipPage(await openPanel(extension, page));

  const content = await clippedContent(server);
  expect.soft(content).toContain('The old inventory key was [AWS_ACCESS_KEY_REDACTED] and the old card was [CC_REDACTED] before');
  for (const typed of [EMAIL, PHONE_US, PHONE_E164, IPV4]) expect.soft(content).toContain(typed);
});

test('Off: page text reaches the server as written, secrets included', async ({ extension, server, site, page }) => {
  await configure(extension, server, { lookups: false });
  await choosePreset(extension, 'Off');
  await page.goto(site.article);
  await clipPage(await openPanel(extension, page));

  const content = await clippedContent(server);
  for (const typed of [AWS_KEY, CARD, EMAIL, PHONE_US, IPV4]) expect.soft(content).toContain(typed);
});
