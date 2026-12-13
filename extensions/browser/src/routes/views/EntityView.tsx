import { useEntity } from '../../data/hooks';
import { Card, CardContent, CardDescription, CardHeader } from '../../ui/primitives/card';
import { ObjectList } from './ListSection';
import { ReadError, ViewTitle } from './shared';

/** An entity and the objects that mention it (`#/entities/:slug`). */
export function EntityView({ slug }: { slug: string }) {
  const e = useEntity(slug);
  return (
    <Card className="gap-3 py-4">
      <CardHeader className="px-4">
        <ViewTitle>{e.data?.title || slug}</ViewTitle>
        <CardDescription className="font-mono text-xs">@{slug}</CardDescription>
      </CardHeader>
      <CardContent className="px-4">
        {e.error ? (
          <ReadError error={e.error} />
        ) : (
          e.backlinks.supported && <ObjectList label="Backlinks" rows={e.backlinks} empty="Nothing links here yet." />
        )}
      </CardContent>
    </Card>
  );
}
