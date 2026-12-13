package bridge

import (
	"encoding/json"
	"flag"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const routePrefix = "route-"

var sessionID = regexp.MustCompile("^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$")

// Only the local administrator can create a grant. No remote path, command,
// argument, account or fallback session is accepted in the request.
type agentRoute struct {
	Name      string `json:"name"`
	From      string `json:"from"`
	Provider  string `json:"provider"`
	Workspace string `json:"workspace"`
	Session   string `json:"session"`
	CLI       string `json:"cli,omitempty"`
	AppSHA    string `json:"app_sha256,omitempty"`
	App       string `json:"app,omitempty"`
	SHA       string `json:"sha256,omitempty"`
	After     uint64 `json:"after"`
	Timeout   int    `json:"timeout"`
	Desktop   bool   `json:"desktop"`
	Share     bool   `json:"share_output"`
}

func validRouteName(name string) bool {
	return namePattern.MatchString(name) && namePattern.MatchString(routePrefix+name)
}
func (c *client) routeFile(name string) string {
	return filepath.Join(c.dir, "delivery-"+name+".json")
}

func canonical(path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", code("absolute_path_required")
	}
	return filepath.EvalSymlinks(filepath.Clean(path))
}
func (r agentRoute) valid() bool {
	return (!r.Desktop || r.Provider == "antigravity" && sessionID.MatchString(r.Session)) && validRouteName(r.Name) && namePattern.MatchString(r.From) &&
		(r.Provider == "codex" || r.Provider == "antigravity") &&
		(r.Session == "new" || r.Session == "manual" || sessionID.MatchString(r.Session)) &&
		r.Timeout >= 1 && r.Timeout <= 1800 && filepath.IsAbs(r.Workspace)
}
func (c *client) loadRoute(name string) (agentRoute, error) {
	var r agentRoute
	if !validRouteName(name) {
		return r, code("invalid_route")
	}
	file := c.routeFile(name)
	st, err := os.Lstat(file)
	if err != nil || !st.Mode().IsRegular() || st.Size() > 65536 {
		return r, code("unknown_route")
	}
	raw, err := os.ReadFile(file)
	if err != nil || json.Unmarshal(raw, &r) != nil || !r.valid() || r.Name != name {
		return r, code("invalid_route")
	}
	return r, nil
}
func (c *client) addRoute(r agentRoute) (any, error) {
	if !r.valid() || r.From == c.Name {
		return nil, code("invalid_route")
	}
	if _, err := os.Lstat(c.policy(routePrefix + r.Name)); !os.IsNotExist(err) {
		return nil, code("action_conflict")
	}
	var err error
	r.Workspace, err = canonical(r.Workspace)
	if err != nil {
		return nil, code("invalid_directory")
	}
	if st, e := os.Stat(r.Workspace); e != nil || !st.IsDir() {
		return nil, code("invalid_directory")
	}
	cli := r.CLI
	if r.Desktop {
		cli = ""
	}
	paths, err := discover(r.Provider, cli, r.App)
	if r.Desktop {
		if r.CLI != "" {
			api, e := apiPath(r.CLI)
			if e != nil {
				return nil, e
			}
			paths.CLIs = []string{api}
		} else {
			paths.CLIs = paths.Sidecars
		}
	}
	if err != nil {
		return nil, err
	}
	if r.Session != "manual" {
		if len(paths.CLIs) == 0 {
			return nil, code("cli_missing")
		}
		if len(paths.CLIs) != 1 {
			return nil, code("select_cli")
		}
		r.CLI = paths.CLIs[0]
		r.SHA, err = fingerprint(r.CLI)
		if err != nil {
			return nil, err
		}
	} else if r.CLI != "" || r.Share {
		return nil, code("invalid_route")
	}
	if r.App != "" {
		r.App = paths.Apps[0]
		if !r.Desktop {
			return nil, code("invalid_app")
		}
		program, e := desktopBinary(r.App)
		if e != nil {
			return nil, e
		}
		r.AppSHA, e = fingerprint(program)
		if e != nil {
			return nil, e
		}
	}
	if !c.paired(r.From) {
		return nil, code("unknown_device")
	}
	var latest struct{ Next uint64 }
	if err = c.call("history", query{Limit: 1, Latest: true}, &latest); err != nil {
		return nil, err
	}
	r.After = latest.Next
	file := c.routeFile(r.Name)
	f, err := os.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if os.IsExist(err) {
		return nil, code("already_registered")
	}
	if err != nil {
		return nil, err
	}
	err = json.NewEncoder(f).Encode(r)
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		os.Remove(file)
		return nil, err
	}
	return r, syncDirectory(c.dir)
}

