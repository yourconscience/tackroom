# tackroom in Tern

`tackroom tern` opens a tackroom workspace in Tern, and the `tackroom-crons` plugin adds a tackroom block.

| | |
|---|---|
| Shows | A "tackroom" session in the config root with a shell above `tackroom dash`; the block has three tabs: Now (the dash's answer, with Sync after showing the plan), Crons (every job per host, with Run now, Pause, Resume and Log) and Machines (with Fix) |
| Needs | tackroom on the `PATH`; tackroom 3.3 or later for the block |
| Install | Nothing for `tackroom tern`; for the block, from a checkout: `tern plugin link ./integrations/tern/plugins/tackroom-crons`, or `tern plugin install` with the same path for a copy |
| Update | A linked plugin follows your checkout; install a copy again |
| Remove | Remove the plugin with Tern's `tern plugin` commands |

More: [RECIPE.md](RECIPE.md), [plugins/tackroom-crons/RECIPE.md](plugins/tackroom-crons/RECIPE.md) and [Tern](../../docs/terminals.md#tern).
