"""The manuscript that is checked: its folder, its parts, its legend files, its dictionaries and its rules.

swlint.toml names them. It is also a rule layer: every table of a rule file (term, phrases, limit, structure, ...) can stand
in it and adds to the built-in rules or replaces the entry of the same name.
"""
from __future__ import annotations

import tomllib
from dataclasses import dataclass
from importlib import resources
from pathlib import Path

from .core import Rules, builtin, compile_rules

CONFIG = "swlint.toml"
KINDS = ("abstract", "introduction", "results", "discussion", "methods", "supplement")
MAIN = ("introduction", "results", "discussion")
BODY = ("abstract", *MAIN)
DEFAULT_KIND = "results"


@dataclass(frozen=True)
class Project:
    root: Path
    parts: dict[str, str]
    legend_files: tuple[str, ...]
    dictionaries: dict[str, Path]
    llm_table: Path
    rules: Rules

    def files_of(self, *kinds: str) -> list[str]:
        return [file for file, kind in self.parts.items() if kind in kinds]


def packaged_llm_table() -> Path:
    return Path(str(resources.files(__package__) / "data" / "llm-excess-words.tsv"))


def find_config(start: Path) -> Path | None:
    return next((folder / CONFIG for folder in (start, *start.parents) if (folder / CONFIG).exists()), None)


def load(config: Path) -> Project:
    root = config.resolve().parent
    table = tomllib.loads(config.read_text())
    parts = dict(table.pop("parts", {}))
    if unknown := sorted(set(parts.values()) - set(KINDS)):
        raise SystemExit(f"{config}: unknown part kind {', '.join(unknown)}; choose from {', '.join(KINDS)}")
    legend_files = tuple(str(path.relative_to(root)) for pattern in table.pop("legends", {}).get("files", ())
                         for path in sorted(root.glob(pattern)))
    rules = compile_rules([builtin("base"), *map(builtin, table.pop("profiles", ())), table])
    vocabulary = rules.table["vocabulary"]
    return Project(root, parts, legend_files,
                   {name: root / path for name, path in vocabulary.get("dictionaries", {}).items()},
                   root / vocabulary["llm_table"] if "llm_table" in vocabulary else packaged_llm_table(), rules)


def from_files(files: list[str], profiles: list[str]) -> Project:
    """A project without a configuration file: each file is one part, its kind read from the file name."""
    parts = {file: next((kind for kind in KINDS if kind in Path(file).name.lower()), DEFAULT_KIND) for file in files}
    return Project(Path.cwd(), parts, (), {}, packaged_llm_table(), compile_rules([builtin("base"), *map(builtin, profiles)]))
