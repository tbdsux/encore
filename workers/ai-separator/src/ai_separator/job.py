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


class InvalidJobRequestError(ValueError):
    """The job request does not match the contract."""


@dataclass(frozen=True)
class JobRequest:
    """`core/ai` asks the worker to add stems and a pitch map to one `.ksong` bundle."""

    id: str
    song_id: str
    bundle_path: Path

    @classmethod
    def from_json(cls, data: object) -> JobRequest:
        """Validates a decoded JSON request: `{"id", "songId", "bundlePath"}`, nothing else."""
        if not isinstance(data, dict):
            raise InvalidJobRequestError("expected a JSON object")
        if unknown := data.keys() - {"id", "songId", "bundlePath"}:
            raise InvalidJobRequestError(f"unknown fields: {', '.join(sorted(unknown))}")
        job_id, song_id, bundle = data.get("id"), data.get("songId"), data.get("bundlePath")
        if not isinstance(job_id, str) or not job_id:
            raise InvalidJobRequestError("id must be a non-empty string")
        if not isinstance(song_id, str) or not SONG_ID.fullmatch(song_id):
            raise InvalidJobRequestError("songId must be a ULID or a lowercase UUID")
        if not isinstance(bundle, str) or not Path(bundle).is_absolute():
            raise InvalidJobRequestError("bundlePath must be an absolute path")
        return cls(job_id, song_id, Path(bundle))

    def base_audio(self) -> Path:
        """The bundle's original audio: `assets.baseAudio` in its `manifest.json`."""
        manifest = json.loads((self.bundle_path / "manifest.json").read_text())
        try:
            path = (self.bundle_path / manifest["assets"]["baseAudio"]["path"]).resolve()
        except (KeyError, TypeError) as err:
            raise ValueError("manifest.json has no assets.baseAudio.path") from err
        if not path.is_relative_to(self.bundle_path.resolve()):
            raise ValueError(f"baseAudio is outside the bundle: {path}")
        return path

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
