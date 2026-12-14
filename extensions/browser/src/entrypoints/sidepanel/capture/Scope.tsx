import type { PendingScope } from '../../../services/pending';
import { Button } from '../../../ui/primitives/button';

/**
 * The Scope block of the pending list (FR-24, M5), while list items are
 * pending: "N selected · All M on this page", and "All across pages", not
 * available yet (its own task). M comes from the page's item picker; with
 * no answer from the page, the count stands alone and "all" is off; it is
 * off too while the panel asks before more than 50 items.
 */
export function Scope({ scope, onSelectAll, asking = false }: { scope: PendingScope; onSelectAll: () => void; asking?: boolean }) {
  const { selected, onPage } = scope;
  return (
    <section aria-label="Scope" className="flex min-w-0 flex-wrap items-center gap-2">
      <span className="text-sm font-medium text-foreground">{selected} selected</span>
      <span aria-hidden className="text-xs text-muted-foreground">
        ·
      </span>
      <Button
        type="button"
        variant="outline"
        size="sm"
        disabled={onPage === undefined || selected >= onPage || asking}
        onClick={onSelectAll}
      >
        {onPage === undefined ? 'All on this page' : `All ${onPage} on this page`}
      </Button>
      <Button type="button" variant="ghost" size="sm" disabled>
        All across pages
      </Button>
    </section>
  );
}
