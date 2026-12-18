/** @jest-environment node */
/**
 * What leaves the extension under each redaction preset, read from the
 * request bodies the API client posts. Real pieces end to end: the guarded
 * settings stores (in memory), the settings service, the capture and inbox
 * workers, the job registry with its daily limit, and the API client
 * against a fake server that records every body it is sent.
 *
 * These tests state the requirement. A case named `known gap:` is one
 * Strict does not meet: no reliable rule exists for it, and Strict does
 * not promise it. It runs as an expected failure (`it.failing`), never
 * skipped: it passes while the gap is open, and turns red the day the gap
 * closes. Then make it a plain `it` (drop the sample from KNOWN_GAP, or
 * `.failing` from the case) so it guards the rule from then on.
 */
import { createFakeAlarms, createFakeClock, createMemoryStorageAdapter } from '@exo/testing';
import type { ExtractResult } from '../content/protocol';
import { createCaptureJobs } from '../jobs/registry';
import { ElementNotSendable, SERVER_CHANGED, createCaptureStore } from '../models/captures';
import { SETTINGS_DEFAULTS } from '../models/settings';
import type { RedactPreset } from '../redact/presets';
import { NO_TOKEN, type BoundToken, type PickedProfile } from '../server-change';
import type { CaptureMeta } from '../services/contracts';
import { serverConnection, type ApiServiceDeps } from './api';
import { createAutoResend, storedCutoff } from './auto-resend';
import { CaptureWorker, readCaptureSettings } from './capture';
import { InboxWorker } from './inbox';
import { SettingsService, type Store } from './settings';
import { createSettingsStores, seedSettings } from './settings-store';
import { seededCaptureCounter } from './testing/day-counter';
import { controllableAdapter } from './testing/storage';

const A = 'https://a.example';
const B = 'https://b.example';
const PAGE_URL = 'https://news.example/contact';
const HOUR = 3_600_000;

/** One piece of personal data: how it is typed, and what Strict must send instead. */
interface Sample {
  name: string;
  typed: string;
  /** The rule's label; null where no label is specified (the value must just not leave). */
  label: string | null;
  /** Pieces of `typed` that must not leave either, where a partial replacement could keep them. */
  parts?: readonly string[];
}

const EMAIL: Sample = { name: 'email', typed: 'ada.lovelace@example.com', label: '<EMAIL>' };
const PHONE_US: Sample = { name: 'US phone number', typed: '(415) 555-0132', label: '<PHONE>' };
const PHONE_E164: Sample = { name: 'E.164 phone number', typed: '+442071838750', label: '<PHONE>' };
const IPV4: Sample = { name: 'IPv4 address', typed: '203.0.113.42', label: '<IP>' };
const IPV6_FULL: Sample = { name: 'IPv6 address, full form', typed: '2001:0db8:85a3:0000:0000:8a2e:0370:7334', label: '<IP>' };
const IPV6_SHORT: Sample = { name: 'IPv6 address, compressed with groups after ::', typed: '2001:db8::8a2e:370:7334', label: '<IP>', parts: ['8a2e:370:7334'] };
const POSTAL: Sample = { name: 'postal address', typed: '1600 Amphitheatre Parkway, Mountain View, CA 94043', label: null };

const PERSONAL: readonly Sample[] = [EMAIL, PHONE_US, PHONE_E164, IPV4, IPV6_FULL, IPV6_SHORT, POSTAL];

/**
 * Personal data Strict does not replace: a known gap, run as an expected
 * failure. No reliable rule exists for a postal address, so Strict
 * promises emails, phone numbers and IP addresses only.
 */
const KNOWN_GAP = new Map<Sample, string>([[POSTAL, 'no rule for it']]);
const COVERED = PERSONAL.filter((x) => !KNOWN_GAP.has(x));

/** Secrets every preset but Minimal and Off redacts, and their labels. */
const SECRETS: readonly Sample[] = [
  { name: 'AWS access key', typed: 'AKIAIOSFODNN7EXAMPLE', label: '[AWS_ACCESS_KEY_REDACTED]' },
  { name: 'GitHub token', typed: 'ghp_0123456789abcdefghijABCDEFGHIJ012345', label: '[GITHUB_PAT_REDACTED]' }, // gitleaks:allow test vector, not a real token
  { name: 'OpenAI key', typed: 'sk-abcdefghijklmnopqrstuvwx', label: '[OPENAI_KEY_REDACTED]' },
  { name: 'bearer token', typed: 'Bearer abcdefghijklmnopqrstuvwxyz012345', label: 'Bearer [TOKEN_REDACTED]' },
  { name: 'password value', typed: 'password: hunter2hunter2', label: 'password: [PASSWORD_REDACTED]' },
  { name: 'card number', typed: '4111 1111 1111 1111', label: '[CC_REDACTED]' },
  { name: 'US social security number', typed: '123-45-6789', label: '[SSN_REDACTED]' },
];

