package llmpool

import (
	"context"
	"errors"
	"iter"
	"testing"

	"github.com/Autumn-27/artex/llmrec"
	"github.com/Autumn-27/norma/llm"
)

type attributionProvider struct {
	text     string
	fail     bool
	logical  []string
	attempts []int
}

func (p *attributionProvider) Stream(ctx context.Context, _ llm.CompletionRequest) iter.Seq2[llm.StreamEvent, error] {
	return func(yield func(llm.StreamEvent, error) bool) {
		// Mirror the Recorder: each metered provider attempt consumes the next
		// attempt number from the shared logical-call context.
		id, n := llmrec.NextCallAttempt(ctx)
		p.logical = append(p.logical, id)
		p.attempts = append(p.attempts, n)
		if p.fail {
			yield(llm.StreamEvent{}, errors.New("status 503: synthetic member failure"))
			return
		}
		yield(llm.StreamEvent{Type: llm.SETextDelta, Text: p.text}, nil)
	}
}

func (p *attributionProvider) Complete(context.Context, llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
	return llm.Message{}, "", llm.Usage{}, errors.New("not used")
}

func TestPoolFailoverSharesLogicalCallAcrossAttempts(t *testing.T) {
	first := &attributionProvider{text: "first", fail: true}
	second := &attributionProvider{text: "second"}
	pool := New([]*Member{
		{ID: 1, Name: "first", Model: "m1", Priority: 2, Rank: 2, Prov: first},
		{ID: 2, Name: "second", Model: "m2", Priority: 1, Rank: 1, Prov: second},
	}, nil)
	var got string
	for ev, err := range pool.Stream(context.Background(), llm.CompletionRequest{}) {
		if err != nil {
			t.Fatalf("pool stream error: %v", err)
		}
		got += ev.Text
	}
	if got != "second" {
		t.Fatalf("text=%q want second", got)
	}
	if len(first.logical) != 1 || len(second.logical) != 1 {
		t.Fatalf("attempt records first=%v second=%v", first.logical, second.logical)
	}
	if first.logical[0] == "" || first.logical[0] != second.logical[0] {
		t.Fatalf("failover attempts must share one logical_call_id: first=%q second=%q", first.logical[0], second.logical[0])
	}
	if first.attempts[0] != 1 || second.attempts[0] != 2 {
		t.Fatalf("attempts=%d,%d want 1,2", first.attempts[0], second.attempts[0])
	}
}
