package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/iodesystems/dun/internal/buildinfo"
	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/internal/dundcli"
	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/internal/numfmt"
	"github.com/iodesystems/dun/internal/ragd"
	"github.com/iodesystems/dun/internal/ragtable"
	"github.com/iodesystems/dun/internal/textfmt"
	"github.com/iodesystems/dun/internal/tui"
	"github.com/iodesystems/dun/internal/update"
	"github.com/iodesystems/dun/proto"
)

// `dun doctor` checks what dun needs, read-only, and says how to fix what is
// wrong: the providers (logged in, a model, each one's model list with the
// real reason it fails), the tools the engines run (git on this PATH and on
// the service's, which is where launchd differs from a login shell; dun's
// own tools as the engines resolve them, mcpserver/tools.go), dund (its
// socket answers this user — the peer-credential check), the service, and a
// self-updating build's source tree and Go. Exit 1 when anything fails.
//
// `dun doctor --fix` installs a missing tool into $DUN_HOME/tools/<tool>/
// <version>/<goos>-<goarch>/ (owner, item 49; USER 2026-11-18): a release build downloads
// it from the release the build was made with, checked against the sha256
// pinned in the build (release.Deps, mcpserver.FetchPinned: the same code a
// session's first need runs); any other build runs `go install
// <module>@<the version this dun supports>` (release.Supported; built from
// source, checked against the Go checksum database) for poly-lsp-mcp when
// Go is on PATH. Nothing is downloaded from anywhere else.
//
// Each binary's origin is said too (release, go install, a checkout), read
// from its build info, and whether it is dun's pinned copy or the person's
// build (toolver.go).

type finding struct {
	level, area, detail, fix string // level: ok, warn, fail
}

type doctor struct {
	found   []finding
	fix     bool // --fix: install what fixTools names, update what toolver.go may
	applied int  // installs and updates --fix ran while checking
}

func (d *doctor) add(level, area, detail, fix string) {
	d.found = append(d.found, finding{level, area, detail, fix})
}

// doctorCmd is `dun doctor`: the checks, and with --fix the fixes that are
// one command dun can run itself (fixable). The rest are said, as before.
func doctorCmd() *cobra.Command {
	var fix bool
	c := &cobra.Command{
		Use:   "dun doctor",
		Short: "check providers, tools, dund and the service; say how to fix what is wrong",
		Long: "Checks what dun needs, read-only: the providers and their models, the tools the\n" +
			"engines run (dun's own under $DUN_HOME/tools, or your build; git on your PATH and\n" +
			"the service's), dund and its build, the service,\n" +
			"and a self-updating build's source and Go. Exits 1 when a check fails.\n\n" +
			"--fix runs the fixes that are one command, saying each before it runs, then\n" +
			"checks again:\n  " + strings.Join(fixNames(), "\n  ") + "\n" +
			"The others need you: a login, a model pick, an install.",
		Args:          cobra.NoArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(*cobra.Command, []string) error {
			if code := runDoctor(fix); code != 0 {
				os.Exit(code)
			}
			return nil
		},
	}
	c.Flags().BoolVar(&fix, "fix", false, "run the fixes dun can run itself, then check again")
	c.Flags().BoolP("help", "h", false, "help for dun doctor")
	return c
}

// fixableNames are the fixes --fix runs, for --help.
var fixableNames = []string{
	"poly-lsp-mcp missing or a kept copy behind this dun: go install the version it pins into $DUN_HOME/tools (when Go is here)",
	"a config file others can read: chmod 600",
	"a service on another build: dun dund service restart",
	"no media scaling tools, on macOS with brew: brew install imagemagick ffmpeg (Linux and Windows: the sudo or winget command is printed, not run)",
}

// fixNames is fixableNames, with a release build's downloads.
func fixNames() []string {
	if !buildinfo.IsRelease() {
		return fixableNames
	}
	return append([]string{"poly-lsp-mcp, raglit missing, or a kept copy behind: download the release this build pins into $DUN_HOME/tools (sha256 in the build)"}, fixableNames...)
}

