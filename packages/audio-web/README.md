# @encore/audio-web

Browser audio engine for `apps/web` (plan §5.1, §11.1).

| Export                  | What it does                                                                                                                      |
| :---------------------- | :-------------------------------------------------------------------------------------------------------------------------------- |
| `Player`                | Plays one song through Signalsmith Stretch (WASM in an `AudioWorklet`): independent key and tempo, position in original song time |
| `positionAt`            | The player's clock: song position at an audio context time                                                                        |
| `Mic`                   | The microphone, listened to for the note being sung (`midi()`), never played back                                                 |
| `detectPitch`           | Pitch of a block of samples in Hz (YIN), `undefined` for silence or noise                                                         |
| `hzToMidi`              | Frequency → fractional MIDI note (440 Hz → 69)                                                                                    |
| `semitonesToPitchRatio` | Key shift in semitones → pitch ratio (`2 ** (n / 12)`)                                                                            |
| `dbToGain` / `gainToDb` | Decibels ↔ linear amplitude gain                                                                                                  |
| `lufsGainDb`            | Offset (dB) from a measured loudness to the target: manifest `lufsGainDb`                                                         |
| `TARGET_LUFS`           | `-14`, the party loudness target (plan §3.4)                                                                                      |

`Player.create(context)` needs an `AudioContext` created and resumed in a click handler (browsers only start audio after a gesture). `load(url)` fetches and decodes the whole file, then `play`, `pause`, `seek`, `setKey` and `setTempo` reschedule the stretch node; `positionMs` is what is being heard, so lyrics stay in sync at any tempo: it takes off the context's `outputLatency` and `audioDelayMs`, a per-device delay for speakers that play later than the browser knows (Bluetooth, AirPlay). A pause, seek, key or tempo change reaches `positionMs` only once its sound does, and `moving` says whether the sound heard now moves, so a video follows the speakers, not `play()`. `setLoudness(manifest.lufsGainDb)` levels the song behind a limiter; `undefined` (online songs) runs it through a gentle compressor instead.

`Mic.open(context)` asks for the microphone with echo cancellation on, so the song from the speakers counts as little as the browser can manage, and noise suppression and auto gain off, as they flatten a sung tone. It needs a secure context too. `midi()` runs `detectPitch` on the latest 2048 samples: call it as often as you score.

`loadStems({ instrumental, lead, backing? })` plays a split song from its stems instead of its base audio. They are channel pairs of one stretch node, so they stay sample-aligned at any key and tempo; each pair goes through its own gain, set with `setStemGain(stem, 0–1)`. Levels carry over to the next song (a lead vocal turned down stays down), and `stems` lists the loaded song's stems with their levels. One-track songs keep a stereo node; nodes are built per channel count on first use.

AudioWorklet only exists in secure contexts (HTTPS or localhost), so a phone on `http://<lan-ip>` has none. There `create` falls back to plain `AudioBufferSourceNode`s feeding the same stem gains and loudness chain: loading, playing, seeking, positions, `onEnded`, stem levels and loudness all work, `setKey` and `setTempo` do nothing, and `canShift` is `false` (it is `true` with the worklet) so the UI can say why.

## Planned modules

- Mixer gain presets (Full Backing, Guide Vocals, Acapella) over the stem levels.
- Streaming decode, so long songs need not sit in memory whole.
- Phone-as-a-Mic: `Mic` on a guest's phone, streaming `mic.pitch_frame` telemetry over the room WebSocket.

## Commands

```bash
bun run test
bun run typecheck
```

Like every `@encore/*` package it is an ESM just-in-time package: `exports` point at `src/*.ts` with no build step, `tsconfig.json` extends the root base, `typecheck` is `tsc --noEmit` and `test` is `bun test` (details in [`packages/protocol/README.md`](../protocol/README.md#package-conventions)).
