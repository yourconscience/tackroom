# tackroom in Tern

A block for the [Tern terminal](https://stencil.so/tern) with three tabs, as the bb tab and the Herdr panel draw them: **Now**, whether anything needs you, with Sync after showing the plan; **Crons**, every scheduled job tackroom collects on every host in `crons.hosts`, with Run now, Pause and Resume for launchd jobs and Log; and **Machines**, tackroom on every machine, with Fix. It reads the same JSON and acts through the same `tackroom` verbs as `tackroom view`, the bb tab and the Herdr panel.

## Install

From a tackroom checkout:

```sh
tern plugin link ./integrations/tern/plugins/tackroom-crons
# or, to install a copy:
tern plugin install ./integrations/tern/plugins/tackroom-crons
```

Open with **Open tackroom** in the palette, or `Ctrl+Alt+C`. To change the key, bind the action `plugin.tackroom-crons.open` in Tern's Keyboard settings. The plugin keeps its id `tackroom-crons`, so a linked copy keeps working after a pull.

## What you see

- **Top row**: the tabs Now, Crons and Machines, each with a count when something fails (red) or needs attention (yellow), the time the open tab last loaded (or "loading…"), and **Refresh** and **Web**.
- **Now**: the dash's answer ("1 failing, 2 need attention", "All clear") with its notes; **Sync…** while a harness needs a sync or is broken; a stat tile each for Skills, Roles, MCP, Hooks and Crons ("–" when tackroom could not read one); the harnesses that are broken and those that need a sync; a table of failing jobs and jobs whose last run failed, with the actions the Crons tab gives them; and the machines that fail or need attention.
- **Sync plan**, after **Sync…**: each line of the plan, then "Removes or overwrites" and those items in red, and **Sync** (red **Sync and remove** when the plan removes or overwrites something) and **Cancel**.
- **Crons**: one stat tile per host ("This Mac" for the local one) with the job count and a tinted breakdown by health; a red line for each host whose probe failed; a "Needs attention" table of failing jobs; then one table per host, sorted failing, last run failed, no result, healthy, paused, then by name. A row is a status dot and the short name, the schedule in words, how long ago it last ran ("paused" for a paused job), **Run now** and **Pause** (or **Resume** when off) for launchd jobs, and **Log** for a job that logs to a file. Hovering a row shows its full name and any problems tackroom found.
- **Machines**: one row per machine in `crons.hosts`: a status dot, its name, its state ("In sync", "Out of sync: codex.") and its tackroom version, with **Fix** where tackroom can run the fix from here; a fix it cannot run is shown as text under the table.
- **Fix**, after **Fix** on a row: what `hosts fix` would run there, then **Run fix** and **Cancel**.
- **Dock**: the result of the last action, and a hint for the open tab.

## How it behaves

- Opening the block loads the open tab's source, and then every 2 minutes; Now also loads the crons once, so its rows can act. Switching to a tab whose data is older than 2 minutes loads it again. **Refresh** loads the open tab at once.
- The open tab is saved with the block and comes back when Tern restores it.
- Run now, Pause and Resume run `tackroom cron run|pause|resume --host H --source S <id>`, show the result in the dock, then load the crons and the dash again.
- **Log** puts the command that follows the job's log on the clipboard, `tail -n 200 -F -- '<log>'` on this Mac or `ssh -t -- '<host>' 'tail …'` for another host, and says so in a toast: a block cannot open a terminal pane, so you paste it into one. A job that logs to the journal, inherits its output or names no file has no Log.
- **Sync…** loads `tackroom sync --dry-run --json` and shows its plan; **Sync** runs `tackroom sync --plan-digest=<digest>`, which applies the plan only while it is still the one shown and the config is unchanged. After a failed sync the plan stays with its error and Sync is dimmed: Cancel, then Sync… for the current plan.
- **Fix** runs `tackroom hosts fix --dry-run <host>` and shows it; **Run fix** runs the dry run again, stops with "The fix changed since the preview" when it differs, and otherwise runs `tackroom hosts fix <host>`, which sets up, pulls or syncs on that machine and never commits or pushes.
- While an action runs, every other action is dimmed.
- **Web** opens `tackroom view` in the default browser, signed in, on the matching page (Crons for the Crons tab, Overview otherwise), starting the view when none runs. A tackroom without `view --json` shows "Web needs a newer tackroom; upgrade it with brew or npm".

## Built from

- Blocks `tackroom` (opens on Now) and `crons` (the same block opening on Crons, kept so a layout saved with the old block still opens), in the `tackroom-crons` plugin. Block args (optional): `--bin /path/to/tackroom`, `--config /path/to/config.yaml`. A bare `tackroom` resolves to the first of `~/.local/bin`, `~/go/bin`, `/opt/homebrew/bin` and `/usr/local/bin` that has it, because the Tern daemon's PATH is the GUI app's minimal one.
- Data, each with `--config` when given: `tackroom dash --json` (Now, 5-minute timeout), `tackroom cron collect` (Crons, 5-minute timeout), `tackroom hosts --json` (Machines, 5-minute timeout).
- Actions: `tackroom cron <verb> --host H --source S <id>`; `tackroom sync --dry-run --json`, then `tackroom sync --plan-digest=D`; `tackroom hosts fix [--dry-run] <host>`; `tackroom view --json`, then `/usr/bin/open` on its `url` plus `#crons` or `#overview`.
- Tern API: `tern.block.define` with `init`, `title`, `save`, `view` and `event`; `tern.ui` `row`, `col`, `lines`, `text`, `span`, `button`, `stats`, `table`, `section` and `progress`; `tern.process.run`, `tern.json.decode`, `tern.timer`, `tern.getenv`, `tern.fs.exists`; the block cx's `render`, `save`, `toast` and `copy`. The window half: `tern.command`, `tern.bind`, `cx.session:panes()` (matched by `kind`), `cx.layout:focus` and `cx:new_block`.

## Watch out

- **It runs programs.** It runs `tackroom` for every load and action and `/usr/bin/open` for Web. Sync changes your harness configs as `tackroom sync` does; Fix runs `tackroom hosts fix`, which reaches other machines over SSH. Both show what they will do first.
- Needs tackroom 3.3 or later for `dash --json` (Now); Sync needs `sync --plan-digest`, from 2.6; Web needs `view --json`, from 3.0. A tab whose command an older tackroom lacks says so.
- Only launchd jobs have Run now, Pause and Resume; crontab, systemd timers and harness schedulers stay read-only, as in the web view.
- A load probes every host over SSH; on a loaded machine a probe can hit tackroom's timeout and show an error until the next load.
- Not in this block yet: inline text forms for adding or editing crons (Tern's `tern.ui` has no text input widget, so Edit and Add open the web view; owned crons can be deleted inline with confirmation), turning MCP servers and hooks on and off, and failure alerts. Use the web view, the Herdr panel or the bb tab, or `tackroom cron add|edit|remove` and `tackroom config set`.