/** Each sample on its own line between fixed words, so a partial replacement shows. */
const lines = (samples: readonly Sample[]) => samples.map((s) => `[${s.name}] ${s.typed} ;`).join('\n');
const PERSONAL_TEXT = lines(PERSONAL);
const SECRET_TEXT = lines(SECRETS);

/** The line of `s` as it must leave: its label, or anything but the typed value. */
function expectRedacted(text: string, s: Sample): void {
  if (s.label !== null) expect(text).toContain(`[${s.name}] ${s.label} ;`);
  expect(text).not.toContain(s.typed);
}

function expectVerbatim(text: string, s: Sample): void {
  expect(text).toContain(`[${s.name}] ${s.typed} ;`);
}

function memoryStore<T>(initial: T): Store<T> & { value: T } {
  const s = {
    value: initial,
    ready: Promise.resolve(),
    get: () => s.value,
    set: async (v: T) => void (s.value = v),
  };
  return s;
}

interface Sent {
  url: string;
  body: Record<string, unknown>;
}

async function world(preset: RedactPreset, redactCustom: string[] = []) {
  const clock = createFakeClock({ start: 1_000_000 });
  const settingsDb = controllableAdapter();
  const set = createSettingsStores({ adapter: settingsDb.adapter });
  await seedSettings(set, { ...SETTINGS_DEFAULTS, domainAllow: [], domainDeny: [], redactCustom, redactPreset: preset, instanceName: 'x', serverUrl: A });
  const token = memoryStore<BoundToken>(NO_TOKEN);
  const activeProfile = memoryStore<PickedProfile | null>(null);
  const settings = new SettingsService({ settings: set, token, activeProfile });
  const sent: Sent[] = [];
  const server = { down: false };
  const fetchImpl = (async (url: string, init: RequestInit) => {
    sent.push({ url, body: JSON.parse(String(init.body)) as Record<string, unknown> });
    if (server.down) {
      const text = JSON.stringify({ error: { code: 'UNAVAILABLE', message: 'down' } });
      return { status: 503, ok: false, headers: new Headers(), text: async () => text } as Response;
    }
    const text = JSON.stringify({ job_id: `job-${sent.length}`, id: `obj-${sent.length}` });
    return { status: 202, ok: true, headers: new Headers(), text: async () => text } as Response;
  }) as unknown as typeof fetch;
  const s = set.stores;
  const rules = { domainAllow: s.domainAllow, domainDeny: s.domainDeny, redactPreset: s.redactPreset, redactCustom: s.redactCustom };
  const apiDeps: ApiServiceDeps = { serverUrl: s.serverUrl, token, fetchImpl, rules };
  const adapter = createMemoryStorageAdapter();
  const captures = createCaptureStore({ adapter, now: clock.now });
  const jobs = createCaptureJobs({
    adapter,
    captures,
    limit: seededCaptureCounter({ adapter, now: clock.now }),
    connect: () => serverConnection(apiDeps),
    alarms: createFakeAlarms(clock),
    now: clock.now,
  });
  // Retry alarms wake the queue, as at the worker's top level.
  jobs.listen();
  const pages = new Map<number, ExtractResult>();
  const tabInfo = { get: async (id: number) => ({ url: pages.get(id)?.url ?? PAGE_URL, incognito: false }) };
  const readSettings = () => readCaptureSettings({ ...s, activeProfile, rules });
  const worker = new CaptureWorker({
    captures,
    jobs,
    tabs: { ensure: async () => undefined },
    tabInfo,
    content: { extract: async (id, kind) => ({ ...pages.get(id)!, kind }), selection: async () => null, stopPick: async () => undefined },
    settings: readSettings,
    server: async () => {
      throw new Error('unused');
    },
    highlightStance: async () => null,
    stanceStyle: async () => 'swatch',
    isOwner: async () => false,
    now: clock.now,
  });
  const inbox = new InboxWorker({ captures, jobs, tabInfo, settings: readSettings });

  return {
    clock,
    stores: s,
    settings,
    captures,
    jobs,
    worker,
    inbox,
    sent,
    server,
    /** Stage what tab 1 shows as `kind`; nothing is sent yet. */
    async stage(page: ExtractResult, meta: CaptureMeta = {}) {
      pages.set(1, page);
      const { captureId } = await worker.request({ kind: page.kind, tabId: 1, meta });
      return captureId;
    },
    /** Send staged captures and wait for every attempt that is due. */
    async send(...ids: string[]) {
      await worker.submit(ids);
      await jobs.settled();
    },
    /** Stage `page` on A, then let a server change to B hold it. Nothing has been sent. */
    async heldAfterMove(page: ExtractResult, meta: CaptureMeta = {}) {
      const id = await this.stage(page, meta);
      await settings.update({ serverUrl: B });
      await this.send(id);
      expect((await captures.get(id))!).toMatchObject({ state: 'held', error: SERVER_CHANGED });
      expect(sent).toEqual([]);
      return id;
    },
  };
}

