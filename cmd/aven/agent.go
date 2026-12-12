package main

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
)

type agentOpts struct {
	prompt   string
	json     bool
	list     bool
	threadID string
	runID    string
	cancel   bool
	svc, env string
	yes      bool
}

func parseAgentFlags(args []string) (*agentOpts, error) {
	o := &agentOpts{}
	fl := flag.NewFlagSet("agent", flag.ContinueOnError)
	fl.SetOutput(io.Discard)
	for _, n := range []string{"p", "prompt"} {
		fl.StringVar(&o.prompt, n, "", "send a single prompt")
	}
	fl.BoolVar(&o.json, "json", false, "print the response as JSON")
	fl.BoolVar(&o.list, "list", false, "list agent threads")
	fl.StringVar(&o.threadID, "thread-id", "", "continue an existing thread")
	fl.StringVar(&o.runID, "run-id", "", "follow an existing run")
	fl.BoolVar(&o.cancel, "cancel", false, "cancel the specified run")
	for _, n := range []string{"s", "service"} {
		fl.StringVar(&o.svc, n, "", "service name or id")
	}
	for _, n := range []string{"e", "environment"} {
		fl.StringVar(&o.env, n, "", "environment name or id")
	}
	for _, n := range []string{"y", "yes"} {
		fl.BoolVar(&o.yes, n, false, "approve actions without asking")
	}
	if err := fl.Parse(args); err != nil {
		return nil, err
	}
	if rest := fl.Args(); len(rest) > 0 {
		if o.prompt != "" {
			return nil, errors.New("usage: aven agent [-p prompt | prompt] [--thread-id id] [-s service] [-e env] [-y] [--json]")
		}
		o.prompt = strings.Join(rest, " ")
	}
	switch {
	case o.cancel && o.runID == "":
		return nil, errors.New("--cancel requires --run-id")
	case o.list && (o.prompt != "" || o.threadID != "" || o.runID != ""):
		return nil, errors.New("--list cannot be combined with a prompt, --thread-id or --run-id")
	case o.runID != "" && (o.prompt != "" || o.threadID != "" || o.svc != "" || o.env != ""):
		return nil, errors.New("--run-id cannot be combined with a prompt, --thread-id or target overrides")
	case o.json && o.prompt == "" && !o.list && o.threadID == "" && o.runID == "":
		return nil, errors.New("--json needs a prompt, --thread-id, --run-id or --list")
	}
	return o, nil
}

// An unlinked directory can start a conversation without project context.
func (c *config) linkedOpt() *link {
	dir, _ := os.Getwd()
	for d := dir; ; d = filepath.Dir(d) {
		if l, ok := c.Links[d]; ok {
			return l
		}
		if d == filepath.Dir(d) {
			return nil
		}
	}
}

type agentThreadInfo struct {
	ID        string    `json:"id"`
	ProjectID string    `json:"project_id"`
	Title     string    `json:"title"`
	UpdatedAt time.Time `json:"updated_at"`
}

type agentPending struct {
	CallID    string          `json:"call_id"`
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
	Summary   string          `json:"summary"`
}

type agentRun struct {
	ID            string        `json:"id"`
	ThreadID      string        `json:"thread_id"`
	Status        string        `json:"status"`
	PendingAction *agentPending `json:"pending_action"`
	Response      string        `json:"response"`
	Error         string        `json:"error"`
}

// JSON output uses the CLI's existing field names. Keep raw tool data intact.
type agentToolCall struct {
	CallID   string          `json:"callId,omitempty"`
	ToolName string          `json:"toolName"`
	Args     json.RawMessage `json:"args"`
	Result   json.RawMessage `json:"result,omitempty"`
	IsError  bool            `json:"isError"`
	Declined bool            `json:"declined,omitempty"`
}

type agentWatch struct {
	agentRun
	cursor      int64
	tools       []agentToolCall
	lastMessage string // the last displayed assistant message since a tool step
}

func (w *agentWatch) path() string { return "/ai/runs/" + url.PathEscape(w.ID) }

func (w *agentWatch) request(c *config, method, path string, body any) error {
	var run agentRun
	if err := c.call(method, path, body, &run); err != nil {
		return err
	}
	if err := w.update(run); err != nil {
		return fmt.Errorf("%s %s: %w", method, path, err)
	}
	return nil
}

