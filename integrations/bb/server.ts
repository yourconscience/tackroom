// tackroom in bb: the server side of the tackroom tab. It reads the same
// CLI documents the other panels read and acts through the same verbs:
//   overview   `dash --json` (health, counts, harnesses, machines) and
//              `cron collect` (every job), read together
//   plan       `sync --dry-run --json`, which writes and fetches nothing
//   sync       `sync --plan-digest=...`, so only the plan shown applies
//   cron       `cron run|pause|resume --host --source ID`
//   cronJob    `cron add|edit|remove` for owned jobs declared in crons.jobs
//   inventory  `config inventory` (skills, roles, MCP servers, hooks) and
//              `skill sources --json` (pinned external sources)
//   mcp        `config set mcp_servers/NAME/enabled BOOL`; a sync applies it
//   hosts      `hosts --json` (every machine, with whether a fix can run)
//   fix        `hosts fix HOST [--dry-run]`, only where the last scan said so
//   changes    `git status --short` in this machine's config root
// With Failure alerts on, it also takes that overview on a schedule and sends
// a bb notification for what started failing since the last one.
// tackroom itself runs on the bb host through host.ts, never in the browser.
import { defineRpcContract, type BbPluginApi } from "@get-bb/plugin-sdk";
import { z } from "zod";
import { hostContract } from "./contract.js";

const dashSchema = z.object({
  level: z.string(),
  title: z.string(),
  notes: z.array(z.string()),
  counts: z.object({
    skills: z.number().nullable(),
    roles: z.number().nullable(),
    mcp: z.number().nullable(),
    hooks: z.number().nullable(),
    crons: z.number().nullable(),
  }),
  harnesses: z.object({
    synced: z.number(),
    needs_sync: z.array(z.string()),
    broken: z.array(z.string()),
  }),
  machines: z.array(
    z.object({ host: z.string(), health: z.string(), summary: z.string() }),
  ),
  checked_at: z.string(),
});

// One job of `cron collect`, as it prints it.
const collectedJobSchema = z.object({
  host: z.string(),
  source: z.string(),
  id: z.string(),
  health: z.string(),
  short_name: z.string().nullish(),
  state: z.string().nullish(),
  unit: z.string().nullish(),
  owned: z.boolean().nullish(),
  editable: z.boolean().nullish(),
  edit_note: z.string().nullish(),
  schedule: z.string().nullish(),
  schedule_text: z.string().nullish(),
  declared_schedule: z.string().nullish(),
  declared_command: z.array(z.string()).nullish(),
  effect: z.string().nullish(),
  output: z.string().nullish(),
  last_run: z.string().nullish(),
  last_exit: z.number().nullish(),
  last_status: z.string().nullish(),
  problems: z.array(z.string()).nullish(),
  command: z.string().nullish(),
  log: z.string().nullish(),
});

const verbSchema = z.enum(["run", "pause", "resume"]);

const jobSchema = z.object({
  host: z.string(),
  source: z.string(),
  id: z.string(),
  name: z.string(),
  health: z.string(),
  owned: z.boolean(),
  editable: z.boolean(),
  editNote: z.string(),
  schedule: z.string(),
  declaredSchedule: z.string(),
  declaredCommand: z.array(z.string()),
  effect: z.string(),
  output: z.string(),
  lastRun: z.string(),
  result: z.string(),
  problems: z.array(z.string()),
  command: z.string(),
  log: z.string(),
  verbs: z.array(verbSchema),
});

const cliErrorSchema = z.object({
  count: z.number(),
  command: z.string(),
  code: z.string(),
  token: z.string(),
  lastSeen: z.string(),
});

const overviewSchema = z.object({
  // The bb host tackroom runs on, so the tab can open a job's log there.
  hostId: z.string().nullable(),
  hostName: z.string().optional().default(""),
  dash: dashSchema.nullable(),
  dashError: z.string(),
  jobs: z.array(jobSchema).nullable(),
  cronError: z.string(),
  cliErrors: z.array(cliErrorSchema).optional().default([]),
  loadedAt: z.string(),
  // This is the last answer while a newer one loads: a probe of an
  // unreachable machine waits out ssh's 10 s connect timeout.
  updating: z.boolean(),
});

const planSchema = z.object({
  synced: z.boolean(),
  lines: z.array(z.string()),
  destructive: z.array(z.string()),
  digest: z.string(),
});

