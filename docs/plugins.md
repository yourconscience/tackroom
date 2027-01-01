# Plugins

tackroom handles three kinds of plugin: Claude Code plugins, which keep their native layout and load in place from your config root; agent-plugins-spec sources, whose skills and MCP servers sync like any other source's or reach Codex as a native plugin; and plugins on GitHub that Claude Code and Antigravity install natively from a pinned external source. Its own sync and jobs panel ships as a Claude Code plugin, a Pi package and a bb plugin. Use this page to add any of them, or to get that panel.

```bash
tackroom sync        # registers the marketplace and enables its plugins
tackroom status      # the plugins column counts what is enabled
```

## Add your own Claude Code plugins

A Claude Code plugin carries what the other surfaces cannot: mods, workflows, monitors, output styles, LSP servers and `bin/` tools. Put each plugin in its native layout under the config root and list it in `.claude-plugin/marketplace.json` there:

```json
{
  "name": "my-agents",
  "owner": { "name": "you" },
  "plugins": [{ "name": "my-mods", "source": "./plugins/my-mods" }]
}
```

`sync` writes two things into `~/.claude/settings.json`:

- it registers the config root under `extraKnownMarketplaces` as a `directory` source;
- it sets `enabledPlugins["<plugin>@<marketplace>"]` to `true` for each relative-path entry.

Claude Code reads a directory marketplace in place, so there is no install step and no plugin cache. Edit a plugin, run `/reload-plugins`, and the change is live.

What `sync` leaves alone or cleans up:

