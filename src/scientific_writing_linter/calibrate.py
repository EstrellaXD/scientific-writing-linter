"""Reference text profile of published papers, measured with the sentence splitter of the linter (style.py).

    swlint calibrate <folder with PMC*.xml>

The folder holds JATS full text from Europe PMC, one file per paper:
https://www.ebi.ac.uk/europepmc/webservices/rest/<PMCID>/fullTextXML. The output gives, for each manuscript part, the
range over the papers; the [reference] and [limit] tables of the rule files hold these numbers.
"""
from __future__ import annotations

import statistics
import xml.etree.ElementTree as ET
from pathlib import Path

from . import style

PARTS = {"introduction": "introduction", "background": "introduction", "main": "introduction", "results": "results",
         "discussion": "discussion", "methods": "methods", "online methods": "methods"}
FLOATS = {"fig", "table-wrap", "supplementary-material", "boxed-text", "disp-formula", "list", "caption", "fn", "def-list"}
Row = dict[str, float]


def tag(node: ET.Element) -> str:
    return node.tag.split("}")[-1]


def text_of(node: ET.Element) -> str:
    parts = [node.text or ""]
    for child in node:
        citation = tag(child) == "xref" and child.get("ref-type") == "bibr"
        number = tag(child) == "sup" and (child.text or "").strip()[:1].isdigit()
        hidden = citation or number or tag(child) in FLOATS or tag(child) in ("inline-formula", "tex-math")
        inner = "" if hidden else f"**{text_of(child)}**" if tag(child) == "bold" else text_of(child)
        parts.append(inner + (child.tail or ""))
    return " ".join("".join(parts).split())


def paragraphs_of(node: ET.Element) -> list[str]:
    out: list[str] = []
    for child in node:
        if tag(child) == "p":
            out.append(text_of(child))
        elif tag(child) not in FLOATS:
            out += paragraphs_of(child)
    return [p for p in out if p]


def parts_of(path: Path) -> dict[str, list[str]]:
    root = ET.parse(path).getroot()
    out: dict[str, list[str]] = {"abstract": paragraphs_of(root.find(".//abstract")), "introduction": []}
    out["legends"] = [" ".join(text_of(node) for node in caption) for caption in root.iterfind(".//fig/caption")]
    for child in root.find(".//body"):
        if tag(child) == "p":
            out["introduction"].append(text_of(child))
        elif tag(child) == "sec":
            title = child.find("title")
            part = PARTS.get(text_of(title).lower()) if title is not None else None
            if part:
                out.setdefault(part, []).extend(paragraphs_of(child))
    return out


def measure(paragraphs: list[str]) -> Row:
    split = [style.split(p) for p in paragraphs]
    lengths = sorted(s.words for parts in split for s in parts)
    paragraph_words = sorted(sum(s.words for s in parts) for parts in split)
    paragraph_numbers = sorted(len(style.numbers(p)) for p in paragraphs)
    marks = [len(style.CLAUSE_MARK.findall(style.ASIDE.sub(" ", s.text))) for parts in split for s in parts]
    run = longest_run = 0
    last = ""
    for parts in split:
        for s in parts:
            opener = style.OPENER.match(s.text)
            word = opener.group(1) if opener else ""
            run = run + 1 if word == last else 1
            last = word
            if word in style.REPEATABLE:
                longest_run = max(longest_run, run)

    def at(values: list[int], q: float) -> int:
        return values[min(len(values) - 1, int(q * len(values)))]

    return {"sentences": len(lengths), "median": statistics.median(lengths), "p95": at(lengths, 0.95), "longest": lengths[-1],
            "over 40 words": sum(n > 40 for n in lengths) / len(lengths), "paragraph p95": at(paragraph_words, 0.95),
            "paragraph longest": paragraph_words[-1], "numbers per paragraph p95": at(paragraph_numbers, 0.95),
            "numbers per paragraph, most": paragraph_numbers[-1], "5 or more clause joints": sum(m >= 5 for m in marks) / len(marks),
            "opener run": longest_run,
            "transition openers": sum(bool(style.TRANSITION.match(s.text)) for parts in split for s in parts) / len(lengths)}


def main(folder: Path) -> None:
    rows: dict[str, list[Row]] = {}
    for path in sorted(folder.glob("PMC*.xml")):
        for part, paragraphs in parts_of(path).items():
            if sum(len(style.split(p)) for p in paragraphs) >= 5:
                rows.setdefault(part, []).append(measure(paragraphs))
    for part, items in rows.items():
        print(f"\n{part} ({len(items)} papers)")
        for field in items[0]:
            values = [row[field] for row in items]
            print(f"  {field:28s} median {statistics.median(values):7.2f}   range {min(values):.2f} to {max(values):.2f}")

