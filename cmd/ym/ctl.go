package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/mateuszjasiuk/yardmaster/internal/contextuse"
	"github.com/mateuszjasiuk/yardmaster/internal/ctl"
	"github.com/mateuszjasiuk/yardmaster/internal/questions"
	"github.com/mateuszjasiuk/yardmaster/internal/review"
	"github.com/mateuszjasiuk/yardmaster/internal/session"
	"github.com/mateuszjasiuk/yardmaster/internal/state"
	"github.com/mateuszjasiuk/yardmaster/internal/tracker"
)

const ctlUsage = `usage: ym ctl <command> [flags]

Talk to the running ym. Worktrees are named "repo/name".

  list [--json] [--feature REPO/NAME]   every worktree (or one feature's), with open agents and status
  summary <repo/name> [--json] [-n N]   commits, diffstat, queue, and the agent's last message
  spawn <repo> <name> [--base REF] [--provider claude|codex] [--model NAME]
                                        [--feature NAME] [--prompt TEXT | -]
                                        create a worktree and start an agent on the prompt
  send <repo/name> [TEXT | -]           message the worktree's agent (queued until it is idle)
  interrupt <repo/name>                 press Escape in the worktree's agent
  stop <repo/name> [--force]            close the worktree's sessions (keeps the worktree)
  open <repo/name>                      start a closed worktree's sessions, resuming its agents
  reopen <repo/name> [--force]          stop and open again (restarts its agents on the same conversations)
  remove <repo/name>                    ask the user to confirm removing the worktree; an agent
                                        session gets the answer later as a message
  stage TEXT | --clear [--worktree repo/name]
                                        say what a session is at ("step 2", "review"), up to 16
                                        characters: your own, or the worktree's active session
  describe TEXT | --clear [--worktree repo/name]
                                        say what a session is about, up to 60 characters; it
                                        shows after the session's name in its pane border

  feature new <repo> <name> --manager <repo/name> [--notes PATH]
                                        start a feature, led by the manager's session
  feature add <repo/feature> <repo/name>
                                        add an existing worktree to a feature
  feature list [--json]                 every feature, with its manager, worktrees and stacks
  feature show <repo/feature> [--json]  the feature's sessions (those waiting for you first, marked !)
                                        and the open questions in its notes' decisions.md
  feature drop <repo/feature>           forget a feature (its worktrees stay)

"-" reads the text from stdin. Set YM_SOCKET to choose between several running ym instances.`

// runCtl dispatches `ym ctl …` and returns the process exit code. It runs
// headless: parse, one socket round trip, print.
func runCtl(args []string) int {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" {
		fmt.Fprintln(os.Stderr, ctlUsage)
		return 2
	}
	if args[0] == "session-started" {
		return runSessionStarted(os.Stdin)
	}
	req, asJSON, err := parseCtlArgs(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, "ym ctl:", err)
		fmt.Fprintln(os.Stderr, ctlUsage)
		return 2
	}
	path, err := ctl.FindSocket()
	if err != nil {
		fmt.Fprintln(os.Stderr, "ym ctl:", err)
		return 1
	}
	resp, err := ctl.Call(path, req)
	if err != nil {
		fmt.Fprintln(os.Stderr, "ym ctl:", err)
		return 1
	}
	if asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(resp)
		return 0
	}
	printCtl(req, resp)
	return 0
}

// runSessionStarted is the SessionStart hook ym gives claude: it reads the
// hook's JSON from stdin and tells ym the agent's new session id. It always
// exits 0, as claude shows a failing hook to the user, and a claude started
// outside ym (no YM_AGENT) or a ym that has quit is no error.
func runSessionStarted(stdin io.Reader) int {
	req, ok := sessionStartedRequest(stdin, os.Getenv(session.AgentTokenEnv))
	if !ok {
		return 0
	}
	path, err := ctl.FindSocket()
	if err != nil {
		return 0
	}
	_, _ = ctl.Call(path, req)

	return 0
}

