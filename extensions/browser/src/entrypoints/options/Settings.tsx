import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { watchSettingsChanged } from '../../data/settings-events';
import { BROWSER } from '../../env/build';
import { settingsService } from '../../services/settings';
import { NavCard } from '../../ui/composites/NavCard';
import { Alert, AlertDescription } from '../../ui/primitives/alert';
import { Button } from '../../ui/primitives/button';
import type { SettingsView } from '../../worker/settings';
import { DefaultsPage } from './DefaultsPage';
import { OpenInPage } from './OpenInPage';
import { PrivacyPage } from './PrivacyPage';
import { ServerPage } from './ServerPage';
import { SettingsHeader } from './SettingsPage';
import { sentence } from './shared';
import { defaultsSummary, openInSummary, privacySummary, serversSummary } from './summaries';

/** A page of settings, as opened from their root. */
export type SettingsPageName = 'servers' | 'defaults' | 'open-in' | 'privacy';
type Page = SettingsPageName;

const PAGES: readonly { page: Page; title: string; summary: (v: SettingsView) => string }[] = [
  { page: 'servers', title: 'Servers', summary: serversSummary },
  { page: 'defaults', title: 'Defaults', summary: defaultsSummary },
  { page: 'open-in', title: 'Open ctxt in', summary: (v) => openInSummary(v, BROWSER) },
  { page: 'privacy', title: 'Privacy', summary: privacySummary },
];

export interface SettingsProps {
  /** Leave settings (the panel's Back); without it the root has no Back (the options page). */
  onClose?: () => void;
  /** Opened on this page (focus on its title), not on the root; its Back goes to the root. */
  page?: SettingsPageName;
}

/**
 * Settings: a root listing the pages, each row with what the page holds
 * now, and one page at a time with its own Save. Back on a page returns
 * to the root with focus on that page's row; unsaved edits on the page
 * are dropped. A settings write from anywhere (another page, the panel,
 * the worker) reads them again; settings that cannot be read show why,
 * with Retry. The side panel and the options page both mount it; its
 * width comes from the container. Opened on a page (`page`), Back from
 * it goes to the root as from any page.
 */
export function Settings({ onClose, page: start }: SettingsProps) {
  const settings = useMemo(() => settingsService.get(), []);
  const [view, setView] = useState<SettingsView | null>(null);
  const [failed, setFailed] = useState<unknown>(null);
  const [page, setPage] = useState<Page | null>(start ?? null);
  const back = useRef<Page | null>(null);
  const rows = useRef<Partial<Record<Page, HTMLButtonElement | null>>>({});

  const load = useCallback(() => {
    settings.get().then(
      (v) => {
        setView(v);
        setFailed(null);
      },
      (err: unknown) => setFailed(err instanceof Error ? err : new Error(String(err ?? 'no answer'))),
    );
  }, [settings]);

  useEffect(() => {
    load();
    return watchSettingsChanged(load);
  }, [load]);

  // Back from a page: focus its row (after the root's heading took it).
  useEffect(() => {
    if (page !== null || back.current === null) return;
    rows.current[back.current]?.focus();
    back.current = null;
  }, [page]);

  const unread =
    failed === null ? null : (
      <div className="flex min-w-0 flex-col gap-2 px-4 pt-4">
        <Alert variant="destructive">
          <AlertDescription>
            <p>Settings could not be read.</p>
            <p className="break-words">{sentence(failed)}</p>
          </AlertDescription>
        </Alert>
        <Button type="button" variant="outline" size="sm" className="self-start" onClick={load}>
          Retry
        </Button>
      </div>
    );

  // Nothing read yet: why, or nothing while the first read runs. A later
  // read that fails keeps the view read before, with why above it.
  if (!view) {
    if (unread === null) return null;
    return (
      <div className="flex min-w-0 flex-col pb-4">
        <SettingsHeader title="Settings" onBack={onClose} autoFocus={onClose !== undefined} />
        {unread}
      </div>
    );
  }

  const toRoot = () => {
    back.current = page;
    setPage(null);
  };
  const props = { view, onSaved: setView, onBack: toRoot };

  switch (page) {
    case 'servers':
      return <ServerPage {...props} />;
    case 'defaults':
      return <DefaultsPage {...props} />;
    case 'open-in':
      return <OpenInPage {...props} />;
    case 'privacy':
      return <PrivacyPage {...props} />;
  }

  return (
    <div className="flex min-w-0 flex-col">
      {/* In the panel, opening settings moves focus to their title; the options page leaves focus where the page load puts it, and Back from a page focuses that page's row. */}
      <SettingsHeader title="Settings" onBack={onClose} autoFocus={onClose !== undefined && back.current === null} />
      {unread}
      <nav aria-label="Settings pages" className="flex min-w-0 flex-col gap-2.5 p-4">
        {PAGES.map((p) => (
          <NavCard
            key={p.page}
            ref={(el) => {
              rows.current[p.page] = el;
            }}
            title={p.title}
            summary={p.summary(view)}
            onClick={() => setPage(p.page)}
          />
        ))}
      </nav>
    </div>
  );
}
