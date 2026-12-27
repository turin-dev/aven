package agentrun

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/turin-dev/aven/internal/agentchat"
	"github.com/turin-dev/aven/internal/redact"
)

const (
	Running        = "running"
	RequiresAction = "requires_action"
	Completed      = "completed"
	Failed         = "failed"
	Cancelled      = "cancelled"
	MaxRounds      = 8
	maxBatch       = 8
)

type Pending struct {
	Call      agentchat.ToolCall   `json:"call"`
	Remaining []agentchat.ToolCall `json:"remaining,omitempty"`
	Summary   string               `json:"summary"`
}

type Approval struct {
	CallID    string `json:"call_id"`
	Name      string `json:"name"`
	Arguments any    `json:"arguments"`
	Summary   string `json:"summary"`
}

func arguments(call agentchat.ToolCall) map[string]any {
	var args map[string]any
	if err := json.Unmarshal([]byte(call.Function.Arguments), &args); err != nil || args == nil {
		return map[string]any{}
	}
	return args
}

func (p Pending) Approval() Approval {
	return Approval{CallID: p.Call.ID, Name: p.Call.Function.Name, Arguments: arguments(p.Call), Summary: p.Summary}
}

type ToolResult struct {
	CallID    string `json:"call_id"`
	Name      string `json:"name"`
	Arguments any    `json:"arguments"`
	Result    any    `json:"result,omitempty"`
	IsError   bool   `json:"is_error"`
	Declined  bool   `json:"declined,omitempty"`
}

// Each checkpoint commits the provider transcript, run state and all associated
// public events together before the runner starts another step.
type State struct {
	Messages []agentchat.Message
	Round    int
	Status   string
	Pending  *Pending
	Response string
}

type Event struct {
	Kind string
	Data any
}

type Tools interface {
	NeedsApproval(name string) bool
	Prepare(context.Context, agentchat.ToolCall) (string, error)
	Execute(context.Context, agentchat.ToolCall) (any, error)
}

type Runner struct {
	Complete func(context.Context, []agentchat.Message) (agentchat.Message, error)
	Tools    Tools
	Save     func(State, ...Event) error
	// Redact loads the secrets to mask. It is called for each tool result (with its call)
	// and before each model request (with nil). A failure stops the request.
	Redact func(context.Context, *agentchat.ToolCall) (*redact.Redactor, error)
}

// Advance starts a run or resumes its single claimed decision. The model budget is
// carried in the checkpoint across all approvals in the same user turn.
func (r Runner) Advance(ctx context.Context, s State, decision *bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var calls []agentchat.ToolCall
	if decision != nil {
		p := s.Pending
		if p == nil || !r.Tools.NeedsApproval(p.Call.Function.Name) {
			return errors.New("invalid pending action")
		}
		s.Pending = nil
		result := any(map[string]string{"status": "declined", "message": "The user declined this action. Do not retry it unless asked."})
		var err error
		if *decision {
			// Once dispatched, allow the action to finish and publish its actual outcome even on cancel.
			actionCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Minute)
			result, err = r.Tools.Execute(actionCtx, p.Call)
			cancel()
		}
		if err := r.record(ctx, &s, p.Call, result, err, !*decision, true); err != nil {
			return err
		}
		calls = p.Remaining
	}
	for {
		for i, call := range calls {
			if err := ctx.Err(); err != nil {
				return err
			}
			if r.Tools.NeedsApproval(call.Function.Name) {
				summary, err := r.Tools.Prepare(ctx, call)
				if err == nil {
					s.Pending = &Pending{Call: call, Remaining: calls[i+1:], Summary: summary}
					s.Status = RequiresAction
					return r.Save(s, Event{"confirmation_required", s.Pending.Approval()})
				}
				if err := r.record(ctx, &s, call, nil, err, false, false); err != nil {
					return err
				}
				continue
			}
			result, err := r.Tools.Execute(ctx, call)
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err := r.record(ctx, &s, call, result, err, false, false); err != nil {
				return err
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if s.Round >= MaxRounds {
			return fmt.Errorf("agent reached the limit of %d model rounds for this run", MaxRounds)
		}
		red, err := r.redactor(ctx, nil)
		if err != nil {
			return fmt.Errorf("agent redaction: %w", err)
		}
		// The next checkpoint saves exactly what was sent.
		s.Messages = RedactMessages(red, Window(s.Messages))
		reply, err := r.Complete(ctx, s.Messages)
		if err != nil {
			return fmt.Errorf("agent model: %w", err)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := validateBatch(s.Messages, reply.ToolCalls); err != nil {
			return err
		}
		s.Round++
		s.Messages = append(s.Messages, reply)
		var events []Event
		if reply.Content != "" {
			events = append(events, Event{"message", map[string]string{"text": reply.Content}})
		}
		calls = reply.ToolCalls
		if len(calls) == 0 {
			if strings.TrimSpace(reply.Content) == "" {
				return errors.New("agent model returned an empty answer")
			}
			s.Status, s.Response = Completed, reply.Content
			return r.Save(s, append(events, Event{"done", map[string]string{"response": reply.Content}})...)
		}
		if err := r.Save(s, events...); err != nil {
			return err
		}
	}
}

// Provider call IDs are also single-use approval IDs within a run. Reject a
// repeated ID before dispatching any part of the batch, including read tools.
func validateBatch(messages []agentchat.Message, calls []agentchat.ToolCall) error {
	if len(calls) == 0 {
		return nil
	}
	if len(calls) > maxBatch {
		return fmt.Errorf("agent requested more than %d tools in one round", maxBatch)
	}
	used := map[string]bool{}
	for i := len(messages) - 1; i >= 0 && messages[i].Role != "user"; i-- {
		for _, c := range messages[i].ToolCalls {
			used[c.ID] = true
		}
	}
	for _, c := range calls {
		if c.ID == "" || used[c.ID] {
			return errors.New("agent model returned a missing or repeated tool call ID")
		}
		used[c.ID] = true
	}
	return nil
}

func (r Runner) record(ctx context.Context, s *State, call agentchat.ToolCall, result any, toolErr error, declined, showResult bool) error {
	if toolErr != nil {
		result = map[string]string{"error": toolErr.Error()}
	}
	// Redact before truncating. A secret cut in half would no longer be recognized.
	result, b, err := r.redactResult(ctx, call, result, toolErr != nil)
	if err != nil {
		return err
	}
	const maxResult = 24000
	if len(b) > maxResult {
		end := maxResult
		for !utf8.RuneStart(b[end]) {
			end--
		}
		b, err = json.Marshal(map[string]any{"truncated": true, "preview": string(b[:end])})
		if err != nil {
			return err
		}
	}
	s.Messages = append(s.Messages, agentchat.Message{Role: "tool", ToolCallID: call.ID, Content: string(b)})
	event := ToolResult{CallID: call.ID, Name: call.Function.Name, Arguments: arguments(call), IsError: toolErr != nil, Declined: declined}
	if showResult {
		event.Result = result
	}
	return r.Save(*s, Event{"tool", event})
}
