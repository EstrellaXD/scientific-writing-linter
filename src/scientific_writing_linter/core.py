"""Shared parts of the linter: findings, the rule table, Markdown masking and figure callouts."""
from __future__ import annotations

import math
import re
import tomllib
from collections.abc import Iterable, Iterator
from dataclasses import dataclass
from importlib import resources
from typing import Any, Literal

Severity = Literal["error", "warn", "info"]
Table = dict[str, Any]

HIDDEN = re.compile(r"%%.*?%%|<!--.*?-->|`[^`\n]*`|!?\[\[[^\]\n]*\]\]|(?<=\])\([^)\n]*\)|</?[a-z]+>", re.S)
PLACEHOLDER = re.compile(r"\[X\]|\[[^\]\n]*\bTBD\b[^\]\n]*\]|\*\([^)\n]*\)\*|\(ref\.?\)")
SENTENCE_BREAK = re.compile(r"(?<=[.!?])(?<!\bFig\.)(?<!\bFigs\.)(?<!\bal\.)(?<!\bvs\.)(?<!\bref\.)(?<!e\.g\.)(?<!i\.e\.)"
                            r"\s+(?=[A-Z*¹²³⁴⁵⁶⁷⁸⁹\[]|\d+-[A-Z])")
WORD = re.compile(r"\S*\w\S*")

CALLOUT = re.compile(r"(Extended Data |Supplementary )?Fig(s?)\. (?=\d)")
CALLOUT_ITEM = re.compile(r"(\d+)((?:[a-z](?:[–-][a-z])?)(?:,[a-z](?:[–-][a-z])?)*)?(?![a-z])")
CALLOUT_JOIN = re.compile(r"(?:, | and |–)(?=\d)")

MERGED_BY_ID = ("term", "phrases")
APPENDED = ("known_abbreviations", "accepted", "spelling", "disable")


@dataclass(frozen=True)
class Finding:
    path: str
    line: int | None
    severity: Severity
    rule: str
    message: str
    excerpt: str = ""
    match: str = ""


@dataclass(frozen=True)
class Term:
    id: str
    pattern: re.Pattern[str]
    scopes: frozenset[str]
    severity: Severity
    message: str
    source: str
    also: re.Pattern[str] | None
    unless: re.Pattern[str] | None
    files: frozenset[str]
    kinds: frozenset[str]
    except_heading: str


@dataclass(frozen=True)
class PhraseGroup:
    id: str
    scopes: frozenset[str]
    severity: Severity
    source: str
    replacement: dict[str, str]
    pattern: re.Pattern[str]


@dataclass(frozen=True)
class Callout:
    kind: str
    number: int
    letters: frozenset[str]
    start: int


@dataclass(frozen=True)
class Text:
    path: str
    line: int | None
    text: str


@dataclass(frozen=True)
class Rules:
    table: Table
    terms: tuple[Term, ...]
    phrases: tuple[PhraseGroup, ...]

    def limit(self, name: str) -> tuple[float, str]:
        """Value and source of a limit. A limit that no layer defines is infinite: its check never fires."""
        entry = self.table["limit"].get(name)
        return (entry["value"], entry["source"]) if entry else (math.inf, "")

    def structure(self, name: str) -> tuple[Any, str]:
        entry = self.table["structure"][name]
        return entry["value"], entry["source"]


def builtin(name: str) -> Table:
    return tomllib.loads((resources.files(__package__) / "rules" / f"{name}.toml").read_text())


def merge(base: Table, layer: Table) -> Table:
    out = dict(base)
    for key, value in layer.items():
        old = out.get(key)
        if key in MERGED_BY_ID and old is not None:
            replaced = {entry["id"] for entry in value}
            out[key] = [entry for entry in old if entry["id"] not in replaced] + value
        elif key in APPENDED and old is not None:
            out[key] = old + value
        elif isinstance(value, dict) and isinstance(old, dict):
            out[key] = merge(old, value)
        else:
            out[key] = value
    return out


