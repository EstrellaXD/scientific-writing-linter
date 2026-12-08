"""Linter of scientific manuscripts in Markdown."""
from . import legend, prose, style, vocabulary
from .cli import Extension, collect, main
from .core import Finding, Rules, Text
from .legend import Legend
from .project import Project

__all__ = ["Extension", "Finding", "Legend", "Project", "Rules", "Text", "collect", "legend", "main", "prose", "style",
           "vocabulary"]
