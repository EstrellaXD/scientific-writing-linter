"""Linter of scientific manuscripts in Markdown: prose, figure legends, field vocabulary and marks of language-model text.

    swlint                                  # everything that swlint.toml names
    swlint prose results.md                 # one scope, one part
    swlint legend fig2                      # one legend
    swlint --slop                           # only the marks of language-model text
    swlint --json                           # the findings as one JSON object, for other programs
    swlint draft.md --profile nature        # without swlint.toml: each file is one part
    swlint vocabulary --help                # field dictionaries
    swlint calibrate <folder>               # sentence profile of published papers (JATS XML)

A scope (prose, legend) limits the checks; a part or a legend name limits the files. Rules, limits and their sources:
rules/base.toml, the profiles and swlint.toml. Exit status 1 when an error is found.
"""
from __future__ import annotations

import argparse
import json
import os
import sys
from collections import Counter
from collections.abc import Callable, Sequence
from dataclasses import asdict, dataclass
from fnmatch import fnmatchcase
from pathlib import Path

from . import calibrate, legend, prose, style, vocabulary
from .core import Finding, Text, spelling_findings, word_count
from .legend import Legend
from .project import BODY, CONFIG, DEFAULT_KIND, Project, find_config, from_files, load

SCOPES = ("prose", "legend")
RANK = {"error": 0, "warn": 1, "info": 2}
SLOP = ("ai-*", "llm-vocabulary", "transition-openers", "em-dash")
Check = Callable[[Project, set[str], list[Legend]], tuple[list[Finding], list[Text]]]


@dataclass(frozen=True)
class Extension:
    """Checks of a project that the package does not hold (for example the text of figure files). check receives the
    selected scopes and legends and returns its findings and the texts that the spelling and vocabulary checks also read."""
    scopes: tuple[str, ...]
    check: Check


def collect(project: Project, scopes: set[str], names: list[str], extensions: Sequence[Extension] = ()) -> list[Finding]:
    legends = legend.load(project)
    figures = {(x.kind, x.number): x for x in legends}
    parts = [f for f in project.parts if not names or f in names]
    selected = [x for x in legends if not names or x.name in names]
    findings: list[Finding] = []
    texts: list[Text] = []
    if "prose" in scopes:
        findings += prose.lint(project, parts, figures if legends else None)
        texts += [Text(f, p.line, p.text) for f in parts for p in prose.paragraphs(project, f)]
    if "legend" in scopes:
        findings += legend.lint(project, selected, figures)
        texts += [Text(x.path, x.line, x.text) for x in selected]
        if not names:
            findings += legend.lineup(project, legends)
            findings += legend.definitions(legends)
    for extension in extensions:
        if scopes & set(extension.scopes):
            found, read = extension.check(project, scopes, selected)
            findings += found
            texts += read
    main_text = [t for t in texts if project.parts.get(t.path, DEFAULT_KIND) in BODY]
    return [*findings, *spelling_findings(project.rules, texts), *vocabulary.findings(project, main_text),
            *vocabulary.llm_findings(project, texts)]