// fixable is the action that applies f's fix, or nil when the fix needs the
// person. Matched on the fix's words, which say the same command.
func fixable(f finding) func() error {
	switch {
	case f.level == "ok":
		return nil
	case strings.HasPrefix(f.fix, "chmod 600 "):
		p := strings.TrimPrefix(f.fix, "chmod 600 ")
		return func() error { return os.Chmod(p, 0o600) }
	case f.area == "media" && f.fix == "brew install "+mediaPkgs:
		// mediaInstall emits exactly this only on macOS with brew on PATH.
		// Linux and Windows fixes (sudo, winget) are print-only; see mediaInstall.
		return func() error {
			cmd := exec.Command("brew", "install", "imagemagick", "ffmpeg")
			cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
			return cmd.Run()
		}
	case strings.HasPrefix(f.fix, "dun dund service restart"):
		return func() error {
			cmd := exec.Command(os.Args[0], "dund", "service", "restart")
			cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
			return cmd.Run()
		}
	}
	return nil
}

func runDoctor(fix bool) int {
	d := check(fix) // with fix, tools() installs and updates tools as it checks
	code := d.report()
	printLastTimings(os.Stdout) // the newest session's start and turns, by phase (timings.go)
	if !fix {
		return code
	}
	ran := 0
	for _, f := range d.found {
		act := fixable(f)
		if act == nil {
			continue
		}
		ran++
		fmt.Printf("\nfixing %s: %s\n", f.area, f.fix)
		if err := act(); err != nil {
			fmt.Printf("  %s %v\n", tui.StErr.Render("did not work:"), err)
		}
	}
	if ran == 0 {
		if d.applied == 0 {
			fmt.Println("\nnothing here that dun can fix by itself")
		}
		return code
	}
	fmt.Println()
	time.Sleep(time.Second) // a restarted service answers again
	return check(false).report()
}

// check runs every check; fix lets tools() install what fixTools names.
func check(fix bool) *doctor {
	d := &doctor{fix: fix}
	d.providers()
	d.tiers()
	d.tools()
	d.polyLSP()
	d.raglit()
	d.media()
	d.dund()
	d.build()
	return d
}

// report prints the findings; 1 when one failed.
func (d *doctor) report() int {
	fmt.Printf("dun doctor — dun %s, %s/%s, home %s\n\n", buildinfo.Version, runtime.GOOS, runtime.GOARCH, dunconfig.DunHome())
	failed := false
	for _, f := range d.found {
		mark := map[string]string{"ok": tui.StTool.Render("ok  "), "warn": tui.StDim.Render("warn"), "fail": tui.StErr.Render("FAIL")}[f.level]
		fmt.Printf("  %s  %-10s %s\n", mark, f.area, f.detail)
		if f.fix != "" {
			fmt.Printf("  %s  %-10s %s\n", "    ", "", tui.StDim.Render("→ "+f.fix))
		}
		failed = failed || f.level == "fail"
	}
	if failed {
		return 1
	}
	return 0
}

func (d *doctor) providers() {
	if st, err := os.Stat(dunconfig.ConfigPath()); err == nil && st.Mode().Perm()&0o077 != 0 {
		d.add("warn", "config", fmt.Sprintf("%s is %v: it holds keys", dunconfig.ConfigPath(), st.Mode().Perm()), "chmod 600 "+dunconfig.ConfigPath())
	}
	cfg := dunconfig.LoadConfig()
	ps := cfg.ProviderList()
	if len(ps) == 0 {
		d.add("fail", "provider", "not logged in to a provider: dun talks to no model",
			"/login <name> in the TUI, web or app, or `dun --setup` (an OpenAI-compatible URL, bearer optional)")
		return
	}
	def := cfg.ActiveName()
	// The model roles as the config resolves them (env included: it is what
	// a session started here would run).
	main := cfg.Resolve(dunconfig.FacetMain, nil, os.Getenv)
	if main.Model == "" {
		d.add("fail", "model", "no model chosen on "+def, "/model in the TUI, web or app")
	}
	for _, r := range cfg.ResolveAll(nil, os.Getenv) {
		level, fix := "ok", ""
		if r.Off != "" {
			level, fix = "warn", "/model use "+r.Facet+" <provider>/<model>, or /login the provider"
		}
		d.add(level, "facet", r.Line(), fix)
	}
	d.ragStages(cfg)
	for _, n := range cfg.UnknownFacets() {
		d.add("warn", "facet", "facets."+n+" is not a role ("+strings.Join(dunconfig.FacetNames, ", ")+"); ignored", "remove it from "+dunconfig.ConfigPath())
	}
	for _, p := range ps {
		name := p.Name
		if name == def {
			name += " (default)"
		}
		ids, why := dunconfig.ListModels(p.URL, p.Key)
		switch {
		case len(ids) == 0:
			d.add("warn", "provider", fmt.Sprintf("%s at %s, %s: %s", name, p.URL, dunconfig.KeyNote(p.Key), why),
				"a wrong key: /login "+p.Name+" again; a gateway that lists nothing: /model use "+p.Name+" <id>")
		case p.Name == main.Provider && main.Model != "" && !slices.Contains(ids, main.Model):
			d.add("warn", "model", fmt.Sprintf("%s is not among %s's %d models", main.Model, p.Name, len(ids)), "/model to pick one it lists")
		default:
			detail := fmt.Sprintf("%s at %s, %s: %d models", name, p.URL, dunconfig.KeyNote(p.Key), len(ids))
			if p.Name == main.Provider && main.Model != "" {
				detail += "; model " + main.Model
			}
			d.add("ok", "provider", detail, "")
		}
	}
}

