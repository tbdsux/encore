# AI separator worker (`workers/ai-separator`)

Optional Python worker that upgrades a `.ksong` bundle into 3 stems and a pitch map (plan §4.2, §8.1, §11.1). Encore works without it; the Go core only schedules it.

Today it does the stems: 2-pass separation (`BS-RoFormer`, then `Mel-Band-RoFormer Karaoke`) into `instrumental`, `backing` and `lead`, so the player can turn the vocals down or off. Then, for line-timed lyrics (LRCLIB's), it times each word against the vocal stems, so the sweep follows the singer (plan §3.2). F0 pitch extraction (`RMVPE`) comes later.

## Install

From the repo root, with [uv](https://docs.astral.sh/uv/) and an `ffmpeg` built with libopus (Homebrew's) on `PATH`:

```bash
bun run worker:install          # or: bun run worker:install <dir>
```

`scripts/worker-install.sh` installs the worker and its ML stack into its own environment, outside the repo (so the desktop app never asks for access to `~/Desktop`): `~/Library/Application Support/Encore/ai-worker` on macOS, `${XDG_CONFIG_HOME:-~/.config}/Encore/ai-worker` on Linux: the desktop app's data folder. Encore looks for `ai-worker/bin/ai-separator` in its data folder (encore-server: `-data-dir`, then the desktop app's). The script then runs `--check --download`, which fetches any missing model (about 2.8 GB, see [Models](#models)), and says where it installed. Restart Encore to pick the worker up.

### `--check`

```console
$ ai-separator --check            # add --download to fetch missing models now
{"ok": true, "device": "mps", "modelsMissing": false}
```

One JSON line on stdout, logs on stderr; exit code `0` when `ok`, `1` otherwise. It checks that torch, torchaudio, audio-separator and uroman import, that `ffmpeg` is on `PATH` and lists the `libopus` encoder, and whether the three model files are in `ENCORE_MODELS_DIR`. `device` is where jobs run: `cuda`, `mps` or `cpu` (also `cpu` when torch does not load). Missing models are no failure: `modelsMissing: true` means the first job downloads them. `--download` fetches them now, through the same code a job uses, and fails only when that download fails. When not `ok`, `error` is one sentence for the user: what is wrong and how to fix it.

### Statuses

`core/ai` runs `--check` before it claims any job, and `GET /system/info` reports the result as `aiWorker`, which the Catalog shows:

| `aiWorker.state` | Meaning                                                                                                                                                                                                          |
| :--------------- | :--------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `off`            | Encore found no worker: stems and word sync are off. Install it as above, then restart Encore.                                                                                                                   |
| `checking`       | `--check` is running.                                                                                                                                                                                            |
| `ready`          | Jobs run, on `device`. With `modelsMissing`, the first job downloads the models first.                                                                                                                           |
| `broken`         | `--check` failed and `error` says why, or a job could not start the worker or it rejected the request. Queued jobs wait; Encore checks again every 10 minutes, and when a job is queued (at most once a minute). |

## Job flow with `core/ai`

1. `core/ai` keeps each upgrade as an `ai_upgrade` row in the `jobs` table (plan §12.4): `queued`, then `paused_party_active` while a song plays or a party room is open (the Smart Idle Queue), and `running` once the hub is idle or the host taps _Upgrade Now_. Cancelling a job marks it `cancelled` and stops the worker's whole process tree; the manifest is left as it was.
2. When a job starts, `core/ai` hands the worker one job request: today by running the CLI as a local sidecar with the request on stdin; an HTTP job API for the container comes later.
3. The worker reads the bundle's `manifest.json`, decodes `assets.baseAudio`, separates it and writes the stems into the bundle as `stems/instrumental.opus`, `stems/backing.opus` and `stems/lead.opus`, unless the stems are already there ([Stems](#stems)). If the bundle has line-timed lyrics, it then aligns their words to the vocal stems and writes `assets.lyrics` ([Lyrics alignment](#lyrics-alignment)). It never rewrites `manifest.json`.
4. It prints the final state as one protocol `Job` object (`Job` in `packages/protocol/openapi.yaml`): `done` with the manifest `assets` and `capabilities` it wrote (the stems, and `lyrics` with `hasWordSync: true` and the `alignment` counts when words were timed) and its `warnings` (none when nothing went wrong), or `failed` with an `error`. `core/ai` stores that state and merges `assets`, `capabilities`, `alignment` and `warnings` into the song's manifest. `packages/protocol/testdata/ai-upgrade-done.json` is such a Job: a test checks this worker prints it, and `core/ai` merges it. A failure that is not the song's fault makes the job wait (1, 5, then 15 minutes) instead: the worker would not start, exit code `2`, a `--check` that fails after the job, the song's folder gone (a drive unplugged), or a worker killed by a signal Encore did not send (out of memory?), which is tried once more.

`JobState` in `src/ai_separator/job.py` mirrors those states, and a test checks them, and the song id pattern, against `packages/protocol`. The request is `AiJobRequest` there.

### Job request

```json
{
  "id": "job-1",
  "songId": "01JF8Z5Q4N2V7XK3M9T6R8W0YC",
  "bundlePath": "/library/Paper Lanterns.ksong",
  "lyricOffsetMs": -1500,
  "alignOnly": true
}
```

`id` is the `jobs` row id, `songId` a ULID or lowercase UUID, `bundlePath` the absolute path of the bundle as the worker sees it (inside the container, a mounted library). Optional: `lyricOffsetMs`, the song's lyric nudge, which moves every source stamp before aligning (`core/ai` then resets the nudge to 0), and `alignOnly`, a re-sync: align the lyrics again, from the line stamps of word-timed ones if need be. Unknown fields are rejected. The bundle must hold a `manifest.json` whose `assets.baseAudio.path` stays inside the bundle; any format ffmpeg reads works.

```console
$ uv run --extra separator ai-separator request.json     # or `-` to read stdin
{"id": "job-1", "type": "ai_upgrade", "status": "done", "songId": "01JF8Z5Q4N2V7XK3M9T6R8W0YC",
 "assets": {"instrumental": {"path": "stems/instrumental.opus", "mimeType": "audio/ogg", "sizeBytes": 4213337, "sha256": "…"},
            "backing": {…}, "lead": {…},
            "lyrics": {"path": "lyrics.json", "mimeType": "application/json", "sizeBytes": 23107, "sha256": "…"}},
 "capabilities": {"hasThreeStems": true, "hasTwoStems": false, "hasWordSync": true},
 "alignment": {"lines": 34, "aligned": 31, "shiftMs": -1400}, "warnings": []}
```

Exit codes: `0` done, `1` job failed (the `Job` on stdout says why), `2` invalid request (message on stderr), `3` its parent process died (a thread checks every second, so no worker outlives an Encore crash). Logs and progress bars go to stderr.

### Stems

- Opus in Ogg (`audio/ogg`), 128 kbps, 48 kHz stereo, all three from the same 44.1 kHz separation so they stay sample-aligned for the mixer. Stems are not normalized, so they add back up to the original mix.
- If pass 2 fails (a download, the model, memory), the job still succeeds with two stems: `instrumental` and `lead`, which then holds all the vocals, and `hasTwoStems: true`, and the warning "The lead and backing split failed; this song has two stems." A job's stem roles replace all three stem entries in the manifest: drop `backing` when it is missing.
- When the manifest already lists `instrumental` and `lead` (and maybe `backing`) and every one of them is in the bundle with its `sha256`, the worker reuses them and skips separation, so a re-sync takes about 30 s. Otherwise it separates again, `alignOnly` or not.
- Each stem is written to a `.partial` file first and renamed, so a failed run never leaves half a stem where a good one was.

### Lyrics alignment

LRCLIB times lines, not words, so the player sweeps each line evenly and drifts from fast and slow words. After the stems, `src/ai_separator/align.py` aligns the bundle's known lyrics to the isolated vocals, the lead and backing stems summed (group choruses and the echoes LRCLIB writes in parentheses are in the backing stem): forced alignment of the words it already has, not transcription.

- **Input**: `lyrics.line.json` beside `lyrics.json` (`lyrics.schema.json`, `timingGranularity: line`): the source line timing, which every run aligns from, so a re-sync starts from LRCLIB's stamps (or the user's own lyrics), not from the last run's words. `core/library` writes it with the lyrics; a bundle without one gets it on its first run, a copy of `assets.lyrics` (`lyrics.json`) when that is line-timed. Word-timed lyrics with no source (LRCLIB's own word timing) stay as they are, except on a re-sync (`alignOnly`), which first takes their line stamps and text as the source (tokens dropped). Plain lyrics have no stamps to anchor on and are left alone; so are `.lrc` files, which no Encore bundle carries.
- **Nudge**: every source stamp first moves by `lyricOffsetMs`, so the user's nudge becomes part of the timing. The worker leaves `lyrics.line.json` as it was; `core/ai`, as it clears the nudge after a job that aligned, moves its stamps by the same amount, so the next run starts from the nudged stamps.
- **Whole-record offset**: LRCLIB records are often timed to another master of the song, so every stamp is off by the same few seconds. Each line is first aligned in a wide window (4 s around its stamps); when at least 3 lines align steadily and the median distance of their offsets from their median is at most 500 ms (so up to half may disagree), every stamp moves by that median, the lines that will not align too.
- **One line at a time**: each line is then aligned in its own window, from 1 s before its stamp to 1 s after the next line's, so one bad line cannot derail the rest. CTC star tokens at both ends absorb the neighbouring lines' singing inside the margins.
- **Confidence**: the model's letter probabilities say little about singing (correct chorus lines scored as low as wrong ones), so each line is aligned three times, with the model hearing 0, 1 and 2 s more audio around the window. Each word takes the middle of the three answers; a line is kept only when the three agree (word starts on average within 150 ms of that middle), it starts by its stamp plus 1 s, and none of its words starts after the next line's stamp (stamps run late, rarely early), except words in parentheses: a backing echo may run into the next line, up to the 1 s margin.
- **Fallback**: a line that fails keeps its stamps and gets one token spanning the whole line, which the player sweeps exactly as before. If no line aligns, or alignment fails outright (a download, the model), `lyrics.json` is left as it was (and so is the nudge) and the job still succeeds with its stems, with the warning "Word sync failed: " and why: "no line matched the singing." or the error.
- **Output**: `assets.lyrics` (`lyrics.json`), written through a `.partial` file: `timingGranularity: word`, every line with `tokens` (`text` with its trailing space or punctuation, `startMs`, `endMs`) and `timing` (`word` when it aligned, `line` when it kept its even sweep), and every other line field kept. An aligned line's `startMs` moves earlier when its first word comes before the stamp, and its `endMs` becomes the end of its last word. The `Job` reports the file as `assets.lyrics`, sets `capabilities.hasWordSync` and adds `alignment` (manifest `alignment`): `lines`, the lines it tried (those with letters to align, so not `♪` or empty lines), `aligned`, the lines it kept, and `shiftMs`, how far every stamp moved before the lines were aligned (the nudge plus the whole-record offset; positive is later). The catalog flags a song for review when fewer than 80% were kept. When no line aligns, the `Job` has none of the three. Lyrics already word-timed (by an earlier run that was stopped before `core/ai` saved its result) are reported as `assets.lyrics` with `hasWordSync`, without `alignment`.
- **Scripts**: uroman romanizes the text, so any script aligns. Han, kana and Hangul align per character (small kana and `ー` stay with the character before), which gives CJK songs syllable-level timing. Latin words are not split into syllables. Punctuation, digits and `♪` have no letters to align and ride with the word before.

Measured with the full catalog path (LRCLIB lyrics, the matched upload, both separation passes, alignment) on an Apple M5 Pro, as lines aligned out of lines tried, first on the lead stem alone with stamps taken as written, then with everything above:

| Song                                                      | Lead stem, stamps as written |     Now |
| :-------------------------------------------------------- | ---------------------------: | ------: |
| a-ha, _Take On Me_ (record about 3 s late for the upload) |                       7 / 34 | 31 / 34 |
| ABBA, _Dancing Queen_ (record about 2 s early)            |                      25 / 35 | 34 / 35 |
| Adele, _Rolling in the Deep_ (call-and-response chorus)   |                      29 / 68 | 53 / 68 |

Most lines still left are chorus lines whose backing part overlaps the next line by more than the 1 s margin, or whose three passes disagree. An earlier lead-only run, checked by hand against 13 word onsets read off the lead stem's spectrogram, put 12 within 50 ms (median error 10 ms); LRCLIB's own stamps for the same lines were 290–550 ms late.

Known limits: uroman reads kanji with Chinese readings (`君` as `jun`, not `kimi`), so kanji-heavy Japanese lines align worse and more of them fall back; a dictionary-based reading (kanji to kana) would fix it. Lines whose backing part overlaps another sung line can still fall back when the three passes disagree.

## Models

[`audio-separator`](https://github.com/nomadkaraoke/python-audio-separator) (MIT) runs both models. It downloads each file on first use into `ENCORE_MODELS_DIR` (default `~/.cache/encore/models`; `/models` in the image, a volume) and checks it against the SHA-256 the package publishes. Later runs work offline.

| Pass | Model file                                                 | Split                         | Download |
| :--- | :--------------------------------------------------------- | :---------------------------- | -------: |
| 1    | `model_bs_roformer_ep_317_sdr_12.9755.ckpt` (viperx)       | instrumental / vocals         |   639 MB |
| 2    | `mel_band_roformer_karaoke_aufr33_viperx_sdr_10.1956.ckpt` | lead / backing, on the vocals |   913 MB |

About 1.55 GB in all, plus small YAML configs. Files come from audio-separator's GitHub release mirror, then the UVR model repository (`TRvlvr/model_repo`).

Weight licences: neither checkpoint ships a licence file from its authors (community releases by viperx and aufr33). Some mirrors label them MIT, others non-commercial. Encore never redistributes them: each install downloads them itself. Check the terms before any commercial use.

The worker uses CUDA when PyTorch sees an NVIDIA GPU, Apple Silicon (MPS) on a Mac, and the CPU otherwise, in float16 on the GPUs (twice as fast, same audio). On an Apple M5 Pro a 4:24 song takes about 4.5 minutes (267 s: pass 1 177 s, pass 2 83 s, encoding 7 s), and the first run adds about 45 s of model downloads. The CPU is far slower: in the image on 18 cores, 30 s of audio took 196 s, so a full song takes about half an hour. Weights are never committed (the root `.gitignore` drops `*.ckpt`, `*.pth`, `*.pt`, `*.safetensors`, `*.onnx` and friends) and never baked into the image, so its build downloads no model.

### Alignment model

| Step             | Model file                          | From                                                                                   | Download |
| :--------------- | :---------------------------------- | :------------------------------------------------------------------------------------- | -------: |
| Lyrics alignment | `mms_fa.pt` (torchaudio's `MMS_FA`) | `dl.fbaipublicfiles.com/mms/torchaudio/ctc_alignment_mling_uroman/model.pt` (Meta CDN) |  1.26 GB |

[torchaudio](https://github.com/pytorch/audio) (BSD-2-Clause) downloads it on first use into `ENCORE_MODELS_DIR` as `mms_fa.pt`, over HTTPS; Meta publishes no checksum for it. It is a 315M-parameter wav2vec2 model from Meta's _Massively Multilingual Speech_ (MMS), trained for forced alignment on 1,130 languages, scoring 26 romanized letters plus the apostrophe. [uroman](https://github.com/isi-nlp/uroman) (MIT-style; it asks that publications say "This project uses the universal romanizer software 'uroman' written by Ulf Hermjakob, USC Information Sciences Institute (2015-2020)") turns any script into those letters. The worker runs the model on the same device as the separator (CUDA, MPS or CPU), in float32.

Weight licence: **CC-BY-NC 4.0** (Meta's MMS terms, as torchaudio's documentation states). Free to use with attribution, but **not for commercial purposes**. Encore never redistributes the weights: each install downloads them itself. A commercial deployment must not run this step with these weights.

Run time on the Apple M5 Pro: alignment adds 25–37 s to a 4–5 minute job (a wide and a narrow pass of three hearings per line, model load included), and the first run adds the 1.26 GB download (about 30 s here).

Aligners compared (December 2026):

- **torchaudio `MMS_FA` + uroman (chosen)**: one 2.6 MB wheel (torchaudio 2.11 is built on the LibTorch stable ABI, so it runs on the worker's torch 2.15) plus uroman and `regex`. The CTC Viterbi is about 25 lines of NumPy in `align.py`, so the tests run it without torch.
- **`ctc-forced-aligner`**: the same MMS weights, through `transformers`. MahmoudAshraf97's original (BSD-2-Clause) installs only from git, builds a C++ extension and pulls in `transformers`, `torchcodec`, `nltk` and GPL-2.0 `Unidecode`. The `ctc-forced-aligner` package on PyPI is a different fork (Deskpai) under its own licence, with an ONNX export of the weights from its own repository.
- **WhisperX alignment**: one wav2vec2 model per language (English is torchaudio's MIT `WAV2VEC2_ASR_BASE_960H`; Japanese, Chinese and Korean are 1.2 GB community models from Hugging Face), so CJK needs a model per language. whisperx 3.8 pins `torch~=2.8` and `python<3.14`, so it does not install beside the separator stack, and it pulls in faster-whisper, CTranslate2 and pyannote.

## Commands

Run from `workers/ai-separator`. Needs [uv](https://docs.astral.sh/uv/) 0.13 and `ffmpeg` (with libopus) on `PATH`; `uv sync` installs Python 3.14 itself if missing.

```bash
uv sync --extra separator   # the ML stack (torch, audio-separator, torchaudio, uroman): only to run real jobs
uv run ruff check
uv run ruff format --check
uv run pytest
```

Plain `uv sync`, as CI runs it, leaves the ML stack out: tests replace the models with a fake, so they never import torch or download weights. They do run ffmpeg.

Python is pinned to 3.14 (`requires-python = ">=3.14,<3.15"`, `.python-version`): PyTorch 2.15 already ships 3.15 wheels, but `onnxruntime` 1.32 and `samplerate`, which the separator stack needs, stop at 3.14 (December 2026). audio-separator pins `beartype<0.19`, which cannot read 3.14 annotations, so `pyproject.toml` overrides it to `>=0.22`.

```bash
docker build -t encore-ai-separator .
docker run --rm -i -v encore-models:/models -v /path/to/library:/library encore-ai-separator - < request.json
```

The image runs the CLI as a non-root user, so the mounted library must be writable by uid 65532. It carries PyTorch with CUDA, as PyPI ships it for Linux: add `--gpus all` to use an NVIDIA GPU. That makes it big, about 6.5 GB, of which 5.4 GB is the CUDA stack. None of this is part of `bun run check` or Turborepo, so contributors without Python can still run the root checks. CI runs it in a path-filtered AI worker workflow (`workers/ai-separator/**`, plan §11.3). Releases are tagged `ai-worker/vX.Y.Z`.
