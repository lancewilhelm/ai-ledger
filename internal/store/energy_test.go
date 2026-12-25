package store

import (
	"context"
	"math"
	"path/filepath"
	"testing"
	"time"

	"github.com/lancewilhelm/ai-ledger/internal/energy"
	"github.com/lancewilhelm/ai-ledger/internal/protocol"
)

func TestEnergyAgreesAcrossQueries(t *testing.T) {
	ctx := context.Background()
	st, err := OpenSQLite(filepath.Join(t.TempDir(), "ledger.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	device, err := st.CreateDevice(ctx, "mac", "", "", "", "hash")
	if err != nil {
		t.Fatal(err)
	}
	file := protocol.RawFileRecord{DeviceID: device.ID, Source: protocol.SourceClaude, RelPath: "chat"}
	if err := st.UpsertRawFile(ctx, &file); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	event := func(id, model string) protocol.UsageEventRecord {
		return protocol.UsageEventRecord{
			ID: id, SessionID: "s", DeviceID: device.ID, Harness: protocol.SourceClaude, Model: model, Timestamp: at,
			InputTokens: 1e6, CacheWrite5mTokens: 5e5, CacheWrite1hTokens: 5e5, CachedInputTokens: 10e6, OutputTokens: 1e6,
		}
	}
	// One session uses two models of different sizes, so a query that ignores the model gives a wrong sum.
	if err := st.ReplaceFileParsedData(ctx, file.ID, &ParsedFileBundle{
		Sessions: []protocol.SessionSummary{{ID: "s", NativeID: "s", DeviceID: device.ID, Harness: protocol.SourceClaude, SourceFileID: file.ID, StartedAt: at}},
		Usage:    []protocol.UsageEventRecord{event("a", "claude-opus-5-6"), event("b", "claude-haiku-5-5")},
	}); err != nil {
		t.Fatal(err)
	}

	check := func(want float64) {
		t.Helper()
		got := map[string]float64{}
		// A filter that is not aligned to the hour reads usage_events instead of the rollup.
		unaligned := at.Add(-time.Minute)
		for name, f := range map[string]QueryFilter{"rollup": {}, "events": {From: &unaligned}} {
			ov, err := st.GetOverview(ctx, f)
			if err != nil {
				t.Fatal(err)
			}
			got[name+" total"] = ov.Totals.EnergyWh
			got[name+" harness"] = ov.ByHarness[0].EnergyWh
			rows, err := st.GetBreakdown(ctx, f, "harness")
			if err != nil {
				t.Fatal(err)
			}
			got[name+" breakdown"] = rows[0].EnergyWh
			for _, group := range []string{"", "harness"} {
				points, err := st.GetTimeseries(ctx, f, "day", group, 0)
				if err != nil {
					t.Fatal(err)
				}
				if len(points) != 1 || points[0].SessionCount != 1 {
					t.Fatalf("points = %+v", points)
				}
				got[name+" timeseries "+group] = points[0].EnergyWh
			}
		}
		for name, wh := range got {
			if math.Abs(wh-want) > 1e-6 {
				t.Errorf("%s = %v Wh, want %v", name, wh, want)
			}
		}
	}
	check(2910 * 1.2)

	custom := energy.DefaultSettings()
	custom.SmallScale = 1
	if err := st.SaveEnergySettings(ctx, custom); err != nil {
		t.Fatal(err)
	}
	if got, customized, err := st.GetEnergySettings(ctx); err != nil || !customized || got != custom {
		t.Fatalf("saved settings = %+v, %v, %v", got, customized, err)
	}
	check(2910 * 2)

	if err := st.ResetEnergySettings(ctx); err != nil {
		t.Fatal(err)
	}
	check(2910 * 1.2)
}
