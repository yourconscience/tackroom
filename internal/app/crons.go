package app

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/term"
	"github.com/yourconscience/tackroom/internal/ui"
	"gopkg.in/yaml.v3"
)

// `tackroom cron collect` observes every scheduled job on every configured
// host. Plain `tackroom cron` still installs tackroom's own self-update entry.
// The view's Crons tab shows the same result. See docs/crons.md.

//go:embed crons_probe.sh
var cronsProbeScript string

type cronJob struct {
	Host     string `json:"host"`
	Source   string `json:"source"`
	ID       string `json:"id"`
	Name     string `json:"name,omitempty"`
	Schedule string `json:"schedule,omitempty"`
	TZ       string `json:"tz,omitempty"`
	Command  string `json:"command,omitempty"`
	Log      string `json:"log,omitempty"`
	// Unit and Plist address a launchd job for the view's actions: its label
	// and plist path. Owned marks a unit `cron apply` installed from crons.jobs.
	Unit  string `json:"unit,omitempty"`
	Plist string `json:"plist,omitempty"`
	Owned bool   `json:"owned,omitempty"`
	// DeclaredSchedule is the crons.jobs schedule of an owned job, as written;
	// Schedule is what the scheduler holds after translation.
	DeclaredSchedule string   `json:"declared_schedule,omitempty"`
	DeclaredCommand  []string `json:"declared_command,omitempty"`
	Runs             *int     `json:"runs,omitempty"`
	LastExit         *int     `json:"last_exit,omitempty"`
	LastStatus       string   `json:"last_status,omitempty"`
	LastRun          string   `json:"last_run,omitempty"`
	State            string   `json:"state"`
	CreatedBy        string   `json:"created_by,omitempty"`
	Connectors       []string `json:"connectors,omitempty"`
	Effect           string   `json:"effect,omitempty"`
	// Output is where the job's results land, as declared; OutputExpanded has ~ and
	// environment variables expanded, for a job on this machine only.
	Output         string   `json:"output,omitempty"`
	OutputExpanded string   `json:"output_expanded,omitempty"`
	Problems       []string `json:"problems,omitempty"`
	// Inferred names the fields derived by tackroom rather than read from the
	// scheduler or declared in the manifest.
	Inferred []string `json:"inferred,omitempty"`
	// Health, ShortName and ScheduleText are what both views draw
	// (crons_words.go): one implementation for the web view and the Herdr panel.
	Health       string `json:"health,omitempty"`
	ShortName    string `json:"short_name,omitempty"`
	ScheduleText string `json:"schedule_text,omitempty"`
	// Editable is true when `cron edit` and `cron remove` can change this job
	// from this machine; EditNote says why not (annotateCronEditable).
	Editable bool   `json:"editable,omitempty"`
	EditNote string `json:"edit_note,omitempty"`
}

type cronAccess struct {
	Host   string `json:"host"`
	Source string `json:"source"`
	State  string `json:"state"` // found, empty, unreadable, not_scanned
	Jobs   int    `json:"jobs"`
	Detail string `json:"detail,omitempty"`
}

type cronsScanResult struct {
	ScannedAt string       `json:"scanned_at"`
	Jobs      []cronJob    `json:"jobs"`
	Access    []cronAccess `json:"access"`
}

type cronsManifest struct {
	Hosts     []string                   `yaml:"hosts"`
	Self      string                     `yaml:"self"`
	Scheduler string                     `yaml:"scheduler"`
	Jobs      map[string]cronManifestJob `yaml:"jobs"`
}

type cronManifestJob struct {
	Host       string   `yaml:"host"`
	Source     string   `yaml:"source"`
	CreatedBy  string   `yaml:"created_by"`
	Connectors []string `yaml:"connectors"`
	Effect     string   `yaml:"effect"`
	Output     string   `yaml:"output"`
	// Schedule and Command make the job owned: `cron apply` installs it.
	Schedule string   `yaml:"schedule"`
	Command  []string `yaml:"command"`
	// Env is the environment an owned job's command starts with.
	Env map[string]string `yaml:"env"`
}

var cronSources = []string{"launchd", "crontab", "systemd", "codex", "claude-desktop", "herdr-automations", "claude-cloud"}