// ragStages says each retrieval stage that is off, one line each with what
// it costs and the key that sets it. Stages are explicit: dun never falls
// back to a tier for one.
func (d *doctor) ragStages(cfg dunconfig.DunConfig) {
	stages := ragd.Stages(cfg, tesseractOn())
	d.add("ok", "rag", "model stages: "+ragtable.StageLine(stages), "")
	for _, h := range ragtable.StageHints(stages, dunconfig.ConfigPath()) {
		d.add("warn", "rag", h, "")
	}
}

// doctorTools are what the engines run: required (fail), wanted (warn: dun
// works without it, minus a tool), or what needs them.
var doctorTools = []struct{ name, level, need string }{
	{"git", "fail", ""},
	{"poly-lsp-mcp", "warn", "/lsp"},
	{"raglit", "warn", "/rag"},
}

// fixTools are the tools a non-release --fix go-installs: poly-lsp-mcp
// builds with Go alone. raglit is opt-in and needs more than its binary (an
// embedder). A release build's --fix downloads every tool its manifest pins.
var fixTools = map[string]bool{"poly-lsp-mcp": true}

// goInstall installs a module with the go command into dir (a test
// replaces it). It returns dir.
var goInstall = func(module, dir string) (string, error) {
	cmd := exec.Command("go", "install", module)
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	cmd.Env = append(os.Environ(), "GOBIN="+dir)
	return dir, cmd.Run()
}

func (d *doctor) tools() {
	for _, t := range doctorTools {
		if mcpserver.IsManaged(t.name) {
			d.managedTool(t.name, t.level, t.need)
		} else {
			d.pathTool(t.name, t.level)
		}
	}
}

// pathTool is a tool dun takes from PATH (git): found here, and on the
// service's PATH, which is where launchd differs from a login shell.
func (d *doctor) pathTool(name, level string) {
	p, err := mcpserver.FindCommand(name)
	if err != nil {
		d.add(level, "tool", name+": not installed (not on PATH or beside dun)", "install it, or put its directory on PATH")
		return
	}
	svcPATH, svcHasPATH := dundcli.ServicePATH(dundcli.ServiceUnit)
	if _, svcInstalled := dundcli.ServiceFile(dundcli.ServiceUnit); svcInstalled && svcHasPATH && lookIn(svcPATH, name) == "" {
		d.add(level, "tool", name+": "+p+", but not on the service's PATH",
			"reinstall the service from this shell to capture its PATH: dun dund service install -- <flags>")
		return
	}
	d.add("ok", "tool", name+": "+p, "")
}

