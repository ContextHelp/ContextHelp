import { act, fireEvent, render, screen, within } from '@testing-library/react';
import { useState, type ReactElement } from 'react';
import type { Profile } from '../../api/types';
import { classesIn, installDomShims } from '../testing/dom';
import { buildCss, rules } from '../testing/tailwind';
import type { Stance } from '../stance';
import { ratingCss, ratingSheet } from '@exo/rating/styles';
import { mountInShadow } from '../shadow';
import { StanceStyleProvider } from './StancePicker';
import { STANCE_STYLES } from '../stance';
import { MousePointerClick, X } from 'lucide-react';
import {
  Autocomplete,
  ChipInput,
  EmptyState,
  Field,
  FieldHelp,
  FieldLabel,
  IconButton,
  NavCard,
  ObjectRow,
  Select,
  StagedRow,
  SwitchRow,
  ProfileSwitcher,
  RelatedList,
  SearchBox,
  StanceBadge,
  StanceBar,
  StancePicker,
  TagChips,
  describeCounts,
  mergeVariants,
  ariaShortcut,
  type AutocompleteItem,
  type ObjectSummary,
} from './index';

installDomShims();

const OBJ: ObjectSummary = {
  id: 'obj-1',
  title: 'Paper on retrieval',
  type: 'article',
  date: '2026-11-03T10:00:00Z',
  source: 'https://example.com/paper',
  tags: ['ml'],
  stance: 'lean-agree',
  stanceCounts: { agree: 2, disagree: 1 },
  reason: 'same source',
};

const PROFILES: Profile[] = [
  { slug: 'work', description: 'Work', tags: [], default: true },
  { slug: 'research', description: 'Research', tags: [], default: false },
];

/** Every composite with sample data, as a page would mount it. */
const SAMPLES: Array<[name: string, el: () => ReactElement]> = [
  ['StancePicker', () => <StancePicker value="neutral" onChange={() => {}} />],
  ['StancePicker compact', () => <StancePicker value={null} onChange={() => {}} size="compact" />],
  ['StancePicker toolbar', () => <StancePicker value="agree" onChange={() => {}} size="toolbar" />],
  ['StanceBadge', () => <StanceBadge stance="agree" />],
  ['StanceBadge with note', () => <StanceBadge stance="agree" note="Strong evidence in section 3" />],
  ['StanceBar', () => <StanceBar counts={{ agree: 3, neutral: 1 }} />],
  [
    'ProfileSwitcher',
    () => (
      <ProfileSwitcher
        profiles={PROFILES}
        active="work"
        onSelect={() => {}}
        server="ctxt.example.test"
      />
    ),
  ],
  ['ObjectRow', () => <ObjectRow object={OBJ} onOpen={() => {}} />],
  ['RelatedList', () => <RelatedList label="Related" items={[OBJ]} onOpen={() => {}} />],
  ['SearchBox', () => <SearchBox value="q" onChange={() => {}} onSubmit={() => {}} />],
  ['TagChips', () => <TagChips label="Suggested" chips={[{ value: '#ml', state: 'suggested', isNew: true }]} />],
  ['Autocomplete', () => <Autocomplete label="Note" value="" onChange={() => {}} items={[]} onQuery={() => {}} />],
  ['NavCard', () => <NavCard title="Privacy" summary="Page lookups off · redaction default" />],
  ['SwitchRow', () => <SwitchRow title="Review" help="On: they wait." checked onCheckedChange={() => {}} />],
  ['ChipInput', () => <ChipInput label="Domains" values={['example.com']} onChange={() => {}} placeholder="add a domain" />],
  ['Select', () => <Select value="" options={[{ value: '', label: 'Server default' }, { value: 'a', label: 'a' }]} onValueChange={() => {}} />],
  [
    'Field',
    () => (
      <Field>
        <FieldLabel htmlFor="f">Label</FieldLabel>
        <input id="f" />
        <FieldHelp>Help</FieldHelp>
      </Field>
    ),
  ],
  [
    'EmptyState',
    () => (
      <EmptyState icon={MousePointerClick} title="Pick parts of this page" action={<button type="button">Pick</button>} note="Esc cancels.">
        Click an element on the page to stage it.
      </EmptyState>
    ),
  ],
  [
    'StagedRow',
    () => (
      <div role="list">
        <StagedRow index={1} title="figure.chart" preview="Reading pace by chapter" action={<IconButton icon={X} label="Remove" />} />
      </div>
    ),
  ],
];

describe('composites fit any container', () => {
  describe.each([360, 1280])('in a %ipx container', (width) => {
    it.each(SAMPLES)('%s renders', (_, el) => {
      const { container } = render(<div style={{ width }}>{el()}</div>);
      expect(container.firstElementChild!.childElementCount).toBeGreaterThan(0);
    });
  });

  // Layout comes from the container: no viewport breakpoints, no viewport
  // units, no fixed pixel widths. Container queries (@sm:, @lg:) are fine.
  it.each(SAMPLES)('%s uses no viewport-sized classes', (_, el) => {
    const { container } = render(el());
    const bad = classesIn(container).filter((c) =>
      /^(sm|md|lg|xl|2xl):|(^|:)(w|h|min-w|max-w)-(screen|\[\d+(px|vw|vh)\])$/.test(c),
    );
    expect(bad).toEqual([]);
  });
});

describe('EmptyState', () => {
  it('a section named by its heading: icon, title, body, action and note', () => {
    render(
      <EmptyState icon={MousePointerClick} title="Nothing here" action={<button type="button">Start</button>} note="A note.">
        What goes here.
      </EmptyState>,
    );
    const section = screen.getByRole('region', { name: 'Nothing here' });
    expect(within(section).getByRole('heading', { level: 2, name: 'Nothing here' })).toBeTruthy();
    expect(within(section).getByText('What goes here.')).toBeTruthy();
    expect(within(section).getByRole('button', { name: 'Start' })).toBeTruthy();
    expect(within(section).getByText('A note.')).toBeTruthy();
    expect(section.querySelector('svg')!.getAttribute('aria-hidden')).toBe('true');
  });

  it('a level 3 heading when set; no action or note when none given', () => {
    render(
      <EmptyState icon={MousePointerClick} title="Empty" headingLevel={3}>
        Body.
      </EmptyState>,
    );
    expect(screen.getByRole('heading', { level: 3, name: 'Empty' })).toBeTruthy();
    expect(screen.queryByRole('button')).toBeNull();
  });
});

describe('IconButton faces', () => {
  const face = (name: string) => screen.getByRole('button', { name }).querySelector('span.pointer-events-none')!.className.split(/\s+/);
  it('quiet: no face fill or line at rest, the hover fill stays', () => {
    render(
      <>
        <IconButton icon={X} label="Close" quiet />
        <IconButton icon={X} label="Remove" />
      </>,
    );
    expect(face('Close')).toEqual(expect.arrayContaining(['bg-transparent', 'border-transparent', 'group-hover:bg-accent']));
    expect(face('Remove')).toEqual(expect.arrayContaining(['bg-secondary', 'border-border']));
  });

  it('hollow: the 1px line at rest and no face fill, the hover fill stays', () => {
    render(<IconButton icon={X} label="Settings" hollow />);
    expect(face('Settings')).toEqual(expect.arrayContaining(['size-7', 'rounded-md', 'border', 'border-border', 'bg-transparent', 'group-hover:bg-accent']));
    expect(face('Settings')).not.toContain('border-transparent');
    expect(screen.getByRole('button', { name: 'Settings' }).getAttribute('data-variant')).toBe('hollow');
  });
});

