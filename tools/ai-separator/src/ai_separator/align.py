"""Forced alignment of known lyrics to the vocal stems (plan §3.2, priority 4).

LRCLIB times lines only, so the player sweeps each line evenly. This step finds when each word is
sung by matching the lyrics' letters to the isolated vocals, lead and backing summed: choruses
sung by the group and the echoes LRCLIB writes in parentheses land in the backing stem. It is
alignment, not transcription.
Each line is aligned alone, in a window from its own start stamp to the next line's plus a margin,
so one bad line cannot derail the rest, and a line that aligns badly keeps its even sweep.

LRCLIB records are often timed to another master of the song, whose intro is longer or shorter:
every stamp is off by the same few seconds, beyond the margin. So the lines are first aligned in
wide windows, and when enough of them agree on an offset, all the stamps move by it before each
line is aligned in its narrow window.

torchaudio's `MMS_FA` model (wav2vec2, 1,130 languages) scores romanized letters, so uroman
romanizes the text first and any script works. CJK text aligns per character.

Its letter probabilities say little about singing: lines it aligns right often score as low as
lines it gets wrong. Stability tells them apart, so each line is aligned three times, with the
model hearing 0, 1 and 2 s more audio around the window; each word takes the middle of the three
answers, and a line is kept only when the three agree and it stays anchored to its stamps.
"""

import itertools
import json
import logging
import re
import time
from collections.abc import Callable
from pathlib import Path

import numpy as np

from ai_separator.separate import ffmpeg

MODEL_FILE = "mms_fa.pt"
LABELS = "-aienoutsrmkldghybpwcvjzf'qx*"  # MMS_FA.get_dict(): blank first, star last
BLANK, STAR = 0, len(LABELS) - 1
RATE = 16000  # MMS_FA's input rate
FRAME_MS = 20  # one frame of log-probs per 320 samples
MARGIN_MS = 1000  # how far the first word may stray from the line's stamp
CONTEXTS_MS = (0, 1000, 2000)  # each window is heard three times, with this much more around it
MAX_SPREAD_MS = 150  # mean distance of the three word starts from their median
SEARCH_MS = 4000  # how far a whole record's stamps may be off this recording
MIN_VOTES = 3  # lines that must align in the wide windows before every stamp moves
MAX_SCATTER_MS = 500  # how closely their offsets must agree: median distance from their median
# Han, kana and Hangul align per character; small kana and ー stay with the one before.
CJK = (
    "\u1100-\u11ff\u2e80-\u2fdf\u3040-\u30ff\u3130-\u318f\u3400-\u4dbf\u4e00-\u9fff"
    "\uac00-\ud7af\uf900-\ufaff\uff66-\uff9f\U00020000-\U0003ffff"
)
SMALL_KANA = "ぁぃぅぇぉっゃゅょゎァィゥェォッャュョヮヵヶー"
TOKEN = re.compile(rf"[{CJK}][{SMALL_KANA}]*[^\w\s]*\s*|[^\s{CJK}]+\s*")

type Emissions = Callable[[np.ndarray], np.ndarray]  # 16 kHz mono -> log-probs, frames x LABELS
type Romanize = Callable[[str], str]

log = logging.getLogger(__name__)


def torch_device() -> str:
    """cuda, mps (Apple Silicon) or cpu: where torch runs the models."""
    import torch

    return "cuda" if torch.cuda.is_available() else "mps" if torch.mps.is_available() else "cpu"


def load_model(models: Path) -> Emissions:
    """MMS_FA on CUDA, Apple Silicon (MPS) or the CPU; downloads it into `models` on first use."""
    import torch  # imports torch, so only once a job runs
    import torchaudio

    bundle = torchaudio.pipelines.MMS_FA
    assert "".join(bundle.get_dict()) == LABELS
    device = torch_device()
    dl = {"model_dir": str(models), "file_name": MODEL_FILE, "progress": False}
    model = bundle.get_model(dl_kwargs=dl).to(device).eval()

    def emissions(audio: np.ndarray) -> np.ndarray:
        with torch.inference_mode():
            out, _ = model(torch.tensor(audio, device=device)[None])
        return out[0].cpu().numpy()

    return emissions


def romanizer() -> Romanize:
    import uroman

    return uroman.Uroman().romanize_string


def words(text: str, romanize: Romanize) -> list[tuple[str, list[int]]]:
    """The line's tokens as rendered, with the label ids of their romanized letters."""
    out: list[tuple[str, list[int]]] = []
    carry = ""
    for piece in TOKEN.findall(text):
        ids = [LABELS.index(c) for c in romanize(piece).lower() if c in LABELS[1:STAR]]
        if ids:
            out.append((carry + piece, ids))
            carry = ""
        elif out:  # punctuation, digits, ♪: nothing to align, so it rides with the word before
            out[-1] = (out[-1][0] + piece, out[-1][1])
        else:
            carry += piece
    return out