func runCronCollect(args []string) error {
	fs := flag.NewFlagSet("cron collect", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	configPath := fs.String("config", "", "Path to tackroom YAML config")
	hostsFlag := fs.String("hosts", "", "Comma-separated hosts: local and SSH aliases (default: crons.hosts, else local)")
	table := fs.Bool("table", false, "Print a table instead of JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("cron collect does not accept positional arguments")
	}
	result, err := collectCrons(*configPath, splitCSV(*hostsFlag))
	if err != nil {
		return err
	}
	if *table {
		printCronsTable(result)
		return nil
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(result)
}

// collectCrons scans hosts, or crons.hosts from the config, else this machine.
// Shared by `tackroom cron collect` and the view's Crons tab.
func collectCrons(configPath string, hosts []string) (cronsScanResult, error) {
	manifest, err := loadCronsManifest(configPath)
	if err != nil {
		return cronsScanResult{}, err
	}
	if len(hosts) == 0 {
		hosts = manifest.Hosts
	}
	if len(hosts) == 0 {
		hosts = []string{"local"}
	}
	result := scanCrons(hosts, manifest)
	annotateCronJobs(result.Jobs, time.Now())
	annotateCronEditable(result.Jobs, manifest)
	return result, nil
}

func splitCSV(value string) []string {
	var out []string
	for _, part := range strings.Split(value, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

// loadCronsManifest reads only the crons: section; a missing config is fine.
func loadCronsManifest(override string) (cronsManifest, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return cronsManifest{}, err
	}
	path, err := resolveConfigPath(override, home)
	if err != nil {
		return cronsManifest{}, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) && strings.TrimSpace(override) == "" {
		return cronsManifest{}, nil
	}
	if err != nil {
		return cronsManifest{}, err
	}
	var doc struct {
		Crons cronsManifest `yaml:"crons"`
	}
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return cronsManifest{}, fmt.Errorf("parse %s: %w", path, err)
	}
	// Hosts differ per machine, so tackroom.local.yaml may set its own
	// crons.hosts; its jobs entries override the shared ones by id.
	localPath := filepath.Join(filepath.Dir(path), "tackroom.local.yaml")
	if data, err := os.ReadFile(localPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return cronsManifest{}, err
	} else if err == nil {
		var local struct {
			Crons cronsManifest `yaml:"crons"`
		}
		if err := yaml.Unmarshal(data, &local); err != nil {
			return cronsManifest{}, fmt.Errorf("parse %s: %w", localPath, err)
		}
		if len(local.Crons.Hosts) > 0 {
			doc.Crons.Hosts = local.Crons.Hosts
		}
		if local.Crons.Self != "" {
			doc.Crons.Self = local.Crons.Self
		}
		if local.Crons.Scheduler != "" {
			doc.Crons.Scheduler = local.Crons.Scheduler
		}
		for id, job := range local.Crons.Jobs {
			if doc.Crons.Jobs == nil {
				doc.Crons.Jobs = map[string]cronManifestJob{}
			}
			doc.Crons.Jobs[id] = job
		}
	}
	return doc.Crons, nil
}

func scanCrons(hosts []string, manifest cronsManifest) cronsScanResult {
	results := make([]hostScan, len(hosts))
	var wg sync.WaitGroup
	for i, host := range hosts {
		wg.Add(1)
		go func(i int, host string) {
			defer wg.Done()
			results[i] = scanCronHost(host)
		}(i, host)
	}
	wg.Wait()

	out := cronsScanResult{ScannedAt: time.Now().Format(time.RFC3339), Jobs: []cronJob{}}
	for _, r := range results {
		out.Jobs = append(out.Jobs, r.jobs...)
		out.Access = append(out.Access, r.access...)
	}
	out.Jobs = mergeCronsManifest(out.Jobs, manifest, out.Access)
	return out
}

// mergeCronsManifest adds declared fields to matching records. An entry
// matches by id, narrowed by host and source when set. A declared job that is
// not found is reported missing only when every place it could live was read.
func mergeCronsManifest(jobs []cronJob, manifest cronsManifest, access []cronAccess) []cronJob {
	for i := range jobs {
		if id, ok := ownedCronID(jobs[i]); ok {
			jobs[i].ID, jobs[i].Name, jobs[i].Owned = id, id, true
			if jobs[i].CreatedBy == "" {
				jobs[i].CreatedBy = "tackroom"
			}
		}
	}
	// The scanned host "local" is this machine, which the manifest calls crons.self.
	sameHost := func(declared, scanned string) bool {
		return declared == scanned || (scanned == "local" && declared != "" && declared == manifest.Self)
	}
	ids := make([]string, 0, len(manifest.Jobs))
	for id := range manifest.Jobs {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		entry := manifest.Jobs[id]
		matched := false
		for i := range jobs {
			job := &jobs[i]
			if job.ID != id || (entry.Host != "" && !sameHost(entry.Host, job.Host)) || (entry.Source != "" && entry.Source != job.Source) {
				continue
			}
			matched = true
			if entry.CreatedBy != "" {
				job.CreatedBy = entry.CreatedBy
				job.Inferred = removeString(job.Inferred, "created_by")
			}
			if len(entry.Connectors) > 0 {
				job.Connectors = entry.Connectors
				job.Inferred = removeString(job.Inferred, "connectors")
			}
			job.Effect = entry.Effect
			job.Output, job.OutputExpanded = entry.Output, expandCronOutput(entry.Output, job.Host)
			job.DeclaredSchedule, job.DeclaredCommand = entry.Schedule, entry.Command
		}
		if matched || !manifestEntryRead(entry, access, sameHost) {
			continue
		}
		jobs = append(jobs, cronJob{
			Host: entry.Host, Source: entry.Source, ID: id, State: "missing", CreatedBy: entry.CreatedBy,
			Connectors: entry.Connectors, Effect: entry.Effect, Output: entry.Output, OutputExpanded: expandCronOutput(entry.Output, entry.Host), DeclaredSchedule: entry.Schedule, DeclaredCommand: entry.Command,
			Problems: []string{"declared in crons.jobs but not found on any scanned host"},
		})
	}
	return jobs
}

// manifestEntryRead reports whether every host and source a declared job
// could live on was read. With no source set, documented gaps (not_scanned)
// do not count against it, but an unreadable source does.
func manifestEntryRead(entry cronManifestJob, access []cronAccess, sameHost func(declared, scanned string) bool) bool {
	seen := false
	for _, a := range access {
		if entry.Host != "" && !sameHost(entry.Host, a.Host) {
			continue
		}
		if entry.Source != "" && a.Source != entry.Source {
			continue
		}
		seen = true
		if entry.Source != "" && a.State != "found" && a.State != "empty" {
			return false
		}
		if a.State == "unreadable" || (a.State == "not_scanned" && (strings.HasPrefix(a.Detail, "probe failed") || strings.HasPrefix(a.Detail, offlinePrefix))) {
			return false
		}
	}
	return seen
}

// ownedCronID maps a unit `cron apply` installed back to its manifest id.
func ownedCronID(job cronJob) (string, bool) {
	var id string
	switch job.Source {
	case "launchd":
		id = strings.TrimPrefix(job.ID, ownedLaunchdPrefix)
		if id == job.ID {
			return "", false
		}
	case "systemd":
		id = strings.TrimSuffix(strings.TrimPrefix(job.ID, ownedSystemdPrefix), ".timer")
		if id == job.ID {
			return "", false
		}
	case "crontab":
		return crontabOwnedID(job.Command)
	default:
		return "", false
	}
	return id, ownedCronIDPattern.MatchString(id)
}

func removeString(list []string, value string) []string {
	out := list[:0]
	for _, item := range list {
		if item != value {
			out = append(out, item)
		}
	}
	return out
}

type probeSection struct {
	Kind, Key, Body string
	RC              int
}

type hostScan struct {
	host   string
	jobs   []cronJob
	access []cronAccess
}

func scanCronHost(host string) hostScan {
	scan := hostScan{host: host}
	sections, err := runCronProbe(host, "")
	if err != nil {
		for _, source := range cronSources {
			scan.access = append(scan.access, cronAccess{Host: host, Source: source, State: "not_scanned", Detail: err.Error()})
		}
		return scan
	}
	p := newProbeData(host, sections)
	for _, source := range cronSources {
		jobs, access := p.collect(source)
		access.Host, access.Source, access.Jobs = host, source, len(jobs)
		if access.State == "" {
			access.State = "empty"
			if len(jobs) > 0 {
				access.State = "found"
			}
		}
		scan.jobs = append(scan.jobs, jobs...)
		scan.access = append(scan.access, access)
	}
	return scan
}

// runCronProbe reads scheduler state on host. only, an owned unit id, limits
// the probe to what can hold that unit.
func runCronProbe(host, only string) ([]probeSection, error) {
	return runHostProbe(host, cronsProbeScript, only)
}

// offlinePrefix starts the error of a probe whose host did not answer at all.
// The views read it in an access detail too: such a host is not a failure.
const offlinePrefix = "offline: "

// runHostProbe runs script under `sh -s -- TOKEN args...` on host, here for
// "local" and over SSH otherwise, and parses the sections it prints.
func runHostProbe(host, script string, args ...string) ([]probeSection, error) {
	tokenBytes := make([]byte, 12)
	if _, err := rand.Read(tokenBytes); err != nil {
		return nil, err
	}
	token := "@@" + hex.EncodeToString(tokenBytes)
	argv := append([]string{token}, args...)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	var cmd *exec.Cmd
	if host == "local" {
		cmd = exec.CommandContext(ctx, "sh", append([]string{"-s", "--"}, argv...)...)
	} else {
		cmd = exec.CommandContext(ctx, "ssh", append(sshOptions(host), "--", host, "sh -s -- "+shellJoin(argv))...)
	}
	cmd.Stdin = strings.NewReader(script)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	// The timeout kills the whole process group, so nothing the probe started runs on.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	// A child left holding the output pipes does not keep the probe past its timeout.
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.Output()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		// ssh exits 255 for its own failures; any other code is the script's.
		var exit *exec.ExitError
		if host != "local" && errors.As(err, &exit) && exit.ExitCode() == 255 {
			for _, line := range strings.Split(msg, "\n") {
				if sshOfflinePattern.MatchString(line) {
					return nil, fmt.Errorf("%s%s", offlinePrefix, strings.TrimSpace(line))
				}
			}
		}
		return nil, fmt.Errorf("probe failed: %s", firstLine(msg))
	}
	return parseProbeOutput(string(out), token), nil
}

func parseProbeOutput(out, token string) []probeSection {
	var sections []probeSection
	var body strings.Builder
	current := -1
	flush := func() {
		if current >= 0 {
			sections[current].Body = strings.TrimSuffix(body.String(), "\n")
		}
		body.Reset()
	}
	for _, line := range strings.SplitAfter(out, "\n") {
		trimmed := strings.TrimSuffix(line, "\n")
		if !strings.HasPrefix(trimmed, token+" ") {
			body.WriteString(line)
			continue
		}
		header := strings.TrimPrefix(trimmed, token+" ")
		kind, key, _ := strings.Cut(header, "\t")
		if kind == "rc" {
			flush()
			if current >= 0 {
				sections[current].RC, _ = strconv.Atoi(key)
			}
			current = -1
			continue
		}
		flush()
		sections = append(sections, probeSection{Kind: kind, Key: key, RC: -1})
		current = len(sections) - 1
	}
	flush()
	return sections
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}

type probeData struct {
	host     string
	os       string
	tz       string
	now      int64
	sections []probeSection
	mtimes   map[string]int64 // path -> mtime; missing paths absent
	statted  map[string]bool
}

func newProbeData(host string, sections []probeSection) *probeData {
	p := &probeData{host: host, sections: sections, mtimes: map[string]int64{}, statted: map[string]bool{}}
	for _, s := range sections {
		switch s.Kind {
		case "os":
			p.os = s.Body
		case "tz":
			if _, zone, ok := strings.Cut(strings.TrimSpace(s.Body), "zoneinfo/"); ok && s.RC == 0 {
				p.tz = zone
			}
		case "now":
			p.now, _ = strconv.ParseInt(strings.TrimSpace(s.Body), 10, 64)
		case "mtime":
			p.statted[s.Key] = true
			if s.RC == 0 {
				if v, err := strconv.ParseInt(strings.TrimSpace(s.Body), 10, 64); err == nil {
					p.mtimes[s.Key] = v
				}
			}
		}
	}
	return p
}

func (p *probeData) find(kind string) []probeSection {
	var out []probeSection
	for _, s := range p.sections {
		if s.Kind == kind {
			out = append(out, s)
		}
	}
	return out
}

func (p *probeData) one(kind, key string) (probeSection, bool) {
	for _, s := range p.sections {
		if s.Kind == kind && s.Key == key {
			return s, true
		}
	}
	return probeSection{}, false
}

func (p *probeData) collect(source string) ([]cronJob, cronAccess) {
	switch source {
	case "launchd":
		if p.os != "Darwin" {
			return nil, cronAccess{State: "not_scanned", Detail: "macOS only"}
		}
		return p.launchd()
	case "crontab":
		return p.crontab()
	case "systemd":
		if p.os != "Linux" {
			return nil, cronAccess{State: "not_scanned", Detail: "Linux only"}
		}
		return p.systemd()
	case "codex":
		return p.codex()
	case "claude-desktop":
		if p.os != "Darwin" {
			return nil, cronAccess{State: "not_scanned", Detail: "desktop app state is read on macOS only"}
		}
		return p.claudeDesktop()
	case "herdr-automations":
		return p.herdrAutomations()
	case "claude-cloud":
		return nil, cronAccess{State: "not_scanned", Detail: "cloud routines have no on-disk state; list them from a Claude session"}
	}
	return nil, cronAccess{State: "not_scanned"}
}

func (p *probeData) newJob(source, id string) cronJob {
	job := cronJob{Host: p.host, Source: source, ID: id, Name: id, TZ: p.tz, State: "scheduled"}
	if p.tz != "" {
		job.Inferred = append(job.Inferred, "tz")
	}
	return job
}

func unixString(sec int64) string {
	if sec <= 0 {
		return ""
	}
	return time.Unix(sec, 0).Format(time.RFC3339)
}

// pathTokenPattern mirrors paths() in crons_probe.sh.
var pathTokenPattern = regexp.MustCompile(`(?:^|[\s>="'(:])(~?/[A-Za-z0-9._/+@%-]+)`)
var envNamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
var redirectPattern = regexp.MustCompile(`>>?\s*(~?/[A-Za-z0-9._/+@%-]+)`)

// missingPaths reports path tokens in text that the probe stat'ed and did
// not find, excluding redirect targets (a log a job creates itself).
func (p *probeData) missingPaths(text string) []string {
	skip := map[string]bool{}
	for _, m := range redirectPattern.FindAllStringSubmatch(text, -1) {
		skip[m[1]] = true
	}
	var out []string
	seen := map[string]bool{}
	for _, m := range pathTokenPattern.FindAllStringSubmatch(text, -1) {
		path := m[1]
		if skip[path] || seen[path] || !p.statted[path] {
			continue
		}
		seen[path] = true
		if _, ok := p.mtimes[path]; !ok && !p.hasLongerPath(path) {
			out = append(out, "path does not exist: "+path)
		}
	}
	return out
}

// hasLongerPath reports whether path is the leading word of an existing path
// with spaces, as in an unquoted "Application Support" directory.
func (p *probeData) hasLongerPath(path string) bool {
	for other := range p.mtimes {
		if strings.HasPrefix(other, path+" ") {
			return true
		}
	}
	return false
}

func (p *probeData) latestMtime(paths ...string) int64 {
	var latest int64
	for _, path := range paths {
		if v := p.mtimes[path]; v > latest {
			latest = v
		}
	}
	return latest
}

// launchd

var launchdKnownKeys = strings.Fields(`Label Disabled UserName GroupName inetdCompatibility LimitLoadToHosts
LimitLoadFromHosts LimitLoadToSessionType LimitLoadToHardware LimitLoadFromHardware Program ProgramArguments
EnableGlobbing EnableTransactions EnablePressuredExit OnDemand ServiceIPC KeepAlive RunAtLoad RootDirectory
WorkingDirectory EnvironmentVariables Umask TimeOut ExitTimeOut ThrottleInterval InitGroups WatchPaths
QueueDirectories StartOnMount StartInterval StartCalendarInterval StandardInPath StandardOutPath
StandardErrorPath Debug WaitForDebugger SoftResourceLimits HardResourceLimits Nice ProcessType
AbandonProcessGroup LowPriorityIO LowPriorityBackgroundIO MaterializeDatalessFiles LaunchOnlyOnce MachServices
Sockets LaunchEvents SessionCreate LegacyTimers AssociatedBundleIdentifiers BundleProgram POSIXSpawnType
KeepAliveMode MinimalBootProfile ServiceDescription`)

var launchdCalendarKeys = []string{"Minute", "Hour", "Day", "Weekday", "Month"}

func caseMatch(key string, known []string) (string, bool) {
	for _, k := range known {
		if k == key {
			return k, true
		}
	}
	for _, k := range known {
		if strings.EqualFold(k, key) {
			return k, false
		}
	}
	return "", false
}

func keyProblems(dict map[string]any, known []string, where string) []string {
	keys := make([]string, 0, len(dict))
	for k := range dict {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var out []string
	for _, key := range keys {
		want, exact := caseMatch(key, known)
		switch {
		case exact:
		case want != "":
			out = append(out, fmt.Sprintf("%skey %q is ignored by launchd; did you mean %q?", where, key, want))
		default:
			out = append(out, fmt.Sprintf("%sunknown key %q", where, key))
		}
	}
	return out
}

func (p *probeData) launchd() ([]cronJob, cronAccess) {
	disabled := map[string]bool{}
	if s, ok := p.one("launchd-disabled", ""); ok {
		for _, line := range strings.Split(s.Body, "\n") {
			label, state, ok := strings.Cut(strings.TrimSpace(line), "=>")
			state = strings.TrimSpace(state)
			if ok && (state == "disabled" || state == "true") {
				disabled[strings.Trim(strings.TrimSpace(label), `"`)] = true
			}
		}
	}
	var jobs []cronJob
	var unreadable []string
	for _, s := range p.find("plist") {
		var plist map[string]any
		if s.RC != 0 || json.Unmarshal([]byte(s.Body), &plist) != nil {
			unreadable = append(unreadable, filepath.Base(s.Key)+": "+firstLine(s.Body))
			continue
		}
		scheduled := false
		for key := range plist {
			if strings.EqualFold(key, "StartCalendarInterval") || strings.EqualFold(key, "StartInterval") {
				scheduled = true
			}
		}
		label, _ := plist["Label"].(string)
		if label == "" {
			label = strings.TrimSuffix(filepath.Base(s.Key), ".plist")
		}
		job := p.newJob("launchd", label)
		job.Unit, job.Plist = label, s.Key
		job.Problems = keyProblems(plist, launchdKnownKeys, "")

		var schedules []string
		if v, ok := plist["StartInterval"]; ok {
			schedules = append(schedules, fmt.Sprintf("every %vs", v))
		}
		var entries []any
		switch v := plist["StartCalendarInterval"].(type) {
		case map[string]any:
			entries = []any{v}
		case []any:
			entries = v
		}
		for _, e := range entries {
			dict, _ := e.(map[string]any)
			fields := map[string]string{}
			for k, v := range dict {
				if want, exact := caseMatch(k, launchdCalendarKeys); exact {
					fields[want] = fmt.Sprint(v)
				}
			}
			job.Problems = append(job.Problems, keyProblems(dict, launchdCalendarKeys, "StartCalendarInterval: ")...)
			if len(fields) == 0 {
				job.Problems = append(job.Problems, "StartCalendarInterval entry has no recognized key; launchd fires it every minute")
			}
			cronField := func(k string) string {
				if v, ok := fields[k]; ok {
					return v
				}
				return "*"
			}
			schedules = append(schedules, strings.Join([]string{cronField("Minute"), cronField("Hour"), cronField("Day"), cronField("Month"), cronField("Weekday")}, " "))
		}
		job.Schedule = strings.Join(schedules, "; ")

		var args []string
		if list, ok := plist["ProgramArguments"].([]any); ok {
			for _, a := range list {
				args = append(args, fmt.Sprint(a))
			}
		}
		if prog, ok := plist["Program"].(string); ok && len(args) == 0 {
			args = []string{prog}
		}
		job.Command = shellJoin(unwrapCronExec(args))
		checked := append([]string{}, args...)
		if wd, ok := plist["WorkingDirectory"].(string); ok {
			checked = append(checked, wd)
		}
		for _, arg := range checked {
			if _, found := p.mtimes[arg]; strings.HasPrefix(arg, "/") && p.statted[arg] {
				if !found {
					job.Problems = append(job.Problems, "path does not exist: "+arg)
				}
				continue
			}
			job.Problems = append(job.Problems, p.missingPaths(arg)...)
		}

		outPath, _ := plist["StandardOutPath"].(string)
		errPath, _ := plist["StandardErrorPath"].(string)
		job.Log = outPath
		if job.Log == "" {
			job.Log = errPath
		}
		if t := p.latestMtime(outPath, errPath); t > 0 {
			job.LastRun = unixString(t)
			job.Inferred = append(job.Inferred, "last_run")
		}

		running, exitReason := "", ""
		if lc, ok := p.one("launchctl", s.Key); !ok || lc.RC != 0 {
			job.State = "not_loaded"
		} else {
			for _, line := range strings.Split(lc.Body, "\n") {
				k, v, ok := strings.Cut(strings.TrimSpace(line), " = ")
				if !ok {
					continue
				}
				switch k {
				case "state":
					if running == "" {
						running = v
					}
				case "runs":
					if n, err := strconv.Atoi(v); err == nil {
						job.Runs = &n
					}
				case "last exit code": // "2", or "78: EX_CONFIG"
					code, _, _ := strings.Cut(v, ":")
					if n, err := strconv.Atoi(code); err == nil {
						job.LastExit = &n
					}
				case "last exit reason": // the kernel killed it, e.g. OS_REASON_CODESIGNING
					exitReason = v
				}
			}
		}
		if disabled[label] || plist["Disabled"] == true {
			job.State = "disabled"
		}
		if !scheduled {
			// Services (KeepAlive, RunAtLoad, WatchPaths) are not schedules;
			// they are reported only when their last exit was non-zero.
			if (job.LastExit == nil || *job.LastExit == 0) && exitReason == "" || job.State == "disabled" {
				continue
			}
			job.Schedule = launchdTrigger(plist)
			job.State, job.LastStatus = "service", running
			job.Inferred = append(job.Inferred, "state")
			if exitReason != "" {
				job.Problems = append(job.Problems, "last run killed by the system: "+exitReason)
			} else if plist["KeepAlive"] != nil && plist["KeepAlive"] != false && job.Runs != nil && *job.Runs >= 10 {
				job.Problems = append(job.Problems, fmt.Sprintf("crash loop: KeepAlive restarted it %d times, last exit %d", *job.Runs, *job.LastExit))
			} else {
				job.Problems = append(job.Problems, fmt.Sprintf("last exit %d", *job.LastExit))
			}
		} else if exitReason != "" && job.State != "disabled" {
			job.Problems = append(job.Problems, "last run killed by the system: "+exitReason)
		}
		jobs = append(jobs, job)
	}
	access := cronAccess{}
	if len(unreadable) > 0 {
		access.Detail = "unreadable plists: " + strings.Join(unreadable, "; ")
		if len(jobs) == 0 {
			access.State = "unreadable"
		}
	}
	return jobs, access
}

func launchdTrigger(plist map[string]any) string {
	var out []string
	for _, key := range []string{"KeepAlive", "RunAtLoad", "WatchPaths", "QueueDirectories", "StartOnMount", "MachServices", "Sockets"} {
		if v, ok := plist[key]; ok && v != false {
			out = append(out, key)
		}
	}
	if len(out) == 0 {
		return "on demand"
	}
	return strings.Join(out, ", ")
}

// shellJoin quotes args for sh, bash or zsh, including the one ssh starts on
// another host: no argument may run a command (`...`), expand into more
// arguments ({a,b}, [x], ~) or start a comment (#).
func shellJoin(args []string) string {
	quoted := make([]string, len(args))
	for i, a := range args {
		if a == "" || strings.ContainsAny(a, " \t\n'\"$&|;<>*?()`\\#~{}[]!^") {
			quoted[i] = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
		} else {
			quoted[i] = a
		}
	}
	return strings.Join(quoted, " ")
}

// crontab

func (p *probeData) crontab() ([]cronJob, cronAccess) {
	s, ok := p.one("crontab", "")
	if !ok {
		return nil, cronAccess{Detail: "crontab not installed"}
	}
	if s.RC != 0 {
		if strings.Contains(s.Body, "no crontab for") {
			return nil, cronAccess{Detail: "no crontab"}
		}
		return nil, cronAccess{State: "unreadable", Detail: firstLine(s.Body)}
	}
	var jobs []cronJob
	tz := ""
	for _, raw := range strings.Split(s.Body, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if name, value, ok := strings.Cut(line, "="); ok && envNamePattern.MatchString(strings.TrimSpace(name)) {
			if n := strings.TrimSpace(name); n == "CRON_TZ" || n == "TZ" {
				tz = strings.Trim(strings.TrimSpace(value), `"'`)
			}
			continue
		}
		var schedule, command string
		fields := strings.Fields(line)
		if strings.HasPrefix(line, "@") {
			if fields[0] == "@reboot" || len(fields) < 2 {
				continue // a boot hook, not a schedule
			}
			schedule, command = fields[0], strings.TrimSpace(strings.TrimPrefix(line, fields[0]))
		} else {
			if len(fields) < 6 {
				continue
			}
			schedule = strings.Join(fields[:5], " ")
			rest := line
			for i := 0; i < 5; i++ {
				rest = strings.TrimSpace(rest)
				rest = rest[strings.IndexAny(rest, " \t"):]
			}
			command = strings.TrimSpace(rest)
		}
		sum := sha256.Sum256([]byte(schedule + " " + command))
		job := p.newJob("crontab", "crontab-"+hex.EncodeToString(sum[:4]))
		job.Name = cronCommandName(command)
		job.Schedule, job.Command = schedule, command
		if tz != "" {
			job.TZ = tz
			job.Inferred = removeString(job.Inferred, "tz")
		}
		var logs []string
		for _, m := range redirectPattern.FindAllStringSubmatch(command, -1) {
			logs = append(logs, m[1])
		}
		if len(logs) > 0 {
			job.Log = logs[0]
			job.Inferred = append(job.Inferred, "log")
			if t := p.latestMtime(logs...); t > 0 {
				job.LastRun = unixString(t)
				job.Inferred = append(job.Inferred, "last_run")
			}
		}
		job.Problems = p.missingPaths(command)
		jobs = append(jobs, job)
	}
	return jobs, cronAccess{}
}

// cronEnvPrefixPattern matches the NAME=value assignments a command starts
// with.
var cronEnvPrefixPattern = regexp.MustCompile(`^(\s*[A-Za-z_][A-Za-z0-9_]*=('[^']*'|"[^"]*"|\S)*\s+)+`)

// cronCommandName names a crontab job after the program the line ends up
// running: the last command, without assignments and redirects, with the
// program's base name.
func cronCommandName(command string) string {
	segment := command
	for _, sep := range []string{";", "&&", "||"} {
		if i := strings.LastIndex(segment, sep); i >= 0 {
			segment = segment[i+len(sep):]
		}
	}
	segment = cronEnvPrefixPattern.ReplaceAllString(segment, "")
	var words []string
	for _, word := range strings.Fields(segment) {
		if strings.ContainsAny(word, "<>") {
			break
		}
		words = append(words, strings.Trim(word, `"'`))
	}
	if len(words) == 0 {
		return truncate(command, 60)
	}
	words[0] = filepath.Base(words[0])
	return truncate(strings.Join(words, " "), 60)
}

func truncate(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) <= n {
		return s
	}
	return s[:n-3] + "..."
}

// systemd

func parseShow(body string) map[string][]string {
	out := map[string][]string{}
	for _, line := range strings.Split(body, "\n") {
		if k, v, ok := strings.Cut(line, "="); ok {
			out[k] = append(out[k], v)
		}
	}
	return out
}

// braceField pulls "name=value" out of systemd's "{ a=1 ; b=2 }" property form.
func braceField(value, name string) string {
	for _, part := range strings.Split(strings.Trim(value, "{} "), " ; ") {
		if k, v, ok := strings.Cut(strings.TrimSpace(part), "="); ok && k == name {
			return v
		}
	}
	return ""
}

func (p *probeData) systemd() ([]cronJob, cronAccess) {
	s, ok := p.one("timers", "")
	if !ok {
		return nil, cronAccess{Detail: "systemctl not installed"}
	}
	if s.RC != 0 {
		return nil, cronAccess{State: "unreadable", Detail: firstLine(s.Body)}
	}
	var listed []struct {
		Unit string `json:"unit"`
		Last int64  `json:"last"`
	}
	if err := json.Unmarshal([]byte(s.Body), &listed); err != nil {
		return nil, cronAccess{State: "unreadable", Detail: "list-timers: " + err.Error()}
	}
	lastRun := map[string]int64{}
	for _, t := range listed {
		lastRun[t.Unit] = t.Last
	}
	var jobs []cronJob
	for _, t := range p.find("timer") {
		props := parseShow(t.Body)
		job := p.newJob("systemd", t.Key)
		var schedules []string
		for _, v := range props["TimersCalendar"] {
			if c := braceField(v, "OnCalendar"); c != "" {
				schedules = append(schedules, "OnCalendar="+c)
			}
		}
		for _, v := range props["TimersMonotonic"] {
			for _, part := range strings.Split(strings.Trim(v, "{} "), " ; ") {
				if k, val, ok := strings.Cut(strings.TrimSpace(part), "="); ok && strings.HasPrefix(k, "On") {
					schedules = append(schedules, strings.TrimSuffix(k, "USec")+"Sec="+val)
				}
			}
		}
		job.Schedule = strings.Join(schedules, "; ")
		if first(props["ActiveState"]) != "active" {
			job.State = "not_loaded"
		}
		if frag := first(props["FragmentPath"]); strings.HasPrefix(frag, "/usr/") || strings.HasPrefix(frag, "/lib/") {
			job.CreatedBy = "system"
			job.Inferred = append(job.Inferred, "created_by")
		}
		if last := lastRun[t.Key]; last > 0 {
			job.LastRun = unixString(last / 1_000_000)
		}
		if svc, ok := p.one("service", t.Key); ok {
			sp := parseShow(svc.Body)
			job.Command = braceField(first(sp["ExecStart"]), "argv[]")
			job.Log = first(sp["StandardOutput"])
			job.LastStatus = first(sp["Result"])
			if first(sp["ExecMainStartTimestamp"]) != "" {
				if n, err := strconv.Atoi(first(sp["ExecMainStatus"])); err == nil {
					job.LastExit = &n
				}
			}
			job.Problems = p.missingPaths(job.Command)
		}
		jobs = append(jobs, job)
	}
	return jobs, cronAccess{}
}

func first(values []string) string {
	if len(values) == 0 {
		return ""
	}
	return values[0]
}

// SQLite sources: the probe streams the database files back and they are
// opened from a local temporary copy, so nothing is written on the host.

func (p *probeData) querySQLite(kind, dbName, query string) ([]map[string]any, error) {
	if _, err := exec.LookPath("sqlite3"); err != nil {
		return nil, errors.New("sqlite3 is not installed on this machine")
	}
	dir, err := os.MkdirTemp("", "tackroom-crons-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	for _, s := range p.find(kind) {
		if s.RC != 0 {
			return nil, fmt.Errorf("read %s: %s", s.Key, firstLine(s.Body))
		}
		data, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(s.Body), ""))
		if err != nil {
			return nil, fmt.Errorf("decode %s: %w", s.Key, err)
		}
		if err := os.WriteFile(filepath.Join(dir, s.Key), data, 0o600); err != nil {
			return nil, err
		}
	}
	out, err := exec.Command("sqlite3", "-json", filepath.Join(dir, dbName), query).CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("%s: %s", dbName, firstLine(strings.TrimSpace(string(out))))
	}
	var rows []map[string]any
	if strings.TrimSpace(string(out)) == "" {
		return rows, nil
	}
	if err := json.Unmarshal(out, &rows); err != nil {
		return nil, fmt.Errorf("%s: %w", dbName, err)
	}
	return rows, nil
}

