/**
 * The shared icon button: a 32px hit area around a 28px face, a 15px icon,
 * a required name that is also the tooltip, the tooltip on pointer hover
 * and on keyboard focus, a destructive variant drawn in red, a disabled
 * state in the disabled pair, and the focus ring 2px clear of the face.
 * Sizes are read through the real Tailwind build and the cascade.
 */
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { Pencil, Trash2 } from 'lucide-react';
import { IconButton } from './IconButton';
import { classesIn, installDomShims } from '../testing/dom';
import { resting } from '../testing/contrast';
import { buildCss, schemeRules } from '../testing/tailwind';

installDomShims();

const classesOf = (el: Element) => (el.getAttribute('class') ?? '').split(/\s+/);
const faceOf = (button: Element) => button.querySelector('[data-slot="icon-button-face"]')!;

/** Spacing steps as Tailwind writes them, in px (one step is 4px). */
function px(value: string | null): number {
  if (value == null) throw new Error('no value');
  const step = /^calc\(var\(--spacing\) \* ([\d.]+)\)$/.exec(value);
  if (step) return Number(step[1]) * 4;
  const plain = /^([\d.]+)px$/.exec(value);
  if (plain) return Number(plain[1]);
  throw new Error(`not a size: ${value}`);
}

async function restingOn(el: Element, root: Element, prop: string | string[]): Promise<string | null> {
  const css = schemeRules(await buildCss(classesIn(root)), 'light');
  return resting(el, prop, css);
}

describe('IconButton: name', () => {
  it('takes its accessible name from the label', () => {
    render(<IconButton icon={Pencil} label="Edit" />);
    expect(screen.getByRole('button', { name: 'Edit' })).toBeTruthy();
  });

  it('draws only the icon, hidden from assistive tech', () => {
    render(<IconButton icon={Pencil} label="Edit" />);
    const svg = screen.getByRole('button').querySelector('svg')!;
    expect(svg.getAttribute('aria-hidden')).toBe('true');
    expect(screen.getByRole('button').textContent).toBe('');
  });

  it('keeps the label as the name even when an aria-label slips past the types', () => {
    const smuggled = { 'aria-label': 'Other' } as object;
    render(<IconButton icon={Pencil} label="Edit" {...smuggled} />);
    expect(screen.getByRole('button').getAttribute('aria-label')).toBe('Edit');
  });

  it.each(['', '   '])('refuses a blank label at run time (%j)', (label) => {
    const quiet = jest.spyOn(console, 'error').mockImplementation(() => {});
    expect(() => render(<IconButton icon={Pencil} label={label} />)).toThrow('IconButton needs a label');
    quiet.mockRestore();
  });

  it('refuses a missing label, an aria-label or children at the type level', () => {
    // Checked by `tsc --noEmit` (the type gate); each line must stay an error.
    // @ts-expect-error label is required
    const noLabel = <IconButton icon={Pencil} />;
    // @ts-expect-error the label is the name; aria-label is not taken
    const ariaLabel = <IconButton icon={Pencil} label="Edit" aria-label="Other" />;
    // @ts-expect-error the icon is the only content
    const withChildren = <IconButton icon={Pencil} label="Edit">Edit</IconButton>;
    expect([noLabel, ariaLabel, withChildren]).toHaveLength(3);
  });
});

describe('IconButton: tooltip', () => {
  it('shows the label as a tooltip on keyboard focus, and Esc hides it', async () => {
    render(<IconButton icon={Pencil} label="Edit" />);
    const button = screen.getByRole('button');
    expect(screen.queryByRole('tooltip')).toBeNull();
    act(() => button.focus());
    expect((await screen.findByRole('tooltip')).textContent).toBe('Edit');
    fireEvent.keyDown(button, { key: 'Escape' });
    expect(screen.queryByRole('tooltip')).toBeNull();
  });

  it('shows the label as a tooltip on pointer hover', async () => {
    // Hiding it once the pointer moves away needs real pointer coordinates: the e2e checks that.
    render(<IconButton icon={Pencil} label="Edit" />);
    fireEvent.pointerMove(screen.getByRole('button'), { pointerType: 'mouse' });
    expect((await screen.findByRole('tooltip')).textContent).toBe('Edit');
  });

  it('is not described by its own tooltip, which only repeats the name', async () => {
    render(<IconButton icon={Pencil} label="Edit" />);
    const button = screen.getByRole('button');
    act(() => button.focus());
    await screen.findByRole('tooltip');
    expect(button.hasAttribute('aria-describedby')).toBe(false);
  });

  it('runs its click handler', () => {
    const onClick = jest.fn();
    render(<IconButton icon={Pencil} label="Edit" onClick={onClick} />);
    fireEvent.click(screen.getByRole('button'));
    expect(onClick).toHaveBeenCalledTimes(1);
  });
});

