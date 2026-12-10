# Third-party data and code

`data/llm-excess-words.tsv` is derived from the word table and the yearly word counts of
[berenslab/llm-excess-vocab](https://github.com/berenslab/llm-excess-vocab) (MIT License, Copyright (c) 2024 Dmitry Kobak,
Rita González-Márquez), the data of Kobak, González-Márquez, Horvát and Lause, "Delving into LLM-assisted writing in biomedical
publications through excess vocabulary", Science Advances 2025. `swlint vocabulary llm` of the Python release 0.2.2 rebuilds
the table from that repository.

The command is built with these Go modules:

- [dlclark/regexp2](https://github.com/dlclark/regexp2), MIT License: the regular-expression engine.
- [BurntSushi/toml](https://github.com/BurntSushi/toml), MIT License: the reader of the rule files.
- [bmatcuk/doublestar](https://github.com/bmatcuk/doublestar), MIT License: the file patterns of `[legends] files`.