func asString(v any) string {
	if v == nil {
		return ""
	}
	return fmt.Sprint(v)
}

func asInt(v any) (int, bool) {
	f, ok := v.(float64)
	return int(f), ok
}

// epochString accepts seconds or milliseconds.
func epochString(v any) string {
	f, ok := v.(float64)
	if !ok || f <= 0 {
		return ""
	}
	sec := int64(f)
	if sec > 1e11 {
		sec /= 1000
	}
	return unixString(sec)
}

// codex

func (p *probeData) codex() ([]cronJob, cronAccess) {
	if len(p.find("codex-db")) == 0 {
		return nil, cronAccess{Detail: "no Codex database"}
	}
	rows, err := p.querySQLite("codex-db", "codex-dev.db", `select a.id, a.name, a.status, a.rrule, a.prompt, a.last_run_at,
		(select count(*) from automation_runs r where r.automation_id = a.id) as runs,
		(select r.status from automation_runs r where r.automation_id = a.id order by r.created_at desc limit 1) as last_status
		from automations a`)
	if err != nil {
		return nil, cronAccess{State: "unreadable", Detail: err.Error()}
	}
	var jobs []cronJob
	for _, row := range rows {
		job := p.newJob("codex", asString(row["id"]))
		job.Name = asString(row["name"])
		job.Schedule = asString(row["rrule"])
		job.Command = "prompt: " + truncate(asString(row["prompt"]), 60)
		job.LastRun = epochString(row["last_run_at"])
		job.LastStatus = asString(row["last_status"])
		if n, ok := asInt(row["runs"]); ok {
			job.Runs = &n
		}
		switch status := strings.ToLower(asString(row["status"])); status {
		case "active":
		default:
			job.State = status
		}
		jobs = append(jobs, job)
	}
	return jobs, cronAccess{}
}

