package llmrec

import (
	"bytes"
	"context"
	"errors"
	"iter"
	"log"
	"strings"
	"testing"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/internal/testdb"
	"github.com/Autumn-27/norma/llm"
	"github.com/Autumn-27/norma/transcript"
	"github.com/google/uuid"
)

func TestUsageExistenceStatusClassification(t *testing.T) {
	cases := []struct {
		name  string
		usage llm.Usage
		want  string
	}{
		{name: "missing", usage: llm.Usage{}, want: db.UsageStatusMissing},
		{name: "reported explicit zero", usage: llm.Usage{Present: llm.UsageFieldAll, Expected: llm.UsageFieldAll}, want: db.UsageStatusReported},
		{name: "partial input only", usage: llm.Usage{InputTokens: 4, Present: llm.UsageFieldInput, Expected: llm.UsageFieldAll}, want: db.UsageStatusPartial},
		{name: "reported provider subset", usage: llm.Usage{Present: llm.UsageFieldInput | llm.UsageFieldOutput | llm.UsageFieldCacheRead, Expected: llm.UsageFieldInput | llm.UsageFieldOutput | llm.UsageFieldCacheRead}, want: db.UsageStatusReported},
		{name: "nonzero without presence", usage: llm.Usage{InputTokens: 4}, want: db.UsageStatusPartial},
	}
	for _, tc := range cases {
		if got := usageExistenceStatus(tc.usage); got != tc.want {
			t.Errorf("%s: got %q want %q", tc.name, got, tc.want)
		}
	}
}

type scriptedProvider struct {
	events   []llm.StreamEvent
	errAfter int
	err      error
}

func (p scriptedProvider) Stream(context.Context, llm.CompletionRequest) iter.Seq2[llm.StreamEvent, error] {
	return func(yield func(llm.StreamEvent, error) bool) {
		for i, ev := range p.events {
			if p.err != nil && p.errAfter == i {
				yield(llm.StreamEvent{}, p.err)
				return
			}
			if !yield(ev, nil) {
				return
			}
		}
		if p.err != nil {
			yield(llm.StreamEvent{}, p.err)
		}
	}
}

func (p scriptedProvider) Complete(context.Context, llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
	return llm.Message{}, "", llm.Usage{}, errors.New("not used")
}

func openUsageTestPG(t *testing.T) *db.DB {
	t.Helper()
	dsn, err := testdb.ConfiguredDSN()
	if errors.Is(err, testdb.ErrNotConfigured) {
		t.Skip("GHOUL_TEST_PG_DSN is required for llm_usage DB tests")
	}
	if err != nil {
		t.Fatal(err)
	}
	pg, err := db.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	if err := pg.EnsureLLMUsageTable(); err != nil {
		pg.Close()
		t.Fatal(err)
	}
	if err := pg.EnsureLLMRecordsTable(); err != nil {
		pg.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pg.Close() })
	return pg
}

func runScripted(t *testing.T, pg *db.DB, profile string, provider llm.Provider, recordBodies bool) {
	t.Helper()
	ctx := transcript.WithSessionID(context.Background(), "exp0-worker-status")
	recorder := Wrap(provider, pg, "fixture", profile, "", "", func() bool { return recordBodies })
	// Provider errors are intentionally surfaced as events; the recorder still
	// writes its terminal metering row, which is what these tests inspect.
	for range recorder.Stream(ctx, llm.CompletionRequest{}) {
	}
}