def tool(arguments: list[str], config: Path | None) -> int:
    if arguments[0] == "calibrate":
        parser = argparse.ArgumentParser(prog="swlint calibrate", description=calibrate.__doc__,
                                         formatter_class=argparse.RawDescriptionHelpFormatter)
        parser.add_argument("folder", type=Path)
        calibrate.main(parser.parse_args(arguments[1:]).folder.expanduser())
        return 0
    parser = argparse.ArgumentParser(prog="swlint vocabulary", description=vocabulary.__doc__,
                                     formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("command", choices=[*vocabulary.COMMANDS, "count"])
    parser.add_argument("arguments", nargs="+", help="a folder, or the words to count")
    parser.add_argument("--config", type=Path, help=f"path of {CONFIG}")
    args = parser.parse_args(arguments[1:])
    path = args.config or config or find_config(Path.cwd())
    if path is None:
        parser.error(f"no {CONFIG} in this folder or above it")
    project = load(path)
    if args.command == "count":
        vocabulary.count(project, args.arguments)
    else:
        vocabulary.COMMANDS[args.command](project, Path(args.arguments[0]).expanduser())
    return 0


def main(argv: Sequence[str] | None = None, extensions: Sequence[Extension] = (), config: Path | None = None) -> int:
    arguments = list(sys.argv[1:] if argv is None else argv)
    if arguments[:1] in (["vocabulary"], ["calibrate"]):
        return tool(arguments, config)
    scope_names = (*SCOPES, *(scope for extension in extensions for scope in extension.scopes if scope not in SCOPES))
    parser = argparse.ArgumentParser(prog="swlint", description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("targets", nargs="*", help=f"scopes ({', '.join(scope_names)}), parts, legend names or files")
    parser.add_argument("--errors", action="store_true", help="show errors only")
    parser.add_argument("--select", nargs="+", metavar="PATTERN", help="keep only the rules that match, for example 'ai-*'")
    parser.add_argument("--slop", action="store_true", help=f"keep only the marks of language-model text: {' '.join(SLOP)}")
    parser.add_argument("--json", action="store_true", help="print the findings as one JSON object, each with its matched text")
    parser.add_argument("--config", type=Path, help=f"path of {CONFIG}; default: this folder or the nearest one above it")
    parser.add_argument("--profile", action="append", default=[], help=f"rule profile for files without {CONFIG}: nature")
    args = parser.parse_args(arguments)

    scopes = {t for t in args.targets if t in scope_names} or set(scope_names)
    names = [t for t in args.targets if t not in scope_names]
    path = args.config or config or find_config(Path.cwd())
    if path is not None:
        project = load(path)
        inside = {str(Path(n).resolve().relative_to(project.root)): n for n in names if Path(n).resolve().is_relative_to(project.root)}
        names = [next((part for part, given in inside.items() if given == n and part in project.parts), n) for n in names]
        known = {*project.parts, *(Path(p).stem for p in project.legend_files)}
        if unknown := [n for n in names if n not in known]:
            parser.error(f"unknown target {', '.join(unknown)}; choose from {', '.join([*scope_names, *sorted(known)])}")
    elif names and all(Path(n).is_file() for n in names):
        project = from_files(names, args.profile)
    else:
        parser.error(f"no {CONFIG} in this folder or above it: name the Markdown files to check")

    findings = collect(project, scopes, names, extensions)
    if patterns := (*(args.select or ()), *(SLOP if args.slop else ())):
        findings = [f for f in findings if any(fnmatchcase(f.rule, pattern) for pattern in patterns)]
    shown = [f for f in findings if f.severity == "error" or not args.errors]
    if args.json:
        print(json.dumps({"findings": [asdict(f) for f in sorted(shown, key=lambda f: (f.path, f.line or 0, RANK[f.severity], f.rule))]},
                         ensure_ascii=False))
        return 1 if any(f.severity == "error" for f in findings) else 0
    for f in sorted(shown, key=lambda f: (f.path, f.line or 0, RANK[f.severity], f.rule)):
        where = os.path.relpath(project.root / f.path, Path.cwd()) + (f":{f.line}" if f.line else "")
        tail = f"  «{f.excerpt}»" if f.excerpt else ""
        print(f"{where}: {f.severity} [{f.rule}] {f.message}{tail}")

    count = Counter(f.severity for f in findings)
    print(f"\n{count['error']} errors, {count['warn']} warnings, {count['info']} notes")
    for severity in ("error", "warn"):
        rules = Counter(f.rule for f in findings if f.severity == severity)
        if rules:
            print(f"  {severity}: " + ", ".join(f"{rule} {n}" for rule, n in rules.most_common()))
    bodies = {part: prose.body(project, part) for part in project.parts if "prose" in scopes and (not names or part in names)}
    if measured := {part: text for part, text in bodies.items() if any(style.split(t) for _, t in text)}:
        print("\nWords per sentence     sentences  median  90th pct  longest  over 40 words   published median  published over 40")
        for part, text in measured.items():
            p, ref = style.profile(text), style.reference(project.rules, project.parts[part])
            words = sum(map(word_count, (t for _, t in text)))
            print(f"{part[:22]:22s} {p.sentences:9d} {p.median:7g} {p.p90:9d} {p.longest:8d} {p.over_40:14.0%}   "
                  f"{ref['median'][0]:>8g} to {ref['median'][1]:<5g} {ref['over_40'][0]:>8.0%} to {ref['over_40'][1]:.0%}   "
                  f"{words:,} words")
        print(f"published: {project.rules.table['reference']['source']}")
    return 1 if count["error"] else 0
