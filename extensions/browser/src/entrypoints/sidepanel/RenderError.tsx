import { Component, type ErrorInfo, type ReactNode } from 'react';
import { redact } from '@ideacrafters/redact';
import { Alert, AlertDescription } from '../../ui/primitives/alert';
import { Button } from '../../ui/primitives/button';

/** The longest error text the view shows, in code points. */
const MAX_TEXT = 300;

/** A URL's scheme and host, its userinfo, and the query and fragment the view drops. */
const URL_PARTS = /\b([a-z][a-z0-9+.-]*:\/\/)(?:[^\s/@?#]*@)?([^\s?#]*)(?:\?[^\s#]*)?(?:#\S*)?/gi;

/**
 * What the error view says about `error`: its name and message, with any
 * URL cut to scheme, host and path (no credentials, query or fragment) and
 * known secrets redacted as captures are; cut to `MAX_TEXT`.
 */
export function renderErrorText(error: unknown): string {
  const raw =
    error instanceof Error
      ? `${error.name}: ${error.message}`
      : typeof error === 'string'
        ? error
        : '';
  const text = redact(raw.replace(URL_PARTS, '$1$2')).text.trim();
  if (text === '') return 'Something went wrong. Reload to try again.';
  const cps = [...text];
  return cps.length > MAX_TEXT ? `${cps.slice(0, MAX_TEXT).join('')}…` : text;
}

export interface RenderErrorBoundaryProps {
  children: ReactNode;
  /** The Reload control; the page reloads by default. */
  reload?: () => void;
}

/**
 * Catches a render error below it: the panel shows the error view with
 * the error's text and a Reload control instead of going blank, and the
 * error is logged once (the shown text and the component stack).
 */
export class RenderErrorBoundary extends Component<RenderErrorBoundaryProps, { error: unknown; caught: boolean }> {
  state = { error: undefined as unknown, caught: false };

  static getDerivedStateFromError(error: unknown) {
    return { error, caught: true };
  }

  componentDidCatch(error: unknown, info: ErrorInfo) {
    console.error('panel: render:', renderErrorText(error), info.componentStack ?? '');
  }

  render() {
    if (!this.state.caught) return this.props.children;
    const reload = this.props.reload ?? (() => window.location.reload());
    return (
      <div className="flex w-full min-w-0 flex-col gap-2 p-3">
        <Alert variant="destructive">
          <AlertDescription>
            <p>The panel could not show this view.</p>
            <p className="break-words">{renderErrorText(this.state.error)}</p>
          </AlertDescription>
        </Alert>
        <Button type="button" variant="outline" size="sm" className="self-start" onClick={reload}>
          Reload
        </Button>
      </div>
    );
  }
}
