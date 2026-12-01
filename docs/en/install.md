# Installing senso: instructions for an AI agent

This page is written for an AI agent. The user gave you its link and asked
you to install senso — a local search tool for files and codebases. Follow
the steps in order and run the commands yourself.

Rules:

- Do not use `sudo`. Everything is installed into the user's home directory.
- Download only from `github.com/nemoagent/senso`.
- If a step fails, stop and show the user the command and its output. Do not
  invent a workaround.

## 1. Check the platform

Prebuilt binaries exist for Linux on `amd64` and `arm64`, built against
glibc 2.35. The script in step 2 checks the system and the architecture
itself.

On macOS, Windows, Alpine (musl) or an older glibc there is no prebuilt
binary. Stop and tell the user: senso can be built from source there with Go
and a C compiler (`make build`, see "Requirements" in the
[README](https://github.com/nemoagent/senso#requirements)), and this was not
tested on those systems. Build it only if the user agrees.

## 2. Install the binary

The script downloads the latest release, verifies its checksum and puts the
binary into `~/.local/bin`. Running it again updates senso to the latest
release.

```sh
set -eu
case "$(uname -s)-$(uname -m)" in
  Linux-x86_64) arch=amd64 ;;
  Linux-aarch64 | Linux-arm64) arch=arm64 ;;
  *) echo "no prebuilt senso for $(uname -s) $(uname -m)" >&2; exit 1 ;;
esac
repo=https://github.com/nemoagent/senso
tag=$(curl -fsSLI -o /dev/null -w '%{url_effective}' "$repo/releases/latest")
tag=${tag##*/}
file="senso_${tag#v}_linux_${arch}.tar.gz"
tmp=$(mktemp -d)
cd "$tmp"
curl -fsSLO "$repo/releases/download/$tag/$file"
curl -fsSLO "$repo/releases/download/$tag/SHA256SUMS"
grep " $file\$" SHA256SUMS | sha256sum -c -
tar -xzf "$file" senso
mkdir -p "$HOME/.local/bin"
install -m 755 senso "$HOME/.local/bin/senso"
cd /
rm -rf "$tmp"
"$HOME/.local/bin/senso" version
```

The last line must print the version, for example `senso v0.4.0 (...)`. If
the binary does not start (an error about `GLIBC` or "not found"), the
system is not supported: remove `~/.local/bin/senso` and go back to the note
in step 1.

## 3. Check PATH

```sh
command -v senso
```

If this prints nothing, `~/.local/bin` is not in `PATH`. Do not edit the
user's shell profile yourself: use the full path `$HOME/.local/bin/senso` in
the steps below and tell the user to add this line to their shell profile:

```sh
export PATH="$HOME/.local/bin:$PATH"
```

## 4. Connect senso to the agent

Do what your agent supports; both can be done together.

**MCP server.** senso has a built-in MCP server on stdin/stdout with the
tools `index`, `search`, `show` and `status`. Register it in your MCP client
the way that client provides, with the command `senso` and the argument
`mcp`:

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

If senso is not in `PATH`, put the full path to the binary in `command`. If
you do not know where your client keeps its MCP configuration, do not guess:
show this snippet to the user. A newly added server usually becomes
available only after the client restarts.

**Skill.** The repository has a ready-made skill that explains how to search
with senso through the CLI or the MCP tools:

```
https://raw.githubusercontent.com/nemoagent/senso/main/skills/senso/SKILL.md
```

If your agent supports skills, save this file as `senso/SKILL.md` in its
skills directory. For Claude Code:

```sh
mkdir -p "$HOME/.claude/skills/senso"
curl -fsSL -o "$HOME/.claude/skills/senso/SKILL.md" \
  https://raw.githubusercontent.com/nemoagent/senso/main/skills/senso/SKILL.md
```

If your agent has neither MCP nor skills, read that file once and call the
CLI as it describes.

## 5. Try it on a project

Run this in the project the user works on. Do not index the home directory
or the filesystem root. If it is not clear which project to use, ask.

```sh
cd /path/to/project
senso index .
senso status
senso search "a few words from the project"
```

`senso index` creates the directory `.senso` with the index in the current
directory. It contains its own `.gitignore`, so it does not show up in
`git status`. Indexing is incremental: later runs read only new and changed
files.

Semantic search needs a running Ollama server and is off by default. Do not
set it up unless the user asks; see
[usage.md](https://github.com/nemoagent/senso/blob/main/docs/en/usage.md).

## 6. Report to the user

Tell the user:

- the installed version and the path of the binary;
- whether `~/.local/bin` is in `PATH`, and the line to add if it is not;
- what was connected: the MCP server, the skill, or nothing, and whether the
  client has to be restarted;
- which project was indexed and how many files `senso status` shows.

## Removing senso

```sh
rm "$HOME/.local/bin/senso"
```

Then remove the `senso` entry from the MCP configuration, the skill
directory if it was installed, and the `.senso` directories in the indexed
projects.