// managedTool is a tool dun runs its own copy of (mcpserver/tools.go): the
// pinned copy, the person's build (an override), or not installed, which
// --fix installs; then its origin, and the copies dun no longer uses. The
// service's PATH does not matter for these: dund and its engines resolve
// them the same way, under DUN_HOME.
func (d *doctor) managedTool(name, level, need string) {
	r := mcpserver.ResolveTool(name)
	var err error
	if r.Source == mcpserver.SourceMissing && r.Via == "" {
		if _, err = d.install(name); err == nil {
			r = mcpserver.ResolveTool(name)
		}
	}
	switch r.Source {
	case mcpserver.SourceMissing:
		what := "not installed (dun looks in " + filepath.Dir(mcpserver.PinnedPath(name, r.Pin)) + ")"
		fix := toolFix(name, err)
		if r.Via != "" {
			what, fix = "not installed: "+r.Why, "point it at a build of "+name+", or "+undoOverride(name, r)+" to run the pinned "+r.Pin
		}
		if need != "" {
			what += ", needed only for " + need
		} else if inst, ok := mcpserver.ToolInstall[name]; ok {
			what += ": " + inst.Lost
		}
		d.add(level, "tool", name+": "+what, fix)
	case mcpserver.SourceOverride:
		fix := ""
		if strings.HasPrefix(r.Via, "$") {
			fix = "dund's engines see " + r.Via + " only when dund was started with it; tools." + name + ".path in " +
				mcpserver.UserServersFile() + " reaches them all"
		}
		d.add("ok", "tool", name+": your build at "+r.Path+" (from "+r.Via+")", fix)
		d.toolOrigin(name, r)
	default:
		d.add("ok", "tool", name+": pinned "+r.Version+" at "+r.Path, "")
		d.toolOrigin(name, r)
	}
	d.unused(name, r)
}

// unused names each copy of name on PATH or in dun's directory that dun
// does not run (doctor --fix put tools beside dun before they moved under
// DUN_HOME, 2026-11-18): left where it is, with the rm, and how to keep
// using it.
func (d *doctor) unused(name string, r mcpserver.Resolved) {
	uses := r.Path
	if uses == "" {
		uses = mcpserver.PinnedPath(name, r.Pin) + ", not installed yet"
	}
	var seen []os.FileInfo
	if st, err := os.Stat(r.Path); r.Path != "" && err == nil {
		seen = append(seen, st)
	}
	var cands []string
	if p, err := exec.LookPath(name); err == nil {
		cands = append(cands, p)
	}
	if exe, err := buildinfo.SelfExe(); err == nil {
		cands = append(cands, filepath.Join(filepath.Dir(exe), name))
	}
	for _, p := range cands {
		st, err := os.Stat(p)
		if err != nil || st.IsDir() || st.Mode()&0o111 == 0 || slices.ContainsFunc(seen, func(o os.FileInfo) bool { return os.SameFile(o, st) }) {
			continue
		}
		seen = append(seen, st)
		d.add("ok", "tool", name+": "+p+" is unused (dun uses "+uses+")",
			"rm "+p+" — or, to keep using it, set tools."+name+".path to it in "+mcpserver.UserServersFile())
	}
}

// install runs --fix's install of name into its managed directory, or says
// why it did not. A release build downloads what its pinned manifest has,
// and go-installs the rest.
func (d *doctor) install(name string) (string, error) {
	if !d.fix {
		return "", errNotFixed
	}
	if _, _, ok := pinnedTool(name); ok {
		d.applied++
		p, err := installPinned(name)
		if err != nil {
			return "", fmt.Errorf("download %s: %w", name, err)
		}
		return p, nil
	}
	if !fixTools[name] {
		return "", errNotFixed
	}
	if _, err := exec.LookPath("go"); err != nil {
		return "", errNoGo
	}
	s, _ := mcpserver.SupportedTool(name)
	d.applied++
	return goInstallPinned(name, s.Module, s.Recommended)
}

var (
	errNotFixed = errors.New("not asked to fix")
	errNoGo     = errors.New("go is not on PATH")
)

