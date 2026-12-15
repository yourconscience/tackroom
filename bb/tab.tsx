// The tackroom tab: the dash's answer, the harnesses, the machines and the
// crons, with Sync and Run now, Pause and Resume. Every read and action is an
// RPC to server.ts, which runs tackroom on the bb host.
import { useCallback, useEffect, useRef, useState } from "react";
import type { ReactNode } from "react";
import {
  useRpc,
  experimental_InfoList as InfoList,
  experimental_InfoListRow as InfoListRow,
  experimental_InfoSection as InfoSection,
  experimental_useTabVisible as useTabVisible,
} from "@get-bb/plugin-sdk/app";
import { toast } from "sonner";
import type { Dash, Job, Overview, Plan, rpcContract } from "./server";
import { Button } from "@/components/ui/button";
import { Icon } from "@/components/ui/icon";
import { cn } from "@/lib/utils";

type Verb = Job["verbs"][number];
type Review = Plan & { error: string; isStale: boolean };

const ORDER = ["fail", "warn", "idle", "ok", "paused"];
const HEALTH: Record<string, string> = {
  fail: "Failing",
  warn: "Last run failed",
  idle: "No result",
  ok: "Healthy",
  paused: "Paused",
};
const MACHINE: Record<string, string> = {
  ok: "healthy",
  warn: "needs attention",
  fail: "failing",
};
const ICON: Record<string, string> = {
  ok: "CircleCheck",
  warn: "AlertTriangle",
  fail: "CircleX",
  idle: "Circle",
  paused: "Pause",
};
const ICON_TONE: Record<string, string> = {
  ok: "text-success",
  warn: "text-warning",
  fail: "text-destructive",
};
const TEXT_TONE: Record<string, string> = {
  ok: "text-success",
  warn: "text-warning-text",
  fail: "text-destructive-text",
};
// On a phone the panel is a full-screen shelf; its sections become bordered
// cards like the thread's own cards.
const PHONE_CARD =
  "max-md:rounded-xl max-md:border max-md:border-border max-md:px-4 max-md:py-3";
const VERB: Record<Verb, [string, string, string]> = {
  run: ["Run now", "Started", "Play"],
  pause: ["Pause", "Paused", "Pause"],
  resume: ["Resume", "Resumed", "Play"],
};

const message = (error: unknown) =>
  error instanceof Error ? error.message : String(error);
const hostName = (host: string) => (host === "local" ? "This Mac" : host);
const jobKey = (job: Job) => `${job.host}/${job.source}/${job.id}`;
const rank = (health: string) =>
  ORDER.includes(health) ? ORDER.indexOf(health) : ORDER.length;
const plural = (n: number, one: string, many = `${one}s`) =>
  `${n} ${n === 1 ? one : many}`;

function ago(iso: string, now: number) {
  const at = Date.parse(iso);
  if (Number.isNaN(at)) return "";
  const minutes = Math.round((now - at) / 60e3);
  if (minutes < 1) return "just now";
  if (minutes < 60) return `${minutes} min ago`;
  const hours = Math.round(minutes / 60);

  return hours < 48 ? `${hours} h ago` : `${Math.round(hours / 24)} d ago`;
}

function clock(iso: string) {
  const at = new Date(iso);
  const two = (n: number) => String(n).padStart(2, "0");

  return `${two(at.getHours())}:${two(at.getMinutes())}`;
}

// Plan lines read "agent: what"; agents with the same change share one line.
function grouped(lines: string[]) {
  const out = new Map<string, string[]>();
  for (const line of lines) {
    const at = line.indexOf(": ");
    const [agent, what] =
      at < 0 ? ["", line] : [line.slice(0, at), line.slice(at + 2)];
    if (what === "up to date" || what === "not installed, skipped") continue;
    out.set(what, [...(out.get(what) ?? []), agent].filter(Boolean));
  }

  return [...out];
}

function Status({
  health,
  className,
}: {
  health: string;
  className?: string;
}) {
  return (
    <Icon
      name={ICON[health] ?? "Circle"}
      aria-hidden
      className={cn(
        "size-3 shrink-0",
        ICON_TONE[health] ?? "text-muted-foreground",
        className,
      )}
    />
  );
}

function Note({ children, tone }: { children: ReactNode; tone?: string }) {
  return (
    <p
      className={cn(
        "break-words text-xs",
        tone ? TEXT_TONE[tone] : "text-muted-foreground",
      )}
    >
      {children}
    </p>
  );
}

// Text at a row's trailing edge: inline, since the row may be a button.
function Tag({ children, tone }: { children: ReactNode; tone?: string }) {
  return (
    <span
      className={cn(
        "whitespace-nowrap text-xs",
        tone ? TEXT_TONE[tone] : "text-muted-foreground",
      )}
    >
      {children}
    </span>
  );
}

