# senso: user guide

## Installation and build

You need Go (see `go.mod` for the exact version) and CGO enabled — the
SQLite driver (`mattn/go-sqlite3`) and the vendored `sqlite-vec` extension
(`internal/vecext`) are written in C and built through cgo.

Every `go build`/`go test`/`go vet` invocation **must** use the build tag
`sqlite_fts5`. Without it, the FTS5 full-text engine is not compiled into
`mattn/go-sqlite3`, and senso fails with `no such module: fts5` as soon as
it touches the index.

Use the `Makefile` so the tag is never forgotten:

```sh
make build   # go build -tags sqlite_fts5 -> ./bin/senso
make test    # go test -tags sqlite_fts5 ./...
make vet     # go vet -tags sqlite_fts5 ./...
make install # install the binary
```

Manual build:

```sh
go build -tags sqlite_fts5 -o bin/senso .
```

## Where the database lives

The database file path is resolved with this priority (see
`internal/dbpath`):

1. explicit `--db <file>` flag, if passed to any command;
2. the `SENSO_DB` environment variable, if `--db` is not set;
3. a `.senso` directory found by walking up from the current directory
   (the same way git finds `.git`) — the file
   `<found directory>/.senso/index.db` is used;
4. if `.senso` is not found anywhere (only relevant for `index`, which is
   the only command allowed to create the database), `./.senso/index.db`
   is created in the **current working directory**, not next to the
   indexed path, and a `.gitignore` with `*` is written inside `.senso`
   so the index is never committed by accident.

The distinction in point 4 matters: running `senso index ./project` from
your home directory puts the database at `~/.senso/index.db`, not
`./project/.senso`. This keeps the database visible to later `search` and
`status` calls, which only walk up the tree looking for `.senso` and never
look into subdirectories. To avoid any doubt about where the database
ended up, `index` prints a `database: <path>` line to stderr
(`база: <путь>` in the Russian locale).

`search`, `show`, `status` and `rm` never create the database — if it is
not found, they fail with exit code 1 (`check` reports a missing index with
its own exit code 3, see below). This also applies to an explicit
`--db /path/with/a/typo.db`: senso checks that the file exists before
opening it. Without that check, the SQLite driver would silently create an
empty database, and instead of a clear "index not found" error you would
get a search that simply finds nothing.

## Output language

The language of human-readable output is determined from environment
variables in this order of priority: `SENSO_LANG`, `LC_ALL`,
`LC_MESSAGES`, `LANG`. The first non-empty variable decides the outcome:
if its value starts with `ru` (case-insensitive), output is Russian,
otherwise English; the values `C` and `POSIX` are treated as English. If
none of the variables is set, output is English (the default language).

`SENSO_LANG` is an explicit override and takes precedence over the system
locale in both directions: `SENSO_LANG=en` gives English output on a
Russian machine, `SENSO_LANG=ru` gives Russian output on an English one.

Localized: the general help (`senso help`), flag descriptions for every
subcommand, error messages, and the labels in the human-readable output
of `status` and `index`.

The JSON format (`--json` for `search` and `status`) does **not** depend
on the locale: keys and machine-readable values are identical in any
locale — for example, the `mode` field always stays `lexical` or
`lexical+semantic` and is never translated. This is intentional, so
scripts do not break when the locale changes.

Examples:

```sh
SENSO_LANG=en senso status   # English output regardless of the OS locale
SENSO_LANG=ru senso status   # Russian output regardless of the OS locale
```

## Commands

General form: `senso <command> [flags] [arguments]`. Running `senso` with
no arguments and `senso help` print short usage to stdout and exit with
code 0. An unknown command prints an error to stderr and exits with code 2.

### `senso index [flags] [path]`

Builds or updates the index for the directory tree at `path` (default `.`).

Flags:

| Flag | Default | Purpose |
|---|---|---|
| `--db <file>` | `""` | path to the database file |
| `--embed` | `false` | build vector embeddings via Ollama; without it indexing is fully local and lexical, Ollama is never contacted |
| `--model <name>` | `bge-m3` | Ollama embedding model (only relevant with `--embed`) |
| `--ext <list>` | `""` | comma-separated list of file extensions (empty = any) |
| `--exclude <list>` | `""` | comma-separated list of glob exclusion patterns |
| `--no-gitignore` | `false` | do not honor `.gitignore` |
| `--hidden` | `false` | index hidden files and directories |
| `--include-hidden <list>` | `""` | comma-separated list of glob patterns to selectively include hidden paths and secret files |
| `--noisy` | `false` | index machine-generated files too: lock files, minified bundles, source maps, SVG |
| `--include-noisy <list>` | `""` | comma-separated list of glob patterns to selectively include noisy files |
| `--noisy-patterns <list>` | `""` | comma-separated list of glob patterns that replace the built-in list of noisy files |
| `--chunk-size <n>` | `1200` | chunk size in runes |
| `--overlap <n>` | `150` | chunk overlap in runes |
| `--chunker <name>` | `auto` | chunk boundary strategy: `auto` (respect file structure) or `text` (paragraphs and lines only) |
| `--query-prefix <s>` | `""` | prefix for search queries (only relevant with `--embed`) |
| `--doc-prefix <s>` | `""` | prefix for documents during indexing (only relevant with `--embed`) |
| `--max-file-size <mb>` | `10` | maximum file size in MB |
| `--concurrency <n>` | `4` | number of parallel embedding workers (only relevant with `--embed`) |
| `--prune` | `true` | remove files from the index that no longer exist on disk or are no longer indexable (excluded by the selection rules, emptied, turned binary) |
| `--ollama <url>` | `$OLLAMA_HOST` or `http://localhost:11434` | Ollama server address (only relevant with `--embed`) |
| `--quiet` | `false` | do not print progress and summary |
| `--strict` | `false` | exit with code 1 if at least one file could not be read or parsed (the report is still printed either way) |
| `--report-json` | `false` | print a machine-readable indexing report as a single line of JSON to stdout |

Constraints: `--chunk-size` > 0, `--overlap` >= 0 and less than
`--chunk-size`, `--concurrency` > 0, `--max-file-size` > 0, `--chunker` is
either `auto` or `text` — otherwise the command fails with an argument
parsing error (exit code 2).

Example:

```sh
senso index .                       # purely lexical indexing of the current directory
senso index --ext go,md ./project   # only .go and .md files
senso index --embed .               # + vector embeddings via Ollama
```

Indexing always skips the `.senso` service directory, `.git`,
`node_modules`, `vendor` — this exclusion cannot be turned off with any
flag. In addition, by default it skips "noisy", machine-generated files
(`*.lock`, `*-lock.json`, `*.min.js`, `*.min.css`, `*.map`, `*.svg`) —
these can be enabled with the flags described below.

Hidden files and directories (name starting with a dot), as well as
secret files (`.env`, `.env.*`, `*.env`, `*.pem`, `*.key`, `*.p12`,
`*.pfx`, `*.jks`, `*.keystore`, `*.ppk`, `id_rsa`, `id_dsa`,
`id_ecdsa`, `id_ed25519`, `.netrc`, `.pgpass`, `.npmrc`, `.htpasswd`,
`.git-credentials`, `credentials`, `credentials.json`,
`secrets.json`, `secrets.yaml`, `secrets.yml`), are excluded from
the index by default. This is a behavior change: previously only
hidden directories were excluded by default, while hidden files
(for example `.env`, `.editorconfig`, `.gitignore`) were indexed.

