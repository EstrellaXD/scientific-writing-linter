"""Prose checks: the active text of the manuscript parts. Comments, callouts, archives and reference lists are skipped;
only the rules of scope "file" read the complete file."""
from __future__ import annotations

import math
import re
from collections.abc import Iterator
from dataclasses import dataclass

from . import style
from .core import HIDDEN, PLACEHOLDER, Callout, Finding, blank, callouts, line_at, term_findings, word_count
from .legend import Legend, callout_findings
from .project import BODY, MAIN, Project

HEADING = re.compile(r"(#{1,6}) +(.+)")
LIST_ITEM = re.compile(r"\s*([-*+]|\d+\.) +\S")
CITATION = re.compile(r"et al\.|\[\d+\]|\^\d+(,\d+)*\^")
RULE_LINE = "---"
Cited = tuple[str, int | None, Callout]
Figures = dict[tuple[str, int], Legend]


@dataclass(frozen=True)
class Paragraph:
    line: int
    heading: str
    text: str
    is_heading: bool = False


def paragraphs(project: Project, file: str) -> list[Paragraph]:
    """Paragraphs and headings of a part. Front matter and the text from the first stop heading on are left out.
    In an abstract file with two or more horizontal rules, the abstract is the text between the first two."""
    lines = blank(HIDDEN, (project.root / file).read_text()).split("\n")
    first = lines.index(RULE_LINE, 1) + 1 if lines[0] == RULE_LINE else 0
    tail = re.compile(r"#{1,6} +(" + "|".join(map(re.escape, project.rules.table["markdown"]["stop_headings"])) + r")\b")
    last = next((i for i in range(first, len(lines)) if tail.match(lines[i])), len(lines))
    if project.parts[file] == "abstract":
        fence = [i for i in range(first, last) if lines[i].strip() == RULE_LINE]
        if len(fence) >= 2:
            first, last = fence[0] + 1, fence[1]
    out: list[Paragraph] = []
    heading, start = "", None

    def close(stop: int) -> None:
        nonlocal start
        if start is not None:
            out.append(Paragraph(start + 1, heading, "\n".join(lines[start:stop])))
            start = None

    for i in range(first, last):
        title = HEADING.match(lines[i])
        if title or not lines[i].strip() or lines[i].startswith(">") or lines[i].strip() == RULE_LINE:
            close(i)
            if title and len(title.group(1)) > 1:
                heading = title.group(2).strip()
                out.append(Paragraph(i + 1, heading, title.group(2), is_heading=True))
        elif start is None:
            start = i
    close(last)
    return out


def body(project: Project, file: str) -> list[tuple[int, str]]:
    return [(p.line, blank(PLACEHOLDER, p.text)) for p in paragraphs(project, file)
            if not p.is_heading and not p.text.lstrip().startswith("|")]


def lint(project: Project, files: list[str], figures: Figures | None) -> Iterator[Finding]:
    rules = project.rules
    lists_allowed, list_source = rules.structure("body_lists")
    tables_allowed, table_source = rules.structure("methods_tables")
    subheadings_allowed, subheading_source = rules.structure("discussion_subheadings")
    methods_headings, methods_source = rules.structure("methods_headings")
    cited: list[Cited] = []
    words: dict[str, int] = {}
    for file in files:
        kind = project.parts[file]
        parts = paragraphs(project, file)
        yield from term_findings(rules, "file", (project.root / file).read_text(), file, 1, kind=kind)
        texts = [blank(PLACEHOLDER, p.text) for p in parts if not p.is_heading]
        for p in parts:
            for m in PLACEHOLDER.finditer(p.text):
                yield Finding(file, line_at(p.line, p.text, m.start()), "info", "placeholder", "open placeholder", m.group(), m.group())
            text = blank(PLACEHOLDER, p.text)
            yield from term_findings(rules, "prose", text, file, p.line, p.heading, kind)
            if figures is not None:
                yield from callout_findings(text, file, p.line, figures)
            cited += [(file, line_at(p.line, text, c.start), c) for c in callouts(text)]
            if kind in BODY and not lists_allowed and LIST_ITEM.match(text):
                yield Finding(file, p.line, "error", "list-in-body", f"no list in the manuscript body: write prose ({list_source})",
                              text.strip()[:60])
            if kind == "methods" and not tables_allowed and text.lstrip().startswith("|"):
                yield Finding(file, p.line, "warn", "methods-table", f"a table in Methods ({table_source})", text.strip()[:60])
            if kind == "discussion" and not subheadings_allowed and p.is_heading:
                yield Finding(file, p.line, "error", "discussion-subheading", f"a subheading in the Discussion "
                              f"({subheading_source})", text)

        words[file] = sum(map(word_count, texts))
        yield from style.lint(rules, file, kind, body(project, file))
        if kind == "abstract":
            yield from abstract(project, file, texts, words[file])
        if kind == "methods":
            headings = [p.text.lower() for p in parts if p.is_heading]
            for needed in methods_headings:
                if not any(needed in h for h in headings):
                    yield Finding(file, None, "error", "methods-section", f"no Methods heading with '{needed}' ({methods_source})")

    main = project.files_of(*MAIN)
    if main and set(files) >= set(main):
        most, source = rules.limit("main_text_words")
        total = sum(words[f] for f in main)
        if total > most:
            parts_text = ", ".join(f"{f} {words[f]:,}" for f in main)
            yield Finding((project.files_of("results") or main)[0], None, "warn", "main-text-length",
                          f"main text {total:,} words ({parts_text}), limit {most:,.0f} ({source})")
    if figures is not None and set(files) == set(project.parts):
        yield from coverage(cited, figures, main)


