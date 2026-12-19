import type { ComponentProps, ComponentType, SVGProps } from 'react';
import { cn } from '../lib/cn';
import { Button } from '../primitives/button';
import { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger } from '../primitives/tooltip';

/** An icon component as lucide-react exports them. */
export type IconComponent = ComponentType<SVGProps<SVGSVGElement> & { strokeWidth?: number | string }>;

export type IconButtonProps = Omit<ComponentProps<'button'>, 'children' | 'aria-label' | 'aria-labelledby'> & {
  icon: IconComponent;
  /** The button's accessible name and its tooltip, in the same words. Required, never blank. */
  label: string;
  /** Placement in the row (margins, alignment): set on the wrapper around the button. */
  className?: string;
  /** Destroys something: the error colour for the line and the icon. */
  destructive?: boolean;
  /** No face fill or line at rest, a 14px glyph in the secondary ink (the in-page card's Close); hover and press fill it as usual. */
  quiet?: boolean;
  /** The 1px line at rest and no face fill (the panel header's gear); hover and press fill it as usual. */
  hollow?: boolean;
  /**
   * Not operable now. Set as aria-disabled, not the native attribute: the
   * button stays in the tab order and keeps its tooltip, so an icon that
   * cannot be used still says what it is. None of the on* handlers run
   * while it is set, as with the native attribute.
   */
  disabled?: boolean;
  /* Declared so passing them is a type error: JSX lets undeclared hyphenated names through. */
  'aria-label'?: never;
  'aria-labelledby'?: never;
};

/*
 * The face is what the eye sees (28px, radius 8, 1px line); the button
 * around it is the 32px hit area and paints nothing itself. Neighbouring
 * buttons with no gap still keep 4px between faces. The focus ring sits on
 * the hit area's edge, so it clears the face by 2px and follows a radius
 * 2px wider.
 */
export const ICON_BUTTON_HIT = 'group size-8 items-center justify-center rounded-lg focus-visible:outline-offset-0 hover:bg-transparent active:bg-transparent';

export const ICON_BUTTON_FACE = 'pointer-events-none flex size-7 items-center justify-center rounded-md border transition-colors motion-reduce:transition-none';

/** The props without their event handlers (on*): what a disabled button still passes on. */
function withoutHandlers<P extends object>(props: P): P {
  return Object.fromEntries(Object.entries(props).filter(([key]) => !/^on[A-Z]/.test(key))) as P;
}

export const ICON_BUTTON_TONE = {
  neutral: 'border-border bg-secondary text-secondary-foreground group-hover:border-border-strong group-hover:bg-accent group-active:bg-accent-pressed',
  hollow: 'border-border bg-transparent text-secondary-foreground group-hover:border-border-strong group-hover:bg-accent group-active:bg-accent-pressed',
  quiet: 'border-transparent bg-transparent text-muted-foreground group-hover:border-border-strong group-hover:bg-accent group-active:bg-accent-pressed',
  destructive: 'border-destructive-border bg-secondary text-destructive group-hover:bg-destructive-bg group-active:bg-destructive-bg',
  disabled: 'border-transparent bg-disabled text-disabled-foreground',
} as const;

/**
 * A button that shows only an icon: a 28px face in a 32px hit area, its
 * label shown as a tooltip on pointer hover and keyboard focus and given as
 * its accessible name. For row and header actions; primary actions and
 * destructive confirms stay text buttons.
 */
export function IconButton({
  icon: Icon,
  label,
  destructive = false,
  quiet = false,
  hollow = false,
  disabled = false,
  className,
  type = 'button',
  onClick,
  ...props
}: IconButtonProps) {
  if (!label?.trim()) throw new Error('IconButton needs a label: it is the only name the button has.');
  const tone = destructive ? 'destructive' : quiet ? 'quiet' : hollow ? 'hollow' : 'neutral';
  return (
    <TooltipProvider>
      <Tooltip>
        {/*
          The trigger is a wrapper, not the button: Radix describes its trigger by the
          open tooltip, and the browser would then read the name twice. Focus and
          pointer events reach the wrapper from the button.
        */}
        <TooltipTrigger asChild>
          <span data-slot="icon-button" className={cn('inline-flex shrink-0', className)}>
            <Button
              type={type}
              variant="ghost"
              size="icon-sm"
              {...(disabled ? withoutHandlers(props) : props)}
              aria-label={label}
              aria-disabled={disabled || undefined}
              data-variant={tone}
              className={cn(ICON_BUTTON_HIT, disabled && 'cursor-not-allowed')}
              onClick={(e) => {
                // Also keeps a submit button from submitting.
                if (disabled) e.preventDefault();
                else onClick?.(e);
              }}
            >
              <span data-slot="icon-button-face" className={cn(ICON_BUTTON_FACE, ICON_BUTTON_TONE[disabled ? 'disabled' : tone])}>
                <Icon aria-hidden className={tone === 'quiet' ? 'size-[14px]' : 'size-[15px]'} strokeWidth={2} />
              </span>
            </Button>
          </span>
        </TooltipTrigger>
        {/* 8px between the tooltip and the face, which sits 2px inside the hit area. */}
        <TooltipContent sideOffset={6}>{label}</TooltipContent>
      </Tooltip>
    </TooltipProvider>
  );
}
