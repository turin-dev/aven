// Package agentchat implements the OpenAI-compatible streaming chat client used by Aven Agent.
package agentchat

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode"
)

type Function struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type ToolCall struct {
	ID       string   `json:"id"`
	Type     string   `json:"type"`
	Function Function `json:"function"`
}

type Message struct {
	Role       string     `json:"role"`
	Content    string     `json:"content,omitempty"`
	Name       string     `json:"name,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
}

type Tool struct {
	Type     string       `json:"type"`
	Function ToolFunction `json:"function"`
}

type ToolFunction struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
}

type Client struct {
	BaseURL string
	APIKey  string
	Model   string
	HTTP    *http.Client
}

// Complete returns one assistant turn. The delta callback receives text as it arrives,
// but the message and its tool calls are available only after a successful completion.
func (c *Client) Complete(ctx context.Context, messages []Message, tools []Tool, delta func(string)) (Message, error) {
	base := strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")
	if base == "" || c.Model == "" {
		return Message{}, errors.New("agent model endpoint and model are required")
	}
	if !strings.HasSuffix(base, "/chat/completions") {
		base += "/chat/completions"
	}
	body := struct {
		Model             string    `json:"model"`
		Messages          []Message `json:"messages"`
		Tools             []Tool    `json:"tools,omitempty"`
		Stream            bool      `json:"stream"`
		ParallelToolCalls bool      `json:"parallel_tool_calls"`
	}{c.Model, messages, tools, true, false}
	b, err := json.Marshal(body)
	if err != nil {
		return Message{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base, bytes.NewReader(b))
	if err != nil {
		return Message{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	if c.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.APIKey)
	}
	httpClient := c.HTTP
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 3 * time.Minute}
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return Message{}, fmt.Errorf("agent model request: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 16*1024))
		return Message{}, providerError(resp.Status, resp.StatusCode, msg)
	}
	// Some OpenAI-compatible servers ignore stream:true and answer with one JSON completion.
	if ct := resp.Header.Get("Content-Type"); strings.HasPrefix(strings.ToLower(strings.TrimSpace(ct)), "application/json") {
		return readCompletion(resp.Body)
	}
	return readStream(resp.Body, delta)
}

// MaxResponseBytes bounds one model response (stream or JSON). A runaway or hostile endpoint cannot make the server
// buffer an unbounded reply.
const MaxResponseBytes = 8 << 20

type toolCallDelta struct {
	Index    *int     `json:"index"`
	ID       *string  `json:"id"`
	Type     *string  `json:"type"`
	Function Function `json:"function"`
}

type streamedCall struct {
	index     int
	id        string
	name      strings.Builder
	arguments strings.Builder
}

// Keep the first-seen order independently of the indices, which some providers reuse.
type toolCalls struct {
	order   []*streamedCall
	byIndex map[int]*streamedCall // nil when a single delta announced multiple calls at this index
	byID    map[string]*streamedCall
}

func validCallID(id string) bool {
	return id != "" && !strings.ContainsFunc(id, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) })
}

func (t *toolCalls) add(deltas []toolCallDelta) error {
	seen := make(map[*streamedCall]bool, len(deltas))
	for _, d := range deltas {
		call, err := t.callFor(d)
		if err != nil {
			return err
		}
		if seen[call] {
			return errors.New("agent model returned ambiguous entries for one tool call in the same delta")
		}
		seen[call] = true
		call.name.WriteString(d.Function.Name)
		call.arguments.WriteString(d.Function.Arguments)
	}
	for call := range seen {
		if current := t.byIndex[call.index]; current != call && seen[current] {
			// These IDs appeared together. Only the ID can identify a later fragment.
			t.byIndex[call.index] = nil
		}
	}
	return nil
}

func (t *toolCalls) callFor(d toolCallDelta) (*streamedCall, error) {
	index := -1 // serial calls without an index
	if d.Index != nil {
		index = *d.Index
		if index < 0 {
			return nil, errors.New("agent model returned a negative tool call index")
		}
	} else if d.ID == nil {
		// An anonymous continuation can only belong to a single active index.
		if len(t.byIndex) > 1 {
			return nil, errors.New("agent model returned an ambiguous tool call fragment without an index or ID")
		}
		if len(t.order) > 0 {
			index = t.order[len(t.order)-1].index
		}
	}
	call, indexed := t.byIndex[index]
	shared := indexed && call == nil
	if shared && d.ID == nil {
		return nil, errors.New("agent model returned an ambiguous tool call fragment for a shared index")
	}
	if d.ID != nil {
		id := *d.ID
		if prior := t.byID[id]; prior != nil {
			// An argument continuation may repeat its ID. It cannot reopen a replaced
			// call, claim another index, or declare the named function a second time.
			active := t.byIndex[prior.index]
			if (active != nil && active != prior) || (d.Index != nil && index != prior.index) {
				return nil, errors.New("agent model returned a duplicate tool call ID at another index or after index reuse")
			}
			if prior.name.Len() > 0 && d.Function.Name != "" {
				return nil, errors.New("agent model redeclared a duplicate tool call ID")
			}
			return prior, nil
		}
		if call != nil && call.id != "" {
			call = nil // a fresh ID opens the next call at this index
		}
	}
	if call == nil {
		call = &streamedCall{index: index}
		t.order = append(t.order, call)
		if t.byIndex == nil {
			t.byIndex = make(map[int]*streamedCall)
			t.byID = make(map[string]*streamedCall)
		}
		if !shared {
			t.byIndex[index] = call
		}
	}
	if d.ID != nil {
		call.id = *d.ID
		t.byID[call.id] = call
	}
	return call, nil
}

func (t *toolCalls) result() []ToolCall {
	out := make([]ToolCall, 0, len(t.order))
	for _, c := range t.order {
		out = append(out, ToolCall{ID: c.id, Type: "function", Function: Function{Name: c.name.String(), Arguments: c.arguments.String()}})
	}
	return out
}

// streamError reads the error member of a chunk: {"error": {"message": ...}} or {"error": "..."}.
func streamError(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var obj struct {
		Message string `json:"message"`
		Type    string `json:"type"`
		Code    any    `json:"code"`
	}
	if json.Unmarshal(raw, &obj) == nil && obj.Message != "" {
		return obj.Message
	}
	return strings.TrimSpace(string(raw))
}

// providerError formats a non-2xx response. OpenAI-style JSON errors are reduced to their message, and common
// statuses get a hint about what to fix in the agent settings.
func providerError(status string, code int, body []byte) error {
	msg := strings.TrimSpace(string(body))
	var wrapped struct {
		Error   json.RawMessage `json:"error"`
		Message string          `json:"message"`
		Detail  string          `json:"detail"`
	}
	if json.Unmarshal(body, &wrapped) == nil {
		switch {
		case streamError(wrapped.Error) != "":
			msg = streamError(wrapped.Error)
		case wrapped.Message != "":
			msg = wrapped.Message
		case wrapped.Detail != "":
			msg = wrapped.Detail
		}
	}
	if len(msg) > 500 {
		msg = msg[:500] + "…"
	}
	hint := ""
	switch code {
	case http.StatusUnauthorized, http.StatusForbidden:
		hint = " (check the agent API key)"
	case http.StatusNotFound:
		hint = " (check the agent endpoint URL and model name)"
	case http.StatusTooManyRequests:
		hint = " (rate limited by the model provider; try again later)"
	}
	if msg == "" {
		return fmt.Errorf("agent model returned %s%s", status, hint)
	}
	return fmt.Errorf("agent model returned %s: %s%s", status, msg, hint)
}

func tooLarge() error {
	return fmt.Errorf("agent model response is larger than %d MiB", MaxResponseBytes>>20)
}

type providerMessage struct {
	Role         string          `json:"role"`
	Content      string          `json:"content"`
	ToolCalls    []toolCallDelta `json:"tool_calls"`
	FunctionCall json.RawMessage `json:"function_call"`
}

func (m *providerMessage) validate() error {
	if m.Role != "" && m.Role != "assistant" {
		return fmt.Errorf("agent model returned unexpected role %q", m.Role)
	}
	if len(m.FunctionCall) > 0 && string(m.FunctionCall) != "null" {
		return errors.New("agent model returned an unsupported legacy function_call")
	}
	for _, call := range m.ToolCalls {
		if call.ID != nil && !validCallID(*call.ID) {
			return errors.New("agent model returned an invalid tool call ID")
		}
		if call.Type != nil && *call.Type != "function" {
			return fmt.Errorf("agent model returned unsupported tool type %q", *call.Type)
		}
	}
	return nil
}

type providerChoice struct {
	Index        int              `json:"index"`
	FinishReason string           `json:"finish_reason"`
	Message      *providerMessage `json:"message"`
	Delta        *providerMessage `json:"delta"`
}

// A stream may carry a usage-only chunk with no choice.
func readChoice(data []byte) (*providerChoice, error) {
	var response struct {
		Error   json.RawMessage  `json:"error"`
		Choices []providerChoice `json:"choices"`
	}
	if err := json.Unmarshal(data, &response); err != nil {
		return nil, fmt.Errorf("invalid agent model response: %w", err)
	}
	if msg := streamError(response.Error); msg != "" {
		return nil, errors.New("agent model error: " + msg)
	}
	if response.Choices == nil {
		return nil, errors.New("agent model response has no choices")
	}
	switch len(response.Choices) {
	case 0:
		return nil, nil
	case 1:
		choice := &response.Choices[0]
		if choice.Index < 0 {
			return nil, errors.New("agent model returned a negative choice index")
		}
		return choice, nil
	default:
		return nil, errors.New("agent model returned multiple choices")
	}
}

func checkFinishReason(reason string, callCount int) error {
	switch reason {
	case "": // [DONE] alone or a complete JSON response
	case "stop":
		if callCount != 0 {
			return errors.New("agent model returned tool calls with finish_reason stop")
		}
	case "tool_calls":
		if callCount == 0 {
			return errors.New("agent model returned finish_reason tool_calls without any tool calls")
		}
	default:
		return fmt.Errorf("agent model did not complete the turn (finish_reason %q)", reason)
	}
	return nil
}

func readStream(body io.Reader, delta func(string)) (Message, error) {
	var content strings.Builder
	var calls toolCalls
	choiceIndex := -1
	finishReason := ""
	seenDone := false
	// Count the actual wire bytes, including CRLF and a final unterminated line.
	reply := &io.LimitedReader{R: body, N: MaxResponseBytes + 1}
	scanner := bufio.NewScanner(reply)
	scanner.Buffer(make([]byte, 4096), 1024*1024)
	for scanner.Scan() {
		if reply.N == 0 {
			return Message{}, tooLarge()
		}
		// SSE allows "data:" with or without a following space. Ignore other fields and comments.
		data, ok := strings.CutPrefix(scanner.Text(), "data:")
		data = strings.TrimSpace(data)
		if !ok || data == "" {
			continue
		}
		if data == "[DONE]" {
			seenDone = true
			break
		}
		choice, err := readChoice([]byte(data))
		if err != nil {
			return Message{}, err
		}
		if choice == nil {
			continue
		}
		if choiceIndex >= 0 && choice.Index != choiceIndex {
			return Message{}, errors.New("agent model streamed multiple choices")
		}
		choiceIndex = choice.Index
		if finishReason != "" {
			return Message{}, fmt.Errorf("agent model sent a choice after finish_reason %q", finishReason)
		}
		if choice.Message != nil || (choice.Delta == nil && choice.FinishReason == "") {
			return Message{}, errors.New("agent model stream expected a choice delta")
		}
		var piece string
		if d := choice.Delta; d != nil {
			if err := d.validate(); err != nil {
				return Message{}, err
			}
			if err := calls.add(d.ToolCalls); err != nil {
				return Message{}, err
			}
			piece = d.Content
		}
		finishReason = choice.FinishReason
		if err := checkFinishReason(finishReason, len(calls.order)); err != nil {
			return Message{}, err
		}
		if piece != "" {
			content.WriteString(piece)
			if delta != nil {
				delta(piece)
			}
		}
	}
	if err := scanner.Err(); err != nil {
		if errors.Is(err, bufio.ErrTooLong) {
			return Message{}, errors.New("agent model stream has a line longer than 1 MiB")
		}
		return Message{}, err
	}
	if !seenDone && finishReason == "" {
		return Message{}, errors.New("agent model stream ended before [DONE] or finish_reason")
	}
	if choiceIndex < 0 {
		return Message{}, errors.New("agent model stream has no choices")
	}
	return finish(content.String(), calls.result())
}

// readCompletion reads a non-streaming chat completion.
func readCompletion(body io.Reader) (Message, error) {
	b, err := io.ReadAll(io.LimitReader(body, MaxResponseBytes+1))
	if err != nil {
		return Message{}, err
	}
	if len(b) > MaxResponseBytes {
		return Message{}, tooLarge()
	}
	choice, err := readChoice(b)
	if err != nil {
		return Message{}, err
	}
	if choice == nil {
		return Message{}, errors.New("agent model response has no choices")
	}
	m := choice.Message
	if m == nil || choice.Delta != nil {
		return Message{}, errors.New("agent model response expected a choice message")
	}
	if err := m.validate(); err != nil {
		return Message{}, err
	}
	if err := checkFinishReason(choice.FinishReason, len(m.ToolCalls)); err != nil {
		return Message{}, err
	}
	// Each array entry is a whole call, even if two entries claim the same ID.
	calls := make([]ToolCall, 0, len(m.ToolCalls))
	for _, tc := range m.ToolCalls {
		if tc.ID == nil {
			return Message{}, errors.New("agent model returned a tool call without an ID")
		}
		calls = append(calls, ToolCall{ID: *tc.ID, Type: "function", Function: tc.Function})
	}
	return finish(m.Content, calls)
}

func finish(content string, calls []ToolCall) (Message, error) {
	result := Message{Role: "assistant", Content: content}
	if len(calls) == 0 {
		return result, nil
	}
	ids := make(map[string]bool, len(calls))
	for i := range calls {
		call := &calls[i]
		if call.ID == "" {
			return Message{}, errors.New("agent model returned a tool call without an ID")
		}
		if ids[call.ID] {
			return Message{}, errors.New("agent model returned a duplicate tool call ID")
		}
		ids[call.ID] = true
		if strings.TrimSpace(call.Function.Name) == "" {
			return Message{}, errors.New("agent model returned a tool call without a function name")
		}
		args := []byte(call.Function.Arguments)
		if !json.Valid(args) || bytes.TrimSpace(args)[0] != '{' {
			return Message{}, errors.New("agent model tool arguments must be a complete JSON object")
		}
	}
	result.ToolCalls = calls
	if strings.TrimSpace(content) == "" {
		result.Content = ""
	}
	return result, nil
}
