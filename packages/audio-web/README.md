# @encore/audio-web

Browser audio engine for `apps/web` (plan §5.1, §11.1).

| Export                  | What it does                                                                                                                      |
| :---------------------- | :-------------------------------------------------------------------------------------------------------------------------------- |
| `Player`                | Plays one song through Signalsmith Stretch (WASM in an `AudioWorklet`): independent key and tempo, position in original song time |
| `positionAt`            | The player's clock: song position at an audio context time                                                                        |
| `semitonesToPitchRatio` | Key shift in semitones → pitch ratio (`2 ** (n / 12)`)                                                                            |
| `dbToGain` / `gainToDb` | Decibels ↔ linear amplitude gain                                                                                                  |
| `lufsGainDb`            | Offset (dB) from a measured loudness to the target: manifest `lufsGainDb`                                                         |
| `TARGET_LUFS`           | `-14`, the party loudness target (plan §3.4)                                                                                      |

`Player.create(context)` needs an `AudioContext` created and resumed in a click handler (browsers only start audio after a gesture). `load(url)` fetches and decodes the whole file, then `play`, `pause`, `seek`, `setKey` and `setTempo` reschedule the stretch node; `positionMs` is what is being heard, so lyrics stay in sync at any tempo. `setLoudness(manifest.lufsGainDb)` levels the song behind a limiter; `undefined` (online songs) runs it through a gentle compressor instead.

## Planned modules

- 3-stem mixer: `instrumental` / `backing` / `lead` locked to one 48 kHz sample clock, with gain presets (Full Backing, Guide Vocals, Acapella).
- Streaming decode, so long songs need not sit in memory whole.
- Phone-as-a-Mic pitch detector: on-device F0 estimation streaming `mic.pitch_frame` telemetry over the room WebSocket.

## Commands

```bash
bun run test
bun run typecheck
```

Like every `@encore/*` package it is an ESM just-in-time package: `exports` point at `src/*.ts` with no build step, `tsconfig.json` extends the root base, `typecheck` is `tsc --noEmit` and `test` is `bun test` (details in [`packages/protocol/README.md`](../protocol/README.md#package-conventions)).
