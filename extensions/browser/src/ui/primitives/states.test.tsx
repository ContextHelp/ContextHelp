/**
 * The interaction states of the shared primitives: the primary button in the accent with its own hover
 * and pressed fills; the secondary button on --secondary with a line,
 * surface-hover and surface-pressed fills; destroy as an outline in red
 * (red only for destroy); disabled in the disabled pair, never faded with
 * opacity; keyboard focus as one solid ring with a gap on every control;
 * the selected kind tab on the raised fill; fields on the surface fill;
 * the switch off, on, focused and disabled. Resting paint is read through
 * the real Tailwind build and the cascade; hover and pressed (states
 * jsdom cannot hold) through the utilities each variant carries.
 */
import { fireEvent, render, screen } from '@testing-library/react';
import { Badge } from './badge';
import { Button } from './button';
import { Checkbox } from './checkbox';
import { Input } from './input';
import { RadioGroup, RadioGroupItem } from './radio-group';
import { ScrollArea } from './scroll-area';
import { Switch } from './switch';
import { Tabs, TabsContent, TabsList, TabsTrigger } from './tabs';
import { TagChips } from '../composites/TagChips';
import { Textarea } from './textarea';
import { Toggle } from './toggle';
import { classesIn, installDomShims } from '../testing/dom';
import { resting } from '../testing/contrast';
import { buildCss, schemeRules } from '../testing/tailwind';

installDomShims();

declare const require: (id: string) => unknown;
declare const __dirname: string;
const { readFileSync, readdirSync } = require('node:fs') as {
  readFileSync(p: string, e: 'utf8'): string;
  readdirSync(p: string): string[];
};
const { join } = require('node:path') as { join(...p: string[]): string };

const classesOf = (el: Element) => (el.getAttribute('class') ?? '').split(/\s+/);

/** The value `prop` rests at on `el`, built from the classes under `root`. */
async function restingOn(el: Element, root: Element, prop: string | string[]): Promise<string | null> {
  const css = schemeRules(await buildCss(classesIn(root.parentElement ?? root)), 'light');
  return resting(el, prop, css);
}

describe('buttons', () => {
  it.each([
    ['default', ['bg-primary', 'text-primary-foreground', 'hover:bg-primary-hover', 'active:bg-primary-pressed']],
    [
      'outline',
      ['bg-secondary', 'text-secondary-foreground', 'border-border', 'hover:bg-accent', 'hover:border-border-strong', 'active:bg-accent-pressed', 'active:border-border-strong'],
    ],
    [
      'secondary',
      ['bg-secondary', 'text-secondary-foreground', 'border-border', 'hover:bg-accent', 'hover:border-border-strong', 'active:bg-accent-pressed'],
    ],
    ['destructive', ['bg-secondary', 'text-destructive', 'border-destructive-border', 'hover:bg-destructive-bg', 'active:bg-destructive-bg']],
    ['ghost', ['hover:bg-accent', 'active:bg-accent-pressed']],
    ['link', ['text-primary-strong']],
  ] as const)('%s carries its rest, hover and pressed fills', (variant, want) => {
    render(<Button variant={variant}>Go</Button>);
    const got = classesOf(screen.getByRole('button'));
    for (const c of want) expect(got).toContain(c);
  });

  it('only destroy is drawn in red', () => {
    const variants = ['default', 'outline', 'secondary', 'ghost', 'link'] as const;
    for (const v of variants) {
      const { unmount } = render(<Button variant={v}>Go</Button>);
      expect(classesOf(screen.getByRole('button')).filter((c) => /destructive/.test(c) && !/aria-invalid/.test(c))).toEqual([]);
      unmount();
    }
  });

  it('rests at the accent fill and the field radius', async () => {
    const { container } = render(<Button>Capture</Button>);
    const b = screen.getByRole('button');
    expect(await restingOn(b, container, ['background', 'background-color'])).toBe('var(--primary)');
    expect(await restingOn(b, container, 'border-radius')).toBe('var(--radius)');
  });

  it.each(['default', 'outline', 'destructive', 'ghost'] as const)(
    'disabled %s is the disabled pair, not faded',
    async (variant) => {
      const { container } = render(
        <Button variant={variant} disabled>
          Save
        </Button>,
      );
      const b = screen.getByRole('button');
      expect(await restingOn(b, container, 'color')).toBe('var(--disabled-foreground)');
      if (variant !== 'ghost') expect(await restingOn(b, container, ['background', 'background-color'])).toBe('var(--disabled)');
      expect([null, '1']).toContain(await restingOn(b, container, 'opacity'));
    },
  );
});

