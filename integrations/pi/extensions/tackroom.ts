import type { ExtensionAPI, ExtensionCommandContext } from "@earendil-works/pi-coding-agent";

// tackroom inside Pi: `/tackroom` lists the sync status and the same
// `tackroom cron collect` JSON the web view and the Herdr panel draw. Picking
// a job shows its details and acts through `tackroom cron run|pause|resume`,
// plus `tackroom cron add|edit|remove` for owned jobs.

type Job = {
  host: string;
  source: string;
  id: string;
  unit?: string;
  state?: string;
  owned?: boolean;
  editable?: boolean;
  edit_note?: string;
  declared_schedule?: string;
  declared_command?: string[];
  effect?: string;
  output?: string;
  last_run?: string;
  last_exit?: number;
  last_status?: string;
  problems?: string[];
  health: string;
  short_name: string;
  schedule_text: string;
};

// A launchd job that is off offers Resume, as in the web view.
const OFF = ["disabled", "not_loaded"];
const ORDER = ["fail", "warn", "idle", "ok", "paused"];
const HEALTH: Record<string, string> = {
  fail: "failing",
  warn: "last run failed",
  idle: "no result",
  ok: "healthy",
  paused: "paused",
};
const VERBS: Record<string, string> = { "Run now": "run", Pause: "pause", Resume: "resume" };
const DONE: Record<string, string> = { run: "Started", pause: "Paused", resume: "Resumed" };

const hostName = (host: string) => (host === "local" ? "This Mac" : host);
const lastLine = (ran: { stdout: string; stderr: string; code: number }) =>
  (ran.stderr || ran.stdout).trim().split("\n").pop() || `exit ${ran.code}`;

function ago(iso: string | undefined) {
  const at = iso ? Date.parse(iso) : NaN;
  if (Number.isNaN(at)) return "-";
  const minutes = Math.round((Date.now() - at) / 60e3);
  if (minutes < 1) return "just now";
  if (minutes < 60) return `${minutes} min ago`;
  const hours = Math.round(minutes / 60);
  return hours < 48 ? `${hours} h ago` : `${Math.round(hours / 24)} d ago`;
}

// Splits a command line into argv, respecting quotes and backslash escapes.
function splitArgs(line: string): string[] {
  const out: string[] = [];
  let cur = "";
  let quote: "'" | '"' | "" = "";
  let inToken = false;
  for (let i = 0; i < line.length; i++) {
    const ch = line[i];
    if (quote) {
      if (ch === quote) quote = "";
      else if (quote === '"' && ch === "\\" && i + 1 < line.length) {
        const next = line[++i];
        cur += next === "n" ? "\n" : next === "t" ? "\t" : next === "r" ? "\r" : next;
      } else cur += ch;
      inToken = true;
    } else if (ch === "'" || ch === '"') {
      quote = ch;
      inToken = true;
    } else if (ch === "\\" && i + 1 < line.length) {
      cur += line[++i];
      inToken = true;
    } else if (/\s/.test(ch)) {
      if (inToken) {
        out.push(cur);
        cur = "";
        inToken = false;
      }
    } else {
      cur += ch;
      inToken = true;
    }
  }
  if (inToken) out.push(cur);
  return out;
}