function Header({
  dash,
  error,
  loadedAt,
  isLoading,
  onRefresh,
}: {
  dash: Dash | null;
  error: string;
  loadedAt: string;
  isLoading: boolean;
  onRefresh: () => void;
}) {
  return (
    <div className="flex items-start gap-2">
      <Status health={dash?.level ?? "idle"} className="mt-0.5 size-4" />
      <div className="flex min-w-0 flex-1 flex-col gap-0.5">
        <p className="text-sm font-medium text-foreground">
          {dash ? dash.title : "Status unknown"}
        </p>
        {dash?.notes.map((note) => <Note key={note}>{note}</Note>)}
        {error ? <Note tone="fail">{error}</Note> : null}
        <Note>
          {isLoading
            ? "Checking…"
            : loadedAt
              ? `Checked at ${clock(loadedAt)}`
              : ""}
        </Note>
      </div>
      <Button
        variant="ghost"
        size="icon"
        className="size-7 shrink-0 text-muted-foreground"
        aria-label="Refresh"
        disabled={isLoading}
        onClick={onRefresh}
      >
        <Icon name="ArrowReloadHorizontal" />
      </Button>
    </div>
  );
}

function Counts({ counts }: { counts: Dash["counts"] }) {
  const n = (value: number | null) => (value === null ? "?" : String(value));

  return (
    <Note>
      {[
        `${n(counts.skills)} skills`,
        `${n(counts.roles)} roles`,
        `${n(counts.mcp)} MCP`,
        `${n(counts.hooks)} hooks`,
        `${n(counts.crons)} crons`,
      ].join(" · ")}
    </Note>
  );
}

function Change({ what, agents, tone }: { what: string; agents: string[]; tone?: string }) {
  return (
    <div className="flex flex-col">
      <p className={cn("break-words text-xs", tone ? TEXT_TONE[tone] : "text-foreground")}>
        {what}
      </p>
      {agents.length > 0 ? (
        <p className="pl-3 text-xs text-muted-foreground">{agents.join(", ")}</p>
      ) : null}
    </div>
  );
}

// The plan as the Claude Code pane and the Herdr panel's Sync dialog show it.
function ReviewCard({
  review,
  busy,
  onCancel,
  onSync,
}: {
  review: Review;
  busy: string;
  onCancel: () => void;
  onSync: () => void;
}) {
  const changes = grouped(review.lines);
  const removes = grouped(review.destructive);
  const canApply =
    !review.isStale &&
    (!review.synced || changes.length > 0 || removes.length > 0);

  return (
    <div className="flex flex-col gap-2 rounded-lg border border-border bg-card p-3">
      <p className="text-sm font-medium text-foreground">Sync</p>
      {changes.length === 0 && removes.length === 0 ? (
        <Note>Nothing to change.</Note>
      ) : null}
      {changes.map(([what, agents]) => (
        <Change key={what} what={what} agents={agents} />
      ))}
      {removes.length > 0 ? (
        <div className="flex flex-col gap-1">
          <p className="text-xs font-medium text-destructive-text">
            Removes or overwrites
          </p>
          {removes.map(([what, agents]) => (
            <Change key={what} what={what} agents={agents} tone="fail" />
          ))}
        </div>
      ) : null}
      {canApply ? (
        <Note>
          Sync applies this plan from the config it was made from. If the plan
          or the config changed since it loaded, nothing is applied. Edits
          inside skill and role files are not checked.
        </Note>
      ) : null}
      {review.error ? <Note tone="fail">{review.error}</Note> : null}
      {review.isStale ? (
        <Note>
          Nothing more is applied from this plan. Cancel, then press Sync for
          the current one.
        </Note>
      ) : null}
      <div className="flex flex-wrap justify-end gap-2">
        <Button
          size="sm"
          variant="outline"
          disabled={busy !== ""}
          onClick={onCancel}
        >
          {canApply ? "Cancel" : "Close"}
        </Button>
        {canApply ? (
          <Button
            size="sm"
            variant={removes.length > 0 ? "destructive" : "default"}
            disabled={busy !== ""}
            onClick={onSync}
          >
            {busy === "sync"
              ? "Syncing…"
              : removes.length > 0
                ? "Sync and remove"
                : "Sync"}
          </Button>
        ) : null}
      </div>
    </div>
  );
}