describe('IconButton: size', () => {
  it('has a 32px hit area around a 28px face', async () => {
    const { container } = render(<IconButton icon={Pencil} label="Edit" />);
    const button = screen.getByRole('button');
    const face = faceOf(button);
    expect(px(await restingOn(button, container, 'width'))).toBe(32);
    expect(px(await restingOn(button, container, 'height'))).toBe(32);
    expect(px(await restingOn(face, container, 'width'))).toBe(28);
    expect(px(await restingOn(face, container, 'height'))).toBe(28);
    // Centred: the face sits 2px inside the hit area on every side.
    expect(classesOf(button)).toEqual(expect.arrayContaining(['items-center', 'justify-center']));
  });

  it('keeps 4px between neighbouring faces even with no gap between buttons', async () => {
    const { container } = render(
      <div>
        <IconButton icon={Pencil} label="Edit" />
        <IconButton icon={Trash2} label="Delete" destructive />
      </div>,
    );
    const [a] = screen.getAllByRole('button');
    const hit = px(await restingOn(a, container, 'width'));
    const face = px(await restingOn(faceOf(a), container, 'width'));
    // Half the spare on each neighbour's side.
    expect(hit - face).toBeGreaterThanOrEqual(4);
  });

  it('draws the face at the field radius with a 1px line, and a 15px icon at a 2px stroke', async () => {
    const { container } = render(<IconButton icon={Pencil} label="Edit" />);
    const face = faceOf(screen.getByRole('button'));
    expect(await restingOn(face, container, 'border-radius')).toBe('var(--radius)');
    expect(await restingOn(face, container, ['border-width', 'border-style'])).not.toBeNull();
    expect(classesOf(face)).toContain('border');
    const svg = face.querySelector('svg')!;
    expect(px(await restingOn(svg, container, 'width'))).toBe(15);
    expect(svg.getAttribute('stroke-width')).toBe('2');
  });
});

