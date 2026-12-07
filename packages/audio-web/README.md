# @encore/audio-web

Browser audio engine for `apps/web` (plan §5.1, §11.1). Today it holds only the pure math the DSP code will build on:

| Export                  | What it does                                                              |
| :---------------------- | :------------------------------------------------------------------------ |
| `semitonesToPitchRatio` | Key shift in semitones → pitch ratio (`2 ** (n / 12)`)                    |
| `dbToGain` / `gainToDb` | Decibels ↔ linear amplitude gain                                          |
| `lufsGainDb`            | Offset (dB) from a measured loudness to the target: manifest `lufsGainDb` |
| `TARGET_LUFS`           | `-14`, the party loudness target (plan §3.4)                              |

Apply a manifest's normalization with `dbToGain(manifest.lufsGainDb ?? 0)`.

## Planned modules

- 3-stem mixer: `instrumental` / `backing` / `lead` locked to one 48 kHz sample clock, with gain presets (Full Backing, Guide Vocals, Acapella).
- Pitch and tempo engine: Signalsmith Stretch or Rubber Band compiled to WASM, run in an `AudioWorklet` (key ±12 semitones, tempo 0.75–1.25×).
- Master media clock: the output sample counter drives lyric sweep, pitch bars and video, reporting original (unstretched) media time.
- Phone-as-a-Mic pitch detector: on-device F0 estimation streaming `mic.pitch_frame` telemetry over the room WebSocket.

## Commands

```bash
bun run test
bun run typecheck
```

Like every `@encore/*` package it is an ESM just-in-time package: `exports` point at `src/*.ts` with no build step, `tsconfig.json` extends the root base, `typecheck` is `tsc --noEmit` and `test` is `bun test` (details in [`packages/protocol/README.md`](../protocol/README.md#package-conventions)).
