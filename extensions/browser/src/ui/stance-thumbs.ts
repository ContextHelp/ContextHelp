import { getAppearance, registerAppearance, registerIcon, type IconShape } from '@exo/rating';
import { ratingCss } from '@exo/rating/styles';

/**
 * The default stance style, thumbs and faces: thumbs up at agree, a smile,
 * a level mouth, a frown, thumbs down at disagree, as the design draws them
 * (24 grid, stroke 2, in the stance colour). Registered with the shared
 * rating control as the `thumbs` appearance: the face appearance with these
 * icons, under every rule the face set has (tile, stroke colour, hover,
 * tooltip). The registries are per bundle, so each page and the content
 * script that draws a picker imports this module.
 */
const EYES = 'M9 9.5h.01M15 9.5h.01';
const RING: IconShape = ['circle', { cx: 12, cy: 12, r: 10 }];

export const THUMBS_ICONS: ReadonlyArray<readonly [string, readonly IconShape[]]> = [
  [
    'stance-thumbs-up',
    [
      [
        'path',
        {
          d: 'M7 10v12M15 5.88 14 10h5.83a2 2 0 0 1 1.92 2.56l-2.33 8A2 2 0 0 1 17.5 22H4a2 2 0 0 1-2-2v-8a2 2 0 0 1 2-2h2.76a2 2 0 0 0 1.79-1.11L12 2a3.13 3.13 0 0 1 3 3.88Z',
        },
      ],
    ],
  ],
  ['stance-smile', [RING, ['path', { d: `M8.5 14c1 1.4 2.2 2 3.5 2s2.5-.6 3.5-2${EYES}` }]]],
  ['stance-meh', [RING, ['path', { d: `M8.5 15.5h7${EYES}` }]]],
  ['stance-frown', [RING, ['path', { d: `M8.5 16.5c1-1.4 2.2-2 3.5-2s2.5.6 3.5 2${EYES}` }]]],
  [
    'stance-thumbs-down',
    [
      [
        'path',
        {
          d: 'M17 14V2M9 18.12 10 14H4.17a2 2 0 0 1-1.92-2.56l2.33-8A2 2 0 0 1 6.5 2H20a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2h-2.76a2 2 0 0 0-1.79 1.11L12 22a3.13 3.13 0 0 1-3-3.88Z',
        },
      ],
    ],
  ],
];

/** The face set's rules, written again for `thumbs` (each selector list cut to its face selectors). */
function thumbsCss(base: string): string {
  const out: string[] = [];
  for (const [, selectors, body] of base.matchAll(/([^{}]+)\{([^{}]*)\}/g)) {
    const face = selectors
      .split(',')
      .map((s) => s.trim())
      .filter((s) => s.includes('[data-appearance=face]'));
    if (face.length > 0) out.push(`${face.map((s) => s.replaceAll('[data-appearance=face]', '[data-appearance=thumbs]')).join(',\n')} {${body}}`);
  }
  return out.join('\n');
}

if (!getAppearance('thumbs')) {
  for (const [name, shapes] of THUMBS_ICONS) registerIcon(name, shapes);
  const face = getAppearance('face')!;
  registerAppearance({
    id: 'thumbs',
    defaults: THUMBS_ICONS.map(([icon]) => ({ icon })),
    render: face.render,
    css: thumbsCss(ratingCss()),
  });
}
