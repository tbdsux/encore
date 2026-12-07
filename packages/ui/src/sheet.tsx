import { Drawer } from '@base-ui/react/drawer';
import type { ReactNode } from 'react';

import { cn } from './cn';

/** Bottom sheet (Base UI Drawer): swipe down, tap the backdrop or press Escape to close. */
export const Sheet = Drawer.Root;
/** Style it by rendering a Button: `<SheetTrigger render={<Button />}>Queue</SheetTrigger>`. */
export const SheetTrigger = Drawer.Trigger;
export const SheetClose = Drawer.Close;

export type SheetContentProps = {
  /** Required: the sheet's accessible name. */
  title: ReactNode;
  description?: ReactNode;
  children?: ReactNode;
  className?: string;
};

export function SheetContent({ title, description, children, className }: SheetContentProps) {
  return (
    <Drawer.Portal>
      <Drawer.Backdrop className="fixed inset-0 bg-scrim opacity-[calc(1-var(--drawer-swipe-progress,0))] transition-opacity duration-(--encore-duration-slow) ease-emphasized data-ending-style:opacity-0 data-starting-style:opacity-0 data-swiping:duration-0" />
      <Drawer.Viewport className="fixed inset-0 flex items-end justify-center">
        <Drawer.Popup
          className={cn(
            'max-h-[85dvh] w-full max-w-xl translate-y-[var(--drawer-swipe-movement-y,0px)] overflow-y-auto overscroll-contain rounded-t-xl border border-b-0 border-line-subtle bg-surface-overlay px-6 pt-3 pb-[calc(1.5rem+env(safe-area-inset-bottom,0px))] text-fg-primary transition-[translate] duration-(--encore-duration-slow) ease-emphasized outline-none data-ending-style:translate-y-full data-starting-style:translate-y-full data-swiping:select-none motion-reduce:transition-none',
            className,
          )}
        >
          <div aria-hidden="true" className="mx-auto mb-4 h-1 w-10 rounded-full bg-line-strong" />
          <Drawer.Content className="grid gap-4">
            <div className="grid gap-1">
              <Drawer.Title className="font-display text-xl font-bold">{title}</Drawer.Title>
              {description && (
                <Drawer.Description className="text-sm text-fg-secondary">
                  {description}
                </Drawer.Description>
              )}
            </div>
            {children}
          </Drawer.Content>
        </Drawer.Popup>
      </Drawer.Viewport>
    </Drawer.Portal>
  );
}
