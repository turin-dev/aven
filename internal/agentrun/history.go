// Package agentrun drives an Aven assistant run independently of its HTTP clients.
package agentrun

import (
	"encoding/json"

	"github.com/turin-dev/aven/internal/agentchat"
)

const MaxMessages = 80

// Window retains whole user turns. The current turn is kept together even for a
// conversation imported from a previous version with a larger batch of calls.
func Window(messages []agentchat.Message) []agentchat.Message {
	if len(messages) <= MaxMessages {
		return messages
	}
	start := len(messages)
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role != "user" {
			continue
		}
		if start < len(messages) && len(messages)-i+1 > MaxMessages {
			break
		}
		start = i
	}
	out := make([]agentchat.Message, 0, len(messages)-start+1)
	if messages[0].Role == "system" {
		out = append(out, messages[0])
	}
	return append(out, messages[start:]...)
}

// Begin builds a fresh provider turn from the recorded history. A stopped run or an
// older server can leave half a tool batch. Retain exactly the calls that have a
// recorded result, so the next prompt never submits an orphan tool message.
func Begin(history []agentchat.Message, system, prompt string) []agentchat.Message {
	out := appendRecorded([]agentchat.Message{{Role: "system", Content: system}}, history)
	return Window(append(out, agentchat.Message{Role: "user", Content: prompt}))
}

// ImportPending reconstructs the unfinished part of a pre-run conversation. The
// previous history window could cut away the assistant that announced the calls.
func ImportPending(history []agentchat.Message, p Pending) ([]agentchat.Message, int) {
	var out []agentchat.Message
	if len(history) > 0 && history[0].Role == "system" {
		out = append(out, history[0])
	}
	out = appendRecorded(out, history)
	calls := append([]agentchat.ToolCall{p.Call}, p.Remaining...)
	out = append(out, agentchat.Message{Role: "assistant", ToolCalls: calls})
	rounds := 0
	for i := len(history) - 1; i >= 0 && history[i].Role != "user"; i-- {
		if history[i].Role == "assistant" {
			rounds++
		}
	}
	return out, max(1, rounds)
}

func appendRecorded(out, history []agentchat.Message) []agentchat.Message {
	for i := 0; i < len(history); i++ {
		m := history[i]
		switch m.Role {
		case "user":
			out = append(out, m)
		case "assistant":
			if len(m.ToolCalls) == 0 {
				out = append(out, m)
				continue
			}
			results := make(map[string]agentchat.Message)
			for i+1 < len(history) && history[i+1].Role == "tool" {
				i++
				results[history[i].ToolCallID] = history[i]
			}
			var recorded []agentchat.ToolCall
			for _, call := range m.ToolCalls {
				if _, ok := results[call.ID]; ok {
					recorded = append(recorded, call)
				}
			}
			m.ToolCalls = recorded
			if m.Content != "" || len(m.ToolCalls) > 0 {
				out = append(out, m)
			}
			for _, c := range m.ToolCalls {
				out = append(out, results[c.ID])
			}
		}
	}
	return out
}

type VisibleMessage struct {
	Role     string `json:"role"`
	Content  string `json:"content,omitempty"`
	Tool     string `json:"tool,omitempty"`
	IsError  bool   `json:"is_error,omitempty"`
	Declined bool   `json:"declined,omitempty"`
}

// A proposed tool appears in the transcript only after its result has been saved.
func Visible(messages []agentchat.Message) []VisibleMessage {
	out := make([]VisibleMessage, 0, len(messages))
	names := map[string]string{}
	for _, m := range messages {
		switch m.Role {
		case "user", "assistant":
			clear(names)
			if m.Content != "" {
				out = append(out, VisibleMessage{Role: m.Role, Content: m.Content})
			}
			for _, call := range m.ToolCalls {
				names[call.ID] = call.Function.Name
			}
		case "tool":
			name, ok := names[m.ToolCallID]
			if !ok {
				continue
			}
			var outcome struct {
				Error  string
				Status string
			}
			_ = json.Unmarshal([]byte(m.Content), &outcome)
			out = append(out, VisibleMessage{Role: "tool", Tool: name, IsError: outcome.Error != "", Declined: outcome.Status == "declined"})
			delete(names, m.ToolCallID)
		}
	}
	return out
}
