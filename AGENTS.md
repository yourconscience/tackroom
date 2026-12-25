# Project scope

This repository is the public `tackroom` CLI distribution. It must not contain a maintainer's personal skills, hooks, MCP servers, secrets, memory data, or machine-specific configuration.

The CLI manages a separate user-owned configuration root:

1. `--config /path/to/tackroom.yaml`, when supplied.
2. `$TACKROOM_HOME/tackroom.yaml`, when set.
3. `~/.agents/tackroom.yaml` otherwise.

Never restore project-directory config discovery or make the public checkout the user's canonical configuration.

# Architecture invariants

- tackroom syncs exactly five surfaces: skills, MCP servers, hooks, agent roles, and plugins. Alongside the five surfaces, tackroom also manages root instruction files, Pi packages and the settings keys a user declares per harness.
- Plugins follow the agent-plugins-spec v1.0.0 format. For harnesses with native plugin systems (Codex), tackroom projects spec-format plugins into the native format. Claude Code plugins stay in Claude's native layout: the config root's `.claude-plugin/marketplace.json` is registered as a directory marketplace and its relative-path plugins are enabled in `~/.claude/settings.json`. An external source with `plugin: true` is installed natively in Claude Code and Antigravity from its pinned checkout through `claude plugin` and `agy plugin`.
- `setup` owns first-run scaffolding, harness detection, optional copy/convert import, and the first sync. There is no separate `init` command.
- tackroom runs no memory system. A memory file reaches harnesses only as a file listed under `instructions:`; capture tools stay separate and are registered as ordinary hooks.
- Native import is copy-only. Never move or delete the source content.
- Existing unrelated native harness configuration must remain untouched.
- External Git skills are commit-pinned in `tackroom.lock`; materialized files remain owned by that lock entry.
- Harness paths are declared once, in `internal/app/harness_paths.go`. Adapters read them from there, so `config_dir` in an agent entry moves all of them.
- Harness adapters must represent verified native capabilities. Do not invent unsupported MCP, hook, role, or skill surfaces.

# Public starter inventory

The distribution intentionally contains:

- `skills/tackroom/`
- `starter.gitignore` (written as the config root's `.gitignore`)
- `agents/architect.md`
- `agents/builder.md`
- `agents/general.md`
- `agents/researcher.md`
- `agents/reviewer.md`
- `agents/tester.md`

New starter content requires an explicit product decision and an inventory test update.

# Development

- Go version and module layout are declared by `go.mod`.
- Install the development CLI with `go install ./cmd/tackroom`.
- `go test ./e2e` runs the checks: they build the CLI, run it in a temporary home and look at the files, output and exit codes it leaves, and at what Claude Code, Codex, Gemini CLI and OpenCode list where they are installed. Use `-run` while iterating; run `go test ./...` before submission.
- `go test ./e2e -update` rewrites `e2e/testdata`, which holds everything a setup writes for each harness. Review that diff like code.
- Keep tests isolated with temporary homes and paths. Tests must never mutate live harness configuration.
- Prefer surgical changes and existing adapters over parallel implementations.
- Do not add new unit tests. Cover a change in behavior with a check in `e2e`. The two unit tests left in `internal/app` say why no check can replace them.

# Documentation

Keep `README.md`, `skills/tackroom/SKILL.md`, CLI help, the public template, and release-site copy consistent. Examples must use conventional paths or environment variables, not one maintainer's filesystem.

# Git and review

- Preserve unrelated worktree changes.
- Use short, single-line commit messages without bot attribution trailers.
- Do not commit secrets, local overlays, external caches, generated memory, or native harness state.
- Pull requests must pass the full repository suite before merge.
- Follow `CONTRIBUTING.md` and the pull request template when opening a pull request.