The `--hidden` flag enables indexing of hidden files and
directories, but does not open `.git` or `.senso` and does not
include secret files. The `--include-hidden <list>` flag
selectively includes the given comma-separated glob patterns of
hidden paths and secret files (also without opening `.git` or
`.senso`) and works independently of `--hidden`. A pattern is
matched both against the path relative to the indexing root and
against the file name: for example, `.github/**` includes the
whole subtree, while `.env` includes files with that name at any
depth.

```sh
senso index --include-hidden '.github/**,.agents/**' .
senso index --hidden .
senso index --hidden --include-hidden '.env' .
```

Warning: `--hidden` can pull sensitive data from hidden directories
into the index (the secrets list only protects by file name), so
for project configuration directories the targeted
`--include-hidden` is preferable.

The `--noisy` flag enables indexing of all noisy files at once. The
`--include-noisy <list>` flag selectively includes the given
comma-separated glob patterns of noisy files and works independently
of `--noisy`; a pattern is matched both against the path relative to
the indexing root and against the file name, same as for
`--include-hidden`. The `--noisy-patterns <list>` flag does not add
to but entirely replaces the built-in list of noisy patterns; an
empty value is equivalent to the default list.

`--exclude` takes precedence over including noise: the command
`senso index --noisy --exclude '**/*.svg'` indexes lock files but
not SVG. Noise and hidden paths are orthogonal: `--noisy` does not
open hidden directories and does not include secrets, and `--hidden`
does not include noisy files inside hidden directories — indexing a
noisy file inside a hidden directory requires both permissions at
once (`--hidden`/`--include-hidden` and `--noisy`/`--include-noisy`).

```sh
senso index --noisy .
senso index --include-noisy 'poetry.lock,icons/**' .
senso index --noisy-patterns '*.pb.go' .
```

Besides plain text files, senso indexes `.docx`, `.odt`, `.ods`, `.odp`,
`.xlsx`, `.pptx`, `.rtf`, `.fb2`, `.ipynb` and `.epub` documents: plain text is extracted
from them by the standard library alone, so no external converters need to
be installed. Markup, images and metadata are discarded — only the text of
paragraphs, lists and tables reaches the index (for `.ipynb`, the code and
text of cells, without execution outputs; for `.epub`, the chapters in
reading order, without the table of contents; for `.pptx` and `.odp`, the
text of slides in order, without speaker notes), which means line numbers in
search results refer to the extracted text, not to the original file. In
`.ods` and `.xlsx` sheets, cells of one row are separated by tabs, so a
query matches neighbouring values of a row next to each other; the same
holds for tables placed on a slide. The
legacy `.doc` format (Word 97-2003) is not supported; convert such files
to `.docx` or `.rtf`. Text is not extracted from PDF either: a PDF is
treated like any other file and is normally skipped as binary (`binary` in
the report).

Zip-based documents are unpacked within a memory budget: 50 bytes of
content per byte of the file, and never less than 32 MiB. A file that
unpacks into more (a "zip bomb") is not indexed and is reported as
`extract_failed`.

#### Chunk boundaries: `--chunker`

Chunk size is measured in runes (`--chunk-size`, `--overlap`), but the
boundary itself can be picked more sensibly than "exactly where the budget
ran out". By default (`--chunker auto`) senso takes the file structure into
account whenever it recognizes the file type:

| File type | Boundaries |
|---|---|
| `.md`, `.markdown` | headings like `## Title`; inside a fenced code block a leading hash is not a heading |
| `.go` | top-level `func`, `type`, `const`, `var` declarations and `//go:` directives |
| `.py`, `.pyi` | `def`, `async def`, `class`, including indented methods |
| `.js`, `.mjs`, `.cjs`, `.jsx`, `.ts`, `.tsx`, `.mts`, `.cts` | `function`, `class`, `export`, `module.exports`, plus `describe`, `it`, `test` blocks |
| `.yaml`, `.yml` | top-level keys and list items, document separator `---` |
| `.json` | top-level elements; a single-line (minified) file has no boundaries |

A doc comment or decorator sitting immediately above a declaration belongs to
the same chunk as the declaration: the boundary moves up past the comment
instead of cutting it away from the code it describes.

A structural boundary is a preference, not a hard rule:

- a chunk never exceeds `--chunk-size`: a block that does not fit is split
  further by paragraphs, then lines, and finally by rune count;
- a boundary starts a new chunk only when the current one is at least half
  full — otherwise a file of a dozen short functions would produce a dozen
  tiny chunks, none of them useful on its own;
- line ranges and overlap are computed the same way for every strategy, so
  `senso show` and the line numbers in results behave exactly as before.

Unknown file types, as well as `--chunker text`, fall back to the universal
paragraph-and-line splitting — the same algorithm as before this flag
existed. `--chunker text` is there when you want fully predictable splitting
or want to compare search quality between strategies: the strategy only
affects the contents of the index, so it cannot be swapped silently halfway
through.

Chunking parameters (`--chunker`, `--chunk-size`, `--overlap`) are stored in
the database at indexing time (`senso status` prints them). Running
`senso index` on an existing database with different values for these flags
makes the command refuse to run (exit code 1):

```
index was built with other chunking parameters (--chunker auto != text); reindex from scratch (remove .senso) or repeat the parameters of the index
```

Otherwise the changed files would get chunks cut one way and the untouched
files would keep the old cut, with no way to tell from the index itself. The
way out is either to repeat the parameters the index was built with, or
remove `.senso` and reindex from scratch. Databases built by senso versions
that did not record these parameters are not rejected — the values are
simply written into them.

The file selection rules (`--ext`, `--exclude`, `--no-gitignore`, `--hidden`,
`--include-hidden`, `--noisy`, `--include-noisy`, `--noisy-patterns`,
`--max-file-size`) the index was built with are stored in the database too,
and updated on every indexing run: `senso check` uses them as defaults so
that repeating the indexing flags is not required (see `senso check`
below).

Structural boundaries are cheap. On the senso tree itself (89 files, Go plus
Markdown) `auto` produced 1593 chunks versus 1521 for `text` (+4.7%), and the
database file grew by 0.3%. The payoff is that a chunk ends where a function
or a section ends: in lexical search over that tree `auto` returns the whole
declaration, while `text` answers the same queries with a fragment that also
swallowed the tail of the neighboring declaration.

#### Indexing report: `--strict`, `--report-json`

An error on one file (unreadable, fails to parse as a document, walk
error) does not stop indexing of the rest, but it is not silently
dropped either — it goes into the report. Progress and the
human-readable summary always go to stderr, so `--report-json` can be
safely combined with `--quiet` and its stdout parsed by a script.

The human-readable summary (stderr) splits files into new, updated,
unchanged and deleted, and also prints a `skipped: N (code: N, ...)`
line with skip reasons and a `failed to process: N` line with a list of
paths (at most 10 lines, the rest shown as `... and N more`).

