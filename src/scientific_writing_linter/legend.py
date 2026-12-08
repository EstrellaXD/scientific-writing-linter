"""Legend checks. A legend is the first block of a legend file that starts with **Fig. 1 | Title.** and ends at a blank line;
panel entries are bold lower-case letters (**a**, Text)."""
from __future__ import annotations

import re
from collections import Counter, defaultdict
from collections.abc import Iterator
from dataclasses import dataclass
from pathlib import Path

from . import style
from .core import HIDDEN, PLACEHOLDER, Finding, blank, callouts, excerpt, line_at, term_findings
from .project import Project

START = re.compile(r"\*\*(Extended Data |Supplementary )?Fig\. \d+ \|")
HEAD = re.compile(r"\*\*((?:Extended Data |Supplementary )?Fig)\. (\d+) \|")
LETTER = re.compile(r"(–)?\*\*([a-z])\*\*")
ABBREVIATION = re.compile(r"(?<![\w/^+−–-])([A-Z]{2,}[A-Z0-9]*)s?(?![\w^])")
TEST = re.compile(r"(?i)\btest\b|\bmodel\b|ANOVA")
SIDED = re.compile(r"(?i)\b(one|two)-(sided|tailed)\b")
SPREAD = re.compile(r"(?i)s\.d\.|s\.e\.m\.|confidence interval|quartile|\brange\b")
COUNTED = {"Fig": "main_figures", "Extended Data Fig": "extended_data_figures"}
DEFINITION = re.compile(r"(?:(?<=[.;] )|(?<=\n))([A-Z]{2,}[A-Z0-9]*), ([A-Za-z*][^;.\n]*)")


@dataclass(frozen=True)
class Legend:
    name: str
    kind: str
    number: int
    path: str
    line: int
    text: str
    letters: frozenset[str]

    @property
    def label(self) -> str:
        return f"{self.kind}. {self.number}"


def load(project: Project) -> list[Legend]:
    legends = []
    for path in project.legend_files:
        lines = (project.root / path).read_text().splitlines()
        start = next((i for i, line in enumerate(lines) if START.match(line)), None)
        if start is None:
            raise SystemExit(f"{path}: no legend block (a line that starts with **Fig. 1 | ...)")
        stop = next((i for i in range(start, len(lines)) if not lines[i].strip()), len(lines))
        text = blank(HIDDEN, "\n".join(lines[start:stop]))
        head = HEAD.match(text)
        letters = frozenset(m.group(2) for m in LETTER.finditer(text))
        legends.append(Legend(Path(path).stem, head.group(1), int(head.group(2)), path, start + 1, text, letters))
    return legends


def callout_findings(text: str, path: str, line: int, figures: dict[tuple[str, int], Legend]) -> Iterator[Finding]:
    for c in callouts(text):
        legend = figures.get((c.kind, c.number))
        where = line_at(line, text, c.start)
        if legend is None:
            yield Finding(path, where, "error", "callout-no-figure", f"{c.kind}. {c.number} has no legend file",
                          excerpt(text, c.start, c.start + 24, 8))
        elif c.letters - legend.letters:
            missing = ", ".join(sorted(c.letters - legend.letters))
            panels = "".join(sorted(legend.letters)) or "no panel letters"
            yield Finding(path, where, "error", "callout-no-panel",
                          f"{legend.label} has no panel {missing} (legend of {legend.name}: {panels})",
                          excerpt(text, c.start, c.start + 24, 8))


def lineup(project: Project, legends: list[Legend]) -> Iterator[Finding]:
    if not legends:
        return
    folder = str(Path(legends[0].path).parent)
    for kind, numbers in Counter((x.kind, x.number) for x in legends).items():
        if numbers > 1:
            yield Finding(folder, None, "error", "figure-number-duplicate", f"{numbers} legends are {kind[0]}. {kind[1]}")
    for kind in sorted({x.kind for x in legends}):
        numbers = sorted({x.number for x in legends if x.kind == kind})
        gaps = sorted(set(range(1, numbers[-1] + 1)) - set(numbers))
        if gaps:
            yield Finding(folder, None, "error", "figure-number-gap",
                          f"{kind}. {', '.join(map(str, gaps))} missing from the sequence {numbers}")
        if kind in COUNTED:
            most, source = project.rules.limit(COUNTED[kind])
            if len(numbers) > most:
                yield Finding(folder, None, "error", "figure-count",
                              f"{len(numbers)} items of kind '{kind}.', limit {most:g} ({source})")


