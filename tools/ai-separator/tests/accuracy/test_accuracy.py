"""Word sync accuracy on real songs: `uv run --extra separator pytest -m accuracy`.

The songs are .ksong bundles in ~/.cache/encore/golden/bundles, run through
`ai-separator --resync` so they hold their source lyrics.line.json. They contain lyrics, so they never
enter the repo: baseline.json keeps only each song's counts, keyed by its manifest id. A song fails
when it aligns more than one line fewer than its baseline.
"""

import json
from pathlib import Path

import pytest

from ai_separator.align import align
from ai_separator.cli import SOURCE, models_dir

GOLDEN = Path.home() / ".cache/encore/golden/bundles"
BASELINE = json.loads((Path(__file__).parent / "baseline.json").read_text())

pytestmark = [
    pytest.mark.accuracy,
    pytest.mark.skipif(not GOLDEN.is_dir(), reason="no golden songs in ~/.cache/encore/golden"),
]


def bundles() -> dict[str, Path]:
    return {json.loads((b / "manifest.json").read_text())["id"]: b for b in GOLDEN.glob("*.ksong")}


@pytest.mark.parametrize("song", sorted(BASELINE))
def test_aligned_lines(song: str, tmp_path: Path) -> None:
    pytest.importorskip("torchaudio", reason="needs the separator extra")
    bundle = bundles().get(song)
    if bundle is None:
        pytest.skip("not among this machine's golden songs")
    assets = json.loads((bundle / "manifest.json").read_text())["assets"]
    vocals = [bundle / assets[role]["path"] for role in ("lead", "backing") if role in assets]
    got = align(bundle / SOURCE, vocals, models_dir(), out=tmp_path / "lyrics.json")
    want = BASELINE[song]
    assert got is not None
    assert got["lines"] == want["lines"]
    assert got["aligned"] >= want["aligned"] - 1, f"{got} against the baseline {want}"