// toolFix is the install step for a managed tool that is not there.
func toolFix(name string, err error) string {
	inst := mcpserver.ToolInstall[name]
	if a, _, pinned := pinnedTool(name); pinned && errors.Is(err, errNotFixed) {
		return "dun doctor --fix (downloads " + name + " " + a.Version + " from its release; the sha256 is pinned in this build), or a session fetches it when it first needs it"
	}
	dir := filepath.Dir(mcpserver.PinnedPath(name, mcpserver.PinVersion(name)))
	switch {
	case !fixTools[name]:
		return "GOBIN=" + dir + " go install " + installModule(name) + " (needs Go), or point " + mcpserver.ToolEnv(name) + " at a build of it"
	case errors.Is(err, errNotFixed):
		if _, gerr := exec.LookPath("go"); gerr == nil {
			return "dun doctor --fix (runs go install " + installModule(name) + " into " + dir + ")"
		}
		return "install Go (go.dev/dl), then dun doctor --fix — or " + putBinary(name, inst.Module)
	case errors.Is(err, errNoGo):
		return "--fix needs Go (go.dev/dl) — or " + putBinary(name, inst.Module)
	}
	return "--fix failed: " + err.Error()
}

// putBinary is the other way to install name: a release build of it, put
// in place by hand (a build that is not a release carries no download
// location).
func putBinary(name, module string) string {
	return "put a release build of " + name + " from " + repoURL(module) + "/releases at " +
		mcpserver.PinnedPath(name, mcpserver.PinVersion(name)) + ", or point " + mcpserver.ToolEnv(name) + " at it"
}

// polyLSP names the poly-lsp-mcp the engines run — dun's pinned copy or the
// person's build, resolved as the engines resolve it (mcpserver/tools.go),
// the service's PATH aside — and whether it speaks the index protocol
// (harness.IndexProtocol): an initialize that answers before the index is
// built, and --exclude. An older build makes the code server "starting" for
// as long as its index takes.
func (d *doctor) polyLSP() {
	r := mcpserver.ResolveTool("poly-lsp-mcp")
	if r.Path == "" {
		return // tools() said it is missing
	}
	bin, where := r.Path, "dun's pinned copy"
	if r.Source == mcpserver.SourceOverride {
		where = "your build"
	}
	d.polyLSPAt(bin, where)
	d.polyLSPLanguages(bin)
	d.polyLSPStatus(bin)
}

// polyLSPStatus is a line per running poly-lsp-mcp root, from
// `poly-lsp-mcp status --json`: the root, its child LSPs, their total RSS
// and the files its index holds. Silent for a build without the command.
func (d *doctor) polyLSPStatus(bin string) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "status", "--json")
	cmd.Env = append(os.Environ(), "LSP_REBUILD_DONE=1")
	out, err := cmd.Output()
	if err != nil {
		return
	}
	lines, ok := polyStatusLines(out)
	if !ok {
		return
	}
	for _, l := range lines {
		d.add("ok", "poly-lsp", l, "")
	}
}

// polyStatus is one status file of `poly-lsp-mcp status --json`
// (multiplex.StatusFile), the fields doctor reads.
type polyStatus struct {
	PID      int    `json:"pid"`
	Root     string `json:"root"`
	Children []struct {
		State string `json:"state"`
		PID   int    `json:"pid"`
		RSS   int64  `json:"rss"`
	} `json:"children"`
	Index *struct {
		Files int `json:"files"`
	} `json:"index"`
	// Fleet is the daemon-wide child count and RSS (v0.5.1); 0 = no cap.
	Fleet *struct {
		MaxChildren int   `json:"maxChildren"`
		Running     int   `json:"running"`
		RSS         int64 `json:"rss"`
		RSSBudget   int64 `json:"rssBudget"`
	} `json:"fleet"`
}

// polyStatusLines are status's lines: one per root; ok=false when out is
// not status JSON.
func polyStatusLines(out []byte) ([]string, bool) {
	var files []polyStatus
	if json.Unmarshal(out, &files) != nil {
		return nil, false
	}
	if len(files) == 0 {
		return []string{"status: no poly-lsp-mcp running"}, true
	}
	var lines []string
	for _, f := range files {
		running, rss := 0, int64(0)
		for _, c := range f.Children {
			if c.PID != 0 {
				running++
				rss += c.RSS
			}
		}
		index := "index not reported"
		if f.Index != nil {
			index = "index " + numfmt.Grouped(f.Index.Files) + " files"
		}
		line := fmt.Sprintf("status: %s (pid %d): %s running, %s RSS, %s",
			f.Root, f.PID, textfmt.Plural(running, "child LSP"), numfmt.HumanBytes(rss), index)
		if fl := f.Fleet; fl != nil {
			cap := "no cap"
			if fl.MaxChildren > 0 {
				cap = "of " + strconv.Itoa(fl.MaxChildren)
			}
			line += fmt.Sprintf("; daemon %d children (%s)", fl.Running, cap)
			line += ", " + numfmt.HumanBytes(fl.RSS) + " RSS"
			if fl.RSSBudget > 0 {
				line += " of " + numfmt.HumanBytes(fl.RSSBudget)
			}
		}
		lines = append(lines, line)
	}
	return lines, true
}