describe('StagedRow', () => {
  it('a list item: number, title, preview and the action, at the design values', () => {
    render(
      <div role="list">
        <StagedRow index={2} title="blockquote" preview="A question" action={<button type="button">Remove</button>} />
      </div>,
    );
    const row = screen.getByRole('listitem');
    expect(within(row).getByTestId('staged-index').textContent).toBe('2');
    expect(within(row).getByTestId('staged-title').textContent).toBe('blockquote');
    expect(within(row).getByText('A question').className).toContain('font-sans');
    expect(row.className.split(/\s+/)).toContain('p-2.5');
    expect(within(row).getByTestId('staged-title').className.split(/\s+/)).toContain('text-small/4');
    expect(within(row).getByRole('button', { name: 'Remove' })).toBeTruthy();
  });

  it('a lone row: no number; no preview or action when none given', () => {
    render(
      <div role="list">
        <StagedRow title="table" />
      </div>,
    );
    expect(screen.queryByTestId('staged-index')).toBeNull();
    expect(screen.queryByRole('button')).toBeNull();
  });
});

describe('StancePicker', () => {
  function Harness({
    onChange,
    size,
  }: {
    onChange?: (s: Stance | null) => void;
    size?: 'full' | 'compact' | 'toolbar';
  }) {
    const [v, setV] = useState<Stance | null>(null);
    return (
      <StancePicker
        size={size}
        value={v}
        onChange={(s) => {
          setV(s);
          onChange?.(s);
        }}
      />
    );
  }

  // The rating control names each radio by its position and its label.
  const NAMES = ['1 of 5, Agree', '2 of 5, Lean agree', '3 of 5, Neutral', '4 of 5, Lean disagree', '5 of 5, Disagree'];

  it('labels every swatch, not color alone', () => {
    render(<Harness />);
    for (const n of NAMES) expect(screen.getByRole('radio', { name: n })).toBeTruthy();
  });

  it('is a labelled radiogroup whose picked swatch is the checked radio', () => {
    render(<Harness />);
    const group = screen.getByRole('radiogroup', { name: 'Stance' });
    const checked = () =>
      within(group)
        .getAllByRole('radio')
        .filter((r) => r.getAttribute('aria-checked') === 'true')
        .map((r) => r.getAttribute('aria-label'));
    expect(checked()).toEqual([]);
    fireEvent.click(within(group).getByRole('radio', { name: '2 of 5, Lean agree' }));
    expect(checked()).toEqual(['2 of 5, Lean agree']);
  });

  it('takes its name from a visible label when given one', () => {
    render(
      <>
        <span id="hl">Default stance for highlights</span>
        <StancePicker value={null} onChange={() => {}} labelledBy="hl" />
      </>,
    );
    expect(screen.getByRole('radiogroup', { name: 'Default stance for highlights' })).toBeTruthy();
  });

  it('compact: solid edges and the keys hint whether or not a stance is picked', async () => {
    const { container } = render(<Harness size="compact" />);
    const group = screen.getByRole('radiogroup', { name: 'Stance' });
    const css = rules(await buildCss(classesIn(container)));
    const dashed = () =>
      within(group)
        .getAllByRole('radio')
        .filter((r) =>
          css.some((rule) => rule.decls.some(([k, v]) => k === 'border-style' && v === 'dashed') && r.matches(rule.selector)),
        ).length;
    expect(dashed()).toBe(0);
    expect(screen.getByText('keys 1 to 5')).toBeTruthy();
    fireEvent.click(screen.getByRole('radio', { name: '3 of 5, Neutral' }));
    expect(dashed()).toBe(0);
    expect(screen.getByText('keys 1 to 5')).toBeTruthy();
  });

  it('compact: 36px tiles 8px apart', async () => {
    const { container } = render(<Harness size="compact" />);
    const group = screen.getByRole('radiogroup', { name: 'Stance' });
    expect(group.style.getPropertyValue('--exo-rating-gap')).toBe('0.5rem');
    const host = group.closest('[data-slot=rating-host]')!;
    const css = rules(await buildCss(classesIn(container)));
    const safe = (selector: string) => {
      try {
        return host.matches(selector);
      } catch {
        return false;
      }
    };
    const size = css.find((rule) => rule.decls.some(([k]) => k === '--exo-rating-size') && safe(rule.selector));
    expect(size?.decls.find(([k]) => k === '--exo-rating-size')?.[1]).toBe('36px');
  });

  it('faces: the picked one alone is ringed in its stance colour on its own edge; none fades', async () => {
    const { container } = render(<StancePicker value="disagree" onChange={() => {}} />);
    const css = rules(await buildCss(classesIn(container)));
    // Rules for the shadow host or pseudo-elements (:host, ::backdrop) are
    // not the item's own, and jsdom cannot match them.
    const matches = (r: Element, selector: string) => {
      try {
        return r.matches(selector);
      } catch {
        return false;
      }
    };
    // A 2px ring inside the tile's edge: the 1px border and a 1px inset
    // shadow, both in the stance colour. Nothing is drawn outside the
    // tile, where the keyboard focus ring goes.
    const has = (r: Element, prop: string, value: RegExp) =>
      css.some((rule) => matches(r, rule.selector) && rule.decls.some(([k, v]) => k === prop && value.test(v)));
    const ringed = (r: Element) =>
      has(r, 'border-color', /^var\(--exo-rating-stroke\)$/) && has(r, '--tw-shadow', /^inset 0 0 0 1px var\(.*--exo-rating-stroke\b/);
    const radios = within(screen.getByRole('radiogroup', { name: 'Stance' })).getAllByRole('radio');
    expect(radios.filter(ringed).map((r) => r.getAttribute('aria-label'))).toEqual(['5 of 5, Disagree']);
    const faded = radios.filter((r) =>
      css.some((rule) => matches(r, rule.selector) && rule.decls.some(([k, v]) => k === 'opacity' && parseFloat(v) / (v.endsWith('%') ? 100 : 1) < 1)),
    );
    expect(faded).toEqual([]);
  });

  it('faces: hover darkens the edge, no ring round the tile', () => {
    render(<StancePicker value={null} onChange={() => {}} />);
    for (const r of within(screen.getByRole('radiogroup', { name: 'Stance' })).getAllByRole('radio'))
      expect((r.getAttribute('class') ?? '').split(/\s+/)).toEqual(expect.arrayContaining(['hover:not-data-[state=on]:shadow-none', 'hover:not-data-[state=on]:border-border-stronger']));
  });

  it('faces: keyboard focus is the shared focus ring, clear of the picked ring', async () => {
    const { container } = render(<StancePicker value="disagree" onChange={() => {}} />);
    const radios = within(screen.getByRole('radiogroup', { name: 'Stance' })).getAllByRole('radio');
    for (const r of radios) expect((r.getAttribute('class') ?? '').split(/\s+/)).toContain('focus-visible:focus-ring');
    // The ring's 2px gap is an outline offset: transparent, so it shows
    // whatever surface the picker sits on.
    const css = rules(await buildCss(classesIn(container)));
    const outside = css.filter((rule) => rule.decls.some(([k, v]) => k === '--tw-shadow' && /exo-rating-stroke/.test(v) && !/^inset/.test(v)));
    expect(outside).toEqual([]);
  });

  // The ring reaches 4px past the tile (2px gap, 2px ring): at every size
  // the faces sit at least 6px apart, so it stays 2px clear of the next
  // face, and the focused face paints above its neighbours.
  it.each(['full', 'compact', 'toolbar'] as const)('faces, %s: room for the focus ring between faces', (size) => {
    render(<StancePicker value="agree" onChange={() => {}} size={size} />);
    const group = screen.getByRole('radiogroup', { name: 'Stance' });
    const gap = parseFloat(group.style.getPropertyValue('--exo-rating-gap')) * 16;
    expect(gap).toBeGreaterThanOrEqual(6);
    for (const r of within(group).getAllByRole('radio')) expect((r.getAttribute('class') ?? '').split(/\s+/)).toContain('focus-visible:z-10');
  });

  it('full: no keys hint', () => {
    render(<Harness />);
    expect(screen.queryByText('keys 1 to 5')).toBeNull();
  });

  it('toolbar: swatch and icon, no label text, each still labelled, keys still pick', () => {
    const seen: Array<Stance | null> = [];
    render(<Harness size="toolbar" onChange={(s) => seen.push(s)} />);
    expect(screen.queryByText('Agree')).toBeNull();
    for (const n of NAMES) expect(screen.getByRole('radio', { name: n })).toBeTruthy();
    fireEvent.keyDown(screen.getByRole('radio', { name: '1 of 5, Agree' }), { key: '4' });
    expect(seen).toEqual(['lean-disagree']);
  });

  it('picks on click and unsets when the same swatch is picked again', () => {
    const seen: Array<Stance | null> = [];
    render(<Harness onChange={(s) => seen.push(s)} />);
    fireEvent.click(screen.getByRole('radio', { name: '5 of 5, Disagree' }));
    fireEvent.click(screen.getByRole('radio', { name: '5 of 5, Disagree' }));
    expect(seen).toEqual(['disagree', null]);
  });

  it.each([
    ['1', 'agree'],
    ['3', 'neutral'],
    ['5', 'disagree'],
  ])('key %s picks %s while focus is inside', (key, stance) => {
    const seen: Array<Stance | null> = [];
    render(<Harness onChange={(s) => seen.push(s)} />);
    fireEvent.keyDown(screen.getByRole('radio', { name: '1 of 5, Agree' }), { key });
    expect(seen).toEqual([stance]);
  });

  it('ignores other keys and modified digits', () => {
    const seen: Array<Stance | null> = [];
    render(<Harness onChange={(s) => seen.push(s)} />);
    const el = screen.getByRole('radio', { name: '1 of 5, Agree' });
    fireEvent.keyDown(el, { key: '6' });
    fireEvent.keyDown(el, { key: '1', ctrlKey: true });
    expect(seen).toEqual([]);
  });

  it('arrows move the pick, wrapping at the ends', () => {
    const seen: Array<Stance | null> = [];
    render(<Harness onChange={(s) => seen.push(s)} />);
    fireEvent.keyDown(screen.getByRole('radio', { name: '1 of 5, Agree' }), { key: 'ArrowRight' });
    fireEvent.keyDown(screen.getByRole('radio', { name: '2 of 5, Lean agree' }), { key: 'ArrowLeft' });
    fireEvent.keyDown(screen.getByRole('radio', { name: '1 of 5, Agree' }), { key: 'ArrowLeft' });
    expect(seen).toEqual(['lean-agree', 'agree', 'disagree']);
  });

  // The size sets the scale only; the style (options) sets what each stance draws.
  const SCALE = [
    ['full', 'default'],
    ['compact', 'default'],
    ['toolbar', 'lg'],
  ] as const;

  it.each(SCALE)('with no style given, %s draws thumbs and faces at control size %s', (size, controlSize) => {
    render(<StancePicker value={null} onChange={() => {}} size={size} />);
    const group = screen.getByRole('radiogroup', { name: 'Stance' });
    expect(group.getAttribute('data-appearance')).toBe('thumbs');
    expect(group.getAttribute('data-size')).toBe(controlSize);
  });

  it.each(STANCE_STYLES.flatMap((style) => SCALE.map(([size, controlSize]) => [style, size, controlSize] as const)))(
    'style %s: %s draws it at control size %s',
    (style, size, controlSize) => {
      render(
        <StanceStyleProvider value={style}>
          <StancePicker value={null} onChange={() => {}} size={size} />
        </StanceStyleProvider>,
      );
      const group = screen.getByRole('radiogroup', { name: 'Stance' });
      expect(group.getAttribute('data-appearance')).toBe(style);
      expect(group.getAttribute('data-size')).toBe(controlSize);
      for (const n of NAMES) expect(screen.getByRole('radio', { name: n })).toBeTruthy();
    },
  );

  it('a style it does not know draws thumbs and faces', () => {
    render(
      <StanceStyleProvider value={'sparkles' as never}>
        <StancePicker value={null} onChange={() => {}} />
      </StanceStyleProvider>,
    );
    expect(screen.getByRole('radiogroup', { name: 'Stance' }).getAttribute('data-appearance')).toBe('thumbs');
  });

  // The design's line icons, in key order: thumbs up, smile, meh, frown, thumbs down.
  const THUMBS_PATHS = [
    ['M7 10v12M15 5.88 14 10h5.83a2 2 0 0 1 1.92 2.56l-2.33 8A2 2 0 0 1 17.5 22H4a2 2 0 0 1-2-2v-8a2 2 0 0 1 2-2h2.76a2 2 0 0 0 1.79-1.11L12 2a3.13 3.13 0 0 1 3 3.88Z'],
    ['M8.5 14c1 1.4 2.2 2 3.5 2s2.5-.6 3.5-2M9 9.5h.01M15 9.5h.01'],
    ['M8.5 15.5h7M9 9.5h.01M15 9.5h.01'],
    ['M8.5 16.5c1-1.4 2.2-2 3.5-2s2.5.6 3.5 2M9 9.5h.01M15 9.5h.01'],
    ['M17 14V2M9 18.12 10 14H4.17a2 2 0 0 1-1.92-2.56l2.33-8A2 2 0 0 1 6.5 2H20a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2h-2.76a2 2 0 0 0-1.79 1.11L12 22a3.13 3.13 0 0 1-3-3.88Z'],
  ];

  it('the default draws thumbs up at agree, smile, meh, frown, thumbs down at disagree, stroke 2', () => {
    render(<StancePicker value={null} onChange={() => {}} size="compact" />);
    const items = screen.getAllByRole('radio');
    expect(items.map((i) => Array.from(i.querySelectorAll('svg path')).map((p) => p.getAttribute('d')))).toEqual(THUMBS_PATHS);
    // The three faces are drawn on a circle; the thumbs are not.
    expect(items.map((i) => i.querySelectorAll('svg circle').length)).toEqual([0, 1, 1, 1, 0]);
    for (const i of items) expect(i.querySelector('svg')!.getAttribute('stroke-width')).toBe('2');
  });

  it('in the panel the icons are 18px on the 36px tiles, for thumbs and for faces', () => {
    for (const style of ['thumbs', 'face'] as const) {
      const { unmount } = render(
        <StanceStyleProvider value={style}>
          <StancePicker value={null} onChange={() => {}} size="compact" />
        </StanceStyleProvider>,
      );
      for (const i of screen.getAllByRole('radio')) expect(i.className.split(/\s+/)).toContain('[&_svg]:size-[18px]');
      unmount();
    }
  });

  it('in the panel the tiles fill with the surface; the picked tint mixes over white, and in dark lies over the ground, as the design draws it, for thumbs and for faces', () => {
    for (const style of ['thumbs', 'face'] as const) {
      const { unmount } = render(
        <StanceStyleProvider value={style}>
          <StancePicker value="agree" onChange={() => {}} size="compact" />
        </StanceStyleProvider>,
      );
      for (const i of screen.getAllByRole('radio')) {
        const cls = i.className.split(/\s+/);
        expect(cls).toContain('bg-card');
        expect(cls).toContain('data-[state=on]:bg-[color-mix(in_oklch,var(--exo-rating-stroke)_var(--stance-tint),var(--secondary))]');
        expect(cls).toContain('dark:data-[state=on]:bg-[color-mix(in_srgb,var(--exo-rating-stroke)_var(--stance-tint),var(--background))]');
        expect(cls.filter((c) => c.startsWith('data-[state=on]:bg-'))).toHaveLength(1);
      }
      unmount();
    }
  });

  it('Faces draws the five faces', () => {
    render(
      <StanceStyleProvider value="face">
        <StancePicker value={null} onChange={() => {}} />
      </StanceStyleProvider>,
    );
    expect(screen.getAllByRole('radio').map((i) => i.querySelectorAll('svg circle').length)).toEqual([1, 1, 1, 1, 1]);
  });

  it('thumbs and faces share every rule the face set has', () => {
    const css = ratingCss();
    const faceRules = css.match(/\[data-appearance=face\][^{]*\{/g) ?? [];
    const thumbsRules = css.match(/\[data-appearance=thumbs\][^{]*\{/g) ?? [];
    expect(faceRules.length).toBeGreaterThan(0);
    expect(thumbsRules.map((r) => r.replace(/thumbs/g, 'face'))).toEqual(faceRules);
  });

  it('a new style redraws a picker already shown, keeping its pick', () => {
    const view = (style: (typeof STANCE_STYLES)[number]) => (
      <StanceStyleProvider value={style}>
        <StancePicker value="agree" onChange={() => {}} />
      </StanceStyleProvider>
    );
    const { rerender } = render(view('swatch'));
    rerender(view('face'));
    const group = screen.getByRole('radiogroup', { name: 'Stance' });
    expect(group.getAttribute('data-appearance')).toBe('face');
    expect(within(group).getByRole('radio', { name: '1 of 5, Agree' }).getAttribute('aria-checked')).toBe('true');
  });

  it('icon and label shows every label as text; swatch shows none', () => {
    const { unmount } = render(
      <StanceStyleProvider value="icon-label">
        <Harness size="full" />
      </StanceStyleProvider>,
    );
    for (const l of ['Agree', 'Lean agree', 'Neutral', 'Lean disagree', 'Disagree']) expect(screen.getByText(l)).toBeTruthy();
    unmount();
    render(<Harness size="full" />);
    expect(screen.queryByText('Agree')).toBeNull();
  });

  /** Times the control stylesheet is in `root`, adopted or as a style element. */
  const ratingStylesIn = (root: Document | ShadowRoot) =>
    ('adoptedStyleSheets' in root ? root.adoptedStyleSheets.filter((s) => s === ratingSheet()).length : 0) +
    root.querySelectorAll('style[data-exo-rating]').length;

  it('puts the control stylesheet into the page once, however many pickers', () => {
    render(
      <>
        <StancePicker value={null} onChange={() => {}} />
        <StancePicker value={null} onChange={() => {}} size="toolbar" />
      </>,
    );
    expect(ratingStylesIn(document)).toBe(1);
  });

  it('puts the control stylesheet into the shadow root it renders in', () => {
    const host = document.createElement('div');
    document.body.append(host);
    const mount = mountInShadow(host, { css: '' });
    act(() => mount.render(<StancePicker value={null} onChange={() => {}} size="toolbar" />));
    expect(ratingStylesIn(mount.root)).toBe(1);
    act(() => mount.unmount());
    host.remove();
  });
});

describe('StanceBadge and StanceBar', () => {
  it('shows the note beside the stance', () => {
    const { container } = render(<StanceBadge stance="disagree" note="Cherry-picked data" />);
    expect(container.textContent).toBe('DisagreeCherry-picked data');
    expect(screen.getByText('Cherry-picked data')).toBeTruthy();
  });

  it('shows only the stance without a note', () => {
    const { container } = render(<StanceBadge stance="agree" note="" />);
    expect(container.textContent).toBe('Agree');
  });

  it('names an unset stance', () => {
    render(<StanceBadge stance={null} />);
    expect(screen.getByText('No stance')).toBeTruthy();
  });

  it('describes counts for screen readers and sizes segments by count', () => {
    const { container } = render(<StanceBar counts={{ agree: 8, disagree: 3 }} />);
    expect(screen.getByRole('img').getAttribute('aria-label')).toBe('8 agree, 3 disagree');
    const agree = container.querySelector('[data-stance="agree"]') as HTMLElement;
    expect(agree.style.flexGrow).toBe('8');
    expect(describeCounts({})).toBe('No stance');
  });

  it('takes a spoken name over the counts when one is given', () => {
    render(<StanceBar counts={{}} label="Not shown" />);
    expect(screen.getByRole('img').getAttribute('aria-label')).toBe('Not shown');
  });
});

describe('ProfileSwitcher', () => {
  const trigger = () => screen.getByRole('button', { name: /^Saving to / });
  function open() {
    // jsdom has no PointerEvent; the keyboard path opens the same menu.
    fireEvent.keyDown(trigger(), { key: 'Enter' });
    return screen.getByRole('menu');
  }

  it('reads "Saving to" over "server › profile", two lines, named by what it shows', () => {
    render(<ProfileSwitcher profiles={PROFILES} active="work" onSelect={() => {}} server="ctxt.example.test" />);
    expect(trigger().getAttribute('aria-label')).toBeNull();
    expect(trigger().textContent).toBe('Saving toctxt.example.test › work');
    const [first, second] = Array.from(trigger().querySelectorAll('[data-slot="saving-to-line"]'));
    expect(first.textContent).toBe('Saving to');
    expect(second.textContent).toBe('ctxt.example.test › work');
    // Long names: one line each, cut with an ellipsis; the full target in the tooltip.
    expect(second.className).toContain('truncate');
    expect(trigger().querySelector('svg.lucide-chevron-down')).toBeTruthy();
  });

  it('with no profile picked or set, the server default; with no server known, the profile alone', () => {
    const { unmount } = render(<ProfileSwitcher profiles={PROFILES} active={null} onSelect={() => {}} server="ctxt.example.test" />);
    expect(trigger().textContent).toBe('Saving toctxt.example.test › default profile');
    unmount();
    render(<ProfileSwitcher profiles={PROFILES} active="work" onSelect={() => {}} server={null} />);
    expect(trigger().textContent).toBe('Saving towork');
  });

  // The button primitive pads any button holding an icon 12px each side
  // (has-[>svg]:px-3), which outranks plain pl/pr: the design's 10 / 8 are
  // set under the same condition so they apply.
  it("pads the design's 10px before the lines and 8px after the chevron, past the icon-button padding", () => {
    render(<ProfileSwitcher profiles={PROFILES} active="work" onSelect={() => {}} server="h" />);
    const c = (trigger().getAttribute('class') ?? '').split(/\s+/);
    expect(c).toEqual(expect.arrayContaining(['gap-2', 'pl-2.5', 'pr-2', 'has-[>svg]:pl-2.5', 'has-[>svg]:pr-2']));
    expect(trigger().querySelector('svg.lucide-chevron-down')!.getAttribute('class')).toContain('size-3.5');
  });

  it('a profile the server no longer lists still shows as the target', () => {
    render(<ProfileSwitcher profiles={PROFILES} active="gone" onSelect={() => {}} server="h" />);
    expect(trigger().textContent).toBe('Saving toh › gone');
  });

  it('lists profiles numbered 1–9 and picks with a number key', () => {
    const picked: string[] = [];
    render(<ProfileSwitcher profiles={PROFILES} active="work" onSelect={(s) => picked.push(s)} server="h" />);
    const menu = open();
    expect(within(menu).getAllByRole('menuitem').map((i) => i.textContent)).toEqual(['work1', 'research2']);
    fireEvent.keyDown(menu, { key: '2' });
    expect(picked).toEqual(['research']);
    expect(screen.queryByRole('menu')).toBeNull();
  });

  it('picks on click', () => {
    const picked: string[] = [];
    render(<ProfileSwitcher profiles={PROFILES} active="work" onSelect={(s) => picked.push(s)} server="h" />);
    fireEvent.click(within(open()).getByRole('menuitem', { name: /research/ }));
    expect(picked).toEqual(['research']);
  });
});

describe('ProfileSwitcher: default and shortcut', () => {
  it.each([
    ['⌥⇧P', 'Alt+Shift+P'],
    ['Alt+Shift+P', 'Alt+Shift+P'],
    ['Ctrl+Shift+P', 'Control+Shift+P'],
    ['⌘⇧P', 'Meta+Shift+P'],
  ])('announces %s as %s', (shown, aria) => {
    expect(ariaShortcut(shown)).toBe(aria);
  });

  it('announces the shortcut, marks the default and offers to make the active one the default', () => {
    const made: string[] = [];
    render(
      <ProfileSwitcher
        profiles={PROFILES}
        active="research"
        defaultProfile="work"
        onMakeDefault={(s) => made.push(s)}
        shortcut="Alt+Shift+P"
        onSelect={() => {}}
        server="h"
      />,
    );
    const trigger = screen.getByRole('button', { name: /^Saving to h › research/ });
    expect(trigger.getAttribute('aria-keyshortcuts')).toBe('Alt+Shift+P');
    fireEvent.keyDown(trigger, { key: 'Enter' });
    const menu = screen.getByRole('menu');
    expect(within(menu).getByRole('menuitem', { name: /work/ }).textContent).toBe('workdefault1');
    fireEvent.click(within(menu).getByRole('menuitem', { name: 'Make default' }));
    expect(made).toEqual(['research']);
  });

  it('no offer while the active profile is the default, or without a handler', () => {
    const { unmount } = render(
      <ProfileSwitcher profiles={PROFILES} active="work" defaultProfile="work" onMakeDefault={() => {}} onSelect={() => {}} server="h" />,
    );
    fireEvent.keyDown(screen.getByRole('button', { name: /^Saving to h › work/ }), { key: 'Enter' });
    expect(within(screen.getByRole('menu')).queryByRole('menuitem', { name: 'Make default' })).toBeNull();
    unmount();
    render(<ProfileSwitcher profiles={PROFILES} active="research" onSelect={() => {}} server="h" />);
    fireEvent.keyDown(screen.getByRole('button', { name: /^Saving to h › research/ }), { key: 'Enter' });
    expect(within(screen.getByRole('menu')).queryByRole('menuitem', { name: 'Make default' })).toBeNull();
  });
});

describe('ObjectRow and RelatedList', () => {
  it('opens the object by id', () => {
    const opened: string[] = [];
    render(<ObjectRow object={OBJ} onOpen={(id) => opened.push(id)} />);
    fireEvent.click(screen.getByRole('button', { name: 'Paper on retrieval' }));
    expect(opened).toEqual(['obj-1']);
    expect(screen.getByText('same source')).toBeTruthy();
    expect(screen.getByText('2026-11-03')).toBeTruthy();
    expect(screen.getByText('Lean agree')).toBeTruthy();
  });

  it('sets a captured title in serif and the type in mono; the title keeps the focus ring', () => {
    render(<ObjectRow object={OBJ} onOpen={() => {}} />);
    const title = (screen.getByRole('button', { name: 'Paper on retrieval' }).getAttribute('class') ?? '').split(/\s+/);
    expect(title).toEqual(expect.arrayContaining(['font-serif', 'focus-visible:focus-ring']));
    expect(title).not.toContain('focus-visible:outline-none');
  });

  it('the type chip: the surface with its 1px line, mono 11/14, as the captured-before chip', () => {
    render(<ObjectRow object={OBJ} onOpen={() => {}} />);
    const chip = (screen.getByText('article').getAttribute('class') ?? '').split(/\s+/);
    expect(chip).toEqual(expect.arrayContaining(['bg-card', 'border', 'border-border', 'font-mono', 'text-caption', 'font-medium']));
    expect(chip).not.toContain('bg-secondary');
    expect(chip).not.toContain('border-transparent');
  });

  it('a capture with no stance draws no stance bar; one with a stance draws it', () => {
    const { rerender, container } = render(<ObjectRow object={{ ...OBJ, stance: null, stanceCounts: { none: 1 } }} />);
    expect(container.querySelector('[role=img]')).toBeNull();
    rerender(<ObjectRow object={{ ...OBJ, stance: 'agree', stanceCounts: { agree: 1 } }} />);
    expect(screen.getByRole('img', { name: '1 agree' })).toBeTruthy();
  });

  it('shows loading, then the empty state', () => {
    const { rerender } = render(<RelatedList label="Related" items={[]} loading />);
    const status = screen.getByRole('status', { name: 'Loading' });
    expect(status.getAttribute('data-slot')).toBe('skeleton');
    expect(status.textContent).toBe('');
    rerender(<RelatedList label="Related" items={[]} empty="No related objects." />);
    expect(screen.getByText('No related objects.')).toBeTruthy();
  });

  it('lists rows under its label', () => {
    render(<RelatedList label="Related" items={[OBJ, { ...OBJ, id: 'obj-2', title: 'Other' }]} />);
    expect(within(screen.getByRole('list', { name: 'Related' })).getAllByRole('listitem')).toHaveLength(2);
  });
});

describe('SearchBox', () => {
  it('submits the trimmed query and never an empty one', () => {
    const sent: string[] = [];
    const { rerender } = render(<SearchBox value="  " onChange={() => {}} onSubmit={(q) => sent.push(q)} />);
    fireEvent.submit(screen.getByRole('search'));
    rerender(<SearchBox value=" tag==go " onChange={() => {}} onSubmit={(q) => sent.push(q)} />);
    fireEvent.submit(screen.getByRole('search'));
    expect(sent).toEqual(['tag==go']);
  });

  it('submits from an icon button named by the label, its name also shown as a tooltip on focus', async () => {
    const sent: string[] = [];
    render(<SearchBox value="tag==go" onChange={() => {}} onSubmit={(q) => sent.push(q)} label="Find" />);
    const button = screen.getByRole('button', { name: 'Find' });
    expect(button.textContent).toBe('');
    act(() => button.focus());
    expect((await screen.findByRole('tooltip')).textContent).toBe('Find');
    fireEvent.click(button);
    expect(sent).toEqual(['tag==go']);
  });

  it('busy: the button stays focusable with its tooltip, and nothing submits, by the button or by the form', async () => {
    const sent: string[] = [];
    render(<SearchBox value="tag==go" onChange={() => {}} onSubmit={(q) => sent.push(q)} busy />);
    const button = screen.getByRole('button', { name: 'Search' }) as HTMLButtonElement;
    expect(button.getAttribute('aria-disabled')).toBe('true');
    expect(button.disabled).toBe(false);
    act(() => button.focus());
    expect((await screen.findByRole('tooltip')).textContent).toBe('Search');
    fireEvent.click(button);
    // Enter in the field submits the form without the button's click (implicit submission).
    fireEvent.submit(screen.getByRole('search'));
    expect(sent).toEqual([]);
  });
});

describe('SearchBox without its button', () => {
  it('a bare field: no button, Enter still submits, extra input classes applied', () => {
    const sent: string[] = [];
    render(<SearchBox value=" q " onChange={() => {}} onSubmit={(q) => sent.push(q)} submitButton={false} inputClassName="font-sans" />);
    expect(within(screen.getByRole('search')).queryByRole('button')).toBeNull();
    expect(screen.getByRole('searchbox').className).toContain('font-sans');
    expect(screen.getByRole('searchbox').className).not.toContain('font-mono');
    fireEvent.submit(screen.getByRole('search'));
    expect(sent).toEqual(['q']);
  });

  it('keeps its button and mono field by default', () => {
    render(<SearchBox value="" onChange={() => {}} onSubmit={() => {}} />);
    expect(within(screen.getByRole('search')).getByRole('button', { name: 'Search' })).toBeTruthy();
    expect(screen.getByRole('searchbox').className).toContain('font-mono');
  });
});

describe('EmptyState', () => {
  it('a heading, a body and an action, in a dashed frame', () => {
    render(
      <EmptyState title="No captures yet" action={<button type="button">Go</button>}>
        Captures you make show up here.
      </EmptyState>,
    );
    const title = screen.getByRole('heading', { name: 'No captures yet' });
    const box = title.closest('[data-slot="empty-state"]') as HTMLElement;
    expect(box.className).toContain('border-dashed');
    expect(within(box).getByText('Captures you make show up here.')).toBeTruthy();
    expect(within(box).getByRole('button', { name: 'Go' })).toBeTruthy();
  });

  it('unframed for an answer in place (no results), at the heading level asked', () => {
    render(<EmptyState title='No results for "x"' framed={false} headingLevel={3} />);
    const title = screen.getByRole('heading', { level: 3, name: 'No results for "x"' });
    expect((title.closest('[data-slot="empty-state"]') as HTMLElement).className).not.toContain('border');
  });
});

describe('TagChips', () => {
  it('accepts and dismisses suggestions in one click each, marks new values', () => {
    const log: string[] = [];
    render(
      <TagChips
        label="Suggested"
        chips={[
          { value: '#go', state: 'suggested' },
          { value: '@acme.paper', state: 'suggested', isNew: true },
          { value: '#ml', state: 'accepted' },
        ]}
        onAccept={(v) => log.push(`+${v}`)}
        onDismiss={(v) => log.push(`-${v}`)}
        onRemove={(v) => log.push(`x${v}`)}
      />,
    );
    fireEvent.click(screen.getByRole('button', { name: 'Add #go' }));
    fireEvent.click(screen.getByRole('button', { name: 'Dismiss @acme.paper' }));
    fireEvent.click(screen.getByRole('button', { name: 'Remove #ml' }));
    expect(log).toEqual(['+#go', '-@acme.paper', 'x#ml']);
    expect(screen.getAllByText('new')).toHaveLength(1);
  });

  it('a suggested chip has the strong dashed edge and the info fill on hover; an accepted one a plain line', () => {
    const { container } = render(
      <TagChips
        label="Suggested"
        chips={[
          { value: '#go', state: 'suggested' },
          { value: '#ml', state: 'accepted' },
        ]}
      />,
    );
    const chip = (state: string) => (container.querySelector(`[data-state=${state}]`)!.getAttribute('class') ?? '').split(/\s+/);
    expect(chip('suggested')).toEqual(expect.arrayContaining(['border-dashed', 'border-border-stronger', 'hover:bg-info-bg']));
    expect(chip('accepted')).not.toContain('border-border-stronger');
    expect(chip('accepted')).not.toContain('border-dashed');
  });
});

describe('TagChips: a suggested chip as the design draws it', () => {
  const suggested = () => {
    const { container } = render(
      <TagChips label="Suggested" chips={[{ value: '#reading', state: 'suggested' }]} onAccept={() => undefined} onDismiss={() => undefined} />,
    );
    return container.querySelector('[data-state=suggested]') as HTMLElement;
  };

  it("reads '✓ #reading ×' in 12/16 at regular weight, 4 by 9 inside the dashed line, with no gaps", () => {
    const chip = suggested();
    const cls = chip.className.split(/\s+/);
    expect(cls).toEqual(expect.arrayContaining(['px-[9px]', 'py-1', 'font-normal', 'text-label', 'leading-4']));
    expect(cls.filter((c) => /^gap-/.test(c) && c !== 'gap-0')).toEqual([]);
    expect(cls).not.toContain('pr-1');
    const add = screen.getByRole('button', { name: 'Add #reading' });
    const dismiss = screen.getByRole('button', { name: 'Dismiss #reading' });
    expect(add.className).not.toContain('✓');
    expect(add.className.split(/\s+/)).toContain('whitespace-pre');
    expect(dismiss.className.split(/\s+/)).toEqual(expect.arrayContaining(["before:content-['_×']", 'whitespace-pre']));
    // The marks are drawn: the chip reads as its value.
    expect(chip.textContent).toBe('#reading');
  });

  // The bundled Inter subsets carry no U+2713: a text '✓' falls back to a
  // system face, taller and heavier than the design's. The check is Inter's
  // own ✓ outline (regular, text size), filled, in a box one em-advance of
  // the ✓ plus a space wide and one Inter line tall, sitting on the baseline.
  it("draws the ✓ as Inter's own check glyph followed by a space, not a stroked icon", () => {
    suggested();
    const add = screen.getByRole('button', { name: 'Add #reading' });
    const check = add.querySelector('svg[data-slot=chip-check]');
    expect(check).not.toBeNull();
    expect(check!.getAttribute('aria-hidden')).toBe('true');
    expect(check!.getAttribute('viewBox')).toBe('0 0 2387 2478');
    expect(check!.getAttribute('stroke-width')).toBeNull();
    expect(check!.getAttribute('class')?.split(/\s+/)).toEqual(
      expect.arrayContaining(['inline-block', 'h-[1.21em]', 'w-[1.1655em]', 'align-[-0.2412em]']),
    );
    expect(check!.getAttribute('class')).not.toMatch(/\b(size-3|mr-)/);
    const glyph = check!.querySelector('path')!;
    expect(glyph.getAttribute('d')).toBe('M222 1315L339 1195L720 1569L1510 783L1631 902L720 1811Z');
    expect(glyph.getAttribute('fill')).toBe('currentColor');
    expect(add.querySelectorAll('svg')).toHaveLength(1);
  });

  // Measured in the browser by the e2e suite: no point of Accept answers to Dismiss.
  it('its dismiss button answers a 24 by 24 square from its own left edge, never back over Accept, drawn as nothing', () => {
    suggested();
    const dismiss = screen.getByRole('button', { name: 'Dismiss #reading' });
    const cls = dismiss.className.split(/\s+/);
    expect(cls).toEqual(expect.arrayContaining(['relative', 'after:absolute', 'after:size-6', 'after:top-1/2', 'after:left-0', 'after:-translate-y-1/2', "after:content-['']"]));
    expect(cls.filter((c) => /^after:(-?translate-x|-?translate-1\/2|left-1\/2|right-)/.test(c))).toEqual([]);
  });
});

describe('Autocomplete', () => {
  const ITEMS: AutocompleteItem[] = [
    { value: '#Go', count: 5 },
    { value: '#go', count: 3 },
    { value: '#golang', count: 1 },
  ];

  function Harness(props: { onCreate?: (v: string) => void; onQuery?: (q: string | null) => void }) {
    const [v, setV] = useState('');
    return (
      <Autocomplete
        label="Note"
        value={v}
        onChange={setV}
        items={ITEMS}
        onQuery={(t) => props.onQuery?.(t ? `${t.sigil}${t.query}` : null)}
        onCreate={props.onCreate}
      />
    );
  }

  function type(text: string) {
    const field = screen.getByRole('combobox', { name: 'Note' }) as HTMLInputElement;
    act(() => field.focus());
    fireEvent.change(field, { target: { value: text, selectionStart: text.length } });
    return field;
  }

  it('merges case variants, adding counts', () => {
    expect(mergeVariants(ITEMS)).toEqual([
      { value: '#Go', count: 8 },
      { value: '#golang', count: 1 },
    ]);
  });

  it('reports the token at the caret', () => {
    const queries: Array<string | null> = [];
    render(<Harness onQuery={(q) => queries.push(q)} />);
    type('see #go');
    expect(queries).toContain('#go');
  });

  it('lists merged entries with counts, then a create row', () => {
    render(<Harness />);
    type('#gox');
    const options = screen.getAllByRole('option').map((o) => o.textContent);
    expect(options).toEqual(['#Go8', '#golang1', 'Create #gox as new']);
  });

  it('offers no create row for a known value, whatever its case', () => {
    render(<Harness />);
    type('#GO');
    expect(screen.queryByText(/as new/)).toBeNull();
  });

  it('accepts with Enter and Tab, moves with arrows', () => {
    render(<Harness />);
    const field = type('#go');
    fireEvent.keyDown(field, { key: 'ArrowDown' });
    fireEvent.keyDown(field, { key: 'Enter' });
    expect(field.value).toBe('#golang ');
  });

  it('closes on Escape without changing the text', () => {
    render(<Harness />);
    const field = type('#go');
    fireEvent.keyDown(field, { key: 'Escape' });
    expect(screen.getByRole('listbox', { hidden: true }).hidden).toBe(true);
    expect(field.value).toBe('#go');
  });

  it('shows an item detail beside its value', () => {
    function Detail() {
      const [v, setV] = useState('');
      return (
        <Autocomplete label="Note" value={v} onChange={setV} items={[{ value: '@project.ctxt', detail: 'ctxt' }]} onQuery={() => {}} />
      );
    }
    render(<Detail />);
    type('@proj');
    expect(screen.getAllByRole('option')[0].textContent).toBe('@project.ctxtctxt');
  });

  it('marks the field invalid and ties its description, when asked', () => {
    render(
      <>
        <p id="why">why</p>
        <Autocomplete label="Note" value="" onChange={() => {}} items={[]} onQuery={() => {}} invalid describedBy="why" />
      </>,
    );
    const field = screen.getByRole('combobox', { name: 'Note' });
    expect(field.getAttribute('aria-invalid')).toBe('true');
    expect(field.getAttribute('aria-describedby')).toBe('why');
  });

  describe('ghost completion', () => {
    function Ghost() {
      const [v, setV] = useState('');
      const items = [{ value: '#golang', count: 1 }, { value: '#go', count: 3 }];
      return <Autocomplete label="Note" value={v} onChange={setV} items={items} onQuery={() => {}} ghost />;
    }
    const ghostText = () => document.querySelector('[data-ghost]')?.textContent ?? null;

    it('shows the rest of the highlighted entry when it is a case-exact prefix match; ArrowRight accepts it', () => {
      render(<Ghost />);
      const field = type('#gol');
      expect(ghostText()).toBe('ang');
      fireEvent.keyDown(field, { key: 'ArrowRight' });
      expect(field.value).toBe('#golang ');
    });

    it('none for a highlighted entry that is not a prefix match', () => {
      render(<Ghost />);
      type('#lang');
      expect(ghostText()).toBeNull();
    });
  });

  it('marks a value committed through the create row as new', () => {
    const created: string[] = [];
    render(<Harness onCreate={(v) => created.push(v)} />);
    const field = type('#gox');
    fireEvent.keyDown(field, { key: 'ArrowUp' });
    fireEvent.keyDown(field, { key: 'Tab' });
    expect(field.value).toBe('#gox ');
    expect(created).toEqual(['#gox']);
  });
});

describe('NavCard', () => {
  it('is one button named by its title and described by its summary', () => {
    const onClick = jest.fn();
    render(<NavCard title="Defaults" summary="server profile" onClick={onClick} />);
    const b = screen.getByRole('button', { name: 'Defaults' });
    expect(document.getElementById(b.getAttribute('aria-describedby')!)!.textContent).toBe('server profile');
    fireEvent.click(b);
    expect(onClick).toHaveBeenCalledTimes(1);
  });

  it("the chevron is the design's '›' text at 16/20, not an icon; hidden from assistive tech", () => {
    render(<NavCard title="Defaults" summary="server profile" />);
    const b = screen.getByRole('button', { name: 'Defaults' });
    expect(b.querySelector('svg')).toBeNull();
    const mark = b.lastElementChild!;
    expect(mark.textContent).toBe('›');
    expect(mark.getAttribute('aria-hidden')).toBe('true');
    expect(mark.className.split(/\s+/)).toEqual(expect.arrayContaining(['shrink-0', 'text-title/5', 'text-muted-foreground']));
  });
});

describe('SwitchRow', () => {
  it('a switch named by the title, described by the help; on, the card takes the selected look', () => {
    function Row() {
      const [on, setOn] = useState(false);
      return <SwitchRow title="Review" help={on ? 'On.' : 'Off.'} checked={on} onCheckedChange={setOn} />;
    }
    const { container } = render(<Row />);
    const sw = screen.getByRole('switch', { name: 'Review' });
    expect(document.getElementById(sw.getAttribute('aria-describedby')!)!.textContent).toBe('Off.');
    fireEvent.click(sw);
    expect(sw.getAttribute('aria-checked')).toBe('true');
    expect(document.getElementById(sw.getAttribute('aria-describedby')!)!.textContent).toBe('On.');
    expect(container.firstElementChild!.className).toMatch(/bg-info-bg/);
    expect(container.firstElementChild!.className.split(/\s+/)).toContain('border-ring');
  });

  it('disabled: no flip, no selected look', () => {
    const onChange = jest.fn();
    const { container } = render(<SwitchRow title="Lookups" help="Local only." checked onCheckedChange={onChange} disabled />);
    fireEvent.click(screen.getByRole('switch', { name: 'Lookups' }));
    expect(onChange).not.toHaveBeenCalled();
    expect(container.firstElementChild!.className).not.toMatch(/bg-info-bg/);
  });
});

describe('ChipInput', () => {
  function Chips({ accept, initial = [] }: { accept?: (s: string) => string | null; initial?: string[] }) {
    const [values, setValues] = useState(initial);
    return <ChipInput label="Domains" values={values} onChange={setValues} accept={accept} />;
  }
  const input = () => screen.getByRole('textbox', { name: 'Domains' }) as HTMLInputElement;
  const chips = () => within(screen.getByRole('list', { name: 'Domains' })).getAllByRole('listitem').map((li) => li.textContent);

  it('design values: chips 3px by 8px, the input 3px all round', () => {
    render(<Chips initial={['a.test']} />);
    const chip = within(screen.getByRole('list', { name: 'Domains' })).getByRole('listitem');
    expect(chip.className.split(/\s+/)).toEqual(expect.arrayContaining(['py-[3px]', 'px-2']));
    expect(input().className.split(/\s+/)).toContain('p-[3px]');
  });

  it('as drawn: the field edged in the field-edge colour, the input a 13/16 line (the row no taller than a chip)', () => {
    render(<Chips initial={['a.test']} />);
    const field = screen.getByRole('list', { name: 'Domains' }).parentElement!;
    expect(field.className.split(/\s+/)).toContain('border-input');
    expect(field.className.split(/\s+/)).not.toContain('border-border');
    expect(input().className.split(/\s+/)).toContain('text-small/4');
  });

  it("the remove mark is the design's text: a space and × in the chip's 12/16 ink, right after the name", () => {
    render(<Chips initial={['a.test']} />);
    const chip = within(screen.getByRole('list', { name: 'Domains' })).getByRole('listitem');
    const remove = screen.getByRole('button', { name: 'Remove a.test' });
    expect(remove.querySelector('svg')).toBeNull();
    expect(remove.className.split(/\s+/)).toEqual(expect.arrayContaining(["before:content-['_×']", 'whitespace-pre', 'text-label', 'leading-4', 'text-foreground']));
    expect(chip.className).not.toMatch(/\bgap-/);
    // The mark is drawn, not text: the chip still reads as its name.
    expect(chip.textContent).toBe('a.test');
  });

  it('the remove button answers a 24 by 24 square around the mark, drawn as nothing', () => {
    render(<Chips initial={['a.test']} />);
    const remove = screen.getByRole('button', { name: 'Remove a.test' });
    expect(remove.className.split(/\s+/)).toEqual(
      expect.arrayContaining(['relative', 'after:absolute', 'after:size-6', 'after:top-1/2', 'after:left-1/2', 'after:-translate-1/2', "after:content-['']"]),
    );
  });

  it('Enter and comma add a trimmed entry once; each chip has its own remove button', () => {
    render(<Chips />);
    fireEvent.change(input(), { target: { value: ' a.test ' } });
    fireEvent.keyDown(input(), { key: 'Enter' });
    fireEvent.change(input(), { target: { value: 'b.test' } });
    fireEvent.keyDown(input(), { key: ',' });
    fireEvent.change(input(), { target: { value: 'a.test' } });
    fireEvent.keyDown(input(), { key: 'Enter' });
    expect(chips()).toEqual(['a.test', 'b.test']);
    expect(input().value).toBe('');
    fireEvent.click(screen.getByRole('button', { name: 'Remove a.test' }));
    expect(chips()).toEqual(['b.test']);
  });

  it('an entry `accept` refuses stays in the field', () => {
    render(<Chips accept={(s) => (s.includes('.') ? s.toLowerCase() : null)} />);
    fireEvent.change(input(), { target: { value: 'nodot' } });
    fireEvent.keyDown(input(), { key: 'Enter' });
    expect(screen.queryByRole('list', { name: 'Domains' })).toBeNull();
    expect(input().value).toBe('nodot');
    fireEvent.change(input(), { target: { value: 'A.Test' } });
    fireEvent.blur(input());
    expect(chips()).toEqual(['a.test']);
  });

  it('Backspace in an empty field takes the last chip back to edit', () => {
    render(<Chips initial={['a.test', 'b.test']} />);
    fireEvent.keyDown(input(), { key: 'Backspace' });
    expect(input().value).toBe('b.test');
    expect(chips()).toEqual(['a.test']);
  });

  it('removing a chip moves focus to the next remove button, else the previous, else the field', () => {
    render(<Chips initial={['a.test', 'b.test', 'c.test']} />);
    const remove = (v: string) => screen.getByRole('button', { name: `Remove ${v}` });
    fireEvent.click(remove('b.test'));
    expect(document.activeElement).toBe(remove('c.test'));
    fireEvent.click(remove('c.test'));
    expect(document.activeElement).toBe(remove('a.test'));
    fireEvent.click(remove('a.test'));
    expect(document.activeElement).toBe(input());
  });

  it('each change is announced', () => {
    render(<Chips initial={['a.test']} />);
    const said = () => screen.getByRole('status').textContent;
    fireEvent.change(input(), { target: { value: 'b.test' } });
    fireEvent.keyDown(input(), { key: 'Enter' });
    expect(said()).toBe('Added b.test');
    fireEvent.change(input(), { target: { value: 'a.test' } });
    fireEvent.keyDown(input(), { key: 'Enter' });
    expect(said()).toBe('a.test is already in the list');
    fireEvent.click(screen.getByRole('button', { name: 'Remove a.test' }));
    expect(said()).toBe('Removed a.test');
    fireEvent.keyDown(input(), { key: 'Backspace' });
    expect(said()).toBe('b.test moved back to the field');
  });

  it('disabled: no typing, no removing', () => {
    render(<ChipInput label="Domains" values={['a.test']} onChange={() => {}} disabled />);
    expect(input().disabled).toBe(true);
    expect((screen.getByRole('button', { name: 'Remove a.test' }) as HTMLButtonElement).disabled).toBe(true);
  });
});

describe('Select', () => {
  function Pick() {
    const [v, setV] = useState('');
    return (
      <>
        <label htmlFor="p">Pipeline</label>
        <Select id="p" value={v} options={[{ value: '', label: 'Server default' }, { value: 'quick', label: 'quick' }]} onValueChange={setV} />
        <output>{JSON.stringify(v)}</output>
      </>
    );
  }

  it('the trigger is 40px: 10px above and below a 14/18 line, inside its 1px edge', () => {
    render(<Pick />);
    const c = (screen.getByRole('combobox', { name: 'Pipeline' }).getAttribute('class') ?? '').split(/\s+/);
    expect(c).toEqual(expect.arrayContaining(['py-2.5', 'text-body/[18px]', 'border']));
    expect(c).not.toContain('text-body');
  });

  // The design's field row is a flex row with no cross-axis alignment: the
  // 12px chevron and the open ▴ sit at the top of the 18px text line.
  it('the chevron and the open ▴ sit at the top of the text line, not centred on it', () => {
    render(<Pick />);
    const trigger = screen.getByRole('combobox', { name: 'Pipeline' });
    const c = (el: Element) => (el.getAttribute('class') ?? '').split(/\s+/);
    expect(c(trigger)).toContain('items-start');
    expect(c(trigger)).not.toContain('items-center');
    const icon = trigger.querySelector('svg')!.parentElement!;
    expect(c(icon)).not.toContain('items-center');
  });

  it('closed, the trigger is edged in the field-edge colour, as typing fields are; not the light line', () => {
    render(<Pick />);
    const c = (screen.getByRole('combobox', { name: 'Pipeline' }).getAttribute('class') ?? '').split(/\s+/);
    expect(c).toContain('border-input');
    expect(c).not.toContain('border-border');
    // No hover edge: the light hover line would read lighter than the resting edge.
    expect(c).not.toContain('hover:border-border-strong');
  });

  // Open, the design's edge is 1.5px in the ring colour and the trigger 41px
  // tall. Chrome snaps a 1.5px border to 1 device pixel at 1x, so the edge
  // is a 1px border with a 0.5px inset line inside it, and half a pixel more
  // padding each side keeps the drawn height whatever the pixel ratio.
  it('open: a 1.5px ring-colour edge as a 1px border and a 0.5px inset line; 10.5px padding each side, so 41px tall', () => {
    render(<Pick />);
    const c = (screen.getByRole('combobox', { name: 'Pipeline' }).getAttribute('class') ?? '').split(/\s+/);
    expect(c).toEqual(
      expect.arrayContaining(['data-[state=open]:border-ring', 'data-[state=open]:shadow-[inset_0_0_0_0.5px_var(--ring)]', 'data-[state=open]:py-[10.5px]']),
    );
    expect(c).not.toContain('data-[state=open]:border-[1.5px]');
  });

  it('design values: open edge in the ring colour; closed a heavier chevron, open the text triangle ▴ 12/16; the list a white sheet with its own shadow; items 13/16', async () => {
    render(<Pick />);
    const trigger = screen.getByRole('combobox', { name: 'Pipeline' });
    const c = (el: Element) => (el.getAttribute('class') ?? '').split(/\s+/);
    expect(c(trigger)).toEqual(expect.arrayContaining(['group', 'data-[state=open]:border-ring']));
    const chevron = trigger.querySelector('svg')!;
    expect(chevron.getAttribute('stroke-width')).toBe('2.6');
    expect(c(chevron)).toContain('group-data-[state=open]:hidden');
    expect(c(chevron)).not.toContain('group-data-[state=open]:rotate-180');
    const up = trigger.querySelector('[data-slot="select-open-mark"]')!;
    expect(up.closest('[aria-hidden]')).toBeTruthy();
    expect(c(up)).toEqual(
      expect.arrayContaining(['hidden', 'group-data-[state=open]:inline', "before:content-['▴']", 'text-label/4', 'text-muted-foreground']),
    );
    await act(async () => {
      fireEvent.keyDown(trigger, { key: 'ArrowDown' });
    });
    const option = screen.getByRole('option', { name: 'quick' });
    expect(c(option)).toContain('text-small/4');
    const list = screen.getByRole('listbox');
    expect(c(list)).toEqual(expect.arrayContaining(['bg-secondary', 'shadow-elevation-pop']));
    expect(c(list.querySelector('[data-radix-select-viewport]')!)).not.toContain('py-1');
  });

  it('a combobox named by its label; the empty choice comes back as empty text', async () => {
    render(<Pick />);
    const trigger = screen.getByRole('combobox', { name: 'Pipeline' });
    expect(trigger.textContent).toBe('Server default');
    await act(async () => {
      fireEvent.keyDown(trigger, { key: 'ArrowDown' });
    });
    await act(async () => {
      fireEvent.click(screen.getByRole('option', { name: 'quick' }));
    });
    expect(screen.getByRole('status').textContent).toBe('"quick"');
    await act(async () => {
      fireEvent.keyDown(trigger, { key: 'ArrowDown' });
    });
    await act(async () => {
      fireEvent.click(screen.getByRole('option', { name: 'Server default' }));
    });
    expect(screen.getByRole('status').textContent).toBe('""');
  });
});
