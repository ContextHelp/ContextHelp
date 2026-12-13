/**
 * HTML to markdown for captured content, and the payload cap (NFR-4).
 * Pure string transforms: the caller picks the region to convert.
 */
import TurndownService from 'turndown';

/** Page and element markdown is capped at 512 KiB of UTF-8 (NFR-4). */
export const MAX_MARKDOWN_BYTES = 512 * 1024;
export const TRUNCATION_MARKER = '\n\n[truncated by ctxt-browser]';

/** Elements that never carry captured content. */
const DROPPED = new Set([
  'SCRIPT', 'STYLE', 'NOSCRIPT', 'TEMPLATE', 'IFRAME', 'OBJECT', 'EMBED', 'CANVAS',
  'VIDEO', 'AUDIO', 'SVG', 'FORM', 'BUTTON', 'INPUT', 'SELECT', 'TEXTAREA', 'DIALOG',
  'NAV', 'FOOTER', 'ASIDE',
]);

/** Whether the conversion leaves `el` out, whatever it holds. */
export const isDroppedElement = (el: Element): boolean => DROPPED.has(el.nodeName.toUpperCase());

/** Cell markdown on one line, pipes escaped. */
function cellText(service: TurndownService, cell: HTMLTableCellElement): string {
  return service
    .turndown(cell.innerHTML)
    .replace(/\s*\n+\s*/g, ' ')
    .replace(/\|/g, '\\|')
    .trim();
}

/** Pipe table with the first row as header; short rows padded. */
function tableMarkdown(service: TurndownService, table: HTMLTableElement): string {
  const rows = Array.from(table.rows)
    .filter((row) => row.closest('table') === table)
    .map((row) => Array.from(row.cells).map((cell) => cellText(service, cell)));
  if (rows.length === 0) return '';
  const width = Math.max(...rows.map((r) => r.length));
  const line = (cells: string[]) =>
    `| ${[...cells, ...Array(width - cells.length).fill('')].join(' | ')} |`;
  const out = [line(rows[0]), line(Array(width).fill('---')), ...rows.slice(1).map(line)];
  const caption = table.caption?.textContent?.replace(/\s+/g, ' ').trim();
  return `\n\n${caption ? `${caption}\n\n` : ''}${out.join('\n')}\n\n`;
}

function createService(): TurndownService {
  const service = new TurndownService({
    headingStyle: 'atx',
    codeBlockStyle: 'fenced',
    bulletListMarker: '-',
    emDelimiter: '_',
  });
  // Cells are converted by a second instance so the outer table rule does
  // not recurse into itself for nested markup.
  const cells = new TurndownService({ headingStyle: 'atx', codeBlockStyle: 'fenced', emDelimiter: '_' });
  for (const s of [service, cells]) s.remove((node) => DROPPED.has(node.nodeName.toUpperCase()));
  service.addRule('table', {
    filter: 'table',
    replacement: (_content, node) => tableMarkdown(cells, node as HTMLTableElement),
  });
  return service;
}

let shared: TurndownService | undefined;

/** Convert an HTML fragment to markdown. */
export function htmlToMarkdown(html: string): string {
  shared ??= createService();
  return shared.turndown(html);
}

export interface CappedMarkdown {
  markdown: string;
  truncated: boolean;
}

/** UTF-8 length of one code point. */
const utf8Width = (cp: number): number => (cp < 0x80 ? 1 : cp < 0x800 ? 2 : cp < 0x10000 ? 3 : 4);

/**
 * Keep `markdown` within `limit` UTF-8 bytes, marker included. The cut
 * lands on a character boundary.
 */
export function capMarkdown(markdown: string, limit = MAX_MARKDOWN_BYTES): CappedMarkdown {
  // Cheap exit: every UTF-16 unit is at most 3 UTF-8 bytes.
  if (markdown.length * 3 <= limit) return { markdown, truncated: false };
  const budget = Math.max(0, limit - TRUNCATION_MARKER.length);
  let used = 0;
  let cut = -1;
  let i = 0;
  for (const ch of markdown) {
    used += utf8Width(ch.codePointAt(0)!);
    if (cut < 0 && used > budget) cut = i;
    if (used > limit) return { markdown: markdown.slice(0, cut) + TRUNCATION_MARKER, truncated: true };
    i += ch.length;
  }
  return { markdown, truncated: false };
}