const resultSchema = z.object({ ok: z.boolean(), message: z.string() });

// `config inventory` and `skill sources --json`, as far as the tab shows them.
const inventorySchema = z.object({
  skills: z.array(
    z.object({
      name: z.string(),
      origin: z.string(),
      description: z.string(),
    }),
  ),
  roles: z.array(z.string()),
  mcp: z.array(
    z.object({ name: z.string(), enabled: z.boolean(), targets: z.array(z.string()) }),
  ),
  hooks: z.array(
    z.object({ name: z.string(), enabled: z.boolean(), event: z.string() }),
  ),
  sources: z.array(
    z.object({
      name: z.string(),
      url: z.string(),
      commit: z.string(),
      skills: z.array(z.string()),
    }),
  ),
});

// One machine of `hosts --json`.
const machineSchema = z.object({
  host: z.string(),
  health: z.string(),
  summary: z.string(),
  reachable: z.boolean(),
  version: z.string(),
  commit: z.string(),
  relation: z.string(),
  dirty: z.number(),
  outOfSync: z.array(z.string()),
  configRoot: z.string(),
  canFix: z.boolean(),
});

// A value that goes on tackroom's command line after its flags: never one
// that reads as a flag.
const operand = z
  .string()
  .min(1)
  .max(200)
  .refine((value) => !value.startsWith("-"), "must not start with -");

export const rpcContract = defineRpcContract({
  overview: {
    // wait: answer only once a load that is running, or one this call
    // starts, has finished.
    input: z.object({ refresh: z.boolean(), wait: z.boolean() }).strict(),
    output: overviewSchema,
  },
  plan: { input: z.null(), output: planSchema },
  sync: {
    input: z.object({ digest: z.string().regex(/^[0-9A-Za-z]+$/) }).strict(),
    output: resultSchema,
  },
  cron: {
    input: z
      .object({ verb: verbSchema, host: operand, source: operand, id: operand })
      .strict(),
    output: resultSchema,
  },
  cronJob: {
    input: z
      .object({
        action: z.enum(["add", "edit", "remove"]),
        id: operand,
        schedule: z.string().max(200).optional(),
        command: z.array(z.string().max(1000)).max(64).optional(),
        effect: z.string().max(500).optional(),
        output: z.string().max(500).optional(),
        local: z.boolean().optional(),
      })
      .strict(),
    output: resultSchema,
  },
  inventory: { input: z.null(), output: inventorySchema },
  mcp: {
    input: z.object({ name: operand, enabled: z.boolean() }).strict(),
    output: resultSchema,
  },
  hosts: { input: z.null(), output: z.array(machineSchema) },
  fix: {
    // shown: the preview the user saw; the fix runs only while it is still
    // the plan, and otherwise the new preview comes back to review.
    input: z
      .object({ host: operand, dryRun: z.boolean(), shown: z.string().max(4000) })
      .strict(),
    output: resultSchema.extend({ preview: z.string() }),
  },
  changes: {
    input: z.null(),
    output: z.object({ root: z.string(), lines: z.array(z.string()) }),
  },
  logTail: {
    input: z
      .object({
        host: operand,
        source: operand,
        id: operand,
        lines: z.number().int().min(1).max(200).optional(),
      })
      .strict(),
    output: z.object({
      logPath: z.string(),
      text: z.string(),
      truncated: z.boolean(),
    }),
  },
});

export type Overview = z.infer<typeof overviewSchema>;
export type CliError = z.infer<typeof cliErrorSchema>;
export type Inventory = z.infer<typeof inventorySchema>;
export type Machine = z.infer<typeof machineSchema>;
export type Dash = z.infer<typeof dashSchema>;
export type Job = z.infer<typeof jobSchema>;
export type Plan = z.infer<typeof planSchema>;

// A launchd job that is off offers Resume, as in the web view; other sources
// are read-only.
const OFF = ["disabled", "not_loaded"];
// An overview younger than this is shown again instead of collected again,
// so opening the page does not probe SSH hosts repeatedly.
const FRESH_MS = 5 * 60_000;

// Minutes between background checks, by the Failure alerts setting.
const ALERTS = { off: 0, "15m": 15, "1h": 60, "4h": 240 };