def compile_rules(layers: Iterable[Table]) -> Rules:
    table: Table = {}
    for layer in layers:
        table = merge(table, layer)
    disabled = frozenset(table.get("disable", ()))
    terms = tuple(Term(t["id"], re.compile(t["pattern"]), frozenset(t["scopes"]), t["severity"], t["message"], t["source"],
                       re.compile(t["also"]) if "also" in t else None,
                       re.compile(t["unless"]) if "unless" in t else None, frozenset(t.get("files", ())),
                       frozenset(t.get("kinds", ())), t.get("except_heading", ""))
                  for t in table.get("term", ()) if t["id"] not in disabled)
    phrases = tuple(PhraseGroup(
        group["id"], frozenset(group["scopes"]), group["severity"], group["source"], {a.lower(): b for a, b in group["pairs"]},
        re.compile(r"(?i)\b(?:" + "|".join(re.escape(a) for a, _ in sorted(group["pairs"], key=lambda p: -len(p[0]))) + r")\b"))
        for group in table.get("phrases", ()) if group["id"] not in disabled)
    return Rules(table, terms, phrases)


def blank(pattern: re.Pattern[str], text: str) -> str:
    return pattern.sub(lambda m: re.sub(r"[^\n]", " ", m.group()), text)


def excerpt(text: str, start: int, end: int, pad: int = 32) -> str:
    return " ".join(text[max(0, start - pad):end + pad].split())


def line_at(first_line: int | None, text: str, position: int) -> int | None:
    return None if first_line is None else first_line + text.count("\n", 0, position)


def sentences(text: str) -> Iterator[tuple[int, str]]:
    start = 0
    for stop in SENTENCE_BREAK.finditer(text):
        yield start, text[start:stop.start()]
        start = stop.end()
    yield start, text[start:]


def sentence_at(text: str, position: int) -> str:
    return next(s for start, s in sentences(text) if start <= position <= start + len(s))


def word_count(text: str) -> int:
    return len(WORD.findall(text))


def term_findings(rules: Rules, scope: str, text: str, path: str, line: int | None, heading: str = "",
                  kind: str = "") -> Iterator[Finding]:
    for term in rules.terms:
        if scope not in term.scopes or (term.files and path not in term.files) or (term.kinds and kind not in term.kinds):
            continue
        if term.except_heading and term.except_heading == heading:
            continue
        for m in term.pattern.finditer(text):
            sentence = sentence_at(text, m.start()) if term.also or term.unless else ""
            if (term.also and not term.also.search(sentence)) or (term.unless and term.unless.search(sentence)):
                continue
            yield Finding(path, line_at(line, text, m.start()), term.severity, term.id,
                          f"{term.message} ({term.source})", excerpt(text, m.start(), m.end()), m.group())
    for group in rules.phrases:
        if scope in group.scopes:
            for m in group.pattern.finditer(text):
                yield Finding(path, line_at(line, text, m.start()), group.severity, group.id,
                              f'"{m.group().lower()}": {group.replacement[m.group().lower()]} ({group.source})',
                              excerpt(text, m.start(), m.end()), m.group())


def callouts(text: str) -> Iterator[Callout]:
    for head in CALLOUT.finditer(text):
        position = head.end()
        while item := CALLOUT_ITEM.match(text, position):
            letters = {chr(c) for part in (item.group(2) or "").split(",") if part
                       for c in range(ord(part[0]), ord(part[-1]) + 1)}
            yield Callout(f"{head.group(1) or ''}Fig", int(item.group(1)), frozenset(letters), head.start())
            join = head.group(2) and CALLOUT_JOIN.match(text, item.end())
            if not join:
                break
            position = join.end()


def spelling_findings(rules: Rules, texts: Iterable[Text]) -> Iterator[Finding]:
    texts = list(texts)
    for family in rules.table.get("spelling", ()):
        sides = [re.compile("|".join(pair[side] for pair in family["variants"]), re.I) for side in (0, 1)]
        hits = [[(t, m) for t in texts for m in side.finditer(t.text)] for side in sides]
        minority = min(hits, key=len)
        if not minority or len(hits[0]) == len(hits[1]):
            continue
        majority_name = family["names"][hits.index(max(hits, key=len))]
        for t, m in minority:
            yield Finding(t.path, line_at(t.line, t.text, m.start()), "warn", "spelling-consistency",
                          f"the text is mostly {majority_name} ({max(map(len, hits))} against {len(minority)} words): "
                          f"use one spelling ({family['source']})", excerpt(t.text, m.start(), m.end()), m.group())