function Harnesses({
  harnesses,
  busy,
  onSync,
}: {
  harnesses: Dash["harnesses"];
  busy: string;
  onSync: () => void;
}) {
  const waiting = harnesses.needs_sync.length + harnesses.broken.length;

  return (
    <InfoSection
      label="Harnesses"
      count={harnesses.synced + waiting}
      trailing={
        <Button
          size="sm"
          variant={harnesses.needs_sync.length > 0 ? "default" : "outline"}
          className="h-6 px-2"
          disabled={busy !== ""}
          onClick={onSync}
        >
          {busy === "plan" ? "Loading…" : "Sync"}
        </Button>
      }
    >
      {harnesses.broken.map((name) => (
        <InfoListRow
          key={`broken:${name}`}
          leading={<Status health="fail" />}
          name={name}
          trailing={<Tag tone="fail">conflict or unreadable config</Tag>}
        />
      ))}
      {harnesses.needs_sync.map((name) => (
        <InfoListRow
          key={`sync:${name}`}
          leading={<Status health="warn" />}
          name={name}
          trailing={<Tag tone="warn">needs sync</Tag>}
        />
      ))}
      {harnesses.synced + waiting === 0 ? (
        <InfoListRow
          leading={<Status health="idle" />}
          name="No harnesses found"
        />
      ) : (
        <InfoListRow
          leading={<Status health="ok" />}
          name={
            waiting === 0
              ? `All ${plural(harnesses.synced, "harness", "harnesses")} in sync`
              : `${harnesses.synced} in sync`
          }
        />
      )}
    </InfoSection>
  );
}

function Machines({ machines }: { machines: Dash["machines"] }) {
  return (
    <InfoSection label="Machines" count={machines.length}>
      {machines.map((machine) => (
        <div key={machine.host} className="flex flex-col">
          <InfoListRow
            leading={<Status health={machine.health} />}
            name={hostName(machine.host)}
            trailing={
              <Tag tone={machine.health}>
                {MACHINE[machine.health] ?? machine.health}
              </Tag>
            }
          />
          <div className="pb-1 pl-5">
            <Note>{machine.summary}</Note>
          </div>
        </div>
      ))}
    </InfoSection>
  );
}

function JobDetail({
  job,
  busy,
  onAct,
}: {
  job: Job;
  busy: string;
  onAct: (job: Job, verb: Verb) => void;
}) {
  const facts = [
    ["Health", HEALTH[job.health] ?? job.health],
    ["ID", job.id],
    ["Where", `${job.source} on ${hostName(job.host)}`],
    ["Schedule", job.schedule],
    ["Last run", job.lastRun],
    ["Result", job.result],
    ["Command", job.command],
    ["Log", job.log],
  ].filter(([, value]) => value);

  return (
    <div className="flex flex-col gap-1 pb-2 pl-5">
      {job.problems.map((problem) => (
        <Note key={problem} tone="fail">
          {problem}
        </Note>
      ))}
      {facts.map(([label, value]) => (
        <Note key={label}>
          {label}: {value}
        </Note>
      ))}
      {job.verbs.length > 0 ? (
        <div className="flex flex-wrap gap-2 pt-1">
          {job.verbs.map((verb) => (
            <Button
              key={verb}
              size="sm"
              variant="outline"
              className="h-7 px-2"
              disabled={busy !== ""}
              onClick={() => onAct(job, verb)}
            >
              <Icon name={VERB[verb][2]} />
              {busy === `${verb}:${jobKey(job)}` ? "Working…" : VERB[verb][0]}
            </Button>
          ))}
        </div>
      ) : (
        <Note>Only launchd jobs have actions here.</Note>
      )}
    </div>
  );
}

function Crons({
  jobs,
  error,
  busy,
  onAct,
}: {
  jobs: Job[] | null;
  error: string;
  busy: string;
  onAct: (job: Job, verb: Verb) => void;
}) {
  const [open, setOpen] = useState("");
  const now = Date.now();
  const sorted = [...(jobs ?? [])].sort(
    (a, b) => rank(a.health) - rank(b.health) || a.name.localeCompare(b.name),
  );
  const failing = sorted.filter((job) => job.health === "fail").length;
  const warning = sorted.filter((job) => job.health === "warn").length;
  const attention = [
    ...(failing > 0 ? [`${failing} failing`] : []),
    ...(warning > 0 ? [`${warning} last run failed`] : []),
  ].join(", ");

  return (
    <InfoSection
      label="Crons"
      count={sorted.length}
      accessory={
        attention ? (
          <span
            className={cn("text-xs", TEXT_TONE[failing > 0 ? "fail" : "warn"])}
          >
            {attention}
          </span>
        ) : undefined
      }
    >
      {error ? <Note tone="fail">{error}</Note> : null}
      {jobs !== null && sorted.length === 0 ? <Note>No crons found.</Note> : null}
      <InfoList
        items={sorted}
        getKey={jobKey}
        // Every job that needs attention stays in view.
        limit={Math.max(5, failing + warning)}
        renderItem={(job) => {
          const key = jobKey(job);

          return (
            <div className="flex flex-col">
              <InfoListRow
                leading={<Status health={job.health} />}
                leadingLabel={HEALTH[job.health] ?? job.health}
                name={job.name}
                context={hostName(job.host)}
                trailing={
                  <Tag>
                    {job.health === "paused" ? "paused" : ago(job.lastRun, now)}
                  </Tag>
                }
                onSelect={() => setOpen(open === key ? "" : key)}
              />
              {open === key ? (
                <JobDetail job={job} busy={busy} onAct={onAct} />
              ) : null}
            </div>
          );
        }}
      />
    </InfoSection>
  );
}

