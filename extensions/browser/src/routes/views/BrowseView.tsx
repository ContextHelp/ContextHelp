import { useState } from 'react';
import { useSearch } from '../../data/hooks';
import { SearchBox } from '../../ui/composites/SearchBox';
import { useNavigate } from '../router';
import { MAX_PARAM } from '../targets';
import { ObjectList } from './ListSection';

/** Search results for `q` (`#/browse?q=`); a new query moves the route. */
export function BrowseView({ q }: { q: string }) {
  const navigate = useNavigate();
  const [draft, setDraft] = useState(q);
  const results = useSearch(q);
  return (
    <div className="flex flex-col gap-3">
      <SearchBox
        value={draft}
        onChange={setDraft}
        busy={results.isLoading}
        maxLength={MAX_PARAM}
        onSubmit={(next) => navigate({ kind: 'browse', q: next })}
      />
      {q && results.supported && <ObjectList label="Results" rows={results} empty="No results." />}
    </div>
  );
}