// claude desktop

func (p *probeData) claudeDesktop() ([]cronJob, cronAccess) {
	runs := map[string]int{}
	for _, s := range p.find("claude-run") {
		var session struct {
			ScheduledTaskID string `json:"scheduledTaskId"`
		}
		if json.Unmarshal([]byte(s.Body), &session) == nil && session.ScheduledTaskID != "" {
			runs[session.ScheduledTaskID]++
		}
	}
	var jobs []cronJob
	var unreadable []string
	seen := map[string]bool{}
	for _, s := range p.find("claude-tasks") {
		var doc struct {
			ScheduledTasks []struct {
				ID             string `json:"id"`
				CronExpression string `json:"cronExpression"`
				FireAt         int64  `json:"fireAt"`
				Enabled        bool   `json:"enabled"`
				FilePath       string `json:"filePath"`
				LastRunAt      string `json:"lastRunAt"`
			} `json:"scheduledTasks"`
		}
		if s.RC != 0 || json.Unmarshal([]byte(s.Body), &doc) != nil {
			unreadable = append(unreadable, firstLine(s.Body))
			continue
		}
		now := time.Unix(p.now, 0)
		for _, t := range doc.ScheduledTasks {
			seen[t.ID] = true
			schedule := t.CronExpression
			if schedule == "" && t.FireAt > 0 {
				fireAt := time.UnixMilli(t.FireAt)
				// One-time tasks stay in scheduled-tasks.json forever after they
				// finish or expire. Drop completed ones and anything more than a
				// day past its fire time so Crons shows only active or recent work.
				if (!t.Enabled && t.LastRunAt != "") || now.Sub(fireAt) > 24*time.Hour {
					continue
				}
				if loc, ok := jobLocation(p.tz); ok {
					fireAt = fireAt.In(loc)
				}
				schedule = "Once " + fireAt.Format("2006-01-02 15:04")
			}
			job := p.newJob("claude-desktop", t.ID)
			job.Schedule, job.Command, job.LastRun = schedule, t.FilePath, t.LastRunAt
			n := runs[t.ID]
			job.Runs = &n
			if !t.Enabled {
				job.State = "disabled"
			}
			if skill, ok := p.one("claude-skill", t.FilePath); ok {
				if desc := frontmatterValue(skill.Body, "description"); desc != "" {
					job.Name = t.ID + ": " + desc
				}
			} else if t.FilePath != "" {
				job.Problems = append(job.Problems, "task file not found: "+t.FilePath)
			}
			missedRuns(&job, now)
			jobs = append(jobs, job)
		}
	}
	for _, s := range p.find("claude-skill") {
		id := filepath.Base(filepath.Dir(s.Key))
		if seen[id] {
			continue
		}
		job := p.newJob("claude-desktop", id)
		job.Command, job.State = s.Key, "not_loaded"
		job.Problems = []string{"task file has no schedule in the desktop app"}
		jobs = append(jobs, job)
	}
	access := cronAccess{}
	if len(unreadable) > 0 {
		access.Detail = "unreadable scheduled-tasks.json: " + strings.Join(unreadable, "; ")
		if len(jobs) == 0 {
			access.State = "unreadable"
		}
	}
	return jobs, access
}

