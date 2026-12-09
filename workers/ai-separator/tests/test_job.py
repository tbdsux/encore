import json
import re
from pathlib import Path

import pytest

from ai_separator.job import SONG_ID, InvalidJobRequestError, JobRequest, JobState

PROTOCOL = Path(__file__).resolve().parents[3] / "packages/protocol"
VALID = {"id": "job-1", "songId": "01JF8Z5Q4N2V7XK3M9T6R8W0YC", "bundlePath": "/library/a.ksong"}


def test_states_match_protocol_job_status() -> None:
    openapi = (PROTOCOL / "openapi.yaml").read_text()
    enum = re.search(r"status: \{ enum: \[(.+?)\] \}", openapi)
    assert enum is not None
    assert [s.value for s in JobState] == enum[1].split(", ")


def test_song_id_matches_protocol_pattern() -> None:
    schema = json.loads((PROTOCOL / "schemas/manifest.schema.json").read_text())
    assert schema["properties"]["id"]["pattern"] == SONG_ID.pattern


def test_parses_valid_request() -> None:
    request = JobRequest.from_json(VALID)
    assert request == JobRequest("job-1", "01JF8Z5Q4N2V7XK3M9T6R8W0YC", Path("/library/a.ksong"))
    resync = JobRequest.from_json(VALID | {"lyricOffsetMs": -1500, "alignOnly": True})
    assert (resync.lyric_offset_ms, resync.align_only) == (-1500, True)


@pytest.mark.parametrize(
    "data",
    [
        [],
        VALID | {"extra": 1},
        VALID | {"id": ""},
        {k: v for k, v in VALID.items() if k != "songId"},
        VALID | {"songId": "01JF8Z5Q4N2V7XK3M9T6R8W0YC\n"},
        VALID | {"songId": "not-a-ulid"},
        VALID | {"bundlePath": "relative/a.ksong"},
        VALID | {"bundlePath": 42},
        VALID | {"lyricOffsetMs": 1.5},
        VALID | {"lyricOffsetMs": True},
        VALID | {"alignOnly": 1},
    ],
)
def test_rejects_invalid_request(data: object) -> None:
    with pytest.raises(InvalidJobRequestError):
        JobRequest.from_json(data)


def test_as_job_is_a_protocol_job() -> None:
    job = JobRequest.from_json(VALID).as_job(JobState.FAILED, "boom")
    assert json.loads(json.dumps(job)) == {
        "id": "job-1",
        "type": "ai_upgrade",
        "status": "failed",
        "songId": "01JF8Z5Q4N2V7XK3M9T6R8W0YC",
        "error": "boom",
    }
