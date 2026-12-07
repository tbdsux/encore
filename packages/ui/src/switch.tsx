import { Switch as BaseSwitch } from '@base-ui/react/switch';
import type { ComponentProps } from 'react';

import { cn, focusRing } from './cn';

export type SwitchProps = Omit<ComponentProps<typeof BaseSwitch.Root>, 'className'> & {
  /** Visible label, also the switch's accessible name. */
  label: string;
  className?: string;
};

export function Switch({ label, className, ...props }: SwitchProps) {
  return (
    <label className={cn('inline-flex items-center gap-3 text-sm text-fg-primary', className)}>
      <BaseSwitch.Root
        className={cn(
          'flex h-6 w-10 shrink-0 rounded-full border border-line-strong bg-surface-sunken p-0.5 transition-colors duration-(--encore-duration-base) ease-standard data-checked:border-transparent data-checked:bg-accent-solid data-disabled:opacity-50',
          focusRing,
        )}
        {...props}
      >
        <BaseSwitch.Thumb className="size-4.5 rounded-full bg-fg-primary transition-[translate,background-color] duration-(--encore-duration-base) ease-standard data-checked:translate-x-4 data-checked:bg-fg-on-accent" />
      </BaseSwitch.Root>
      {label}
    </label>
  );
}