describe('keyboard focus', () => {
  // One ring everywhere: the focus-ring utility (theme.css) on :focus-visible.
  it.each([
    ['button', () => render(<Button>Go</Button>), 'button'],
    ['input', () => render(<Input aria-label="x" />), 'textbox'],
    ['textarea', () => render(<Textarea aria-label="x" />), 'textbox'],
    ['checkbox', () => render(<Checkbox aria-label="x" />), 'checkbox'],
    ['switch', () => render(<Switch aria-label="x" />), 'switch'],
    ['toggle', () => render(<Toggle aria-label="x">x</Toggle>), 'button'],
    [
      'radio',
      () =>
        render(
          <RadioGroup aria-label="x">
            <RadioGroupItem value="a" aria-label="a" />
          </RadioGroup>,
        ),
      'radio',
    ],
    [
      'tab',
      () =>
        render(
          <Tabs defaultValue="a">
            <TabsList>
              <TabsTrigger value="a">A</TabsTrigger>
            </TabsList>
          </Tabs>,
        ),
      'tab',
    ],
  ] as const)('%s shows the focus ring and no other focus paint', (_name, mount, role) => {
    mount();
    const got = classesOf(screen.getByRole(role));
    expect(got).toContain('focus-visible:focus-ring');
    expect(got.filter((c) => /^focus-visible:(ring|border|outline)/.test(c))).toEqual([]);
  });

  it('badges show the same ring', () => {
    render(<Badge tabIndex={0}>b</Badge>);
    expect(classesOf(screen.getByText('b'))).toContain('focus-visible:focus-ring');
  });

  it('a tab panel, focusable by Tab, shows the ring', () => {
    render(
      <Tabs defaultValue="a">
        <TabsList>
          <TabsTrigger value="a">A</TabsTrigger>
        </TabsList>
        <TabsContent value="a">panel</TabsContent>
      </Tabs>,
    );
    expect(classesOf(screen.getByRole('tabpanel'))).toContain('focus-visible:focus-ring');
  });

  it("a chip's buttons show the ring, inside the chip's clipped edge", () => {
    render(
      <TagChips
        label="Tags"
        chips={[
          { value: 'a', state: 'accepted' },
          { value: 'b', state: 'suggested' },
        ]}
        onRemove={() => {}}
        onAccept={() => {}}
        onDismiss={() => {}}
      />,
    );
    const buttons = screen.getAllByRole('button');
    expect(buttons.length).toBeGreaterThan(0);
    for (const b of buttons) expect(classesOf(b)).toEqual(expect.arrayContaining(['focus-visible:focus-ring', 'focus-visible:-outline-offset-2']));
  });

  it('a scroll region draws its ring inside its edge: the root clips anything outside', () => {
    const { container } = render(
      <ScrollArea className="h-10">
        <p>long</p>
      </ScrollArea>,
    );
    const viewport = container.querySelector('[data-slot=scroll-area-viewport]')!;
    expect(classesOf(viewport)).toEqual(expect.arrayContaining(['focus-visible:focus-ring', 'focus-visible:-outline-offset-2']));
  });

  // No shared piece keeps the old shadow ring or fades a disabled state.
  const UI = join(__dirname, '..');
  const sources = ['primitives', 'composites'].flatMap((dir) =>
    readdirSync(join(UI, dir))
      .filter((f) => f.endsWith('.tsx') && !f.includes('.test.'))
      .map((f) => [`${dir}/${f}`, readFileSync(join(UI, dir, f), 'utf8')] as const),
  );
  it.each(sources)('%s: no ring-shadow focus, no faded disabled state', (_f, src) => {
    expect(src.match(/\bfocus(-visible)?:ring-[\w/[\]-]+/g) ?? []).toEqual([]);
    expect(src.match(/\b(disabled|aria-disabled|data-\[disabled[^\]]*\]):opacity-\d+/g) ?? []).toEqual([]);
  });
});

