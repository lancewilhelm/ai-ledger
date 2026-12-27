// Command claudeparse runs ai-ledger's production Claude Code parser offline over a list of
// transcripts and prints a normalized result. The Blood port in ../blood prints the same bytes.
//
// Usage: claudeparse summary|records ROOT LIST
//
// LIST is a file with one path per line, relative to ROOT. "summary" prints counts and token
// totals. "records" prints every field of every parsed record, with long texts as SHA-256.
package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/lancewilhelm/ai-ledger/internal/parser"
	"github.com/lancewilhelm/ai-ledger/internal/pricing"
	"github.com/lancewilhelm/ai-ledger/internal/protocol"
	"github.com/lancewilhelm/ai-ledger/internal/store"
)

type modelTotals struct {
	calls, input, cached, write5m, write1h, output, reasoning, searches, fetches int64
}

func (m *modelTotals) add(o modelTotals) {
	m.calls += o.calls
	m.input += o.input
	m.cached += o.cached
	m.write5m += o.write5m
	m.write1h += o.write1h
	m.output += o.output
	m.reasoning += o.reasoning
	m.searches += o.searches
	m.fetches += o.fetches
}

type counts struct {
	sessions, messages, toolCalls, usage, limits  int64
	text, thinking, contentJSON, input, outputLen int64
}

func (c *counts) add(o counts) {
	c.sessions += o.sessions
	c.messages += o.messages
	c.toolCalls += o.toolCalls
	c.usage += o.usage
	c.limits += o.limits
	c.text += o.text
	c.thinking += o.thinking
	c.contentJSON += o.contentJSON
	c.input += o.input
	c.outputLen += o.outputLen
}

func main() {
	if len(os.Args) != 4 || (os.Args[1] != "summary" && os.Args[1] != "records") {
		fmt.Fprintln(os.Stderr, "usage: claudeparse summary|records ROOT LIST")
		os.Exit(2)
	}
	if err := run(os.Args[1] == "records", os.Args[2], os.Args[3]); err != nil {
		fmt.Fprintln(os.Stderr, "claudeparse:", err)
		os.Exit(1)
	}
}

func run(records bool, root, listPath string) error {
	list, err := os.ReadFile(listPath)
	if err != nil {
		return err
	}
	out := bufio.NewWriterSize(os.Stdout, 64*1024)
	defer out.Flush()

	reg := parser.NewRegistry(pricing.NewCalculator())
	var total counts
	totalModels := map[string]*modelTotals{}
	files := 0
	for _, rel := range strings.Split(string(list), "\n") {
		if rel == "" {
			continue
		}
		b, err := reg.Parse(context.Background(), parser.FileInput{
			FileID:   "file",
			DeviceID: "dev",
			Source:   protocol.SourceClaude,
			RelPath:  rel,
			AbsPath:  filepath.Join(root, rel),
		})
		if err != nil {
			return fmt.Errorf("%s: %w", rel, err)
		}
		files++
		if records {
			writeRecords(out, rel, b)
			continue
		}
		c, models := summarize(b)
		writeCounts(out, "file\t"+rel, c)
		writeModels(out, "model", models)
		total.add(c)
		for name, m := range models {
			if totalModels[name] == nil {
				totalModels[name] = &modelTotals{}
			}
			totalModels[name].add(*m)
		}
	}
	if !records {
		writeCounts(out, fmt.Sprintf("total\t%d", files), total)
		writeModels(out, "total-model", totalModels)
	}
	return nil
}

func summarize(b *store.ParsedFileBundle) (counts, map[string]*modelTotals) {
	c := counts{
		sessions:  int64(len(b.Sessions)),
		messages:  int64(len(b.Messages)),
		toolCalls: int64(len(b.ToolCalls)),
		usage:     int64(len(b.Usage)),
		limits:    int64(len(b.LimitEvents)),
	}
	for i := range b.Messages {
		c.text += int64(len(b.Messages[i].ContentText))
		c.thinking += int64(len(b.Messages[i].ThinkingText))
		c.contentJSON += int64(len(b.Messages[i].ContentJSON))
	}
	for i := range b.ToolCalls {
		c.input += int64(len(b.ToolCalls[i].InputJSON))
		c.outputLen += int64(len(b.ToolCalls[i].OutputText))
	}
	models := map[string]*modelTotals{}
	for i := range b.Usage {
		u := &b.Usage[i]
		m := models[u.Model]
		if m == nil {
			m = &modelTotals{}
			models[u.Model] = m
		}
		m.add(modelTotals{1, u.InputTokens, u.CachedInputTokens, u.CacheWrite5mTokens, u.CacheWrite1hTokens,
			u.OutputTokens, u.ReasoningTokens, int64(u.WebSearchRequests), int64(u.WebFetchRequests)})
	}
	return c, models
}

