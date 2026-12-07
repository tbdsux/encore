import { type ClassValue, clsx } from 'clsx';
import { extendTailwindMerge } from 'tailwind-merge';

// Named theme values from @encore/tokens' theme.gen.css (and disc-spin from styles.css) that
// tailwind-merge's defaults lack. cn.test.ts checks every value theme.gen.css emits merges.
const twMerge = extendTailwindMerge({
  extend: {
    theme: {
      'font-weight': ['regular', 'medium', 'semibold', 'bold', 'heavy'],
      ease: ['standard', 'emphasized', 'exit'],
      spacing: ['touch'],
      animate: ['disc-spin'],
    },
  },
});

/** Joins class names and lets later Tailwind classes override earlier ones. */
export const cn = (...inputs: ClassValue[]) => twMerge(clsx(inputs));

/**
 * Keyboard focus ring shared by every focusable part. `outline-none` also sets --tw-outline-style to
 * none, so the focused state must set the style again (`outline-solid`) or no ring is drawn.
 */
export const focusRing =
  'outline-none focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus';
