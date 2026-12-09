"""Field dictionaries of the linter: the words that papers of the field use, from two sources.

    swlint vocabulary fetch <folder>     # PubMed Central: JATS XML of the papers that the [vocabulary] queries find
    swlint vocabulary build <folder>     # writes the dictionary "field"
    swlint vocabulary zotero ~/Zotero    # writes the dictionary "library"
    swlint vocabulary count threshold cutoff floor   # papers per word
    swlint vocabulary llm <folder>       # writes the [vocabulary] llm_table

[vocabulary] dictionaries of swlint.toml gives the path of each dictionary. A dictionary holds each word that at least
MIN_PAPERS papers of its source use, with the number of papers and the count; the -papers file lists the papers. zotero reads
the library database read-only and the text that Zotero extracted from the PDFs of journal articles, preprints and conference
papers. The linter warns on a manuscript word that no dictionary holds.

llm downloads the word table and the yearly word counts of Kobak et al. (Sci. Adv. 2025, github.com/berenslab/llm-excess-vocab)
into the folder and writes, for each word that the authors class as a style word, the ratio of its frequency in the PubMed
abstracts of 2024 to the frequency projected from 2021 and 2022. The linter warns on a manuscript word with a high ratio.
The package holds a copy of this table (data/llm-excess-words.tsv).
"""
from __future__ import annotations

import csv
import gzip
import json
import re
import sqlite3
import time
import unicodedata
import urllib.error
import urllib.parse
import urllib.request
import xml.etree.ElementTree as ET
from collections import Counter
from collections.abc import Iterable, Iterator
from datetime import date
from pathlib import Path

from . import calibrate
from .core import Finding, Text, excerpt, line_at
from .project import Project

API = "https://eutils.ncbi.nlm.nih.gov/entrez/eutils"
FILTER = " AND open access[filter]"
PER_QUERY = 80
BATCH = 10
MIN_PAPERS = 2
LLM_REPOSITORY = "https://raw.githubusercontent.com/berenslab/llm-excess-vocab/main/results/"
LLM_FILES = ("excess_words.csv", "yearly-counts.csv.gz")
LLM_SOURCE = "Kobak et al., Sci. Adv. 2025"
PAPER_TYPES = ("journalArticle", "preprint", "conferencePaper")
ZOTERO_FIELD = """(SELECT v.value FROM itemData d JOIN fields f ON f.fieldID = d.fieldID JOIN itemDataValues v ON v.valueID = d.valueID
                  WHERE d.itemID = p.itemID AND f.fieldName = '{}')"""
ZOTERO_PAPERS = f"""
    SELECT p.key, a.key, {ZOTERO_FIELD.format('publicationTitle')}, {ZOTERO_FIELD.format('date')}, {ZOTERO_FIELD.format('title')}
    FROM itemAttachments att JOIN items a ON a.itemID = att.itemID JOIN items p ON p.itemID = att.parentItemID
    JOIN itemTypes t ON t.itemTypeID = p.itemTypeID
    WHERE att.contentType = 'application/pdf' AND t.typeName IN {PAPER_TYPES}
      AND p.itemID NOT IN (SELECT itemID FROM deletedItems) AND a.itemID NOT IN (SELECT itemID FROM deletedItems)"""
REFERENCES = re.compile(r"\n\s*(References|REFERENCES|Bibliography|Literature Cited)\s*\n")
LINE_HYPHEN = re.compile(r"(?<=[a-z])-\n(?=[a-z])")

WORD = re.compile(r"[A-Za-z]+")
ITALIC = re.compile(r"(?<!\*)\*[^*\n]+\*(?!\*)")
COMPOUND = re.compile(r"(yl|ate|ine|ol|one|ose|ase|ide|ene|ane|ium|oic|oyl|amide|aldehyde|ic)s?$")
ENDINGS = (("ies", "y"), ("es", ""), ("s", ""), ("ed", ""), ("ed", "e"), ("d", ""), ("ing", ""), ("ing", "e"), ("ly", ""),
           ("ally", "al"), ("er", ""), ("er", "e"), ("est", ""), ("ise", "ize"), ("ised", "ized"), ("ising", "izing"),
           ("isation", "ization"), ("our", "or"), ("lled", "led"), ("lling", "ling"), ("yse", "yze"), ("ysed", "yzed"),
           ("tre", "ter"), ("", "s"), ("", "ed"), ("", "d"), ("", "ing"), ("e", "ing"), ("", "ly"))


def get(url: str) -> bytes | None:
    request = urllib.request.Request(url, headers={"User-Agent": "field-vocabulary/1.0"})
    for _ in range(10):
        try:
            with urllib.request.urlopen(request, timeout=90) as response:
                return response.read()
        except urllib.error.HTTPError as error:
            if error.code == 404:
                return None
            if error.code < 500 and error.code != 429:
                raise
        except (urllib.error.URLError, TimeoutError):
            pass
        time.sleep(6)
    return None


