// tackroom in bb: the server side of the tackroom tab. It reads the same
// CLI documents the other panels read and acts through the same verbs:
//   overview   `dash --json` (health, counts, harnesses, machines) and
//              `cron collect` (every job), read together
//   plan       `sync --dry-run --json`, which writes and fetches nothing
//   sync       `sync --plan-digest=...`, so only the plan shown applies
//   cron       `cron run|pause|resume --host --source ID`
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
  schedule: z.string().nullish(),
  schedule_text: z.string().nullish(),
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
  schedule: z.string(),
  lastRun: z.string(),
  result: z.string(),
  problems: z.array(z.string()),
  command: z.string(),
  log: z.string(),
  verbs: z.array(verbSchema),
});

const overviewSchema = z.object({
  dash: dashSchema.nullable(),
  dashError: z.string(),
  jobs: z.array(jobSchema).nullable(),
  cronError: z.string(),
  loadedAt: z.string(),
});

const planSchema = z.object({
  synced: z.boolean(),
  lines: z.array(z.string()),
  destructive: z.array(z.string()),
  digest: z.string(),
});

const resultSchema = z.object({ ok: z.boolean(), message: z.string() });

// A value that goes on tackroom's command line after its flags: never one
// that reads as a flag.
const operand = z
  .string()
  .min(1)
  .max(200)
  .refine((value) => !value.startsWith("-"), "must not start with -");

export const rpcContract = defineRpcContract({
  overview: {
    input: z.object({ refresh: z.boolean() }).strict(),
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
});

export type Overview = z.infer<typeof overviewSchema>;
export type Dash = z.infer<typeof dashSchema>;
export type Job = z.infer<typeof jobSchema>;
export type Plan = z.infer<typeof planSchema>;

// A launchd job that is off offers Resume, as in the web view; other sources
// are read-only.
const OFF = ["disabled", "not_loaded"];
// An overview younger than this is shown again instead of collected again,
// so moving between threads does not probe every host each time.
const FRESH_MS = 60_000;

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
    schedule: raw.schedule_text || raw.schedule || "",
    lastRun: raw.last_run ?? "",
    result:
      raw.last_exit != null ? `exit ${raw.last_exit}` : (raw.last_status ?? ""),
    problems: raw.problems ?? [],
    command: raw.command ?? "",
    log: raw.log ?? "",
    verbs,
  };
}

export default async function plugin(bb: BbPluginApi) {
  const settings = bb.settings.define({
    tackroom: {
      type: "string",
      label: "tackroom program",
      description:
        "The tackroom to run on the bb host: a name on its PATH or a full path.",
      default: "tackroom",
    },
    config: {
      type: "string",
      label: "Config file",
      description:
        "Full path of a tackroom.yaml other than the default. Empty uses $TACKROOM_HOME or ~/.agents.",
      default: "",
    },
  });

  const host = bb.hosts.experimental_client({ contract: hostContract });

  // args is [command, verb or flag, ...]; --config goes right after those
  // two, because the cron verbs take their flags before the job id.
  async function tackroom(args: string[], timeoutMs: number): Promise<Ran> {
    const { tackroom: bin, config } = await settings.get();
    const { primaryHostId } = await bb.sdk.system.config();
    if (primaryHostId === null)
      throw new Error("bb has no machine of its own to run tackroom on");

    return host.call(
      "run",
      {
        bin: bin || "tackroom",
        args: [
          ...args.slice(0, 2),
          ...(config ? ["--config", config] : []),
          ...args.slice(2),
        ],
        timeoutMs,
      },
      { hostId: primaryHostId, timeoutMs: timeoutMs + 10_000 },
    );
  }

  // `dash --json` exits 0 whenever it could print the document.
  async function readDash() {
    const ran = await tackroom(["dash", "--json"], 240_000);
    if (ran.exitCode !== 0) throw new Error(lastLine(ran));

    return dashSchema.parse(JSON.parse(ran.stdout));
  }

  // The jobs of the last collect. An action runs only on one of them, as the
  // dash runs a job only while it is still in the last scan. Only a collect
  // of the current generation sets them: one that started before an action
  // must not bring back the verbs from before it.
  let scanned: Job[] = [];

  async function readJobs(started: number) {
    try {
      const ran = await tackroom(["cron", "collect"], 240_000);
      if (ran.exitCode !== 0) throw new Error(lastLine(ran));
      const collected = z
        .object({ jobs: z.array(collectedJobSchema).nullish() })
        .parse(JSON.parse(ran.stdout));
      const jobs = (collected.jobs ?? []).map(toJob);
      if (generation === started) scanned = jobs;

      return jobs;
    } catch (error) {
      // The tab shows no jobs then, so none takes an action.
      if (generation === started) scanned = [];
      throw error;
    }
  }

  async function load(started: number): Promise<Overview> {
    const [dash, jobs] = await Promise.allSettled([
      readDash(),
      readJobs(started),
    ]);

    return {
      dash: dash.status === "fulfilled" ? dash.value : null,
      dashError: dash.status === "rejected" ? message(dash.reason) : "",
      jobs: jobs.status === "fulfilled" ? jobs.value : null,
      cronError: jobs.status === "rejected" ? message(jobs.reason) : "",
      loadedAt: new Date().toISOString(),
    };
  }

  // One load at a time serves every tab that asks while it runs, and for a
  // minute after it finishes; Refresh skips that minute. A sync, an action
  // or a settings change starts a new generation, and nothing loaded before
  // it is kept.
  let generation = 0;
  let cached: { at: number; value: Overview } | null = null;
  let running: Promise<Overview> | null = null;

  function overview(refresh: boolean): Promise<Overview> {
    if (!refresh && cached && Date.now() - cached.at <= FRESH_MS)
      return Promise.resolve(cached.value);
    if (running) return running;
    const started = generation;
    const promise = load(started)
      .then((value) => {
        if (generation === started) cached = { at: Date.now(), value };

        return value;
      })
      .finally(() => {
        if (running === promise) running = null;
      });
    running = promise;

    return promise;
  }

  function invalidate() {
    generation += 1;
    cached = null;
    running = null;
  }

  settings.onChange(invalidate);

  bb.rpc.register(rpcContract, {
    overview: ({ refresh }) => overview(refresh),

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
        // --plan-digest=... stays one argument: --config goes after it.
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
  });
}
