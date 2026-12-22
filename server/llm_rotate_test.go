package server

import (
	"context"
	"testing"
)

func TestTaskRotationPickAndPin(t *testing.T) {
	task := &Task{LLMRotate: true, LLMProfileIDs: []int64{7, 8}}
	for i, want := range []int64{7, 8, 7} {
		got, ok := task.nextRotatedProfile()
		if !ok || got != want {
			t.Fatalf("pick %d = %d/%v, want %d", i, got, ok, want)
		}
	}
	task.setLLMRotate(false)
	if _, ok := task.nextRotatedProfile(); ok {
		t.Fatal("rotation must be off")
	}
	ctx := context.Background()
	if _, ok := llmProfilePinFrom(ctx); ok {
		t.Fatal("empty context has pin")
	}
	if id, ok := llmProfilePinFrom(withLLMProfilePin(ctx, 42)); !ok || id != 42 {
		t.Fatal("pin roundtrip failed")
	}
}