def fetch(project: Project, folder: Path) -> None:
    folder.mkdir(parents=True, exist_ok=True)
    ids: dict[str, None] = {}
    for query in project.rules.table["vocabulary"]["queries"]:
        parameters = urllib.parse.urlencode({"db": "pmc", "term": query + FILTER, "retmax": PER_QUERY, "retmode": "json",
                                             "sort": "relevance", "tool": "field-vocabulary"})
        ids.update(dict.fromkeys(json.loads(get(f"{API}/esearch.fcgi?{parameters}"))["esearchresult"]["idlist"]))
        time.sleep(0.4)
    missing = [i for i in ids if not (folder / f"PMC{i}.xml").exists()]
    for start in range(0, len(missing), BATCH):
        batch = ",".join(missing[start:start + BATCH])
        content = get(f"{API}/efetch.fcgi?db=pmc&id={batch}&retmode=xml&tool=field-vocabulary")
        if content is None:
            continue
        for article in ET.fromstring(content).iter("article"):
            number = next(node.text for node in article.iter("article-id") if node.get("pub-id-type") in ("pmc", "pmcid"))
            (folder / f"PMC{number.removeprefix('PMC')}.xml").write_bytes(ET.tostring(article))
        time.sleep(0.4)
    print(f"{len(list(folder.glob('PMC*.xml')))} papers in {folder}")


def words_of(text: str) -> list[str]:
    return [w.lower() for w in WORD.findall(text) if len(w) > 2 and w[1:].islower()]


def write(target: Path, counted: list[tuple[str, Counter[str]]]) -> None:
    papers: Counter[str] = Counter()
    uses: Counter[str] = Counter()
    for _, found in counted:
        uses.update(found)
        papers.update(found.keys())
    rows = sorted((w for w, n in papers.items() if n >= MIN_PAPERS), key=lambda w: (-papers[w], -uses[w], w))
    target.with_name(f"{target.stem}-papers.tsv").write_text("".join(f"{description}\n" for description, _ in counted))
    target.write_text(f"# {len(counted)} papers, {date.today()}, words in at least {MIN_PAPERS} papers: word, papers, uses\n"
                      + "".join(f"{w}\t{papers[w]}\t{uses[w]}\n" for w in rows))
    print(f"{len(rows)} words from {len(counted)} papers -> {target.name}")


def build(project: Project, folder: Path) -> None:
    counted: list[tuple[str, Counter[str]]] = []
    for path in sorted(folder.glob("PMC*.xml")):
        try:
            root = ET.parse(path).getroot()
        except ET.ParseError:
            continue
        body = root.find(".//body")
        if body is None or root.get("article-type") == "review-article":
            continue
        nodes = [node for node in (root.find(".//abstract"), body) if node is not None]
        found = Counter(w for node in nodes for paragraph in calibrate.paragraphs_of(node) for w in words_of(paragraph))
        description = "\t".join((path.stem, root.findtext(".//journal-title") or "", root.findtext(".//pub-date/year") or "",
                                 calibrate.text_of(root.find(".//article-title"))))
        counted.append((description, found))
    write(project.dictionaries["field"], counted)


def zotero(project: Project, folder: Path) -> None:
    database = sqlite3.connect(f"file:{folder / 'zotero.sqlite'}?mode=ro&immutable=1", uri=True)
    papers: dict[str, tuple[str, Counter[str]]] = {}
    for paper, attachment, journal, published, title in database.execute(ZOTERO_PAPERS):
        cache = folder / "storage" / attachment / ".zotero-ft-cache"
        if not cache.exists():
            continue
        text = LINE_HYPHEN.sub("", unicodedata.normalize("NFKC", cache.read_text(errors="ignore")))
        ends = [m.start() for m in REFERENCES.finditer(text) if m.start() > len(text) / 2]
        description = "\t".join((paper, journal or "", (published or "")[:4], title or ""))
        papers.setdefault(paper, (description, Counter()))[1].update(words_of(text[:ends[-1]] if ends else text))
    write(project.dictionaries["library"], list(papers.values()))


def llm(project: Project, folder: Path) -> None:
    folder.mkdir(parents=True, exist_ok=True)
    for name in LLM_FILES:
        if not (folder / name).exists():
            (folder / name).write_bytes(get(LLM_REPOSITORY + name))
    kinds = {row["word"]: "style" if row["type"] == "style" else "mixed"
             for row in csv.DictReader((folder / LLM_FILES[0]).open()) if "style" in row["type"]}
    with gzip.open(folder / LLM_FILES[1], "rt") as table:
        years, *rows = csv.reader(table)
    abstracts = [float(n) for n in rows[-1][1:]]
    y2021, y2022, y2024 = (years.index(str(year)) - 1 for year in (2021, 2022, 2024))
    ratios = {}
    for word, *counts in rows[:-1]:
        if word in kinds:
            share = [(float(n) + 1) / (total + 1) for n, total in zip(counts, abstracts, strict=True)]
            ratios[word] = share[y2024] / (share[y2022] + max(2 * (share[y2022] - share[y2021]), 0))
    lines = [f"{word}\t{ratio:.2f}\t{kinds[word]}" for word, ratio in sorted(ratios.items(), key=lambda item: (-item[1], item[0]))]
    header = (f"# {len(lines)} words, {date.today()}, {LLM_SOURCE}: word, frequency in the PubMed abstracts of 2024 divided by "
              "the frequency projected from 2021 and 2022, class of the authors")
    project.llm_table.write_text("\n".join([header, *lines]) + "\n")
    print(f"{project.llm_table.name}: {len(lines)} words")


