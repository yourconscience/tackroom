# Integrations

tackroom shows its sync state and scheduled jobs inside other programs. Each folder here is one of them. All of them run the same `tackroom` commands on your machine, such as `dash --json`, `sync --plan-digest` and `cron run|pause|resume`, so they need `tackroom` on the `PATH` of the program that runs them.

| Folder | Program | What it shows | Needs |
|---|---|---|---|
| [bb](bb/) | [bb](https://getbb.app) | A tab in every thread's side panel: Now, Crons, Config, Machines | tackroom 3.3, bb 0.52 |
| [claude-code](claude-code/) | Claude Code | `/tackroom`: sync status, crons, Sync, turn on and off | tackroom 2.6 for Sync and edits |
| [herdr](herdr/) | [Herdr](https://herdr.dev) | A side panel: Overview, Skills, Roles, MCP & hooks, Crons | tackroom 2.4 |
| [pi](pi/) | Pi | `/tackroom`: the jobs and the sync status | tackroom on the `PATH` |
| [rex](rex/) | [Rex](https://www.superlogical.com/rex) | `tackroom rex` panel and palette actions | tackroom 3.2 |
| [swiftbar](swiftbar/) | [SwiftBar](https://github.com/swiftbar/SwiftBar) | An item in the macOS menu bar | tackroom 3.3 |
| [tern](tern/) | [Tern](https://stencil.so/tern) | A block: Now, Crons, Machines, next to the `tackroom tern` workspace | tackroom 3.3 |

Every folder has a README with the same table: what it shows, what it needs, and how to install, update and remove it. Where a folder has a `RECIPE.md`, that is the full brief, in the format Herdr's mod gallery reads. tmux and zellij need nothing installed: `tackroom tmux` and `tackroom zellij` open a workspace there ([terminals.md](../docs/terminals.md)).
