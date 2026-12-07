import { Tooltip as BaseTooltip } from '@base-ui/react/tooltip';
import type { ReactElement, ReactNode } from 'react';

/** Wrap the app (or a toolbar) so neighbouring tooltips open instantly after the first. */
export const TooltipProvider = BaseTooltip.Provider;

export type TooltipProps = {
  content: ReactNode;
  /** The trigger, usually a Button; it receives the tooltip's props. */
  children: ReactElement;
  side?: 'top' | 'bottom' | 'left' | 'right';
};

export function Tooltip({ content, children, side = 'top' }: TooltipProps) {
  return (
    <BaseTooltip.Root>
      <BaseTooltip.Trigger render={children} />
      <BaseTooltip.Portal>
        <BaseTooltip.Positioner side={side} sideOffset={8}>
          <BaseTooltip.Popup className="origin-(--transform-origin) rounded-sm border border-line-subtle bg-surface-overlay px-2.5 py-1.5 text-sm text-fg-primary transition-[opacity,scale] duration-(--encore-duration-base) ease-standard data-ending-style:scale-95 data-ending-style:opacity-0 data-instant:duration-0 data-starting-style:scale-95 data-starting-style:opacity-0">
            {content}
          </BaseTooltip.Popup>
        </BaseTooltip.Positioner>
      </BaseTooltip.Portal>
    </BaseTooltip.Root>
  );
}