func (w *agentWatch) update(run agentRun) error {
	if run.ID == "" || run.ThreadID == "" || (w.ID != "" && run.ID != w.ID) || (w.ThreadID != "" && run.ThreadID != w.ThreadID) {
		return errors.New("invalid run or thread ID in response")
	}
	w.ID, w.ThreadID = run.ID, run.ThreadID
	switch run.Status {
	case "running", "completed", "failed", "cancelled":
	case "requires_action":
		if run.PendingAction == nil || run.PendingAction.CallID == "" || run.PendingAction.Name == "" {
			return errors.New("missing pending action")
		}
	default:
		return fmt.Errorf("unknown run status %q", run.Status)
	}
	w.agentRun = run
	return nil
}

func checkRunAfterCommandError(err error) bool {
	var apiErr *apiError
	if errors.As(err, &apiErr) {
		return apiErr.Status >= 500 || apiErr.Status == http.StatusRequestTimeout || apiErr.Status == http.StatusConflict
	}
	return retryable(err)
}

func (r agentRun) terminalError() error {
	switch r.Status {
	case "completed":
		return nil
	case "failed":
		if r.Error != "" {
			return errors.New(r.Error)
		}
		return errors.New("run failed")
	case "cancelled":
		return errors.New("run cancelled")
	default:
		return fmt.Errorf("run %s ended with status %q", r.ID, r.Status)
	}
}

func printAgentTool(out io.Writer, name string, isError, declined bool) {
	status := ""
	switch {
	case declined:
		status = " (거절됨)"
	case isError:
		status = " (실패)"
	}
	fmt.Fprintf(out, "  ↳ %s%s\n", name, status)
}

// Return the call ID at an approval boundary. The run snapshot determines if
// that call is still pending when a client replays an older journal.
func (w *agentWatch) apply(event string, data []byte, out io.Writer) (callID string, stop bool, err error) {
	switch event {
	case "message", "tool", "confirmation_required", "done", "error", "cancelled":
	default:
		return "", false, nil
	}
	var v *struct {
		agentPending
		Text     *string         `json:"text"`
		Result   json.RawMessage `json:"result"`
		IsError  *bool           `json:"is_error"`
		Declined bool            `json:"declined"`
		Response *string         `json:"response"`
		Message  string          `json:"message"`
	}
	if err := json.Unmarshal(data, &v); err != nil {
		return "", false, err
	}
	if v == nil {
		return "", false, errors.New("expected an object")
	}
	switch event {
	case "message":
		if v.Text == nil {
			return "", false, errors.New("missing text")
		}
		fmt.Fprintln(out, *v.Text)
		w.lastMessage = *v.Text
	case "tool":
		if v.CallID == "" || v.Name == "" || v.IsError == nil {
			return "", false, errors.New("missing call_id, name or is_error")
		}
		w.tools = append(w.tools, agentToolCall{CallID: v.CallID, ToolName: v.Name, Args: v.Arguments, Result: v.Result, IsError: *v.IsError, Declined: v.Declined})
		printAgentTool(out, v.Name, *v.IsError, v.Declined)
		w.lastMessage = ""
	case "confirmation_required":
		if v.CallID == "" || v.Name == "" {
			return "", false, errors.New("missing call_id or name")
		}
		return v.CallID, true, nil
	case "done":
		if v.Response == nil {
			return "", false, errors.New("missing response")
		}
		w.Status, w.Response, w.Error = "completed", *v.Response, ""
		if w.Response != "" && w.Response != w.lastMessage {
			fmt.Fprintln(out, w.Response)
		}
		return "", true, nil
	case "error":
		if v.Message == "" {
			return "", false, errors.New("missing message")
		}
		w.Status, w.Error = "failed", v.Message
		return "", true, nil
	case "cancelled":
		w.Status = "cancelled"
		return "", true, nil
	}
	return "", false, nil
}

var errAgentEvent = errors.New("invalid run event")

// An 8 MiB provider reply can expand sixfold when encoded as JSON in the journal.
const maxAgentEventBytes = 64 << 20

