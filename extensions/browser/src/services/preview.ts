import { defineService } from '@exo/messaging';

/**
 * The ingest preview (FR-23) for the tab the capture form shows, served by
 * the worker to extension pages. The form holds the tab while it would
 * capture the page and releases it on submit, another kind, another tab
 * or when it closes; the worker shows the preview on the page while any
 * holder keeps it. Nothing about the page comes back.
 */
export interface PreviewService {
  /** The form shows `tabId`: preview it. `shown` is false for a page never captured, or none drawn. */
  hold(tabId: number): Promise<{ shown: boolean }>;
  /** The form no longer shows `tabId`; the preview comes off when no other holder keeps it. */
  release(tabId: number): Promise<void>;
}

export const previewService = defineService<PreviewService>('preview');
