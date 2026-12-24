-- tackroom in Tern: one block with three tabs, as the bb tab and the Herdr
-- panel draw them.
--
--   Now       `tackroom dash --json`: the answer, the counts, the harnesses
--             that need a sync or are broken, failing jobs and machines, with
--             Sync after showing the plan (`sync --dry-run --json`, then
--             `sync --plan-digest=D`).
--   Crons     `tackroom cron collect`: host health and per-host jobs, with
--             Run now / Pause / Resume for launchd jobs and Log.
--   Machines  `tackroom hosts --json`: every machine in crons.hosts, with Fix
--             after showing what it runs (`hosts fix --dry-run H`).
--
-- Every load and action shells out to tackroom; the block keeps nothing of
-- its own beyond what it last loaded and the open tab.

local ui = tern.ui

local POLL_S = 120
local DASH_MS = 300 * 1000
local COLLECT_MS = 300 * 1000
local HOSTS_MS = 300 * 1000
local PLAN_MS = 120 * 1000
local SYNC_MS = 240 * 1000
local FIX_MS = 300 * 1000
local ACTION_MS = 120 * 1000
local VIEW_MS = 30 * 1000

local TABS = { "now", "crons", "machines" }
local TAB_NAME = { now = "Now", crons = "Crons", machines = "Machines" }
-- What each tab loads: Now draws the dash document, the others their own.
local TAB_SOURCE = { now = "dash", crons = "crons", machines = "hosts" }
local WEB_TAB = { now = "overview", crons = "crons", machines = "overview" }

local HEALTH = { fail = "Failing", warn = "Last run failed", idle = "No result", ok = "Healthy", paused = "Paused" }
local ORDER = { "fail", "warn", "idle", "ok", "paused" }
local RANK = { fail = 1, warn = 2, idle = 3, ok = 4, paused = 5 }
local TONE = { fail = "error", warn = "warning", idle = "muted", ok = "success", paused = "muted" }
local LEVEL_TONE = { fail = "error", warn = "warning", ok = "success" }
local DONE = { run = "Started", pause = "Paused", resume = "Resumed" }
local OFF = { disabled = true, not_loaded = true }

local running = {}

-- Helpers come first: a local function is visible only below its own line,
-- so a helper called above its definition is nil at run time.

local function first_line(s)
	s = s or ""
	return string.match(s, "[^\n]*") or ""
end

local function last_line(s)
	s = s or ""
	local tail = ""
	for line in string.gmatch(s, "[^\n]+") do
		tail = line
	end
	return tail
end

local function trim(s)
	return (string.gsub(s or "", "^%s*(.-)%s*$", "%1"))
end

-- tackroom's own reason for a failed run: its last stderr line, else stdout's.
local function why(res)
	if res.timed_out then
		return "timed out"
	end
	local err = last_line(res.stderr)
	if err == "" then
		err = last_line(res.stdout)
	end
	return err ~= "" and err or ("exit " .. tostring(res.status))
end

-- What a run printed, stdout first: `hosts fix` prints its plan there.
-- The whole text, so two plans compare in full; `shown` cuts it for display.
local function printed(res)
	local out = trim(res.stdout)
	if out == "" then
		out = trim(res.stderr)
	end
	return out
end

local function shown(text)
	if #text > 2000 then
		return string.sub(text, 1, 2000) .. "\n…"
	end
	return text
end

local function plural(n, one, many)
	return n .. " " .. (n == 1 and one or (many or one .. "s"))
end

local function host_name(h)
	if h == "local" then
		return "This Mac"
	end
	if h == nil or h == "" then
		return "Unknown host"
	end
	return h
end

local function key(job)
	return job.host .. "/" .. job.source .. "/" .. job.id
end

local function job_name(j)
	return j.short_name or j.name or j.id
end

local function shell_quote(s)
	return "'" .. (string.gsub(s, "'", "'\\''")) .. "'"
end

-- The file a job logs to: systemd's file: and append: prefixes dropped, and
-- nil for journal, inherit or anything else that is not a path.
local function log_path(log)
	local path = string.gsub(log or "", "^file:", "")
	path = string.gsub(path, "^append:", "")
	if string.sub(path, 1, 1) == "/" or string.sub(path, 1, 2) == "~/" then
		return path
	end
	return nil
end

-- The command that follows a job's log: tail here, or tail over ssh on the
-- job's host, with a remote ~/ left outside the quotes for its shell. `--`
-- keeps a host or path that starts with - from reading as an option.
local function log_command(j)
	local path = log_path(j.log)
	if not path then
		return nil
	end
	if j.host == "local" then
		local home = tern.getenv("HOME")
		if string.sub(path, 1, 2) == "~/" and home then
			path = home .. string.sub(path, 2)
		end
		return "tail -n 200 -F -- " .. shell_quote(path)
	end
	local remote = shell_quote(path)
	if string.sub(path, 1, 2) == "~/" then
		remote = "~/" .. shell_quote(string.sub(path, 3))
	end
	return "ssh -t -- " .. shell_quote(j.host) .. " " .. shell_quote("tail -n 200 -F -- " .. remote)
end

local function retire(state)
	if running[state.cx.pane] == state then
		running[state.cx.pane] = nil
	end
	if state.timer then
		state.timer:cancel()
		state.timer = nil
	end
