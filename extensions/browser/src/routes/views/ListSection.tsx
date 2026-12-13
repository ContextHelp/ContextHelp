import type { KnowledgeObject } from '../../api/types';
import type { PagedLoadable } from '../../data/hooks';
import { toObjectSummary } from '../../data/view';
import { RelatedList } from '../../ui/composites/RelatedList';
import { useNavigate } from '../router';
import { MoreButton, ReadError } from './shared';

/** A paged list of objects; a row opens its object in this surface. */
export function ObjectList({
  label,
  rows,
  empty,
}: {
  label: string;
  rows: PagedLoadable<KnowledgeObject>;
  empty: string;
}) {
  const navigate = useNavigate();
  if (rows.error) return <ReadError error={rows.error} />;
  return (
    <div className="flex flex-col gap-1">
      <RelatedList
        label={label}
        items={(rows.data ?? []).map((o) => toObjectSummary(o))}
        loading={rows.isLoading}
        empty={empty}
        onOpen={(id) => navigate({ kind: 'object', id })}
      />
      {rows.hasMore && <MoreButton onClick={rows.fetchMore} />}
    </div>
  );
}
