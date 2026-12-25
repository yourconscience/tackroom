package e2e

import (
	"bufio"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// probeServer is a working MCP server, so a harness can say it connected.
const probeServer = `#!/bin/sh
[ "$1 $PROBE" = "--flag on" ] || exit 1
while IFS= read -r line; do
	id=${line#*\"id\":}; id=${id%%[,\}]*}
	case $line in
	*'"initialize"'*) echo '{"jsonrpc":"2.0","id":'$id',"result":{"protocolVersion":"2025-06-18","capabilities":{"tools":{}},"serverInfo":{"name":"probe","version":"1"}}}' ;;
	*'"tools/list"'*) echo '{"jsonrpc":"2.0","id":'$id',"result":{"tools":[]}}' ;;
	*'"id"'*) echo '{"jsonrpc":"2.0","id":'$id',"result":{}}' ;;
	esac
done
`

// loadable is a home set up for one installed harness with every surface.
func loadable(t *testing.T, name string) *home {
	h := newHome(t)
	h.installed(name)
	h.script("server.sh", probeServer)
	h.script(".agents/hooks/stop.sh", "#!/bin/sh\n")
	h.skill("."+name+"/skills/imported", "")
	h.write(".agents/AGENTS.md", "The e2e passphrase is heliotrope.\n")
	h.ok("setup", "--no-cron")
	h.replace(root, "hooks: []\n", "hooks:\n  - {name: stop, enabled: true, event: Stop, command: ~/.agents/hooks/stop.sh, timeout: 7}\n")
	h.ok("mcp", "add", "probe", "--command", h.path("server.sh"), "--arg", "--flag", "--env", "PROBE=on")
	return h
}

// firstLine runs a harness until done accepts a line of its output, then stops it.
func (h *home) firstLine(done func(line string) bool, input string, args ...string) {
	h.t.Helper()
	cmd := h.command(args...)
	stdin, err := cmd.StdinPipe()
	h.must(err)
	stdout, err := cmd.StdoutPipe()
	h.must(err)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	h.must(cmd.Start())
	timer := time.AfterFunc(30*time.Second, func() { _ = cmd.Process.Kill() })
	defer func() { timer.Stop(); _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	_, err = stdin.Write([]byte(input))
	h.must(err)
	if input == "" { // else it stays open: the app server ends with its input
		h.must(stdin.Close())
	}
	lines := bufio.NewReader(stdout)
	for {
		line, err := lines.ReadString('\n')
		if done(line) {
			return
		}
		if err != nil {
			h.t.Fatalf("%s ended before it answered: %v\n%s", strings.Join(args, " "), err, stderr.String())
		}
	}
}

// What Claude Code itself loads. It never reaches a model: the key is a dummy
// and the address refuses, and it is stopped at the first line it prints.
func TestClaudeCodeLoadsIt(t *testing.T) {
	t.Parallel()
	h := loadable(t, "claude")
	h.env = []string{"ANTHROPIC_API_KEY=e2e", "ANTHROPIC_BASE_URL=http://127.0.0.1:9", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1", "DISABLE_AUTOUPDATER=1"}
	h.write(".agents/.claude-plugin/marketplace.json", `{"name": "mine", "owner": {"name": "me"}, "plugins": [{"name": "demo", "source": "./plugins/demo"}]}`)
	h.write(".agents/plugins/demo/.claude-plugin/plugin.json", `{"name": "demo", "version": "1.0.0", "description": "Demo"}`)
	h.ok("sync")
	h.ok("doctor").has("claude plugin validate passed")

	h.exec("", "claude", "mcp", "list").has("probe", "--flag", "Connected")
	var init value
	h.firstLine(func(line string) bool {
		var event map[string]any
		if json.Unmarshal([]byte(line), &event) != nil || event["subtype"] != "init" {
			return false
		}
		init = value{t, event}
		return true
	}, "", "claude", "-p", "hi", "--output-format", "stream-json", "--verbose")
	contains(t, "skills", init.at("skills").String(), `"imported"`, `"tackroom"`)
	contains(t, "agents", init.at("agents").String(), `"architect"`, `"builder"`, `"general"`, `"researcher"`, `"reviewer"`, `"tester"`)
	init.at("mcp_servers", "probe", "status").is("connected")
	init.at("plugins", "demo", "source").is("demo@mine")

	h.ok("mcp", "remove", "probe")
	h.ok("sync")
	h.exec("", "claude", "mcp", "list").hasNot("probe")
}

func TestCodexLoadsIt(t *testing.T) {
	t.Parallel()
	h := loadable(t, "codex")
	h.ok("mcp", "add", "docs", "--url", "https://mcp.example.com/mcp", "--header", "Authorization: Bearer ${DOCS_TOKEN}")
	h.skill("plug/skills/helper", "")
	h.write("plug/plugin.json", `{`+manifestHead+`"name": "plug", "version": "1.0.0", "description": "Plug"}`)
	h.write("plug/mcp.json", `{"$schema": "https://agent-plugins.org/schemas/1.0.0/mcp.schema.json", "mcpServers": {"plugged": {"type": "stdio", "command": "node"}}}`)
	h.commit("plug", "one", at(10)...)
	h.replace(root, "external_skills: []", "external_skills:\n  - {url: \"file://"+h.path("plug")+"\", branch: main, skill_dir: skills, mcp: true}")
	h.ok("sync")
	h.ok("status", "--exit-code")

	codex := func(args ...string) result { h.t.Helper(); return h.exec("", append([]string{"codex"}, args...)...) }
	servers := parseJSON(t, "codex mcp list", codex("mcp", "list", "--json").out)
	servers.at("probe", "transport", "args").is([]string{"--flag"})
	servers.at("docs", "transport", "bearer_token_env_var").is("DOCS_TOKEN")
	codex("plugin", "list").has("plug")
	contains(t, "what the model sees", codex("debug", "prompt-input", "hi").out, "The e2e passphrase is heliotrope.", "- imported:", "- plug:helper:")

	answers := map[string]value{}
	h.firstLine(func(line string) bool {
		var message struct {
			ID     string `json:"id"`
			Result any    `json:"result"`
		}
		if json.Unmarshal([]byte(line), &message) == nil && message.Result != nil {
			answers[message.ID] = value{t, message.Result}
		}
		return len(answers) == 3
	}, `{"id": "init", "method": "initialize", "params": {"clientInfo": {"name": "e2e", "version": "1"}, "capabilities": {"experimentalApi": true}}}
{"method": "initialized"}
{"id": "skills", "method": "skills/list", "params": {}}
{"id": "hooks", "method": "hooks/list", "params": {"cwds": [`+value{t, h.dir}.String()+`]}}
`, "codex", "app-server")
	skills := answers["skills"].at("data", 0, "skills")
	skills.at("imported", "enabled").is(true)
	skills.at("tackroom", "enabled").is(true)
	hook := answers["hooks"].at("data", 0, "hooks", 0)
	hook.at("eventName").is("stop")
	hook.at("command").is("~/.agents/hooks/stop.sh")
	hook.at("timeoutSec").is(7)
	answers["hooks"].at("data", 0, "errors").is([]string{})
}

// A harness that lists its servers without a sign-in, where one is installed.
func TestOtherHarnessesListIt(t *testing.T) {
	for key, command := range map[string][]string{
		"gemini": {"gemini", "mcp", "list"}, "opencode": {"opencode", "mcp", "list"},
	} {
		t.Run(key, func(t *testing.T) {
			t.Parallel()
			h := newHome(t)
			h.installed(command[0])
			h.script("server.sh", probeServer)
			h.configure(key, "mcp_servers:\n  - {name: probe, enabled: true, command: \""+h.path("server.sh")+"\", args: [--flag], env: {PROBE: \"on\"}}\n")
			h.ok("sync")
			h.exec("", command...).has("probe")
		})
	}
}
