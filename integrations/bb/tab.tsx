// The tackroom tab. Four views over the same RPCs to server.ts, which runs
// tackroom on the bb host:
//   Now       what needs you, each with its fix, then Sync and the counts
//   Crons     every job, Run now on the row, the rest when it opens
//   Config    MCP servers you can turn on and off, skills, sources, hooks
//   Machines  every machine, with Check again, Fix and the config's changes
// "Ask agent" puts a prompt about the problem into this thread's composer.
import { useCallback, useEffect, useRef, useState } from "react";
import type { ReactNode } from "react";
import {
  useBbNavigate,
  useRpc,
  experimental_useActiveComposer as useActiveComposer,
} from "@get-bb/plugin-sdk/app";
import { toast } from "sonner";
import type {
  Dash,
  Inventory,
  Job,
  Machine,
  Overview,
  Plan,
  rpcContract,
} from "./server";
import { Button } from "@/components/ui/button";
import { Icon } from "@/components/ui/icon";
import { cn } from "@/lib/utils";

type Verb = Job["verbs"][number];
type Review = Plan & { error: string; isStale: boolean };
type JobFormMode = "add" | "edit" | "remove";
type JobFormState = {
  mode: JobFormMode;
  job: Job | null;
  id: string;
  schedule: string;
  exe: string;
  args: string[];
  effect: string;
  output: string;
  local: boolean;
  error: string;
};
type View = "now" | "crons" | "config" | "machines";
type Action = {
  label: string;
  icon: string;
  onClick: () => void;
  primary?: boolean;
  danger?: boolean;
  busyKey?: string;
};
type LogTail = { text: string; truncated: boolean; error?: string };
type Problem = {
  key: string;
  health: string;
  title: string;
  detail: string;
  actions: Action[];
  logTail?: LogTail;
};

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
  offline: "text-muted-foreground",
};
const VERB: Record<Verb, [string, string, string]> = {
  run: ["Run now", "Started", "Play"],
  pause: ["Pause", "Paused", "Pause"],
  resume: ["Resume", "Resumed", "Play"],
};
const CARD = "flex flex-col gap-3 rounded-xl border border-border bg-card px-4 py-3";
// Raw buttons get the same 44px touch height the Button component has.
const TOUCH = "pointer-coarse:min-h-11";

const message = (error: unknown) =>
  error instanceof Error ? error.message : String(error);
const formatHost = (host: string, localHost: string) =>
  host === "local" ? (localHost || "bb host") : host;
const formatSummary = (summary: string, localHost: string) =>
  localHost ? summary.replace(/\bas this machine\b/gi, `as ${localHost}`) : summary;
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

