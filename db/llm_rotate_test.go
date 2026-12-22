package db

import (
	"fmt"
	"testing"
	"time"
)

func TestTaskLLMRotatePersistence(t *testing.T) {
	dsn, _, err := DSN()
	if err != nil || dsn == "" {
		t.Skip("no test database configured")
	}
	d, err := Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ids := []int64{}
	for i := 0; i < 2; i++ {
		id, err := d.SaveProfile(&LLMProfile{Name: fmt.Sprintf("rotate-%d-%d", time.Now().UnixNano(), i), Format: "openai", Model: "test", APIKey: "k"})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
		defer d.DeleteProfile(id)
	}
	on := true
	task, err := d.CreateTaskWithOptions("rotate", "goal", TaskCreateOptions{LLMProfileIDs: ids, LLMRotate: &on})
	if err != nil {
		t.Fatal(err)
	}
	defer d.DeleteTask(task.ID)
	if !task.LLMRotate {
		t.Fatal("create lost llm_rotate")
	}
	off := false
	if err := d.ReplaceTaskLLMProfiles(task.ID, []int64{ids[1], ids[0]}, ids[1], &off); err != nil {
		t.Fatal(err)
	}
	got, err := d.GetTask(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.LLMRotate || len(got.LLMProfileIDs) != 2 || got.LLMProfileIDs[0] != ids[1] {
		t.Fatalf("update/reload lost rotation: %+v", got)
	}
}