`--report-json` prints a single line of JSON to stdout with these
fields:

| Field | Type | Meaning |
|---|---|---|
| `scanned` | number | total files considered |
| `indexed` | number | new files added to the index |
| `updated` | number | changed files re-indexed |
| `unchanged` | number | files whose content did not change (including those where only mtime and size were updated) |
| `deleted` | number | files removed from the index (`--prune`): gone from disk or no longer indexable |
| `chunks` | number | total chunks written |
| `skipped` | number | total files skipped (see codes below) |
| `skipped_by_code` | object | skip reason -> number of files; absent if nothing was skipped |
| `excluded` | number | total paths dropped by the selection rules during the tree walk |
| `excluded_by_reason` | object | exclusion reason -> number of paths; absent if nothing was excluded |
| `failed` | array | objects `{path, code, message}`; always present, empty as `[]` |
| `interrupted` | bool | indexing was interrupted by a SIGINT/SIGTERM signal |
| `duration_ms` | number | indexing time in milliseconds |
| `database` | string | path to the database file |
| `vectors` | bool | the index contains vector embeddings (`--embed`) |

Skip reason codes (`skipped_by_code`): `empty` (empty file, or no text
could be extracted from the document), `too_large` (bigger than
`--max-file-size`), `binary` (content not recognized as text),
`vanished` (the file disappeared between scanning and processing).

Exclusion reason codes (`excluded_by_reason`): `hard_excluded` (the
`.git` or `.senso` service directory), `vendor` (`node_modules`,
`vendor`), `hidden` (a hidden path without `--hidden`), `secret` (the
file looks like a credential store), `gitignore` (a `.gitignore` rule),
`exclude_glob` (an `--exclude` pattern), `noisy` (a machine-generated
file), `ext` (the extension is not in `--ext`), `symlink` (a symbolic
link), `empty` (zero size), `too_large` (bigger than
`--max-file-size`). An excluded directory counts as a single entry: its
contents are never walked, so the files inside it are not counted. These
counters answer the "why is my file not in the index" question: when
`indexed` is zero, the breakdown immediately shows which selection rule
fired.

Error codes (`failed[].code`): `walk_failed` (tree walk error),
`read_failed` (file read error), `extract_failed` (document parsing
error, for example a corrupt `.docx`).

```sh
$ senso index --report-json --quiet .
{"scanned":3,"indexed":1,"updated":0,"unchanged":0,"deleted":0,"chunks":1,"skipped":1,"skipped_by_code":{"binary":1},"excluded":12,"excluded_by_reason":{"gitignore":10,"hidden":1,"secret":1},"failed":[{"path":"/tmp/w/broken.docx","code":"extract_failed","message":"zip: not a valid zip file"}],"interrupted":false,"duration_ms":2,"database":"/tmp/w/.senso/index.db","vectors":false}
```

Exit codes for `index`: `0` — success; `1` — an indexing error, or (with
`--strict`) at least one entry in `failed`; `2` — argument parsing
error; `130` — indexing interrupted by a SIGINT/SIGTERM signal. On
interruption, `--prune` does not run and the last indexing time is not
updated (the index is knowingly incomplete), while files processed
before the signal remain fully in the index: there are no half-processed
entries.

### `senso search [flags] query...`

Searches the index and prints the most relevant chunks.

Flags may be given before or after the query text, in every command:
`senso search --json "text"` and `senso search "text" --json` are
equivalent. A query word that starts with `-` would be read as a flag;
put `--` before the query to turn flag parsing off for the rest of the
line: `senso search --json -- -v flag`.

Flags:

| Flag | Default | Purpose |
|---|---|---|
| `--db <file>` | `""` | path to the database file |
| `--k <n>` | `10` | number of chunks to return |
| `--format <fmt>` | `text` | output format: `text`, `json`, `json-v2` or `paths` |
| `--json` | `false` | print results as JSON (same as `--format json`) |
| `--paths-only` | `false` | print only unique file paths (same as `--format paths`) |
| `--snippet <n>` | `500` | length of the text snippet in results, in runes |
| `--path <glob,...>` | `""` | keep only results whose path matches at least one of the comma-separated glob patterns |
| `--ext <list>` | `""` | keep only results with one of the comma-separated extensions (with or without leading dot) |
| `--exclude <glob,...>` | `""` | drop results whose path matches at least one of the comma-separated glob patterns (takes priority over `--path`) |
| `--root <dir>` | `""` | keep only results inside the given indexed root (see `senso status`) |
| `--deduplicate` | `false` | suppress neighboring results from the same file with overlapping line ranges |
| `--max-per-file <n>` | `0` | keep at most `n` results per file, `0` means no limit |
| `--semantic` | `false` | search by vectors instead of lexical search (requires an index built with `senso index --embed` and a reachable Ollama) |
| `--hybrid` | `false` | combine lexical and semantic results (same requirements as `--semantic`; cannot be used together with it) |
| `--ollama <url>` | `$OLLAMA_HOST` or `http://localhost:11434` | Ollama server address (relevant with `--semantic` and `--hybrid`) |
| `--query-prefix <s>` | `""` | prefix for the search query (relevant with `--semantic` and `--hybrid`); when empty, the prefix saved by `senso index --embed --query-prefix` is used |

Examples:

```sh
senso search "search and files"
senso search --k 5 "specific term"
senso search --json "text" | jq '.[].path'
senso search --paths-only "text" | xargs -I{} wc -l {}
senso search --semantic "a query about the meaning, not the words"
senso search --hybrid "an exact term and its meaning at once"
senso search --json --path 'internal/**' --ext go "replace file transaction"
senso search --format json-v2 --hybrid "meaning and exact term" | jq '.results[].ref'
```

#### Result filters: `--path`, `--ext`, `--exclude`, `--root`

These four flags filter results that have already been found, and behave
the same way in lexical, semantic (`--semantic`) and hybrid (`--hybrid`)
search modes.

`--path` and `--exclude` take a comma-separated list of glob patterns
(`internal/**`, `*.go`, `docs/**/*.md`); a pattern is matched both against
the result path relative to each indexed root and against the absolute
path. `--exclude` takes priority over `--path`: a result matching an
exclusion pattern is dropped even if it also matches `--path`. A pattern
with invalid syntax is a usage error (exit code 2), here and in the glob
flags of `index` and `check`; since the comma separates patterns, brace
alternatives with a comma (`*.{png,jpg}`) must be written as two patterns
(`*.png,*.jpg`). `--root
<dir>` restricts results to one specific indexed root — if the given path
is not among the known roots (`senso status`), the command fails with a
usage error (exit code 2).

Because filtering reduces the number of results, senso requests an
expanded pool of candidates from the database whenever a filter is active
— this ensures that, as long as enough matching chunks exist, `-k`
results remain after filtering.

#### `--deduplicate` and `--max-per-file`

Unlike `--path`/`--ext`/`--exclude`/`--root`, these flags do not filter by
path content — they remove redundancy within the results already found
for a single file:

- `--deduplicate` suppresses neighboring results from the same file whose
  line ranges overlap. This is common for long documents, where adjacent
  chunks overlap because of the `--overlap` value used at `index` time and
  end up in the results with nearly the same text. Each group of
  overlapping chunks is reduced to the one with the highest score.