// A blank line commits one SSE frame. A truncated frame can be replayed from
// the previous cursor, including when its last data line happened to be JSON.
func (w *agentWatch) readEvents(body io.Reader, out io.Writer) (string, error) {
	sc := bufio.NewScanner(body)
	sc.Buffer(make([]byte, 64*1024), maxAgentEventBytes)
	var id, event string
	var data bytes.Buffer
	var hasData bool
	for sc.Scan() {
		line := sc.Bytes()
		if len(line) > 0 {
			field, val, _ := bytes.Cut(line, []byte(":"))
			val = bytes.TrimPrefix(val, []byte(" "))
			switch string(field) {
			case "id":
				id = string(val)
			case "event":
				event = string(val)
			case "data":
				if data.Len()+len(val)+1 > maxAgentEventBytes {
					return "", fmt.Errorf("%w: data exceeds %d bytes", errAgentEvent, maxAgentEventBytes)
				}
				if hasData {
					data.WriteByte('\n')
				}
				data.Write(val)
				hasData = true
			}
			continue
		}
		if event != "" || hasData {
			seq, err := strconv.ParseInt(id, 10, 64)
			if err != nil || seq <= 0 || event == "" || !hasData {
				return "", fmt.Errorf("%w: incomplete SSE frame (id %q, event %q)", errAgentEvent, id, event)
			}
			if seq > w.cursor {
				if seq != w.cursor+1 {
					return "", fmt.Errorf("%w: expected ID %d, received %d", errAgentEvent, w.cursor+1, seq)
				}
				callID, stop, err := w.apply(event, data.Bytes(), out)
				if err != nil {
					return "", fmt.Errorf("%w %d (%s): %v", errAgentEvent, seq, event, err)
				}
				w.cursor = seq
				if stop {
					return callID, nil
				}
			}
		}
		id, event, hasData = "", "", false
		data.Reset()
	}
	if err := sc.Err(); err != nil {
		if errors.Is(err, bufio.ErrTooLong) {
			return "", fmt.Errorf("%w: line exceeds %d bytes", errAgentEvent, maxAgentEventBytes)
		}
		return "", err
	}
	return "", io.ErrUnexpectedEOF
}

type agentSession struct {
	c         *config
	target    *link
	in        *bufio.Reader
	out       io.Writer
	notes     io.Writer
	canPrompt bool
	yes       bool
}

func (s *agentSession) events(w *agentWatch) (string, error) {
	path := w.path() + "/events?after=" + strconv.FormatInt(w.cursor, 10)
	resp, err := s.c.req("GET", path, nil, "")
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return "", responseError("GET", path, resp)
	}
	return w.readEvents(resp.Body, s.out)
}

func (s *agentSession) decide(w *agentWatch, callID string) error {
	if err := w.request(s.c, "GET", w.path(), nil); err != nil {
		return err
	}
	p := w.PendingAction
	if w.Status != "requires_action" || p.CallID != callID {
		return nil
	}
	summary := p.Summary
	if summary == "" {
		summary = p.Name
	}
	fmt.Fprintf(s.notes, "⚠ 확인 필요: %s\n", summary)
	if len(p.Arguments) > 0 && string(p.Arguments) != "{}" {
		fmt.Fprintf(s.notes, "  %s %s\n", p.Name, p.Arguments)
	}
	approve := s.yes
	switch {
	case s.yes:
		fmt.Fprintln(s.notes, "  승인했습니다 (-y)")
	case s.canPrompt:
		fmt.Fprint(s.notes, "  실행할까요? [y/N] ")
		line, err := s.in.ReadString('\n')
		if err != nil {
			return fmt.Errorf("reading decision for %s: %w", callID, err)
		}
		a := strings.ToLower(strings.TrimSpace(line))
		approve = a == "y" || a == "yes"
	default:
		fmt.Fprintln(s.notes, "  대화형 터미널이 아니라서 거절했습니다 (승인하려면 -y)")
	}
	err := w.request(s.c, "POST", w.path()+"/decision", map[string]any{"call_id": callID, "approve": approve})
	if err != nil {
		if !checkRunAfterCommandError(err) {
			return err
		}
		// The server may have claimed the call before the response was lost,
		// or another client may have decided it while the prompt was open.
		if readErr := w.request(s.c, "GET", w.path(), nil); readErr != nil {
			return errors.Join(err, readErr)
		}
		if w.Status == "requires_action" && w.PendingAction.CallID == callID {
			return err
		}
		fmt.Fprintf(s.notes, "Decision response for %s: %v. Following run %s.\n", callID, err, w.ID)
	}
	return nil
}

