import { useList } from '../../data/hooks';
import { Card, CardContent, CardHeader } from '../../ui/primitives/card';
import { Skeleton } from '../../ui/primitives/skeleton';
import { ObjectList } from './ListSection';
import { ReadError, ViewTitle } from './shared';

/** A saved list (`#/lists/:id`); unsupported until the server has lists. */
export function ListView({ id }: { id: string }) {
  const l = useList(id);
  if (!l.supported) {
    return <p className="py-2 text-sm text-muted-foreground">Lists are not available on this server.</p>;
  }
  if (l.error) return <ReadError error={l.error} />;
  return (
    <Card className="gap-3 py-4">
      <CardHeader className="px-4">
        {l.data ? <ViewTitle>{l.data.title}</ViewTitle> : <Skeleton role="status" aria-label="Loading" className="h-5 w-1/2" />}
      </CardHeader>
      <CardContent className="px-4">
        <ObjectList label="Objects" rows={l.items} empty="This list is empty." />
      </CardContent>
    </Card>
  );
}
