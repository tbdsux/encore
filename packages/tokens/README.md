# @encore/tokens

The single source of truth for Encore's colours, spacing, radii, type, motion, duet singer colours and lyric theme presets (plan §8.5, §11.1). The design reasoning lives in [`packages/ui/DESIGN.md`](../ui/DESIGN.md).

| Path                         | What it is                                                                                                         |
| :--------------------------- | :----------------------------------------------------------------------------------------------------------------- |
| `src/encore.tokens.json`     | All tokens, dark-first, in [W3C DTCG 2025.10](https://www.designtokens.org/tr/2025.10/format/) format              |
| `src/stage.tokens.json`      | Stage display overrides (OLED true black, pure white text), same paths                                             |
| `src/tokens.gen.css`         | `--encore-*` custom properties on `:root`; Stage values under `[data-theme='stage']`                               |
| `src/theme.gen.css`          | Tailwind v4 `@theme inline` mapping tokens to utilities (`bg-surface-raised`, `rounded-lg`, `p-4`, `font-display`) |
| `src/EncoreTokens.gen.swift` | SwiftUI constants: `EncoreTokens.Color.Accent.solid`, `EncoreTokens.Stage.Color.Surface.base`                      |
| `src/EncoreTokens.gen.kt`    | Jetpack Compose constants in package `encore.tokens`, same shape                                                   |
| `scripts/generate.ts`        | The generator (a plain script; Style Dictionary would need custom formats for three of the four outputs)           |

```bash
bun run generate   # rewrite src/*.gen.* after editing a token file
bun run test       # fails if a generated file is stale or misses a token
```

## Authoring rules

- Colours are `oklch` (or `srgb`) colour objects; every platform receives the same 8-bit sRGB values. Keep them inside the sRGB gamut: out-of-gamut channels are clipped.
- Dimensions use `rem` (1rem = 16pt/dp on native) so the Stage can scale the whole UI through its root font size; only `radius.full` uses `px`.
- Aliases (`"{color.accent.solid}"`) are resolved to values in every output.
- The Tailwind theme resets the default colour, radius, text, font-weight, leading and ease scales, so only Encore tokens exist as utilities. Numeric spacing (`p-7`) still works through `--spacing`.
- Native identifiers are camelCase; names that start with a digit get a leading underscore (`EncoreTokens.Space._4`, `EncoreTokens.Font.Size._2xl`). Text sizes are `sp` on Android, every other length `dp`.
- The native apps must bundle the fonts themselves (Figtree, Bricolage Grotesque, both OFL); the font-family tokens list the web names first.
