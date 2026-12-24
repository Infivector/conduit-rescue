// Package rescueplugin generates the agent plugins of the free conduit-rescue command from one
// table of per-agent facts. A plugin is a thin wrapper: it holds no program and no bin folder,
// and runs conduit-rescue when it is on the PATH. The generated files are checked in under Home
// and copied into the public source copy, and a test fails when they differ from Generate.
//
// Regenerate them with: go test ./internal/rescueplugin -run TestGeneratedFilesMatch -update
package rescueplugin

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/Infivector/conduit-rescue/internal/agentid"
	"github.com/Infivector/conduit-rescue/internal/rescue"
	"github.com/Infivector/conduit-rescue/internal/sessionlog"
)

// The facts every plugin shares, in one place.
const (
	// Home is the folder, from the module root, that holds the generated files, in this tree
	// and in the public copy.
	Home = "packaging/rescue/plugins"
	// Version is the plugins' own version. Raise it when a generated file changes.
	Version = "0.1.2"
	// License is the licence of the command and its plugins, as an SPDX id. Both plugin
	// manifests have a field for it.
	License = "Apache-2.0"
	// Developer is who the plugins and their marketplaces name as their maker.
	Developer = "Infivector"
	// Repository is the public repository the plugins are installed from.
	Repository = "github.com/Infivector/conduit-rescue"
	// RepositorySlug is the repository as an install command takes it.
	RepositorySlug = "Infivector/conduit-rescue"
	// Category is the directory category a marketplace entry names.
	Category = "Productivity"
	// InstallCommand puts the command on the PATH, which the plugins need. npx runs it once
	// and installs nothing, so it is not enough for them.
	InstallCommand = "npm install -g " + rescue.CommandName
	// SkillName is the skill every plugin ships, named for its task.
	SkillName = "usage-limits"
	// HookTimeout bounds a hook run in seconds. The hook reads one event and exits at once.
	HookTimeout = 10
)

// The words the plugins say, in one place.
const (
	textDescription = "Shows the usage limits and the locked out time of the last 30 days, read from the session logs on this machine, then continues a task a limit cut off in the same agent or another one. Runs the %s command on this machine, which sends nothing over the network."
	textSkillWhen   = "Shows the usage limits and the locked out time of the last 30 days on this machine, then continues a task a limit cut off. Use when the person asks how much time usage limits cost them or wants to continue a cut off task in this agent or another one. Runs the %s command installed on this machine."
	textHookAbout   = "When a turn ends on a usage limit, shows one line as a desktop notification saying how to continue in another agent, in terminals that show notifications. Runs %s only when it is installed, reads only the event and needs no reply from the model."
	textMissing     = "%[1]s is not installed. Install it with " + InstallCommand + ", or get the program from %[2]s."
	textSkillBody   = `Run the %[1]s command on this machine and show the person what it prints, as it is.
%[2]s
- With nothing more asked, run ` + "`%[1]s`" + `. It counts the usage limits in this machine's session logs for the last 30 days.
- To see the sessions a limit cut off, run ` + "`%[1]s list`" + `.
- To continue one, do not run ` + "`resume`" + ` yourself: it asks a question before it starts an agent, so it needs a terminal of its own. Show the person this command to paste into a terminal: ` + "`%[1]s resume <# or key>`" + `, with ` + "`--to <agent>`" + ` added for another agent.

If the shell says %[1]s is not found, run nothing else and say only: %[3]s

Run no other command and do not read the session logs yourself.
`
	textArguments = "\nThe person asked for: %s\n"
)

// format is how a host lays out its plugin files and its marketplace.
type format int

const (
	// formatClaudePlugin is the layout of a plugin with a .claude-plugin manifest.
	formatClaudePlugin format = iota + 1
	// formatAgentPlugin is the layout of a plugin with a root plugin.json of the Agent Plugins
	// schema and an .agents marketplace.
	formatAgentPlugin
)