// sessionStartedRequest builds the request from the hook's JSON; ok is false
// outside ym or when the JSON has no session id.
func sessionStartedRequest(stdin io.Reader, token string) (ctl.Request, bool) {
	if token == "" {
		return ctl.Request{}, false
	}
	var hook struct {
		SessionID string `json:"session_id"`
	}
	if err := json.NewDecoder(stdin).Decode(&hook); err != nil || hook.SessionID == "" {
		return ctl.Request{}, false
	}

	return ctl.Request{Op: ctl.OpSessionStarted, AgentToken: token, SessionID: hook.SessionID}, true
}

// parseCtlArgs turns the argv of one subcommand into a Request. Flags may sit
// anywhere after the command name.
func parseCtlArgs(args []string) (req ctl.Request, asJSON bool, err error) {
	cmd, rest := args[0], args[1:]
	var positional []string
	var text *string
	readStdin := false
	worktreeFlag := ""
	notesGiven := false
	for i := 0; i < len(rest); i++ {
		a := rest[i]
		next := func(flag string) (string, error) {
			if i+1 >= len(rest) {
				return "", fmt.Errorf("%s requires a value", flag)
			}
			i++
			return rest[i], nil
		}
		switch a {
		case "--json":
			asJSON = true
		case "--force":
			req.Force = true
		case "--clear":
			req.Clear = true
		case "--worktree":
			if worktreeFlag, err = next(a); err != nil {
				return req, false, err
			}
		case "--base":
			if req.Base, err = next(a); err != nil {
				return req, false, err
			}
		case "--provider":
			if req.Provider, err = next(a); err != nil {
				return req, false, err
			}
		case "--model":
			if req.Model, err = next(a); err != nil {
				return req, false, err
			}
			if req.Model == "" {
				return req, false, fmt.Errorf("--model requires a value")
			}
		case "--feature":
			if req.Feature, err = next(a); err != nil {
				return req, false, err
			}
		case "--manager":
			if req.Manager, err = next(a); err != nil {
				return req, false, err
			}
		case "--notes":
			if req.Notes, err = next(a); err != nil {
				return req, false, err
			}
			notesGiven = true
		case "--linear-project":
			v, err := next(a)
			if err != nil {
				return req, false, err
			}
			featureChange(&req).LinearProject = &v
		case "--github-issue":
			v, err := next(a)
			if err != nil {
				return req, false, err
			}
			issue, err := strconv.Atoi(strings.TrimPrefix(v, "#"))
			if err != nil || issue < 0 {
				return req, false, fmt.Errorf("--github-issue wants an issue number, got %q", v)
			}
			featureChange(&req).GitHubIssue = &issue
		case "--timeline":
			v, err := next(a)
			if err != nil {
				return req, false, err
			}
			featureChange(&req).Timeline = &v
		case "--sha":
			if req.SHA, err = next(a); err != nil {
				return req, false, err
			}
		case "--prompt":
			v, err := next(a)
			if err != nil {
				return req, false, err
			}
			// "--prompt -" reads stdin, like a bare "-".
			if v == "-" {
				readStdin = true
				continue
			}
			text = &v
		case "-n", "--lines":
			v, err := next(a)
			if err != nil {
				return req, false, err
			}
			if req.Lines, err = strconv.Atoi(v); err != nil || req.Lines < 0 {
				return req, false, fmt.Errorf("%s wants a positive number, got %q", a, v)
			}
		case "-":
			readStdin = true
		default:
			if strings.HasPrefix(a, "-") {
				return req, false, fmt.Errorf("unknown flag %q", a)
			}
			positional = append(positional, a)
		}
	}
	if readStdin {
		data, rerr := io.ReadAll(os.Stdin)
		if rerr != nil {
			return req, false, rerr
		}
		s := strings.TrimRight(string(data), "\n")
		text = &s
	}

	switch cmd {
	case "list":
		req.Op = ctl.OpList
	case "summary":
		req.Op = ctl.OpSummary
		if len(positional) != 1 {
			return req, false, fmt.Errorf("summary takes one worktree")
		}
		req.Worktree = positional[0]
	case "spawn":
		req.Op = ctl.OpSpawn
		if len(positional) < 2 {
			return req, false, fmt.Errorf("spawn takes a repo and a worktree name")
		}
		req.Repo, req.Name = positional[0], positional[1]
		req.Text = textArg(text, positional[2:])
	case "send":
		req.Op = ctl.OpSend
		if len(positional) < 1 {
			return req, false, fmt.Errorf("send takes a worktree and the text")
		}
		req.Worktree = positional[0]
		req.Text = textArg(text, positional[1:])
		if strings.TrimSpace(req.Text) == "" {
			return req, false, fmt.Errorf("send needs text (as arguments, or - for stdin)")
		}
	case "interrupt", "stop", "remove", "open", "reopen":
		req.Op = ctl.Op(cmd)
		if len(positional) != 1 {
			return req, false, fmt.Errorf("%s takes one worktree", cmd)
		}
		req.Worktree = positional[0]
		if req.Op == ctl.OpRemove {
			// ym messages the asking session with the user's answer.
			req.AgentToken = os.Getenv(session.AgentTokenEnv)
		}
	case "stage", "describe":
		if err := parseSessionTextArgs(&req, ctl.Op(cmd), worktreeFlag, textArg(text, positional)); err != nil {
			return req, false, err
		}
	case "pr":
		if err := parsePRArgs(&req, positional); err != nil {
			return req, false, err
		}
	case "feature":
		// feature set changes the notes only when --notes is given, also to "".
		if notesGiven && len(positional) > 0 && positional[0] == "set" {
			featureChange(&req).Notes = &req.Notes
		}
		if err := parseFeatureArgs(&req, positional); err != nil {
			return req, false, err
		}
	default:
		return req, false, fmt.Errorf("unknown command %q", cmd)
	}
	if worktreeFlag != "" && req.Op != ctl.OpStage && req.Op != ctl.OpDescribe {
		return req, false, fmt.Errorf("--worktree is only for stage and describe")
	}
	if req.Change != nil && req.Op != ctl.OpFeatureNew && req.Op != ctl.OpFeatureSet {
		return req, false, fmt.Errorf("--linear-project, --github-issue and --timeline are only for feature new and feature set")
	}
	if req.SHA != "" && req.Op != ctl.OpPRRead {
		return req, false, fmt.Errorf("--sha is only for pr read")
	}
	if req.Model != "" && req.Op != ctl.OpSpawn {
		return req, false, fmt.Errorf("--model is only for spawn")
	}
	if req.Feature != "" && req.Op != ctl.OpSpawn && !strings.Contains(req.Feature, "/") {
		return req, false, fmt.Errorf("feature %q should be written as repo/name", req.Feature)
	}
	if req.Worktree != "" && !strings.Contains(req.Worktree, "/") {
		return req, false, fmt.Errorf("worktree %q should be written as repo/name", req.Worktree)
	}
	return req, asJSON, nil
}

