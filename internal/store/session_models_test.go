package store

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/lancewilhelm/ai-ledger/internal/protocol"
)

func TestSessionsListAndMatchEveryModelUsed(t *testing.T) {
	ctx := context.Background()
	st, err := OpenSQLite(filepath.Join(t.TempDir(), "models.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	dev, err := st.CreateDevice(ctx, "dev-1", "", "", "", "tok-1")
	if err != nil {
		t.Fatal(err)
	}
	file := protocol.RawFileRecord{DeviceID: dev.ID, Source: protocol.SourceClaude, RelPath: "s.jsonl"}
	if err := st.UpsertRawFile(ctx, &file); err != nil {
		t.Fatal(err)
	}

	t0 := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	session := func(id, primary string, calls int) protocol.SessionSummary {
		return protocol.SessionSummary{
			ID: id, NativeID: id, DeviceID: dev.ID, Harness: protocol.SourceClaude, SourceFileID: file.ID,
			ModelPrimary: primary, StartedAt: t0, APICallCount: calls,
		}
	}
	usage := func(id, session, model string, tokens int64) protocol.UsageEventRecord {
		return protocol.UsageEventRecord{
			ID: id, SessionID: session, DeviceID: dev.ID, Harness: protocol.SourceClaude,
			Model: model, Timestamp: t0, InputTokens: tokens,
		}
	}
	if err := st.ReplaceFileParsedData(ctx, file.ID, &ParsedFileBundle{
		Sessions: []protocol.SessionSummary{
			session("switched", "claude-opus-5-5", 5),
			session("single", "claude-opus-5-5", 1),
			session("transcript", "gpt-5", 0),
		},
		Messages: []protocol.MessageRecord{
			{ID: "m1", SessionID: "transcript", Ordinal: 1, Role: "assistant", Model: "gpt-5", Timestamp: &t0},
			{ID: "m2", SessionID: "transcript", Ordinal: 2, Role: "assistant", Model: "gpt-4.1", Timestamp: &t0},
		},
		Usage: []protocol.UsageEventRecord{
			usage("u1", "switched", "claude-opus-5-5", 10),
			usage("u2", "switched", "claude-fable-5-2", 20),
			usage("u3", "switched", "claude-opus-5-6", 30),
			usage("u4", "switched", "<synthetic>", 0),
			usage("u5", "single", "claude-opus-5-5", 10),
		},
	}); err != nil {
		t.Fatal(err)
	}

	list := func(p SessionListParams) map[string][]string {
		t.Helper()
		sessions, total, err := st.ListSessions(ctx, p)
		if err != nil {
			t.Fatal(err)
		}
		got := map[string][]string{}
		for _, s := range sessions {
			got[s.ID] = s.Models
		}
		if int(total) != len(got) {
			t.Fatalf("total %d does not match %d listed sessions", total, len(got))
		}
		return got
	}
	switched := []string{"claude-opus-5-5", "claude-opus-5-6", "claude-fable-5-2"}
	single := []string{"claude-opus-5-5"}
	transcript := []string{"gpt-5", "gpt-4.1"}

	for name, tc := range map[string]struct {
		params SessionListParams
		want   map[string][]string
	}{
		"no filter":       {SessionListParams{}, map[string][]string{"switched": switched, "single": single, "transcript": transcript}},
		"primary model":   {SessionListParams{Filter: QueryFilter{Model: "claude-opus-5-5"}}, map[string][]string{"switched": switched, "single": single}},
		"secondary model": {SessionListParams{Filter: QueryFilter{Model: "claude-opus-5-6"}}, map[string][]string{"switched": switched}},
		"message model":   {SessionListParams{Filter: QueryFilter{Model: "gpt-4.1"}}, map[string][]string{"transcript": transcript}},
		"text query":      {SessionListParams{Filter: QueryFilter{Query: "fable"}}, map[string][]string{"switched": switched}},
		"primary only":    {SessionListParams{Filter: QueryFilter{Model: "claude-opus-5-6"}, PrimaryModelOnly: true}, map[string][]string{}},
	} {
		if got := list(tc.params); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: got %v, want %v", name, got, tc.want)
		}
	}

	detail, err := st.GetSessionDetail(ctx, "switched")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(detail.Session.Models, switched) {
		t.Errorf("detail models: got %v, want %v", detail.Session.Models, switched)
	}
}
