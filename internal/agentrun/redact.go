package agentrun

import (
	"context"
	"encoding/json"
	"time"

	"github.com/turin-dev/aven/internal/agentchat"
	"github.com/turin-dev/aven/internal/redact"
)

// Without a source of known values, results are still checked for secret patterns.
func (r Runner) redactor(ctx context.Context, call *agentchat.ToolCall) (*redact.Redactor, error) {
	if r.Redact == nil {
		return redact.New(), nil
	}
	return r.Redact(ctx, call)
}

// redactResult encodes a tool result without its secrets. The outcome of a dispatched
// action must be recorded even after a cancel, or if the secrets cannot be loaded. The
// content is withheld in that case.
func (r Runner) redactResult(ctx context.Context, call agentchat.ToolCall, result any, failed bool) (any, []byte, error) {
	raw, err := json.Marshal(result)
	if err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	red, err := r.redactor(ctx, &call)
	if err != nil {
		withheld := map[string]string{"status": "withheld", "message": "The tool finished. Its output was withheld because Aven could not load the secrets to redact."}
		if failed {
			withheld = map[string]string{"error": "The tool failed. The details were withheld because Aven could not load the secrets to redact."}
		}
		raw, err = json.Marshal(withheld)
		return withheld, raw, err
	}
	clean := red.JSON(raw)
	if string(clean) != string(raw) {
		result = json.RawMessage(clean)
	}
	return result, clean, nil
}

// RedactMessages returns the transcript as it may be sent to the model. It covers prompts,
// context, tool arguments and results saved before redaction existed. Call IDs and tool
// names are left alone, since the provider matches results by them.
func RedactMessages(red *redact.Redactor, messages []agentchat.Message) []agentchat.Message {
	out := make([]agentchat.Message, len(messages))
	for i, m := range messages {
		if m.Role == "tool" {
			m.Content = string(red.JSON([]byte(m.Content)))
		} else {
			m.Content = red.Text(m.Content)
		}
		if len(m.ToolCalls) > 0 {
			calls := make([]agentchat.ToolCall, len(m.ToolCalls))
			for j, call := range m.ToolCalls {
				call.Function.Arguments = string(red.JSON([]byte(call.Function.Arguments)))
				calls[j] = call
			}
			m.ToolCalls = calls
		}
		out[i] = m
	}
	return out
}
