import { cn, ELEVATIONS, TYPE_SCALE } from './cn';

declare const require: (id: string) => unknown;
declare const __dirname: string;
const { readFileSync } = require('node:fs') as { readFileSync(p: string, e: 'utf8'): string };
const { join } = require('node:path') as { join(...p: string[]): string };

describe('cn', () => {
  it('keeps a type-scale size beside a text colour', () => {
    expect(cn('text-body text-muted-foreground')).toBe('text-body text-muted-foreground');
    expect(cn('text-destructive text-caption')).toBe('text-destructive text-caption');
  });

  it('a later size wins over an earlier one, scale or stock', () => {
    expect(cn('text-sm text-body')).toBe('text-body');
    expect(cn('text-label text-title')).toBe('text-title');
    expect(cn('text-h1 text-xs')).toBe('text-xs');
  });

  it('a later colour still wins over an earlier one', () => {
    expect(cn('text-body text-foreground text-muted-foreground')).toBe('text-body text-muted-foreground');
  });

  it('knows every size the theme defines', () => {
    const theme = readFileSync(join(__dirname, '..', 'theme.css'), 'utf8');
    const sizes = [...theme.matchAll(/^\s*--text-([\w-]+?):/gm)].map((m) => m[1]).filter((n) => !n.includes('--'));
    expect([...TYPE_SCALE].sort()).toEqual(sizes.sort());
  });

  it('an elevation replaces a stock shadow, either way round', () => {
    expect(cn('shadow-sm shadow-elevation-card')).toBe('shadow-elevation-card');
    expect(cn('shadow-lg shadow-elevation-pop')).toBe('shadow-elevation-pop');
    expect(cn('shadow-elevation-bar shadow-none')).toBe('shadow-none');
  });

  it('an elevation keeps a shadow colour beside it', () => {
    expect(cn('shadow-elevation-card shadow-foreground')).toBe('shadow-elevation-card shadow-foreground');
  });

  it('knows every elevation the theme defines', () => {
    const theme = readFileSync(join(__dirname, '..', 'theme.css'), 'utf8');
    const shadows = [...theme.matchAll(/^\s*--shadow-([\w-]+?):/gm)].map((m) => m[1]);
    expect([...ELEVATIONS].sort()).toEqual(shadows.sort());
  });
});