// parseSessionTextArgs fills req for `ym ctl stage|describe TEXT | --clear
// [--worktree repo/name]`. Without a worktree the text is for the session the
// command runs in, which ym names in YM_AGENT. ym checks the text itself.
func parseSessionTextArgs(req *ctl.Request, op ctl.Op, worktree, text string) error {
	req.Op, req.Worktree, req.Text = op, worktree, text
	if worktree == "" {
		req.AgentToken = os.Getenv(session.AgentTokenEnv)
		if req.AgentToken == "" {
			return fmt.Errorf("not run from a ym agent session: name the worktree with --worktree repo/name")
		}
	}
	if !req.Clear && strings.TrimSpace(text) == "" {
		return fmt.Errorf("%s needs text (as arguments, or - for stdin), or --clear", op)
	}

	return nil
}

// textArg is a command's text: what stdin or --prompt gave, else the rest of
// its arguments joined by spaces.
func textArg(text *string, rest []string) string {
	if text != nil {
		return *text
	}

	return strings.Join(rest, " ")
}

// parsePRArgs fills req for `ym ctl pr read|unread <repo> <number>`.
func parsePRArgs(req *ctl.Request, positional []string) error {
	if len(positional) != 3 || positional[0] != "read" && positional[0] != "unread" {
		return fmt.Errorf("pr takes read or unread, a repo and a PR number")
	}
	number, err := strconv.Atoi(strings.TrimPrefix(positional[2], "#"))
	if err != nil || number <= 0 {
		return fmt.Errorf("%q is not a PR number", positional[2])
	}

	req.Op = ctl.OpPRRead
	if positional[0] == "unread" {
		req.Op = ctl.OpPRUnread
	}
	req.Repo, req.Number = positional[1], number

	return nil
}