func (s *agentSession) follow(w *agentWatch, pendingID string) error {
	fmt.Fprintf(s.notes, "Run %s (%s), thread %s\n", w.ID, w.Status, w.ThreadID)
	retries := 0
	for {
		if pendingID != "" {
			if err := s.decide(w, pendingID); err != nil {
				return err
			}
		}
		before := w.cursor
		var err error
		pendingID, err = s.events(w)
		if err == nil {
			retries = 0
			if pendingID != "" {
				continue
			}
			return w.terminalError()
		}
		if w.cursor != before {
			retries = 0
		}
		if errors.Is(err, errAgentEvent) || !retryable(err) || retries >= 2 {
			return fmt.Errorf("watch run %s after event %d: %w", w.ID, w.cursor, err)
		}
		fmt.Fprintf(s.notes, "Reconnecting to run %s after event %d…\n", w.ID, w.cursor)
		if retries > 0 {
			time.Sleep(backoff(retries - 1))
		}
		retries++
	}
}

func (s *agentSession) start(w *agentWatch, prompt string) error {
	*w = agentWatch{agentRun: agentRun{ThreadID: w.ThreadID}}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return fmt.Errorf("generate agent run ID: %w", err)
	}
	w.ID = "run_" + hex.EncodeToString(nonce[:])
	body := map[string]string{"prompt": prompt, "run_id": w.ID}
	if w.ThreadID != "" {
		body["thread_id"] = w.ThreadID
	}
	if l := s.target; l != nil {
		body["project_id"], body["environment_id"] = l.ProjectID, l.EnvironmentID
		if l.ServiceID != "" {
			body["service_id"] = l.ServiceID
		}
	}
	if err := w.request(s.c, "POST", "/ai/runs", body); err != nil {
		if s.c.URL == "" || !checkRunAfterCommandError(err) {
			return err
		}
		// The create may have committed. Only the ID sent with this prompt can identify it.
		if readErr := w.request(s.c, "GET", w.path(), nil); readErr != nil {
			fmt.Fprintf(s.notes, "Check this run with aven agent --run-id %s\n", w.ID)
			return errors.Join(err, fmt.Errorf("look up run %s: %w", w.ID, readErr))
		}
	}
	return s.follow(w, "")
}

func (s *agentSession) resumeThread(w *agentWatch, o *agentOpts) error {
	var thread struct {
		ID       string `json:"id"`
		Messages []struct {
			Role     string `json:"role"`
			Content  string `json:"content"`
			Tool     string `json:"tool"`
			IsError  bool   `json:"is_error"`
			Declined bool   `json:"declined"`
		} `json:"messages"`
		ActiveRunID     string        `json:"active_run_id"`
		ActiveRunCursor int64         `json:"active_run_cursor"`
		PendingAction   *agentPending `json:"pending_action"`
		LatestRun       *agentRun     `json:"latest_run"`
	}
	if err := s.c.call("GET", "/ai/threads/"+url.PathEscape(w.ThreadID), nil, &thread); err != nil {
		return err
	}
	if thread.ID != w.ThreadID || thread.ActiveRunCursor < 0 {
		return errors.New("invalid agent thread snapshot")
	}
	if o.prompt == "" || thread.ActiveRunID != "" {
		for _, m := range thread.Messages[max(0, len(thread.Messages)-10):] {
			w.lastMessage = ""
			switch m.Role {
			case "user":
				fmt.Fprintf(s.out, "> You: %s\n", m.Content)
			case "assistant":
				fmt.Fprintf(s.out, "Aven Agent: %s\n", m.Content)
				w.lastMessage = m.Content
			case "tool":
				printAgentTool(s.out, m.Tool, m.IsError, m.Declined)
			}
		}
	}
	if thread.ActiveRunID == "" && (o.prompt != "" || thread.LatestRun == nil) {
		return nil
	}
	// The thread snapshot gives names and outcomes, but only the journal has
	// call IDs and raw results. Keep the known tools of the most recent turn.
	for _, m := range thread.Messages {
		switch m.Role {
		case "user":
			w.tools = w.tools[:0]
		case "tool":
			w.tools = append(w.tools, agentToolCall{ToolName: m.Tool, IsError: m.IsError, Declined: m.Declined})
		}
	}
	if thread.ActiveRunID == "" {
		if err := w.update(*thread.LatestRun); err != nil {
			return err
		}
		err := w.terminalError()
		if o.json {
			return err
		}
		if err != nil {
			fmt.Fprintf(s.notes, "Run %s: %v\n", w.ID, err)
		} else if w.Response != "" && w.Response != w.lastMessage {
			fmt.Fprintln(s.out, w.Response)
		}
		return nil
	}
	w.ID, w.cursor, w.Status = thread.ActiveRunID, thread.ActiveRunCursor, "running"
	p := thread.PendingAction
	if p == nil && thread.LatestRun != nil && thread.LatestRun.ID == w.ID && thread.LatestRun.Status == "requires_action" {
		p = thread.LatestRun.PendingAction
	}
	var pendingID string
	if p != nil {
		pendingID, w.Status = p.CallID, "requires_action"
		if pendingID == "" {
			return errors.New("missing call_id on pending thread action")
		}
	}
	return s.follow(w, pendingID)
}