type World = Awaited<ReturnType<typeof world>>;

const pageOf = (content: string): ExtractResult => ({ kind: 'page', url: PAGE_URL, title: 'Contact', content });
const selectionOf = (selection: string): ExtractResult => ({ kind: 'selection', url: PAGE_URL, title: 'Contact', selection });
const elementOf = (content: string, selector = 'main > section:nth-of-type(2)'): ExtractResult => ({
  kind: 'element',
  url: PAGE_URL,
  title: 'Contact',
  content,
  selector,
});

/** The one body sent, as one string: every field that leaves, URLs included. */
function onlyBody(w: World): string {
  expect(w.sent).toHaveLength(1);
  return JSON.stringify(w.sent[0].body);
}

/** Text the user or page wrote, per field of a sent body (JSON-decoded, so labels compare as typed). */
function textFields(body: Record<string, unknown>): Record<string, string> {
  const out: Record<string, string> = {};
  for (const k of ['content', 'selection', 'note', 'inbox_note', 'title']) if (typeof body[k] === 'string') out[k] = body[k] as string;
  if (Array.isArray(body.hints)) out.hints = (body.hints as string[]).join('\n');
  if (Array.isArray(body.elements)) {
    const els = body.elements as Array<Record<string, unknown>>;
    out['elements.content'] = els.map((e) => String(e.content ?? '')).join('\n');
  }
  return out;
}

/**
 * Each outbound surface under Strict: the captured text and the note both
 * carry every sample. `field` names where the captured text goes.
 */
const SURFACES: ReadonlyArray<{ name: string; field: string; send: (w: World) => Promise<void> }> = [
  {
    name: 'page capture',
    field: 'content',
    send: async (w) => w.send(await w.stage(pageOf(PERSONAL_TEXT), { note: PERSONAL_TEXT, hints: [PERSONAL_TEXT] })),
  },
  {
    name: 'selection capture',
    field: 'selection',
    send: async (w) => w.send(await w.stage(selectionOf(PERSONAL_TEXT), { note: PERSONAL_TEXT })),
  },
  {
    name: 'element capture',
    field: 'elements.content',
    send: async (w) => w.send(await w.stage(elementOf(PERSONAL_TEXT), { note: PERSONAL_TEXT })),
  },
  {
    name: 'note to inbox',
    field: 'content',
    send: async (w) => {
      await w.inbox.send({ tabId: 1, content: PERSONAL_TEXT, note: PERSONAL_TEXT, hints: [PERSONAL_TEXT] });
      await w.jobs.settled();
    },
  },
];

const caseName = (s: Sample, what: string) => (KNOWN_GAP.has(s) ? `known gap: ${what} (${KNOWN_GAP.get(s)})` : what);

/**
 * One case per sample: a plain test for a covered one, an expected failure
 * (`it.failing`) for a known gap, so the gap's case turns red once Strict
 * replaces it.
 */
const eachSample = (samples: readonly Sample[], what: (s: Sample) => string, check: (s: Sample) => void) => {
  for (const s of samples) (KNOWN_GAP.has(s) ? it.failing : it)(caseName(s, what(s)), () => check(s));
};

describe.each(SURFACES)('Strict: personal data in a $name is replaced before it leaves', ({ field, send }) => {
  let fields: Record<string, string>;
  let raw: string;

  beforeAll(async () => {
    const w = await world('strict');
    await send(w);
    raw = onlyBody(w);
    fields = textFields(w.sent[0].body);
  });

  it('the captured text and the note are both sent', () => {
    expect(fields[field]).toBeDefined();
    expect(fields.note ?? fields.inbox_note).toBeDefined();
  });

  eachSample(PERSONAL, (s) => `${s.name} in the captured text`, (s) => {
    expectRedacted(fields[field], s);
  });

  eachSample(PERSONAL, (s) => `${s.name} in the note`, (s) => {
    expectRedacted(fields.note ?? fields.inbox_note, s);
  });

  eachSample(PERSONAL, (s) => `${s.name} nowhere in the body`, (s) => {
    for (const piece of [s.typed, ...(s.parts ?? [])]) expect(raw).not.toContain(piece);
  });
});

