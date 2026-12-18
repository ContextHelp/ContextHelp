/**
 * The values the design gives the panel's type, fields, kind tabs and
 * chips, held at the class (and token) level they are set at.
 */
import { render, screen } from '@testing-library/react';
import { Autocomplete } from './composites/Autocomplete';
import { TagChips } from './composites/TagChips';
import { Input } from './primitives/input';
import { Textarea } from './primitives/textarea';
import { Tabs, TabsList, TabsTrigger } from './primitives/tabs';
import { installDomShims } from './testing/dom';
import { schemeVars } from './testing/tailwind';

installDomShims();

declare const __dirname: string;
declare const require: (id: string) => unknown;
const { readFileSync } = require('node:fs') as { readFileSync(p: string, e: 'utf8'): string };
const { join } = require('node:path') as { join(...p: string[]): string };
const TOKENS = readFileSync(join(__dirname, 'tokens.css'), 'utf8');

const cls = (el: Element) => el.className.split(/\s+/);

describe('panel design values', () => {
  it('the success banner edge has its own token: the design value, and in dark the success colour at 35% written out', () => {
    expect(schemeVars(TOKENS, 'light').get('--success-border')).toBe('#b9e0c9');
    expect(schemeVars(TOKENS, 'dark').get('--success-border')).toBe('#285644');
  });

  it('kind tabs: 12/16 regular, semibold when picked; 2px apart; 7px tall padding', () => {
    render(
      <Tabs value="a">
        <TabsList>
          <TabsTrigger value="a">A</TabsTrigger>
          <TabsTrigger value="b">B</TabsTrigger>
        </TabsList>
      </Tabs>,
    );
    const list = cls(screen.getByRole('tablist'));
    expect(list).toContain('data-[variant=default]:gap-0.5');
    const tab = cls(screen.getByRole('tab', { name: 'A' }));
    expect(tab).toEqual(expect.arrayContaining(['group-data-[variant=default]/tabs-list:text-label', 'group-data-[variant=default]/tabs-list:font-normal', 'group-data-[variant=default]/tabs-list:data-[state=active]:font-semibold', 'group-data-[variant=default]/tabs-list:py-[7px]']));
  });

  it('fields: 40 tall, no shadow; the note field does not resize', () => {
    render(
      <>
        <Input aria-label="hints" />
        <Textarea aria-label="note" />
      </>,
    );
    const input = cls(screen.getByRole('textbox', { name: 'hints' }));
    expect(input).toEqual(expect.arrayContaining(['h-10', 'py-2.5']));
    expect(input).not.toContain('shadow-xs');
    const note = cls(screen.getByRole('textbox', { name: 'note' }));
    expect(note).toContain('resize-none');
    expect(note).not.toContain('shadow-xs');
  });

  it('field labels: 12/16 semibold; a label may carry a quiet aside', () => {
    render(<Autocomplete label="Note" aside="(optional, private to you)" value="" onChange={() => {}} items={[]} onQuery={() => {}} />);
    const label = document.querySelector('label')!;
    expect(cls(label)).toEqual(expect.arrayContaining(['text-label', 'font-semibold']));
    expect(label.textContent).toBe('Note (optional, private to you)');
    expect(cls(label.querySelector('span')!)).toEqual(expect.arrayContaining(['font-normal', 'text-muted-foreground']));
  });

  it('a suggested chip: ink text, 4px by 9px', () => {
    render(<TagChips label="Suggested" chips={[{ value: '#reading', state: 'suggested' }]} onAccept={() => {}} onDismiss={() => {}} />);
    const chip = document.querySelector('[data-slot="badge"]')!;
    expect(cls(chip)).toEqual(expect.arrayContaining(['text-foreground', 'py-1', 'px-[9px]']));
    expect(cls(chip)).not.toContain('text-muted-foreground');
  });
});