func TestUsageStatusSamplesAndBodyCaptureOff(t *testing.T) {
	pg := openUsageTestPG(t)
	all := llm.UsageFieldAll
	cases := []struct {
		name       string
		provider   scriptedProvider
		wantStatus string
		wantUsage  string
		bodiesOn   bool
	}{
		{
			name: "missing stream end",
			provider: scriptedProvider{events: []llm.StreamEvent{
				{Type: llm.SETextDelta, Text: "x"},
				{Type: llm.SEMessageStop},
			}},
			wantStatus: db.UsageStatusMissing,
			wantUsage:  "ok",
			bodiesOn:   false,
		},
		{
			name: "explicit all-zero usage",
			provider: scriptedProvider{events: []llm.StreamEvent{
				{Type: llm.SEMessageDelta, Usage: llm.Usage{Present: all, Expected: all}},
				{Type: llm.SEMessageStop},
			}},
			wantStatus: db.UsageStatusReported,
			wantUsage:  "ok",
			bodiesOn:   false,
		},
		{
			name: "partial input only",
			provider: scriptedProvider{events: []llm.StreamEvent{
				{Type: llm.SEMessageDelta, Usage: llm.Usage{InputTokens: 4, Present: llm.UsageFieldInput, Expected: all}},
				{Type: llm.SEMessageStop},
			}},
			wantStatus: db.UsageStatusPartial,
			wantUsage:  "ok",
			bodiesOn:   false,
		},
		{
			name: "midstream error",
			provider: scriptedProvider{
				events: []llm.StreamEvent{
					{Type: llm.SEMessageStart, Usage: llm.Usage{InputTokens: 4, Present: llm.UsageFieldInput, Expected: all}},
				},
				errAfter: 1,
				err:      errors.New("synthetic stream failure"),
			},
			wantStatus: db.UsageStatusPartial,
			wantUsage:  "error",
			bodiesOn:   false,
		},
		{
			name: "reported with body capture on",
			provider: scriptedProvider{events: []llm.StreamEvent{
				{Type: llm.SEMessageDelta, Usage: llm.Usage{Present: all, Expected: all}},
				{Type: llm.SEMessageStop},
			}},
			wantStatus: db.UsageStatusReported,
			wantUsage:  "ok",
			bodiesOn:   true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			profile := "usage-status-" + uuid.NewString()
			runScripted(t, pg, profile, tc.provider, tc.bodiesOn)
			t.Cleanup(func() { _, _ = pg.Exec(`DELETE FROM llm_usage WHERE profile_name=$1`, profile) })
			var count int
			var gotUsage, gotStatus string
			if err := pg.QueryRow(`SELECT count(*), COALESCE(max(usage_status),''), COALESCE(max(status),'') FROM llm_usage WHERE profile_name=$1`, profile).Scan(&count, &gotUsage, &gotStatus); err != nil {
				t.Fatal(err)
			}
			if count != 1 || gotUsage != tc.wantStatus || gotStatus != tc.wantUsage {
				t.Fatalf("count=%d usage_status=%q status=%q want count=1 usage_status=%q status=%q", count, gotUsage, gotStatus, tc.wantStatus, tc.wantUsage)
			}
		})
	}
}

func TestUsageStatusUserCancellationSingleRow(t *testing.T) {
	pg := openUsageTestPG(t)
	profile := "usage-cancel-" + uuid.NewString()
	t.Cleanup(func() { _, _ = pg.Exec(`DELETE FROM llm_usage WHERE profile_name=$1`, profile) })
	all := llm.UsageFieldAll
	provider := scriptedProvider{events: []llm.StreamEvent{
		{Type: llm.SEMessageStart, Usage: llm.Usage{InputTokens: 9, Present: llm.UsageFieldInput, Expected: all}},
		{Type: llm.SETextDelta, Text: "x"},
		{Type: llm.SEMessageStop},
	}}
	ctx, cancel := context.WithCancel(transcript.WithSessionID(context.Background(), "exp0-worker-status"))
	recorder := Wrap(provider, pg, "fixture", profile, "", "", func() bool { return false })
	for ev, err := range recorder.Stream(ctx, llm.CompletionRequest{}) {
		if err != nil {
			t.Fatal(err)
		}
		if ev.Type == llm.SETextDelta {
			cancel()
			break
		}
	}
	cancel()
	var count int
	var gotUsage, gotStatus string
	if err := pg.QueryRow(`SELECT count(*), COALESCE(max(usage_status),''), COALESCE(max(status),'') FROM llm_usage WHERE profile_name=$1`, profile).Scan(&count, &gotUsage, &gotStatus); err != nil {
		t.Fatal(err)
	}
	if count != 1 || gotUsage != db.UsageStatusPartial || gotStatus != "error" {
		t.Fatalf("count=%d usage_status=%q status=%q", count, gotUsage, gotStatus)
	}
}

func TestUsageLedgerWriteFailureReportedAsGap(t *testing.T) {
	pg := openUsageTestPG(t)
	closed, err := db.Open(testDSNForTest(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := closed.Close(); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	oldWriter := log.Writer()
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(oldWriter) })
	provider := scriptedProvider{events: []llm.StreamEvent{{Type: llm.SEMessageStop}}}
	ctx := transcript.WithSessionID(context.Background(), "exp0-worker-status")
	recorder := Wrap(provider, closed, "fixture", "usage-gap-"+uuid.NewString(), "", "", func() bool { return false })
	for _, err := range recorder.Stream(ctx, llm.CompletionRequest{}) {
		if err != nil {
			t.Fatal(err)
		}
	}
	logged := buf.String()
	if !strings.Contains(logged, "gap=ledger_write_failed") || !strings.Contains(logged, "usage_status=missing") {
		t.Fatalf("ledger write gap not reported: %q", logged)
	}

	// Keep the live handle open for cleanup ownership (no rows were written).
	_ = pg
}

func testDSNForTest(t *testing.T) string {
	t.Helper()
	dsn, err := testdb.ConfiguredDSN()
	if err != nil {
		t.Fatal(err)
	}
	return dsn
}
