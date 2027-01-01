# tackroom in bb

A bb plugin that adds a `Tackroom` page to the main navigation sidebar in [bb](https://getbb.app).

| | |
|---|---|
| Shows | The dash's headline and four views: Now (what needs you, inline log tails, BB CLI errors), Crons (filters, Run now, Pause, Resume, Log tail, Open file, Add, Edit and Delete for owned jobs), Config (MCP servers on and off, skills, sources, hooks, roles) and Machines (changes, Fix, real BB host name) |
| Alerts | Off until you turn on Failure alerts in the plugin's settings: a bb notification, on your phone too, when a cron job, a harness or a machine starts failing |
| Needs | tackroom 3.3 or later on the `PATH` of the machine bb's server runs on, bb 0.52 or later |
| Install | `bb plugin install git:github.com/yourconscience/tackroom@^3.5.0 --subdirectory integrations/bb`; to change the plugin, `npm install` and `bb plugin install .` in this folder instead |
| Update | `bb plugin update tackroom` takes a newer release; a folder install takes `npm install` and `bb plugin install .` again after a pull |
| Remove | `bb plugin uninstall tackroom`, which also deletes the plugin's settings |

More: [tackroom in bb](../../docs/plugins.md#tackroom-in-bb).
