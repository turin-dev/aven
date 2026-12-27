package agentrun

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/turin-dev/aven/internal/agentchat"
	"github.com/turin-dev/aven/internal/redact"
)

type fixedTool struct {
	result any
	err    error
	write  bool
}

func (f fixedTool) NeedsApproval(string) bool { return f.write }
func (f fixedTool) Prepare(context.Context, agentchat.ToolCall) (string, error) {
	return "", errors.New("unexpected approval")
}
func (f fixedTool) Execute(context.Context, agentchat.ToolCall) (any, error) { return f.result, f.err }

// runOnce lets the model call one tool and then answer. It returns the transcript sent
// with each model request and every saved state.
func runOnce(t *testing.T, tool fixedTool, load func(context.Context, *agentchat.ToolCall) (*redact.Redactor, error), history []agentchat.Message) (sent [][]agentchat.Message, saved []State, err error) {
	t.Helper()
	r := Runner{Tools: tool, Redact: load,
		Complete: func(_ context.Context, m []agentchat.Message) (agentchat.Message, error) {
			sent = append(sent, m)
			if len(sent) == 1 {
				return agentchat.Message{Role: "assistant", ToolCalls: []agentchat.ToolCall{{ID: "c1", Type: "function", Function: agentchat.Function{Name: "get_logs", Arguments: "{}"}}}}, nil
			}
			return agentchat.Message{Role: "assistant", Content: "done"}, nil
		},
		Save: func(s State, _ ...Event) error { saved = append(saved, s); return nil },
	}
	err = r.Advance(t.Context(), State{Status: Running, Messages: history}, nil)
	return sent, saved, err
}

func known(values ...string) func(context.Context, *agentchat.ToolCall) (*redact.Redactor, error) {
	return func(context.Context, *agentchat.ToolCall) (*redact.Redactor, error) {
		r := redact.New()
		for _, v := range values {
			r.AddSecret(v)
		}
		return r, nil
	}
}

func TestToolResultsAreRedactedBeforeSaveAndTruncation(t *testing.T) {
	const secret = "zebra-battery-42"
	// The secret straddles the 24,000 byte limit. Truncating first would leave its first half.
	prefix := strings.Repeat("x", 24000-len(`{"log":"`)-len(secret)/2)
	for name, tool := range map[string]fixedTool{
		"result":  {result: map[string]string{"log": "connect with " + secret}},
		"cut":     {result: map[string]string{"log": prefix + secret + strings.Repeat("y", 100)}},
		"error":   {err: errors.New("dial postgres://app:" + secret + "@db: refused, tried " + secret)},
		"pattern": {result: map[string]string{"log": "password=" + "unknown-pass-9"}},
	} {
		t.Run(name, func(t *testing.T) {
			sent, saved, err := runOnce(t, tool, known(secret), []agentchat.Message{{Role: "user", Content: "hi"}})
			if err != nil || len(sent) != 2 {
				t.Fatalf("err=%v, %d requests", err, len(sent))
			}
			b, _ := json.Marshal([]any{sent, saved})
			for _, leak := range []string{secret, "zebra", "unknown-pass"} {
				if strings.Contains(string(b), leak) {
					t.Fatalf("%q reached the model or the thread", leak)
				}
			}
			if last := sent[1][len(sent[1])-1]; last.Role != "tool" || last.ToolCallID != "c1" {
				t.Fatalf("tool result lost: %+v", last)
			}
		})
	}
}

func TestHistoryIsRedactedBeforeReplay(t *testing.T) {
	const secret = "zebra-battery-42"
	history := []agentchat.Message{
		{Role: "system", Content: "Current project: shop"},
		{Role: "user", Content: "why does " + secret + " fail?"},
		{Role: "assistant", Content: "Checking " + secret, ToolCalls: []agentchat.ToolCall{{ID: "old", Type: "function", Function: agentchat.Function{Name: "set_variables", Arguments: `{"set":{"A":"zebra-battery-42"}}`}}}},
		{Role: "tool", ToolCallID: "old", Content: `{"truncated":true,"preview":"{\"msg\":\"zebra-battery-42\"},{\"msg\":\"zebra-bat"}`},
		{Role: "user", Content: "again"},
	}
	sent, saved, err := runOnce(t, fixedTool{result: "ok"}, known(secret), history)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal([]any{sent, saved})
	if strings.Contains(string(b), "zebra") {
		t.Fatalf("old transcript leaked: %s", b)
	}
	first := sent[0]
	if len(first) != len(history) || first[2].ToolCalls[0].ID != "old" || first[3].ToolCallID != "old" || !json.Valid([]byte(first[2].ToolCalls[0].Function.Arguments)) {
		t.Fatalf("transcript shape changed: %+v", first)
	}
	if !strings.Contains(history[1].Content, secret) || !strings.Contains(history[2].ToolCalls[0].Function.Arguments, secret) {
		t.Fatal("the caller's transcript was modified in place")
	}
}

func TestNothingIsSentWhenSecretsCannotBeLoaded(t *testing.T) {
	down := errors.New("database is locked")
	fail := func(context.Context, *agentchat.ToolCall) (*redact.Redactor, error) { return nil, down }
	sent, _, err := runOnce(t, fixedTool{result: "ok"}, fail, []agentchat.Message{{Role: "user", Content: "hi"}})
	if !errors.Is(err, down) || len(sent) != 0 {
		t.Fatalf("err=%v, sent %d requests", err, len(sent))
	}

	// An approved action already took effect. Record that it finished, without its output.
	for name, tool := range map[string]fixedTool{
		"finished": {write: true, result: map[string]string{"note": "raw-secret-output"}},
		"failed":   {write: true, err: errors.New("raw-secret-output")},
	} {
		t.Run(name, func(t *testing.T) {
			var saved []State
			var events []Event
			r := Runner{Tools: tool, Redact: fail,
				Complete: func(context.Context, []agentchat.Message) (agentchat.Message, error) {
					t.Error("model was called")
					return agentchat.Message{}, nil
				},
				Save: func(s State, e ...Event) error { saved, events = append(saved, s), append(events, e...); return nil },
			}
			yes := true
			err := r.Advance(t.Context(), State{Status: Running, Pending: &Pending{Call: agentchat.ToolCall{ID: "w"}}}, &yes)
			b, _ := json.Marshal([]any{saved, events})
			if !errors.Is(err, down) || len(saved) != 1 || strings.Contains(string(b), "raw-secret") || !strings.Contains(string(b), "withheld") {
				t.Fatalf("err=%v saved=%s", err, b)
			}
			if got := events[0].Data.(ToolResult); got.IsError != (tool.err != nil) {
				t.Fatalf("outcome = %+v", got)
			}
		})
	}
}