describe('Strict: the element path, selector and attribute values', () => {
  /** A selector as the picker builds it: tag names and positions only, so no page value is in it. */
  const SELECTOR = 'main > section:nth-of-type(2) > a:nth-of-type(3)';
  /**
   * A selector built from an element's id and classes (CSS-escaped), as an
   * older picker made it. Ids and classes are page data and can carry
   * personal data.
   */
  const PAGE_VALUES = 'section#contact-ada\\.lovelace\\@example\\.com > a.tel-\\+442071838750.host-203\\.0\\.113\\.42';

  let body: Record<string, unknown>;
  let withPageValues: World;
  beforeAll(async () => {
    const w = await world('strict');
    // Element markdown carries link targets: mailto: and tel: attribute values.
    const content = `[write](mailto:${EMAIL.typed}) [call](tel:${PHONE_E164.typed}) [admin](http://${IPV4.typed}/)`;
    await w.send(await w.stage(elementOf(content, SELECTOR)));
    expect(w.sent).toHaveLength(1);
    body = w.sent[0].body;
    withPageValues = await world('strict');
    // Refused as it is staged: nothing is kept to send.
    await expect(withPageValues.stage(elementOf('text', PAGE_VALUES))).rejects.toBeInstanceOf(ElementNotSendable);
    await withPageValues.jobs.settled();
  });

  it('mailto:, tel: and IP link targets in the element text are replaced', () => {
    const [el] = body.elements as Array<{ content: string }>;
    expect(el.content).toBe('[write](mailto:<EMAIL>) [call](tel:<PHONE>) [admin](http://<IP>/)');
  });

  it.each([EMAIL, PHONE_E164, IPV4].map((s) => [`${s.name} in the element selector`, s] as const))('%s', (_n, s) => {
    // A selector holding page values is refused whole: nothing of it leaves.
    expect(JSON.stringify(withPageValues.sent)).not.toContain(s.typed);
  });

  it('a selector of ids and classes is never sent: only tags and positions leave', () => {
    expect(withPageValues.sent).toEqual([]);
    const [el] = body.elements as Array<{ selector: string }>;
    expect(el.selector).toBe(SELECTOR);
  });

  it('under Default the selector leaves as the picker built it', async () => {
    const w = await world('default');
    await w.send(await w.stage(elementOf('text', SELECTOR)));
    const [el] = w.sent[0].body.elements as Array<{ selector: string }>;
    expect(el.selector).toBe(SELECTOR);
  });
});

describe('Strict: the preset in force when a capture is sent applies, not the one it was staged under', () => {
  it('staged under Off, sent under Strict: redacted with Strict', async () => {
    const w = await world('off');
    const id = await w.stage(pageOf(PERSONAL_TEXT), { note: EMAIL.typed });
    await w.settings.update({ redactPreset: 'strict' });
    await w.send(id);
    const f = textFields(w.sent[0].body);
    for (const s of COVERED) expectRedacted(f.content, s);
    expect(f.note).toBe('<EMAIL>');
  });

  it('a queued capture retried after a failed attempt: the retry is redacted with Strict, set in between', async () => {
    const w = await world('off');
    w.server.down = true;
    await w.send(await w.stage(pageOf(PERSONAL_TEXT)));
    expect(w.sent).toHaveLength(1);
    await w.settings.update({ redactPreset: 'strict' });
    w.server.down = false;
    w.sent.length = 0;
    for (let i = 0; i < 3 && w.sent.length === 0; i++) {
      w.clock.advance(HOUR);
      await w.jobs.settled();
    }
    expect(w.sent).toHaveLength(1);
    const f = textFields(w.sent[0].body);
    for (const s of COVERED) expectRedacted(f.content, s);
  });
});