// featureChange is req's feature change, made on the first flag that sets
// part of it.
func featureChange(req *ctl.Request) *state.FeatureChange {
	if req.Change == nil {
		req.Change = &state.FeatureChange{}
	}

	return req.Change
}

// parseFeatureArgs fills req for `ym ctl feature <sub> …`.
func parseFeatureArgs(req *ctl.Request, positional []string) error {
	if len(positional) == 0 {
		return fmt.Errorf("feature takes new, add, set, rename, list, show or drop")
	}
	sub, args := positional[0], positional[1:]

	switch sub {
	case "new":
		req.Op = ctl.OpFeatureNew
		if len(args) != 2 || req.Manager == "" {
			return fmt.Errorf("feature new takes a repo, a name and --manager <repo/name>")
		}
		req.Feature = args[0] + "/" + args[1]
	case "add":
		req.Op = ctl.OpFeatureAdd
		if len(args) != 2 {
			return fmt.Errorf("feature add takes a feature and a worktree")
		}
		req.Feature, req.Worktree = args[0], args[1]
	case "set":
		req.Op = ctl.OpFeatureSet
		if len(args) != 1 || req.Change == nil {
			return fmt.Errorf("feature set takes a feature and at least one of --notes, --linear-project, --github-issue, --timeline")
		}
		req.Feature = args[0]
	case "rename":
		req.Op = ctl.OpFeatureRename
		if len(args) != 2 || strings.Contains(args[1], "/") {
			return fmt.Errorf("feature rename takes a feature and its new name (without the repo)")
		}
		req.Feature, req.NewName = args[0], args[1]
	case "list":
		req.Op = ctl.OpFeatureList
	case "show":
		req.Op = ctl.OpFeatureShow
		if len(args) != 1 {
			return fmt.Errorf("feature show takes one feature")
		}
		req.Feature = args[0]
	case "drop":
		req.Op = ctl.OpFeatureDrop
		if len(args) != 1 {
			return fmt.Errorf("feature drop takes one feature")
		}
		req.Feature = args[0]
	default:
		return fmt.Errorf("unknown feature command %q (new, add, set, rename, list, show or drop)", sub)
	}
	return nil
}

// printCtl renders a response for people (and for an agent reading a terminal):
// one line per worktree, nothing the reader has to parse.
func printCtl(req ctl.Request, resp ctl.Response) {
	switch req.Op {
	case ctl.OpList:
		if len(resp.Worktrees) == 0 {
			fmt.Println("no worktrees")
			return
		}
		for _, wt := range resp.Worktrees {
			fmt.Println(formatWorktree(wt))
		}
	case ctl.OpFeatureList:
		if len(resp.Features) == 0 {
			fmt.Println("no features")
			return
		}
		for _, f := range resp.Features {
			fmt.Println(formatFeature(f))
		}
	case ctl.OpFeatureShow:
		if resp.Overview != nil {
			fmt.Print(formatOverview(*resp.Overview))
		}
	case ctl.OpSummary:
		s := resp.Summary
		if s == nil {
			fmt.Println(resp.Message)
			return
		}
		fmt.Println(formatWorktree(s.WorktreeInfo))
		if len(s.Commits) > 0 {
			fmt.Println("commits:")
			for _, c := range s.Commits {
				fmt.Println("  " + c)
			}
		}
		printFiles("files vs base:", s.Files)
		printFiles("uncommitted:", s.Uncommitted)
		if len(s.Queue) > 0 {
			fmt.Println("queued messages:")
			for _, q := range s.Queue {
				fmt.Println("  - " + firstLine(q))
			}
		}
		if s.LastMessage != "" {
			fmt.Println("last agent message:")
			for _, line := range strings.Split(s.LastMessage, "\n") {
				fmt.Println("  " + line)
			}
		}
	default:
		if resp.Message != "" {
			fmt.Println(resp.Message)
		} else {
			fmt.Println("ok")
		}
	}
}

