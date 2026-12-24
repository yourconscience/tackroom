# tackroom in Pi

A Pi extension behind `/tackroom`. The Pi package that loads it is `package.json` at the root of the repository.

| | |
|---|---|
| Shows | The jobs, with the sync status in the title; Add cron, plus picking a job shows Run now, Pause, Resume, and Edit and Delete for owned jobs |
| Needs | tackroom on the `PATH`; it follows `$TACKROOM_HOME` |
| Install | `pi install git:github.com/yourconscience/tackroom@<release tag>`, or that `git:` line in the Pi entry's `packages` list in `tackroom.yaml` when it has one |
| Update | Install a newer release tag the same way |
| Remove | `pi remove git:github.com/yourconscience/tackroom@<release tag>`, or take the line out of `packages` |

More: [Pi](../../docs/plugins.md#pi).