def load(project: Project) -> dict[str, tuple[int, dict[str, tuple[int, int]]]]:
    out = {}
    for source, path in project.dictionaries.items():
        header, *rows = path.read_text().splitlines()
        out[source] = (int(header.split()[1]),
                       {word: (int(papers), int(uses)) for word, papers, uses in (row.split("\t") for row in rows)})
    return out


def count(project: Project, words: list[str]) -> None:
    dictionaries = load(project)
    for word in words:
        columns = [f"{known.get(word.lower(), (0, 0))[0]:4d} of {total} {source} papers" for source, (total, known) in dictionaries.items()]
        print(f"{word:24s} " + "   ".join(columns))


def forms(word: str) -> Iterator[str]:
    yield word
    for ending, replacement in ENDINGS:
        if word.endswith(ending) and len(word) - len(ending) >= 3:
            stem = word[:len(word) - len(ending)]
            yield stem + replacement
            if ending in ("ed", "ing") and len(stem) > 3 and stem[-1] == stem[-2]:
                yield stem[:-1]


def findings(project: Project, texts: Iterable[Text]) -> Iterator[Finding]:
    dictionaries = load(project)
    if not dictionaries:
        return
    total = sum(size for size, _ in dictionaries.values())
    sizes = " and ".join(f"{size} {source} papers" for source, (size, _) in dictionaries.items())
    rare_share, rare_source = project.rules.limit("rare_word_share")
    accepted = frozenset(word for group in project.rules.table["vocabulary"]["accepted"] for word in group["words"])
    seen: dict[tuple[str, str], list] = {}
    for t in texts:
        text = ITALIC.sub(lambda m: " " * len(m.group()), t.text)
        for m in WORD.finditer(text):
            token = m.group()
            if len(token) < 4 or not token.islower() or COMPOUND.search(token) or accepted.intersection(forms(token)):
                continue
            papers = max(sum(known.get(form, (0, 0))[0] for _, known in dictionaries.values()) for form in forms(token))
            if papers < rare_share * total:
                seen.setdefault((t.path, token), [t, m, papers, 0])[3] += 1
    for (path, word), (t, m, papers, count) in seen.items():
        where, shown = line_at(t.line, t.text, m.start()), excerpt(t.text, m.start(), m.end())
        if papers:
            yield Finding(path, where, "info", "rare-word", f'"{word}" ({count}×): {papers} of {total} papers use it, fewer than '
                          f"{rare_share:.0%} ({rare_source})", shown, m.group())
        else:
            yield Finding(path, where, "warn", "field-vocabulary", f'"{word}" ({count}×): fewer than {MIN_PAPERS} of {sizes} use '
                          "it. Use the word of the field, or add it to [vocabulary] accepted in swlint.toml", shown, m.group())


def llm_findings(project: Project, texts: Iterable[Text]) -> Iterator[Finding]:
    dictionaries = load(project)
    total = sum(size for size, _ in dictionaries.values())
    ratios = {word: float(ratio) for word, ratio, _ in (row.split("\t") for row in project.llm_table.read_text().splitlines()[1:])}
    (warn_ratio, source), (note_ratio, _), (field_share, _) = map(project.rules.limit, ("llm_excess_ratio", "llm_excess_ratio_note",
                                                                                         "llm_excess_field_share"))
    accepted = frozenset(word for group in project.rules.table["llm_vocabulary"]["accepted"] for word in group["words"])
    seen: dict[tuple[str, str], list] = {}
    for t in texts:
        for m in WORD.finditer(t.text):
            word = m.group().lower()
            if ratios.get(word, 0) >= note_ratio and word not in accepted:
                seen.setdefault((t.path, word), [t, m, 0])[2] += 1
    for (path, word), (t, m, count) in seen.items():
        papers = sum(known.get(word, (0, 0))[0] for _, known in dictionaries.values())
        if ratios[word] < warn_ratio and papers >= field_share * total:
            continue
        usage = f"; {papers} of {total} dictionary papers use it" if total else ""
        yield Finding(path, line_at(t.line, t.text, m.start()), "warn" if ratios[word] >= warn_ratio else "info", "llm-vocabulary",
                      f'"{word}" ({count}×): {ratios[word]:.1f} times its expected frequency in the PubMed abstracts of 2024, a '
                      f"mark of text from a language model{usage}. Use a plain word, or add it to [llm_vocabulary] accepted in "
                      f"swlint.toml ({source})", excerpt(t.text, m.start(), m.end()), m.group())


COMMANDS = {"fetch": fetch, "build": build, "zotero": zotero, "llm": llm}