// herdr-automations

// herdrAutomationsProcess matches a ps args line whose executable is
// herdr-automations, also under a path with spaces.
var herdrAutomationsProcess = regexp.MustCompile(`^(?:.*/)?herdr-automations(?:\s|$)`)

// herdrAutomations reads the plugin's automations.yaml and history.jsonl. An
// automation's last result is its last terminal history event; the scheduler
// is alive when the pid in daemon.pid is a running herdr-automations.
func (p *probeData) herdrAutomations() ([]cronJob, cronAccess) {
	s, ok := p.one("ha-config", "")
	if !ok || (s.RC != 0 && strings.Contains(s.Body, "No such file")) {
		return nil, cronAccess{Detail: "no automations.yaml"}
	}
	var doc struct {
		Paused      bool `yaml:"paused"`
		Automations []struct {
			Name     string `yaml:"name"`
			Cron     string `yaml:"cron"`
			Agent    string `yaml:"agent"`
			Template string `yaml:"template"`
			Workflow string `yaml:"workflow"`
			Model    string `yaml:"model"`
			Prompt   string `yaml:"prompt"`
			Disabled bool   `yaml:"disabled"`
		} `yaml:"automations"`
	}
	if s.RC != 0 || yaml.Unmarshal([]byte(s.Body), &doc) != nil {
		return nil, cronAccess{State: "unreadable", Detail: "automations.yaml: " + firstLine(s.Body)}
	}

	type event struct {
		RunID      string `json:"run_id"`
		Automation string `json:"automation"`
		Status     string `json:"status"`
		At         string `json:"at"`
		Error      string `json:"error"`
		Seen       bool   `json:"seen"` // an inbox marker copying an older event
	}
	last := map[string]event{}
	runs := map[string]map[string]bool{}
	var details []string
	h, haveHistory := p.one("ha-history", "")
	if haveHistory && h.RC != 0 && strings.Contains(h.Body, "No such file") {
		haveHistory = false
	}
	if haveHistory && h.RC != 0 {
		details = append(details, "history.jsonl unreadable: "+firstLine(h.Body))
	}
	malformed := 0
	if haveHistory && h.RC == 0 {
		for _, line := range strings.Split(h.Body, "\n") {
			var e event
			if strings.TrimSpace(line) == "" {
				continue
			}
			if json.Unmarshal([]byte(line), &e) != nil {
				malformed++
				continue
			}
			if e.Seen {
				continue
			}
			switch e.Status {
			case "done", "failed", "cancelled":
				if runs[e.Automation] == nil {
					runs[e.Automation] = map[string]bool{}
				}
				runs[e.Automation][e.RunID] = true
			case "missed", "skipped", "invalid":
			default:
				continue
			}
			last[e.Automation] = e
		}
	}

	if malformed > 0 {
		details = append(details, fmt.Sprintf("%d malformed history line(s) skipped; run counts may be incomplete", malformed))
	}
	alive, known := false, true
	if pid, ok := p.one("ha-pid", ""); ok && pid.RC != 0 && !strings.Contains(pid.Body, "No such file") {
		known = false // daemon.pid exists but cannot be read
	}
	if d, ok := p.one("ha-daemon", ""); ok && d.RC == 0 {
		alive = herdrAutomationsProcess.MatchString(strings.TrimSpace(d.Body))
	}
	switch {
	case !known:
		details = append([]string{"scheduler state unreadable"}, details...)
	case alive:
		details = append([]string{"scheduler running"}, details...)
	default:
		details = append([]string{"scheduler not running"}, details...)
	}

	var jobs []cronJob
	for _, a := range doc.Automations {
		job := p.newJob("herdr-automations", a.Name)
		job.Schedule = a.Cron
		agent := a.Agent
		switch {
		case a.Workflow != "":
			agent = "workflow " + a.Workflow
		case a.Template != "":
			agent = "template " + a.Template
		case agent == "":
			agent = "claude"
		}
		if a.Model != "" {
			agent += " " + a.Model
		}
		job.Command = agent
		if prompt := firstLine(strings.TrimSpace(a.Prompt)); prompt != "" {
			job.Command += ": " + truncate(prompt, 60)
		}
		// Unreadable history leaves runs unknown rather than zero.
		if !haveHistory || h.RC == 0 {
			n := len(runs[a.Name])
			job.Runs = &n
		}
		if e, ok := last[a.Name]; ok {
			job.LastRun, job.LastStatus = e.At, e.Status
			switch e.Status {
			case "failed", "missed", "invalid":
				msg := "last run " + e.Status
				if e.Error != "" {
					msg += ": " + truncate(e.Error, 160)
				}
				job.Problems = append(job.Problems, msg)
			}
		}
		switch {
		case a.Disabled:
			job.State = "disabled"
		case doc.Paused:
			job.State = "paused"
		case known && !alive:
			job.State = "dead"
			job.Problems = append(job.Problems, "enabled, but the herdr-automations scheduler is not running on this host")
		}
		job.Inferred = append(job.Inferred, "state")
		missedRuns(&job, time.Unix(p.now, 0))
		jobs = append(jobs, job)
	}
	return jobs, cronAccess{Detail: strings.Join(details, "; ")}
}