def abstract(project: Project, file: str, texts: list[str], words: int) -> Iterator[Finding]:
    most, source = project.rules.limit("abstract_words")
    per_number, density_source = project.rules.limit("abstract_words_per_number")
    text = "\n".join(texts)
    if words > most:
        yield Finding(file, None, "error", "abstract-length", f"{words} words, limit {most:g} ({source})")
    if len(texts) != 1:
        yield Finding(file, None, "error", "abstract-paragraphs", f"{len(texts)} paragraphs: the abstract is one paragraph")
    if CITATION.search(text):
        yield Finding(file, None, "error", "abstract-citation", "a citation in the abstract")
    numbers = style.numbers(text)
    if math.isfinite(per_number) and len(numbers) > words / per_number + 1:
        yield Finding(file, None, "warn", "abstract-numbers", f"{len(numbers)} numbers in {words} words: about one per "
                      f"{per_number:g} words ({density_source})", ", ".join(numbers))
    result, result_source = project.rules.structure("abstract_result_sentence")
    if result:
        yield from summary_shape(project, file, style.split(text), result, result_source)


def summary_shape(project: Project, file: str, parts: list[style.Sentence], result: str, source: str) -> Iterator[Finding]:
    """Order of an abstract around the sentence that states the main result: field and problem before it, meaning after it."""
    first = next((i for i, s in enumerate(parts) if re.search(result, s.text)), None)
    if first is None:
        yield Finding(file, None, "warn", "abstract-main-result", f"no sentence states the main result with 'here we show' or "
                      f"an equivalent ({source})")
        return
    advice = {"before": "introduce the field and state the problem first", "after": "explain the result and give its context"}
    for side, found in (("before", first), ("after", len(parts) - 1 - first)):
        least, shape_source = project.rules.limit(f"abstract_sentences_{side}_result")
        if math.isfinite(least) and found < least:
            yield Finding(file, None, "warn", "abstract-shape", f"{found} sentence{'s' * (found != 1)} {side} the main-result "
                          f"sentence, fewer than {least:g}: {advice[side]} ({shape_source})", parts[first].text[:70])
    problem, problem_source = project.rules.structure("abstract_problem_words")
    if problem and first and not any(re.search(problem, s.text) for s in parts[:first]):
        yield Finding(file, None, "warn", "abstract-problem", f"no sentence before the main result states the problem "
                      f"({problem_source})", parts[first - 1].text[:70])


def coverage(cited: list[Cited], figures: Figures, main: list[str]) -> Iterator[Finding]:
    for kind in ("Fig", "Extended Data Fig"):
        first: dict[int, tuple[str, int | None]] = {}
        for file, line, c in cited:
            if c.kind == kind and file in main:
                first.setdefault(c.number, (file, line))
        order = list(first)
        for i, number in enumerate(order):
            later = [n for n in order[i + 1:] if n < number]
            if later:
                yield Finding(*first[number], "warn", "callout-order", f"{kind}. {number} is cited before {kind}. {min(later)} "
                              "(Nature formatting guide: figures are cited in sequence)")
    for key, legend in figures.items():
        refs = [c for _, _, c in cited if (c.kind, c.number) == key]
        if not refs:
            yield Finding(legend.path, legend.line, "warn", "figure-not-cited", f"{legend.label} is not cited in the text")
        elif all(c.letters for c in refs):
            missing = sorted(legend.letters - set().union(*(c.letters for c in refs)))
            if missing:
                yield Finding(legend.path, legend.line, "warn", "panel-not-cited",
                              f"{legend.label}: panel {', '.join(missing)} is not cited in the text")
