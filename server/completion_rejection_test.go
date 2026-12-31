package server

import (
	"errors"
	"strings"
	"testing"

	"github.com/Autumn-27/artex/db"
)

func TestRecordCompletionRejectionQueuesPlannerReplan(t *testing.T) {
	e := NewEngine(nil)
	task := &Task{ID: "42", notify: make(chan struct{}, 1)}
	err := &db.CompletionRejectedError{
		GoalsMet: true,
		Work: []db.CompletionWork{{
			IntentID: 7, State: "stopped", Summary: "restart remnant",
		}},
	}
	detail, queued := e.recordCompletionRejection(task, err)
	if !queued {
		t.Fatal("structured completion rejection was not queued for replan")
	}
	if !strings.Contains(detail, "intent #7 [stopped]") || !strings.Contains(detail, "list_remaining_work") {
		t.Fatalf("replan detail is not actionable: %s", detail)
	}
	stored, ok := e.completionReplan.Load(task.ID)
	if !ok || stored != detail {
		t.Fatalf("completionReplan=%v ok=%v want %q", stored, ok, detail)
	}
}

func TestRecordCompletionRejectionIgnoresRetryableAndLifecycleErrors(t *testing.T) {
	e := NewEngine(nil)
	task := &Task{ID: "43", notify: make(chan struct{}, 1)}
	if _, queued := e.recordCompletionRejection(task, &db.CompletionRetryError{Kind: "transient", Count: 1}); queued {
		t.Fatal("retry-limited completion failure must not enter planner replan")
	}
	if _, queued := e.recordCompletionRejection(task, db.ErrCompletionChanged); queued {
		t.Fatal("completion lifecycle race must not enter planner replan")
	}
	if _, queued := e.recordCompletionRejection(task, errors.New("plain db error")); queued {
		t.Fatal("unstructured error must not enter planner replan")
	}
	if _, ok := e.completionReplan.Load(task.ID); ok {
		t.Fatal("ignored errors must not store a replan reason")
	}
}