// polyLSPLanguages lists the language servers this directory's project is
// missing, from `poly-lsp-mcp doctor --json` (setupstate.go), and relays
// its update block (toolver.go). Quick, and
// silent when it cannot: a build without --json prints an error, a tree too
// big to count in time is partial. Nothing is installed.
func (d *doctor) polyLSPLanguages(bin string) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "doctor", "--json", "--root", ".")
	cmd.Env = append(os.Environ(), "LSP_REBUILD_DONE=1")
	out, _ := cmd.Output() // exit 1 is "found a problem", with the JSON all the same
	if rep, ok := harness.ParseDoctorLanguages(out); ok {
		d.addLanguages(rep)
	}
	d.addToolUpdate("poly-lsp-mcp", parsePolyUpdate(out))
}

// addLanguages is a warn per missing language server; a language that is
// tree-sitter only by design is fine and left out.
func (d *doctor) addLanguages(rep harness.SetupReport) {
	for _, l := range rep.MissingLSPs() {
		detail := fmt.Sprintf("%s missing for %s (%s)", l.LSP.Name, harness.LangName(l.Lang), textfmt.Plural(l.Files, "file"))
		fix := "install it, or leave it: dun works from tree-sitter alone"
		if l.Install != nil {
			fix = l.Install.Cmd
			if len(l.Install.Needs) > 0 {
				fix += " (needs " + strings.Join(l.Install.Needs, ", ") + ")"
			}
		}
		d.add("warn", "poly-lsp", detail, fix)
	}
}

// raglit relays `raglit doctor --json` (ragsetup.go): each capability that
// is off as an ok line with what turns it on, each missing program as a
// line with its install command (a warn only when it is not optional), and
// its update block. Silent when raglit is not there or has no --json.
func (d *doctor) raglit() {
	if _, err := tui.RaglitBin(); err != nil {
		return // tools() said it is missing
	}
	rep, out, err := tui.RaglitDoctor(8 * time.Second)
	if err != nil {
		return
	}
	d.addRaglit(rep)
	d.addToolUpdate("raglit", parsePolyUpdate(out))
}

// addRaglit is the findings for one raglit report.
func (d *doctor) addRaglit(rep harness.RaglitDoctor) {
	for _, c := range rep.Capabilities {
		if c.On {
			continue
		}
		detail := "off: " + c.Name
		if c.Needs != "" {
			detail += " — needs " + c.Needs
		}
		d.add("ok", "raglit", detail, harness.RagHow(c.How, "rag"))
	}
	for _, e := range rep.Extractors {
		if e.Found {
			continue
		}
		level, detail := "warn", e.Name+" missing"
		if e.Optional {
			level, detail = "ok", e.Name+" missing (optional)"
		}
		if e.Adds != "" {
			detail += ": " + e.Adds
		}
		if rep.ExtractorsSeenBy != "" {
			detail += " (as the " + rep.ExtractorsSeenBy + " sees it)"
		}
		fix := ""
		if e.Install != nil {
			fix = e.Install.Cmd
		}
		d.add(level, "raglit", detail, fix)
	}
}