func (s *agentSession) converse(o *agentOpts, w *agentWatch) error {
	if o.runID != "" {
		if o.cancel {
			if err := w.request(s.c, "POST", w.path()+"/cancel", struct{}{}); err != nil {
				if !checkRunAfterCommandError(err) {
					return err
				}
				if readErr := w.request(s.c, "GET", w.path(), nil); readErr != nil {
					return errors.Join(err, readErr)
				}
				if w.Status != "cancelled" {
					return err
				}
			}
			if w.Status == "failed" {
				return w.terminalError()
			}
			fmt.Fprintf(s.out, "Run %s: %s\n", w.ID, w.Status)
			return nil
		}
		if err := w.request(s.c, "GET", w.path(), nil); err != nil {
			return err
		}
		return s.follow(w, "")
	}
	if o.threadID != "" {
		if err := s.resumeThread(w, o); err != nil {
			return err
		}
		if o.json && o.prompt == "" {
			if w.ID == "" {
				return errors.New("thread has no run; supply a prompt to start one")
			}
			return nil
		}
	}
	if o.prompt != "" {
		return s.start(w, o.prompt)
	}
	fmt.Fprintln(s.out, "Aven Agent (type 'exit' or Ctrl+C to quit)")
	for {
		fmt.Fprint(s.out, "\n> You: ")
		line, err := s.in.ReadString('\n')
		prompt := strings.TrimSpace(line)
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		if prompt == "exit" || prompt == "quit" || (err != nil && prompt == "") {
			fmt.Fprintln(s.out)
			return nil
		}
		if prompt != "" {
			if err := s.start(w, prompt); err != nil {
				return err
			}
		}
	}
}

func (s agentSession) run(o *agentOpts) error {
	w := agentWatch{agentRun: agentRun{ID: o.runID, ThreadID: o.threadID}}
	stdout := s.out
	if o.json {
		s.out = io.Discard
	}
	err := s.converse(o, &w)
	if o.json {
		if w.tools == nil {
			w.tools = []agentToolCall{}
		}
		result := map[string]any{"runId": w.ID, "threadId": w.ThreadID, "status": w.Status, "response": w.Response, "toolCalls": w.tools}
		if err != nil {
			result["error"] = err.Error()
		}
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if encodeErr := enc.Encode(result); encodeErr != nil {
			return encodeErr
		}
	}
	return err
}

func cmdAgent(c *config, args []string) {
	o, err := parseAgentFlags(args)
	if err != nil {
		die("%v", err)
	}
	var target *link
	if o.runID == "" {
		if c.linkedOpt() != nil {
			target = (&targetFlags{svc: &o.svc, env: &o.env}).resolve(c)
		} else if o.svc != "" || o.env != "" {
			die("this directory is not linked (run: aven link) — -s/-e need a linked project")
		}
	}
	if o.list {
		path := "/ai/threads"
		if target != nil && target.ProjectID != "" {
			path += "?project_id=" + url.QueryEscape(target.ProjectID)
		}
		var threads []agentThreadInfo
		if err := c.call("GET", path, nil, &threads); err != nil {
			die("%v", err)
		}
		if o.json {
			printJSON(threads)
			return
		}
		if len(threads) == 0 {
			fmt.Println("no agent threads")
			return
		}
		tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "ID\tUPDATED\tTITLE")
		for _, t := range threads {
			fmt.Fprintf(tw, "%s\t%s\t%s\n", t.ID, ago(t.UpdatedAt), firstLine(t.Title))
		}
		tw.Flush()
		return
	}
	s := agentSession{c: c, target: target, in: stdinReader, out: os.Stdout, notes: os.Stderr, canPrompt: interactive(), yes: o.yes}
	if err := s.run(o); err != nil {
		if o.json {
			os.Exit(exitError)
		}
		die("%v", err)
	}
}
