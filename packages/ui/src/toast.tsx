import { Toast } from '@base-ui/react/toast';
import type { ReactNode } from 'react';

import { cn, focusRing } from './cn';
import { CloseIcon } from './icons';

/** `const toast = useToast(); toast.add({ title: 'Added to queue' })`; needs a ToastProvider above. */
export const useToast = Toast.useToastManager;

/** Holds the toast queue and renders it above the bottom safe area, plus `--toast-offset`. */
export function ToastProvider({ children }: { children: ReactNode }) {
  return (
    <Toast.Provider>
      {children}
      <Toast.Portal>
        <Toast.Viewport className="fixed inset-x-4 bottom-[calc(1rem+env(safe-area-inset-bottom,0px)+var(--toast-offset,0px))] z-50 flex flex-col-reverse gap-2 outline-none sm:right-6 sm:bottom-[calc(1.5rem+env(safe-area-inset-bottom,0px)+var(--toast-offset,0px))] sm:left-auto sm:w-90">
          <ToastList />
        </Toast.Viewport>
      </Toast.Portal>
    </Toast.Provider>
  );
}

function ToastList() {
  const { toasts } = Toast.useToastManager();
  return toasts.map((toast) => (
    <Toast.Root
      key={toast.id}
      toast={toast}
      className={cn(
        '[translate:var(--toast-swipe-movement-x,0px)_var(--toast-swipe-movement-y,0px)] rounded-md border border-line-subtle bg-surface-overlay p-4 text-fg-primary transition-[opacity,translate] duration-(--encore-duration-slow) ease-emphasized select-none data-ending-style:opacity-0 data-limited:opacity-0 data-starting-style:translate-y-4 data-starting-style:opacity-0 motion-reduce:transition-none',
        focusRing,
      )}
    >
      <Toast.Content className="flex items-start gap-3">
        <div className="grid min-w-0 flex-1 gap-0.5">
          <Toast.Title className="font-semibold" />
          <Toast.Description className="text-sm text-fg-secondary" />
        </div>
        <Toast.Close
          aria-label="Dismiss"
          className={cn(
            '-m-1 grid size-8 shrink-0 place-items-center rounded-full text-fg-muted hover:bg-surface-raised hover:text-fg-primary',
            focusRing,
          )}
        >
          <CloseIcon />
        </Toast.Close>
      </Toast.Content>
    </Toast.Root>
  ));
}
