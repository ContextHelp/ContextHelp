/** Worker refusals the page shows as they come: each carries fixed, URL-free text. */
const REFUSALS = new Set(['CaptureRefused', 'CaptureOff', 'StagingFull', 'DraftTooLarge', 'NothingToInclude']);

/**
 * The page-facing text of a refusal: worker refusals carry fixed, URL-free
 * text; anything else reads as `fallback`.
 */
export function refusalText(e: unknown, fallback = 'Nothing was captured. Try again.'): string {
  const name = typeof e === 'object' && e !== null ? (e as { name?: unknown }).name : undefined;
  if (REFUSALS.has(name as string) && e instanceof Error) return e.message;
  return fallback;
}
