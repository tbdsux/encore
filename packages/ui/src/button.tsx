import { Button as BaseButton } from '@base-ui/react/button';
import type { ComponentProps } from 'react';

import { cn, focusRing } from './cn';

const variants = {
  primary: 'bg-accent-solid text-fg-on-accent hover:bg-accent-hover',
  secondary: 'border border-line-strong bg-surface-raised text-fg-primary hover:bg-surface-overlay',
  ghost: 'text-fg-secondary hover:bg-surface-raised hover:text-fg-primary',
  danger: 'bg-danger text-fg-on-accent hover:brightness-110',
};

const sizes = {
  sm: 'h-8 gap-1.5 px-3 text-sm',
  md: 'h-10 gap-2 px-4 text-md',
  /** Guest Remote: meets the 48px touch target. */
  lg: 'h-touch gap-2 px-6 text-lg',
  /** Icon-only: give it an `aria-label` (and usually a Tooltip). */
  icon: 'size-10',
};

export type ButtonProps = Omit<ComponentProps<typeof BaseButton>, 'className'> & {
  className?: string;
  variant?: keyof typeof variants;
  size?: keyof typeof sizes;
};

export function Button({ className, variant = 'primary', size = 'md', ...props }: ButtonProps) {
  return (
    <BaseButton
      className={cn(
        'inline-flex shrink-0 items-center justify-center rounded-full font-semibold whitespace-nowrap transition-[background-color,color,scale] duration-(--encore-duration-fast) ease-standard select-none active:scale-97 data-disabled:pointer-events-none data-disabled:opacity-50',
        focusRing,
        variants[variant],
        sizes[size],
        className,
      )}
      {...props}
    />
  );
}
