package agentrun

import (
	"context"
	"errors"
	"testing"

	"github.com/turin-dev/aven/internal/agentchat"
)

func TestImportPendingPreservesCompletedToolsAndRepairsOldWindow(t *testing.T) {
	a := agentchat.ToolCall{ID: "a", Function: agentchat.Function{Name: "read"}}
	b := agentchat.ToolCall{ID: "b", Function: agentchat.Function{Name: "action"}}
	c := agentchat.ToolCall{ID: "c", Function: agentchat.Function{Name: "read"}}
	p := Pending{Call: b, Remaining: []agentchat.ToolCall{c}}
	history := []agentchat.Message{{Role: "system", Content: "context"}, {Role: "user", Content: "inspect and change"}, {Role: "assistant", ToolCalls: []agentchat.ToolCall{a, b, c}}, {Role: "tool", ToolCallID: "a", Content: "{}"}}
	got, round := ImportPending(history, p)
	if round != 1 || len(got) != 5 || len(got[2].ToolCalls) != 1 || got[2].ToolCalls[0].ID != "a" || got[3].ToolCallID != "a" || len(got[4].ToolCalls) != 2 || got[4].ToolCalls[0].ID != "b" {
		t.Fatalf("imported history = %+v, round %d", got, round)
	}
	got, round = ImportPending([]agentchat.Message{history[0], history[3]}, p)
	if round != 1 || len(got) != 2 || got[0].Role != "system" || len(got[1].ToolCalls) != 2 || got[1].ToolCalls[1].ID != "c" {
		t.Fatalf("imported cut history = %+v, round %d", got, round)
	}
}

type cancellingTool struct{ cancel context.CancelFunc }

func (c cancellingTool) NeedsApproval(string) bool { return true }
func (c cancellingTool) Prepare(context.Context, agentchat.ToolCall) (string, error) {
	panic("unexpected second approval")
}
func (c cancellingTool) Execute(ctx context.Context, _ agentchat.ToolCall) (any, error) {
	// Stop arrives after dispatch but before the tool reports the effect.
	c.cancel()
	return map[string]string{"status": "updated"}, ctx.Err()
}

func TestCancelRecordsInFlightActionBeforeStopping(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var saved []Event
	runner := Runner{Tools: cancellingTool{cancel: cancel}, Save: func(_ State, events ...Event) error { saved = append(saved, events...); return nil }}
	call := agentchat.ToolCall{ID: "approved", Function: agentchat.Function{Name: "set_variables"}}
	p := Pending{Call: call, Remaining: []agentchat.ToolCall{{ID: "next"}}}
	yes := true
	err := runner.Advance(ctx, State{Status: Running, Pending: &p}, &yes)
	if !errors.Is(err, context.Canceled) || len(saved) != 1 || saved[0].Kind != "tool" {
		t.Fatalf("err=%v events=%+v", err, saved)
	}
	result := saved[0].Data.(ToolResult)
	if result.CallID != "approved" || result.IsError || result.Declined || result.Result.(map[string]string)["status"] != "updated" {
		t.Fatalf("outcome=%+v", result)
	}
}
