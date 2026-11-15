package task_test

import (
	"errors"
	"testing"
	"time"

	"github.com/relaya/relaya/src/backend/domain/identity"
	"github.com/relaya/relaya/src/backend/domain/task"
)

func TestTaskTransitionMaintainsRevisionAndTimestamps(t *testing.T) {
	now := time.Date(2026, time.August, 24, 12, 0, 0, 0, time.UTC)
	value := task.New(
		identity.NewTaskID(),
		"trace_test",
		identity.NewPersonID(),
		identity.NewDeviceID(),
		identity.NewPersonID(),
		identity.NewDeviceID(),
		nil,
		nil,
		"Review changes",
		"Review the implementation",
		"A concise report",
		task.ExecutionSpec{Profile: "default", TimeoutSeconds: 60},
		identity.NewBundleID(),
		now,
	)

	if value.Status != task.StatusQueued || value.Revision != 1 {
		t.Fatalf("new task = (%s, revision %d), want queued/revision 1", value.Status, value.Revision)
	}

	transitions := []task.Status{task.StatusPendingAcceptance, task.StatusAccepted, task.StatusStarting, task.StatusRunning, task.StatusCompleted}
	for expectedRevision, next := range transitions {
		nextTime := now.Add(time.Duration(expectedRevision+1) * time.Minute)
		if err := value.Transition(next, nextTime); err != nil {
			t.Fatalf("transition to %s: %v", next, err)
		}
		if value.Status != next || value.Revision != uint64(expectedRevision+2) {
			t.Fatalf("after %s = status %s/revision %d", next, value.Status, value.Revision)
		}
	}
	if value.AcceptedAt == nil || value.StartedAt == nil || value.CompletedAt == nil {
		t.Fatal("lifecycle timestamps were not recorded")
	}

	if err := value.Transition(task.StatusRunning, now); !errors.Is(err, task.ErrInvalidTransition) {
		t.Fatalf("completed to running error = %v, want ErrInvalidTransition", err)
	}
}

func TestTaskAssignValidatesExecutionMode(t *testing.T) {
	now := time.Date(2026, time.August, 24, 12, 0, 0, 0, time.UTC)
	value := &task.Task{}
	if err := value.Assign(task.AssignmentMode("unknown"), nil, identity.NewAttemptID(), now); !errors.Is(err, task.ErrInvalidAssignment) {
		t.Fatalf("unknown mode error = %v, want ErrInvalidAssignment", err)
	}
	if err := value.Assign(task.AssignmentAgent, nil, identity.NewAttemptID(), now); !errors.Is(err, task.ErrInvalidAssignment) {
		t.Fatalf("agent without endpoint error = %v, want ErrInvalidAssignment", err)
	}
	if err := value.Assign(task.AssignmentHuman, nil, identity.NewAttemptID(), now); err != nil {
		t.Fatalf("human assignment: %v", err)
	}
	if value.Revision != 1 || !value.UpdatedAt.Equal(now.UTC()) {
		t.Fatalf("assigned task = revision %d/updated_at %s, want revision 1/%s", value.Revision, value.UpdatedAt, now.UTC())
	}
}
