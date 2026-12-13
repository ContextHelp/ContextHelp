import { useObject } from '../../data/hooks';
import { toObjectSummary } from '../../data/view';
import { TagChips } from '../../ui/composites/TagChips';
import { Badge } from '../../ui/primitives/badge';
import { Card, CardContent, CardHeader } from '../../ui/primitives/card';
import { Skeleton } from '../../ui/primitives/skeleton';
import { isCapturable } from '../../url/normalize';
import { ReadError, ViewTitle } from './shared';

/** One knowledge object (`#/objects/:id`): title, type, summary, tags, source. */
export function ObjectView({ id }: { id: string }) {
  const o = useObject(id);
  if (o.error) return <ReadError error={o.error} />;
  if (!o.data) return <Skeleton role="status" aria-label="Loading" className="h-24 w-full" />;
  const row = toObjectSummary(o.data);
  const summary = o.data.summaries?.find((s) => s.trim())?.trim();
  const rest = summary?.split('\n').slice(1).join('\n').trim();
  return (
    <Card className="gap-3 py-4">
      <CardHeader className="px-4">
        <div className="flex min-w-0 items-center gap-2">
          <Badge variant="secondary" className="shrink-0 font-mono">
            {row.type}
          </Badge>
          <ViewTitle>{row.title}</ViewTitle>
        </div>
      </CardHeader>
      <CardContent className="flex flex-col gap-3 px-4 text-sm">
        {rest && <p className="whitespace-pre-line text-muted-foreground">{rest}</p>}
        {/* The source is server data: only an http(s) URL becomes a link. */}
        {isCapturable(row.source) ? (
          <a
            href={row.source}
            target="_blank"
            rel="noreferrer noopener"
            className="max-w-full truncate text-xs text-muted-foreground underline-offset-2 hover:underline"
          >
            {row.source}
          </a>
        ) : (
          row.source && <span className="max-w-full truncate text-xs text-muted-foreground">{row.source}</span>
        )}
        <TagChips label="Tags" chips={(row.tags ?? []).map((t) => ({ value: `#${t}`, state: 'accepted' }))} />
      </CardContent>
    </Card>
  );
}