function formatCommand(cmd: string[] | undefined): string {
  return (cmd ?? []).map((a) => (/[\s"']/.test(a) ? JSON.stringify(a) : a)).join(" ");
}

export default function (pi: ExtensionAPI) {
  // `status --json` exits 1 when a harness is out of sync, 2 on an error.
  async function collect() {
    const [status, crons] = await Promise.all([
      pi.exec("tackroom", ["status", "--json"], { timeout: 60_000 }),
      pi.exec("tackroom", ["cron", "collect"], { timeout: 300_000 }),
    ]);
    if (status.code > 1) throw new Error(lastLine(status));
    if (crons.code !== 0) throw new Error(lastLine(crons));
    const agents: { name: string; detected: boolean; synced: boolean }[] = JSON.parse(status.stdout).agents ?? [];
    const jobs: Job[] = JSON.parse(crons.stdout).jobs ?? [];
    jobs.sort((a, b) => ORDER.indexOf(a.health) - ORDER.indexOf(b.health));
    return { jobs, drifted: agents.filter((a) => a.detected && !a.synced).map((a) => a.name) };
  }

  async function addCron(ctx: ExtensionCommandContext): Promise<boolean> {
    const id = (await ctx.ui.input("Add cron: name (lowercase id)", "nightly-backup"))?.trim();
    if (!id) return false;
    const schedule = (await ctx.ui.input(`Schedule for ${id} (5-field cron)`, "0 9 * * 1-5"))?.trim();
    if (!schedule) return false;
    const cmdLine = (await ctx.ui.input(`Command and args for ${id}`, "/Users/you/.local/bin/tool --flag"))?.trim();
    if (!cmdLine) return false;
    const argv = splitArgs(cmdLine);
    if (argv.length === 0) return false;
    const effect = (await ctx.ui.input(`Effect for ${id} (optional, Esc or empty to skip)`, ""))?.trim() ?? "";
    const output = (await ctx.ui.input(`Output path/glob for ${id} (optional)`, ""))?.trim() ?? "";
    const scope = await ctx.ui.select(`Where to save ${id}?`, [
      "This machine only (tackroom.local.yaml)",
      "Shared across machines (tackroom.yaml)",
      "Cancel",
    ]);
    if (!scope || scope === "Cancel") return false;

    const args = ["cron", "add"];
    if (scope.startsWith("This machine")) args.push("--local");
    args.push("--schedule", schedule, "--command", argv[0]);
    for (const a of argv.slice(1)) args.push("--arg", a);
    if (effect) args.push("--effect", effect);
    if (output) args.push("--output", output);
    args.push(id);

    const ran = await pi.exec("tackroom", args, { timeout: 150_000 });
    if (ran.code === 0) ctx.ui.notify(`Added ${id}`, "info");
    else ctx.ui.notify(`Could not add ${id}: ${lastLine(ran)}`, "error");
    return true;
  }

  async function editCron(ctx: ExtensionCommandContext, job: Job): Promise<boolean> {
    const field = await ctx.ui.select(`Edit ${job.short_name}`, [
      `Schedule (${job.declared_schedule || "-"})`,
      `Command (${formatCommand(job.declared_command) || "-"})`,
      `Effect (${job.effect || "-"})`,
      `Output (${job.output || "-"})`,
      "Back",
    ]);
    if (!field || field === "Back") return false;

    const args = ["cron", "edit"];
    if (field.startsWith("Schedule")) {
      const next = (await ctx.ui.input(`Schedule for ${job.short_name}`, job.declared_schedule || "0 9 * * *"))?.trim();
      if (next === undefined || !next || next === (job.declared_schedule ?? "")) return false;
      args.push("--schedule", next);
    } else if (field.startsWith("Command")) {
      const current = formatCommand(job.declared_command);
      const next = (await ctx.ui.input(`Command and args for ${job.short_name}`, current))?.trim();
      if (next === undefined || !next) return false;
      const argv = splitArgs(next);
      if (argv.length === 0 || argv.join("\n") === (job.declared_command ?? []).join("\n")) return false;
      args.push("--command", argv[0]);
      for (const a of argv.slice(1)) args.push("--arg", a);
    } else if (field.startsWith("Effect")) {
      const next = await ctx.ui.input(`Effect for ${job.short_name} (empty clears it)`, job.effect || "");
      if (next === undefined || next.trim() === (job.effect ?? "")) return false;
      args.push("--effect", next.trim());
    } else if (field.startsWith("Output")) {
      const next = await ctx.ui.input(`Output for ${job.short_name} (empty clears it)`, job.output || "");
      if (next === undefined || next.trim() === (job.output ?? "")) return false;
      args.push("--output", next.trim());
    }
    args.push(job.id);

    const ran = await pi.exec("tackroom", args, { timeout: 150_000 });
    if (ran.code === 0) ctx.ui.notify(`Saved ${job.short_name}`, "info");
    else ctx.ui.notify(`Could not edit ${job.short_name}: ${lastLine(ran)}`, "error");
    return true;
  }

  async function deleteCron(ctx: ExtensionCommandContext, job: Job): Promise<boolean> {
    const ok = await ctx.ui.confirm(
      `Delete ${job.short_name}?`,
      `Removes ${job.id} (${job.declared_schedule || job.schedule_text}) from tackroom config and this machine.`,
    );
    if (!ok) return false;
    const ran = await pi.exec("tackroom", ["cron", "remove", job.id], { timeout: 150_000 });
    if (ran.code === 0) ctx.ui.notify(`Deleted ${job.short_name}`, "info");
    else ctx.ui.notify(`Could not delete ${job.short_name}: ${lastLine(ran)}`, "error");
    return true;
  }

  pi.registerCommand("tackroom", {
    description: "Show tackroom sync status and manage scheduled jobs",
    handler: async (_args, ctx) => {
      if (!ctx.hasUI) return;
      // Collected again only after an action, so Back returns at once.
      let data: Awaited<ReturnType<typeof collect>> | undefined;
      for (;;) {
        try {
          data ??= await collect();
        } catch (error) {
          ctx.ui.notify(`tackroom: ${error instanceof Error ? error.message : String(error)}`, "error");
          return;
        }
        const sync = data.drifted.length ? `out of sync: ${data.drifted.join(", ")} (run tackroom sync)` : "in sync";
        const failing = data.jobs.filter((job) => job.health === "fail").length;

        // The number keeps two jobs with the same name and host apart.
        const rows = data.jobs.map((job, i) => {
          const when = job.health === "paused" ? "paused" : ago(job.last_run);
          return `${i + 1}. ${job.short_name} [${HEALTH[job.health] ?? job.health}] ${hostName(job.host)} · ${job.schedule_text} · ${when}`;
        });
        const picked = await ctx.ui.select(
          `tackroom ${sync} · ${data.jobs.length} jobs, ${failing} failing`,
          ["+ Add cron", ...rows],
        );
        if (!picked) return;
        if (picked === "+ Add cron") {
          if (await addCron(ctx)) data = undefined;
          continue;
        }
        const job = data.jobs[rows.indexOf(picked)];
        if (!job) return;

        const result = job.last_exit != null ? `exit ${job.last_exit}` : job.last_status;
        const title = [job.id, HEALTH[job.health] ?? job.health, result, ...(job.problems ?? [])].filter(Boolean).join(" · ");
        const actions =
          job.source === "launchd" && job.unit ? (OFF.includes(job.state ?? "") ? ["Resume"] : ["Run now", "Pause"]) : [];
        if (job.editable) actions.push("Edit", "Delete");
        const choice = await ctx.ui.select(title, [...actions, "Back"]);
        if (!choice || choice === "Back") continue;

        if (choice === "Edit") {
          if (await editCron(ctx, job)) data = undefined;
          continue;
        }
        if (choice === "Delete") {
          if (await deleteCron(ctx, job)) data = undefined;
          continue;
        }
        const verb = VERBS[choice];
        if (!verb) continue;

        const ran = await pi.exec("tackroom", ["cron", verb, "--host", job.host, "--source", job.source, job.id], {
          timeout: 120_000,
        });
        if (ran.code === 0) ctx.ui.notify(`${DONE[verb]} ${job.short_name}`, "info");
        else ctx.ui.notify(`Could not ${verb} ${job.short_name}: ${lastLine(ran)}`, "error");
        data = undefined;
      }
    },
  });
}
