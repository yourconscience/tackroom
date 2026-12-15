# tackroom in bb

A bb plugin that adds a fixed "tackroom" tab to the side panel of every thread in [bb](https://getbb.app).

| | |
|---|---|
| Shows | The dash's headline and four views: Now (what needs you, each with its own buttons), Crons (Run now, Pause, Resume, Open log), Config (MCP servers on and off, skills, sources, hooks, roles) and Machines (changes, Fix) |
| Needs | tackroom 3.3 or later on the `PATH` of the machine bb's server runs on, bb 0.52 or later, npm |
| Install | In this folder: `npm install`, then `bb plugin install .` |
| Update | After a pull: `npm install` when `package-lock.json` changed, then `bb plugin install .` again |
| Remove | `bb plugin uninstall tackroom`, which also deletes the tab's settings and its saved answer |

More: [tackroom in bb](../../docs/plugins.md#tackroom-in-bb).