def definitions(legends: list[Legend]) -> Iterator[Finding]:
    variants: dict[str, dict[str, list[str]]] = defaultdict(lambda: defaultdict(list))
    for legend in legends:
        for m in DEFINITION.finditer(legend.text):
            variants[m.group(1)][" ".join(m.group(2).replace("*", "").translate({94: " ", 126: " "}).split())].append(legend.label)
    for abbreviation, found in variants.items():
        if len(found) > 1:
            listing = "; ".join(f'"{expansion}" in {", ".join(labels)}' for expansion, labels in found.items())
            yield Finding(str(Path(legends[0].path).parent), None, "warn", "legend-abbreviation-conflict",
                          f"{abbreviation} has {len(found)} definitions: {listing}")


def lint(project: Project, legends: list[Legend], figures: dict[tuple[str, int], Legend]) -> Iterator[Finding]:
    rules = project.rules
    warn_words, warn_source = rules.limit("legend_words_initial")
    max_words, max_source = rules.limit("legend_words")
    title_limit, title_source = rules.limit("legend_title_words")
    sentence_words, sentence_source = rules.limit("legend_sentence_words")
    sentence_max, sentence_max_source = rules.limit("legend_sentence_words_max")
    known = re.compile("|".join(rules.table["legend"]["known_abbreviations"]))
    for legend in legends:
        path, line = legend.path, legend.line
        for m in PLACEHOLDER.finditer(legend.text):
            yield Finding(path, line_at(line, legend.text, m.start()), "info", "placeholder", "open placeholder", m.group())
        text = blank(PLACEHOLDER, legend.text)
        yield from term_findings(rules, "legend", text, path, line)
        yield from callout_findings(text[HEAD.match(text).end():], path, line, figures)

        title_end = text.find("**", 2)
        if not text[:title_end].rstrip().endswith("."):
            yield Finding(path, line, "error", "legend-title", "the bold title ends with a full stop (usage of published legends "
                          "in the Nature journals)", text[:title_end + 2][-48:])

        words = len(text.split())
        if words > max_words:
            yield Finding(path, line, "error", "legend-length", f"{words} words, limit {max_words:g} ({max_source})")
        elif words > warn_words:
            yield Finding(path, line, "warn", "legend-length", f"{words} words, more than {warn_words:g} ({warn_source})")
        title_words = len(text[:title_end].split()) - text[:title_end].split().index("|") - 1
        if title_words > title_limit:
            yield Finding(path, line, "warn", "legend-title", f"title of {title_words} words, more than {title_limit:g} "
                          f"({title_source})", text[:title_end + 2][-60:])

        for s in style.split(text.replace(".**", "**."), line):
            if s.words > sentence_max:
                yield Finding(path, s.line, "error", "legend-sentence-length", f"{s.words} words, limit {sentence_max:g}: divide "
                              f"the sentence ({sentence_max_source})", s.text[:110])
            elif s.words > sentence_words:
                yield Finding(path, s.line, "warn", "legend-sentence-length", f"{s.words} words, more than {sentence_words:g} "
                              f"({sentence_source})", s.text[:110])

        seen: list[str] = []
        for m in LETTER.finditer(text):
            if not m.group(1) and m.group(2) not in seen:
                seen.append(m.group(2))
        if seen != sorted(seen):
            yield Finding(path, line, "error", "legend-panel-order", f"panel letters first appear as {''.join(seen)}, not in order "
                          "(Nature formatting guide)")
        expected = {chr(c) for c in range(ord("a"), ord(max(legend.letters, default="a")) + 1)} if legend.letters else set()
        if expected - legend.letters:
            yield Finding(path, line, "error", "legend-panel-missing",
                          f"no entry for panel {', '.join(sorted(expected - legend.letters))} (Nature formatting guide: a short "
                          "description of each panel)")

        used = {m.group(1) for m in ABBREVIATION.finditer(text) if not known.fullmatch(m.group(1))}
        undefined = sorted(a for a in used
                           if not re.search(rf"(?:[.;:] |\n){re.escape(a)}s?, |\({re.escape(a)}s?[),;]", text))
        if undefined:
            yield Finding(path, line, "warn", "legend-abbreviation",
                          f"not defined in this legend: {', '.join(undefined)} (Nature Communications formatting sheet: define "
                          "acronyms and abbreviations in each figure legend)")

        if re.search(r"\*P\*", text):
            if not TEST.search(text):
                yield Finding(path, line, "warn", "legend-statistics", "a P value without a named test (Nature: all statistics "
                              "must be defined in the figure legend)")
            elif not SIDED.search(text):
                yield Finding(path, line, "warn", "legend-statistics", "state whether the test is one- or two-sided (Nature "
                              "statistics checklist)")
        if re.search(r"(?i)\berror bars?\b", text) and not SPREAD.search(text):
            yield Finding(path, line, "warn", "legend-statistics", "error bars without their definition (Nature: all error bars "
                          "must be defined in the figure legend)")