// hookSpec is the one hook a host's plugin ships: the event that fires when a turn ends on an
// API error and the matcher that keeps it to limit errors.
type hookSpec struct {
	Event   string
	Matcher string
}

// host is one agent's plugin facts. Every agent-specific fact the generator uses is here.
type host struct {
	// Agent is the agent id.
	Agent  string
	Format format
	// Skill is the skill's name. It states the task, since an agent may list skills by name
	// alone.
	Skill string
	// Arguments is the variable the agent fills with the words typed after the skill, or ""
	// when it fills none.
	Arguments string
	// AllowedTools pre-approves the one shell command the skill runs, or is "" when the agent
	// takes no such list in a skill.
	AllowedTools string
	// Hook is the hook the plugin ships, or nil. A hook is shipped only where the agent fires
	// one on an API error and shows its line with no model reply.
	Hook *hookSpec
	// Marketplace is the marketplace file's path in the public repository.
	Marketplace string
}

// hosts is the table: one row per agent with a plugin, in output order.
var hosts = []host{
	{
		Agent: agentid.ClaudeCode, Format: formatClaudePlugin, Skill: SkillName,
		Arguments: "$ARGUMENTS", AllowedTools: "Bash(" + rescue.CommandName + ") Bash(" + rescue.CommandName + " *)",
		Hook:        &hookSpec{Event: "StopFailure", Matcher: rescue.HookLimitError},
		Marketplace: ".claude-plugin/marketplace.json",
	},
	{
		Agent: agentid.Codex, Format: formatAgentPlugin, Skill: SkillName,
		Marketplace: ".agents/plugins/marketplace.json",
	},
}

// File is one generated file: its path from the module root and its bytes.
type File struct {
	Path  string
	Bytes []byte
}

// Root is a marketplace file's place in the public repository: the generated file at From is
// copied to To, the path the agent reads it from.
type Root struct {
	From, To string
}

// PluginDir is a host's plugin folder from the module root.
func PluginDir(agent string) string { return path.Join(Home, agent) }

// marketplaceFile is where a host's marketplace is kept under Home.
func marketplaceFile(agent string) string { return path.Join(Home, agent+".marketplace.json") }

// Roots lists each marketplace's copy to the root of the public repository.
func Roots() []Root {
	var out []Root
	for _, h := range hosts {
		out = append(out, Root{From: marketplaceFile(h.Agent), To: h.Marketplace})
	}
	return out
}

// Agents lists the agents with a plugin, in table order.
func Agents() []string {
	var out []string
	for _, h := range hosts {
		out = append(out, h.Agent)
	}
	return out
}

// HasHook says whether an agent's plugin ships a hook.
func HasHook(agent string) bool {
	for _, h := range hosts {
		if h.Agent == agent {
			return h.Hook != nil
		}
	}
	return false
}

// HookCommand is the shell command a plugin's hook runs: conduit-rescue's hook verb when the
// command is on the PATH, else nothing. It always exits 0 and never fetches anything.
func HookCommand(agent string) string {
	return fmt.Sprintf("command -v %[1]s >/dev/null 2>&1 && %[1]s %[2]s %[3]s; exit 0", rescue.CommandName, rescue.HookVerb, agent)
}

// MissingLine is what a plugin says when conduit-rescue is not on the PATH.
func MissingLine() string { return fmt.Sprintf(textMissing, rescue.CommandName, Repository) }