type Ran = { exitCode: number; stdout: string; stderr: string };

const lastLine = (ran: Ran) =>
  (ran.stderr.trim() || ran.stdout.trim()).split("\n").pop() ||
  `exit ${ran.exitCode}`;

const message = (error: unknown) =>
  error instanceof Error ? error.message : String(error);

function toJob(raw: z.infer<typeof collectedJobSchema>): Job {
  const verbs: Job["verbs"] =
    raw.source === "launchd" && raw.unit
      ? OFF.includes(raw.state ?? "")
        ? ["resume"]
        : ["run", "pause"]
      : [];

  return {
    host: raw.host,
    source: raw.source,
    id: raw.id,
    name: raw.short_name || raw.id,
    health: raw.health,
    owned: raw.owned === true,
    editable: raw.editable === true,
    editNote: raw.edit_note ?? "",
    schedule: raw.schedule_text || raw.schedule || "",
    declaredSchedule: raw.declared_schedule ?? "",
    declaredCommand: raw.declared_command ?? [],
    effect: raw.effect ?? "",
    output: raw.output ?? "",
    lastRun: raw.last_run ?? "",
    result:
      raw.last_exit != null ? `exit ${raw.last_exit}` : (raw.last_status ?? ""),
    problems: raw.problems ?? [],
    command: raw.command ?? "",
    log: raw.log ?? "",
    verbs,
  };
}

// What an alert reports: a harness sync cannot write, a machine that fails, and
// a cron job that fails or failed its last run. A machine that does not answer
// has the health "offline": a sleeping laptop is not a failure.
function failures({ hostName: localHost, dash, jobs, dashError, cronError }: Overview) {
  const localLabel = localHost || "bb host";
  const found: Record<string, string> = {};
  if (dash === null || jobs === null)
    found["tackroom"] = `tackroom did not answer: ${dashError || cronError}`;
  for (const name of dash?.harnesses.broken ?? [])
    found[`harness:${name}`] = `${name}: conflict or unreadable config`;
  for (const { host, health, summary } of dash?.machines ?? [])
    if (health === "fail")
      found[`machine:${host}`] = `${host === "local" ? localLabel : host}: ${summary}`;
  for (const job of jobs ?? [])
    if (job.health === "fail" || job.health === "warn")
      found[`job:${job.host}/${job.source}/${job.id}`] =
        `${job.name}${job.host === "local" ? ` on ${localLabel}` : ` on ${job.host}`}: ${job.problems[0] || job.result || "failed"}`;

  return found;
}