export function TackroomTab() {
  const rpc = useRpc<typeof rpcContract>();
  const isVisible = useTabVisible();
  const [data, setData] = useState<Overview | null>(null);
  const [isLoading, setIsLoading] = useState(false);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState("");
  const [review, setReview] = useState<Review | null>(null);
  const latest = useRef(0);

  // Only the newest load lands, so a slow one never overwrites a later one.
  const load = useCallback(
    async (refresh: boolean) => {
      const id = ++latest.current;
      setIsLoading(true);
      try {
        const next = await rpc.call("overview", { refresh });
        if (id === latest.current) {
          setData(next);
          setError("");
        }
      } catch (cause) {
        if (id === latest.current) setError(message(cause));
      } finally {
        if (id === latest.current) setIsLoading(false);
      }
    },
    [rpc],
  );

  // bb keeps a hidden tab mounted; it loads only while it shows. The server
  // answers from its last load when that is under a minute old.
  useEffect(() => {
    if (isVisible) void load(false);
  }, [isVisible, load]);

  const showPlan = async () => {
    setBusy("plan");
    try {
      setReview({ ...(await rpc.call("plan")), error: "", isStale: false });
    } catch (cause) {
      toast.error(`Could not load the sync plan: ${message(cause)}`);
    } finally {
      setBusy("");
    }
  };

  const sync = async (shown: Review) => {
    setBusy("sync");
    let result: { ok: boolean; message: string };
    try {
      result = await rpc.call("sync", { digest: shown.digest });
    } catch (cause) {
      result = { ok: false, message: message(cause) };
    }
    setBusy("");
    // A retry would send the digest of a plan that is no longer the plan.
    if (result.ok) {
      setReview(null);
      toast.success("Synced");
    } else {
      setReview({ ...shown, error: result.message, isStale: true });
    }
    void load(true);
  };

  const act = async (job: Job, verb: Verb) => {
    const [, done] = VERB[verb];
    setBusy(`${verb}:${jobKey(job)}`);
    try {
      const result = await rpc.call("cron", {
        verb,
        host: job.host,
        source: job.source,
        id: job.id,
      });
      if (result.ok) toast.success(`${done} ${job.name}`);
      else toast.error(`Could not ${verb} ${job.name}: ${result.message}`);
    } catch (cause) {
      toast.error(`Could not ${verb} ${job.name}: ${message(cause)}`);
    } finally {
      setBusy("");
    }
    void load(true);
  };

  if (data === null) {
    return (
      <div className="flex flex-col gap-3">
        <div
          role="status"
          className="rounded-lg border border-dashed border-border px-4 py-6 text-center text-sm text-muted-foreground"
        >
          {error ? "tackroom did not answer." : "Checking tackroom…"}
        </div>
        {error ? (
          <>
            <Note tone="fail">{error}</Note>
            <div>
              <Button
                size="sm"
                variant="outline"
                disabled={isLoading}
                onClick={() => void load(true)}
              >
                Try again
              </Button>
            </div>
          </>
        ) : null}
      </div>
    );
  }

  const { dash } = data;

  return (
    <div className="flex flex-col gap-4 max-md:gap-3">
      <div className={cn("flex flex-col gap-4 max-md:gap-3", PHONE_CARD)}>
        <Header
          dash={dash}
          error={[error && `Last refresh failed: ${error}`, data.dashError]
            .filter(Boolean)
            .join(" ")}
          loadedAt={data.loadedAt}
          isLoading={isLoading}
          onRefresh={() => void load(true)}
        />
        {dash ? <Counts counts={dash.counts} /> : null}
      </div>
      {review ? (
        <ReviewCard
          review={review}
          busy={busy}
          onCancel={() => setReview(null)}
          onSync={() => void sync(review)}
        />
      ) : null}
      {dash ? (
        <div className={PHONE_CARD}>
          <Harnesses
            harnesses={dash.harnesses}
            busy={busy}
            onSync={() => void showPlan()}
          />
        </div>
      ) : null}
      {dash && dash.machines.length > 0 ? (
        <div className={PHONE_CARD}>
          <Machines machines={dash.machines} />
        </div>
      ) : null}
      <div className={PHONE_CARD}>
        <Crons
          jobs={data.jobs}
          error={data.cronError}
          busy={busy}
          onAct={(job, verb) => void act(job, verb)}
        />
      </div>
    </div>
  );
}