func formatWorktree(wt ctl.WorktreeInfo) string {
	var b strings.Builder
	b.WriteString(wt.Key)
	if wt.Branch != "" && wt.Branch != wt.Name {
		b.WriteString("  branch=" + wt.Branch)
	}
	if wt.Feature != "" {
		_, name, _ := strings.Cut(wt.Feature, "/")
		b.WriteString("  feature=" + name)
		if wt.Manager {
			b.WriteString(" manager")
		}
	}
	if wt.Open {
		b.WriteString("  open")
	} else {
		b.WriteString("  closed")
	}
	for _, a := range wt.Agents {
		b.WriteString("  " + a.Provider + ":" + a.Label)
		if a.Status != "" {
			b.WriteString("=" + a.Status)
		}
		if a.WaitingFor != "" {
			b.WriteString("(" + a.WaitingFor + ")")
		}
		if a.Stage != "" {
			b.WriteString(" [" + a.Stage + "]")
		}
		if a.Description != "" {
			b.WriteString(fmt.Sprintf(" %q", a.Description))
		}
		if a.ContextHint != "" {
			b.WriteString(fmt.Sprintf(" context=%s(%s)", contextuse.ShortTokens(a.ContextTokens), a.ContextHint))
		}
	}
	if wt.Queued > 0 {
		b.WriteString(fmt.Sprintf("  queued=%d", wt.Queued))
		if wt.Wait != "" {
			b.WriteString("  " + wt.Wait)
		}
	}
	if wt.StackTotal > 0 {
		b.WriteString("  stack=")
		if wt.Stack > 0 {
			b.WriteString(fmt.Sprintf("#%d ", wt.Stack))
		}
		b.WriteString(fmt.Sprintf("%d/%d", wt.StackIndex, wt.StackTotal))
	}
	switch {
	case wt.PR > 0 && wt.PRState != "":
		b.WriteString(fmt.Sprintf("  pr=#%d %s", wt.PR, wt.PRState))
	case wt.PR > 0:
		b.WriteString(fmt.Sprintf("  pr=#%d", wt.PR))
	case wt.PRUnknown != "":
		b.WriteString("  pr=?" + wt.PRUnknown)
	}
	if wt.Base != "" {
		b.WriteString(fmt.Sprintf("  ahead=%d behind=%d (%s)", wt.Ahead, wt.Behind, wt.Base))
	}
	if wt.Dirty {
		b.WriteString(fmt.Sprintf("  dirty(+%d/-%d lines)", wt.Added, wt.Deleted))
	}
	if wt.Subject != "" {
		b.WriteString("  " + strconv.Quote(wt.Subject))
	}
	return b.String()
}

func formatFeature(f ctl.FeatureInfo) string {
	var b strings.Builder
	b.WriteString(f.Key)
	if f.Manager == "" {
		b.WriteString("  manager=(gone)")
	} else {
		b.WriteString("  manager=" + f.Manager)
	}
	if len(f.Worktrees) > 0 {
		b.WriteString("  worktrees=" + strings.Join(f.Worktrees, ","))
	}
	if len(f.Stacks) > 0 {
		b.WriteString("  stacks=" + strings.Join(f.Stacks, ","))
	}
	if f.Notes != "" {
		b.WriteString("  notes=" + f.Notes)
	}
	if f.LinearProject != "" {
		b.WriteString("  linear=" + strconv.Quote(f.LinearProject))
	}
	if f.GitHubIssue != 0 {
		b.WriteString("  issue=#" + strconv.Itoa(f.GitHubIssue))
	}
	if f.Timeline != "" {
		b.WriteString("  timeline=" + f.Timeline)
	}
	return b.String()
}