- `--max-per-file <n>` limits the results to `n` per file (after
  deduplication, if enabled) — useful when one large file fills the
  whole results page, crowding out other matching files.

Both flags are applied as post-processing on the already ranked results,
before the `-k` cutoff, and work in lexical, semantic and hybrid modes.
Like the regular filters, they increase the candidate pool requested from
the database so that, after dropping duplicates and excess per-file
chunks, `-k` results remain.

#### Output formats

Human-readable (default): for each result a line
`path#chunk_number  first_line-last_line  score`, followed by an indented
snippet of text up to `--snippet` runes long. Line numbers refer to the
source file, so you can jump straight to the place, for example
`vim +40 path`. Databases built by older versions of senso have no line
information and the range is omitted — re-index to get it.

The snippet keeps its line breaks: the indent is applied to every line, so
code indentation and Markdown structure stay readable. Blank lines at the
edges of the snippet and trailing whitespace are stripped.

The snippet is not simply cut from the start of the chunk: it is centered
on the first word that matches the query. The match is found by word
stem (the same stemming used by search itself), so a query for `payment`
highlights a window around "paying", and a prefix term like `pay*` matches
around any word with that prefix. The match is placed roughly a third of
the window's width from the left edge, so both the preceding context and
the continuation stay visible. Truncated edges of the snippet are marked
with an ellipsis.

When no match can be found — for example the matching word ended up in
a neighboring chunk, or the result came from a semantic search where an
exact occurrence may not exist at all — the start of the chunk is
printed, as before.

`--json`: an array of objects shaped like:

```json
[
  {
    "path": "/abs/path/to/file.txt",
    "chunk": 0,
    "line_start": 40,
    "line_end": 58,
    "score": 0.478,
    "text": "matched fragment text"
  }
]
```

Paths are always absolute. `line_start` and `line_end` are the first and
last line of the chunk in the source file (`0` when the database was built
by an older version of senso). The `text` field is built the same way as the
snippet in the human-readable output: the same `--snippet` length and the
same centering on the match. If there are no results, an empty array `[]`
is printed (valid JSON, not an empty string).

`--paths-only`: a list of unique absolute file paths, one per line, with
no duplicates and no scores.

#### `--format json-v2`

A single object instead of an array: the results together with the query
context that produced them. The format is self-contained — the response
shows which mode and which restrictions produced the results, so an agent
does not have to remember its own command line to interpret the output.

```json
{
  "schema": 2,
  "mode": "hybrid",
  "query": "replace file transaction",
  "filters": {
    "k": 10,
    "path": ["internal/**"],
    "ext": [".go"],
    "max_per_file": 2
  },
  "results": [
    {
      "ref": "/abs/path/store.go#7",
      "path": "/abs/path/store.go",
      "chunk": 7,
      "line_start": 120,
      "line_end": 148,
      "rank": 1,
      "score": 0.0328,
      "score_kind": "rrf",
      "text": "text of the matching snippet",
      "truncated": true,
      "source_type": "text"
    }
  ],
  "warnings": []
}
```

Top-level fields:

| Field | Purpose |
|---|---|
| `schema` | response schema version, currently `2` |
| `mode` | search mode: `lexical`, `semantic` or `hybrid` |
| `query` | the query as it was given |
| `filters` | restrictions applied to the results |
| `results` | results in output order |
| `warnings` | warnings about the results; the field is always present, an empty list means there is nothing to report |
| `relaxed` | `true` when nothing matched all the words of a lexical query and the results match any of them; absent otherwise |

`filters` contains only active restrictions: `k` is always present, the
other fields (`path`, `ext`, `exclude`, `root`, `deduplicate`,
`max_per_file`) are omitted when the corresponding flag is not set.
Extensions are normalized to the leading-dot form (`go` → `.go`), and
`root` is normalized to an absolute path.

Result fields:

| Field | Purpose |
|---|---|
| `ref` | a `path#chunk` reference ready to pass to `senso show` |
| `path` | absolute file path |
| `chunk` | chunk number inside the file |
| `line_start`, `line_end` | first and last line of the chunk in the file (`0` when the database was built by an older version of senso) |
| `rank` | position in the output, starting from `1` |
| `score` | relevance score of the current mode |
| `score_kind` | kind of the score: `bm25`, `cosine` or `rrf` |
| `text` | text snippet, with the same `--snippet` length and centering as in the human-readable output |
| `truncated` | `true` when the chunk text was cut by the `--snippet` window; the full text is available through `senso show` |
| `source_type` | `text` for a plain text file, `extracted` when the text was extracted from a document during indexing, so the file cannot be read directly |

Scores from different modes are not comparable, which is why `score_kind`
always travels next to `score`. The only ordering comparable across modes
is `rank`.

Warning codes:

| Code | Meaning |
|---|---|
| `file_modified` | the file changed after indexing, the text comes from the index; run `senso index` |
| `file_missing` | the file is no longer on disk, the text comes from the index |

Each warning is an object with the fields `code`, `path` (the absolute path
of the file) and `message`.

A warning is reported once per file, even when several chunks of that file
are in the results.

The other formats report the same mismatches on stderr, one line per file:

```
warning: notes.md has changed since indexing; showing text saved in the index, run senso index to refresh
```

Warnings go to stderr, so stdout stays parseable: `--format json` remains
valid JSON and `--format paths` remains a plain list of paths. The exit
code does not change: the text found is still useful when stale, and it is
not `search` that decides about reindexing. Only the files present in the
results are checked — `search` does not walk the tree for diagnostics; the
full picture comes from `senso check`.

**Compatibility:** `--json` and `--paths-only` keep working unchanged and
remain short aliases for `--format json` and `--format paths`; their output
stays the same. New fields may be added to `json-v2` without changing the
schema number, so parsers must ignore unknown fields. The meaning of
existing fields will not change — an incompatible change gets a new
`schema` number.

**Score:** higher is more relevant in both modes. In lexical mode this is
inverted bm25 (`score = -bm25`, since SQLite returns bm25 as a negative
number that gets smaller — more negative — for better matches). In
semantic mode this is cosine similarity (`score = 1 - cosine_distance`).
In hybrid mode the score is a Reciprocal Rank Fusion weight: each list
contributes `1 / (60 + position)` to a document, and the contributions are
summed, so a document present in both lists outranks one that leads only a
single list. Scores from different modes are not comparable to each other.

### `senso show [flags] <path>#<chunk>`

Prints the full text of a chunk saved in the index, by reference from
`search` output. `search` prints each result header as
`path#chunk_number  first_line-last_line  score` — the reference that
`show` accepts is the part up to the second run of spaces:
`path#chunk_number`.

The path in the reference can be relative — `show` resolves it to an
absolute path the same way paths are stored in the index.

Flags:

| Flag | Default | Purpose |
|---|---|---|
| `--db <file>` | `""` | path to the database file |
| `--before <n>` | `0` | number of preceding chunks of the same file to include |
| `--after <n>` | `0` | number of following chunks of the same file to include |
| `--json` | `false` | print the chunk as JSON |

Examples:

```sh
senso show --json '/docs/specification.docx#4'
senso show --json --before 1 --after 2 '/docs/specification.docx#4'
senso show ./README.md#2
```

