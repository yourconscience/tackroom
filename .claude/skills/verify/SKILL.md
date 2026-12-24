---
name: verify
description: Check a change to the tackroom CLI by building it, running setup and sync in a temporary home, loading the result in the real agents and trying to break it. Use before committing any change to what tackroom reads, writes or prints, but not for docs or tests alone.
---

# Verify tackroom

Run everything from the repository root. Every `tackroom`, `claude` or `codex` command goes through `t`, which hides your real home and environment, so nothing touches your live setup.

The change is your uncommitted work or `git diff origin/main...HEAD`. If both are empty, check `git show HEAD`.

## 1. Build and set up a temporary home

```bash
T="$(mktemp -d "${TMPDIR:-/tmp}/tackroom verify.XXXXXX")"   # the space is deliberate
cat > "$T/env.sh" <<EOF
T="$T"
t() { env -i HOME="\$T" PATH="\$T:\$PATH" TERM=dumb USER="\$USER" TMPDIR="\${TMPDIR:-/tmp}" "\$@"; }
EOF
. "$T/env.sh"; echo ". '$T/env.sh'"   # if each command gets a new shell, start it with this line
go build -o "$T/tackroom" ./cmd/tackroom

mkdir -p "$T/.claude/skills/hello"
printf '{\n  "model": "opus"\n}\n' > "$T/.claude/settings.json"
printf -- '---\nname: hello\ndescription: Say hello.\n---\n\nSay hello.\n' > "$T/.claude/skills/hello/SKILL.md"

t tackroom setup --agents claude,codex --no-cron --dry-run   # writes nothing
t tackroom setup --agents claude,codex --no-cron             # imports hello, says "Everything is synced."
t tackroom setup --agents claude,codex --no-cron             # "Already set up; everything is synced."
```

Always pass `--no-cron`: without it setup installs a launchd or cron job on the real machine. Pick the agents your change touches; use at least two if it touches shared code, and include agents that share files, such as `gemini` and `agy`. Keys are in `docs/harnesses.md`.

## 2. Sync something real and load it

```bash
echo 'Be brief.' > "$T/.agents/AGENTS.md"
t tackroom mcp add probe --command /bin/cat
t tackroom sync --dry-run
t tackroom sync
t tackroom status --exit-code                     # exit 0
t tackroom doctor                                 # exit 0; a warning alone exits 1
t claude mcp list                                 # lists probe; ignore its health, cat is not an MCP server
t codex mcp list                                  # lists probe
cat "$T/.claude/settings.json"                    # "model" is still there
```

`agy mcp list` and `agy plugin list` do the same for Antigravity. If an agent is not installed or has no command for a surface, read the file tackroom wrote and say so. For a hook, plugin or settings change, add one to `$T/.agents/tackroom.yaml` and check it the same way; the YAML is in `docs/hooks.md`, `docs/plugins.md` and `docs/setup.md`.

## 3. Try to break it

Go after what your change touches, then run these:

- **A user's own file in the way.** Replace the link `$T/.claude/skills/hello` with a real folder holding different text. `sync` exits 1 and leaves it alone. `sync --replace-conflicts` backs it up and links. `restore latest` brings the text back. Wait a second, then run `sync --replace-conflicts` again so the later checks start clean.
- **A native config that does not parse.** Write `{ "model": ` to `$T/.claude/settings.json`. `sync` exits 1, leaves that file as it is and still syncs codex.
- **A broken `tackroom.yaml`.** `sync` and `config validate` exit 1 and name the line; nothing is written.
- **The same command twice.** The second `sync` reports `changes  none`.
- **Something removed.** `tackroom mcp remove probe`, then `sync`: only that entry goes, the user's own keys stay. A hook goes when you set `enabled: false` and sync; deleting its entry first leaves it behind as unmanaged.

For a change to the web view, run `t tackroom view --foreground --no-open --addr 127.0.0.1:18765`, open the URL it prints and use the part you changed. Stop it when done.

## 4. Report

Remove the temporary home with `rm -rf "$T"`. Say which commands you ran and what they showed, and put that in the pull request. If it did not build or a step failed, give the error. If you skipped a step, say which and why.