export default async function plugin(bb: BbPluginApi) {
  const settings = bb.settings.define({
    alerts: {
      type: "select",
      label: "Failure alerts",
      description:
        "Checks tackroom in the background and sends a bb notification, on your phone too, when a cron job, a harness or a machine starts failing. A machine that is only offline does not count.",
      options: ["off", "15m", "1h", "4h"],
      experimental_optionLabels: {
        off: "Off",
        "15m": "Check every 15 minutes",
        "1h": "Check every hour",
        "4h": "Check every 4 hours",
      },
      default: "off",
    },
  });

  const host = bb.hosts.experimental_client({ contract: hostContract });

  async function run(bin: string, args: string[], timeoutMs: number): Promise<Ran> {
    const { primaryHostId } = await bb.sdk.system.config();
    if (primaryHostId === null)
      throw new Error("bb has no machine of its own to run tackroom on");

    return host.call(
      "run",
      { bin, args, timeoutMs },
      { hostId: primaryHostId, timeoutMs: timeoutMs + 10_000 },
    );
  }

  const tackroom = (args: string[], timeoutMs: number) =>
    run("tackroom", args, timeoutMs);

  // tackroom's JSON answer, or its own message as the error.
  async function json(args: string[], timeoutMs: number): Promise<unknown> {
    const ran = await tackroom(args, timeoutMs);
    if (ran.exitCode !== 0) throw new Error(lastLine(ran));

    return JSON.parse(ran.stdout);
  }

  // `dash --json` exits 0 whenever it could print the document.
  async function readDash() {
    const ran = await tackroom(["dash", "--json"], 240_000);
    if (ran.exitCode !== 0) throw new Error(lastLine(ran));

    return dashSchema.parse(JSON.parse(ran.stdout));
  }

  // The jobs of the last collect and the host they came from. An action runs
  // only on one of them, as the dash runs a job only while it is still in the
  // last scan. Only a collect of the current generation sets them: one that
  // started before an action must not bring back the verbs from before it.
  let scanned: Job[] = [];
  let scannedHostId: string | null = null;

  async function readJobs(started: number, primaryHostId: string | null) {
    try {
      const ran = await tackroom(["cron", "collect"], 240_000);
      if (ran.exitCode !== 0) throw new Error(lastLine(ran));
      const collected = z
        .object({ jobs: z.array(collectedJobSchema).nullish() })
        .parse(JSON.parse(ran.stdout));
      const jobs = (collected.jobs ?? []).map(toJob);
      if (generation === started) {
        scanned = jobs;
        scannedHostId = primaryHostId;
      }

      return jobs;
    } catch (error) {
      // The tab shows no jobs then, so none takes an action.
      if (generation === started) {
        scanned = [];
        scannedHostId = null;
      }
      throw error;
    }
  }

  async function readCliErrors(): Promise<CliError[]> {
    try {
      const ran = await run("bb", ["diagnostics", "cli-errors"], 15_000);
      if (ran.exitCode !== 0) return [];
      const rows: CliError[] = [];
      for (const line of ran.stdout.split("\n")) {
        const trimmed = line.trim();
        if (!trimmed || trimmed.startsWith("Count") || trimmed.startsWith("---")) continue;
        const cols = trimmed.split(/\s{2,}/);
        if (cols.length < 4) continue;
        const count = Number.parseInt(cols[0], 10);
        if (Number.isNaN(count)) continue;
        const hasToken = cols.length >= 5;
        rows.push({
          count,
          command: cols[1] ?? "",
          code: cols[2] ?? "",
          token: hasToken ? (cols[3] ?? "") : "",
          lastSeen: hasToken ? (cols[4] ?? "") : (cols[3] ?? ""),
        });
      }
      return rows.slice(0, 10);
    } catch {
      return [];
    }
  }

  let cachedHostId: string | null = null;
  let cachedHostName = "";

  async function readHostName(primaryHostId: string | null): Promise<string> {
    if (primaryHostId === null) {
      cachedHostId = null;
      cachedHostName = "";
      return "";
    }
    if (cachedHostId === primaryHostId && cachedHostName) return cachedHostName;
    try {
      const res = await host.call("info", null, { hostId: primaryHostId, timeoutMs: 5_000 });
      cachedHostId = primaryHostId;
      cachedHostName = res.hostName.trim();
      return cachedHostName;
    } catch {
      return "";
    }
  }

  async function load(started: number): Promise<Overview> {
    const { primaryHostId } = await bb.sdk.system.config();
    const [dash, jobs, cliErrors, localHostName] = await Promise.allSettled([
      readDash(),
      readJobs(started, primaryHostId),
      readCliErrors(),
      readHostName(primaryHostId),
    ]);

    return {
      hostId: primaryHostId,
      hostName: localHostName.status === "fulfilled" ? localHostName.value : "",
      dash: dash.status === "fulfilled" ? dash.value : null,
      dashError: dash.status === "rejected" ? message(dash.reason) : "",
      jobs: jobs.status === "fulfilled" ? jobs.value : null,
      cronError: jobs.status === "rejected" ? message(jobs.reason) : "",
      cliErrors: cliErrors.status === "fulfilled" ? cliErrors.value : [],
      loadedAt: new Date().toISOString(),
      updating: false,
    };
  }

  // One load at a time serves every view that asks while it runs. The last
  // answer is kept, on disk too, and shown at once: as it is for five minutes
  // (when the primary host matches), after that marked as updating while a new
  // load runs. Refresh skips the TTL. A sync or an action starts a new
  // generation: what loaded before it is shown only as updating, never as current.
  const KEY = "overview";
  let generation = 0;
  let cached: { at: number; generation: number; hostId: string | null; value: Overview } | null = null;
  let running: Promise<Overview> | null = null;

  const saved = overviewSchema.safeParse(
    await bb.storage.kv.get(KEY).catch(() => undefined),
  );
  if (saved.success) cached = { at: 0, generation: -1, hostId: saved.data.hostId, value: saved.data };

  function start(): Promise<Overview> {
    if (running) return running;
    const started = generation;
    const promise = load(started)
      .then((value) => {
        if (generation === started) {
          cached = { at: Date.now(), generation: started, hostId: value.hostId, value };
          bb.storage.kv.set(KEY, value).catch(() => {});
        }

        return value;
      })
      .finally(() => {
        if (running === promise) running = null;
      });
    running = promise;

    return promise;
  }

  async function overview(refresh: boolean, wait: boolean): Promise<Overview> {
    const { primaryHostId } = await bb.sdk.system.config();
    const sameHost = cached?.hostId === primaryHostId;
    if (
      !refresh &&
      !(wait && running) &&
      sameHost &&
      cached?.generation === generation &&
      Date.now() - cached.at <= FRESH_MS
    )
      return cached.value;
    const loading = start();
    if (wait || cached === null || !sameHost) return loading;
    loading.catch(() => {});

    return { ...cached.value, updating: true };
  }

  function invalidate() {
    generation += 1;
    running = null;
    scanned = [];
    scannedHostId = null;
  }

  // Warm the answer when bb starts, so the first tab opened has it.
  start().catch(() => {});

  // What the last alert check found failing. A failure is reported once, and
  // again only after a check found it gone. Turning alerts off forgets it.
  const FAILING = "failing";
  let alertedAt = 0;

  settings.onChange(({ alerts }) => {
    if (alerts !== "off") return;
    alertedAt = 0;
    bb.storage.kv.delete(FAILING).catch(() => {});
  });

  bb.background.schedule("alerts", "*/15 * * * *", async () => {
    const { alerts } = await settings.get();
    const minutes = ALERTS[alerts as keyof typeof ALERTS];
    // Half a minute of slack: a tick can come slightly early.
    if (!minutes || Date.now() - alertedAt < minutes * 60_000 - 30_000) return;

    alertedAt = Date.now();
    const before = (await bb.storage.kv.get<string[]>(FAILING)) ?? [];
    const value = await overview(false, true);
    const found = failures(value);
    const fresh = Object.keys(found).filter((key) => !before.includes(key));
    if (fresh.length > 0) {
      const { channels } = await bb.sdk.plugins.callRpc({
        pluginId: "push-notifications",
        method: "notifications.send",
        input: {
          title: `tackroom: ${fresh.length} new failure${fresh.length === 1 ? "" : "s"}`,
          body: fresh.map((key) => found[key]).join("\n"),
        },
        outputSchema: z.object({ channels: z.array(z.string()) }),
      });
      // Not saved as reported then, so the next check sends it again.
      if (channels.length === 0)
        throw new Error("No bb notification channel took the alert");
    }
    // Without a full answer, what failed before is unknown, not fixed.
    const known = value.dash && value.jobs ? [] : before;
    await bb.storage.kv.set(FAILING, [...new Set([...known, ...Object.keys(found)])]);
  });

  // As with jobs, a change goes only to what the tab was last shown: an MCP
  // server from the last inventory, a machine whose last scan offered a fix.
  let servers: string[] = [];
  let machines: Machine[] = [];

  async function readInventory(): Promise<Inventory> {
    const [inventory, sources] = await Promise.all([
      json(["config", "inventory"], 120_000),
      json(["skill", "sources", "--json"], 120_000),
    ]);
    const named = z.object({ name: z.string() });
    const inv = z
      .object({
        skills: z
          .array(named.extend({ origin: z.string().nullish(), description: z.string().nullish() }))
          .nullish(),
        roles: z.array(named).nullish(),
        mcp: z
          .array(named.extend({ enabled: z.boolean(), targets: z.array(z.string()).nullish() }))
          .nullish(),
        hooks: z
          .array(named.extend({ enabled: z.boolean(), event: z.string().nullish() }))
          .nullish(),
      })
      .parse(inventory);
    const src = z
      .object({
        configured: z
          .array(
            named.extend({
              url: z.string().nullish(),
              commit: z.string().nullish(),
              skills: z.array(z.string()).nullish(),
            }),
          )
          .nullish(),
      })
      .parse(sources);
    const mcp = (inv.mcp ?? []).map((server) => ({
      name: server.name,
      enabled: server.enabled,
      targets: server.targets ?? [],
    }));
    servers = mcp.map((server) => server.name);

    return {
      skills: (inv.skills ?? []).map((skill) => ({
        name: skill.name,
        origin: skill.origin ?? "",
        description: skill.description ?? "",
      })),
      roles: (inv.roles ?? []).map((role) => role.name),
      mcp,
      hooks: (inv.hooks ?? []).map((hook) => ({
        name: hook.name,
        enabled: hook.enabled,
        event: hook.event ?? "",
      })),
      sources: (src.configured ?? []).map((source) => ({
        name: source.name,
        url: source.url ?? "",
        commit: (source.commit ?? "").slice(0, 7),
        skills: source.skills ?? [],
      })),
    };
  }

  async function readHosts(only: string[]): Promise<Machine[]> {
    const answer = z
      .object({
        hosts: z
          .array(
            z.object({
              host: z.string(),
              health: z.string(),
              summary: z.string(),
              reachable: z.boolean(),
              version: z.string().nullish(),
              commit: z.string().nullish(),
              relation: z.string().nullish(),
              dirty: z.number().nullish(),
              out_of_sync: z.array(z.object({ name: z.string() })).nullish(),
              config_root: z.string().nullish(),
              fix_runnable: z.boolean().nullish(),
            }),
          )
          .nullish(),
      })
      // Flags go before the host names: Go stops reading flags at the first.
      .parse(await json(["hosts", "--json", ...only], 240_000));

    return (answer.hosts ?? []).map((m) => ({
      host: m.host,
      health: m.health,
      summary: m.summary,
      reachable: m.reachable,
      version: m.version ?? "",
      commit: (m.commit ?? "").slice(0, 7),
      relation: m.relation ?? "",
      dirty: m.dirty ?? 0,
      outOfSync: (m.out_of_sync ?? []).map((agent) => agent.name),
      configRoot: m.config_root ?? "",
      canFix: m.fix_runnable === true,
    }));
  }

  bb.rpc.register(rpcContract, {
    overview: ({ refresh, wait }) => overview(refresh, wait),

    plan: async () => {
      const ran = await tackroom(["sync", "--dry-run", "--json"], 120_000);
      if (ran.exitCode !== 0) throw new Error(lastLine(ran));
      const plan = z
        .object({
          synced: z.boolean(),
          plan: z.array(z.string()).nullish(),
          destructive: z.array(z.string()).nullish(),
          plan_digest: z.string().nullish(),
        })
        .parse(JSON.parse(ran.stdout));
      // tackroom 2.6 added the digest; without it nothing can be applied.
      if (!plan.plan_digest)
        throw new Error("Update tackroom to 2.6 or newer to sync from bb.");

      return {
        synced: plan.synced,
        lines: plan.plan ?? [],
        destructive: plan.destructive ?? [],
        digest: plan.plan_digest,
      };
    },

    // tackroom runs the dry run again and syncs only while its digest is the
    // one shown and the config is unchanged; otherwise it refuses and
    // changes nothing.
    sync: async ({ digest }) => {
      try {
        const ran = await tackroom(["sync", `--plan-digest=${digest}`], 240_000);

        return ran.exitCode === 0
          ? { ok: true, message: "Synced" }
          : {
              ok: false,
              message: (
                ran.stderr.trim() ||
                ran.stdout.trim() ||
                `exit ${ran.exitCode}`
              ).slice(0, 500),
            };
      } finally {
        // Either way: a failed apply can leave the config or the agents changed.
        invalidate();
      }
    },

    cron: async ({ verb, host: jobHost, source, id }) => {
      const job = scanned.find(
        (j) => j.host === jobHost && j.source === source && j.id === id,
      );
      if (!job?.verbs.includes(verb))
        return {
          ok: false,
          message: `${id} on ${jobHost} has no ${verb} in the last scan. Refresh and try again.`,
        };
      try {
        const ran = await tackroom(
          ["cron", verb, "--host", jobHost, "--source", source, id],
          120_000,
        );

        return ran.exitCode === 0
          ? { ok: true, message: "" }
          : { ok: false, message: lastLine(ran) };
      } finally {
        invalidate();
      }
    },

    cronJob: async ({ action, id, schedule, command, effect, output, local }) => {
      if (action !== "add" && !scanned.some((j) => j.id === id && j.editable)) {
        return {
          ok: false,
          message: `${id} is not editable in the last scan. Refresh and try again.`,
        };
      }
      const args = ["cron", action];
      if (action === "add" && local) args.push("--local");
      if (schedule !== undefined) args.push("--schedule", schedule);
      if (command !== undefined && command.length > 0) {
        args.push("--command", command[0]);
        for (const a of command.slice(1)) args.push("--arg", a);
      }
      if (effect !== undefined) args.push("--effect", effect);
      if (output !== undefined) args.push("--output", output);
      args.push(id);
      try {
        const ran = await tackroom(args, 150_000);
        return ran.exitCode === 0
          ? { ok: true, message: "" }
          : {
              ok: false,
              message: (
                ran.stderr.trim() ||
                ran.stdout.trim() ||
                `exit ${ran.exitCode}`
              ).slice(0, 500),
            };
      } finally {
        invalidate();
      }
    },

    inventory: () => readInventory(),

    // Only the config changes here; the tab then shows the sync plan, and
    // nothing reaches an agent until that plan is applied.
    mcp: async ({ name, enabled }) => {
      if (!servers.includes(name))
        return { ok: false, message: `${name} is not in the last inventory. Refresh and try again.` };
      try {
        const ran = await tackroom(
          ["config", "set", `mcp_servers/${name}/enabled`, String(enabled)],
          60_000,
        );

        return ran.exitCode === 0
          ? { ok: true, message: "" }
          : { ok: false, message: lastLine(ran) };
      } finally {
        invalidate();
      }
    },

    hosts: async () => {
      machines = await readHosts([]);

      return machines;
    },

    // `hosts fix` sets up, pulls or syncs on that machine; it never commits
    // or pushes. The dry run prints what it would run.
    fix: async ({ host: name, dryRun, shown }) => {
      if (!machines.find((m) => m.host === name)?.canFix)
        return { ok: false, message: `The last scan had no fix for ${name}. Check again first.`, preview: "" };
      // `hosts fix` works its plan out again on every call, so the apply
      // first checks that the plan is still the one previewed.
      if (!dryRun) {
        const again = await tackroom(["hosts", "fix", "--dry-run", name], 300_000);
        const preview = (again.stdout.trim() || again.stderr.trim()).slice(0, 2000);
        if (again.exitCode !== 0 || preview !== shown.trim())
          return {
            ok: false,
            message: "The fix changed since the preview. Review the new one.",
            preview,
          };
      }
      let ran: Ran;
      try {
        ran = await tackroom(
          ["hosts", "fix", ...(dryRun ? ["--dry-run"] : []), name],
          300_000,
        );
      } finally {
        if (!dryRun) invalidate();
      }
      // A failure gives its reason on stderr, after the plan on stdout.
      const [first, second] = ran.exitCode === 0 ? [ran.stdout, ran.stderr] : [ran.stderr, ran.stdout];
      const text = (first.trim() || second.trim()).slice(0, 2000);

      return { ok: ran.exitCode === 0, message: text || `exit ${ran.exitCode}`, preview: "" };
    },

    // What is uncommitted in this machine's config root, as git lists it.
    changes: async () => {
      const [local] = await readHosts(["local"]);
      if (!local?.configRoot) throw new Error("tackroom did not name a config root");
      const ran = await run(
        "git",
        ["-C", local.configRoot, "status", "--short", "--untracked-files=all"],
        30_000,
      );
      if (ran.exitCode !== 0) throw new Error(lastLine(ran));

      return {
        root: local.configRoot,
        lines: ran.stdout.split("\n").filter(Boolean).slice(0, 200),
      };
    },

    logTail: async ({ host: jobHost, source, id, lines }) => {
      const { primaryHostId } = await bb.sdk.system.config();
      if (primaryHostId === null)
        throw new Error("bb has no machine of its own to read logs on");
      if (scannedHostId !== primaryHostId) {
        throw new Error("The bb host changed since the last scan. Refresh and try again.");
      }
      const job = scanned.find(
        (j) => j.host === jobHost && j.source === source && j.id === id,
      );
      if (!job || job.host !== "local" || !job.log) {
        throw new Error(`No local log file recorded for ${id} in the last scan.`);
      }
      const tail = await host.call(
        "tail",
        { path: job.log, lines: lines ?? 30 },
        { hostId: primaryHostId, timeoutMs: 15_000 },
      );
      return { logPath: job.log, text: tail.text, truncated: tail.truncated };
    },
  });
}
