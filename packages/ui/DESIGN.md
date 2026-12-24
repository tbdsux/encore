# Encore design language

Encore should feel like the last song of a good night: a dark room, warm light on whoever holds the mic, and a record turning beside the words. This document sets that feel in plain terms. The values live in [`@encore/tokens`](../tokens/src/encore.tokens.json) and the components in [`src/`](src).

## What we took from the references

The references were used for ideas, never for layouts, names, logos or brand colors.

| Reference                                                                                                                        | Idea Encore takes                                                                                                                                                                                                                            |
| :------------------------------------------------------------------------------------------------------------------------------- | :------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| [Vinyl and CD styles in Singline Karaoke mode](https://dribbble.com/shots/27758926-Vinyl-and-CD-styles-in-Singline-Karaoke-mode) | The disc as the now-playing object (vinyl or CD, cover art on its face, partly off-canvas); a blurred, dimmed cover-art backdrop; lyrics where lines away from the active one step back; a floating glass mini-player pill.                  |
| [KaraFun](https://www.karafun.com/)                                                                                              | Karaoke as a party, not a utility: one warm, saturated accent against dark app chrome; bold rounded display type; a classic centred lyric screen with a high-contrast fill over a moving backdrop; singer and key/tempo controls a tap away. |
| [Karaoke (Mike Crane)](https://dribbble.com/shots/27642853-Karaoke)                                                              | Let the song tint the room: surfaces take their colour from the cover art; a left-aligned lyric column where only the active line is bright and later lines fade into the bottom edge; a quiet background that moves with the beat.          |
| [Music Mobile App Search & Karaoke mode](https://dribbble.com/shots/26069889-Music-Mobile-App-Search-Karaoke-mode)               | Thumb-first mobile: pill search field, large rounded tiles with saturated fills for playlists, a floating pill tab bar, and a compact lyric card with the current lines bold and the rest dimmed.                                            |

## Mood: curtain call

- **Velvet, not slate.** Surfaces are near-black with a plum cast, like a stage curtain with the house lights down. Hairline borders, not shadows, separate layers.
- **One spotlight.** A single warm gold accent (a gold record, a follow-spot) marks what you can press and what is playing. Nothing else competes with it.
- **The words are the show.** Every surface gets quieter as it gets closer to the lyrics. Chrome recedes; the active line is the brightest thing on screen.
- **The disc is the one flourish.** A turning record is the memorable moment. Everything around it stays still and disciplined.

## Logo

A record with the lyric sweep going round it once more, three quarters of the way: an encore. It is always drawn on the same 64-unit grid, in gold on near-black.

| File                                                       | Use                                                                                 |
| :--------------------------------------------------------- | :---------------------------------------------------------------------------------- |
| `apps/docs/src/assets/logo-dark.svg` / `logo-light.svg`    | The mark alone, on dark and light pages                                             |
| `apps/web/public/icon.svg`, `apps/docs/public/favicon.svg` | The mark on its tile: web app icon and favicon (one drawing)                        |
| `apps/desktop/icon.svg` → `icon.png`                       | The tile on Apple's icon grid (824 of 1024), for the desktop app                    |
| `apps/apple/Encore/Assets.xcassets`                        | `apps/web/public/icon.svg` with square corners, for the iOS app (iOS rounds them)   |
| `.github/banner.svg`                                       | README banner; the tagline and the ring are sung once when it loads                 |
| `.github/social-preview.png`                               | GitHub's social preview (1280 × 640), uploaded by hand in the repository's settings |

The banner's words are outlines (Bricolage Grotesque and Figtree), since GitHub loads no fonts for images.

## Colour

Authored in OKLCH in the token file so lightness steps are even; every platform receives the same sRGB values.

| Name        | Hex       | Token                              | Role                                                       |
| :---------- | :-------- | :--------------------------------- | :--------------------------------------------------------- |
| Velvet      | `#130b14` | `color.surface.base`               | App background                                             |
| Curtain     | `#1c131f` | `color.surface.raised` / `overlay` | Panels, cards, sheets, dialogs (one step lighter each)     |
| Spotlight   | `#f9f5ec` | `color.fg.primary`                 | Text; a warm white, like tungsten light                    |
| Gold record | `#f6c159` | `color.accent.solid`               | Primary actions, focus ring, slider fill, Classic lyrics   |
| Plum glow   | `#732679` | `color.glow`                       | Ambient light behind the disc when a song has no cover art |

- **Text steps:** `fg.primary` for content, `fg.secondary` for supporting text, `fg.muted` for hints (still 5.7:1 on Velvet). Gold buttons carry dark `fg.on-accent` text (11:1).
- **States:** `success`, `warning`, `danger`, `info` are kept apart from the gold accent in hue, so an error never looks like a primary action.
- **Album-art accent (runtime):** like the Mike Crane and Singline shots, the player may extract a colour from the current cover and use it for the backdrop and the Modern sweep. That colour is computed at runtime, never stored as a token, and the gold accent stays the fallback.
- **Stage variant:** the Stage sets `data-theme="stage"`, which swaps surfaces to OLED true black and text to pure white (`stage.tokens.json`).

### Duet singers

Duet colours must survive colour-blindness, a washed-out projector and a dim room, so they follow the blue/orange axis that stays distinct for protanopes, deuteranopes and most tritanopes, and they also differ in lightness:

| Slot     | Hex       | Token                | Extra cue                          |
| :------- | :-------- | :------------------- | :--------------------------------- |
| Singer A | `#68cbfb` | `color.duet.a`       | Badge "A", top lane                |
| Singer B | `#fa8746` | `color.duet.b`       | Badge "B", bottom lane             |
| Both     | `#faecb6` | `color.duet.both`    | Badge "A+B", brightest of the four |
| Backing  | `#aea6c1` | `color.duet.backing` | Smaller, italic, no badge          |

Colour is never the only cue: every duet line also carries its badge or style, and the `lane` from the lyrics file keeps A above B.

## Typography

Two open-licensed families (OFL, loaded from `@fontsource-variable`), clearly different in voice:

- **Bricolage Grotesque** (display): headings, song titles and Classic lyrics. Its ink traps and slightly theatrical shapes give the poster feel of a show bill. Its width axis (75–100%) lets a long lyric line condense instead of wrapping on the Stage.
- **Figtree** (text): everything else, and Modern lyrics. Geometric, open and calm at small sizes on a phone.

The scale steps from `xs` (0.75rem) to `5xl` (4rem). Headings use the display face at `bold` or `heavy` with `tight` leading; body text uses Figtree at `regular`/`medium` with `normal` leading. Numbers that change while you watch (key, tempo, gain, timecodes) use `tabular-nums` so they do not jitter.

Neither family covers CJK, Cyrillic, Greek or Hangul. Lyrics in those scripts fall back to the system's fonts (the font stacks end in `system-ui`), which is also where ruby guides (furigana, pinyin, romanisation) render.

## Shape

Rounding grows with the size of the thing, from pills you press to sheets you hold:

| Token         | Value    | Used for                                          |
| :------------ | :------- | :------------------------------------------------ |
| `radius.xs`   | 0.375rem | Badges, the slider thumb ring                     |
| `radius.sm`   | 0.625rem | Inputs, tooltips, small tiles                     |
| `radius.md`   | 0.875rem | Queue rows, toasts                                |
| `radius.lg`   | 1.25rem  | Cards, playlist tiles                             |
| `radius.xl`   | 1.75rem  | Dialogs, the top corners of bottom sheets         |
| `radius.full` | 9999px   | Buttons, switches, slider tracks, the mini-player |

Buttons are pills. Discs are circles. Square corners appear nowhere.

## Motion

| Token             | Value  | Use                                               |
| :---------------- | :----- | :------------------------------------------------ |
| `duration.fast`   | 120ms  | Hover and press feedback                          |
| `duration.base`   | 200ms  | Switches, tabs, tooltips                          |
| `duration.slow`   | 450ms  | Sheets, dialogs, lyric line changes               |
| `duration.spin`   | 1800ms | One disc revolution: 33⅓ rpm                      |
| `ease.standard`   |        | Small state changes                               |
| `ease.emphasized` |        | Sheets and dialogs: fast start, long soft landing |
| `ease.exit`       |        | Things leaving the screen                         |

Motion answers what someone did (opening a sheet, confirming a queue add) or what the song is doing (the sweep, the disc). Nothing animates for decoration. With `prefers-reduced-motion`, the disc stops, sheets, dialogs and toasts appear without sliding or scaling, and lyric lines change without fading; the sweep still runs because it carries timing information.

## The disc

The now-playing object, in two styles a user can switch between:

- **Vinyl:** black grooves with a soft sheen, the cover art as the centre label, a spindle hole.
- **CD:** the cover art printed across the whole face, a pale iridescent sheen, a clear hub ring.

It spins at 33⅓ rpm while playing and stops where it is when paused, rather than snapping back. Under reduced motion it stays still. It is an image with the song's name as its label, never a control. On the Controller and the Stage it may sit partly off the edge of the canvas, as in the Singline shot.

## Lyrics

A lyric line fills from left to right as it is sung, driven by playback progress. Wrapped lines fill line by line, in reading order. Lines around the active one step back, but stay sharp: lines change too fast for blur to read as depth. Only the line being sung wears the singer's colour; a waiting line's duet badge is neutral:

| Preset      | Face                       | Layout       | Sung / unsung                                     | Inactive lines              |
| :---------- | :------------------------- | :----------- | :------------------------------------------------ | :-------------------------- |
| **Classic** | Bricolage Grotesque, heavy | Centred      | Gold fill over white, dark halo, hard edge        | Dimmed                      |
| **Modern**  | Figtree, bold              | Left-aligned | White over translucent white, soft feathered edge | Translucent white, unfilled |

Classic is the high-contrast choice for busy video backdrops; Modern is the calm, lyrics-first choice over a blurred cover. In a duet, the singer's colour replaces the preset's sung colour. Countdown dots before an entrance and the pitch-bar and visualiser themes (plan §6.2) build on the same tokens later.

## The three surfaces

**Controller Console** (desktop, tablet): a working tool for the host.

```
┌──────────────┬──────────────────────────────┬─────────────┐
│ Search  ⌘K   │  ◐ disc   Song — Artist       │ Up next     │
│ Library      │           ▁▂▃ lyric preview   │  1 …        │
│ Filters      │  Key ━━━●━━  Tempo ━━●━━━     │  2 …        │
│              │  Lead ━●━━━  Backing ━━━●━    │  ( ↑ ↓ ✕ )  │
└──────────────┴──────────────────────────────┴─────────────┘
```

Raised panels on Velvet with hairline borders, dense but calm. Sliders for key, tempo and stem gains show their value next to the label. Tooltips name icon-only buttons.

**Guest QR Remote** (phone): one thumb, a dim room, no login.

```
┌──────────────────┐
│ ( Search songs ) │  pill search
│ ▦ ▦  tiles       │  rounded, saturated
│ ▦ ▦              │
│ ┌──────────────┐ │
│ │◐ Now playing ▸│ │  sticky mini-player pill
│ └──────────────┘ │
│ ( Queue  Key  ♪ )│  floating pill tabs
└──────────────────┘
```

Every target is at least `space.touch` (48px). The queue and key presets open as bottom sheets you can swipe away.

**Stage Display** (TV, projector): ten feet away, nothing to press.

```
┌────────────────────────────────────────────┐
│◐                                           │
│   disc        I thought I found the        │  active line
│              (next line, dimmed)           │
│                                     ▣ QR   │
│  Up next: Song — Singer                    │
└────────────────────────────────────────────┘
```

True black (`data-theme="stage"`), the disc partly off-canvas, a cover-art or plum glow backdrop, and lyrics as large as the line allows. The Stage scales its root font size with the viewport, so every `rem` token (type, spacing, radii) grows with the screen.

## Accessibility floor

- Base UI handles focus, keyboard and ARIA for every interactive part; every slider, switch and icon-only button has a visible or accessible label.
- A gold focus ring with an offset shows on every focusable element under keyboard use.
- Text meets WCAG AA on its surface (`fg.muted` on Velvet is 5.7:1); duet colours are separated by hue, lightness and a badge.
- Reduced motion is honoured as described above.
