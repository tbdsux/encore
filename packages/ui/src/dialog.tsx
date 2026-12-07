import { Dialog as BaseDialog } from '@base-ui/react/dialog';
import type { ReactNode } from 'react';

import { cn, focusRing } from './cn';
import { CloseIcon } from './icons';

export const Dialog = BaseDialog.Root;
/** Style it by rendering a Button: `<DialogTrigger render={<Button />}>Open</DialogTrigger>`. */
export const DialogTrigger = BaseDialog.Trigger;
export const DialogClose = BaseDialog.Close;

export type DialogContentProps = {
  /** Required: the dialog's accessible name. */
  title: ReactNode;
  description?: ReactNode;
  children?: ReactNode;
  className?: string;
};

/** Centred modal: backdrop, focus trap, title, optional description and a close button. */
export function DialogContent({ title, description, children, className }: DialogContentProps) {
  return (
    <BaseDialog.Portal>
      <BaseDialog.Backdrop className="fixed inset-0 bg-scrim transition-opacity duration-(--encore-duration-slow) ease-emphasized data-ending-style:opacity-0 data-starting-style:opacity-0" />
      <BaseDialog.Popup
        className={cn(
          'fixed top-1/2 left-1/2 grid w-[calc(100vw-2rem)] max-w-md -translate-1/2 gap-4 rounded-xl border border-line-subtle bg-surface-overlay p-6 text-fg-primary transition-[opacity,scale] duration-(--encore-duration-slow) ease-emphasized outline-none data-ending-style:scale-95 data-ending-style:opacity-0 data-starting-style:scale-95 data-starting-style:opacity-0 motion-reduce:transition-none',
          className,
        )}
      >
        <div className="grid gap-1 pr-8">
          <BaseDialog.Title className="font-display text-xl font-bold">{title}</BaseDialog.Title>
          {description && (
            <BaseDialog.Description className="text-sm text-fg-secondary">
              {description}
            </BaseDialog.Description>
          )}
        </div>
        {children}
        <BaseDialog.Close
          aria-label="Close"
          className={cn(
            'absolute top-4 right-4 grid size-8 place-items-center rounded-full text-fg-muted hover:bg-surface-raised hover:text-fg-primary',
            focusRing,
          )}
        >
          <CloseIcon />
        </BaseDialog.Close>
      </BaseDialog.Popup>
    </BaseDialog.Portal>
  );
}
