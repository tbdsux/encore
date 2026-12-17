---
title: Models
description: The separation and alignment models ksong separate downloads, their licences, devices and run times.
sidebar:
  order: 7
---

Every model downloads on first use into `ENCORE_MODELS_DIR` (default `~/.cache/encore/models`; `/models` in the Docker image, a volume). Later runs work offline. Weights are never committed (the root `.gitignore` drops `*.ckpt`, `*.pth`, `*.pt`, `*.safetensors`, `*.onnx` and friends) and never baked into the image, so its build downloads no model.

## Separation models

[`audio-separator`](https://github.com/nomadkaraoke/python-audio-separator) (MIT) runs both models. It downloads each file and checks it against the SHA-256 the package publishes.

| Pass | Model file                                                 | Split                         | Download |
| :--- | :--------------------------------------------------------- | :---------------------------- | -------: |
| 1    | `model_bs_roformer_ep_317_sdr_12.9755.ckpt` (viperx)       | instrumental / vocals         |   639 MB |
| 2    | `mel_band_roformer_karaoke_aufr33_viperx_sdr_10.1956.ckpt` | lead / backing, on the vocals |   913 MB |

About 1.55 GB in all, plus small YAML configs. Files come from audio-separator's GitHub release mirror, then the UVR model repository (`TRvlvr/model_repo`).

:::caution[Weight licences]
Neither checkpoint ships a licence file from its authors (community releases by viperx and aufr33). Some mirrors label them MIT, others non-commercial. Encore never redistributes them: each install downloads them itself. Check the terms before any commercial use.
:::

## Alignment model

| Step             | Model file                          | From     | Download |
| :--------------- | :---------------------------------- | :------- | -------: |
| Lyrics alignment | `mms_fa.pt` (torchaudio's `MMS_FA`) | Meta CDN |  1.26 GB |

[torchaudio](https://github.com/pytorch/audio) (BSD-2-Clause) downloads it over HTTPS from `dl.fbaipublicfiles.com/mms/torchaudio/ctc_alignment_mling_uroman/model.pt` as `mms_fa.pt`; Meta publishes no checksum for it. It is a 315M-parameter wav2vec2 model from Meta's _Massively Multilingual Speech_ (MMS), trained for forced alignment on 1,130 languages, scoring 26 romanized letters plus the apostrophe. [uroman](https://github.com/isi-nlp/uroman) (MIT-style) turns any script into those letters; it asks that publications say "This project uses the universal romanizer software 'uroman' written by Ulf Hermjakob, USC Information Sciences Institute (2015-2020)".

:::danger[Not for commercial use]
The alignment weights are **CC-BY-NC 4.0** (Meta's MMS terms, as torchaudio's documentation states): free to use with attribution, but not for commercial purposes. Encore never redistributes the weights: each install downloads them itself. A commercial deployment must not run this step with these weights.
:::

## Devices and run time

`ksong separate` uses CUDA when PyTorch sees an NVIDIA GPU, Apple Silicon (MPS) on a Mac, and the CPU otherwise. Separation runs in float16 on the GPUs (twice as fast, same audio); alignment runs on the same device in float32.

| Where                         | Run time                                                                                                     |
| :---------------------------- | :----------------------------------------------------------------------------------------------------------- |
| Apple M5 Pro, a 4:24 song     | About 4.5 minutes of separation (267 s: pass 1 177 s, pass 2 83 s, encoding 7 s)                             |
| Apple M5 Pro, alignment       | Adds 25–37 s to a 4–5 minute song (a wide and a narrow pass of three hearings per line, model load included) |
| Apple M5 Pro, first run       | Adds about 45 s of separation model downloads, and about 30 s for the alignment model                        |
| CPU, Docker image on 18 cores | 30 s of audio took 196 s, so a full song takes about half an hour                                            |

## Aligners compared

Compared in December 2026:

- **torchaudio `MMS_FA` + uroman (chosen):** one 2.6 MB wheel (torchaudio 2.11 is built on the LibTorch stable ABI, so it runs on this tool's torch 2.15) plus uroman and `regex`. The CTC Viterbi is about 25 lines of NumPy in `align.py`, so the tests run it without torch.
- **`ctc-forced-aligner`:** the same MMS weights, through `transformers`. MahmoudAshraf97's original (BSD-2-Clause) installs only from git, builds a C++ extension and pulls in `transformers`, `torchcodec`, `nltk` and GPL-2.0 `Unidecode`. The `ctc-forced-aligner` package on PyPI is a different fork (Deskpai) under its own licence, with an ONNX export of the weights from its own repository.
- **WhisperX alignment:** one wav2vec2 model per language (English is torchaudio's MIT `WAV2VEC2_ASR_BASE_960H`; Japanese, Chinese and Korean are 1.2 GB community models from Hugging Face), so CJK needs a model per language. whisperx 3.8 pins `torch~=2.8` and `python<3.14`, so it does not install beside the separator stack, and it pulls in faster-whisper, CTranslate2 and pyannote.
