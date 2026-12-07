import { Tabs as BaseTabs } from '@base-ui/react/tabs';
import type { ComponentProps, ElementType } from 'react';

import { cn, focusRing } from './cn';

type Styled<T extends ElementType> = Omit<ComponentProps<T>, 'className'> & { className?: string };

export const Tabs = BaseTabs.Root;

/** Pill-shaped tab bar with a sliding indicator behind the active tab. */
export function TabsList({ className, children, ...props }: Styled<typeof BaseTabs.List>) {
  return (
    <BaseTabs.List
      className={cn(
        'relative z-0 inline-flex items-center gap-1 rounded-full border border-line-subtle bg-surface-raised p-1',
        className,
      )}
      {...props}
    >
      {children}
      <BaseTabs.Indicator className="absolute top-1/2 left-0 -z-10 h-(--active-tab-height) w-(--active-tab-width) translate-x-(--active-tab-left) -translate-y-1/2 rounded-full bg-surface-overlay transition-[translate,width] duration-(--encore-duration-base) ease-standard motion-reduce:transition-none" />
    </BaseTabs.List>
  );
}

export function Tab({ className, ...props }: Styled<typeof BaseTabs.Tab>) {
  return (
    <BaseTabs.Tab
      className={cn(
        'h-9 rounded-full px-4 text-sm font-semibold whitespace-nowrap text-fg-muted transition-colors duration-(--encore-duration-fast) select-none hover:text-fg-primary data-active:text-fg-primary',
        focusRing,
        className,
      )}
      {...props}
    />
  );
}

export function TabsPanel({ className, ...props }: Styled<typeof BaseTabs.Panel>) {
  return <BaseTabs.Panel className={cn('pt-4', focusRing, className)} {...props} />;
}
