import { useId, useState, type ReactNode } from 'react';
import type { KnowledgeObject } from '../../api/types';
import { usePageRelated, useThisPage, useUiLink } from '../../data/hooks';
import { toObjectSummary } from '../../data/view';
import type { PageBlock } from '../../data/source';
import { RelatedList } from '../../ui/composites/RelatedList';
import { SearchBox } from '../../ui/composites/SearchBox';
import { TagChips } from '../../ui/composites/TagChips';
import { Badge } from '../../ui/primitives/badge';
import { Button } from '../../ui/primitives/button';
import { Card, CardContent, CardHeader } from '../../ui/primitives/card';
import { Skeleton } from '../../ui/primitives/skeleton';
import { useNavigate } from '../router';
import { HOME, MAX_PARAM } from '../targets';
import { ReadError, ViewTitle } from './shared';

/** Why the page or its related rows were not looked up, as the sidebar says it (FR-10); nothing more about the page is sent. */
export const BLOCK_REASON: Record<PageBlock, string> = {
  'no-tab': 'No page in this window.',
  incognito: 'This page is not looked up: it is in a private window.',
  'lookups-off': 'Page lookups are off. Turn them on in options to see what you saved from this page.',
  'remote-server': 'Page lookups stay off for a server that is not on this computer.',
  'no-grant': 'Page lookups are off: the browser did not allow reading the address of your tabs.',
  'not-lookable': 'This page is not looked up: it is not a web page, or its address carries a key that looks like a secret.',
  domain: 'This site is not looked up: your domain lists leave it out.',
  'history-recorded':
    'Lookups are off for this server: it does not confirm that it skips search history for them. Update the server.',
  changed: 'A setting or the page changed while it was being looked up. Try again.',
  'not-this-page': 'Nothing related shown: that capture is not from the page in this tab.',
};

/**
 * Related, for a page not captured yet: no rows, and why. Related rows come
 * from a captured object's mentions; the page's title is not sent to find
 * similar pages (ADR-092 rule 8).
 */
export const UNCAPTURED_RELATED = 'Nothing related until this page is captured: its title is not sent to find others.';

/** Prefix of an entity mention URI; the rest is the entity slug. */
const ENTITY_URI = 'ctxt://entity/';

/** The slug of an entity mention (`ctxt://entity/<slug>`, or `@slug`); null for anything else. */
export function mentionSlug(mention: string): string | null {
  const slug = mention.startsWith(ENTITY_URI) ? mention.slice(ENTITY_URI.length) : mention.startsWith('@') ? mention.slice(1) : '';
  return slug && slug.length <= MAX_PARAM ? slug : null;
}

/** A page section: a card named by its heading. */
function Section({ title, children }: { title: string; children: ReactNode }) {
  const id = useId();
  return (
    <Card role="region" aria-labelledby={id} className="gap-3 py-4">
      <CardHeader className="px-4">
        <ViewTitle id={id}>{title}</ViewTitle>
      </CardHeader>
      <CardContent className="flex min-w-0 flex-col gap-3 px-4 text-sm">{children}</CardContent>
    </Card>
  );
}

/** Why nothing was looked up, in the section it stands for. */
function Reason({ block }: { block: PageBlock }) {
  return (
    <p role="status" className="py-2 text-sm text-muted-foreground">
      {BLOCK_REASON[block]}
    </p>
  );
}

/** "Open in dpkms UI", only when the server serves its UI (probed once per panel session). */
export function UiLink() {
  const href = useUiLink();
  if (!href) return null;
  return (
    <a
      href={href}
      target="_blank"
      rel="noreferrer noopener"
      className="text-xs text-muted-foreground underline-offset-2 hover:underline"
    >
      Open in dpkms UI
    </a>
  );
}

/** The sidebar's search box: results open in the panel (`#/browse?q=`); the worker reads the profile. */
export function PageSearch() {
  const navigate = useNavigate();
  const [draft, setDraft] = useState('');
  return <SearchBox value={draft} onChange={setDraft} maxLength={MAX_PARAM} onSubmit={(q) => navigate({ kind: 'browse', q })} />;
}