Neighboring chunks added via `--before`/`--after` are not merged into one
text: each is returned as a separate item, exactly as it is stored in the
index. Neighboring chunks in the index overlap (see `internal/chunk`), so
adjacent items show a shared piece of text at the seam — that is not an
output bug, it is an honest reflection of what is actually stored in the
database. Unlike the snippet printed by `search --snippet`, the text
printed by `show` is never truncated.

If the given file has no chunk with the requested number, the command
exits with code 1, and the error message states the available range of
chunk numbers for that file.

If the file on disk has changed since the last indexing, or is gone
entirely, `show` does not block output and does not trigger a re-index:
it prints the text saved in the index, prints a warning to stderr, and
exits with code 0. In `--json` the same fact is carried by the `stale`
field (`true`/`false`) and, when the file is stale, by a `stale_reason`
field set to `"modified"` (mtime or size changed) or `"missing"` (the
file is no longer on disk); when `stale` is `false`, `stale_reason` is
absent from the object.

This is especially useful for formats indexed through `internal/extract`
(`.docx`, `.odt`, `.ods`, `.odp`, `.xlsx`, `.pptx`, `.rtf`, `.fb2`,
`.ipynb`, `.epub`): the source file for these formats is binary, and
`show` is the only way for an agent to see the text already extracted
from it without re-parsing the format itself.

`--json`: an object shaped like:

```json
{
  "ref": "/docs/specification.docx#4",
  "path": "/docs/specification.docx",
  "chunk": 4,
  "stale": false,
  "chunks": [
    {
      "ref": "/docs/specification.docx#4",
      "chunk": 4,
      "line_start": 120,
      "line_end": 168,
      "text": "full chunk text"
    }
  ]
}
```

Top-level fields: `ref` and `path` are the canonical (absolute) path and
the requested chunk number, rebuilt from scratch, so `ref` can be passed
back into `show` unchanged even if the original reference used a relative
path; `chunk` is the requested number; `stale`/`stale_reason` describe the
file's freshness (see above); `chunks` is the list of all returned
chunks, including the neighbors from `--before`/`--after`, each with its
own `ref`, `chunk`, `line_start`, `line_end` and the full `text`.

### `senso status [flags]`

Prints statistics about the current index: database path, root, mode,
number of files and chunks, database size, last indexing time, and a
breakdown by root path.

A single database can contain several independent trees: each `index` run
adds its path to the list of roots (`meta.roots`), and a root nested
inside an already known one does not become a separate entry — it is
absorbed by the ancestor. The `roots` breakdown shows the number of files
per root; a file is attributed to the longest matching root. Paths that do
not fall under any known root (usually leftovers from older databases) are
collected under `(other)` (`(прочее)` in the Russian locale).

Flags:

| Flag | Default | Purpose |
|---|---|---|
| `--db <file>` | `""` | path to the database file |
| `--json` | `false` | print statistics as JSON |

`--json` prints an object:

```json
{
  "db": "/abs/path/.senso/index.db",
  "root": "/abs/path",
  "mode": "lexical",
  "model": "",
  "dim": 0,
  "files": 3,
  "chunks": 3,
  "fts_rows": 3,
  "vectors": 0,
  "size_bytes": 53248,
  "indexed_at": "2026-08-09T12:20:53+03:00",
  "chunker": "auto",
  "chunk_size": 1200,
  "overlap": 150,
  "roots": {"/abs/path": 2, "/abs/path/sub": 1}
}
```

The `mode` field takes one of two machine-readable values: `lexical`
(lexical index only) or `lexical+semantic` (the database also has
vectors) — this JSON value is never translated. The human-readable output
shows the same information as a localized `mode: lexical only` /
`mode: lexical and semantic` line (English by default, Russian if the
output language is Russian — see "Output language" above).

The `chunker`, `chunk_size` and `overlap` fields are the chunking
parameters recorded at the last indexing run (see `--chunker`,
`--chunk-size` and `--overlap` on `senso index`); they can be copied into
the next `senso index` run without risking a refusal over mismatched
parameters. The human-readable output shows them as a
`chunking:       auto, size 1200, overlap 150` line
(`нарезка:        auto, размер 1200, перекрытие 150` in Russian). The
fields and the line are absent when the database was built by a senso
version that did not yet record these parameters.

### `senso check [flags] [path]`

Answers a single question: does the tree need reindexing? The command is
read-only — the database is opened in read-only mode, so a check
physically cannot modify the index.

`check` applies exactly the same file selection rules as `index`
(`--ext`, `--exclude`, `--hidden`, `--noisy`, `.gitignore`,
`--max-file-size` and the rest), compares the resulting list with the
contents of the index and splits the differences into categories:

- `changed` — the file is in the index but changed on disk;
- `missing` — the file is in the index but is gone from disk;
- `unindexed` — the file passes the filters but is not in the index yet;
- `skipped` — the file passes the filters and is not in the index, but
  `index` would not take it anyway: its content is binary, empty or larger
  than `--max-file-size`. Such files do not make the index stale — otherwise
  `check` would forever demand a reindex that `index` cannot satisfy;
- `excluded` — the file is both in the index and on disk, but the current
  selection rules no longer accept it (for example `--ext` changed);
- `issues` — indexing parameter mismatches that a plain `senso index`
  will not fix.

If the selection flags differ from the ones used for indexing, some files
will honestly land in `unindexed` or `excluded` — that is not an error but
the answer to "what would happen if I indexed with these flags".

Flags:

| Flag | Default | Purpose |
|---|---|---|
| `--db <file>` | `""` | path to the database file |
| `--hash` | `false` | compare contents by hash instead of mtime and size |
| `--chunk-size <n>` | `1200` | chunk size in runes; if not given explicitly, taken from the parameters recorded in the index |
| `--overlap <n>` | `150` | chunk overlap in runes; if not given explicitly, taken from the parameters recorded in the index |
| `--chunker <name>` | `auto` | chunk boundary strategy (`auto` or `text`); if not given explicitly, taken from the parameters recorded in the index |
| `--embed` | `false` | also check compatibility with semantic search: the index must contain vectors built by the expected model |
| `--model <name>` | `bge-m3` | embedding model the index is expected to be built with (only applies with `--embed`) |
| `--json` | `false` | print the result as JSON |
| `--list-limit <n>` | `100` | how many paths to include in `files` in the JSON output; `0` means no limit |
| `--quiet` | `false` | do not print the human-readable summary |

The remaining file selection flags are the same as for `index` (`--ext`,
`--exclude`, `--no-gitignore`, `--hidden`, `--include-hidden`, `--noisy`,
`--include-noisy`, `--noisy-patterns`, `--max-file-size`; see the
`senso index` flag table above).

Any of these selection flags, as well as `--chunker`, `--chunk-size` and
`--overlap`, are taken from the database when not given explicitly on the
command line — from the same rules `index` used to build the checked
index. A flag given explicitly always wins over the value stored in the
database: that is how you signal the intent to reindex the tree with
different rules. For example, if the index was built with `--hidden`,
`senso check` with no flags exits with code `0` (the index is up to
date), while `senso check --hidden=false` reports the previously indexed
hidden files as `excluded` and exits with code `3`. The same applies to
chunking parameters: `check` without `--chunker` does not report a
mismatch against an index built with `--chunker text` — `chunk_params_mismatch`
only appears when the user explicitly requested different chunking
parameters. Databases built by senso versions that did not record these
parameters work as before: there is nothing to fall back to, so the
defaults from the table above are used.