describe('fields', () => {
  it.each([
    ['input', () => render(<Input aria-label="x" />)],
    ['textarea', () => render(<Textarea aria-label="x" />)],
  ] as const)('%s sits on the surface fill, disabled in the disabled pair', async (_n, mount) => {
    const { container } = mount();
    const f = screen.getByRole('textbox');
    expect(await restingOn(f, container, ['background', 'background-color'])).toBe('var(--card)');
    const got = classesOf(f);
    expect(got).toEqual(expect.arrayContaining(['disabled:bg-disabled', 'disabled:text-disabled-foreground']));
    expect(got).not.toContain('disabled:opacity-50');
  });
});

describe('kind tabs', () => {
  it('the selected tab sits on the raised fill, the others on the list', async () => {
    const { container } = render(
      <Tabs defaultValue="a">
        <TabsList>
          <TabsTrigger value="a">Page</TabsTrigger>
          <TabsTrigger value="b">Selection</TabsTrigger>
        </TabsList>
      </Tabs>,
    );
    const [on, off] = screen.getAllByRole('tab');
    expect(await restingOn(on, container, ['background', 'background-color'])).toBe('var(--raised)');
    expect(await restingOn(off, container, 'color')).toBe('var(--muted-foreground)');
    expect(classesOf(off)).toContain('group-data-[variant=default]/tabs-list:hover:bg-accent');
  });

  // As drawn: the selected kind tab is the raised (white) fill alone, no
  // bar under it; 30px tall in the list's 3px padding. Forced colours drop
  // fills, so there (only) it keeps a 2px Highlight edge under it.
  it('the selected tab is the raised fill only: no bar under it', async () => {
    const { container } = render(
      <Tabs defaultValue="a">
        <TabsList>
          <TabsTrigger value="a">Page</TabsTrigger>
          <TabsTrigger value="b">Selection</TabsTrigger>
        </TabsList>
      </Tabs>,
    );
    const [on, off] = screen.getAllByRole('tab');
    expect(await restingOn(on, container, 'background-color')).toBe('var(--raised)');
    expect(await restingOn(on, container, 'border-bottom-width')).toBeNull();
    expect(await restingOn(on, container, 'border-bottom-color')).toBeNull();
    expect(await restingOn(on, container, 'border-color')).toBe('transparent');
    expect(await restingOn(off, container, 'border-color')).toBe('transparent');
    expect(classesOf(on)).toContain('group-data-[variant=default]/tabs-list:h-full');
    expect(classesOf(on)).toContain('forced-colors:group-data-[variant=default]/tabs-list:data-[state=active]:border-b-[Highlight]');
  });

  // The raised fill on the list is too faint to show the state alone (under 3:1, see the
  // token contrast tests): the label shows it, in ink and semibold; the others muted, regular.
  it('the selected tab is told apart by its label, not by its fill alone', async () => {
    const { container } = render(
      <Tabs defaultValue="a">
        <TabsList>
          <TabsTrigger value="a">Page</TabsTrigger>
          <TabsTrigger value="b">Selection</TabsTrigger>
        </TabsList>
      </Tabs>,
    );
    const [on, off] = screen.getAllByRole('tab');
    expect(on.getAttribute('aria-selected')).toBe('true');
    expect(await restingOn(on, container, 'color')).toBe('var(--foreground)');
    expect(await restingOn(off, container, 'color')).toBe('var(--muted-foreground)');
    expect(await restingOn(on, container, 'font-weight')).toBe('var(--font-weight-semibold)');
    expect(await restingOn(off, container, 'font-weight')).toBe('var(--font-weight-normal)');
  });
});