// polyLSPAt is polyLSP's finding for the binary bin, where (whose copy it is).
func (d *doctor) polyLSPAt(bin, where string) {
	sup, resolved, err := harness.IndexProtocol(bin)
	switch {
	case err != nil:
		d.add("warn", "poly-lsp", resolved+" ("+where+"): could not ask it: "+textfmt.OneLine(err.Error()), "update it (poly-lsp: make install)")
	case !sup.Protocol:
		d.add("warn", "poly-lsp", resolved+" ("+where+") is an older build: startup waits for its index",
			"update it (poly-lsp: make install)")
	case !sup.Budget:
		d.add("warn", "poly-lsp", resolved+" ("+where+"): indexes in the background, but caps files instead of a startup budget (an interim build)",
			"update it (poly-lsp: make install)")
	default:
		d.add("ok", "poly-lsp", resolved+" ("+where+"): indexes in the background; takes --exclude and --index-budget", "")
	}
}

// lookIn finds name in a PATH that is not this process's.
func lookIn(path, name string) string {
	for _, dir := range filepath.SplitList(path) {
		p := filepath.Join(dir, name)
		if st, err := os.Stat(p); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			return p
		}
	}
	return ""
}

// doctorDundWait bounds doctor's wait for dund's answer (a variable: a
// test shortens it).
var doctorDundWait = 5 * time.Second

func (d *doctor) dund() {
	file, installed := dundcli.ServiceFile(dundcli.ServiceUnit)
	if installed {
		d.add("ok", "service", "installed: "+file, "")
		if _, ok := dundcli.ServicePATH(dundcli.ServiceUnit); !ok {
			d.add("warn", "service", "it sets no PATH: its engines get the service manager's, not yours",
				"reinstall it from your shell: dun dund service install -- <flags>")
		}
	} else {
		d.add("ok", "service", "not installed (optional: the TUI starts dund itself)", "")
	}
	sock := dundcli.Socket(dunconfig.DunHome())
	c, err := net.DialTimeout("unix", sock, 2*time.Second)
	if err != nil {
		fix := "start it: run dun (the TUI starts it)"
		if installed {
			fix = "dun dund service start; dun dund service logs to see why it stopped"
		}
		d.add("warn", "dund", "not running at "+sock, fix)
		return
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(doctorDundWait))
	if err := json.NewEncoder(c).Encode(proto.NewCommand("doctor", &proto.ListSessions{})); err != nil {
		d.add("fail", "dund", "cannot write to "+sock+": "+err.Error(), "")
		return
	}
	sc := bufio.NewScanner(c)
	sc.Buffer(make([]byte, 0, 64<<10), 8<<20)
	for sc.Scan() {
		var ev proto.Event
		if json.Unmarshal(sc.Bytes(), &ev) != nil || ev.Re != "doctor" {
			continue
		}
		if a, ok := ev.Payload.(*proto.Ack); ok && a.Error != "" {
			d.add("fail", "dund", "refused this user: "+a.Error, "")
			return
		}
		if l, ok := ev.Payload.(*proto.SessionList); ok {
			d.add("ok", "dund", fmt.Sprintf("answers at %s: %d session(s) for this user", sock, len(l.Items)), "")
			d.dundBuild(c, sc)
			return
		}
	}
	// Whether it is there at all, how long it has run, and when its log
	// last moved (2026-12-11: "no answer" said none of it).
	p := dundcli.Process(dunconfig.DunHome())
	what := "no answer at " + sock + " within " + doctorDundWait.String() + "; " + p.String()
	if p.LogLast != "" {
		what += "; its last line: " + p.LogLast
	}
	fix := "dun dund service logs (or " + dunconfig.DundLog() + ")"
	if p.Alive {
		fix = fmt.Sprintf("it is wedged: its watchdog ends it within a minute of the hang, with every goroutine's stack in its log; "+
			"else kill -QUIT %d (stacks to its log), then start dun again", p.PID)
	}
	d.add("fail", "dund", what, fix)
}