describe('Strict: held captures resent after a server change', () => {
  it('Resend: the body that reaches the new server is redacted with Strict', async () => {
    const w = await world('strict');
    const id = await w.heldAfterMove(pageOf(PERSONAL_TEXT), { note: PERSONAL_TEXT });
    await w.worker.resend(id);
    await w.jobs.settled();
    expect(w.sent).toHaveLength(1);
    expect(w.sent[0].url.startsWith(`${B}/`)).toBe(true);
    const f = textFields(w.sent[0].body);
    for (const s of COVERED) {
      expectRedacted(f.content, s);
      expectRedacted(f.note, s);
    }
  });

  it('Resend: held under Off, Strict set before the resend: redacted with Strict', async () => {
    const w = await world('off');
    const id = await w.heldAfterMove(pageOf(PERSONAL_TEXT), { note: PERSONAL_TEXT });
    await w.settings.update({ redactPreset: 'strict' });
    await w.worker.resend(id);
    await w.jobs.settled();
    const f = textFields(w.sent[0].body);
    for (const s of COVERED) {
      expectRedacted(f.content, s);
      expectRedacted(f.note, s);
    }
  });

  it('review off: the automatic resend is redacted with the preset in force (Strict)', async () => {
    const w = await world('off');
    const id = await w.heldAfterMove(pageOf(PERSONAL_TEXT), { note: PERSONAL_TEXT });
    await w.settings.update({ redactPreset: 'strict', reviewQueued: false });
    const auto = createAutoResend({ reviewQueued: w.stores.reviewQueued, captures: w.captures, resend: (cid) => w.worker.resend(cid), cutoff: storedCutoff(createMemoryStorageAdapter()), now: w.clock.now });
    await auto.run();
    await w.jobs.settled();
    expect((await w.captures.get(id))!.state).not.toBe('held');
    expect(w.sent).toHaveLength(1);
    expect(w.sent[0].url.startsWith(`${B}/`)).toBe(true);
    const f = textFields(w.sent[0].body);
    for (const s of COVERED) {
      expectRedacted(f.content, s);
      expectRedacted(f.note, s);
    }
  });

  // Expected to fail while the postal address gap is open (see KNOWN_GAP).
  it.failing('known gap: review off, the automatic resend carries no postal address', async () => {
    const w = await world('strict');
    await w.heldAfterMove(pageOf(PERSONAL_TEXT));
    await w.settings.update({ reviewQueued: false });
    const auto = createAutoResend({ reviewQueued: w.stores.reviewQueued, captures: w.captures, resend: (cid) => w.worker.resend(cid), cutoff: storedCutoff(createMemoryStorageAdapter()), now: w.clock.now });
    await auto.run();
    await w.jobs.settled();
    expect(onlyBody(w)).not.toContain(POSTAL.typed);
  });
});

describe('Default: every secret, no personal data', () => {
  let f: Record<string, string>;
  beforeAll(async () => {
    const w = await world('default');
    await w.send(await w.stage(pageOf(`${SECRET_TEXT}\n${PERSONAL_TEXT}`), { note: SECRET_TEXT }));
    f = textFields(w.sent[0].body);
  });

  it.each(SECRETS.map((s) => [s.name, s] as const))('%s is replaced in the text and the note', (_n, s) => {
    expectRedacted(f.content, s);
    expectRedacted(f.note, s);
  });

  it.each(PERSONAL.map((s) => [s.name, s] as const))('%s leaves as typed', (_n, s) => {
    expectVerbatim(f.content, s);
  });
});

describe('Default: the exact-text list applies', () => {
  it("the user's exact text leaves as [REDACTED]", async () => {
    const w = await world('default', ['Project Bluebird']);
    await w.send(await w.stage(pageOf('about Project Bluebird ;')));
    expect(textFields(w.sent[0].body).content).toBe('about [REDACTED] ;');
  });
});

describe('Strict: secrets too (Strict redacts every character Default does)', () => {
  it.each(SECRETS.map((s) => [s.name, s] as const))('%s is replaced', async (_n, s) => {
    const w = await world('strict');
    await w.send(await w.stage(pageOf(SECRET_TEXT)));
    expectRedacted(textFields(w.sent[0].body).content, s);
  });
});

describe('Off: nothing is redacted', () => {
  let f: Record<string, string>;
  beforeAll(async () => {
    // The exact-text list applies to every preset but Off.
    const w = await world('off', ['Project Bluebird']);
    await w.send(await w.stage(pageOf(`${SECRET_TEXT}\n${PERSONAL_TEXT}\nabout Project Bluebird ;`), { note: SECRET_TEXT }));
    f = textFields(w.sent[0].body);
  });

  it.each([...SECRETS, ...PERSONAL].map((s) => [s.name, s] as const))('%s leaves as typed', (_n, s) => {
    expectVerbatim(f.content, s);
  });

  it('secrets in the note leave as typed', () => {
    expect(f.note).toBe(SECRET_TEXT);
  });

  it("the user's exact text leaves as typed", () => {
    expect(f.content).toContain('about Project Bluebird ;');
  });
});