describe('checkbox and radio', () => {
  it('unchecked: the field edge', async () => {
    const { container } = render(
      <div>
        <Checkbox aria-label="c" />
        <RadioGroup aria-label="r">
          <RadioGroupItem value="a" aria-label="a" />
        </RadioGroup>
      </div>,
    );
    expect(await restingOn(screen.getByRole('checkbox'), container, 'border-color')).toBe('var(--input)');
    expect(await restingOn(screen.getByRole('radio'), container, 'border-color')).toBe('var(--input)');
  });

  it('a checked box: the accent fill inside an edge in the link colour', async () => {
    const { container } = render(<Checkbox aria-label="c" defaultChecked />);
    const c = screen.getByRole('checkbox');
    expect(await restingOn(c, container, 'border-color')).toBe('var(--primary-strong)');
    expect(await restingOn(c, container, ['background', 'background-color'])).toBe('var(--primary)');
  });

  it('a checked radio: edge and dot in the link colour', async () => {
    const { container } = render(
      <RadioGroup aria-label="r" defaultValue="a">
        <RadioGroupItem value="a" aria-label="a" />
      </RadioGroup>,
    );
    const r = screen.getByRole('radio');
    expect(await restingOn(r, container, 'border-color')).toBe('var(--primary-strong)');
    expect(await restingOn(r.querySelector('svg')!, container, 'fill')).toBe('var(--primary-strong)');
  });

  it('a checked radio, disabled: the disabled pair, not the link colour', async () => {
    const { container } = render(
      <RadioGroup aria-label="r" defaultValue="a" disabled>
        <RadioGroupItem value="a" aria-label="a" />
      </RadioGroup>,
    );
    const r = screen.getByRole('radio');
    expect(await restingOn(r, container, 'border-color')).toBe('var(--disabled)');
    expect(await restingOn(r.querySelector('svg')!, container, 'fill')).toBe('var(--disabled-foreground)');
  });
});

describe('nav tabs (line)', () => {
  const nav = () =>
    render(
      <Tabs defaultValue="a">
        <TabsList variant="line" aria-label="Views">
          <TabsTrigger value="a">Capture</TabsTrigger>
          <TabsTrigger value="b">Recent</TabsTrigger>
        </TabsList>
      </Tabs>,
    );

  it('the selected tab in ink and semibold, the other in the muted ink at regular weight', async () => {
    const { container } = nav();
    const [on, off] = screen.getAllByRole('tab');
    expect(await restingOn(on, container, 'color')).toBe('var(--foreground)');
    expect(await restingOn(off, container, 'color')).toBe('var(--muted-foreground)');
    expect(await restingOn(on, container, 'font-weight')).toBe('var(--font-weight-semibold)');
    expect(await restingOn(off, container, 'font-weight')).toBe('var(--font-weight-normal)');
    // No fill, selected or not.
    expect(await restingOn(on, container, ['background', 'background-color'])).toBe('transparent');
  });

  it('a full-width bar on a 1px line; each tab 40px tall, its 2px underline on that line', async () => {
    const { container } = nav();
    const list = screen.getByRole('tablist', { name: 'Views' });
    expect(classesOf(list)).toEqual(expect.arrayContaining(['w-full', 'border-b', 'border-border', 'p-0', 'gap-5']));
    const [on] = screen.getAllByRole('tab');
    expect(classesOf(on)).toEqual(expect.arrayContaining(['group-data-[variant=line]/tabs-list:h-10', 'group-data-[variant=line]/tabs-list:after:bottom-0']));
    expect(await restingOn(on, container, 'height')).toBe('calc(var(--spacing) * 10)');
  });

  it('each label sits 10px under the bar top, as the design: no edge of its own, 10px above, from the top', async () => {
    const { container } = nav();
    for (const tab of screen.getAllByRole('tab')) {
      expect(await restingOn(tab, container, 'border-width')).toBe('0px');
      expect(await restingOn(tab, container, 'align-items')).toBe('flex-start');
      expect(await restingOn(tab, container, 'padding-top')).toBe('calc(var(--spacing) * 2.5)');
    }
  });
});