end

-- The registered state is the source of truth for this block run: it holds
-- from the moment `init` registers it, so the first load always runs.
local function current(state)
	return running[state.cx.pane] == state
end

local function render(state)
	pcall(function()
		state.cx:render()
	end)
end

local function toast(state, level, text, sub)
	pcall(function()
		state.cx:toast(level, text, sub)
	end)
end

-- argv for `tackroom <args...>`, with --config after the first `depth` words
-- (the command and its subcommand): Go flag parsing stops at the first
-- positional, so the flag has to come before any id or host.
local function argv_for(state, depth, args)
	local argv = { state.bin }
	for i, a in ipairs(args) do
		table.insert(argv, a)
		if i == depth and state.config ~= "" then
			table.insert(argv, "--config")
			table.insert(argv, state.config)
		end
	end
	return argv
end

local function run(argv, timeout, done)
	local ok, err = pcall(function()
		tern.process.run(argv, { timeout_ms = timeout }, function(res)
			done(res)
		end)
	end)
	if not ok then
		done({ status = 1, stdout = "", stderr = first_line(tostring(err)), timed_out = false })
	end
end

-- The daemon's PATH is the GUI app's minimal one, so a bare `tackroom` often
-- cannot spawn. Resolve a bare name to an absolute path from the usual
-- install dirs (go install, npm's ~/.local/bin, Homebrew); a path (or --bin)
-- is used as-is.
local function resolve_bin(bin)
	if string.find(bin, "/", 1, true) then
		return bin
	end
	local dirs = {}
	local home = tern.getenv("HOME")
	if home then
		table.insert(dirs, home .. "/.local/bin")
		table.insert(dirs, home .. "/go/bin")
	end
	table.insert(dirs, "/opt/homebrew/bin")
	table.insert(dirs, "/usr/local/bin")
	for _, dir in ipairs(dirs) do
		local candidate = dir .. "/" .. bin
		local ok, exists = pcall(tern.fs.exists, candidate)
		if ok and exists then
			return candidate
		end
	end
	return bin
end

-- Loads -----------------------------------------------------------------------

local SOURCES = {
	dash = {
		args = { "dash", "--json" },
		depth = 1,
		timeout = DASH_MS,
		check = function(d)
			return type(d.title) == "string"
		end,
		wrong = "tackroom printed something other than the dash JSON",
	},
	crons = {
		args = { "cron", "collect" },
		depth = 2,
		timeout = COLLECT_MS,
		check = function(d)
			return type(d.jobs) == "table"
		end,
		wrong = "tackroom printed something other than cron JSON",
	},
	hosts = {
		args = { "hosts", "--json" },
		depth = 1,
		timeout = HOSTS_MS,
		check = function(d)
			return type(d.hosts) == "table"
		end,
		wrong = "tackroom printed something other than the hosts JSON",
	},
}

local function load(state, name)
	local src = SOURCES[name]
	local slot = state[name]
	if not current(state) then
		return
	end
	-- A load asked for while one runs (after an action, say) runs once that
	-- one ends, so the older answer never has the last word.
	if slot.loading then
		slot.again = true
		return
	end
	slot.loading = true
	render(state)
	run(argv_for(state, src.depth, src.args), src.timeout, function(res)
		if not current(state) then
			return
		end
		slot.loading = false
		slot.at = os.time()
		if res.status ~= 0 then
			if string.find(res.stderr or "", "flag provided but not defined", 1, true) then
				slot.error = "This tab needs a newer tackroom; upgrade it with brew or npm"
			else
				slot.error = why(res)
			end
		else
			local ok, data = pcall(tern.json.decode, res.stdout)
			if ok and type(data) == "table" and src.check(data) then
				slot.data = data
				slot.error = nil
			else
				slot.error = src.wrong
			end
		end
		render(state)
		if slot.again then
			slot.again = false
			load(state, name)
		end
	end)
end

-- Loads the open tab's source. Now also loads the collect: its job rows act
-- through the collect's launchd units, which must match the jobs shown.
local function load_tab(state)
	load(state, TAB_SOURCE[state.tab])
	if state.tab == "now" then
		load(state, "crons")
	end
end

local function poll(state)
	if not current(state) or state.timer then
		return
	end
	state.timer = tern.timer(POLL_S * 1000, function()
		if not current(state) then
			return
		end
		state.timer = nil
		load_tab(state)
		poll(state)
	end)
end

-- Everything a sync or a fix can move: the answer, the crons, the machines.
local function reload_all(state)
	load(state, "dash")
	load(state, "crons")
	if state.hosts.data or state.tab == "machines" then
		load(state, "hosts")
	end
end

-- Actions ---------------------------------------------------------------------

local function job_by_key(state, id)
	local d = state.crons.data
	if d and id then
		for _, j in ipairs(d.jobs) do
			if key(j) == id then
				return j
			end
		end
	end
	return nil
end

local function cron_remove(state, job)
	if state.busy ~= "" then
		return
	end
	state.busy = "delete:" .. key(job)
	state.note = "Deleting " .. job_name(job) .. "…"
	render(state)
	run(argv_for(state, 2, { "cron", "remove", job.id }), ACTION_MS, function(res)
		state.busy = ""
		if res.ok then
			state.confirm_delete = nil
			state.note = "Deleted " .. job_name(job)
			load(state, "crons")
			load(state, "dash")
		else
			local msg = first_line(res.stderr) ~= "" and first_line(res.stderr)
				or (first_line(res.stdout) ~= "" and first_line(res.stdout) or "could not delete")
			state.confirm_delete = { job = job, error = msg }
			state.note = "Could not delete " .. job_name(job) .. ": " .. msg
		end
		render(state)
	end)
end

local function cron_act(state, job, verb)
	if state.busy ~= "" then
		return
	end
	state.busy = key(job)
	state.note = ""
	render(state)
	run(argv_for(state, 2, { "cron", verb, "--host", job.host, "--source", job.source, job.id }), ACTION_MS, function(res)
		if not current(state) then
			return
		end
		state.busy = ""
		if res.status == 0 then
			state.note = DONE[verb] .. " " .. job_name(job)
		else
			state.note = "Could not " .. verb .. " " .. job_name(job) .. ": " .. why(res)
		end
		load(state, "crons")
		load(state, "dash")
		render(state)
	end)
end

-- Log copies the command that follows the job's log: a block cannot open a
-- terminal pane, so the person pastes it into a shell pane of their own.
local function copy_log(state, job, cx)
	local cmd = log_command(job)
	if not cmd then
		state.note = job_name(job) .. " logs to no file"
		render(state)
		return
	end
	local ok = pcall(function()
		cx:copy(cmd)
	end)
	if ok then
		state.note = "Copied: " .. cmd
		toast(state, "info", "Log command copied", "Paste it into a shell pane to follow " .. job_name(job) .. ".")
	else
		state.note = "Follow the log with: " .. cmd
	end
	render(state)
end

-- Sync shows the plan first. tackroom applies it only while its digest is the
-- one shown and the config is unchanged; otherwise it refuses and changes
-- nothing.
local function load_plan(state)
	if state.busy ~= "" then
		return
	end
	state.busy = "plan"
	state.note = ""
	render(state)
	run(argv_for(state, 1, { "sync", "--dry-run", "--json" }), PLAN_MS, function(res)
		if not current(state) then
			return
		end
		state.busy = ""
		if res.status ~= 0 then
			state.note = "Could not load the sync plan: " .. why(res)
			render(state)
			return
		end
		local ok, plan = pcall(tern.json.decode, res.stdout)
		if not ok or type(plan) ~= "table" then
			state.note = "tackroom printed something other than the sync plan"
		elseif type(plan.plan_digest) ~= "string" or plan.plan_digest == "" then
			state.note = "Sync from here needs tackroom 2.6 or newer; upgrade it with brew or npm"
		elseif plan.synced and (plan.changes or 0) == 0 then
			state.note = "Everything is in sync; nothing to apply"
			load(state, "dash")
		else
			state.plan = {
				lines = type(plan.plan) == "table" and plan.plan or {},
				destructive = type(plan.destructive) == "table" and plan.destructive or {},
				digest = plan.plan_digest,
				changes = plan.changes or 0,
			}
		end
		render(state)
	end)
end

local function apply_plan(state)
	local plan = state.plan
	if not plan or state.busy ~= "" or plan.failed then
		return
	end
	state.busy = "sync"
	render(state)
	run(argv_for(state, 1, { "sync", "--plan-digest=" .. plan.digest }), SYNC_MS, function(res)
		if not current(state) then
			return
		end
		state.busy = ""
		if res.status == 0 then
			state.plan = nil
			state.note = "Synced"
			toast(state, "success", "Synced")
		else
			-- The plan is spent either way: a failed apply can leave the config
			-- or the agents changed, so Sync has to load a new one.
			plan.error = why(res)
			plan.failed = true
		end
		reload_all(state)
		render(state)
	end)
end

-- Fix shows what `hosts fix` would run on that machine; Run fix first checks
-- the preview is still the plan, then runs it. It never commits or pushes.
local function fix_preview(state, host)
	if state.busy ~= "" then
		return
	end
	state.busy = "fix:" .. host
	state.note = ""
	render(state)
	run(argv_for(state, 2, { "hosts", "fix", "--dry-run", host }), FIX_MS, function(res)
		if not current(state) then
			return
		end
		state.busy = ""
		if res.status ~= 0 then
			state.note = "Could not plan the fix for " .. host_name(host) .. ": " .. why(res)
		else
			state.fix = { host = host, preview = printed(res) }
		end
		render(state)
	end)
end

local function fix_apply(state)
	local fix = state.fix
	if not fix or state.busy ~= "" or fix.failed then
		return
	end
	local host = fix.host
	state.busy = "fix:" .. host
	render(state)
	run(argv_for(state, 2, { "hosts", "fix", "--dry-run", host }), FIX_MS, function(again)
		if not current(state) then
			return
		end
		local preview = printed(again)
		if again.status ~= 0 or preview ~= fix.preview then
			state.busy = ""
			fix.preview = preview
			fix.error = "The fix changed since the preview. Review the new one."
			render(state)
			return
		end
		run(argv_for(state, 2, { "hosts", "fix", host }), FIX_MS, function(res)
			if not current(state) then
				return
			end
			state.busy = ""
			if res.status == 0 then
				state.fix = nil
				state.note = "Fixed " .. host_name(host)
				toast(state, "success", "Fixed " .. host_name(host))
			else
				fix.error = why(res)
				fix.failed = true
			end
			load(state, "hosts")
			load(state, "dash")
			render(state)
		end)
	end)
end

-- `tackroom view --json` starts the view when none runs and prints its
-- signed-in URL; Web opens it on the open tab's page.
local function open_web(state)
	local page = WEB_TAB[state.tab]
	run(argv_for(state, 1, { "view", "--json" }), VIEW_MS, function(res)
		local ok, data = pcall(tern.json.decode, res.stdout)
		if res.status ~= 0 or not ok or type(data) ~= "table" or type(data.url) ~= "string" then
			if current(state) then
				if string.find(res.stderr or "", "flag provided but not defined", 1, true) then
					state.note = "Web needs a newer tackroom; upgrade it with brew or npm"
				else
					state.note = "Could not open tackroom view: " .. why(res)
				end
				render(state)
			end
			return
		end
		run({ "/usr/bin/open", data.url .. "#" .. page }, 10000, function(opened)
			if opened.status ~= 0 and current(state) then
				state.note = "Could not open the browser: " .. why(opened)
				render(state)
			end
		end)
	end)
end

-- Time ------------------------------------------------------------------------

-- Seconds since the epoch of an ISO 8601 time, with Z or an explicit offset.
local function epoch_iso(iso)
	if type(iso) ~= "string" then
		return nil
	end
	local y, mo, d, hh, mm, ss = string.match(iso, "^(%d+)-(%d+)-(%d+)T(%d+):(%d+):(%d+)")
	if not y then
		return nil
	end
	local offset = 0
	local sign, oh, om = string.match(iso, "([+-])(%d%d):?(%d%d)$")
	if sign then
		offset = (tonumber(oh) * 3600 + tonumber(om) * 60) * (sign == "-" and -1 or 1)
	end
	local year, month, day = tonumber(y), tonumber(mo), tonumber(d)
	if month <= 2 then
		year = year - 1
	end
	local era = year // 400
	local yoe = year - era * 400
	local doy = (153 * (month > 2 and month - 3 or month + 9) + 2) // 5 + day - 1
	local doe = yoe * 365 + yoe // 4 - yoe // 100 + doy
	local days = era * 146097 + doe - 719468
	return days * 86400 + tonumber(hh) * 3600 + tonumber(mm) * 60 + tonumber(ss) - offset
end

local function ago(iso)
	local t = epoch_iso(iso)
	if not t then
		return ""
	end
	local s = math.max(0, os.time() - t)
	if s < 60 then
		return "just now"
	end
	local m = s // 60
	if m < 60 then
		return m .. "m ago"
	end
	local h = m // 60
	if h < 48 then
		return h .. "h ago"
	end
	return h // 24 .. "d ago"
end

-- Views -----------------------------------------------------------------------

local function health_counts(data, h)
	local counts = {}
	for _, k in ipairs(ORDER) do
		counts[k] = 0
	end
	for _, j in ipairs(data.jobs) do
		if j.host == h then
			local k = j.health or "ok"
			if counts[k] ~= nil then
				counts[k] = counts[k] + 1
			end
		end
	end
	return counts
end

-- A span list tinting each non-zero health ("2 failing · 3 healthy").
local function health_sub(data, h)
	local counts = health_counts(data, h)
	local out = {}
	for _, k in ipairs(ORDER) do
		local n = counts[k]
		if n > 0 then
			if #out > 0 then
				table.insert(out, ui.span(" · ", "muted"))
			end
			table.insert(out, ui.span(n .. " " .. string.lower(HEALTH[k]), TONE[k]))
		end
	end
	return out
end

local function cron_hosts(d)
	local hosts, seen = {}, {}
	for _, a in ipairs(d.access or {}) do
		if a.host and not seen[a.host] then
			seen[a.host] = true
			table.insert(hosts, a.host)
		end
	end
	for _, j in ipairs(d.jobs) do
		if not seen[j.host] then
			seen[j.host] = true
			table.insert(hosts, j.host)
		end
	end
	return hosts
end

local function host_stats(d, hosts)
	local items = {}
	for _, h in ipairs(hosts) do
		local counts = health_counts(d, h)
		local total = 0
		for _, k in ipairs(ORDER) do
			total = total + counts[k]
		end
		table.insert(items, {
			label = ui.span(host_name(h), "strong"),
			value = tostring(total),
			sub = health_sub(d, h),
			tone = counts.fail > 0 and "error" or (counts.warn > 0 and "warning" or nil),
			title = host_name(h),
		})
	end
	return ui.stats(items)
end

local function job_cols(show_host)
	return {
		{ id = "job", head = "Job", grow = 1 },
		{ id = "when", head = show_host and "Host" or "Schedule", truncate = "end" },
		{ id = "last", head = "Last run", align = "end" },
		{ id = "run", head = "", align = "end" },
		{ id = "pause", head = "", align = "end" },
		{ id = "log", head = "", align = "end" },
		{ id = "edit", head = "", align = "end" },
		{ id = "delete", head = "", align = "end" },
	}
end

-- One job as a table row: a status dot and name, the schedule (or host), how
-- long ago it last ran (or `last`, when given), Run now / Pause (Resume when
-- off) for launchd jobs, Log when it logs to a file, and Edit (Web) / Delete
-- for owned jobs.
local function job_row(state, j, show_host, last)
	local h = j.health or "ok"
	local when = show_host and host_name(j.host) or (j.schedule_text or j.schedule or "")
	if not last then
		last = h == "paused" and "paused" or (j.last_run and ago(j.last_run) or "-")
	end
	local busy = state.busy == key(j)
	local held = state.busy ~= ""

	local cells = {
		{ text = ui.span(job_name(j), h == "paused" and "muted" or nil), dot = TONE[h] },
		ui.span(when, "muted"),
		ui.span(last, "muted"),
		"",
		"",
		"",
		"",
		"",
	}
	if j.source == "launchd" and j.unit then
		if OFF[j.state] then
			cells[4] = { button = { text = busy and "…" or "Resume", act = "resume", variant = "default", disabled = held } }
		else
			cells[4] = { button = { text = busy and "…" or "Run now", act = "run", variant = "default", disabled = held } }
			cells[5] = { button = { text = busy and "…" or "Pause", act = "pause", variant = "default", disabled = held } }
		end
	end
	if log_path(j.log) then
		cells[6] = { button = { text = "Log", act = "log", variant = "quiet" } }
	end
	if j.editable == true then
		cells[7] = { button = { text = "Edit", act = "edit_web", variant = "quiet" } }
		cells[8] = { button = { text = "Delete", act = "delete_ask", variant = "quiet", disabled = held } }
	end
	local title = j.name or j.id
	if type(j.problems) == "table" and #j.problems > 0 then
		title = title .. ": " .. table.concat(j.problems, " ")
	end
	return { id = key(j), cells = cells, title = title }
end

local function jobs_table(state, jobs, show_host)
	local rows = {}
	for _, j in ipairs(jobs) do
		table.insert(rows, job_row(state, j, show_host))
	end
	return ui.table(job_cols(show_host), rows, { empty = ui.span("No jobs", "muted") })
end

local function section_head(text, count, tone)
	return { ui.span(text, tone and ("strong " .. tone) or "strong"), ui.span("  " .. tostring(count), "muted") }
end

local function error_line(err)
	return ui.text({ ui.span(err, "error") })
end

local function delete_confirm_view(state)
	local c = state.confirm_delete
	local j = c.job
	local lines = {
		ui.text({ ui.span("Removes this job from tackroom config and its unit from this machine.", "muted") }),
	}
	if j.declared_schedule and j.declared_schedule ~= "" then
		table.insert(lines, ui.text({ ui.span(j.declared_schedule, "muted") }))
	end
	if type(j.declared_command) == "table" and #j.declared_command > 0 then
		table.insert(lines, ui.text({ ui.span(table.concat(j.declared_command, " "), "muted") }))
	end
	local kids = { ui.lines(lines) }
	if c.error then
		table.insert(kids, error_line(c.error))
	end
	local busy = state.busy == ("delete:" .. key(j))
	table.insert(kids, ui.row({
		ui.button("Delete", {
			key = "delete-apply",
			variant = "danger",
			size = "sm",
			busy = busy,
			disabled = state.busy ~= "" and not busy,
			actions = { click = "delete_apply" },
		}),
		ui.button("Cancel", {
			key = "delete-cancel",
			variant = "quiet",
			size = "sm",
			disabled = busy,
			actions = { click = "delete_cancel" },
		}),
	}))
	return ui.section(section_head("Delete " .. job_name(j) .. "?", j.id, "error"), kids)
end

local function crons_view(state)
	local d = state.crons.data
	local kids = {}
	if state.crons.error then
		table.insert(kids, error_line(state.crons.error))
	end
	if state.confirm_delete then
		table.insert(kids, delete_confirm_view(state))
	end
	if not d then
		if not state.crons.error then
			table.insert(kids, ui.progress(nil, "Collecting crons…"))
		end
		return kids
	end

	local hosts = cron_hosts(d)
	if #hosts > 0 then
		table.insert(kids, host_stats(d, hosts))
	else
		table.insert(kids, ui.text({ ui.span("No crons collected.", "muted") }))
	end
	table.insert(kids, ui.row({
		ui.button("Add / Edit in Web", { key = "crons-web", variant = "quiet", size = "sm", actions = { click = "web" } }),
	}))

	-- As in the web view: a machine whose probe failed is one failure, and
	-- every source that could not be read, this Mac's too, is its own.
	local probed = {}
	for _, a in ipairs(d.access or {}) do
		local detail = a.detail or ""
		if a.state == "not_scanned" and string.sub(detail, 1, 12) == "probe failed" then
			if not probed[a.host] then
				probed[a.host] = true
				table.insert(kids, ui.text({
					ui.span(host_name(a.host), "strong error"),
					ui.span("  " .. detail, "muted"),
				}))
			end
		elseif string.sub(detail, 1, 8) == "offline:" then
			if not probed[a.host] then
				probed[a.host] = true
				table.insert(kids, ui.text({ ui.span(host_name(a.host), "strong"), ui.span("  offline", "muted") }))
			end
		elseif a.state == "unreadable" then
			table.insert(kids, ui.text({
				ui.span(host_name(a.host), "strong error"),
				ui.span("  " .. tostring(a.source) .. ": " .. (detail ~= "" and detail or "unreadable"), "muted"),
			}))
		end
	end

	local att = {}
	for _, j in ipairs(d.jobs) do
		if j.health == "fail" then
			table.insert(att, j)
		end
	end
	if #att > 0 then
		table.insert(kids, ui.section(section_head("Needs attention", #att, "error"), { jobs_table(state, att, true) }))
	end

	for _, h in ipairs(hosts) do
		local list = {}
		for _, j in ipairs(d.jobs) do
			if j.host == h then
				table.insert(list, j)
			end
		end
		table.sort(list, function(a, b)
			local ia, ib = RANK[a.health or "ok"] or 0, RANK[b.health or "ok"] or 0
			if ia ~= ib then
				return ia < ib
			end
			return job_name(a) < job_name(b)
		end)
		if #list > 0 then
			table.insert(kids, ui.section(section_head(host_name(h), #list), { jobs_table(state, list, false) }))
		end
	end
	return kids
end

local function plan_view(state)
	local plan = state.plan
	local kids = {}
	local lines = {}
	for _, l in ipairs(plan.lines) do
		table.insert(lines, ui.text({ ui.span(l) }))
	end
	if #lines == 0 then
		table.insert(lines, ui.text({ ui.span(plural(plan.changes, "change") .. " waiting", "muted") }))
	end
	table.insert(kids, ui.lines(lines))
	local destructive = #plan.destructive > 0
	if destructive then
		local gone = { ui.text({ ui.span("Removes or overwrites", "strong error") }) }
		for _, l in ipairs(plan.destructive) do
			table.insert(gone, ui.text({ ui.span(l, "error") }))
		end
		table.insert(kids, ui.lines(gone))
	end
	if plan.error then
		table.insert(kids, error_line(plan.error))
		table.insert(kids, ui.text({ ui.span("Nothing more is applied from this plan. Cancel, then press Sync for the current one.", "muted") }))
	end
	local busy = state.busy == "sync"
	table.insert(kids, ui.row({
		ui.button(destructive and "Sync and remove" or "Sync", {
			key = "plan-apply",
			variant = destructive and "danger" or "primary",
			size = "sm",
			busy = busy,
			disabled = plan.failed or (state.busy ~= "" and not busy),
			actions = { click = "plan_apply" },
		}),
		ui.button("Cancel", { key = "plan-cancel", variant = "quiet", size = "sm", disabled = busy, actions = { click = "plan_cancel" } }),
	}))
	table.insert(kids, ui.text({ ui.span("Sync applies this plan from the config it was made from. If the plan or the config changed since, it stops and changes nothing.", "muted") }))
	return ui.section(section_head("Sync plan", plural(plan.changes, "change")), kids)
end

local function count_value(n)
	if n == nil then
		return ui.span("–", "muted")
	end
	return tostring(n)
end

local function now_view(state)
	local d = state.dash.data
	local kids = {}
	if state.plan then
		table.insert(kids, plan_view(state))
	end
	if state.dash.error then
		table.insert(kids, error_line(state.dash.error))
	end
	if not d then
		if not state.dash.error then
			table.insert(kids, ui.progress(nil, "Checking harnesses, crons and machines…"))
		end
		return kids
	end

	local head = { ui.text({ ui.span("● ", LEVEL_TONE[d.level] or "muted"), ui.span(d.title, "strong") }) }
	for _, n in ipairs(d.notes or {}) do
		table.insert(head, ui.text({ ui.span(n, "muted") }))
	end
	local harnesses = d.harnesses or {}
	local needs = harnesses.needs_sync or {}
	local broken = harnesses.broken or {}
	local answer = { ui.lines(head) }
	if not state.plan and (#needs > 0 or #broken > 0) then
		table.insert(answer, ui.button("Sync…", {
			key = "plan-load",
			variant = "primary",
			size = "sm",
			busy = state.busy == "plan",
			disabled = state.busy ~= "" and state.busy ~= "plan",
			actions = { click = "plan_load" },
		}))
	end
	table.insert(kids, ui.row(answer))

	local c = d.counts or {}
	local stats = {}
	for _, pair in ipairs({ { "Skills", c.skills }, { "Roles", c.roles }, { "MCP", c.mcp }, { "Hooks", c.hooks }, { "Crons", c.crons } }) do
		table.insert(stats, { label = ui.span(pair[1], "muted"), value = count_value(pair[2]) })
	end
	table.insert(kids, ui.stats(stats))

	if #broken > 0 then
		table.insert(kids, ui.text({ ui.span("Broken: ", "strong error"), ui.span(table.concat(broken, ", ")) }))
	end
	if #needs > 0 then
		table.insert(kids, ui.text({ ui.span("Needs a sync: ", "strong warning"), ui.span(table.concat(needs, ", ")) }))
	end

	-- Failing jobs and jobs whose last run failed, with the collect's actions
	-- where the collect has the job.
	local jobs = d.jobs or {}
	if #jobs > 0 then
		local rows = {}
		for _, dj in ipairs(jobs) do
			local result = dj.result or ""
			local j = job_by_key(state, key(dj))
			if j then
				table.insert(rows, job_row(state, j, true, result))
			else
				table.insert(rows, {
					id = key(dj),
					cells = {
						{ text = ui.span((dj.name ~= nil and dj.name ~= "") and dj.name or dj.id), dot = TONE[dj.health] or "muted" },
						ui.span(host_name(dj.host), "muted"),
						ui.span(result, "muted"),
						"",
						"",
						"",
					},
				})
			end
		end
		table.insert(kids, ui.section(section_head("Jobs", #jobs), { ui.table(job_cols(true), rows) }))
	end

	local machines = d.machines or {}
	local sick, offline = {}, 0
	for _, m in ipairs(machines) do
		if m.health == "offline" then
			offline = offline + 1
		elseif m.health ~= "ok" then
			table.insert(sick, m)
		end
	end
	if #sick > 0 then
		local lines = {}
		for _, m in ipairs(sick) do
			table.insert(lines, ui.text({
				ui.span("● ", LEVEL_TONE[m.health] or "muted"),
				ui.span(host_name(m.host), "strong"),
				ui.span("  " .. (m.summary or ""), "muted"),
			}))
		end
		table.insert(kids, ui.section(section_head("Machines", #sick), { ui.lines(lines) }))
	elseif #machines - offline > 1 then
		table.insert(kids, ui.text({ ui.span("● ", "success"), ui.span(plural(#machines - offline, "machine") .. " in sync", "muted") }))
	end
	if offline > 0 then
		table.insert(kids, ui.text({ ui.span("● ", "muted"), ui.span(plural(offline, "machine") .. " offline", "muted") }))
	end
	return kids
end

local function machines_view(state)
	local d = state.hosts.data
	local kids = {}
	local fix = state.fix
	if fix then
		local busy = state.busy == "fix:" .. fix.host
		local body = { ui.text({ ui.span(fix.preview ~= "" and shown(fix.preview) or "Nothing to run.", "code") }) }
		if fix.error then
			table.insert(body, error_line(fix.error))
		end
		table.insert(body, ui.row({
			ui.button("Run fix", {
				key = "fix-apply",
				variant = "primary",
				size = "sm",
				busy = busy,
				disabled = fix.failed or (state.busy ~= "" and not busy),
				actions = { click = "fix_apply" },
			}),
			ui.button("Cancel", { key = "fix-cancel", variant = "quiet", size = "sm", disabled = busy, actions = { click = "fix_cancel" } }),
		}))
		table.insert(body, ui.text({ ui.span("Fix sets up, pulls or syncs tackroom on that machine; it never commits or pushes.", "muted") }))
		table.insert(kids, ui.section({ ui.span("Fix " .. host_name(fix.host), "strong") }, body))
	end
	if state.hosts.error then
		table.insert(kids, error_line(state.hosts.error))
	end
	if not d then
		if not state.hosts.error then
			table.insert(kids, ui.progress(nil, "Checking every machine…"))
		end
		return kids
	end
	local rows = {}
	for _, h in ipairs(d.hosts) do
		local fixing = state.busy == "fix:" .. h.host
		local cells = {
			{ text = ui.span(host_name(h.host), "strong"), dot = LEVEL_TONE[h.health] or "muted" },
			ui.span(h.summary or "", h.health == "ok" and "muted" or nil),
			ui.span(h.version or "", "muted"),
			"",
		}
		if h.fix_runnable then
			cells[4] = { button = { text = fixing and "…" or "Fix", act = "fix", variant = "default", disabled = state.busy ~= "" } }
		end
		table.insert(rows, { id = h.host, cells = cells, title = (h.fix and h.fix ~= "") and ("Fix: " .. h.fix) or nil })
	end
	table.insert(kids, ui.table({
		{ id = "host", head = "Machine" },
		{ id = "summary", head = "State", grow = 1, truncate = "end" },
		{ id = "version", head = "tackroom", align = "end" },
		{ id = "fix", head = "", align = "end" },
	}, rows, { empty = ui.span("No machines in crons.hosts", "muted") }))
	-- A fix tackroom cannot run from here is still worth reading.
	for _, h in ipairs(d.hosts) do
		if h.fix and h.fix ~= "" and not h.fix_runnable then
			table.insert(kids, ui.text({ ui.span(host_name(h.host) .. ": ", "muted"), ui.span(h.fix, "code") }))
		end
	end
	return kids
end

-- The count a tab label carries: how many fail, else how many need attention.
local function tab_badge(state, tab)
	local fail, warn = 0, 0
	if tab == "now" and state.dash.data then
		fail, warn = state.dash.data.failing or 0, state.dash.data.attention or 0
	elseif tab == "crons" and state.crons.data then
		for _, j in ipairs(state.crons.data.jobs) do
			if j.health == "fail" then
				fail = fail + 1
			elseif j.health == "warn" then
				warn = warn + 1
			end
		end
	elseif tab == "machines" and state.hosts.data then
		for _, h in ipairs(state.hosts.data.hosts) do
			if h.health == "fail" then
				fail = fail + 1
			elseif h.health ~= "ok" and h.health ~= "offline" then
				warn = warn + 1
			end
		end
	end
	if fail > 0 then
		return fail, "error"
	elseif warn > 0 then
		return warn, "warning"
	end
	return nil, nil
end

local function main_view(state)
	local slot = state[TAB_SOURCE[state.tab]]
	local stamp = ""
	if slot.loading then
		stamp = "loading…"
	elseif slot.at and slot.data then
		stamp = os.date("%H:%M", slot.at)
	end
	local top = {}
	for _, t in ipairs(TABS) do
		local n, tone = tab_badge(state, t)
		table.insert(top, ui.button(TAB_NAME[t] .. (n and (" " .. n) or ""), {
			key = "tab-" .. t,
			variant = "quiet",
			size = "sm",
			on = state.tab == t,
			tone = tone,
			actions = { click = "tab=" .. t },
		}))
	end
	table.insert(top, ui.text({ ui.span("  " .. stamp, "muted") }))
	table.insert(top, ui.button("Refresh", { key = "refresh", variant = "default", size = "sm", busy = slot.loading, actions = { click = "refresh" } }))
	table.insert(top, ui.button("Web", { key = "web", variant = "default", size = "sm", actions = { click = "web" } }))

	local kids = { ui.row(top) }
	local body
	if state.tab == "now" then
		body = now_view(state)
	elseif state.tab == "crons" then
		body = crons_view(state)
	else
		body = machines_view(state)
	end
	for _, k in ipairs(body) do
		table.insert(kids, k)
	end
	return ui.col(kids)
end

local HINT = {
	now = "Sync shows the plan first · Refresh reloads this tab",
	crons = "Actions on launchd jobs · Log copies a tail command",
	machines = "Fix shows what it runs first",
}

local function dock_view(state)
	local lines = {}
	if state.note ~= "" then
		table.insert(lines, ui.text({ ui.span(state.note, "muted") }))
	end
	table.insert(lines, ui.text({ ui.span(HINT[state.tab], "muted") }))
	return ui.col({ ui.lines(lines) })
end

-- Block -----------------------------------------------------------------------

local function parse_args(args)
	local bin, config = "tackroom", ""
	if type(args) == "table" then
		for i = 1, #args - 1, 2 do
			if args[i] == "--bin" then
				bin = args[i + 1]
			elseif args[i] == "--config" then
				config = args[i + 1]
			end
		end
	end
	return resolve_bin(bin), config
end

local function define(id, first_tab)
	tern.block.define(id, {
		init = function(cx, args, saved)
			local previous = running[cx.pane]
			if previous then
				retire(previous)
			end
			local bin, config = parse_args(args)
			local tab = first_tab
			if type(saved) == "table" and TAB_NAME[saved.tab] then
				tab = saved.tab
			end
			local state = {
				cx = cx,
				bin = bin,
				config = config,
				tab = tab,
				dash = { loading = false },
				crons = { loading = false },
				hosts = { loading = false },
				plan = nil,
				fix = nil,
				confirm_delete = nil,
				busy = "",
				note = "",
				timer = nil,
			}
			running[cx.pane] = state
			load_tab(state)
			poll(state)
			return state
		end,

		title = function(state)
			local n = tab_badge(state, "now")
			if n then
				return "tackroom (" .. n .. ")"
			end
			return "tackroom"
		end,

		save = function(state)
			return { tab = state.tab }
		end,

		view = function(state, cx)
			return { main = main_view(state), dock = dock_view(state) }
		end,

		event = function(state, ev, cx)
			if ev.ev ~= "action" then
				return
			end
			local name = ev.act or ""
			if name == "tab" and TAB_NAME[ev.value] then
				state.tab = ev.value
				local slot = state[TAB_SOURCE[state.tab]]
				if not slot.data or not slot.at or os.time() - slot.at > POLL_S then
					load_tab(state)
				end
				pcall(function()
					cx:save()
				end)
				render(state)
			elseif name == "refresh" then
				load_tab(state)
			elseif name == "web" then
				open_web(state)
			elseif name == "plan_load" then
				load_plan(state)
			elseif name == "plan_apply" then
				apply_plan(state)
			elseif name == "plan_cancel" then
				state.plan = nil
				render(state)
			elseif name == "fix" and ev.item then
				fix_preview(state, ev.item)
			elseif name == "fix_apply" then
				fix_apply(state)
			elseif name == "fix_cancel" then
				state.fix = nil
				render(state)
			elseif name == "delete_apply" and state.confirm_delete then
				cron_remove(state, state.confirm_delete.job)
			elseif name == "delete_cancel" then
				state.confirm_delete = nil
				render(state)
			elseif name == "edit_web" then
				open_web(state)
			elseif name == "delete_ask" then
				local job = job_by_key(state, ev.item)
				if job and job.editable == true then
					state.confirm_delete = { job = job, error = nil }
					render(state)
				end
			elseif name == "run" or name == "pause" or name == "resume" or name == "log" then
				local job = job_by_key(state, ev.item)
				if job and name == "log" then
					copy_log(state, job, cx)
				elseif job then
					cron_act(state, job, name)
				end
			end
		end,
	})
end

-- `tackroom` is the whole panel; `crons` is the same panel opening on Crons,
-- kept under its old id so a layout saved with the old block still opens.
define("tackroom", "now")
define("crons", "crons")