def ctc_align(log_probs: np.ndarray, targets: list[int]) -> np.ndarray:
    """Viterbi CTC forced alignment: for each frame, the index of its target, or -1 for blank."""
    ext = np.full(2 * len(targets) + 1, BLANK)
    ext[1::2] = targets
    may_skip = np.zeros(len(ext), bool)  # a blank between two different labels may be skipped
    may_skip[3::2] = ext[3::2] != ext[1:-2:2]
    em = log_probs[:, ext]
    score = np.full(len(ext), -np.inf)
    score[:2] = em[0, :2]
    back = np.zeros(em.shape, np.int8)
    for t in range(1, len(em)):
        step = np.r_[-np.inf, score[:-1]]
        skip = np.where(may_skip, np.r_[-np.inf, -np.inf, score[:-2]], -np.inf)
        moves = np.stack([score, step, skip])
        back[t] = moves.argmax(0)
        score = moves.max(0) + em[t]
    state = len(ext) - 1 if score[-1] >= score[-2] else len(ext) - 2
    if not np.isfinite(score[state]):
        raise ValueError("the window is too short for the line")
    path = np.empty(len(em), int)
    for t in range(len(em) - 1, -1, -1):
        path[t] = state
        state -= back[t, state]
    return np.where(path % 2 == 1, path // 2, -1)


def align_line(log_probs: np.ndarray, line: list[tuple[str, list[int]]]) -> np.ndarray:
    """Each word's first and past-last frame, as rows."""
    # Stars at both ends soak up the neighbouring lines' singing inside the margins.
    targets = [STAR, *(i for _, ids in line for i in ids), STAR]
    frame_target = ctc_align(log_probs, targets)
    bounds = np.cumsum([1] + [len(ids) for _, ids in line])
    spans = []
    for first, end in itertools.pairwise(bounds):
        frames = np.flatnonzero((frame_target >= first) & (frame_target < end))
        spans.append((frames[0], frames[-1] + 1))
    return np.array(spans)


def backing(line: list[tuple[str, list[int]]]) -> list[bool]:
    """Which of a line's words are in parentheses: backing vocals, which may echo into the next
    line."""

    def opened(text: str) -> int:
        return sum(map(text.count, "(\uff08")) - sum(map(text.count, ")\uff09"))  # and full-width

    depth, inside = 0, []
    for text, _ in line:
        # Brackets before a word's letters are its own; after them (a spaced "(" rides with the
        # word before, as one does after a CJK character) they open or close what follows.
        at = next((i for i, c in enumerate(text) if c.isalnum()), len(text))
        depth = max(0, depth + opened(text[:at]))
        inside.append(depth > 0)
        depth = max(0, depth + opened(text[at:]))
    return inside


def save(path: Path, doc: dict) -> None:
    """Writes a lyrics document through a `.partial` file, so a failed run never leaves half of
    one."""
    partial = path.with_name(f"{path.name}.partial")
    partial.write_text(json.dumps(doc, ensure_ascii=False))
    partial.replace(path)


def align(
    lyrics: Path, vocals: list[Path], models: Path, *, offset_ms: int = 0, out: Path | None = None
) -> dict[str, int] | None:
    """Adds word tokens to the line-timed lyrics document `lyrics`, timed to the `vocals` stems
    (the lead, and the backing when there is one), summed, and writes it to `out` (by default
    `lyrics` itself).

    Writes it when at least one line aligned and returns the protocol `alignment`: the lines it
    tried (those with letters to align), the lines it kept, and `shiftMs`, how far every stamp
    moved: first by `offset_ms` (the user's nudge), then by the record's offset, when the lines
    agree on one. Lines that did not align keep their (moved) stamps and get one token over the
    whole line: the same even sweep as before. Each line's `timing` says which it got.
    """
    doc = json.loads(lyrics.read_text())
    if doc.get("timingGranularity") != "line":
        return None  # plain lyrics have no stamps to anchor on, word-timed ones need nothing
    for line in doc["lines"]:  # the nudge becomes part of the timing
        line["startMs"] = max(0, line["startMs"] + offset_ms)
        line["endMs"] = max(0, line["endMs"] + offset_ms)
    started = time.perf_counter()
    stems = [
        np.frombuffer(ffmpeg("-i", str(p), "-ac", "1", "-ar", str(RATE), "-f", "f32le", "-"), "<f4")
        for p in vocals
    ]
    audio = np.zeros(max(len(s) for s in stems), "<f4")
    for stem in stems:
        audio[: len(stem)] += stem
    emissions, romanize = load_model(models), romanizer()

    def heard(a: int, b: int, context: int, audio: np.ndarray = audio) -> np.ndarray:
        """Log-probs for `a` to `b` ms, from the model hearing `context` ms more on each side."""
        c = max(0, a - context)
        log_probs = emissions(audio[c * RATE // 1000 : (b + context) * RATE // 1000])
        return log_probs[(a - c) // FRAME_MS : (b - c) // FRAME_MS]

    song_ms = len(audio) * 1000 // RATE

    def fit(
        line_words: list[tuple[str, list[int]]], a: int, b: int, audio: np.ndarray = audio
    ) -> np.ndarray | None:
        """Each word's span in `a` to `b` ms, the middle of three hearings, when they agree."""
        a = max(0, a) // FRAME_MS * FRAME_MS  # whole frames, so the three views line up
        b = min(song_ms, b)
        if b - a < MARGIN_MS:  # a stamp past the audio
            return None
        try:
            views = np.array([align_line(heard(a, b, c, audio), line_words) for c in CONTEXTS_MS])
        except ValueError:  # a window too short for the line's letters
            return None
        views = views * FRAME_MS + a
        spans = np.median(views, 0).astype(int)  # each word's middle opinion of three
        spread = np.abs(views[:, :, 0] - spans[:, 0]).mean()
        return spans if spread <= MAX_SPREAD_MS else None

    def anchored(spans: np.ndarray | None, start: int, end: int, last: int) -> bool:
        """Stamps run late, rarely early: a line starts by its stamp plus the margin, and no word
        of it starts after the next line's stamp (`end`) but its backing echo (after word `last`),
        inside the margin."""
        return spans is not None and spans[0, 0] <= start + MARGIN_MS and spans[last, 0] <= end

    lines = doc["lines"]
    starts = [line["startMs"] for line in lines]
    todo = []  # the lines with letters to align: their stamp and the next one (None: the last)
    for line in lines:
        if line_words := words(line["text"], romanize):  # not ♪, digits, an empty line
            start = line["startMs"]
            todo.append(
                (line, line_words, start, min((s for s in starts if s > start), default=None))
            )

    votes = []
    for _, line_words, start, following in todo:
        end = song_ms if following is None else following
        if (spans := fit(line_words, start - SEARCH_MS, end + SEARCH_MS)) is not None:
            votes.append(int(spans[0, 0]) - start)
    shift = int(np.median(votes)) if votes else 0
    # Too few lines, or lines that disagree, aligned to anything: the stamps stay.
    if len(votes) < MIN_VOTES or np.median(np.abs(np.array(votes) - shift)) > MAX_SCATTER_MS:
        shift = 0
    if shift:
        log.info("moved the lyrics %+d ms, as %d lines agree", shift, len(votes))

    for line in lines:  # every line moves, those that will not align too
        line["startMs"] = min(song_ms, max(0, line["startMs"] + shift))
        line["endMs"] = min(song_ms, max(line["startMs"], line["endMs"] + shift))
        line["tokens"] = [
            {"text": line["text"], "startMs": line["startMs"], "endMs": line["endMs"]}
        ]
        line["timing"] = "line"
    aligned = 0
    for line, line_words, start, following in todo:
        # The moved stamps as they are, not as clamped to the audio: a stamp past its end stays
        # there, and the song's end does not move.
        start += shift
        end = song_ms if following is None else following + shift
        last = ([i for i, echo in enumerate(backing(line_words)) if not echo] or [0])[-1]
        spans = fit(line_words, start - MARGIN_MS, end + MARGIN_MS)
        if not anchored(spans, start, end, last) and len(stems) > 1:  # backing can drown the lead
            spans = fit(line_words, start - MARGIN_MS, end + MARGIN_MS, stems[0])
        if not anchored(spans, start, end, last):
            log.info("line %s at %d ms keeps its even sweep", line["id"], start)  # no lyric text
            continue
        line["tokens"] = [
            {"text": text, "startMs": int(s), "endMs": int(e)}
            for (text, _), (s, e) in zip(line_words, spans, strict=True)
        ]
        line["startMs"], line["endMs"] = min(line["startMs"], int(spans[0, 0])), int(spans[-1, 1])
        line["timing"] = "word"
        aligned += 1
    tried = len(todo)
    log.info("aligned %d of %d lines in %.0fs", aligned, tried, time.perf_counter() - started)
    if not aligned:
        return None
    doc["timingGranularity"] = "word"
    save(out or lyrics, doc)
    return {"lines": tried, "aligned": aligned, "shiftMs": offset_ms + shift}