// formatOverview renders `feature show`: the feature, one line per session with
// "!" before those waiting for the user, then the open questions with the line
// each starts on in decisions.md.
func formatOverview(overview ctl.FeatureOverview) string {
	var b strings.Builder
	b.WriteString(formatFeature(overview.FeatureInfo) + "\n")

	waiting := 0
	for _, session := range overview.Sessions {
		if session.WaitsForUser() {
			waiting++
		}
	}
	fmt.Fprintf(&b, "sessions (%d waiting for you):\n", waiting)
	for _, session := range overview.Sessions {
		mark := "  "
		if session.WaitsForUser() {
			mark = "! "
		}
		b.WriteString("  " + mark + formatWorktree(session) + "\n")
	}

	b.WriteString(formatIssues(overview.Issues, time.Now()))

	switch {
	case overview.NotesProblem != "":
		b.WriteString("open questions: " + overview.NotesProblem + "\n")
	case len(overview.Questions) == 0:
		b.WriteString("open questions: nothing open\n")
	default:
		fmt.Fprintf(&b, "open questions (%d, in %s):\n", len(overview.Questions), questions.File)
		for _, question := range overview.Questions {
			fmt.Fprintf(&b, "  %d: %s\n", question.Line, question.Text)
		}
	}

	return b.String()
}

// formatIssues renders a feature's issues for `feature show`: where they come
// from and how old they are, then per milestone each issue with its PRs, then
// the PRs no issue links to.
func formatIssues(issues ctl.FeatureIssues, now time.Time) string {
	var b strings.Builder
	nothing := issues.Tracker == "" && len(issues.PRs) == 0 && issues.IssuesProblem == "" && issues.PRsProblem == "" && !issues.Loading
	if nothing {
		return "issues: no tracker (feature set --linear-project or --github-issue) and no PRs\n"
	}
	source := issues.Tracker
	if source == "" {
		source = "no tracker"
	}
	fmt.Fprintf(&b, "issues (%s; issues fetched %s, PRs %s", source, ctl.Ago(issues.IssuesAt, now), ctl.Ago(issues.PRsAt, now))
	if issues.Loading {
		b.WriteString("; still fetching")
	}
	b.WriteString("):\n")
	for _, problem := range []string{issues.IssuesProblem, issues.PRsProblem, issues.NvimProblem} {
		if problem != "" {
			b.WriteString("  failed: " + problem + "\n")
		}
	}

	prs := map[int]tracker.PR{}
	for _, pr := range issues.PRs {
		prs[pr.Number] = pr
	}
	reads := map[int]*ctl.PRRead{}
	for _, read := range issues.Reads {
		reads[read.Number] = &read
	}
	for _, group := range issues.Groups {
		b.WriteString("  " + group.Name() + "\n")
		for _, issue := range group.Issues {
			fmt.Fprintf(&b, "    %s  %s  %s\n", issue.ID, issue.Status, issue.Title)
			for _, ref := range issue.PRs {
				if issues.InOtherRepo(ref) {
					fmt.Fprintf(&b, "      #%d in %s (not fetched)\n", ref.Number, ref.Repo)
					continue
				}
				b.WriteString("      " + formatPR(ref.Number, prs, reads, issues.NvimReads) + "\n")
			}
		}
	}
	if len(issues.OtherPRs) > 0 {
		b.WriteString("  other PRs (the feature's branches, on no issue)\n")
		for _, number := range issues.OtherPRs {
			b.WriteString("    " + formatPR(number, prs, reads, issues.NvimReads) + "  " + prs[number].Title + "\n")
		}
	}

	return b.String()
}

// formatPR is "#3083  draft · +410/−22 · 2/5 files viewed · not read", or
// the number alone for a PR that wasn't fetched.
func formatPR(number int, prs map[int]tracker.PR, reads map[int]*ctl.PRRead, nvimReads map[int]review.Counts) string {
	pr, ok := prs[number]
	if !ok {
		return fmt.Sprintf("#%d (not fetched)", number)
	}

	line := fmt.Sprintf("#%d  %s · %s", number, pr.Summary(), ctl.ReadText(reads[number]))
	counts, opened := nvimReads[number]
	if nvim := ctl.NvimReadText(counts, opened); nvim != "" {
		line += " · " + nvim
	}

	return line
}

func printFiles(title string, files []ctl.FileStat) {
	if len(files) == 0 {
		return
	}
	fmt.Println(title)
	for _, f := range files {
		fmt.Printf("  +%d/-%d %s\n", f.Added, f.Deleted, f.Path)
	}
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i] + " …"
	}
	return s
}
