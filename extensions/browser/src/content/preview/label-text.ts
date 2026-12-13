/**
 * The preview label's words, without React: the content script draws them
 * and the worker builds the dry-run label (S-17) from them.
 */
import type { CapturePreviewResponse } from '../../api/types';

/** Shown for a capture that names no pipeline: the server picks one from the content. */
export const DEFAULT_PIPELINE = 'default pipeline';

/**
 * Strategy names in plain words: the tiers the readable-page model reports
 * (`ReadableVia`) and the fetch steps a dry run names. A name not here is
 * shown as given.
 */
export const STRATEGY_WORDS: Readonly<Record<string, string>> = Object.freeze({
  selector: 'page section',
  readability: 'readable text',
  density: 'main text',
  body: 'whole page',
  url_fetcher: 'web page',
  github_repo_fetcher: 'GitHub repository',
});

/** `name` in plain words, or as given when the table has no entry. */
export function strategyWords(name: string): string {
  return Object.hasOwn(STRATEGY_WORDS, name) ? STRATEGY_WORDS[name] : name;
}

/** Longest "what the server fetches" in a label, in code points; longer is cut with an ellipsis. */
export const MAX_FETCHED_CHARS = 120;

function clip(text: string, max: number): string {
  const chars = Array.from(text);
  return chars.length <= max ? text : `${chars.slice(0, max - 1).join('')}…`;
}

const wordCount = (n: number): string => `~${n} ${n === 1 ? 'word' : 'words'}`;

/** "Will be ingested · <pipeline> · <strategy> · ~N words" for a page the extension extracts. */
export function ingestLabel({ pipeline, strategy, words }: { pipeline?: string; strategy: string; words: number }): string {
  return `Will be ingested · ${pipeline || DEFAULT_PIPELINE} · ${strategyWords(strategy)} · ${wordCount(words)}`;
}

/** The dry run's label (S-17) for a pipeline that fetches the page itself. */
export function serverLabel(preview: CapturePreviewResponse): string {
  const what = clip(preview.fetched.title || preview.fetched.source, MAX_FETCHED_CHARS);
  return `Will be ingested · ${preview.pipeline} · ${strategyWords(preview.strategy)} · ${wordCount(preview.word_estimate)} · fetched by the server: ${what}`;
}

/** The label for a pipeline that fetches the page itself when no dry run is sent (server not on this computer, URL not sent). */
export function serverLabelUnchecked(pipeline: string): string {
  return `Will be ingested · ${pipeline} · fetched by the server`;
}