- A plugin you turn off in `/plugin` stays off, also across a marketplace rename.
- An entry with `defaultEnabled: false`, in the marketplace or in the plugin's own `.claude-plugin/plugin.json`, is left for you to enable. `status` lists it as `plugins off`.
- An entry whose `source` is the config root itself (`"."`) or lives elsewhere, such as a GitHub repo, is skipped. To install a plugin from GitHub, declare it as an external source with `plugin: true` ([below](#install-a-plugin-from-github)).
- A bare plugin name resolves under `metadata.pluginRoot`.
- Enable keys for plugins the marketplace no longer lists are removed, and deleting the marketplace file removes the registration.
- A marketplace name already registered with another source, or a malformed `marketplace.json` or settings key, is reported as a conflict and nothing is written.

`tackroom doctor` runs `claude plugin validate` on the config root when Claude Code is detected, and skips the check when there is no marketplace file.

## Add an agent-plugins-spec source

A source that follows [agent-plugins-spec](https://agent-plugins.org) is added like any external skill source. Its skills reach every harness, and `mcp: true` registers the MCP servers from its `mcp.json`.

```yaml
external_skills:
  - name: acme-tools
    url: https://github.com/acme/agent-skills
    branch: main
    mcp: true                      # register the plugin's MCP servers
    mcp_agents: [claude, codex]    # optional; default: every harness with MCP
    exclude_agents: [claude]       # optional: no skills for these harnesses
```

`tackroom skill sources add acme/agent-skills` writes the pinned entry for you ([skills.md](skills.md#add-an-external-source)). The source needs a `plugin.json` at its root.

The manifest names the schema `https://agent-plugins.org/schemas/1.0.0/plugin.schema.json` and a `name` of lowercase letters, digits, `.` and `-`, at most 64 characters. A missing or invalid manifest means `mcp: true` is ignored with a warning.

In `mcp.json`, tackroom takes stdio servers only:

- `streamable-http` and `sse` servers, and servers with `cwd`, are skipped with a warning.
- A server name matches `[a-z0-9][a-z0-9_-]*`. The command is a bare name or a `./` path inside the plugin.
- `${PLUGIN_ROOT}` and `${PLUGIN_DATA}` expand in `args` and `env`, and both are also set as environment variables. The data folder is `~/.agents/external-data/<source name>`.
- A server with the same name as one in your own `mcp_servers:` is skipped, and so are servers that two plugin sources both declare.

The pin, the 72 hour cooldown and the audit gate apply as for any external source ([skills.md](skills.md#the-72-hour-cooldown)). Servers a plugin adds are written and listed like your own ([mcp.md](mcp.md)).

- The audit names the source `plugin:<name>`.
- It also scans its stdio MCP servers and the raw `mcp.json` (every transport), `plugin.json`, `.codex-plugin/plugin.json` and `hooks/hooks.json`.
- `tackroom.lock` records the plugin name and version.

### Codex plugins

Codex loads a plugin from its own cache, so tackroom drives Codex's CLI (`codex plugin marketplace add`, `codex plugin add`, `codex plugin remove`) instead of writing that cache. A source is installed into Codex as a native plugin when all of these hold:

- Codex is detected and the source sets `mcp: true`.
- The cached source has a valid `plugin.json` at its root.
- Codex is an MCP target (`mcp_agents` is empty or lists `codex`) and `exclude_agents` does not list `codex`.
- The source keeps the default skill layout: no `skills:`, `skill_dir:` or `skill_dirs:`, because a plugin carries all of its `skills/` folder.
- The pin is not in cooldown or blocked.

For such a source Codex gets the skills and every MCP server, `streamable-http` ones included, from the plugin alone. `sync` links no skills and writes no `[mcp_servers]` rows for it into Codex. Other harnesses are unchanged, and a source without `mcp: true` keeps its skill links.

`sync` writes `~/.agents/external/.agents/plugins/marketplace.json`, a generated marketplace named `tackroom` with one entry per plugin, and runs `codex plugin marketplace add ~/.agents/external` once.

It then runs `codex plugin add <name>@tackroom` when the plugin is not installed or Codex's copy differs from the cached source. It never writes Codex's plugin cache and never touches your own `~/.agents/plugins/marketplace.json`.

```bash
tackroom status      # plugins (1)   acme@tackroom
```

- **Turn one off.** Set `enabled = false` under `[plugins."<name>@tackroom"]` in `~/.codex/config.toml`. `sync` leaves it alone and `status` lists it as `plugins off`. Codex then has none of that source's skills or servers. To stop installing it for good, add `codex` to the source's `exclude_agents`, drop `codex` from `mcp_agents`, or set `mcp: false`.
- **Remove one.** Deleting the source, or any setting above, makes the next `sync` run `codex plugin remove`, and `codex plugin marketplace remove tackroom` with the last plugin. The generated `marketplace.json` goes too. Only plugins ending in `@tackroom` are touched; plugins from other marketplaces never are.
- **Uninstalled in Codex.** A plugin you remove with `codex plugin remove` comes back on the next `sync`, because the config declares it. Use `enabled = false` instead.
- **Same plugin name in two sources.** Neither is installed into Codex, with a warning.
- **A `tackroom` marketplace from another source.** Reported as a conflict, and nothing is written for plugins.
- **Failures.** If `codex` is not on `PATH` or a `codex plugin` call fails, `sync` reports an error for the Codex plugin surface; the other surfaces of that sync still apply. `status`, `sync --dry-run`, `doctor` and the views never run `codex`: they read `~/.codex/config.toml`, the generated marketplace and Codex's plugin cache.

`sync` backs up `~/.codex/config.toml` before the first `codex` call of a run, and runs `codex` with `CODEX_HOME` set to `~/.codex`. With a `config_dir` on the `codex` entry, both are in that folder instead. Tested with codex-cli 0.159.2; tackroom does not check the version. Whether a Codex session loads the plugin's skills and tools is Codex's behavior, not checked by `sync`.

## Install a plugin from GitHub

A plugin that ships for several harnesses from its own GitHub repo carries more than skills, such as subagents and commands, and only a native install brings those. Add it as an external source with `plugin: true`, and `sync` installs it as a plugin in Claude Code and Antigravity through their own CLIs ([Claude Code plugins reference](https://code.claude.com/docs/en/plugins-reference), [plugin marketplaces](https://code.claude.com/docs/en/plugin-marketplaces)). Such a source needs no `skills/` folder. [egm](https://github.com/google/elephant-goldfish-model), the Elephant-Goldfish Model, is one; it brings 9 skills and 10 review subagents:

```yaml
external_skills:
  - name: egm
    url: https://github.com/google/elephant-goldfish-model
    branch: main
    plugin: true
```

The source is cloned into `~/.agents/external/<name>`, pinned in `tackroom.lock`, and passes the 72 hour cooldown and the audit gate like any external source ([skills.md](skills.md#the-72-hour-cooldown)). Nothing is installed while the pin is in cooldown or blocked; `tackroom status` shows why. Once it is pinned, and when the source keeps the default skill layout (no `skills:`, `skill_dir:` or `skill_dirs:`, because a plugin carries all of its `skills/` folder), `sync` installs that commit:

- **Claude Code**, when the checkout has `.claude-plugin/plugin.json`. `sync` writes `~/.agents/external/.claude-plugin/marketplace.json`, a directory marketplace named `tackroom-external` with one entry per plugin, runs `claude plugin marketplace add ~/.agents/external` once, then `claude plugin install <name>@tackroom-external`. Claude Code reads the plugin in place from the checkout, so a moved pin (`tackroom skill update egm`) is live in its next session without another install.
- **Antigravity**, when the checkout has a `plugin.json` at its root, in `.antigravity-plugin/` or `.gemini-plugin/`, or a Claude Code `.claude-plugin/plugin.json`, which `agy` converts. `sync` runs `agy plugin install ~/.agents/external/<name>`. Antigravity copies the plugin into `~/.gemini/config/plugins/<plugin>`, so `sync` installs it again when the pin moves. `~/.local/state/tackroom/agy-plugins.json` records the plugins tackroom installed and the commit of each.

Those two harnesses get the source's skills from the plugin, so `sync` links none of them there. Every other harness, Codex included, gets the skills as links, as without `plugin: true`. `exclude_agents` keeps both the plugin and the skills away from a harness, and `mcp: true` still registers the stdio servers of an agent-plugins-spec `mcp.json` as described above.

The audit names the source `plugin:<name>`. Besides the skills it scans what a native plugin loads: `.claude-plugin/`, `agents/`, `commands/`, `hooks/`, `rules/`, `output-styles/`, `bin/`, `.mcp.json` and `.lsp.json`. It does not scan other folders, so read those yourself when the manifest points to one, such as `"commands": "./custom/"`, or a hook runs a script from one. A source pinned before it got `plugin: true` is scanned again, and an unaccepted critical finding keeps the plugin from installing; its skills stay linked.

```bash
tackroom status      # claude: plugins (1) egm@tackroom-external   agy: plugins (1) egm
```

- **Turn one off.** Run `claude plugin disable egm@tackroom-external` or `agy plugin disable egm`. `sync` leaves it alone and `status` lists it as `plugins off`; that harness then has none of the source's skills. To stop installing it, add the harness to `exclude_agents`, or remove `plugin: true`.
- **Remove one.** Deleting the source, removing `plugin: true` or excluding the harness makes the next `sync` run `claude plugin uninstall`, plus `claude plugin marketplace remove tackroom-external` with the last plugin, or `agy plugin uninstall`. Only plugins ending in `@tackroom-external`, and Antigravity plugins in tackroom's record, are touched. A Claude Code removal you decline at the prompt leaves the plugin installed and keeps its marketplace entry.
- **Uninstalled by hand.** A plugin you uninstall comes back on the next `sync`, because the config declares it. Turn it off instead.
- **Already installed.** An Antigravity plugin of the same name that tackroom did not install is a conflict, and `sync` leaves Antigravity alone until you run `agy plugin uninstall <plugin>` or exclude `agy`. A `tackroom-external` marketplace from another source is a conflict in Claude Code.
- **Same plugin name in two sources.** Neither is installed into that harness, with a warning.
- **Failures.** If `claude` or `agy` is not on `PATH` or a call fails, `sync` reports an error for that harness's plugins; the other surfaces of that sync still apply. `status`, `sync --dry-run`, `doctor` and the views never run `claude` or `agy` for these plugins. They read Claude Code's `~/.claude/plugins/known_marketplaces.json`, `installed_plugins.json` and `~/.claude/settings.json`, and Antigravity's `~/.gemini/config/config.json`, `~/.gemini/config/plugins/` and tackroom's record.

`sync` backs up `~/.claude/settings.json` or `~/.gemini/config/config.json` before the first CLI call of a run, and runs the CLI with `HOME` set to the home tackroom manages and without `CLAUDE_CONFIG_DIR`. A Claude Code entry with a [`config_dir`](harnesses.md#two-accounts-of-one-harness) gets its plugins in that folder: there `claude` runs with `CLAUDE_CONFIG_DIR` set to it, and the settings backed up are that folder's. Tested with Claude Code 2.1.347 and agy 1.5.30; tackroom does not check versions.

## tackroom in Claude Code and Pi

The sync status and scheduled jobs from [Crons](crons.md) are also available inside Claude Code and Pi, as a plugin and a package from the [`integrations/claude-code/`](https://github.com/yourconscience/tackroom/tree/main/integrations/claude-code) and [`integrations/pi/`](https://github.com/yourconscience/tackroom/tree/main/integrations/pi) folders of the repository.

```bash
claude plugin install tackroom --marketplace yourconscience/tackroom
pi install git:github.com/yourconscience/tackroom@v3.9.0
```

On a Pi entry with a `packages` list in `tackroom.yaml`, add the `git:` line to that list instead of running `pi install`, because `sync` writes the list as a whole ([harnesses.md](harnesses.md#pi)).

Both run `tackroom` from your `PATH`, show which harnesses are out of sync, list the jobs from `tackroom cron collect`, and act through `tackroom cron run|pause|resume`, the same verbs as the web view and the [Herdr panel](terminals.md#herdr-panel).

### Claude Code

`/tackroom` opens a pane with the sync status, health counts per host, the jobs that need attention and every job per host. A job opens into its details with Run now, Pause, Resume, and Edit and Delete for owned jobs, plus Add cron in the Crons header. The plugin takes two options in `/config`: `tackroom`, the program to run, and `config`, the full path of a config file other than the default.

With tackroom 2.6 or newer the pane also syncs and edits, as the [Herdr panel](terminals.md#herdr-panel) does. With an older tackroom the pane changes nothing but crons and says to update tackroom.

- **Sync.** When something waits, Sync shows the plan first: each change once with the harnesses it touches, and in red what the sync removes or overwrites. It applies that plan alone with `tackroom sync --plan-digest`. When the plan or the config changed since it loaded, nothing is applied, the pane shows the refusal and loads the new plan.
- **Turn on and off.** The Harnesses, MCP servers and Hooks sections open into one row each with Turn off or Turn on, and an MCP server or hook adds or removes one harness, through `tackroom config set`. The change waits until you Sync.
- **Machines.** With more than one machine in `crons.hosts`, a Machines section shows each one's health, summary and the command that fixes it.

### Pi

`/tackroom` lists the jobs with the sync status in the title, with Add cron at the top; picking a job shows its details with Run now, Pause, Resume, and Edit and Delete for owned jobs. Pi uses `tackroom` from the `PATH` and follows `$TACKROOM_HOME`.

## tackroom in bb

[bb](https://getbb.app) can show tackroom as a `Tackroom` page in the main navigation sidebar, from the bb plugin in [`integrations/bb/`](https://github.com/yourconscience/tackroom/tree/main/integrations/bb). It needs tackroom 3.3 or newer, for `tackroom dash --json`. Install it from the release tags, and bb fetches and builds it:

```bash
bb plugin install git:github.com/yourconscience/tackroom@^3.5.0 --subdirectory integrations/bb
bb plugin list       # tackroom@0.1.0  running
```

bb keeps the range and follows tackroom's `vX.Y.Z` tags within it: `bb plugin outdated` lists a newer release and `bb plugin update tackroom` takes it ([bb's plugin guide](https://getbb.app), `bb guide plugins`). To change the plugin, install it from a checkout instead: `npm install`, then `bb plugin install .` in `integrations/bb`; bb builds the folder in place, and after a pull you run both there again, because bb installs dependencies only for a git source. bb moves a plugin between a git source and a folder only after `bb plugin uninstall tackroom`, which also deletes the plugin's settings. The plugin registers a `Tackroom` navigation panel in bb's sidebar. It runs `tackroom` from the `PATH` of the machine bb's server runs on, with that tackroom's own config, never in the browser. Under the dash's headline and a refresh button it has four views:

- **Now.** What needs you, each with its own buttons: harnesses that need a sync (Review sync), a broken harness, a machine with uncommitted changes in the config root (Show changes, Ask agent to commit) or one that fails (Check again, Ask agent), and a cron job that fails (Run now, Log tail, Open file, Ask agent). Then the harnesses with the Sync button, tiles with the counts that open the other views, and a BB CLI errors card backed by `bb diagnostics cli-errors`.
- **Crons.** Every job from `tackroom cron collect`, failing ones first, with filter chips (`All`, `Needs you`, per-host, `Paused`), its schedule and last run, and Run now, or Resume, on the row. A job opens into its details, with Run now and Pause, or Resume when it is paused, on launchd jobs, through `tackroom cron run|pause|resume`, inline Log tail (last 30 lines), and Open file, which shows a job's log on the bb host in bb's file preview. As in the dash, an action runs only on a job that is still in the last collect; otherwise the page says to refresh.
- **Config.** The MCP servers from `tackroom config inventory`, each with a switch that runs `tackroom config set mcp_servers/NAME/enabled true|false` and then opens the sync plan: nothing reaches an agent until that plan is applied. Below them the skills with a filter, the pinned sources from `tackroom skill sources --json`, the hooks and the roles.
- **Machines.** Every machine from `tackroom hosts --json`, with its tackroom version, config commit, uncommitted changes and what is out of sync. Show changes lists `git status --short` of this machine's config root. Where the scan offers a fix, Fix shows `tackroom hosts fix --dry-run`, and Run fix applies it only while that is still the plan; otherwise the new preview shows.

The Sync button shows the plan of `tackroom sync --dry-run --json` above the view: each change once with the harnesses it touches, and in red what the sync removes or overwrites. It applies that plan alone with `tackroom sync --plan-digest`; when the plan or the config changed since it loaded, nothing is applied and the tab shows the refusal.

Ask agent opens bb's New thread composer prefilled with a prompt about the problem (or inserts into the active thread composer when available).

The page shows the last answer at once, from memory or, after bb restarts, from disk, and checks again behind it: a machine that does not answer over SSH holds the check for ssh's 10-second connect timeout, and the new answer replaces the old one when it comes. An answer under five minutes old (for the same bb host) is not checked again; the refresh button always checks.

The plugin's one setting is Failure alerts, off by default. With it on, the plugin checks tackroom in the background every 15 minutes, hour or 4 hours, and sends a bb notification through bb's own channels (phone, browser, desktop app) when a cron job fails, a harness has a conflict or an unreadable config, or a machine answers but fails. Each failure is reported once, and again only after a check found it gone. A machine that is only offline is not reported. Set it on the plugin's page in bb's settings, or:

```bash
bb plugin config tackroom set alerts 1h   # off, 15m, 1h or 4h
```