// dundBuild compares the running dund's build with this binary's: a dund left
// running from an older build keeps its old behaviour (and its old bugs) until
// it restarts.
func (d *doctor) dundBuild(c net.Conn, sc *bufio.Scanner) {
	pid := filepath.Join(dunconfig.DunHome(), "dund.pid")
	restart := "stop it — kill $(cat " + pid + ") — and start dun again; sessions are kept"
	if _, svc := dundcli.ServiceFile(dundcli.ServiceUnit); svc {
		restart = "dun dund service restart; sessions are kept"
	}
	if err := json.NewEncoder(c).Encode(proto.NewCommand("doctor-hello", &proto.Hello{Version: buildinfo.Version})); err != nil {
		return
	}
	for sc.Scan() {
		var ev proto.Event
		if json.Unmarshal(sc.Bytes(), &ev) != nil || ev.Re != "doctor-hello" {
			continue
		}
		r, ok := ev.Payload.(*proto.HelloReply)
		switch {
		case !ok:
			d.add("fail", "dund", "runs an older build that predates build checks (and today's fixes)", restart)
		case r.Version == buildinfo.Version || r.Version == "dev" || buildinfo.Version == "dev":
			d.add("ok", "dund", "runs this build ("+r.Version+")", "")
		// Upgradable, a service too: dun asks it to restart into this build,
		// and /upgrade now does it at once. A service restart is not offered:
		// it runs the unit's binary, which need not be this build.
		case r.Upgradable && r.Busy:
			d.add("warn", "dund", "runs build "+r.Version+", this is "+buildinfo.Version+", and is busy (a turn, a question or a job is running), so it cannot restart yet",
				"let it finish, interrupt it (ctrl+g), kill its jobs (/jobs kill all) — or start dun and /upgrade now (cut work resumes after)")
		case r.Upgradable:
			d.add("warn", "dund", "runs build "+r.Version+", this is "+buildinfo.Version,
				"start dun: it asks dund to restart into this build once nothing is busy")
		default:
			// A service that cannot upgrade itself (an older build, or its
			// binary where this user cannot write).
			detail := "the service runs build " + r.Version + ", this is " + buildinfo.Version
			if r.NoUpgrade != "" {
				detail += ", and cannot upgrade itself: " + r.NoUpgrade
			}
			exe, _ := buildinfo.SelfExe()
			d.add("warn", "dund", detail, tui.ServiceFix(r, exe))
		}
		return
	}
}

// build says how this dun was built and how it updates: a release from the
// signed manifest, a go install build by go install, a checkout's build by
// rebuilding itself from the checkout.
func (d *doctor) build() {
	o := buildinfo.SelfOrigin()
	fix := ""
	if o.Kind == update.GoInstall {
		fix = "to update: go install github.com/iodesystems/dun/cmd/dun@latest"
	}
	d.add("ok", "origin", "dun: "+o.String(), fix)
	switch {
	case o.Kind == update.Release:
		d.releaseBuild()
		return
	case buildinfo.SrcDir == "" && o.Kind == update.GoInstall:
		return
	case buildinfo.SrcDir == "":
		d.add("ok", "build", "it does not update itself", "make install from a checkout builds one that does")
		return
	}
	mod, err := os.ReadFile(filepath.Join(buildinfo.SrcDir, "go.mod"))
	if err != nil {
		d.add("warn", "build", "self-updating from "+buildinfo.SrcDir+", which is gone", "make install from a checkout")
		return
	}
	want := ""
	for _, line := range strings.Split(string(mod), "\n") {
		if v, ok := strings.CutPrefix(line, "go "); ok {
			want = strings.TrimSpace(v)
		}
	}
	out, err := exec.Command("go", "env", "GOVERSION").Output()
	if err != nil {
		d.add("warn", "build", "self-updating from "+buildinfo.SrcDir+", but go is not on PATH: it cannot rebuild", "install Go "+want+" or newer")
		return
	}
	have := strings.TrimPrefix(strings.TrimSpace(string(out)), "go")
	if want != "" && versionLess(have, want) {
		d.add("warn", "build", fmt.Sprintf("go %s, but %s/go.mod needs %s (it will try to download it)", have, buildinfo.SrcDir, want),
			"install Go "+want+" or newer")
		return
	}
	d.add("ok", "build", fmt.Sprintf("self-updating from %s with go %s", buildinfo.SrcDir, have), "")
}

// versionLess compares dotted versions numerically ("1.26.2" < "1.26.10").
func versionLess(a, b string) bool {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < max(len(pa), len(pb)); i++ {
		var x, y int
		if i < len(pa) {
			fmt.Sscanf(pa[i], "%d", &x)
		}
		if i < len(pb) {
			fmt.Sscanf(pb[i], "%d", &y)
		}
		if x != y {
			return x < y
		}
	}
	return false
}