func frontmatterValue(body, key string) string {
	for _, line := range strings.Split(body, "\n") {
		if k, v, ok := strings.Cut(line, ":"); ok && strings.TrimSpace(k) == key {
			return strings.Trim(strings.TrimSpace(v), `"'`)
		}
	}
	return ""
}

// cronResultAndLastRun are the "result" and "last run" cells of a job: its last
// exit or status, and its last run in local time.
func cronResultAndLastRun(j cronJob) (result, lastRun string) {
	result = j.LastStatus
	if j.LastExit != nil {
		result = "exit " + strconv.Itoa(*j.LastExit)
	}
	lastRun = j.LastRun
	if t, err := time.Parse(time.RFC3339, lastRun); err == nil {
		lastRun = t.Local().Format("2006-01-02 15:04")
	}
	return result, lastRun
}

// expandCronOutput expands ~ and environment variables in a declared output
// path or glob. Only a local job is expanded: another host's home and
// environment are not known here, so its path stays as declared.
func expandCronOutput(output, host string) string {
	if output == "" || (host != "" && host != "local") {
		return ""
	}
	home, _ := os.UserHomeDir()
	output = os.ExpandEnv(output)
	if output == "~" || strings.HasPrefix(output, "~/") {
		output = home + output[1:] // not filepath.Join: it would clean ".." away
	}
	return output
}