function PageObject({ object, clip }: { object: KnowledgeObject; clip: boolean }) {
  const navigate = useNavigate();
  const row = toObjectSummary(object);
  const mentions = (object.mentions ?? []).map(mentionSlug).filter((s): s is string => s !== null);
  return (
    <>
      <div className="flex min-w-0 flex-wrap items-center gap-2">
        <Badge variant="secondary" className="shrink-0 font-mono">
          {row.type}
        </Badge>
        <Button
          type="button"
          variant="link"
          size="sm"
          className="min-w-0 shrink justify-start px-0 font-medium text-foreground"
          onClick={() => navigate({ kind: 'object', id: object.id })}
        >
          <span className="truncate">{row.title}</span>
        </Button>
      </div>
      <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
        {object.status && <Badge variant="outline">{object.status}</Badge>}
        <span>{object.profile_id ? `Profile: ${object.profile_id}` : 'Global'}</span>
      </div>
      <TagChips label="Tags" chips={(row.tags ?? []).map((t) => ({ value: `#${t}`, state: 'accepted' }))} />
      {mentions.length > 0 && (
        <ul aria-label="Mentions" className="flex flex-wrap gap-1.5">
          {mentions.map((slug) => (
            <li key={slug}>
              <Button
                type="button"
                variant="outline"
                size="sm"
                className="font-mono text-xs"
                onClick={() => navigate({ kind: 'entity', slug })}
              >
                @{slug}
              </Button>
            </li>
          ))}
        </ul>
      )}
      <div className="flex flex-wrap items-center gap-2">
        {clip && (
          <Button type="button" variant="outline" size="sm" onClick={() => navigate(HOME)}>
            Capture this page
          </Button>
        )}
        <UiLink />
      </div>
    </>
  );
}

function RelatedSection({ objectId }: { objectId: string }) {
  const navigate = useNavigate();
  const related = usePageRelated(objectId);
  if (!related.supported) return null;
  return (
    <Section title="Related">
      {related.error != null ? (
        <ReadError error={related.error} />
      ) : related.data?.blocked ? (
        <Reason block={related.data.blocked} />
      ) : (
        <RelatedList
          label="Related"
          items={(related.data?.items ?? []).map((o) => toObjectSummary(o))}
          loading={related.isLoading}
          empty="Nothing related yet."
          onOpen={(id) => navigate({ kind: 'object', id })}
        />
      )}
    </Section>
  );
}

/**
 * The page in the active tab (FR-11): what was captured from it (title,
 * tags, status, profile, mentions that open their entity and backlinks)
 * and objects related by its mentions. A page not captured yet shows its
 * title and an empty Related section saying why: its title is never sent
 * before a capture (ADR-092 rule 8). When the page is not looked up, the reason (FR-10) and
 * nothing else: no request about it was made. `clip` adds the way back to the
 * capture form (views other than the form itself).
 */
export function ThisPageSections({ clip = false }: { clip?: boolean }) {
  const navigate = useNavigate();
  const page = useThisPage();
  if (!page.supported) return null;
  const view = page.data;
  return (
    <>
      <Section title="This page">
        {page.error != null ? (
          <ReadError error={page.error} />
        ) : !view ? (
          <Skeleton role="status" aria-label="Loading" className="h-16 w-full" />
        ) : view.blocked ? (
          <Reason block={view.blocked} />
        ) : view.object ? (
          <PageObject object={view.object} clip={clip} />
        ) : (
          <>
            <p className="py-2 text-sm text-muted-foreground">Not captured yet.</p>
            {view.title && <p className="min-w-0 break-words text-xs text-muted-foreground">{view.title}</p>}
            {clip && (
              <Button type="button" variant="outline" size="sm" className="self-start" onClick={() => navigate(HOME)}>
                Capture this page
              </Button>
            )}
          </>
        )}
      </Section>
      {view && !view.blocked && view.object && <RelatedSection objectId={view.object.id} />}
      {view && !view.blocked && !view.object && (
        <Section title="Related">
          <RelatedList label="Related" items={[]} empty={UNCAPTURED_RELATED} />
        </Section>
      )}
    </>
  );
}