describe('switch', () => {
  it('is a switch that flips on click', () => {
    const changes: boolean[] = [];
    render(<Switch aria-label="Review queued captures" onCheckedChange={(v) => changes.push(v)} />);
    const s = screen.getByRole('switch', { name: 'Review queued captures' });
    expect(s.getAttribute('aria-checked')).toBe('false');
    fireEvent.click(s);
    expect(s.getAttribute('aria-checked')).toBe('true');
    expect(changes).toEqual([true]);
  });

  it('off: strong line track; on: ink track; the thumb is the raised white (the page paints no ground)', async () => {
    const { container, rerender } = render(<Switch aria-label="x" />);
    const track = () => screen.getByRole('switch');
    const thumb = () => container.querySelector('[data-slot=switch-thumb]')!;
    expect(await restingOn(track(), container, ['background', 'background-color'])).toBe('var(--border-strong)');
    expect(await restingOn(thumb(), container, ['background', 'background-color'])).toBe('var(--raised)');
    rerender(<Switch aria-label="x" checked />);
    expect(await restingOn(track(), container, ['background', 'background-color'])).toBe('var(--foreground)');
  });

  it('off: the track has an edge in the field edge colour (3:1); on and disabled: none', async () => {
    const edge = /^inset 0 0 0 1px var\(.*--input\b/;
    const { container, rerender } = render(<Switch aria-label="x" />);
    const track = () => screen.getByRole('switch');
    expect(await restingOn(track(), container, '--tw-shadow')).toMatch(edge);
    rerender(<Switch aria-label="x" checked />);
    expect(await restingOn(track(), container, '--tw-shadow')).not.toMatch(edge);
    rerender(<Switch aria-label="x" disabled />);
    expect(await restingOn(track(), container, '--tw-shadow')).not.toMatch(edge);
  });

  it('off: the thumb has the same edge, so its place on the track shows (3:1 on the thumb)', async () => {
    const edge = /^0 0 0 1px var\(.*--input\b/;
    const { container, rerender } = render(<Switch aria-label="x" />);
    const thumb = () => container.querySelector('[data-slot=switch-thumb]')!;
    expect(await restingOn(thumb(), container, '--tw-shadow')).toMatch(edge);
    rerender(<Switch aria-label="x" checked />);
    expect(await restingOn(thumb(), container, '--tw-shadow')).not.toMatch(edge);
    rerender(<Switch aria-label="x" disabled />);
    expect(await restingOn(thumb(), container, '--tw-shadow')).not.toMatch(edge);
  });

  it('a checked checkbox, disabled: the disabled fill, not the accent', async () => {
    const { container } = render(<Checkbox aria-label="x" disabled defaultChecked />);
    const c = screen.getByRole('checkbox');
    expect(await restingOn(c, container, ['background', 'background-color'])).toBe('var(--disabled)');
  });

  it('disabled: the disabled fill, not faded', async () => {
    const { container } = render(<Switch aria-label="x" disabled />);
    const s = screen.getByRole('switch');
    expect((s as HTMLButtonElement).disabled).toBe(true);
    expect(await restingOn(s, container, ['background', 'background-color'])).toBe('var(--disabled)');
    expect([null, '1']).toContain(await restingOn(s, container, 'opacity'));
  });

  it('is 40 by 24 with a 20 thumb', () => {
    const { container } = render(<Switch aria-label="x" />);
    expect(classesOf(screen.getByRole('switch'))).toEqual(expect.arrayContaining(['h-6', 'w-10', 'rounded-full', 'p-0.5']));
    expect(classesOf(container.querySelector('[data-slot=switch-thumb]')!)).toEqual(expect.arrayContaining(['size-5', 'rounded-full']));
  });
});

describe('status badges', () => {
  it.each([
    ['ok', 'bg-success-bg', 'text-success'],
    ['warn', 'bg-warning-bg', 'text-warning'],
    ['err', 'bg-destructive-bg', 'text-destructive'],
  ] as const)('the %s status badge: its status colour on its status fill', (variant, fill, text) => {
    render(<Badge variant={variant}>s</Badge>);
    const got = classesOf(screen.getByText('s'));
    expect(got).toEqual(expect.arrayContaining([fill, text]));
  });
});