// Kept out of the MCP tools table. Discovery and route management run locally.
func routeCommand(agent string, args []string) (any, error) {
	op := args[0]
	f := flag.NewFlagSet(op, flag.ContinueOnError)
	f.SetOutput(io.Discard)
	var r agentRoute
	var confirm, once, sidecar bool
	var id, source, to, body string
	switch op {
	case "route-add", "discover", "probe":
		f.StringVar(&r.Provider, "provider", "", "")
		f.StringVar(&r.CLI, "cli", "", "")
		f.StringVar(&r.App, "app", "", "")
		if op == "probe" {
			f.BoolVar(&r.Desktop, "desktop", false, "")
		}
		if op == "route-add" {
			f.StringVar(&r.Name, "name", "", "")
			f.StringVar(&r.From, "from", "", "")
			f.StringVar(&r.Workspace, "workspace", "", "")
			f.StringVar(&r.Session, "session", "", "")
			f.IntVar(&r.Timeout, "timeout", 120, "")
			f.BoolVar(&r.Desktop, "desktop", false, "")
			f.BoolVar(&r.Share, "share-output", false, "")
			f.BoolVar(&confirm, "confirm-local-route", false, "")
		}
	case "route-remove", "route-show":
		f.StringVar(&r.Name, "name", "", "")
	case "antigravity-hook":
	case "wake":
		f.BoolVar(&confirm, "enable-app-launch", false, "")
		f.BoolVar(&once, "once", false, "")
	case "receiver":
		f.BoolVar(&sidecar, "sidecar", false, "")
		f.BoolVar(&confirm, "enable-routes", false, "")
		f.BoolVar(&once, "once", false, "")
	case "dispatch", "collect":
		f.StringVar(&id, "id", "", "")
		f.StringVar(&source, "source", "", "")
		f.IntVar(&r.Timeout, "timeout", 0, "")
		if op == "dispatch" {
			f.StringVar(&to, "to", "", "")
			f.StringVar(&r.Name, "route", "", "")
			f.StringVar(&body, "text", "", "")
		}
	default:
		return nil, code("invalid_command")
	}
	if f.Parse(args[1:]) != nil || f.NArg() != 0 {
		return nil, code("invalid_arguments")
	}
	if op == "probe" {
		return probe(r.Provider, r.CLI, r.Desktop)
	}
	if op == "discover" {
		if r.Provider != "" {
			return discover(r.Provider, r.CLI, r.App)
		}
		if r.CLI != "" || r.App != "" {
			return nil, code("provider_required")
		}
		x, _ := discover("codex", "", "")
		y, _ := discover("antigravity", "", "")
		return map[string]any{"providers": []installation{x, y}}, nil
	}
	if agent == "" {
		return nil, code("agent_required")
	}
	dir, err := statePath()
	if err != nil {
		return nil, err
	}
	dir = agentDir(dir, agent)
	v, err := loadIdentity(dir)
	if err != nil {
		return nil, err
	}
	if v.Name != agent {
		return nil, code("wrong_agent")
	}
	c := newClient(dir, v)
	defer c.http.CloseIdleConnections()
	c.http.Timeout = 23 * time.Second
	if op == "dispatch" || op == "collect" {
		c.http.Timeout = time.Duration(max(15, r.Timeout)+8) * time.Second
	}
	switch op {
	case "antigravity-hook":
		return c.desktopHook()
	case "route-show":
		return c.loadRoute(r.Name)
	case "route-remove":
		if !validRouteName(r.Name) {
			return nil, code("invalid_route")
		}
		if err := os.Remove(c.routeFile(r.Name)); err != nil {
			return nil, code("unknown_route")
		}
		return map[string]any{"removed": r.Name}, syncDirectory(dir)
	case "dispatch", "collect":
		return c.exchange(op, source, id, to, r.Name, body, r.Timeout)
	}
	if !confirm {
		return nil, code("explicit_consent_required")
	}
	if op == "route-add" {
		return c.addRoute(r)
	}
	if op == "wake" {
		return c.wake(once)
	}
	return c.receive(once, sidecar)
}

func routed(action string) bool { return strings.HasPrefix(action, routePrefix) }
