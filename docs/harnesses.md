# Harnesses

tackroom writes your setup into coding agents, called harnesses, each in its own native format. This page is the capability matrix: what each harness gets today, the key that names it in `tackroom.yaml`, and where its files land. Look here before you rely on a surface in one harness.

```bash
tackroom status                       # per harness: synced, drifted, or not detected
tackroom sync --agents codex,gemini   # limit a run to some harnesses, by key
```

## Capability matrix

| Harness | Skills | Roles | MCP | Hooks | Plugins | Root file | Settings |
|---|---|---|---|---|---|---|---|
| Claude Code | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| Codex | ✓ | ✓ | ✓ | ✓ | ~ | ✓ | ✓ |
| Factory Droid | ✓ | ✓ | ~ | ✓ | - | ✓ | - |
| OMP | ✓ | ✓ | ~ | ~ | - | ✓ | ✓ |
| OpenCode | ✓ | ✓ | ~ | - | - | - | - |
| Pi | ✓ | ~ | ✓ | ~ | - | ✓ | ✓ |
| Qwen Code | ✓ | ✓ | ~ | ✓ | - | ✓ | - |
| Cursor | ✓ | ✓ | ✓ | ✓ | - | - | - |
| Devin | ✓ | - | ✓ | - | - | ✓ | - |
| Gemini CLI | ✓ | ✓ | ✓ | ✓ | - | ✓ | - |
| GitHub Copilot CLI | ✓ | ✓ | ~ | ✓ | - | ✓ | - |
| Grok Build | ✓ | ✓ | ✓ | ✓ | - | ✓ | - |
| DeepSeek Harness | ✓ | - | ~ | - | - | ✓ | - |
| Antigravity | ✓ | ✓ | ~ | ✓ | ~ | ✓ | ✓ |
| Kimi Code | ✓ | ✓ | ~ | ✓ | - | - | - |
| Ouroboros | ✓ | ~ | ~ | - | - | - | - |
| Amp | ✓ | - | ~ | - | - | ✓ | - |

`✓` full, `~` partial, `-` none. A cell claims only what the adapter writes today; tackroom does not invent files a harness cannot read.

What each `~` means:

