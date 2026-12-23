# @encore/ui

Encore's owned, shadcn-style component kit: [Base UI](https://base-ui.com) primitives styled with Tailwind CSS v4 and [`@encore/tokens`](../tokens). The design language (mood, colour, type, motion, the three surfaces) is in [DESIGN.md](DESIGN.md).

## Use it

```css
/* the app's root stylesheet */
@import '@encore/ui/styles.css';
```

`styles.css` brings in Tailwind, the token variables and theme, the Figtree and Bricolage Grotesque fonts, and tells Tailwind to scan this package's classes. Wrap the app once:

```tsx
import { ToastProvider, TooltipProvider } from '@encore/ui';

<TooltipProvider>
  <ToastProvider>{app}</ToastProvider>
</TooltipProvider>;
```

Put `data-theme="stage"` on the Stage display's root for the OLED true-black variant.

## Components

| Export                                                    | Notes                                                                                                            |
| :-------------------------------------------------------- | :--------------------------------------------------------------------------------------------------------------- |
| `Button`                                                  | `variant`: primary, secondary, ghost, danger; `size`: sm, md, lg (48px), icon                                    |
| `Slider`                                                  | Key, tempo, stem gain; `label` is required and the value shows beside it                                         |
| `Switch`                                                  | `label` is required                                                                                              |
| `Tabs`, `TabsList`, `Tab`, `TabsPanel`                    | Pill tab bar with a sliding indicator                                                                            |
| `Dialog`, `DialogTrigger`, `DialogContent`, `DialogClose` | `DialogContent` requires a `title`                                                                               |
| `Sheet`, `SheetTrigger`, `SheetContent`, `SheetClose`     | Bottom sheet (Base UI Drawer), swipe down to close; requires a `title`                                           |
| `Tooltip`, `TooltipProvider`                              | `<Tooltip content="Next song"><Button size="icon" aria-label="Next" /></Tooltip>`                                |
| `ToastProvider`, `useToast`                               | `useToast().add({ title: 'Added to queue' })`; set `--toast-offset` on `:root` to lift toasts above a bottom bar |
| `CoverArt`                                                | A cover picture, with a `fallback` for songs without one                                                         |
| `DiscArt`                                                 | Vinyl or CD now-playing disc; spins at 33⅓ rpm while `playing`                                                   |
| `LyricLine`                                               | One lyric line with a `progress` (0–1) sweep, `theme` classic/modern, duet `singer`                              |
| `cn`, `focusRing`                                         | Class helper (clsx + tailwind-merge) and the shared focus ring classes                                           |

Triggers take a `render` prop to look like a button: `<SheetTrigger render={<Button variant="secondary" />}>Queue</SheetTrigger>`.

```bash
bun run test        # cn, the Tailwind build of styles.css, and a11y smoke tests (happy-dom)
bun run typecheck
```
