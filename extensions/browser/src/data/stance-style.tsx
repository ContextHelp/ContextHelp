import { useEffect, useState, type ReactNode } from 'react';
import { StanceStyleProvider } from '../ui/composites/StancePicker';
import { STANCE_STYLE_DEFAULT, type StanceStyle } from '../ui/stance';

export interface LiveStanceStyleProps {
  /** The worker's settings service: the stance style is in its view. */
  settings: { get(): Promise<{ stanceStyle: StanceStyle }> };
  /** Calls back after any settings write (`settings:changed`); returns the unsubscribe. */
  watch(onChange: () => void): () => void;
  children?: ReactNode;
}

/**
 * The stance pickers below draw in the saved stance style: read from the
 * worker on mount and again after every settings write, so a style saved
 * in options (a tab, or the side panel's own) redraws them at once. Swatch
 * until the worker answers; a failed read keeps the style shown.
 */
export function LiveStanceStyle({ settings, watch, children }: LiveStanceStyleProps) {
  const [style, setStyle] = useState<StanceStyle>(STANCE_STYLE_DEFAULT);
  useEffect(() => {
    let live = true;
    const read = () =>
      void settings.get().then(
        (view) => {
          if (live) setStyle(view.stanceStyle);
        },
        () => undefined,
      );
    read();
    const off = watch(read);
    return () => {
      live = false;
      off();
    };
  }, [settings, watch]);
  return <StanceStyleProvider value={style}>{children}</StanceStyleProvider>;
}
