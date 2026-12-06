package chatroom

import (
	"errors"
	"testing"
)

func TestRunRejectsCyclicOrDanglingDependencies(t *testing.T) {
	turns := []Turn{{ID: "a", AgentID: "author"}, {ID: "b", AgentID: "reviewer"}}
	for name, edges := range map[string][]TurnEdge{
		"cycle":           {{"a", "b"}, {"b", "a"}},
		"self":            {{"a", "a"}},
		"dangling parent": {{"c", "a"}},
		"dangling child":  {{"a", "c"}},
		"duplicate":       {{"a", "b"}, {"a", "b"}},
	} {
		t.Run(name, func(t *testing.T) {
			if err := (Run{Turns: turns, Edges: edges}).Validate(); !errors.Is(err, ErrInvalidArgument) {
				t.Fatalf("invalid graph accepted %v: %v", edges, err)
			}
		})
	}
	if err := (Run{Turns: turns, Edges: []TurnEdge{{"b", "a"}}}).Validate(); err != nil {
		t.Fatalf("valid graph rejected: %v", err)
	}
}

func TestDerivedRunStatusWithMixedBranches(t *testing.T) {
	for _, test := range []struct {
		name     string
		statuses []TurnStatus
		want     string
	}{
		{"empty", nil, "completed"},
		{"finished", []TurnStatus{TurnCompleted, TurnCompleted}, "completed"},
		{"still pending", []TurnStatus{TurnFailed, TurnPending}, "running"},
		{"still queued", []TurnStatus{TurnCancelled, TurnQueued}, "running"},
		{"running", []TurnStatus{TurnRunning, TurnSkipped}, "running"},
		{"failed", []TurnStatus{TurnCancelled, TurnFailed, TurnSkipped}, "failed"},
		{"cancelled", []TurnStatus{TurnCompleted, TurnSkipped, TurnCancelled}, "cancelled"},
	} {
		t.Run(test.name, func(t *testing.T) {
			var r Run
			for _, status := range test.statuses {
				r.Turns = append(r.Turns, Turn{Status: status})
			}
			if got := r.DerivedStatus(); got != test.want {
				t.Fatalf("status=%s, want %s", got, test.want)
			}
		})
	}
}