- **Roles, Pi.** The files are written to `~/.pi/agent/agents/`, but Pi uses them only with the `pi-subagents` package. Declare it under `packages:` (see [Pi](#pi)).
- **MCP.** Stdio servers only. Remote servers (`mcp add --url`) reach the seven harnesses marked `✓`: Claude Code, Codex, Pi, Cursor, Devin, Gemini CLI and Grok Build. See [mcp.md](mcp.md).
- **Hooks, OMP and Pi.** Only `SessionStart` and `SessionEnd` map. Other events are reported as unsupported. See [hooks.md](hooks.md#which-harnesses-run-hooks).
- **Plugins, Codex.** Only agent-plugins-spec sources with `mcp: true`, installed through `codex plugin add` ([plugins.md](plugins.md#codex-plugins)). Codex has no plugin layout for your own plugins in the config root.
- **Plugins, Antigravity.** Only external sources with `plugin: true`, installed through `agy plugin install` ([plugins.md](plugins.md#install-a-plugin-from-github)). Antigravity has no plugin layout for your own plugins in the config root.

What the Plugins and Settings columns mean:

- **Plugins** is `✓` where tackroom registers a harness's own plugin format, which is Claude Code ([plugins.md](plugins.md)). Claude Code also installs plugins from GitHub, external sources with `plugin: true`, by running [`claude plugin`](https://code.claude.com/docs/en/plugins-reference), tested with Claude Code 2.1.347 ([plugins.md](plugins.md#install-a-plugin-from-github)). Codex is `~`: tackroom installs agent-plugins-spec sources with `mcp: true` as native plugins by running `codex plugin`, tested with codex-cli 0.159.2. Antigravity is `~`: tackroom installs sources with `plugin: true` by running `agy plugin`, tested with agy 1.5.30.
- **Plugins elsewhere.** In every other harness, skills and, with `mcp: true`, MCP servers from an agent-plugins-spec source arrive through the Skills and MCP columns, and so do the skills of a source with `plugin: true`.
- **Settings** means a `settings:` block under the agent entry is written into the harness's own settings file ([setup.md](setup.md#per-harness-settings)). Supported: Claude Code, Codex, Pi, OMP and Antigravity; the files are in the table below. Other harnesses report `settings unsupported` and ignore the block.

## Config keys and detection

The key is what you write in `tackroom.yaml`, in `--agents`, and in the `agents:` list of an MCP server or hook. A harness is detected by its executable on `PATH`; one that is not found is skipped and reported as not detected. The skill root is where `sync` links skills when the harness does not read `~/.agents/skills` itself.

| Harness | Key | Executable | Skill root |
|---|---|---|---|
| Claude Code | `claude` | `claude` | `~/.claude/skills` |
| Codex | `codex` | `codex` | `~/.codex/skills` |
| Factory Droid | `droid` | `droid` | `~/.factory/skills` |
| OMP | `omp` | `omp` | `~/.omp/agent/skills` |
| OpenCode | `opencode` | `opencode` | `~/.config/opencode/skills` |
| Pi | `pi` | `pi` | `~/.pi/agent/skills` |
| Qwen Code | `qwen-code` | `qwen` | `~/.qwen/skills` |
| Cursor | `cursor` | `cursor-agent` | `~/.cursor/skills` |
| Devin | `devin` | `devin` | `~/.config/devin/skills` |
| Gemini CLI | `gemini` | `gemini` | `~/.gemini/skills` |
| GitHub Copilot CLI | `copilot` | `copilot` | `~/.copilot/skills` |
| Grok Build | `grok` | `grok` | `~/.grok/skills` |
| DeepSeek Harness | `dsh` | `dsh` | `~/.dsh/skills` |
| Antigravity | `agy` | `agy` | `~/.gemini/config/skills` |
| Kimi Code | `kimi` | `kimi` | `~/.kimi-code/skills` |
| Ouroboros | `ouroboros` | its `settings.json` | My folder in its settings |
| Amp | `amp` | `amp` | `~/.agents/skills` |

- `setup` detects every harness above except Amp; add that with `--agents amp`. Ouroboros has no CLI, so it counts as detected when its `settings.json` exists.
- Pi and OMP are separate harnesses: `pi` is not counted as detected when its `--version` output starts with `omp/`.
- Claude Code is `claude`. The former key `claude-code` is still accepted and read as `claude`. A tackroom older than 1.2.0 does not know `claude`, so upgrade every machine that shares the config ([release notes](upgrading.md#the-claude-key)).
- Qwen Code is `qwen-code`. `qwen`, the name of its executable, is accepted too and read as `qwen-code`, in the config, in `--agents` and in an `agents:` list ([release notes](upgrading.md#to-301)).

## Where each surface lands

Roles follow each harness's `agent_root`; the paths are in [roles.md](roles.md#where-each-harness-gets-its-role). Skills are linked into the skill root above. The other surfaces:

| Harness | MCP servers | Hooks | Root file | Settings |
|---|---|---|---|---|
| Claude Code | `~/.claude.json` | `~/.claude/settings.json` | `~/.claude/CLAUDE.md` | `~/.claude/settings.json` |
| Codex | `~/.codex/config.toml` | `~/.codex/hooks.json` | `~/.codex/AGENTS.md` | `~/.codex/config.toml` |
| Factory Droid | `~/.factory/mcp.json` | `~/.factory/hooks.json` | `~/.factory/AGENTS.md` | none |
| OMP | `~/.omp/agent/mcp.json` | `~/.omp/agent/hooks/post/tackroom-<name>.ts` | `~/.omp/agent/AGENTS.md` | `~/.omp/agent/config.yml` |
| OpenCode | `~/.config/opencode/opencode.json` | none | none | none |
| Pi | `~/.pi/agent/mcp.json` | `~/.pi/agent/extensions/tackroom-<name>.ts` | `~/.pi/agent/AGENTS.md` | `~/.pi/agent/settings.json` |
| Qwen Code | `~/.qwen/settings.json` | `~/.qwen/settings.json` | `~/.qwen/QWEN.md` | none |
| Cursor | `~/.cursor/mcp.json` | `~/.cursor/hooks.json` | none | none |
| Devin | `~/.config/devin/mcp_config.json` | none | `~/.config/devin/AGENTS.md` | none |
| Gemini CLI | `~/.gemini/settings.json` | `~/.gemini/settings.json` | `~/.gemini/GEMINI.md` | none |
| GitHub Copilot CLI | `~/.copilot/mcp-config.json` | `~/.copilot/hooks/tackroom.json` | `~/.copilot/copilot-instructions.md` | none |
| Grok Build | `~/.grok/config.toml` | `~/.grok/hooks/tackroom.json` | `~/.grok/AGENTS.md` | none |
| DeepSeek Harness | `~/.dsh/cordis.patch.yml` | none | `~/.dsh/AGENTS.md` | none |
| Antigravity | `~/.gemini/config/mcp_config.json` | `~/.gemini/config/hooks.json` | `~/.gemini/GEMINI.md` | `~/.gemini/antigravity-cli/settings.json` |
| Kimi Code | `~/.kimi-code/mcp.json` | `~/.kimi-code/config.toml` | none | none |
| Ouroboros | `MCP_SERVERS` in `~/Ouroboros/data/settings.json` | none | none | none |
| Amp | `~/.config/amp/settings.json` | none | `~/.config/amp/AGENTS.md` | none |

Some folders move with an environment variable: `$COPILOT_HOME`, `$GROK_HOME`, `$DSH_HOME` and `$KIMI_CODE_HOME` replace the folder of their harness, `$OUROBOROS_APP_ROOT` replaces `~/Ouroboros`, and `$XDG_CONFIG_HOME/opencode` replaces `~/.config/opencode`.

An agent entry can move a folder too, with `config_dir`: see [Two accounts of one harness](#two-accounts-of-one-harness).

The root files are links to `~/.agents/AGENTS.md`, or generated files when you list extra `instructions:` ([setup.md](setup.md#share-your-root-instructions)). Where the table says none, nothing is written for that surface.

## Two accounts of one harness

Claude Code keeps an account per config folder: `CLAUDE_CONFIG_DIR=~/.claude-work claude` signs in separately from `claude` ([Claude Code docs](https://code.claude.com/docs/en/env-vars)). To sync your setup into that folder as well, add a second entry with a name of its own, the `harness` it runs and its `config_dir`:

```yaml
agents:
  - name: claude
    enabled: true
    skill_root: ~/.claude/skills
    agent_root: ~/.claude/agents
    detect: claude
  - name: claude-work
    enabled: true
    harness: claude
    config_dir: ~/.claude-work
    detect: claude
```

`sync` then writes skills, roles, hooks, settings, plugins, `CLAUDE.md` and MCP servers into `~/.claude-work`. The MCP file is `~/.claude-work/.claude.json`, where Claude Code looks for it once `CLAUDE_CONFIG_DIR` is set. `skill_root` and `agent_root` follow `config_dir` too, also when the entry still has the harness's usual ones.

- **Each entry is its own target.** An MCP server or hook with `agents: [claude]` does not reach `claude-work`; add the name, or leave `agents` out to reach every harness. `exclude_agents`, `--agents` and `settings:` also go by entry name.
- **Start it with the variable.** tackroom writes the folder but starts nothing, so use an alias: `alias claude-work='CLAUDE_CONFIG_DIR=~/.claude-work claude'`.
- **Home folder sessions.** Claude Code reads `.claude/` in the folder it starts in as project settings, so a `claude-work` session started in your home folder also picks up `~/.claude/settings.json`.
- **Shared configs.** Put the entry in `tackroom.yaml` when its MCP servers and hooks are there. On a machine that has one account, turn it off in `tackroom.local.yaml` with `{name: claude-work, enabled: false, config_dir: ~/.claude-work}`. Upgrade every machine first: a tackroom that does not know `config_dir` stops on an entry without `skill_root`.
- **One folder per entry.** Two entries that would write to the same folder are an error, and so are two sources that give two Claude Code entries a plugin of the same name.

`config_dir` works for the harnesses that read a variable for their folder:

| Key | Start the harness with |
|---|---|
| `claude` | `CLAUDE_CONFIG_DIR` |
| `codex` | `CODEX_HOME` |
| `pi` | `PI_CODING_AGENT_DIR` |
| `copilot` | `COPILOT_HOME` |
| `grok` | `GROK_HOME` |
| `dsh` | `DSH_HOME` |
| `kimi` | `KIMI_CODE_HOME` |
| `ouroboros` | `OUROBOROS_APP_ROOT` |

For the others it is refused, because the harness would never read the moved files. It also works without a second entry: `config_dir` on `name: codex` moves that one. Native Codex plugins go only to the entry named `codex`; another Codex entry gets the same skills as links and stdio MCP servers as entries.

## Notes per harness

### Skills

OpenCode, Cursor, Devin, Gemini CLI, GitHub Copilot CLI, Grok Build, Kimi Code and DeepSeek Harness read `~/.agents/skills` themselves. tackroom mirrors skills into their own skill root only when your config root is not `~/.agents`.

Qwen Code and Amp are config-driven: `setup` adds the skills folder to `skills.directories` in `~/.qwen/settings.json` and to `amp.skills.path` in Amp's settings, so no mirror is needed. More in [skills.md](skills.md#write-your-own).

### Pi

Pi 1.0 and later read MCP servers from `~/.pi/agent/mcp.json`; an older Pi needs `pi-mcp-adapter`. tackroom does not install Pi itself. A Pi entry can declare a pinned `packages` list; `sync` writes it into `~/.pi/agent/settings.json` as a whole and Pi installs missing packages on its next start. Leave `packages` out to keep Pi's own list untouched.

```yaml
agents:
  - name: pi
    enabled: true
    detect: pi
    skill_root: ~/.pi/agent/skills
    agent_root: ~/.pi/agent/agents
    packages:
      - npm:pi-subagents@<exact-version>
```

An exact npm version in `packages` is in cooldown until it is 72 hours old ([skills.md](skills.md#the-72-hour-cooldown)).

### Grok Build and Cursor

Grok Build also reads Claude Code's skills, roles, hooks and MCP servers and drops duplicates by name. If Cursor's third-party configs setting is on, Cursor also runs Claude Code's hooks, so a hook synced to both runs twice there.

### DeepSeek Harness

MCP servers are written as `tackroom-mcp-<name>` rows in `~/.dsh/cordis.patch.yml`, a file every `dsh` profile applies. tackroom renders no roles or hooks for it. Its root file links to `~/.dsh/AGENTS.md`.

### Antigravity

Skills go to `~/.gemini/config/skills`, roles to `~/.gemini/config/agents/<name>.md`, MCP servers to `~/.gemini/config/mcp_config.json`, hooks to `~/.gemini/config/hooks.json`, and CLI `settings:` to `~/.gemini/antigravity-cli/settings.json`. Both Antigravity App (2.0) and Antigravity CLI (`agy`) read `~/.gemini/config/`, while Gemini CLI reads none of those files. Only stdio MCP servers are written, and hooks cover `SessionStart`, `Stop`, `PreInvocation`, `PostInvocation`, `PreToolUse` and `PostToolUse`. It shares `~/.gemini/GEMINI.md` with Gemini CLI.

`tackroom doctor` runs three Antigravity checks: duplicate skills across the global roots `agy` loads (`~/.gemini/config/skills`, `~/.gemini/antigravity-cli/skills`, `~/.gemini/skills`), legacy Gemini CLI role files in `~/.gemini/agents` (whose Gemini tool names do not match Antigravity), and the 24 KB rule limit on `~/.gemini/GEMINI.md`.

An external source with `plugin: true` is installed with `agy plugin install` into `~/.gemini/config/plugins/<plugin>`, subagents included, and gets no skill links here ([plugins.md](plugins.md#install-a-plugin-from-github)).

If you use Claude Code and Antigravity side by side, prefer `tackroom sync` over Antigravity's one-shot `/migrate-agent-settings` plugin import: `tackroom` keeps skills, tool-mapped subagents, MCP servers, hooks and CLI settings live-synced from `~/.agents` without duplicating them into a static snapshot plugin.

A config written before tackroom 3.4 keeps `skill_root: ~/.gemini/antigravity-cli/skills` for `agy` and has no `agent_root`, so it gets no roles. Run `tackroom setup` again to add `agent_root: ~/.gemini/config/agents`, or add the line yourself; `setup` leaves the `skill_root` you have.

### Devin

Devin means Devin CLI and the Devin Local agent in Devin Desktop (formerly Windsurf), which share one configuration in `~/.config/devin`. It is detected by `devin` on `PATH`, so Devin Desktop without the CLI installed is not detected.

The adapter was checked against Devin CLI 3000.12.57 with `devin skills`, `devin mcp`, `devin rules` and `devin doctor`, without signing in. Nothing here was checked in a model session or in Devin Desktop.

- **Skills.** Devin reads `~/.agents/skills` itself. tackroom mirrors skills into `~/.config/devin/skills` only when your config root is not `~/.agents`.
- **MCP.** Stdio and remote servers go to `mcpServers` in `~/.config/devin/mcp_config.json`. A remote server gets `url` and `headers` and no `transport`, so Devin tries Streamable HTTP first and falls back to SSE. Devin fills in a `${NAME}` in a header from its environment, as it does `${env:NAME}`. Whether it does the same in a stdio server's `env` is not verified.
- **Root file.** `~/.config/devin/AGENTS.md`, the global rules file Devin documents.
- **Roles.** Not rendered, but Devin loads them itself when your config root is `~/.agents`: it reads `~/.agents/agents/*.md` as custom subagents, beside the `~/.config/devin/agents/` its docs name. With the config root elsewhere, Devin gets no roles.
  - `devin doctor` lists them and warns that it ignores the `color` key.
  - A role's `tools` reach Devin as written, with Claude Code's names. Devin's docs list `read`, `edit`, `grep`, `glob` and `exec` for that field, and whether Devin matches `Read` or `Bash` to them was not checked, so do not rely on a role's tool limits in Devin.
- **Hooks.** Not written. By default Devin loads Claude Code's hooks from `~/.claude/settings.json` (setting `read_config_from.claude`), so a second copy written by tackroom would run each hook twice on a machine that has both.

By default Devin also imports Claude Code's rules and MCP servers: it reads `~/.claude/CLAUDE.md` as a global rule and the servers in `~/.claude.json`. A server with the same name as one in `~/.config/devin/mcp_config.json` is listed once, from Devin's own file.

What happens to the root file depends on your config:

- Without an `instructions:` list, both files are links to the same `AGENTS.md`: Devin loads it once, and `devin rules list` reports `~/.claude/CLAUDE.md` as a conflict.
- With an `instructions:` list, `~/.claude/CLAUDE.md` is a generated file of `@path` import lines, and Devin loads it as a second rule next to its own generated copy.

To turn the import off, set this in `~/.config/devin/config.json`:

```json
{
  "read_config_from": {
    "claude": false
  }
}
```

That also stops Devin loading Claude Code's hooks, so Devin then runs none of your tackroom hooks. On a machine with Codex, Devin also reads `~/.codex/skills`, where tackroom links your skills for Codex. A skill that reaches Devin from both folders is listed once.

### Kimi Code

Kimi Code reads `~/.agents/skills` and `~/.agents/AGENTS.md` itself, so no root file is written for it and files listed under `instructions:` do not reach it. MCP servers go to `~/.kimi-code/mcp.json` and hooks to `[[hooks]]` tables in `~/.kimi-code/config.toml`.

### Ouroboros

Ouroboros keeps everything in one file, `~/Ouroboros/data/settings.json`, which the running app also writes. tackroom edits it only under Ouroboros's own `settings.json.lock`, replaces it atomically, and rewrites only the keys it changes. It refuses to write when the file is missing or is not valid JSON.

- Skills: Ouroboros reads them from My folder (`OUROBOROS_SKILLS_REPO_PATH`). tackroom sets it to your config root only when it is empty; a folder you chose is reported, never replaced. New skills there still wait for your review in Ouroboros.
- MCP: stdio servers become enabled rows of `MCP_SERVERS`. Servers with `${VAR}` env values are skipped, because Ouroboros takes literal values only, and a row bound to an Ouroboros skill is never taken over.
- Roles: each engine your roles need becomes one `agent_session` row of `OUROBOROS_SUBAGENTS` with an id starting `tackroom.`; roles that share an engine share the row, and a role whose engine one of your own rows already runs adds nothing. Its `access` follows the role's tools (no tool list is `full`, a shell or file edits are `workspace_write`, the rest `readonly`). Ouroboros rows carry no instructions, so only each role's description reaches it. Rows tackroom did not write are never changed, and your switch and review mark on a `tackroom.` row are kept. A role model of `haiku`, `sonnet` or `opus` runs on `claude`; name any other route with `ouroboros.route: harness=model`.
- Owner rules and skill trust feed every Safety check and skill install, so sync never writes them. `tackroom sync --ouroboros-rules` shows the change to `OUROBOROS_SAFETY_OWNER_RULES` (from your config root's `AGENTS.md`) and to trusting My folder when it is the config root, and writes them only with `--yes`.

### Amp

Amp gets skills, stdio MCP servers and a root file. tackroom writes no roles or hooks for it. A `.amp/settings.json` in your config root takes precedence over `~/.config/amp/settings.json` when it exists, and `settings.jsonc` is used when that is the file you have.
