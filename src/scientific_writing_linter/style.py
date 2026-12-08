"""Sentence and paragraph checks of the prose: length, clause load, hedges, number load and repeated openers.

The limits are measured on published papers with the calibrate command; the rule table holds them with their basis.
"""
from __future__ import annotations

import re
import statistics
from collections.abc import Iterator
from dataclasses import dataclass

from .core import Finding, Rules, Table, line_at, sentences, word_count

ASIDE = re.compile(r"\((?:[^()]*\b(?:Figs?\.|et al\.|Methods|Supplementary (?:Note|Table|Fig)\w*)[^()]*|[^()]*\b(?:19|20)\d\d[a-z]?)\)")
CLAUSE_MARK = re.compile(r"[;:]|,\s+(?:and|but|which|whereas|while|although|because|so)\b|\b(?:which|whereas|although|because)\b")
HEDGE = re.compile(r"(?i)\b(?:suggests?|suggested|may|might|could|possibly|perhaps|putative|likely|potentially|seems?|appears?)\b")
OPENER = re.compile(r"[*_]*(\w+)")
REPEATABLE = frozenset({"We", "It", "This", "These", "Our", "They"})
TRANSITION = re.compile(r"[*_]*(?:Additionally|Moreover|Furthermore|Notably|Importantly|Interestingly|Crucially|Remarkably|Consequently|"
                        r"Significantly|Overall|Ultimately|In conclusion|In summary|In essence|In addition|Taken together|Collectively),")
NUMBER = re.compile(r"(?<![\w.,+:−–-])\d[\d,.]*(?![\w:-])")
METHODS_KINDS = ("methods", "supplement")


@dataclass(frozen=True)
class Sentence:
    line: int | None
    text: str
    words: int


@dataclass(frozen=True)
class Profile:
    sentences: int
    median: float
    p90: int
    longest: int
    over_40: float


def split(text: str, first_line: int | None = None) -> list[Sentence]:
    out = []
    for start, sentence in sentences(text):
        words = word_count(ASIDE.sub(" ", sentence))
        if words:
            out.append(Sentence(line_at(first_line, text, start), " ".join(sentence.split()), words))
    return out


def numbers(text: str) -> list[str]:
    return NUMBER.findall(ASIDE.sub(" ", text))


def profile(paragraphs: list[tuple[int, str]]) -> Profile:
    lengths = sorted(s.words for _, text in paragraphs for s in split(text))
    return Profile(len(lengths), statistics.median(lengths), lengths[min(len(lengths) - 1, int(0.9 * len(lengths)))], lengths[-1],
                   sum(n > 40 for n in lengths) / len(lengths))


def reference(rules: Rules, kind: str) -> Table:
    """Sentence profile of published papers for a part kind; a supplement is measured against Methods."""
    return rules.table["reference"]["part"]["methods" if kind in METHODS_KINDS else kind]


def lint(rules: Rules, path: str, kind: str, paragraphs: list[tuple[int, str]]) -> Iterator[Finding]:
    methods = kind in METHODS_KINDS
    prefix = "methods_" if methods else ""
    warn_words, warn_source = rules.limit(f"{prefix}sentence_words")
    max_words, max_source = rules.limit(f"{prefix}sentence_words_max")
    paragraph_words, paragraph_source = rules.limit("paragraph_words")
    paragraph_numbers, numbers_source = rules.limit("paragraph_numbers")
    clause_marks, clause_source = rules.limit("sentence_clause_marks")
    hedges, hedge_source = rules.limit("hedges_per_sentence")
    openers, opener_source = rules.limit("repeated_openers")
    run: list[str] = []

    for line, text in paragraphs:
        parts = split(text, line)
        total = sum(s.words for s in parts)
        if total > paragraph_words:
            yield Finding(path, line, "warn", "paragraph-length", f"{total} words in {len(parts)} sentences, more than "
                          f"{paragraph_words:g}: divide the paragraph ({paragraph_source})", parts[0].text[:70])
        found_numbers = numbers(text)
        if not methods and len(found_numbers) > paragraph_numbers:
            yield Finding(path, line, "warn", "paragraph-numbers", f"{len(found_numbers)} numbers in one paragraph, more than "
                          f"{paragraph_numbers:g} ({numbers_source})", parts[0].text[:70])
        for s in parts:
            if s.words > max_words:
                yield Finding(path, s.line, "error", "sentence-length", f"{s.words} words, limit {max_words:g}: divide the sentence "
                              f"({max_source})", s.text[:110])
            elif s.words > warn_words:
                yield Finding(path, s.line, "warn", "sentence-length", f"{s.words} words, more than {warn_words:g} "
                              f"({warn_source})", s.text[:110])
            marks = len(CLAUSE_MARK.findall(ASIDE.sub(" ", s.text)))
            if marks >= clause_marks and s.words > warn_words * 0.75:
                yield Finding(path, s.line, "warn", "sentence-clauses", f"{marks} clause joints (; : which, whereas, and ...) in "
                              f"{s.words} words: divide the sentence ({clause_source})", s.text[:110])
            found = HEDGE.findall(s.text)
            if len(found) > hedges:
                yield Finding(path, s.line, "warn", "hedge-count", f"{len(found)} hedges in one sentence ({', '.join(found)}): "
                              f"{hedge_source}", s.text[:110])
            first = OPENER.match(s.text)
            opener = first.group(1) if first else ""
            run = [*run, opener] if run and run[-1] == opener else [opener]
            if opener in REPEATABLE and len(run) == openers:
                yield Finding(path, s.line, "warn", "repeated-opener", f'{len(run)} sentences in a row start with "{opener}" '
                              f"({opener_source})", s.text[:70])

    if not any(split(text) for _, text in paragraphs):
        return
    opened = [s for _, text in paragraphs for s in split(text) if TRANSITION.match(s.text)]
    share, share_source = rules.limit("transition_opener_share")
    measured = profile(paragraphs)
    if len(opened) >= 3 and len(opened) > share * measured.sentences:
        yield Finding(path, None, "warn", "transition-openers", f"{len(opened)} of {measured.sentences} sentences start with a "
                      f"transition adverb and a comma (Additionally, Moreover, Notably ...), more than {share:.0%} "
                      f"({share_source})", opened[0].text[:70])
    published = reference(rules, kind)
    source = rules.table["reference"]["source"]
    if measured.median > published["median"][1]:
        yield Finding(path, None, "warn", "sentence-median", f"median sentence {measured.median:g} words; published "
                      f"{published['name']}: {published['median'][0]:g} to {published['median'][1]:g} ({source})")
    if measured.over_40 > published["over_40"][1]:
        yield Finding(path, None, "warn", "long-sentence-share", f"{measured.over_40:.0%} of the sentences are longer than 40 "
                      f"words; published {published['name']}: {published['over_40'][0]:.0%} to {published['over_40'][1]:.0%} "
                      f"({source})")
