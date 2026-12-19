/**
 * The sidebar capture form, as the panel mounts it: the real Sidebar and
 * CaptureForm over a fake source and fake worker services. The form draws
 * no Related section of its own (Related shows only inside the open
 * Captured before banner) and asks no related read for its draft.
 */
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { fakeSource, type FakeData } from '../data/testing/fake-source';
import type { KnowledgeSource } from '../data/source';
import type { Capture } from '../models/captures';
import type { Page } from '../page';
import type { CaptureRequest } from '../services/contracts';
import { installDomShims } from '../ui/testing/dom';
import { memoryRouteStore, memorySwitcherStore } from '../worker/testing/navigator';
import type { RelatedAnswer, RelatedRow } from './related';

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
installDomShims();

jest.mock('../settings', () => ({
  BUILD: { mode: 'production', badge: '', serverUrl: 'https://ctxt.example.test' },
}));

import { CaptureForm, type FormServices } from '../entrypoints/sidepanel/capture/CaptureForm';
import { Sidebar } from '../entrypoints/sidepanel/Sidebar';
import { createFormDraft } from './related-draft';

const PAGE: Page = { tabId: 5, title: 'A post', url: 'https://example.com/post', captureUrl: 'https://example.com/post' };
const PROFILES = [
  { slug: 'personal', description: '', tags: [], default: true },
  { slug: 'work', description: '', tags: [], default: false },
];

const row = (objectId: string, reason: RelatedRow['reason'], extra: Partial<RelatedRow> = {}): RelatedRow => ({
  objectId,
  title: `Title ${objectId}`,
  type: 'article',
  createdAt: '2026-11-02T09:00:00Z',
  reason,
  stance: null,
  ...extra,
});

const ok = (rows: RelatedRow[], extra: Partial<Extract<RelatedAnswer, { status: 'ok' }>> = {}): RelatedAnswer => ({
  status: 'ok',
  rows,
  seenBefore: null,
  embedding: 'none',
  draftSent: false,
  ...extra,
});

/** The page the form shows. */
function pageControl(page: Page = PAGE) {
  return { activePage: async () => page, watchActivePage: () => () => undefined };
}

function setup(data: FakeData = {}, related?: KnowledgeSource['related'], pages = pageControl()) {
  const requests: CaptureRequest[] = [];
  const services: FormServices = {
    clipAccess: { request: async () => true },
    capture: {
      request: async (r) => {
        requests.push(r);
        return { captureId: 'c1' };
      },
      submit: async () => undefined,
      pick: async () => ({ selector: 'main', url: 'https://example.com/post', title: '', preview: '', label: 'main' }),
      stopPick: async () => undefined,
      list: async () => [] as Capture[],
      selection: async () => ({ text: 'quoted', length: 6 }),
    },
    lookups: { turnOn: async () => true },
    activePage: pages.activePage,
    watchActivePage: pages.watchActivePage,
    preview: { hold: () => undefined, release: () => undefined },
    suggest: { draft: async () => null, prefix: async () => null },
    // The stance defaults come from the worker's settings view.
    settings: {
      get: async () => ({
        defaultStance: { status: 'ok' as const, value: null },
        defaultHighlightStance: { status: 'ok' as const, value: 'neutral' as const },
      }),
    },
    watchSettings: () => () => undefined,
  };
  const source = fakeSource({ profiles: PROFILES, connection: 'connected', ...data });
  if (related) source.related = related;
  const draft = createFormDraft();
  render(
    <Sidebar
      source={source}
      routes={memoryRouteStore()}
      switcher={memorySwitcherStore()}
      windowId={3}
      options={(close) => <><button type="button" onClick={close}>Back</button><p>options view</p></>}
      home={<CaptureForm services={services} draft={draft} />}
    />,
  );
  const relatedCalls = () => source.calls.filter((c) => c.startsWith('related '));
  return { requests, source, relatedCalls };
}

async function ready() {
  await screen.findByText('A post');
  await waitFor(() => expect(screen.getByRole('button', { name: /^Saving to / })).toBeTruthy());
}

describe('the form draws no Related section of its own', () => {
  it('with related rows on offer: no Related section, no related list, and no related read for the draft', async () => {
    const w = setup({ related: ok([row('a1', 'same_source'), row('m1', 'shared_mention')]) });
    await ready();
    fireEvent.change(screen.getByRole('combobox', { name: 'Hints' }), { target: { value: '@person.ada ' } });
    fireEvent.change(screen.getByLabelText(/^Note \(optional/), { target: { value: 'orbits' } });
    await screen.findByRole('radiogroup', { name: /^Stance/ });
    expect(screen.queryByRole('region', { name: 'Related' })).toBeNull();
    expect(screen.queryByRole('list', { name: 'Related captures' })).toBeNull();
    expect(screen.queryByText('Related')).toBeNull();
    expect(w.relatedCalls()).toEqual([]);
  });

  it('options in the panel replace the form; back, the draft is kept', async () => {
    setup({ connection: 'unreachable' });
    await screen.findByText('A post');
    fireEvent.change(screen.getByRole('combobox', { name: 'Hints' }), { target: { value: '#go' } });
    fireEvent.change(screen.getByLabelText(/^Note \(optional/), { target: { value: 'half a thought' } });
    fireEvent.click(await screen.findByRole('button', { name: 'Open settings' }));
    expect(screen.getByText('options view')).toBeTruthy();
    expect(screen.queryByLabelText(/^Note \(optional/)).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: 'Back' }));
    expect(((await screen.findByLabelText(/^Note \(optional/)) as HTMLTextAreaElement).value).toBe('half a thought');
    expect((screen.getByRole('combobox', { name: 'Hints' }) as HTMLInputElement).value).toBe('#go');
  });
});
