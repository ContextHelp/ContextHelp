import * as React from 'react';
import { cva, type VariantProps } from 'class-variance-authority';
import { cn } from '../lib/cn';
import { Tabs as TabsPrimitive } from 'radix-ui';

function Tabs({
  className,
  orientation = 'horizontal',
  ...props
}: React.ComponentProps<typeof TabsPrimitive.Root>) {
  return (
    <TabsPrimitive.Root
      data-slot="tabs"
      data-orientation={orientation}
      orientation={orientation}
      className={cn('group/tabs flex gap-2 data-[orientation=horizontal]:flex-col', className)}
      {...props}
    />
  );
}

const tabsListVariants = cva(
  'group/tabs-list inline-flex w-fit items-center justify-center rounded-lg p-[3px] text-muted-foreground group-data-[orientation=horizontal]/tabs:h-9 group-data-[orientation=vertical]/tabs:h-fit group-data-[orientation=vertical]/tabs:flex-col data-[variant=line]:rounded-none',
  {
    variants: {
      variant: {
        default: 'bg-muted data-[variant=default]:gap-0.5',
        // Nav tabs: a full-width bar on a 1px line, tabs 20px apart.
        line: 'w-full justify-start gap-5 border-b border-border bg-transparent p-0 group-data-[orientation=horizontal]/tabs:h-auto',
      },
    },
    defaultVariants: {
      variant: 'default',
    },
  },
);

function TabsList({
  className,
  variant = 'default',
  ...props
}: React.ComponentProps<typeof TabsPrimitive.List> & VariantProps<typeof tabsListVariants>) {
  return (
    <TabsPrimitive.List
      data-slot="tabs-list"
      data-variant={variant}
      className={cn(tabsListVariants({ variant }), className)}
      {...props}
    />
  );
}

function TabsTrigger({ className, ...props }: React.ComponentProps<typeof TabsPrimitive.Trigger>) {
  return (
    <TabsPrimitive.Trigger
      data-slot="tabs-trigger"
      className={cn(
        "relative inline-flex h-[calc(100%-1px)] flex-1 items-center justify-center gap-1.5 rounded-md border border-transparent px-2 py-1 text-sm font-medium whitespace-nowrap text-muted-foreground transition-colors group-data-[orientation=vertical]/tabs:w-full group-data-[orientation=vertical]/tabs:justify-start hover:text-foreground focus-visible:focus-ring disabled:pointer-events-none disabled:text-disabled-foreground [&_svg]:pointer-events-none [&_svg]:shrink-0 [&_svg:not([class*='size-'])]:size-4",
        // Kind tabs (segmented, the default): hover on the surface hover
        // fill, the selected one on the raised fill alone, as drawn: no bar
        // under it. 30px tall, the list's height less its 3px padding.
        // Forced colours drop fills: there the selected one keeps a 2px
        // Highlight edge under it.
        'group-data-[variant=default]/tabs-list:h-full group-data-[variant=default]/tabs-list:hover:bg-accent group-data-[variant=default]/tabs-list:data-[state=active]:bg-raised',
        'forced-colors:group-data-[variant=default]/tabs-list:data-[state=active]:border-b-2 forced-colors:group-data-[variant=default]/tabs-list:data-[state=active]:border-b-[Highlight]',
        // 12/16, regular; the selected one semibold; 7px above and below.
        'group-data-[variant=default]/tabs-list:py-[7px] group-data-[variant=default]/tabs-list:text-label group-data-[variant=default]/tabs-list:font-normal group-data-[variant=default]/tabs-list:data-[state=active]:font-semibold',
        // Nav tabs (line): no fill or edge, 40px tall, the label 10px from
        // the top, regular weight; the selected one semibold and underlined
        // in ink on the bar's line.
        'group-data-[variant=line]/tabs-list:h-10 group-data-[variant=line]/tabs-list:items-start group-data-[variant=line]/tabs-list:border-0 group-data-[variant=line]/tabs-list:pt-2.5 group-data-[variant=line]/tabs-list:pb-0 group-data-[variant=line]/tabs-list:flex-none group-data-[variant=line]/tabs-list:rounded-none group-data-[variant=line]/tabs-list:bg-transparent group-data-[variant=line]/tabs-list:px-0 group-data-[variant=line]/tabs-list:text-body/[18px] group-data-[variant=line]/tabs-list:font-normal group-data-[variant=line]/tabs-list:data-[state=active]:font-semibold group-data-[variant=line]/tabs-list:after:bottom-0',
        'data-[state=active]:text-foreground',
        'after:absolute after:bg-foreground after:opacity-0 after:transition-opacity group-data-[orientation=horizontal]/tabs:after:inset-x-0 group-data-[orientation=horizontal]/tabs:after:bottom-[-5px] group-data-[orientation=horizontal]/tabs:after:h-0.5 group-data-[orientation=vertical]/tabs:after:inset-y-0 group-data-[orientation=vertical]/tabs:after:-right-1 group-data-[orientation=vertical]/tabs:after:w-0.5 group-data-[variant=line]/tabs-list:data-[state=active]:after:opacity-100',
        className,
      )}
      {...props}
    />
  );
}

function TabsContent({ className, ...props }: React.ComponentProps<typeof TabsPrimitive.Content>) {
  return (
    <TabsPrimitive.Content
      data-slot="tabs-content"
      className={cn('flex-1 outline-none focus-visible:focus-ring', className)}
      {...props}
    />
  );
}

export { Tabs, TabsList, TabsTrigger, TabsContent, tabsListVariants };