By default a file counts as changed when its modification time or size
differs: that is fast and reads no contents. With `--hash`, a metadata
difference triggers a content comparison, so a file rewritten with the
same text (`touch`, `git checkout`, reinstalled dependencies) is not
reported as changed. The decision is made by the same function that
indexing uses, so `check` cannot disagree with `index` about a file.

Exit codes: `0` — the index is up to date; `3` — the index is out of date
or not built yet;
`1` — the check itself failed (for example a corrupted database); `2` —
argument parsing error. The dedicated code `3` exists so that an agent can
tell "time to reindex" from "the check broke".

```sh
$ senso check
index is out of date: 1 changed, 0 missing, 2 unindexed, 0 newly excluded
last indexed: 2026-08-17T21:21:44+03:00
database: .senso/index.db
```

`--json` prints a single JSON line with these fields:

| Field | Type | Meaning |
|---|---|---|
| `fresh` | bool | the index fully matches disk and parameters |
| `mode` | string | how contents were compared: `mtime` or `hash` |
| `scanned` | number | files on disk that passed the selection rules |
| `unchanged` | number | files matching the index |
| `changed` | number | indexed files that changed on disk |
| `missing` | number | files in the index that are gone from disk |
| `unindexed` | number | files on disk that are not indexed yet |
| `skipped` | number | files on disk absent from the index because `index` would skip their content (binary, empty, too large); does not affect freshness |
| `excluded` | number | indexed files that no longer pass the filters |
| `excluded_by_reason` | object | exclusion reason -> number of files; the same codes as in `index --report-json` |
| `files` | array | objects `{path, status, reason}`; `reason` is filled for `excluded` (exclusion codes) and `skipped` (skip codes `binary`/`empty`/`too_large`); always present, empty as `[]` |
| `files_truncated` | bool | the `files` list was cut short by `--list-limit`; present only when truncated |
| `issues` | array | objects `{code, message}`; always present, empty as `[]` |
| `failed` | array | objects `{path, code, message}` for files whose state could not be checked |
| `indexed_at` | string | time of the last indexing run |
| `model` | string | embedding model of the index (empty for lexical) |
| `chunker` | string | chunking strategy the index was built with (empty if the database was built by a senso version that did not record this parameter) |
| `vectors` | bool | the index contains vectors |
| `database` | string | path to the database file (empty when no database was found) |

`files` saves the agent from walking the tree itself to find out which
files actually diverged: the list is sorted by status first
(`changed`, `missing`, `excluded`, `unindexed`, `skipped`), then by path
within a status. `--list-limit` (default `100`, `0` means no limit) trims
this list, keeping the files that reindexing fixes first (`changed`,
`missing`), then `excluded`, and only then the usually largest
`unindexed` and `skipped` groups. When the list is cut short,
`files_truncated: true` appears, while the `changed`, `missing`,
`unindexed`, `excluded` and `skipped`
counters stay complete and show the true scale of the divergence.

Codes in `issues`: `no_index` (no index database found, or it has no schema yet — every discovered
file counts as `unindexed`), `model_mismatch` (the index was built with a
different embedding model, checked only with `--embed`), `vectors_missing`
(`--embed` was requested but the index has no vectors), `chunk_params_mismatch`
(the user explicitly requested a `--chunker`/`--chunk-size`/`--overlap`
different from the one recorded in the index — `senso index` would refuse
to run with the same flags too, see `senso index` above; without these
flags the check silently uses the values from the index).

`excluded_by_reason` answers right away why a file left the selection:
`gitignore: 1`, for example, means an indexed file was caught by a new
`.gitignore` rule rather than deleted.

Files in `failed` (possible only with `--hash`; the codes match `index`:
`read_failed`, `walk_failed`) do not make the index stale on their own:
nothing is simply known about such a file.

```sh
$ senso check --json --quiet
{"fresh":false,"mode":"mtime","scanned":3,"unchanged":1,"changed":1,"missing":0,"unindexed":1,"skipped":0,"excluded":0,"files":[{"path":"/tmp/docdemo/a.txt","status":"changed"},{"path":"/tmp/docdemo/c.txt","status":"unindexed"}],"issues":[],"failed":[],"indexed_at":"2026-08-18T20:27:55+03:00","model":"","chunker":"auto","vectors":false,"database":"/tmp/docdemo/.senso/index.db"}
```

### `senso rm <path>`

Removes a file or an entire subtree from the index by the given path.
Files on disk are not touched — only the index is cleaned up.

Flags:

| Flag | Default | Purpose |
|---|---|---|
| `--db <file>` | `""` | path to the database file |

Exactly one positional argument — a path (file or directory). Example:

```sh
senso rm ./old-directory
senso rm ./notes.txt
```

Along with the chunks, the command also cleans up the list of indexed
roots (`meta.roots`, see `senso status`): if the removed path covered
an entire registered root, that root is dropped from the list —
otherwise it would linger in `status` with zero files. Roots nested
inside the removed path are dropped as well; an ancestor root is kept,
since it may still contain files that were not touched by the removal.

### `senso mcp [dir]`