func writeCounts(out *bufio.Writer, head string, c counts) {
	fmt.Fprintf(out, "%s\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%d\n", head,
		c.sessions, c.messages, c.toolCalls, c.usage, c.limits,
		c.text, c.thinking, c.contentJSON, c.input, c.outputLen)
}

func writeModels(out *bufio.Writer, head string, models map[string]*modelTotals) {
	names := make([]string, 0, len(models))
	for name := range models {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		m := models[name]
		fmt.Fprintf(out, "%s\t%s\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%d\n", head, name,
			m.calls, m.input, m.cached, m.write5m, m.write1h, m.output, m.reasoning, m.searches, m.fetches)
	}
}

// writeRecords prints every field except the estimated costs, which come from internal/pricing.
func writeRecords(out *bufio.Writer, rel string, b *store.ParsedFileBundle) {
	line := func(fields ...any) {
		for i, f := range fields {
			if i > 0 {
				out.WriteByte('\t')
			}
			fmt.Fprint(out, f)
		}
		out.WriteByte('\n')
	}
	line("file", rel)
	for _, s := range b.Sessions {
		line("session", s.ID, s.NativeID, s.DeviceID, s.Harness, s.SourceFileID, s.ProjectPath, s.ProjectName,
			s.GitBranch, digest(s.Title), s.ModelPrimary, s.IsSidechain, s.Originator, stamp(s.StartedAt), stampPtr(s.EndedAt),
			s.MessageCount, s.ToolCallCount, s.APICallCount, s.InputTokens, s.CachedInputTokens, s.CacheWrite5mTokens,
			s.CacheWrite1hTokens, s.OutputTokens, s.ReasoningTokens, floatBits(s.ReportedCostUSD))
	}
	for _, m := range b.Messages {
		line("message", m.ID, m.SessionID, m.Ordinal, m.NativeMessageID, m.ParentMessageID, m.Role, m.Model,
			digest(m.ContentText), digest(m.ThinkingText), digest(m.ContentJSON), m.StopReason, stampPtr(m.Timestamp), m.DurationMs)
	}
	for _, t := range b.ToolCalls {
		line("tool", t.ID, t.SessionID, t.MessageID, t.Ordinal, t.CallID, t.ToolName, digest(t.InputJSON),
			digest(t.OutputText), t.Status, t.IsError, stampPtr(t.Timestamp))
	}
	for _, u := range b.Usage {
		line("usage", u.ID, u.SessionID, u.DeviceID, u.Harness, u.Model, u.RequestID, stamp(u.Timestamp),
			u.InputTokens, u.CachedInputTokens, u.CacheWrite5mTokens, u.CacheWrite1hTokens, u.OutputTokens, u.ReasoningTokens,
			u.WebSearchRequests, u.WebFetchRequests, u.Effort, u.ServiceTier, u.WaitMs, u.ThinkMs, digest(u.RawUsageJSON))
	}
	for _, l := range b.LimitEvents {
		line("limit", l.ID, l.DeviceID, l.SourceFileID, l.SessionID, stamp(l.Timestamp), l.Provider, l.WindowName, l.Kind,
			stampPtr(l.ResetsAt), l.Model, l.Harness, l.Attempts, l.Source)
	}
}

func digest(s string) string {
	return fmt.Sprintf("%d:%x", len(s), sha256.Sum256([]byte(s)))
}

// stamp prints Unix seconds and nanoseconds, or "-" for the zero time.
func stamp(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	return fmt.Sprintf("%d.%09d", t.Unix(), t.Nanosecond())
}

func stampPtr(t *time.Time) string {
	if t == nil {
		return "nil"
	}
	return stamp(*t)
}

func floatBits(f *float64) string {
	if f == nil {
		return "nil"
	}
	return fmt.Sprintf("%016x", math.Float64bits(*f))
}