// printCronsTable prints the scan as tables. On a terminal the tables fit its
// width; anywhere else they keep every column.
func printCronsTable(result cronsScanResult) {
	fmt.Fprint(ui.Writer(os.Stdout), renderCronsTable(result, ui.Width(os.Stdout), term.IsTerminal(os.Stdout.Fd())))
}

// renderCronsTable is the access table, the jobs table, then the outputs and
// problems the jobs list, so a pane that shows only the tail shows the jobs
// and problems. With fit false the tables are bordered with every column, for
// a pipe or a file. With fit true a table that does not fit width loses its
// borders, and then columns, until it does (cronJobsLayouts).
func renderCronsTable(result cronsScanResult, width int, fit bool) string {
	var b strings.Builder
	// Both tables are drawn the same way: bordered only where both fit.
	access := renderCronAccess(result.Access, width, false)
	jobs, bordered := renderCronJobs(result.Jobs, width, fit, true)
	if fit && (!bordered || lipgloss.Width(access) > width) {
		access = renderCronAccess(result.Access, width, true)
		if bordered {
			jobs, _ = renderCronJobs(result.Jobs, width, fit, false)
		}
	}
	b.WriteString(access)
	b.WriteString("\n\n")
	b.WriteString(jobs)
	b.WriteString("\n")

	var outputs []string
	for _, j := range result.Jobs {
		if j.Output != "" {
			path := j.OutputExpanded
			if path == "" {
				path = j.Output
			}
			outputs = append(outputs, fmt.Sprintf("%s %s %s: %s", j.Host, j.Source, j.ID, path))
		}
	}
	// A line of a list wraps between words on a terminal, with its
	// continuation indented; into a pipe it stays one line.
	list := func(title string, lines []string) {
		if len(lines) == 0 {
			return
		}
		b.WriteString("\n" + title + "\n")
		for _, line := range lines {
			parts := []string{line}
			if fit {
				parts = packItems(strings.Split(line, " "), "", max(width-4, 10))
			}
			b.WriteString("  " + strings.Join(parts, "\n    ") + "\n")
		}
	}
	list("Outputs:", outputs)

	var problems []string
	for _, j := range result.Jobs {
		for _, prob := range j.Problems {
			problems = append(problems, fmt.Sprintf("%s %s %s: %s", j.Host, j.Source, j.ID, prob))
		}
	}
	list("Problems:", problems)
	return b.String()
}

// cronJobsLayout is one way to draw the jobs table: the border, the columns,
// and how far the id and schedule cells are cut.
type cronJobsLayout struct {
	bordered    bool
	columns     []string
	idLen       int
	scheduleLen int
	shortRun    bool // last run as MM-DD HH:MM
}

// cronJobsLayouts lists the layouts from the full bordered table, which is also
// what a pipe gets, to the narrowest, each cutting more than the one before.
func cronJobsLayouts() []cronJobsLayout {
	all := []string{"host", "source", "id", "schedule", "state", "last run", "result", "runs", "problems"}
	without := func(columns []string, names ...string) []string {
		return slices.DeleteFunc(slices.Clone(columns), func(c string) bool { return slices.Contains(names, c) })
	}
	noProblems := without(all, "problems") // the Problems section lists them
	noRuns := without(noProblems, "runs")
	noSource := without(noRuns, "source")
	noSchedule := without(noSource, "schedule")
	return []cronJobsLayout{
		{true, all, 40, 28, false},
		{false, all, 40, 28, false},
		{false, noProblems, 40, 28, false},
		{false, noRuns, 40, 28, false},
		{false, noRuns, 40, 16, false},
		{false, noSource, 40, 16, false},
		{false, noSchedule, 40, 16, false},
		{false, noSchedule, 24, 16, true},
		{false, []string{"host", "id", "state", "result"}, 24, 16, true},
		{false, []string{"host", "id", "state", "result"}, 18, 16, true},
	}
}

// renderCronJobs is the jobs table in the first layout that fits width, or the
// narrowest one, and whether that layout is the bordered one. With border
// false the bordered layout is not tried.
func renderCronJobs(jobs []cronJob, width int, fit, border bool) (string, bool) {
	layouts := cronJobsLayouts()
	switch {
	case !fit:
		layouts = layouts[:1]
	case !border:
		layouts = layouts[1:]
	}
	out, bordered := "", false
	for _, layout := range layouts {
		t := newReportTable(layout.bordered, layout.columns...)
		for _, j := range jobs {
			t.Row(cronJobRow(j, layout)...)
		}
		out, bordered = t.String(), layout.bordered
		if lipgloss.Width(out) <= width {
			break
		}
	}
	return out, bordered
}