Runs a [Model Context Protocol](https://modelcontextprotocol.io) server on
stdin/stdout, so an MCP client (an editor or an agent) can index a project and
search it through tool calls instead of running the CLI. The server is built
on the official Go SDK, `github.com/modelcontextprotocol/go-sdk`, and runs
until the client closes stdin.

Every project folder has its own index, always `<dir>/.senso/index.db`.
Unlike the other commands, the server does not look for `.senso` up the
directory tree, does not read `SENSO_DB` and does not accept `--db`. So one
server can serve any number of projects, and their indexes are never mixed:
the index of a folder holds only its files. A subfolder of an indexed project
does not inherit the parent's index: `dir` must be the same folder that was
indexed.

The command has no flags. `--db` is rejected as a usage error (exit code 2),
as are more than one argument and a folder that does not exist.

Every tool takes a `dir` argument, the absolute path of the project folder. If
the server was started with an argument (`senso mcp /path/to/project` or
`senso mcp .`; the path is made absolute at startup), that folder is the
default and `dir` can be omitted; an explicit `dir` overrides it. If the server
was started without an argument, `dir` is required in every call. A relative
`dir`, a folder that does not exist or a path to a file is a tool error.

Tools:

| Tool | Arguments | Response |
|---|---|---|
| `index` | `dir` | the same report as `senso index --report-json` |
| `search` | `dir`; `query` (required); `k` (default `10`); `mode`: `lexical` (default), `semantic` or `hybrid`; `path`, `ext`, `exclude` (comma-separated lists, as in the `search` flags); `max_per_file` | the same as `senso search --format json-v2`, including `relaxed`, `warnings` and `truncated` |
| `show` | `dir` (the same as in `search`); `ref` (required, `path#chunk` from a `search` result); `before`; `after` | the same as `senso show --json` |
| `status` | `dir` | the same as `senso status --json` |

`search`, `show` and `status` are marked `readOnlyHint`. `index` is not
read-only: it is marked `readOnlyHint=false`, `destructiveHint=false`,
`idempotentHint=true`. The server runs `index` calls one at a time.

Indexing and refreshing. `index` builds or updates the index of the folder; the
first call creates `<dir>/.senso/` (with a `.gitignore` that contains `*`). It
is incremental: only new and changed files are read, files deleted from disk
are removed from the index. There is no automatic file watching: the index is
refreshed only by an `index` call (or the `senso index` command). The
`file_modified` and `file_missing` warnings in a `search` result mean that the
index is out of date: call `index`. An index updated after the server started
is visible to the next call without restarting it.

Vectors. The `index` tool has no indexing parameters. A new database is built
with the default settings of `senso index`, without vectors. An existing
database is updated the way it was built: with the file selection and chunking
rules stored in it, and, if it has vectors, with the same model through Ollama
(the address comes from `OLLAMA_HOST`, otherwise `http://localhost:11434`). To
give a project vectors or special selection rules, index it the first time with
the CLI from the project folder, for example
`cd /path/to/project && senso index --embed .`. When the index has vectors
and Ollama is unreachable, `index` returns an error and leaves the index as it
was. The `semantic` and `hybrid` modes of `search` need such an index and a
reachable Ollama; the tool has no argument for the address.

An index created by the `index` tool is an ordinary one: from the project
folder the CLI commands (`senso search`, `senso status`, `senso index .`) work
with it too, since they find `.senso` in the current directory.

Client configuration examples (the `mcpServers` format used by Claude Desktop
and other clients). One server for all projects, the agent passes `dir` in
every call:

```json
{
  "mcpServers": {
    "senso": {
      "command": "senso",
      "args": ["mcp"]
    }
  }
}
```

A server of a single project:

```json
{
  "mcpServers": {
    "senso": {
      "command": "senso",
      "args": ["mcp", "/abs/path/to/project"]
    }
  }
}
```

Errors are returned as a tool error (`isError` with a text message); the
session is not interrupted. For a folder without an index, `search`, `show` and
`status` return `folder <dir> is not indexed yet: call the index tool with this
dir first`. Other errors: a missing or relative `dir`, an unknown `mode`, an
invalid glob, no such chunk, no vectors for `semantic`/`hybrid`.

### `senso version` and `senso help`

`senso version` (as well as `senso --version`) prints the build version
on a single line:

```
senso v0.1.1 (a1b2c3d, 2026-08-09T12:20:53Z)
```

The version, commit and date come from ldflags that the `Makefile` sets
from `git describe`. If the binary was built without them, the values
are recovered from Go's embedded build info (`debug.ReadBuildInfo`):
`go install module@version` yields a tag, while a plain working-tree
build yields `vcs.revision` and `vcs.time`. The commit and date are
printed in parentheses only when known; when nothing is known at all,
the output is `senso dev`.

`senso help` (as well as `senso -h`, `senso --help`, and running with no
arguments) prints the list of commands. Help for a specific command —
`senso <command> --help` — is assembled from the same flag descriptions
used by argument parsing, so it can never drift from actual behavior.

## Using senso in pipelines and with agents

```sh
# List paths of found files via jq
senso search --json "authorization error" | jq -r '.[].path'

# Check whether there are any results at all
[ "$(senso search --json "term" | jq 'length')" -gt 0 ] && echo found

# Run grep over the found files
senso search --paths-only "TODO" | xargs grep -n "TODO"

# Index stats as JSON for monitoring
senso status --json | jq '.files, .chunks'

# Reindex only when the index is out of date (exit code 3 means stale)
senso check --quiet || senso index .

# Inspect what exactly diverged, for the agent to decide
senso check --json --quiet | jq '{changed, missing, unindexed, excluded}'
```

`--json` and `--paths-only` do not mix results with progress logs:
`index` progress goes to stderr, while `search`/`status --json` results go
to stdout, which makes it easy to redirect them separately.

### Output streams

One rule, the same for every command:

- **stdout** — the result of the command only: search results, `status`
  JSON, `check --json`, `index --report-json`, chunk text from `show`;
- **stderr** — everything auxiliary: indexing progress, warnings (for
  example about a stale file in `show` and `search`), human-readable
  summaries and error messages.

That is why `senso search --format json-v2 ... > result.json` always
produces a file that parses as JSON, while diagnostics can be inspected
separately or dropped with `2>/dev/null`.

### Exit codes

| Code | Meaning |
|---|---|
| `0` | success |
| `1` | runtime failure: index not found, database error, unreachable Ollama, indexing error |
| `2` | invalid command-line arguments |
| `3` | `check`: the index is out of date or not built yet (an answer, not a failure) |
| `130` | interrupted by a signal (Ctrl+C) |

### Error codes of `search --format json-v2`

When the search fails, `search --format json-v2` prints an object with the
same schema and an `error` field to stdout, while the human-readable
message still goes to stderr:

```json
{
  "schema": 2,
  "error": {
    "code": "no_vectors",
    "message": "no vectors in the database: run \"senso index --embed\" to build them"
  }
}
```

| Code | Meaning |
|---|---|
| `usage` | an argument error detected after flag parsing (for example an unknown `--root`) |
| `no_index` | the senso database was not found, or it has no schema (left by an older senso version whose `index --embed` run failed before the first embedding) |
| `no_vectors` | the database has no vectors, so `--semantic` and `--hybrid` are impossible |
| `embed_failed` | failed to get the query embedding from Ollama |
| `internal` | any other failure: SQLite, I/O, a corrupted database |

The code is the contract: the `message` text may change and is translated
into the user's language, the code stays the same. Flag parsing errors
themselves (an unknown flag, an unknown `--format` value) are reported only
on stderr with exit code `2`: at that point the output format is not yet
known.

## Using senso from a local AI agent

senso is built for an agent with a limited context window: instead of reading
the whole repository it gets a short list of places where the answer is
likely, and pulls the text in portions.

An agent connected through MCP calls the tools `index`, `search`, `show` and
`status` instead of the commands below, see `senso mcp [dir]` above; the loop
and the response format are the same. A ready-made agent skill covering both
ways is in `skills/senso/SKILL.md` of the repository.

The recommended loop is `search` -> `show` -> read the file. Run the
commands from the project root: `.senso` is created in the current
directory, not in the indexed path.

```sh
# 1. Is the index fresh? Exit code 3 means "out of date or not built", so
#    re-index.
senso check --quiet || senso index --quiet .

# 2. Find the places that may hold the answer. json-v2 gives refs for show.
senso search --format json-v2 --k 5 --deduplicate --max-per-file 2 \
  "how is the result rank computed" > hits.json

# 3. Read the promising chunks in full, with neighbors for context.
jq -r '.results[].ref' hits.json | while read -r ref; do
  senso show --before 1 --after 1 "$ref"
done

# 4. Only if the chunks were not enough - open the whole file.
jq -r '.results[0].path' hits.json
```

Why this order:

- step 2 is cheap and narrows the field down to a few chunks;
  `--deduplicate` and `--max-per-file` keep a single file from taking over
  the whole result list;
- in `search` output the text is cut to `--snippet` (in `json-v2` the
  `truncated` field says so), while `show` prints the chunk in full — there
  is no need to read the file from disk just to get the same text;
- for `.docx`, `.epub`, `.pptx` and other extracted formats
  (`source_type: "extracted"`) `show` is the only way to get the text at
  all: the agent cannot read such a file itself;
- reading the whole file stays the last step, for when the full code is
  needed — `path` and `line_start` from the results say where to look.

What to do with the `warnings` field in `json-v2`:

| Code | Meaning | What the agent should do |
|---|---|---|
| `file_modified` | the file changed after indexing | the chunk text may be stale: read the file from disk or re-index |
| `file_missing` | the file is gone from disk | the result points at a deleted file, ignore it and re-index (`senso index`) |

Other things worth knowing:

- the default mode is lexical, and for identifiers, file names and exact
  terms it usually beats semantic search: `senso search "ReplaceFile"` finds
  `replace_file` and `replace-file` too;
- a question phrased in your own words is better served by `--hybrid`
  (requires an index built with `--embed`): lexical and vector results are
  fused, so wording that does not match the text literally still lands on
  the right chunk;
- when the area of interest is known up front, narrowing it with filters
  (`--path`, `--ext`, `--exclude`, `--root`) is cheaper than raising `--k`;
- for an exhaustive sweep instead of ranking there is
  `senso search --format paths ... | xargs grep -n`;
- errors should be told apart by code, not by text: the exit code (`1`, `2`,
  `3`) and the `error.code` field in `json-v2` are stable, while messages
  are translated and may change.

## Multilingual support

FTS5 is configured with the `unicode61 remove_diacritics 2` tokenizer and
prefix support (`prefix='2 3'`). Out of the box this gives:

- Russian and English text working in the same database with no
  configuration;
- case-insensitive search (`SEARCH`, `Search` and `search` all match the
  same content);
- prefix queries: `search*` matches "search", "searching", etc.;
- folding of the Russian letters ё/е (a query for `елка` finds `Ёлка`) —
  this is done by hand in code before writing to the index and before the
  query, the tokenizer itself does not fold these letters.

**Stemming.** The index and the search query are stemmed with the Snowball
algorithm (package `internal/stem`, dependency
`github.com/kljensen/snowball`, pure Go, no cgo). The language is chosen
per token by the presence of Cyrillic characters, so mixed Russian/English
text is handled without detecting the language of the whole document. For
example, a query for `file` finds text containing `files` or `filing`, and
a query for `search` finds `searching`.

**Searching by path and identifiers.** Besides the chunk text, the index
also stores the file path and any compound identifiers found in the text
(camelCase, snake_case, kebab-case). This lets you:

- find a file by a word from its path: `senso search "migrations"` finds
  chunks of files whose path contains `migrations`, even if that word is
  not in the text itself;
- find a compound identifier regardless of its spelling: `ReplaceFile`,
  `replace_file` and `replace file` are all found by the same query
  `senso search "replace file"`, because every one of these spellings is
  split into the same word stems;
- combine "where" and "what" in one query: `senso search "store ReplaceFile"`
  finds the chunk where both a path containing `store` and the
  `ReplaceFile` identifier are present.

Path and identifiers carry less ranking weight than the chunk text itself
(see `bm25Weights` in the architecture doc), so adding such terms to a
query does not pull results away from actual text matches.

**Query syntax:**

- plain words separated by spaces are matched with an implicit AND (all
  words are required);
- if nothing matches all the words, lexical search repeats the query
  requiring any of them: chunks with more matching words come first. A
  note about it goes to stderr, and `json-v2` sets `"relaxed": true`.
  This applies to the default lexical mode only, and a one-word query
  has nothing to relax;
- function words outside quotes (prepositions, conjunctions, articles and
  question words such as `in`, `for`, `the`, `how`, `при`, `для`, `как`)
  are not required: `payment on delivery` searches for `payment delivery`.
  Inside a quoted phrase they stay, and a query made only of such words is
  searched as is, so `"for"` and `for` still find the word itself;
- a compound word — several words written without spaces, such as
  `tasks.task.list`, `client_max_body_size` or `docs/usage.md` — requires
  all of its words, and chunks where they stand next to each other rank
  first, so an exact identifier does not need quotes;
- a phrase in double quotes matches words strictly adjacent to each other,
  but in any word form the stemmer allows. In the shell, the query's
  double quotes must be wrapped in single quotes, otherwise the shell eats
  them: `senso search '"search files"'` — such a query finds text like
  "Searching files is handled by the indexer", but does not find "Local
  search over project files" if another word sits between "search" and
  "files" — that is a real adjacency check, not just a word-overlap check;
- a prefix with a trailing asterisk (`sear*`) is not stemmed, since the
  asterisk already marks a deliberately incomplete word;
- punctuation in the query is safe and simply discarded, e.g.
  `search (files)` behaves the same as `search files`.

**Honest limitations:**

- Snowball only handles inflection (declension, conjugation), not
  derivation: `index` and `indexer` get different stems and do not match
  each other — that is a property of the algorithm, not a bug.
- there is no literal "form to form" search like `grep` — both plain words
  and phrases are matched against stems; there is no flag for exact word
  form matching today.

## Optional semantic mode

By default senso never talks to any external service. Semantic (vector)
search is a fully optional layer on top of the lexical index, useful when
you need to find matches by meaning rather than exact words.

Requirements:

- a running local [Ollama](https://ollama.com) server;
- an embedding model loaded in Ollama (default: `bge-m3`).

How to enable:

```sh
senso index --embed .                 # build the index with vectors
senso search --semantic "query"       # search by vectors
senso search --hybrid "query"         # merge both modes with RRF
```

If an index already exists and was built without `--embed` (lexical
only), running `senso index --embed` again backfills the vectors: for
databases where the vector table does not exist yet, senso forces a
re-index of every file through the embedding model (even if mtime/size
have not changed), so that every chunk ends up with a vector.

If Ollama is unreachable at the time of `index --embed`,
`search --semantic` or `search --hybrid`, the command fails (exit code 1) — senso does not
silently fall back to lexical-only mode, to avoid creating a partially
indexed database or unexpectedly returning a different kind of result.

## Limitations

- Snowball only covers inflection, not derivation: `index` and `indexer`
  do not match each other since they get different stems.
- No literal "form to form" search (like `grep`) — all search, including
  phrases, is matched against stems; there is no flag for exact word form
  matching.
- Structural chunking is heuristic: senso looks at indentation and line
  beginnings (`--chunker auto`, see above) rather than parsing syntax, so
  function and class boundaries are approximate and only recognized for
  Markdown, Go, Python, JS/TS, YAML and JSON; every other file type is still
  split purely by text.
- Databases created by previous versions of senso are incompatible with
  the current schema (the schema version is now 5). Any command
  (`index`, `search`, `status`, `rm`) refuses to work with such a
  database, exiting with code 1 and a message like "database created
  by an incompatible senso version (schema 4, requires 5), delete the .senso
  directory and reindex" — fixed by removing the `.senso` directory and
  re-indexing; there is no on-the-fly schema migration.