function Status({ health, className }: { health: string; className?: string }) {
  return (
    <Icon
      name={ICON[health] ?? "Circle"}
      aria-hidden
      className={cn(
        "size-4 shrink-0",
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

function Section({
  title,
  count,
  trailing,
  children,
}: {
  title: string;
  count?: number;
  trailing?: ReactNode;
  children: ReactNode;
}) {
  return (
    <section className={CARD}>
      <div className="flex items-center gap-2">
        <h3 className="text-sm font-medium text-foreground">{title}</h3>
        {count !== undefined ? (
          <span className="rounded-full bg-surface-recessed px-1.5 text-xs text-muted-foreground">
            {count}
          </span>
        ) : null}
        <div className="ml-auto flex items-center gap-2">{trailing}</div>
      </div>
      {children}
    </section>
  );
}

function Actions({ actions, busy }: { actions: Action[]; busy: string }) {
  if (actions.length === 0) return null;

  return (
    <div className="flex flex-wrap gap-2">
      {actions.map((action) => (
        <Button
          key={action.label}
          size="sm"
          variant={action.danger ? "destructive" : action.primary ? "default" : "outline"}
          disabled={busy !== ""}
          onClick={action.onClick}
        >
          <Icon name={action.icon} />
          {action.busyKey && busy === action.busyKey ? "Working…" : action.label}
        </Button>
      ))}
    </div>
  );
}

// An on/off switch with the touch height of a button.
function Switch({
  checked,
  label,
  disabled,
  onChange,
}: {
  checked: boolean;
  label: string;
  disabled: boolean;
  onChange: (next: boolean) => void;
}) {
  return (
    <button
      type="button"
      role="switch"
      aria-checked={checked}
      aria-label={label}
      disabled={disabled}
      onClick={() => onChange(!checked)}
      className={cn(
        "flex shrink-0 cursor-pointer items-center justify-center disabled:cursor-default disabled:opacity-50",
        TOUCH,
        "pointer-coarse:min-w-11",
      )}
    >
      <span
        className={cn(
          "relative h-5 w-9 rounded-full transition-colors",
          checked ? "bg-primary" : "bg-muted-foreground/30",
        )}
      >
        <span
          className={cn(
            "absolute top-0.5 size-4 rounded-full bg-background shadow transition-[left]",
            checked ? "left-[1.125rem]" : "left-0.5",
          )}
        />
      </span>
    </button>
  );
}

function StatusCard({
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
    <div className={cn(CARD, "flex-row items-start gap-3")}>
      <Status health={dash?.level ?? "idle"} className="mt-0.5 size-5" />
      <div className="flex min-w-0 flex-1 flex-col gap-0.5">
        <p className="text-sm font-medium text-foreground">
          {dash ? dash.title : "Status unknown"}
        </p>
        {dash?.notes.map((note) => <Note key={note}>{note}</Note>)}
        {error ? <Note tone="fail">{error}</Note> : null}
        <Note>
          {[loadedAt ? `Checked at ${clock(loadedAt)}` : "", isLoading ? "updating…" : ""]
            .filter(Boolean)
            .join(" · ")}
        </Note>
      </div>
      <Button
        variant="ghost"
        size="icon"
        className="size-8 shrink-0 text-muted-foreground"
        aria-label="Check again"
        disabled={isLoading}
        onClick={onRefresh}
      >
        <Icon name="ArrowReloadHorizontal" />
      </Button>
    </div>
  );
}

function ViewTabs({
  view,
  onView,
  alerts,
}: {
  view: View;
  onView: (view: View) => void;
  alerts: Partial<Record<View, string>>;
}) {
  const views: [View, string][] = [
    ["now", "Now"],
    ["crons", "Crons"],
    ["config", "Config"],
    ["machines", "Machines"],
  ];

  return (
    <div
      role="tablist"
      aria-label="tackroom views"
      className="grid grid-cols-4 gap-1 rounded-xl bg-surface-recessed p-1"
    >
      {views.map(([id, label]) => (
        <button
          key={id}
          type="button"
          role="tab"
          aria-selected={view === id}
          onClick={() => onView(id)}
          className={cn(
            "relative flex h-8 cursor-pointer items-center justify-center gap-1 rounded-lg text-xs font-medium text-muted-foreground transition-colors hover:text-foreground",
            TOUCH,
            view === id && "bg-card text-foreground shadow-sm",
          )}
        >
          {label}
          {alerts[id] ? (
            <span
              aria-label={alerts[id] === "fail" ? "has failures" : "needs attention"}
              className={cn(
                "size-1.5 rounded-full",
                alerts[id] === "fail" ? "bg-destructive" : "bg-warning",
              )}
            />
          ) : null}
        </button>
      ))}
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
    <section className={cn(CARD, "border-primary/50")}>
      <h3 className="text-sm font-medium text-foreground">Sync plan</h3>
      {changes.length === 0 && removes.length === 0 ? (
        <Note>Nothing to change.</Note>
      ) : null}
      {changes.map(([what, agents]) => (
        <div key={what} className="flex flex-col">
          <p className="break-words text-xs text-foreground">{what}</p>
          {agents.length > 0 ? (
            <p className="pl-3 text-xs text-muted-foreground">{agents.join(", ")}</p>
          ) : null}
        </div>
      ))}
      {removes.length > 0 ? (
        <div className="flex flex-col gap-1">
          <p className="text-xs font-medium text-destructive-text">
            Removes or overwrites
          </p>
          {removes.map(([what, agents]) => (
            <p key={what} className="break-words text-xs text-destructive-text">
              {what}
              {agents.length > 0 ? ` (${agents.join(", ")})` : ""}
            </p>
          ))}
        </div>
      ) : null}
      {canApply ? (
        <Note>
          Sync applies this plan from the config it was made from. If the plan
          or the config changed since it loaded, nothing is applied.
        </Note>
      ) : null}
      {review.error ? <Note tone="fail">{review.error}</Note> : null}
      {review.isStale ? (
        <Note>Nothing more is applied from this plan. Close it and press Sync again.</Note>
      ) : null}
      <div className="flex flex-wrap justify-end gap-2">
        <Button size="sm" variant="outline" disabled={busy !== ""} onClick={onCancel}>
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
    </section>
  );
}

function JobFormCard({
  form,
  busy,
  localHost,
  onChange,
  onCancel,
  onSubmit,
}: {
  form: JobFormState;
  busy: string;
  localHost: string;
  onChange: (next: JobFormState) => void;
  onCancel: () => void;
  onSubmit: () => void;
}) {
  const inputCls = cn(
    "h-8 w-full rounded-lg border border-border bg-transparent px-3 text-sm text-foreground placeholder:text-muted-foreground focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring",
    TOUCH,
  );
  const title =
    form.mode === "add"
      ? "Add cron"
      : form.mode === "edit"
        ? `Edit ${form.job?.name ?? form.id}`
        : `Delete ${form.job?.name ?? form.id}?`;
  const submitLabel =
    busy === "cronJob"
      ? "Working…"
      : form.mode === "add"
        ? "Add cron"
        : form.mode === "edit"
          ? "Save"
          : "Delete";

  return (
    <section className={cn(CARD, form.mode === "remove" ? "border-destructive/50" : "border-primary/50")}>
      <h3 className="text-sm font-medium text-foreground">{title}</h3>
      {form.mode === "remove" ? (
        <div className="flex flex-col gap-1">
          <Note>
            This removes the job from your tackroom config and its unit from {localHost || "the bb host"}. tackroom touches no other job.
          </Note>
          {form.job?.declaredSchedule ? <Note>{form.job.declaredSchedule}</Note> : null}
          {form.job?.declaredCommand.length ? (
            <p className="break-all font-mono text-xs text-muted-foreground">
              {form.job.declaredCommand.join(" ")}
            </p>
          ) : null}
        </div>
      ) : (
        <form
          className="flex flex-col gap-2.5"
          onSubmit={(event) => {
            event.preventDefault();
            if (busy === "") onSubmit();
          }}
        >
          {form.mode === "add" ? (
            <label className="flex flex-col gap-1 text-xs text-muted-foreground">
              <span>Name (lowercase id, e.g. nightly-backup)</span>
              <input
                type="text"
                value={form.id}
                onChange={(e) => onChange({ ...form, id: e.target.value, error: "" })}
                placeholder="nightly-backup"
                autoCapitalize="off"
                autoComplete="off"
                spellCheck={false}
                className={inputCls}
              />
            </label>
          ) : null}
          <label className="flex flex-col gap-1 text-xs text-muted-foreground">
            <span>Schedule (5-field cron, e.g. 0 9 * * 1-5)</span>
            <input
              type="text"
              value={form.schedule}
              onChange={(e) => onChange({ ...form, schedule: e.target.value, error: "" })}
              placeholder="0 9 * * *"
              autoCapitalize="off"
              autoComplete="off"
              spellCheck={false}
              className={inputCls}
            />
          </label>
          <label className="flex flex-col gap-1 text-xs text-muted-foreground">
            <span>Command (executable on PATH or full path)</span>
            <input
              type="text"
              value={form.exe}
              onChange={(e) => onChange({ ...form, exe: e.target.value, error: "" })}
              placeholder="/Users/you/.local/bin/tool"
              autoCapitalize="off"
              autoComplete="off"
              spellCheck={false}
              className={inputCls}
            />
          </label>
          <div className="flex flex-col gap-1.5">
            <span className="text-xs text-muted-foreground">Arguments (one per box)</span>
            {form.args.map((arg, index) => (
              <div key={index} className="flex items-center gap-1.5">
                <input
                  type="text"
                  value={arg}
                  aria-label={`Argument ${index + 1}`}
                  onChange={(e) => {
                    const next = [...form.args];
                    next[index] = e.target.value;
                    onChange({ ...form, args: next, error: "" });
                  }}
                  autoCapitalize="off"
                  autoComplete="off"
                  spellCheck={false}
                  className={cn(inputCls, "min-w-0 flex-1")}
                />
                <Button
                  type="button"
                  size="icon"
                  variant="ghost"
                  className="size-8 shrink-0 text-muted-foreground"
                  aria-label={`Remove argument ${index + 1}`}
                  onClick={() => {
                    const next = form.args.filter((_, i) => i !== index);
                    onChange({ ...form, args: next.length > 0 ? next : [""], error: "" });
                  }}
                >
                  <Icon name="X" />
                </Button>
              </div>
            ))}
            <div>
              <Button
                type="button"
                size="sm"
                variant="ghost"
                onClick={() => onChange({ ...form, args: [...form.args, ""] })}
              >
                <Icon name="Plus" />
                Add argument
              </Button>
            </div>
          </div>
          <label className="flex flex-col gap-1 text-xs text-muted-foreground">
            <span>Effect (optional)</span>
            <input
              type="text"
              value={form.effect}
              onChange={(e) => onChange({ ...form, effect: e.target.value, error: "" })}
              placeholder="What this job updates"
              className={inputCls}
            />
          </label>
          <label className="flex flex-col gap-1 text-xs text-muted-foreground">
            <span>Output path or glob (optional)</span>
            <input
              type="text"
              value={form.output}
              onChange={(e) => onChange({ ...form, output: e.target.value, error: "" })}
              placeholder="~/Workspace/knowledge/research/*.md"
              autoCapitalize="off"
              autoComplete="off"
              spellCheck={false}
              className={inputCls}
            />
          </label>
          {form.mode === "add" ? (
            <label className={cn("flex cursor-pointer items-center gap-2 text-xs text-foreground", TOUCH)}>
              <input
                type="checkbox"
                checked={form.local}
                onChange={(e) => onChange({ ...form, local: e.target.checked })}
                className="size-4 accent-primary"
              />
              <span>Only on {localHost || "the bb host"} (tackroom.local.yaml)</span>
            </label>
          ) : null}
          <button type="submit" className="hidden" />
        </form>
      )}
      {form.error ? <Note tone="fail">{form.error}</Note> : null}
      <div className="flex flex-wrap justify-end gap-2">
        <Button size="sm" variant="outline" disabled={busy !== ""} onClick={onCancel}>
          Cancel
        </Button>
        <Button
          size="sm"
          variant={form.mode === "remove" ? "destructive" : "default"}
          disabled={busy !== ""}
          onClick={onSubmit}
        >
          {submitLabel}
        </Button>
      </div>
    </section>
  );
}

function ProblemRow({ problem, busy }: { problem: Problem; busy: string }) {
  return (
    <div className="flex flex-col gap-2 border-t border-border pt-3 first:border-t-0 first:pt-0">
      <div className="flex items-start gap-2">
        <Status health={problem.health} className="mt-0.5" />
        <div className="flex min-w-0 flex-1 flex-col gap-0.5">
          <p className="text-sm text-foreground">{problem.title}</p>
          {problem.detail ? <Note>{problem.detail}</Note> : null}
        </div>
      </div>
      {problem.logTail ? (
        <div className="ml-6 flex flex-col gap-1">
          {problem.logTail.error ? (
            <Note tone="fail">{problem.logTail.error}</Note>
          ) : (
            <>
              {problem.logTail.truncated ? <Note>Showing last 30 lines (truncated).</Note> : null}
              <pre className="max-h-56 overflow-auto whitespace-pre-wrap break-all rounded-lg bg-surface-recessed px-3 py-2 font-mono text-xs text-foreground">
                {problem.logTail.text || "(log file is empty)"}
              </pre>
            </>
          )}
        </div>
      ) : null}
      <div className="pl-6">
        <Actions actions={problem.actions} busy={busy} />
      </div>
    </div>
  );
}

function Tile({
  value,
  label,
  onClick,
}: {
  value: number | null;
  label: string;
  onClick: () => void;
}) {
  return (
    <button
      type="button"
      onClick={onClick}
      className={cn(
        "flex cursor-pointer flex-col items-start rounded-lg border border-border px-3 py-2 text-left transition-colors hover:bg-state-hover",
        TOUCH,
      )}
    >
      <span className="text-base font-medium text-foreground">
        {value === null ? "?" : value}
      </span>
      <span className="text-xs text-muted-foreground">{label}</span>
    </button>
  );
}

function JobRow({
  job,
  open,
  busy,
  now,
  localHost,
  logTail,
  onToggle,
  onAct,
  extra,
}: {
  job: Job;
  open: boolean;
  busy: string;
  now: number;
  localHost: string;
  logTail?: LogTail;
  onToggle: () => void;
  onAct: (job: Job, verb: Verb) => void;
  extra: Action[];
}) {
  const quick: Verb | null = job.verbs.includes("run")
    ? "run"
    : job.verbs.includes("resume")
      ? "resume"
      : null;
  const meta = [
    formatHost(job.host, localHost),
    job.schedule,
    job.health === "paused" ? "paused" : ago(job.lastRun, now),
  ].filter(Boolean);
  const facts = [
    ["Health", HEALTH[job.health] ?? job.health],
    ["Result", job.result],
    ["Where", `${job.source} on ${formatHost(job.host, localHost)}`],
    ["ID", job.id],
    ["Schedule", job.declaredSchedule],
    ["Command", job.command],
    ["Effect", job.effect],
    ["Output", job.output],
    ["Log", job.log],
  ].filter(([, value]) => value);

  return (
    <div className="flex flex-col border-t border-border first:border-t-0">
      <div className="flex items-center gap-1">
        <button
          type="button"
          aria-expanded={open}
          onClick={onToggle}
          className={cn(
            "flex min-w-0 flex-1 cursor-pointer items-start gap-2 py-2 text-left",
            TOUCH,
          )}
        >
          <Status health={job.health} className="mt-0.5" />
          <span className="flex min-w-0 flex-col">
            <span className="truncate text-sm text-foreground">{job.name}</span>
            <span className="truncate text-xs text-muted-foreground">
              {meta.join(" · ")}
            </span>
          </span>
        </button>
        {quick ? (
          <Button
            variant="ghost"
            size="icon"
            className="size-8 shrink-0 text-muted-foreground"
            aria-label={`${VERB[quick][0]}: ${job.name}`}
            disabled={busy !== ""}
            onClick={() => onAct(job, quick)}
          >
            <Icon name={busy === `${quick}:${jobKey(job)}` ? "Spinner" : "Play"} />
          </Button>
        ) : null}
        <Icon
          name="ChevronDown"
          aria-hidden
          className={cn(
            "size-4 shrink-0 text-muted-foreground transition-transform",
            open && "rotate-180",
          )}
        />
      </div>
      {open ? (
        <div className="flex flex-col gap-2 pb-3 pl-6">
          {job.problems.map((problem) => (
            <Note key={problem} tone="fail">
              {problem}
            </Note>
          ))}
          <dl className="grid grid-cols-[auto_1fr] gap-x-3 gap-y-0.5 text-xs">
            {facts.map(([label, value]) => (
              <div key={label} className="contents">
                <dt className="text-muted-foreground">{label}</dt>
                <dd className="break-all text-foreground">{value}</dd>
              </div>
            ))}
          </dl>
          {logTail ? (
            logTail.error ? (
              <Note tone="fail">{logTail.error}</Note>
            ) : (
              <div className="flex flex-col gap-1">
                {logTail.truncated ? <Note>Showing last 30 lines (truncated).</Note> : null}
                <pre className="max-h-60 overflow-auto whitespace-pre-wrap break-all rounded-lg bg-surface-recessed px-3 py-2 font-mono text-xs text-foreground">
                  {logTail.text || "(log file is empty)"}
                </pre>
              </div>
            )
          ) : null}
          <Actions
            busy={busy}
            actions={[
              ...job.verbs.map((verb) => ({
                label: VERB[verb][0],
                icon: VERB[verb][2],
                primary: verb === "run" && job.health === "fail",
                busyKey: `${verb}:${jobKey(job)}`,
                onClick: () => onAct(job, verb),
              })),
              ...extra,
            ]}
          />
          {job.verbs.length === 0 && !job.editable ? (
            <Note>{job.editNote || "Only launchd jobs can be run or paused from here."}</Note>
          ) : !job.editable && job.editNote ? (
            <Note>{job.editNote}</Note>
          ) : null}
        </div>
      ) : null}
    </div>
  );
}

function MachineCard({
  machine,
  busy,
  localHost,
  changes,
  fixPlan,
  onChanges,
  onFix,
  onAsk,
}: {
  machine: Machine;
  busy: string;
  localHost: string;
  changes: { root: string; lines: string[] } | null;
  fixPlan: string;
  onChanges: () => void;
  onFix: (dryRun: boolean) => void;
  onAsk: () => void;
}) {
  const facts = [
    ["tackroom", machine.version],
    ["Config", machine.commit ? `${machine.commit}${machine.relation && machine.relation !== "same" ? ` (${machine.relation})` : ""}` : ""],
    ["Uncommitted", machine.dirty > 0 ? String(machine.dirty) : ""],
    ["Out of sync", machine.outOfSync.join(", ")],
  ].filter(([, value]) => value);
  const actions: Action[] = [
    ...(machine.canFix
      ? [{
          label: fixPlan ? "Run fix" : "Fix",
          icon: "ToolCase",
          primary: true,
          busyKey: `fix:${machine.host}`,
          onClick: () => onFix(!fixPlan),
        }]
      : []),
    ...(machine.host === "local" && machine.dirty > 0
      ? [{
          label: changes ? "Hide changes" : "Show changes",
          icon: "FileText",
          busyKey: "changes",
          onClick: onChanges,
        }]
      : []),
    ...(machine.health !== "ok" && machine.health !== "offline"
      ? [{ label: "Ask agent", icon: "Bot", onClick: onAsk }]
      : []),
  ];

  return (
    <section className={CARD}>
      <div className="flex items-start gap-2">
        <Status health={machine.health} className="mt-0.5" />
        <div className="flex min-w-0 flex-1 flex-col gap-0.5">
          <div className="flex items-baseline gap-2">
            <p className="text-sm font-medium text-foreground">{formatHost(machine.host, localHost)}</p>
            {machine.host === "local" ? (
              <span className="rounded-full bg-surface-recessed px-1.5 py-0.5 text-[11px] text-muted-foreground">
                bb host
              </span>
            ) : null}
            <span className={cn("ml-auto text-xs", TEXT_TONE[machine.health])}>
              {MACHINE[machine.health] ?? machine.health}
            </span>
          </div>
          <Note>{formatSummary(machine.summary, localHost)}</Note>
        </div>
      </div>
      {facts.length > 0 ? (
        <dl className="grid grid-cols-[auto_1fr] gap-x-3 gap-y-0.5 pl-6 text-xs">
          {facts.map(([label, value]) => (
            <div key={label} className="contents">
              <dt className="text-muted-foreground">{label}</dt>
              <dd className="break-all text-foreground">{value}</dd>
            </div>
          ))}
        </dl>
      ) : null}
      {changes ? (
        <div className="ml-6 flex max-h-60 flex-col overflow-auto rounded-lg bg-surface-recessed px-3 py-2 font-mono text-xs text-foreground">
          {changes.lines.length === 0 ? "No changes" : changes.lines.map((line) => (
            <span key={line} className="whitespace-pre">{line}</span>
          ))}
        </div>
      ) : null}
      {fixPlan ? (
        <pre className="ml-6 max-h-60 overflow-auto whitespace-pre-wrap rounded-lg bg-surface-recessed px-3 py-2 text-xs text-foreground">
          {fixPlan}
        </pre>
      ) : null}
      <div className="pl-6">
        <Actions actions={actions} busy={busy} />
      </div>
    </section>
  );
}

export function TackroomTab() {
  const rpc = useRpc<typeof rpcContract>();
  const navigate = useBbNavigate();
  const composer = useActiveComposer();
  const [data, setData] = useState<Overview | null>(null);
  const [isLoading, setIsLoading] = useState(false);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState("");
  const [review, setReview] = useState<Review | null>(null);
  const [jobForm, setJobForm] = useState<JobFormState | null>(null);
  const [view, setView] = useState<View>("now");
  const [openJob, setOpenJob] = useState("");
  const [cronFilter, setCronFilter] = useState("all");
  const [logTails, setLogTails] = useState<Record<string, LogTail>>({});
  const [inventory, setInventory] = useState<Inventory | null>(null);
  const [inventoryError, setInventoryError] = useState("");
  const [skillQuery, setSkillQuery] = useState("");
  const [machines, setMachines] = useState<Machine[] | null>(null);
  const [machinesError, setMachinesError] = useState("");
  const [changes, setChanges] = useState<{ root: string; lines: string[] } | null>(null);
  const [fixPlans, setFixPlans] = useState<Record<string, string>>({});
  const [machinesLoading, setMachinesLoading] = useState(false);
  const latest = useRef(0);

  // Only the newest load lands, so a slow one never overwrites a later one.
  const load = useCallback(
    async (refresh: boolean) => {
      const id = ++latest.current;
      if (refresh) setLogTails({});
      setIsLoading(true);
      try {
        // The server answers at once with what it has; when that is only
        // the last answer, a second call waits for the new one.
        const first = await rpc.call("overview", { refresh, wait: false });
        if (id !== latest.current) return;
        setData(first);
        setError("");
        if (!first.updating) return;
        const next = await rpc.call("overview", { refresh: false, wait: true });
        if (id === latest.current) setData(next);
      } catch (cause) {
        if (id === latest.current) {
          setError(message(cause));
          // The last answer stays, no longer marked as updating.
          setData((shown) => (shown ? { ...shown, updating: false } : shown));
        }
      } finally {
        if (id === latest.current) setIsLoading(false);
      }
    },
    [rpc],
  );

  const loadInventory = useCallback(async () => {
    try {
      setInventory(await rpc.call("inventory"));
      setInventoryError("");
    } catch (cause) {
      setInventoryError(message(cause));
    }
  }, [rpc]);

  const loadMachines = useCallback(async () => {
    setMachinesLoading(true);
    try {
      setMachines(await rpc.call("hosts"));
      setMachinesError("");
      setFixPlans({});
    } catch (cause) {
      setMachinesError(message(cause));
    } finally {
      setMachinesLoading(false);
    }
  }, [rpc]);

  // Load cached overview on mount; server answers immediately if fresh (<5m).
  useEffect(() => {
    void load(false);
  }, [load]);

  // Config and Machines read more than the dash does, so only when opened.
  useEffect(() => {
    if (view === "config" && inventory === null) void loadInventory();
    if (view === "machines" && machines === null && !machinesLoading && !machinesError) void loadMachines();
  }, [view, inventory, machines, machinesLoading, machinesError, loadInventory, loadMachines]);

  // Put the prompt into the current composer if inside a thread, or open New thread.
  const ask = (text: string) => {
    if (composer !== null) {
      composer.insert(text, { at: "end", block: true });
      composer.focus();
      toast.success("Added to your message. Edit it and send.");
      return;
    }
    navigate.toCompose({ initialPrompt: text, focusPrompt: true });
  };

  const toggleLogTail = async (job: Job) => {
    const key = jobKey(job);
    if (logTails[key]) {
      setLogTails((prev) => {
        const next = { ...prev };
        delete next[key];
        return next;
      });
      return;
    }
    setBusy(`tail:${key}`);
    try {
      const res = await rpc.call("logTail", {
        host: job.host,
        source: job.source,
        id: job.id,
        lines: 30,
      });
      setLogTails((prev) => ({
        ...prev,
        [key]: { text: res.text, truncated: res.truncated },
      }));
    } catch (cause) {
      setLogTails((prev) => ({
        ...prev,
        [key]: { text: "", truncated: false, error: message(cause) },
      }));
    } finally {
      setBusy("");
    }
  };

  const openLog = (job: Job) => {
    if (!data?.hostId || job.host !== "local" || !job.log) return;
    const opened = navigate.experimental_openFilePreview({
      target: { kind: "host", hostId: data.hostId, path: job.log },
      location: null,
    });
    if (!opened) toast.error(`Could not open ${job.log}`);
  };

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
      setInventory(null);
    } else {
      setReview({ ...shown, error: result.message, isStale: true });
    }
    void load(true);
  };

  const openJobForm = (mode: JobFormMode, job: Job | null = null) => {
    const [exe = "", ...rest] = job?.declaredCommand ?? [];
    setJobForm({
      mode,
      job,
      id: job?.id ?? "",
      schedule: job?.declaredSchedule ?? "",
      exe,
      args: rest.length > 0 ? rest : [""],
      effect: job?.effect ?? "",
      output: job?.output ?? "",
      local: true,
      error: "",
    });
    setView("crons");
  };

  const submitJobForm = async () => {
    if (!jobForm) return;
    const { mode, job } = jobForm;
    const id = (mode === "add" ? jobForm.id : job?.id ?? "").trim();
    if (!id) {
      setJobForm({ ...jobForm, error: "Enter a job name." });
      return;
    }
    const payload: {
      action: JobFormMode;
      id: string;
      schedule?: string;
      command?: string[];
      effect?: string;
      output?: string;
      local?: boolean;
    } = { action: mode, id };

    if (mode === "add" || mode === "edit") {
      const schedule = jobForm.schedule.trim();
      const exe = jobForm.exe.trim();
      const args = jobForm.args.filter((a) => a !== "");
      const command = exe ? [exe, ...args] : [];
      const effect = jobForm.effect.trim();
      const output = jobForm.output.trim();
      if (mode === "add") {
        if (!schedule) {
          setJobForm({ ...jobForm, error: "Enter a 5-field cron schedule." });
          return;
        }
        if (!exe) {
          setJobForm({ ...jobForm, error: "Enter a command." });
          return;
        }
        payload.schedule = schedule;
        payload.command = command;
        if (effect) payload.effect = effect;
        if (output) payload.output = output;
        payload.local = jobForm.local;
      } else if (job) {
        if (schedule !== job.declaredSchedule) payload.schedule = schedule;
        if (command.join("\n") !== job.declaredCommand.join("\n")) payload.command = command;
        if (effect !== job.effect) payload.effect = effect;
        if (output !== job.output) payload.output = output;
        if (
          payload.schedule === undefined &&
          payload.command === undefined &&
          payload.effect === undefined &&
          payload.output === undefined
        ) {
          setJobForm({ ...jobForm, error: "Nothing to change." });
          return;
        }
      }
    }

    setBusy("cronJob");
    try {
      const result = await rpc.call("cronJob", payload);
      if (!result.ok) {
        setJobForm((cur) => (cur ? { ...cur, error: result.message } : cur));
      } else {
        setJobForm(null);
        const label = job?.name || id;
        toast.success(
          mode === "add" ? `Added ${label}` : mode === "edit" ? `Saved ${label}` : `Deleted ${label}`,
        );
      }
      // Reload either way: a failed cron apply can still leave the config changed.
      void load(true);
    } catch (cause) {
      setJobForm((cur) => (cur ? { ...cur, error: message(cause) } : cur));
      void load(true);
    } finally {
      setBusy("");
    }
  };

  const act = async (job: Job, verb: Verb) => {
    const key = jobKey(job);
    const [, done] = VERB[verb];
    setBusy(`${verb}:${key}`);
    try {
      const result = await rpc.call("cron", {
        verb,
        host: job.host,
        source: job.source,
        id: job.id,
      });
      if (result.ok) {
        toast.success(`${done} ${job.name}`);
        setLogTails((prev) => {
          if (!prev[key]) return prev;
          const next = { ...prev };
          delete next[key];
          return next;
        });
      } else {
        toast.error(`Could not ${verb} ${job.name}: ${result.message}`);
      }
    } catch (cause) {
      toast.error(`Could not ${verb} ${job.name}: ${message(cause)}`);
    } finally {
      setBusy("");
    }
    void load(true);
  };

  const toggleServer = async (name: string, enabled: boolean) => {
    setBusy(`mcp:${name}`);
    try {
      const result = await rpc.call("mcp", { name, enabled });
      if (!result.ok) {
        toast.error(`Could not change ${name}: ${result.message}`);
        return;
      }
      setInventory((current) =>
        current && {
          ...current,
          mcp: current.mcp.map((server) =>
            server.name === name ? { ...server, enabled } : server,
          ),
        },
      );
      toast.success(`${name} is ${enabled ? "on" : "off"} in the config. Review the sync to apply it.`);
    } catch (cause) {
      toast.error(`Could not change ${name}: ${message(cause)}`);
      return;
    } finally {
      setBusy("");
    }
    void showPlan();
  };

  const showChanges = async () => {
    if (changes) {
      setChanges(null);
      return;
    }
    setBusy("changes");
    try {
      setChanges(await rpc.call("changes"));
    } catch (cause) {
      toast.error(`Could not list the changes: ${message(cause)}`);
    } finally {
      setBusy("");
    }
  };

  const fix = async (host: string, dryRun: boolean) => {
    setBusy(`fix:${host}`);
    try {
      const result = await rpc.call("fix", { host, dryRun, shown: fixPlans[host] ?? "" });
      if (dryRun) {
        if (result.ok) setFixPlans((plans) => ({ ...plans, [host]: result.message }));
        else toast.error(result.message);
      } else if (result.preview) {
        setFixPlans((plans) => ({ ...plans, [host]: result.preview }));
        toast.error(result.message);
      } else {
        if (result.ok) toast.success(`Fixed ${formatHost(host, data?.hostName ?? "")}`);
        else toast.error(`Fix on ${formatHost(host, data?.hostName ?? "")} failed: ${result.message}`);
        await loadMachines();
        void load(true);
      }
    } catch (cause) {
      toast.error(message(cause));
    } finally {
      setBusy("");
    }
  };

  if (data === null) {
    return (
      <div className="mx-auto flex w-full max-w-4xl flex-col gap-3 p-4 sm:p-6">
        <div
          role="status"
          className="rounded-xl border border-dashed border-border px-4 py-6 text-center text-sm text-muted-foreground"
        >
          {error ? "tackroom did not answer." : "Checking tackroom…"}
        </div>
        {error ? (
          <>
            <Note tone="fail">{error}</Note>
            <div>
              <Button size="sm" variant="outline" disabled={isLoading} onClick={() => void load(true)}>
                Try again
              </Button>
            </div>
          </>
        ) : null}
      </div>
    );
  }

  const { dash } = data;
  const localHost = data.hostName ?? "";
  const now = Date.now();
  const jobs = [...(data.jobs ?? [])].sort(
    (a, b) => rank(a.health) - rank(b.health) || a.name.localeCompare(b.name),
  );
  const badJobs = jobs.filter((job) => job.health === "fail" || job.health === "warn");
  const jobActions = (job: Job): Action[] => [
    ...(job.host === "local" && job.log
      ? [{
          label: logTails[jobKey(job)] ? "Hide log" : "Log tail",
          icon: "FileText",
          busyKey: `tail:${jobKey(job)}`,
          onClick: () => void toggleLogTail(job),
        }]
      : []),
    ...(job.editable
      ? [
          { label: "Edit", icon: "Pencil", onClick: () => openJobForm("edit", job) },
          { label: "Delete", icon: "Trash2", danger: true, onClick: () => openJobForm("remove", job) },
        ]
      : []),
    ...(job.host === "local" && job.log && data.hostId
      ? [{ label: "Open file", icon: "ExternalLink", onClick: () => openLog(job) }]
      : []),
    ...(job.health === "fail" || job.health === "warn"
      ? [{
          label: "Ask agent",
          icon: "Bot",
          onClick: () =>
            ask(
              `tackroom: the cron job ${job.name} (${job.id}) on ${formatHost(job.host, localHost)} ${job.health === "fail" ? "is failing" : "failed its last run"}${job.result ? ` (${job.result})` : ""}.${job.log ? ` Its log is ${job.log}.` : ""} Read the log, find the cause and propose a fix.`,
            ),
        }]
      : []),
  ];

  const problems: Problem[] = [];
  if (data.cronError)
    problems.push({
      key: "cron-error",
      health: "fail",
      title: "Cron jobs could not be read",
      detail: data.cronError,
      actions: [{ label: "Check again", icon: "ArrowReloadHorizontal", onClick: () => void load(true) }],
    });
  for (const name of dash?.harnesses.broken ?? [])
    problems.push({
      key: `broken:${name}`,
      health: "fail",
      title: `${name}: conflict or unreadable config`,
      detail: "Sync cannot write this harness until it is fixed.",
      actions: [
        {
          label: "Ask agent",
          icon: "Bot",
          onClick: () =>
            ask(`tackroom: the ${name} harness has a conflict or an unreadable config. Run \`tackroom status --verbose --agents ${name}\`, find the cause and fix it.`),
        },
      ],
    });
  if (dash && dash.harnesses.needs_sync.length > 0)
    problems.push({
      key: "needs-sync",
      health: "warn",
      title: `${plural(dash.harnesses.needs_sync.length, "harness", "harnesses")} need a sync`,
      detail: dash.harnesses.needs_sync.join(", "),
      actions: [{ label: "Review sync", icon: "ArrowReloadHorizontal", primary: true, busyKey: "plan", onClick: () => void showPlan() }],
    });
  for (const machine of dash?.machines ?? []) {
    if (machine.health === "ok" || machine.health === "offline") continue;
    const blocked = machine.host === "local" && machine.summary.startsWith("Pull blocked");
    const dirty = machine.host === "local" && /uncommitted/.test(machine.summary);
    problems.push({
      key: `machine:${machine.host}`,
      health: machine.health,
      title: formatHost(machine.host, localHost),
      detail: formatSummary(machine.summary, localHost),
      actions: blocked
        ? [
            { label: "Show changes", icon: "FileText", onClick: () => { setView("machines"); void showChanges(); } },
            {
              label: "Ask agent to unblock",
              icon: "Bot",
              onClick: () =>
                ask(`tackroom: my config root cannot pull from its remote: ${machine.summary}. Find which local changes block the fast-forward, keep the ones that differ from upstream, and bring it up to date. Do not push or discard work without asking.`),
            },
          ]
        : dirty
        ? [
            { label: "Show changes", icon: "FileText", onClick: () => { setView("machines"); void showChanges(); } },
            {
              label: "Ask agent to commit",
              icon: "Bot",
              onClick: () =>
                ask("tackroom: my config root has uncommitted changes. Show `git status` and the diff there, group the changes, and propose commits. Do not push without asking."),
            },
          ]
        : [
            { label: "Check again", icon: "ArrowReloadHorizontal", onClick: () => { setView("machines"); void loadMachines(); } },
            {
              label: "Ask agent",
              icon: "Bot",
              onClick: () =>
                ask(`tackroom: the machine ${machine.host} ${machine.summary.toLowerCase().startsWith("unreachable") ? "is" : "reports"}: ${machine.summary}. Help me find out why and fix it.`),
            },
          ],
    });
  }
  for (const job of badJobs)
    problems.push({
      key: `job:${jobKey(job)}`,
      health: job.health,
      title: `${job.name}: ${(HEALTH[job.health] ?? job.health).toLowerCase()}`,
      detail: [formatHost(job.host, localHost), ago(job.lastRun, now), job.result].filter(Boolean).join(" · "),
      logTail: logTails[jobKey(job)],
      actions: [
        ...(job.verbs.includes("run")
          ? [{ label: "Run now", icon: "Play", primary: true, busyKey: `run:${jobKey(job)}`, onClick: () => void act(job, "run") }]
          : []),
        ...jobActions(job),
      ],
    });

  const worst = (healths: string[]) =>
    healths.includes("fail") ? "fail" : healths.includes("warn") ? "warn" : "";
  const alerts: Partial<Record<View, string>> = {
    now: worst(problems.map((p) => p.health)),
    crons: worst(badJobs.map((job) => job.health)),
    machines: worst((dash?.machines ?? []).map((m) => m.health)),
  };
  const query = skillQuery.trim().toLowerCase();
  const skills = (inventory?.skills ?? []).filter(
    (skill) => !query || skill.name.toLowerCase().includes(query) || skill.description.toLowerCase().includes(query),
  );
  const cliErrors = data.cliErrors ?? [];
  const totalCliErrors = cliErrors.reduce((sum, item) => sum + item.count, 0);

  const jobHosts = [...new Set(jobs.map((j) => j.host))];
  const pausedJobs = jobs.filter((j) => j.health === "paused");
  const cronFilters: [string, string, number][] = [
    ["all", "All", jobs.length],
    ...(badJobs.length > 0 ? [["bad", "Needs you", badJobs.length] as [string, string, number]] : []),
    ...jobHosts.map((h) => [`host:${h}`, formatHost(h, localHost), jobs.filter((j) => j.host === h).length] as [string, string, number]),
    ...(pausedJobs.length > 0 ? [["paused", "Paused", pausedJobs.length] as [string, string, number]] : []),
  ];
  const activeFilter = cronFilters.some(([id]) => id === cronFilter) ? cronFilter : "all";
  const filteredJobs = jobs.filter((job) => {
    if (activeFilter === "bad") return job.health === "fail" || job.health === "warn";
    if (activeFilter === "paused") return job.health === "paused";
    if (activeFilter.startsWith("host:")) return job.host === activeFilter.slice(5);
    return true;
  });

  return (
    <div className="mx-auto flex w-full max-w-4xl flex-col gap-3 p-4 sm:p-6">
      <StatusCard
        dash={dash}
        error={[error && `Last refresh failed: ${error}`, data.dashError].filter(Boolean).join(" ")}
        loadedAt={data.loadedAt}
        isLoading={isLoading || data.updating}
        onRefresh={() => {
          void load(true);
          if (view === "machines") void loadMachines();
          if (view === "config") void loadInventory();
        }}
      />
      <ViewTabs view={view} onView={setView} alerts={alerts} />
      {review ? (
        <ReviewCard
          review={review}
          busy={busy}
          onCancel={() => setReview(null)}
          onSync={() => void sync(review)}
        />
      ) : null}

      {view === "now" ? (
        <>
          <Section title="Needs you" count={problems.length}>
            {problems.length === 0 ? (
              <div className="flex items-center gap-2">
                <Status health="ok" />
                <p className="text-sm text-foreground">Nothing needs you right now.</p>
              </div>
            ) : (
              problems.map((problem) => (
                <ProblemRow key={problem.key} problem={problem} busy={busy} />
              ))
            )}
          </Section>
          {dash ? (
            <Section
              title="Harnesses"
              count={dash.harnesses.synced + dash.harnesses.needs_sync.length + dash.harnesses.broken.length}
              trailing={
                <Button
                  size="sm"
                  variant={dash.harnesses.needs_sync.length > 0 ? "default" : "outline"}
                  disabled={busy !== ""}
                  onClick={() => void showPlan()}
                >
                  <Icon name="ArrowReloadHorizontal" />
                  {busy === "plan" ? "Loading…" : "Sync"}
                </Button>
              }
            >
              <div className="flex items-center gap-2">
                <Status health={dash.harnesses.needs_sync.length + dash.harnesses.broken.length > 0 ? "warn" : "ok"} />
                <p className="text-sm text-foreground">
                  {dash.harnesses.synced === 0 && dash.harnesses.needs_sync.length + dash.harnesses.broken.length === 0
                    ? "No harnesses found"
                    : `${dash.harnesses.synced} in sync`}
                  {dash.harnesses.needs_sync.length > 0 ? `, ${dash.harnesses.needs_sync.length} waiting` : ""}
                  {dash.harnesses.broken.length > 0 ? `, ${dash.harnesses.broken.length} broken` : ""}
                </p>
              </div>
              <Note>Sync shows the plan first; nothing changes until you apply it.</Note>
            </Section>
          ) : null}
          {dash ? (
            <div className="grid grid-cols-2 gap-2 sm:grid-cols-3 md:grid-cols-6">
              <Tile value={dash.counts.skills} label="skills" onClick={() => setView("config")} />
              <Tile value={dash.counts.mcp} label="MCP" onClick={() => setView("config")} />
              <Tile value={dash.counts.hooks} label="hooks" onClick={() => setView("config")} />
              <Tile value={dash.counts.roles} label="roles" onClick={() => setView("config")} />
              <Tile value={dash.counts.crons} label="crons" onClick={() => setView("crons")} />
              <Tile value={dash.machines.length} label="machines" onClick={() => setView("machines")} />
            </div>
          ) : null}
          {cliErrors.length > 0 ? (
            <Section
              title="BB CLI errors"
              count={totalCliErrors}
              trailing={
                <Button
                  size="sm"
                  variant="outline"
                  onClick={() =>
                    ask(
                      `tackroom: recurring BB CLI errors were recorded by \`bb diagnostics cli-errors\`:\n${cliErrors
                        .slice(0, 5)
                        .map((e) => `- ${e.count}x bb ${e.command} (${e.code}${e.token ? `: ${e.token}` : ""})`)
                        .join("\n")}\nInspect which skills or instructions cause these and propose minimal fixes.`,
                    )
                  }
                >
                  <Icon name="Bot" />
                  Ask agent
                </Button>
              }
            >
              <div className="flex flex-col">
                {cliErrors.slice(0, 6).map((item, idx) => (
                  <div
                    key={`${item.command}-${item.code}-${idx}`}
                    className="flex items-start gap-2 border-t border-border py-2 first:border-t-0 first:pt-0"
                  >
                    <span className="rounded-full bg-surface-recessed px-2 py-0.5 text-xs font-medium text-warning-text">
                      {item.count}x
                    </span>
                    <div className="flex min-w-0 flex-1 flex-col">
                      <span className="truncate text-sm text-foreground">
                        bb {item.command}
                        {item.token ? ` (${item.token})` : ""}
                      </span>
                      <Note>
                        {item.code}
                        {item.lastSeen ? ` · ${ago(item.lastSeen, now)}` : ""}
                      </Note>
                    </div>
                  </div>
                ))}
              </div>
            </Section>
          ) : null}
        </>
      ) : null}

      {view === "crons" ? (
        <>
          {jobForm ? (
            <JobFormCard
              form={jobForm}
              busy={busy}
              localHost={localHost}
              onChange={setJobForm}
              onCancel={() => setJobForm(null)}
              onSubmit={() => void submitJobForm()}
            />
          ) : null}
          <Section
            title="Crons"
            count={jobs.length}
            trailing={
              <div className="flex items-center gap-2">
                {badJobs.length > 0 ? (
                  <span className={cn("text-xs", TEXT_TONE[worst(badJobs.map((j) => j.health))])}>
                    {plural(badJobs.length, "needs", "need")} you
                  </span>
                ) : null}
                <Button
                  size="sm"
                  variant="outline"
                  disabled={busy !== ""}
                  onClick={() => openJobForm("add")}
                >
                  <Icon name="Plus" />
                  Add cron
                </Button>
              </div>
            }
          >
            {data.cronError ? <Note tone="fail">{data.cronError}</Note> : null}
            {jobs.length > 0 ? (
              <div className="flex flex-wrap gap-1.5">
                {cronFilters.map(([id, label, count]) => (
                  <button
                    key={id}
                    type="button"
                    onClick={() => setCronFilter(id)}
                    className={cn(
                      "inline-flex cursor-pointer items-center gap-1 rounded-full border px-2.5 py-1 text-xs font-medium transition-colors",
                      TOUCH,
                      activeFilter === id
                        ? "border-primary bg-primary text-primary-foreground"
                        : "border-border bg-transparent text-muted-foreground hover:text-foreground",
                    )}
                  >
                    <span>{label}</span>
                    <span className="opacity-75">{count}</span>
                  </button>
                ))}
              </div>
            ) : null}
            {data.jobs !== null && jobs.length === 0 ? (
              <Note>No crons found.</Note>
            ) : data.jobs !== null && filteredJobs.length === 0 ? (
              <Note>No crons match this filter.</Note>
            ) : null}
            <div className="flex flex-col">
              {filteredJobs.map((job) => (
                <JobRow
                  key={jobKey(job)}
                  job={job}
                  open={openJob === jobKey(job)}
                  busy={busy}
                  now={now}
                  localHost={localHost}
                  logTail={logTails[jobKey(job)]}
                  onToggle={() => setOpenJob(openJob === jobKey(job) ? "" : jobKey(job))}
                  onAct={(j, verb) => void act(j, verb)}
                  extra={jobActions(job)}
                />
              ))}
            </div>
          </Section>
        </>
      ) : null}

      {view === "config" ? (
        inventory === null ? (
          <div className={CARD}>
            {inventoryError ? (
              <>
                <Note tone="fail">{inventoryError}</Note>
                <div>
                  <Button size="sm" variant="outline" onClick={() => void loadInventory()}>
                    Try again
                  </Button>
                </div>
              </>
            ) : (
              <Note>Reading the config…</Note>
            )}
          </div>
        ) : (
          <>
            <Section title="MCP servers" count={inventory.mcp.length}>
              {inventory.mcp.map((server) => (
                <div key={server.name} className="flex items-center gap-2">
                  <div className="flex min-w-0 flex-1 flex-col">
                    <p className="text-sm text-foreground">{server.name}</p>
                    <Note>{server.targets.length > 0 ? server.targets.join(", ") : "every harness"}</Note>
                  </div>
                  <Switch
                    checked={server.enabled}
                    label={`${server.name} on`}
                    disabled={busy !== ""}
                    onChange={(next) => void toggleServer(server.name, next)}
                  />
                </div>
              ))}
              <Note>A change goes into the config, then the sync plan opens.</Note>
            </Section>
            <Section title="Skills" count={inventory.skills.length}>
              <input
                type="search"
                value={skillQuery}
                onChange={(event) => setSkillQuery(event.target.value)}
                placeholder="Filter skills"
                aria-label="Filter skills"
                className={cn(
                  "h-8 w-full rounded-lg border border-border bg-transparent px-3 text-sm text-foreground placeholder:text-muted-foreground focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring",
                  TOUCH,
                )}
              />
              <div className="flex max-h-96 flex-col overflow-auto">
                {skills.map((skill) => (
                  <details key={skill.name} className="group border-t border-border first:border-t-0">
                    <summary
                      className={cn(
                        "flex cursor-pointer list-none items-center gap-2 py-2 [&::-webkit-details-marker]:hidden",
                        TOUCH,
                      )}
                    >
                      <span className="min-w-0 flex-1 truncate text-sm text-foreground">{skill.name}</span>
                      <span className="shrink-0 text-xs text-muted-foreground">
                        {skill.origin === "local" ? "local" : skill.origin.split("@")[0]}
                      </span>
                    </summary>
                    <p className="pb-2 text-xs text-muted-foreground">{skill.description}</p>
                  </details>
                ))}
                {skills.length === 0 ? <Note>No skill matches.</Note> : null}
              </div>
            </Section>
            {inventory.sources.length > 0 ? (
              <Section title="Pinned sources" count={inventory.sources.length}>
                {inventory.sources.map((source) => (
                  <div key={source.name} className="flex items-center gap-2">
                    <div className="flex min-w-0 flex-1 flex-col">
                      <p className="text-sm text-foreground">{source.name}</p>
                      <Note>
                        {source.commit}
                        {source.skills.length > 0 ? ` · ${source.skills.join(", ")}` : ""}
                      </Note>
                    </div>
                    {source.url ? (
                      <Button
                        variant="ghost"
                        size="icon"
                        className="size-8 shrink-0 text-muted-foreground"
                        aria-label={`Open ${source.name}`}
                        onClick={() => navigate.openUrl(source.url)}
                      >
                        <Icon name="ExternalLink" />
                      </Button>
                    ) : null}
                  </div>
                ))}
              </Section>
            ) : null}
            <Section title="Hooks" count={inventory.hooks.length}>
              {inventory.hooks.map((hook) => (
                <div key={hook.name} className="flex items-center gap-2">
                  <Status health={hook.enabled ? "ok" : "idle"} />
                  <p className="min-w-0 flex-1 truncate text-sm text-foreground">{hook.name}</p>
                  <span className="shrink-0 text-xs text-muted-foreground">{hook.event}</span>
                </div>
              ))}
            </Section>
            <Section title="Roles" count={inventory.roles.length}>
              <p className="text-sm text-foreground">{inventory.roles.join(", ") || "None"}</p>
            </Section>
          </>
        )
      ) : null}

      {view === "machines" ? (
        <>
          {machinesError ? <Note tone="fail">{machinesError}</Note> : null}
          {machines === null && !machinesError ? (
            <Note>Checking every machine over SSH; an unreachable one takes about 10 s…</Note>
          ) : null}
          {(
            // Until the scan answers, the dash's own line per machine.
            machines ??
            (dash?.machines ?? []).map((m) => ({
              ...m,
              reachable: true,
              version: "",
              commit: "",
              relation: "",
              dirty: 0,
              outOfSync: [],
              configRoot: "",
              canFix: false,
            }))
          ).map((machine) => (
              <MachineCard
                key={machine.host}
                machine={machine}
                busy={busy}
                localHost={localHost}
                changes={machine.host === "local" ? changes : null}
                fixPlan={fixPlans[machine.host] ?? ""}
                onChanges={() => void showChanges()}
                onFix={(dryRun) => void fix(machine.host, dryRun)}
                onAsk={() =>
                  ask(
                    machine.host === "local" && machine.dirty > 0
                      ? "tackroom: my config root has uncommitted changes. Show `git status` and the diff there, group the changes, and propose commits. Do not push without asking."
                      : `tackroom: the machine ${machine.host} reports: ${machine.summary}. Help me find out why and fix it.`,
                  )
                }
              />
          ))}
          <div>
            <Button size="sm" variant="outline" disabled={machinesLoading} onClick={() => void loadMachines()}>
              <Icon name="ArrowReloadHorizontal" />
              {machinesLoading ? "Checking…" : "Check machines again"}
            </Button>
          </div>
        </>
      ) : null}
    </div>
  );
}
