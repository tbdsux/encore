"""`.ksong` folder bundles: finding them, and the files a `manifest.json` lists."""

import json
from dataclasses import dataclass
from pathlib import Path
from typing import Any

SKIPPED = "skipped, only .ksong folder bundles can be upgraded"


@dataclass(frozen=True)
class Bundle:
    """A `.ksong` folder bundle: a folder with a `manifest.json` (manifest.schema.json)."""

    path: Path

    def manifest(self) -> dict[str, Any]:
        """The bundle's `manifest.json`, read now."""
        manifest = json.loads((self.path / "manifest.json").read_text())
        if not isinstance(manifest, dict):
            raise TypeError("manifest.json is not an object")
        return manifest

    def write(self, manifest: dict[str, Any]) -> None:
        """Replaces the bundle's `manifest.json`; a reader never sees half of it."""
        partial = self.path / ".manifest.json.partial"
        partial.write_text(json.dumps(manifest, indent=2, ensure_ascii=False))
        partial.replace(self.path / "manifest.json")

    def asset(self, role: str) -> str | None:
        """The bundle-relative path of `assets.<role>` in its `manifest.json`, if it has one."""
        manifest = self.manifest()
        try:
            entry = manifest["assets"].get(role)
            path = None if entry is None else (self.path / entry["path"]).resolve()
        except (AttributeError, KeyError, TypeError) as err:
            raise ValueError(f"manifest.json has no assets.{role}.path") from err
        if path is None:
            return None
        if not path.is_relative_to(self.path.resolve()):
            raise ValueError(f"{role} is outside the bundle: {path}")
        return entry["path"]

    def base_audio(self) -> Path:
        """The bundle's original audio: `assets.baseAudio` in its `manifest.json`."""
        if path := self.asset("baseAudio"):
            return self.path / path
        raise ValueError("manifest.json has no assets.baseAudio.path")


def is_bundle(path: Path) -> bool:
    return path.suffix.lower() == ".ksong"


def find(paths: list[Path]) -> tuple[list[tuple[Path, str]], list[str]]:
    """The folder bundles at or under `paths`, each with the name its summary line gives it, and a
    summary line for each zip bundle or loose file passed over. Hidden folders, such as Encore's
    `.encore-trash` and `.saving-*`, are not searched."""
    bundles: dict[Path, tuple[Path, str]] = {}
    notes: list[str] = []

    def add(path: Path, name: str) -> None:
        if path.is_dir():
            bundles.setdefault(path.resolve(), (path, name))
        else:
            notes.append(f"{name}: {SKIPPED}")

    for top in paths:
        if is_bundle(top) or not top.is_dir():
            add(top, str(top))
            continue
        for root, dirs, files in top.walk():  # symlinks land in files, and are not searched
            dirs[:] = sorted(d for d in dirs if not d.startswith("."))
            for name in sorted(n for n in [*dirs, *files] if is_bundle(Path(n))):
                if not name.startswith("."):
                    add(root / name, str((root / name).relative_to(top)))
            dirs[:] = [d for d in dirs if not is_bundle(Path(d))]
    return list(bundles.values()), notes
