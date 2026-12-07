import { Slider as BaseSlider } from '@base-ui/react/slider';
import type { ComponentProps } from 'react';

import { cn } from './cn';

export type SliderProps = Omit<ComponentProps<typeof BaseSlider.Root>, 'className'> & {
  /** Visible label, also the slider's accessible name (e.g. "Key", "Tempo", "Lead vocal"). */
  label: string;
  className?: string;
};

/**
 * Single-thumb slider for key, tempo and stem gain, with its value shown beside the label.
 * Format the readout with `format`, e.g. `{ signDisplay: 'exceptZero' }` for semitones.
 */
export function Slider({ label, className, ...props }: SliderProps) {
  return (
    <BaseSlider.Root className={cn('grid gap-2', className)} {...props}>
      <div className="flex items-baseline justify-between gap-4 text-sm">
        <BaseSlider.Label className="text-fg-secondary">{label}</BaseSlider.Label>
        <BaseSlider.Value className="font-semibold text-fg-primary tabular-nums" />
      </div>
      <BaseSlider.Control className="flex h-8 touch-none items-center select-none data-disabled:opacity-50">
        <BaseSlider.Track className="h-1.5 w-full rounded-full bg-surface-sunken">
          <BaseSlider.Indicator className="rounded-full bg-accent-solid" />
          <BaseSlider.Thumb className="size-5 rounded-full border-2 border-accent-solid bg-fg-primary transition-[scale] duration-(--encore-duration-fast) ease-standard select-none has-[:focus-visible]:outline-2 has-[:focus-visible]:outline-offset-2 has-[:focus-visible]:outline-focus data-dragging:scale-110" />
        </BaseSlider.Track>
      </BaseSlider.Control>
    </BaseSlider.Root>
  );
}