// Generate returns every generated file, sorted by path. It reads no clock and no file, so two
// runs give the same bytes.
func Generate() ([]File, error) {
	var out []File
	for _, h := range hosts {
		files, err := h.files()
		if err != nil {
			return nil, err
		}
		out = append(out, files...)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

func (h host) name() (string, error) {
	row, ok := sessionlog.AgentRowByID(h.Agent)
	if !ok || !row.Public || !row.Rescue || row.Name == "" {
		return "", fmt.Errorf("rescueplugin: %s is not a public agent the command covers", h.Agent)
	}
	return row.Name, nil
}

func (h host) files() ([]File, error) {
	if _, err := h.name(); err != nil {
		return nil, err
	}
	dir := PluginDir(h.Agent)
	var manifest, market []byte
	var err error
	var manifestPath string
	switch h.Format {
	case formatClaudePlugin:
		manifestPath = path.Join(dir, ".claude-plugin", "plugin.json")
		manifest, err = marshal(claudeManifest(h))
		if err == nil {
			market, err = marshal(claudeMarketplace(h))
		}
	case formatAgentPlugin:
		manifestPath = path.Join(dir, "plugin.json")
		manifest, err = marshal(agentManifest(h))
		if err == nil {
			market, err = marshal(agentMarketplace(h))
		}
	default:
		return nil, fmt.Errorf("rescueplugin: %s has no format", h.Agent)
	}
	if err != nil {
		return nil, err
	}
	files := []File{
		{Path: manifestPath, Bytes: manifest},
		{Path: path.Join(dir, "skills", h.Skill, "SKILL.md"), Bytes: h.skill()},
		{Path: marketplaceFile(h.Agent), Bytes: market},
	}
	if h.Hook != nil {
		b, err := marshal(hooksFile(h))
		if err != nil {
			return nil, err
		}
		files = append(files, File{Path: path.Join(dir, "hooks", "hooks.json"), Bytes: b})
	}
	return files, nil
}

// skill renders the skill from the one body, with the agent's own front matter.
func (h host) skill() []byte {
	var b strings.Builder
	b.WriteString("---\n")
	fmt.Fprintf(&b, "name: %s\n", h.Skill)
	fmt.Fprintf(&b, "description: %s\n", quote(fmt.Sprintf(textSkillWhen, rescue.CommandName)))
	if h.Arguments != "" {
		fmt.Fprintf(&b, "argument-hint: %s\n", quote("[list | resume <# or key> [--to <agent>]]"))
	}
	if h.AllowedTools != "" {
		fmt.Fprintf(&b, "allowed-tools: %s\n", quote(h.AllowedTools))
	}
	b.WriteString("---\n\n")
	args := ""
	if h.Arguments != "" {
		args = fmt.Sprintf(textArguments, h.Arguments)
	}
	fmt.Fprintf(&b, textSkillBody, rescue.CommandName, args, MissingLine())
	return []byte(b.String())
}

// quote writes a front matter value as a double-quoted string.
func quote(s string) string {
	b, _ := marshal(s)
	return strings.TrimSuffix(string(b), "\n")
}

func link() string { return "https://" + Repository }

func description() string { return fmt.Sprintf(textDescription, rescue.CommandName) }

func keywords() []string { return []string{"usage limits", "rate limits", "session logs", "resume"} }

type person struct {
	Name string `json:"name"`
}

type claudePlugin struct {
	Name        string   `json:"name"`
	Version     string   `json:"version"`
	Description string   `json:"description"`
	Author      person   `json:"author"`
	Homepage    string   `json:"homepage"`
	Repository  string   `json:"repository"`
	License     string   `json:"license"`
	Keywords    []string `json:"keywords"`
}

func claudeManifest(h host) claudePlugin {
	return claudePlugin{Name: rescue.CommandName, Version: Version, Description: description(),
		Author: person{Developer}, Homepage: link(), Repository: link(), License: License, Keywords: keywords()}
}

type claudeMarketEntry struct {
	Name        string `json:"name"`
	Source      string `json:"source"`
	Description string `json:"description"`
}

type claudeMarket struct {
	Name        string              `json:"name"`
	Owner       person              `json:"owner"`
	Description string              `json:"description"`
	Plugins     []claudeMarketEntry `json:"plugins"`
}

func claudeMarketplace(h host) claudeMarket {
	return claudeMarket{Name: rescue.CommandName, Owner: person{Developer}, Description: description(),
		Plugins: []claudeMarketEntry{{Name: rescue.CommandName, Source: "./" + PluginDir(h.Agent),
			Description: description()}}}
}

type hookCommand struct {
	Type    string `json:"type"`
	Command string `json:"command"`
	Timeout int    `json:"timeout"`
}

type hookMatcher struct {
	Matcher string        `json:"matcher"`
	Hooks   []hookCommand `json:"hooks"`
}

type hooksDoc struct {
	Description string                   `json:"description"`
	Hooks       map[string][]hookMatcher `json:"hooks"`
}

func hooksFile(h host) hooksDoc {
	return hooksDoc{
		Description: fmt.Sprintf(textHookAbout, rescue.CommandName),
		Hooks: map[string][]hookMatcher{h.Hook.Event: {{Matcher: h.Hook.Matcher,
			Hooks: []hookCommand{{Type: "command", Command: HookCommand(h.Agent), Timeout: HookTimeout}}}}},
	}
}

// agentPluginSchema is the schema a root plugin.json declares.
const agentPluginSchema = "https://agent-plugins.org/schemas/1.0.0/plugin.schema.json"

type agentInterface struct {
	DisplayName      string `json:"displayName"`
	ShortDescription string `json:"shortDescription"`
	DeveloperName    string `json:"developerName"`
	Category         string `json:"category"`
	WebsiteURL       string `json:"websiteURL"`
}

// openaiExtension is the agent's own part of a root plugin.json. RequiresLocalExecutor says the
// skill runs a program on the person's machine.
type openaiExtension struct {
	Interface             agentInterface `json:"interface"`
	RequiresLocalExecutor bool           `json:"requires_local_executor"`
}

type agentPlugin struct {
	Schema      string                     `json:"$schema"`
	Name        string                     `json:"name"`
	Version     string                     `json:"version"`
	Description string                     `json:"description"`
	Author      person                     `json:"author"`
	Homepage    string                     `json:"homepage"`
	Repository  string                     `json:"repository"`
	License     string                     `json:"license"`
	Keywords    []string                   `json:"keywords"`
	Extensions  map[string]openaiExtension `json:"extensions"`
}

func agentManifest(h host) agentPlugin {
	return agentPlugin{Schema: agentPluginSchema, Name: rescue.CommandName, Version: Version,
		Description: description(), Author: person{Developer}, Homepage: link(), Repository: link(),
		License: License, Keywords: keywords(),
		Extensions: map[string]openaiExtension{"com.openai": {
			Interface: agentInterface{DisplayName: rescue.CommandName,
				ShortDescription: "Time lost to usage limits, and continue a cut off task",
				DeveloperName:    Developer, Category: Category, WebsiteURL: link()},
			RequiresLocalExecutor: true}},
	}
}

type agentSource struct {
	Source string `json:"source"`
	Path   string `json:"path"`
}

type agentPolicy struct {
	Installation   string `json:"installation"`
	Authentication string `json:"authentication"`
}

type agentMarketEntry struct {
	Name     string      `json:"name"`
	Source   agentSource `json:"source"`
	Policy   agentPolicy `json:"policy"`
	Category string      `json:"category"`
}

type agentMarketInterface struct {
	DisplayName string `json:"displayName"`
}

type agentMarket struct {
	Name      string               `json:"name"`
	Interface agentMarketInterface `json:"interface"`
	Plugins   []agentMarketEntry   `json:"plugins"`
}

func agentMarketplace(h host) agentMarket {
	return agentMarket{Name: rescue.CommandName, Interface: agentMarketInterface{rescue.CommandName},
		Plugins: []agentMarketEntry{{Name: rescue.CommandName,
			Source:   agentSource{Source: "local", Path: "./" + PluginDir(h.Agent)},
			Policy:   agentPolicy{Installation: "AVAILABLE", Authentication: "ON_INSTALL"},
			Category: Category}}}
}

// marshal writes JSON indented by two spaces with a final new line, leaving < and > as they are.
func marshal(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return nil, fmt.Errorf("rescueplugin: %w", err)
	}
	return b.Bytes(), nil
}
