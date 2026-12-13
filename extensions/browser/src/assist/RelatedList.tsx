import { useId } from 'react';
import { Help, LABEL } from '../entrypoints/sidepanel/capture/field';
import { RelatedList as ObjectList } from '../ui/composites/RelatedList';
import { toSummaries, type RelatedAnswer } from './related';

/** Why similar rows are missing: the server's embedder is hosted and no opt-in exists yet (FR-17 amendment). */
export const HOSTED_EMBEDDER =
  "Similar captures are left out: this server's embedder is hosted, so the page title and what you typed are not sent.";
/** Why similar rows are missing: the server has not named its embedder (the probe failed), so it may be hosted. */
export const UNKNOWN_EMBEDDER =
  'Similar captures are left out: this server has not said which embedder it uses yet, so the page title and what you typed are not sent.';
/** Lookups are off in options. */
export const LOOKUPS_OFF = 'Turn on lookups in Options to see related captures.';
/** The server is not local: remote lookups have no opt-in yet. */
export const REMOTE_OFF = 'Related captures are shown for a local server only.';

export interface RelatedSectionProps {
  answer: RelatedAnswer | undefined;
  isLoading: boolean;
  /** Open a related object in this surface; the form keeps its draft. */
  onOpen: (objectId: string) => void;
}

/**
 * The form's Related section (FR-19): up to five object rows, same source
 * first, each with its reason and the caller's stance bar. Says why when
 * lookups are off or similar rows are left out; shows nothing for a page
 * that is never looked up, or while there is no answer (a failed read
 * included: related never blocks the capture).
 */
export function RelatedSection({ answer, isLoading, onOpen }: RelatedSectionProps) {
  const id = useId();
  if (answer?.status === 'off' && answer.reason === 'page') return null;
  if (!answer && !isLoading) return null;
  return (
    <section aria-labelledby={`${id}-label`} className="grid gap-2 text-sm">
      <span id={`${id}-label`} className={LABEL}>
        Related
      </span>
      {answer?.status === 'off' ? (
        <Help>{answer.reason === 'remote' ? REMOTE_OFF : LOOKUPS_OFF}</Help>
      ) : (
        <>
          <ObjectList
            label="Related captures"
            items={answer ? toSummaries(answer.rows) : []}
            loading={isLoading}
            empty="Nothing related yet."
            onOpen={onOpen}
          />
          {answer?.withheld === 'hosted' && <Help>{HOSTED_EMBEDDER}</Help>}
          {answer?.withheld === 'unknown' && <Help>{UNKNOWN_EMBEDDER}</Help>}
        </>
      )}
    </section>
  );
}
