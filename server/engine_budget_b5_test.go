package server

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/Autumn-27/norma/llm"
)

func TestBudgetForEnvAndMetering(t *testing.T) {
	s, _, _ := trafficEvidenceServer(t)
	t.Setenv("GHOUL_TASK_BUDGET_TOKENS", "1000000")
	t.Setenv("GHOUL_INTENT_BUDGET_TURNS", "2")
	e := &Engine{m: s.m}
	l, err := e.budgetFor("budget-test-task")
	if err != nil || l == nil {
		t.Fatalf("budgetFor=%v err=%v", l, err)
	}
	if l.State().Task.Tokens != 1000000 {
		t.Fatalf("task budget=%+v", l.State().Task)
	}
	l.Record(llmUsage(60000, 30000))
	if !l.State().Plan {
		t.Fatalf("plan should remain within budget: %+v", l.State())
	}
	l.Record(llmUsage(1000000, 30000))
	if l.State().Plan {
		t.Fatalf("plan should stop after budget exceeded: %+v", l.State())
	}
	var c atomic.Int64
	c.Add(time.Now().UnixNano() & 1)
}

func llmUsage(in, out int) llm.Usage { return llm.Usage{InputTokens: in, OutputTokens: out} }
