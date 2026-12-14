import { useMutation, useQuery } from '@tanstack/react-query';
import { useState } from 'react';
import { describeError } from '../api/errors';
import { isLimitReached } from '../services/contracts';
import type { CarryInput, PendingView } from '../services/pending';
import { useActiveProfile } from './hooks';
import { keys } from './keys';
import { useData } from './provider';

/**
 * How often an open sidebar reads the tab's pending captures again: the
 * page stages them from the content script, which tells no extension page.
 * A local read in the worker; nothing reaches the server.
 */
export const PENDING_REFRESH_MS = 1_500;

export interface PendingState {
  /** The tab's pending captures; null when there are none. */
  view: PendingView | null;
  isLoading: boolean;
  error: unknown;
  /** Why the last action failed (a daily limit refusal says what is left today). */
  failure: string | null;
  /** × on one capture; the worker also clears its mark on the page. */
  remove(captureId: string): Promise<void>;
  discardAll(): Promise<void>;
  setCarry(carry: CarryInput): Promise<void>;
  /** "Capture N"; `confirmed`: the user said yes to more than 50 items at once. */
  capture(confirmed?: boolean): Promise<void>;
  /** The Scope block's "All M on this page": the page's item picker stages the rest; `confirmed` as for `capture`. */
  selectAllItems(confirmed?: boolean): Promise<void>;
}

/**
 * The pending captures of the page in `tabId` and what the sidebar does
 * with them. Read again at once when the session's profile switches: the
 * footer names the worker's target, which follows it (FR-22).
 */
export function usePending(tabId: number | undefined): PendingState {
  const { source, client } = useData();
  const { profile } = useActiveProfile();
  const pending = source.pending;
  const enabled = !!pending && tabId !== undefined;
  const q = useQuery(
    {
      queryKey: keys.pending(tabId ?? -1, profile),
      queryFn: () => pending!.forTab(tabId!),
      enabled,
      refetchInterval: PENDING_REFRESH_MS,
    },
    client,
  );
  const [failure, setFailure] = useState<string | null>(null);
  const act = useMutation(
    {
      mutationFn: (run: () => Promise<unknown>) => run(),
      onSettled: () => client.invalidateQueries({ queryKey: keys.captures() }),
    },
    client,
  );
  const view = enabled ? (q.data ?? null) : null;
  const run = (op: (v: PendingView) => Promise<unknown>) => async () => {
    if (!view) return;
    setFailure(null);
    try {
      await act.mutateAsync(() => op(view));
    } catch (e) {
      setFailure(isLimitReached(e) ? (e as Error).message : describeError(e));
    }
  };
  return {
    view,
    isLoading: enabled && q.isLoading,
    error: enabled ? q.error : null,
    failure,
    remove: (captureId) => run((v) => pending!.remove(v.sittingId, captureId))(),
    discardAll: run((v) => pending!.discardAll(v.sittingId)),
    setCarry: (carry) => run((v) => pending!.carry(v.sittingId, carry))(),
    capture: (confirmed) => run((v) => pending!.capture(v.sittingId, confirmed ? { confirmed } : undefined))(),
    selectAllItems: (confirmed) => run((v) => pending!.selectAllItems(v.sittingId, confirmed ? { confirmed } : undefined))(),
  };
}