describe('IconButton: variants and states', () => {
  it('neutral: a neutral line, the secondary fill, the surface hover and pressed fills, no red', () => {
    render(<IconButton icon={Pencil} label="Edit" />);
    const got = classesOf(faceOf(screen.getByRole('button')));
    expect(got).toEqual(
      expect.arrayContaining(['border-border', 'bg-secondary', 'text-secondary-foreground', 'group-hover:bg-accent', 'group-active:bg-accent-pressed']),
    );
    expect(got.filter((c) => /destructive/.test(c))).toEqual([]);
  });

  it('destructive: the error line and stroke, the error hover fill', () => {
    render(<IconButton icon={Trash2} label="Delete" destructive />);
    const button = screen.getByRole('button');
    expect(button.getAttribute('data-variant')).toBe('destructive');
    const got = classesOf(faceOf(button));
    expect(got).toEqual(
      expect.arrayContaining(['border-destructive-border', 'bg-secondary', 'text-destructive', 'group-hover:bg-destructive-bg']),
    );
    expect(got).not.toContain('border-border');
  });

  it('disabled: not operable, yet focusable with its tooltip, so its name stays findable', async () => {
    const onClick = jest.fn();
    const onSubmit = jest.fn((e: { preventDefault(): void }) => e.preventDefault());
    render(
      <form onSubmit={onSubmit}>
        <IconButton icon={Trash2} label="Delete" destructive disabled type="submit" onClick={onClick} />
      </form>,
    );
    const button = screen.getByRole('button', { name: 'Delete' }) as HTMLButtonElement;
    expect(button.getAttribute('aria-disabled')).toBe('true');
    // Not the native attribute: that would drop it from the tab order and keep its tooltip from ever showing.
    expect(button.disabled).toBe(false);
    fireEvent.click(button);
    expect(onClick).not.toHaveBeenCalled();
    expect(onSubmit).not.toHaveBeenCalled();
    act(() => button.focus());
    expect((await screen.findByRole('tooltip')).textContent).toBe('Delete');
  });

  it('disabled: runs none of its event handlers, not only the click', () => {
    const handlers = {
      onKeyDown: jest.fn(),
      onKeyUp: jest.fn(),
      onPointerDown: jest.fn(),
      onPointerUp: jest.fn(),
      onMouseDown: jest.fn(),
      onDoubleClick: jest.fn(),
    };
    render(<IconButton icon={Trash2} label="Delete" disabled {...handlers} />);
    const button = screen.getByRole('button');
    fireEvent.keyDown(button, { key: 'Enter' });
    fireEvent.keyUp(button, { key: 'Enter' });
    fireEvent.pointerDown(button);
    fireEvent.pointerUp(button);
    fireEvent.mouseDown(button);
    fireEvent.doubleClick(button);
    for (const [name, fn] of Object.entries(handlers)) expect([name, fn.mock.calls.length]).toEqual([name, 0]);
  });

  it('enabled: passes its other event handlers through', () => {
    const onKeyDown = jest.fn();
    const onPointerDown = jest.fn();
    render(<IconButton icon={Pencil} label="Edit" onKeyDown={onKeyDown} onPointerDown={onPointerDown} />);
    const button = screen.getByRole('button');
    fireEvent.keyDown(button, { key: 'Enter' });
    fireEvent.pointerDown(button);
    expect(onKeyDown).toHaveBeenCalledTimes(1);
    expect(onPointerDown).toHaveBeenCalledTimes(1);
  });

  it('disabled: the face in the disabled pair, no hover or pressed fill, never an opacity', () => {
    render(<IconButton icon={Trash2} label="Delete" destructive disabled />);
    const button = screen.getByRole('button');
    const got = classesOf(faceOf(button));
    expect(got).toEqual(expect.arrayContaining(['border-transparent', 'bg-disabled', 'text-disabled-foreground']));
    expect(got.filter((c) => /^group-(hover|active):/.test(c) || /destructive/.test(c))).toEqual([]);
    expect([...got, ...classesOf(button)].filter((c) => /opacity/.test(c))).toEqual([]);
    expect(classesOf(button)).toContain('cursor-not-allowed');
  });

  it('keyboard focus: the shared ring around the hit area, 2px clear of the face', async () => {
    const { container } = render(<IconButton icon={Pencil} label="Edit" />);
    const button = screen.getByRole('button');
    const got = classesOf(button);
    expect(got).toContain('focus-visible:focus-ring');
    expect(got).toContain('focus-visible:outline-offset-0');
    // The ring follows a radius 2px wider than the face's.
    expect(await restingOn(button, container, 'border-radius')).toBe('calc(var(--radius) + 2px)');
    // The hit area itself paints nothing: no fill on hover, pressed or disabled.
    expect(got).toEqual(expect.arrayContaining(['hover:bg-transparent', 'active:bg-transparent']));
  });

  it('places by className on the wrapper, never restyling the hit area', () => {
    render(<IconButton icon={Pencil} label="Edit" className="ml-auto" />);
    const button = screen.getByRole('button');
    expect(classesOf(button.parentElement!)).toContain('ml-auto');
    expect(classesOf(button)).not.toContain('ml-auto');
  });

  it('passes a type of button by default, so it never submits a form', () => {
    const onSubmit = jest.fn((e: { preventDefault(): void }) => e.preventDefault());
    render(
      <form onSubmit={onSubmit}>
        <IconButton icon={Pencil} label="Edit" />
      </form>,
    );
    fireEvent.click(screen.getByRole('button'));
    expect(onSubmit).not.toHaveBeenCalled();
  });
});