// cronJobRow is the cells of one job in the columns of layout. The bordered
// layout cuts the end of a long id, as before; the borderless ones cut its
// middle, because launchd labels share a long prefix.
func cronJobRow(j cronJob, layout cronJobsLayout) []string {
	result, lastRun := cronResultAndLastRun(j)
	if j.LastExit != nil && *j.LastExit != 0 {
		result = ui.Red.Render(result)
	}
	if layout.shortRun {
		if t, err := time.Parse("2006-01-02 15:04", lastRun); err == nil {
			lastRun = t.Format("01-02 15:04")
		}
	}
	id := shortenMiddle(j.ID, layout.idLen)
	if layout.bordered {
		id = truncate(j.ID, layout.idLen)
	}
	runs := ""
	if j.Runs != nil {
		runs = strconv.Itoa(*j.Runs)
	}
	cells := map[string]string{
		"host": j.Host, "source": j.Source, "id": id, "schedule": truncate(j.Schedule, layout.scheduleLen),
		"state": j.State, "last run": lastRun, "result": result, "runs": runs, "problems": strconv.Itoa(len(j.Problems)),
	}
	row := make([]string, len(layout.columns))
	for i, column := range layout.columns {
		row[i] = cells[column]
	}
	return row
}

// shortenMiddle cuts s to n cells by replacing its middle with an ellipsis,
// keeping the head and the tail. A wide character takes two cells.
func shortenMiddle(s string, n int) string {
	if lipgloss.Width(s) <= n {
		return s
	}
	r := []rune(s)
	head, tail := 0, len(r)
	for room := (n - 1) / 2; head < len(r) && lipgloss.Width(string(r[head])) <= room; head++ {
		room -= lipgloss.Width(string(r[head]))
	}
	for room := n - 1 - (n-1)/2; tail > head && lipgloss.Width(string(r[tail-1])) <= room; tail-- {
		room -= lipgloss.Width(string(r[tail-1]))
	}
	return string(r[:head]) + "…" + string(r[tail:])
}

// renderCronAccess is the table of what each host's scan could read. With fit
// false it is bordered; otherwise it has no borders, and its detail is cut to
// the room left, or left out when under 10 columns are left.
func renderCronAccess(access []cronAccess, width int, fit bool) string {
	render := func(bordered bool, detailLen int) string {
		headers := []string{"host", "source", "access", "jobs"}
		if detailLen > 0 {
			headers = append(headers, "detail")
		}
		t := newReportTable(bordered, headers...)
		for _, a := range access {
			row := []string{a.Host, a.Source, a.State, strconv.Itoa(a.Jobs)}
			if detailLen > 0 {
				row = append(row, truncate(a.Detail, detailLen))
			}
			t.Row(row...)
		}
		return t.String()
	}
	if !fit {
		return render(true, 90)
	}
	if full := render(false, 90); lipgloss.Width(full) <= width {
		return full
	}
	// Without the detail column the table is as wide as it will be; the detail
	// column takes what is left of width, less its two columns of padding.
	left := width - lipgloss.Width(render(false, 0)) - 2
	if left < 10 {
		return render(false, 0)
	}
	return render(false, left)
}

// Missed-run check for schedulers that record their own last run. Log mtimes
// are not used: a job that runs but writes nothing would look stale.

var cronMacros = map[string]string{
	"@yearly": "0 0 1 1 *", "@annually": "0 0 1 1 *", "@monthly": "0 0 1 * *",
	"@weekly": "0 0 * * 0", "@daily": "0 0 * * *", "@midnight": "0 0 * * *", "@hourly": "0 * * * *",
}

type cronSpec struct {
	fields         [5]map[int]bool
	domAny, dowAny bool
}

// parseCronSpec reads a five-field numeric cron expression; names and
// extensions return false so the caller skips the check.
func parseCronSpec(expr string) (cronSpec, bool) {
	if m, ok := cronMacros[strings.TrimSpace(expr)]; ok {
		expr = m
	}
	parts := strings.Fields(expr)
	if len(parts) != 5 {
		return cronSpec{}, false
	}
	bounds := [5][2]int{{0, 59}, {0, 23}, {1, 31}, {1, 12}, {0, 7}}
	var spec cronSpec
	for i, part := range parts {
		set := map[int]bool{}
		for _, item := range strings.Split(part, ",") {
			rangePart, stepPart, hasStep := strings.Cut(item, "/")
			step := 1
			if hasStep {
				n, err := strconv.Atoi(stepPart)
				if err != nil || n <= 0 {
					return cronSpec{}, false
				}
				step = n
			}
			lo, hi := bounds[i][0], bounds[i][1]
			if rangePart != "*" {
				a, b, isRange := strings.Cut(rangePart, "-")
				var err error
				if lo, err = strconv.Atoi(a); err != nil {
					return cronSpec{}, false
				}
				hi = lo
				if isRange {
					if hi, err = strconv.Atoi(b); err != nil {
						return cronSpec{}, false
					}
				} else if hasStep {
					hi = bounds[i][1]
				}
			}
			if lo < bounds[i][0] || hi > bounds[i][1] || lo > hi {
				return cronSpec{}, false
			}
			for v := lo; v <= hi; v += step {
				if i == 4 {
					set[v%7] = true // Sunday is both 0 and 7
					continue
				}
				set[v] = true
			}
		}
		spec.fields[i] = set
	}
	spec.domAny, spec.dowAny = parts[2] == "*", parts[4] == "*"
	return spec, true
}

func (c cronSpec) matches(t time.Time) bool {
	if !c.fields[0][t.Minute()] || !c.fields[1][t.Hour()] || !c.fields[3][int(t.Month())] {
		return false
	}
	dom, dow := c.fields[2][t.Day()], c.fields[4][int(t.Weekday())]
	if c.domAny || c.dowAny {
		return dom && dow
	}
	return dom || dow // cron ORs day-of-month and day-of-week when both are set
}

// previousFire returns the latest matching minute strictly before t, looking
// back at most 400 days.
func (c cronSpec) previousFire(t time.Time) (time.Time, bool) {
	t = t.Truncate(time.Minute).Add(-time.Minute)
	for i := 0; i < 400*24*60; i++ {
		if c.matches(t) {
			return t, true
		}
		t = t.Add(-time.Minute)
	}
	return time.Time{}, false
}

func jobLocation(tz string) (*time.Location, bool) {
	if loc, err := time.LoadLocation(tz); err == nil && tz != "" {
		return loc, true
	}
	if t, err := time.Parse("-07:00", tz); err == nil {
		_, offset := t.Zone()
		return time.FixedZone(tz, offset), true
	}
	return nil, false
}

// missedRuns flags a scheduled job whose recorded last run is older than the
// two most recent times it should have fired.
func missedRuns(job *cronJob, now time.Time) {
	if job.State != "scheduled" || job.LastRun == "" {
		return
	}
	spec, ok := parseCronSpec(job.Schedule)
	loc, locOK := jobLocation(job.TZ)
	last, err := time.Parse(time.RFC3339, job.LastRun)
	if !ok || !locOK || err != nil {
		return
	}
	prev, ok := spec.previousFire(now.In(loc))
	if !ok {
		return
	}
	if prev2, ok := spec.previousFire(prev); ok && last.Before(prev2) {
		job.Problems = append(job.Problems, fmt.Sprintf("enabled, but has not run since %s; it should have fired at %s and %s", last.Format("2006-01-02"), prev2.Format("2006-01-02 15:04"), prev.Format("2006-01-02 15:04")))
	}
}
