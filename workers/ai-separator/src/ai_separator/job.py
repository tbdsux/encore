"""The `ai_upgrade` job contract between `core/ai` and this worker (plan §4.2, §12.4)."""

import json
import re
from dataclasses import dataclass
from enum import StrEnum
from pathlib import Path

# `SongId` in packages/protocol: a ULID or a lowercase UUID.
SONG_ID = re.compile(
    r"^([0-9A-HJKMNP-TV-Z]{26}|[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})$"
)


class JobState(StrEnum):
    """States of an `ai_upgrade` row in the `jobs` table (`Job.status` in openapi.yaml)."""

    QUEUED = "queued"
    PAUSED_PARTY_ACTIVE = "paused_party_active"
    RUNNING = "running"
    DONE = "done"
    FAILED = "failed"
    CANCELLED = "cancelled"


class InvalidJobRequestError(ValueError):
    """The job request does not match the contract."""


@dataclass(frozen=True)
class JobRequest:
    """`core/ai` asks the worker to add stems and a pitch map to one `.ksong` bundle."""

    id: str
    song_id: str
    bundle_path: Path
    lyric_offset_ms: int = 0
    align_only: bool = False

    @classmethod
    def from_json(cls, data: object) -> JobRequest:
        """Validates a decoded JSON request (`AiJobRequest` in openapi.yaml): `{"id", "songId",
        "bundlePath", "lyricOffsetMs"?, "alignOnly"?}`, nothing else."""
        if not isinstance(data, dict):
            raise InvalidJobRequestError("expected a JSON object")
        fields = {"id", "songId", "bundlePath", "lyricOffsetMs", "alignOnly"}
        if unknown := data.keys() - fields:
            raise InvalidJobRequestError(f"unknown fields: {', '.join(sorted(unknown))}")
        job_id, song_id, bundle = data.get("id"), data.get("songId"), data.get("bundlePath")
        offset, align_only = data.get("lyricOffsetMs", 0), data.get("alignOnly", False)
        if not isinstance(job_id, str) or not job_id:
            raise InvalidJobRequestError("id must be a non-empty string")
        if not isinstance(song_id, str) or not SONG_ID.fullmatch(song_id):
            raise InvalidJobRequestError("songId must be a ULID or a lowercase UUID")
        if not isinstance(bundle, str) or not Path(bundle).is_absolute():
            raise InvalidJobRequestError("bundlePath must be an absolute path")
        if type(offset) is not int:  # a bool is an int to isinstance
            raise InvalidJobRequestError("lyricOffsetMs must be an integer")
        if not isinstance(align_only, bool):
            raise InvalidJobRequestError("alignOnly must be a boolean")
        return cls(job_id, song_id, Path(bundle), offset, align_only)

    def asset(self, role: str) -> str | None:
        """The bundle-relative path of `assets.<role>` in its `manifest.json`, if it has one."""
        manifest = json.loads((self.bundle_path / "manifest.json").read_text())
        try:
            entry = manifest["assets"].get(role)
            path = None if entry is None else (self.bundle_path / entry["path"]).resolve()
        except (AttributeError, KeyError, TypeError) as err:
            raise ValueError(f"manifest.json has no assets.{role}.path") from err
        if path is None:
            return None
        if not path.is_relative_to(self.bundle_path.resolve()):
            raise ValueError(f"{role} is outside the bundle: {path}")
        return entry["path"]

    def base_audio(self) -> Path:
        """The bundle's original audio: `assets.baseAudio` in its `manifest.json`."""
        if path := self.asset("baseAudio"):
            return self.bundle_path / path
        raise ValueError("manifest.json has no assets.baseAudio.path")

    def as_job(
        self, status: JobState, error: str | None = None, **result: object
    ) -> dict[str, object]:
        """This job as a protocol `Job` object (packages/protocol/openapi.yaml)."""
        job: dict[str, object] = {
            "id": self.id,
            "type": "ai_upgrade",
            "status": status,
            "songId": self.song_id,
        }
        if error:
            job["error"] = error
        return job | result
