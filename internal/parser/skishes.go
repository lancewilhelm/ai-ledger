package parser

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/lancewilhelm/ai-ledger/internal/protocol"
	"github.com/lancewilhelm/ai-ledger/internal/store"
	_ "modernc.org/sqlite"
)

// Skishes is a household agent host. Its skishes.db keeps one row per thread and one row per
// message. Each finished assistant message carries the turn's usage in messages.meta, summed
// over every model request of the turn, and its tool steps in messages.activities.
//
// Skishes counts inputTokens as the whole prompt, cached and cache-written tokens included
// (the OpenAI convention). AI Ledger stores uncached input only, so the parser subtracts them.

type skishesTokens struct {
	InputTokens         float64 `json:"inputTokens"`
	OutputTokens        float64 `json:"outputTokens"`
	CachedInputTokens   float64 `json:"cachedInputTokens"`
	CacheCreationTokens float64 `json:"cacheCreationTokens"`
	ReasoningTokens     float64 `json:"reasoningTokens"`
	ContextWindow       float64 `json:"contextWindow"`
}

type skishesMeta struct {
	DurationMs       float64        `json:"durationMs"`
	FirstTokenMs     float64        `json:"firstTokenMs"`
	Effort           *string        `json:"effort"`
	Fast             bool           `json:"fast"`
	ResolvedModel    *string        `json:"resolvedModel"`
	StopReason       *string        `json:"stopReason"`
	Turns            float64        `json:"turns"`
	CostUSD          *float64       `json:"costUsd"`
	Usage            *skishesTokens `json:"usage"`
	LastModelRequest *struct {
		Usage         *skishesTokens `json:"usage"`
		ContextWindow float64        `json:"contextWindow"`
	} `json:"lastModelRequest"`
}

type skishesActivity struct {
	ID          string  `json:"id"`
	Kind        string  `json:"kind"`
	Title       string  `json:"title"`
	Detail      string  `json:"detail"`
	Status      string  `json:"status"`
	StartedAt   float64 `json:"startedAt"`
	CompletedAt float64 `json:"completedAt"`
	Delegation  *struct {
		TargetAgentID   string  `json:"targetAgentId"`
		TargetAgentName string  `json:"targetAgentName"`
		Prompt          string  `json:"prompt"`
		Reply           *string `json:"reply"`
		Error           string  `json:"error"`
	} `json:"delegation"`
}

// skishesRequest is one model request's token counts, in Skishes' convention.
type skishesRequest struct{ in, cached, write, out, reasoning int64 }

func (r skishesRequest) isZero() bool {
	return r.in == 0 && r.cached == 0 && r.write == 0 && r.out == 0
}

func (r skishesRequest) uncached() int64 {
	return max(r.in-r.cached-r.write, 0)
}

func toSkishesRequest(t *skishesTokens) skishesRequest {
	return skishesRequest{
		in:        wholeCount(t.InputTokens),
		cached:    wholeCount(t.CachedInputTokens),
		write:     wholeCount(t.CacheCreationTokens),
		out:       wholeCount(t.OutputTokens),
		reasoning: wholeCount(t.ReasoningTokens),
	}
}

func wholeCount(v float64) int64 {
	if v <= 0 || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return int64(math.Round(v))
}

// splitSkishesTurn turns a turn's summed usage into one entry per model request, so each is
// priced on its own context size (long-context rates apply per request, not per turn).
// The last request's counts are exact when Skishes saved them; the rest share the remainder.
func splitSkishesTurn(total skishesRequest, last *skishesRequest, requests int) []skishesRequest {
	if requests <= 1 {
		return []skishesRequest{total}
	}
	if last != nil && last.in <= total.in && last.cached <= total.cached && last.write <= total.write &&
		last.out <= total.out && last.reasoning <= total.reasoning {
		rest := skishesRequest{
			in:        total.in - last.in,
			cached:    total.cached - last.cached,
			write:     total.write - last.write,
			out:       total.out - last.out,
			reasoning: total.reasoning - last.reasoning,
		}
		return append(splitEvenly(rest, requests-1), *last)
	}
	return splitEvenly(total, requests)
}

func splitEvenly(t skishesRequest, n int) []skishesRequest {
	share := func(v int64, i int) int64 {
		q, r := v/int64(n), v%int64(n)
		if int64(i) < r {
			q++
		}
		return q
	}
	out := make([]skishesRequest, n)
	for i := range out {
		out[i] = skishesRequest{
			in:        share(t.in, i),
			cached:    share(t.cached, i),
			write:     share(t.write, i),
			out:       share(t.out, i),
			reasoning: share(t.reasoning, i),
		}
	}
	return out
}

func msToTime(ms int64) time.Time {
	if ms <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(ms).UTC()
}

// sqliteColumns lists a table's columns, so that the parser reads snapshots from older
// Skishes (and Staf) versions that lack later columns.
func sqliteColumns(ctx context.Context, db *sql.DB, table string) map[string]bool {
	cols := make(map[string]bool)
	rows, err := db.QueryContext(ctx, "SELECT name FROM pragma_table_info(?)", table)
	if err != nil {
		return cols
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if rows.Scan(&name) == nil {
			cols[name] = true
		}
	}
	return cols
}

// readStringMap runs a two-column query and returns key -> value. A missing table yields an empty map.
func readStringMap(ctx context.Context, db *sql.DB, query string) map[string]string {
	out := make(map[string]string)
	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var k, v string
		if rows.Scan(&k, &v) == nil {
			out[k] = v
		}
	}
	return out
}

func compactJSON(fields map[string]any) string {
	for k, v := range fields {
		switch x := v.(type) {
		case string:
			if x == "" {
				delete(fields, k)
			}
		case bool:
			if !x {
				delete(fields, k)
			}
		case nil:
			delete(fields, k)
		}
	}
	if len(fields) == 0 {
		return ""
	}
	return marshalUnescaped(fields)
}

// marshalUnescaped encodes v as JSON without escaping <, >, and &, which are common in commands.
func marshalUnescaped(v any) string {
	var buf strings.Builder
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if enc.Encode(v) != nil {
		return ""
	}
	return strings.TrimSuffix(buf.String(), "\n")
}

type skishesThread struct {
	sess        *protocol.SessionSummary
	personID    string
	agentID     string
	model       string
	providers   map[string]bool
	modelUse    map[string]int64
	reported    float64
	hasReported bool
	ordinal     int
	toolOrdinal int
	endedMs     int64
	firstUser   string
}

func (r *Registry) parseSkishes(ctx context.Context, in FileInput) (*store.ParsedFileBundle, error) {
	if !isSQLiteFile(in.AbsPath) {
		return &store.ParsedFileBundle{}, nil
	}
	dbPath, cleanup, err := prepareSQLitePath(in.AbsPath)
	if err != nil {
		return nil, err
	}
	defer cleanup()

	db, err := sql.Open("sqlite", fmt.Sprintf("file:%s?mode=ro&_pragma=busy_timeout(5000)", dbPath))
	if err != nil {
		return nil, err
	}
	defer db.Close()

	agentNames := readStringMap(ctx, db, `SELECT person_id || '/' || agent_id, name FROM ledger_agents`)
	peopleNames := readStringMap(ctx, db, `SELECT id, name FROM people`)
	taskNames := readStringMap(ctx, db, `SELECT id, name FROM scheduled_tasks`)
	agentName := func(personID, agentID string) string {
		if n := agentNames[personID+"/"+agentID]; n != "" {
			return n
		}
		return agentID
	}

	tcols := sqliteColumns(ctx, db, "threads")
	if len(tcols) == 0 {
		return nil, fmt.Errorf("skishes snapshot has no threads table")
	}
	col := func(cols map[string]bool, name, fallback string) string {
		if cols[name] {
			return "COALESCE(" + name + ", " + fallback + ")"
		}
		return fallback
	}

	bundle := &store.ParsedFileBundle{}
	threads := make(map[string]*skishesThread)
	var order []string

	tRows, err := db.QueryContext(ctx, fmt.Sprintf(`
		SELECT id, title, agent_id, harness, %s, %s, %s, %s, %s, %s, %s, created_at, updated_at
		FROM threads ORDER BY created_at ASC, id ASC`,
		col(tcols, "model", "''"), col(tcols, "effort", "''"), col(tcols, "fast", "0"),
		col(tcols, "source", "'chat'"), col(tcols, "task_id", "''"),
		col(tcols, "person_id", "'default'"), col(tcols, "peer_agent_id", "''"),
	))
	if err != nil {
		return nil, fmt.Errorf("query skishes threads: %w", err)
	}
	for tRows.Next() {
		var (
			id, title, agentID, provider, model, effort, source, taskID, personID, peerID string
			fast                                                                          int
			createdMs, updatedMs                                                          int64
		)
		if err := tRows.Scan(&id, &title, &agentID, &provider, &model, &effort, &fast, &source, &taskID, &personID, &peerID, &createdMs, &updatedMs); err != nil {
			tRows.Close()
			return nil, err
		}
		project := agentName(personID, agentID)
		if personID != "default" && peopleNames[personID] != "" {
			project += " (" + peopleNames[personID] + ")"
		}
		meta := map[string]any{
			"person_id":   personID,
			"person_name": peopleNames[personID],
			"agent_id":    agentID,
			"agent_name":  agentName(personID, agentID),
			"source":      source,
			"task_id":     taskID,
			"task_name":   taskNames[taskID],
			"effort":      effort,
			"fast":        fast != 0,
		}
		if peerID != "" {
			meta["peer_agent_id"] = peerID
			meta["peer_agent_name"] = agentName(personID, peerID)
		}
		th := &skishesThread{
			sess: &protocol.SessionSummary{
				ID:           stableID("sess", in.DeviceID, protocol.SourceSkishes, id),
				NativeID:     id,
				DeviceID:     in.DeviceID,
				Harness:      protocol.SourceSkishes,
				SourceFileID: in.FileID,
				ProjectPath:  "people/" + personID + "/agents/" + agentID,
				ProjectName:  project,
				Title:        strings.TrimSpace(title),
				Originator:   source,
				StartedAt:    msToTime(createdMs),
				MetadataJSON: compactJSON(meta),
			},
			personID:  personID,
			agentID:   agentID,
			model:     model,
			providers: map[string]bool{},
			modelUse:  map[string]int64{},
			endedMs:   updatedMs,
		}
		if provider != "" {
			th.providers[provider] = true
		}
		threads[id] = th
		order = append(order, id)
	}
	tRows.Close()
	if err := tRows.Err(); err != nil {
		return nil, err
	}

	mcols := sqliteColumns(ctx, db, "messages")
	mRows, err := db.QueryContext(ctx, fmt.Sprintf(`
		SELECT id, thread_id, role, text, activities, status, COALESCE(error, ''), created_at, COALESCE(completed_at, 0),
			%s, %s, %s, %s, %s
		FROM messages ORDER BY thread_id ASC, created_at ASC, rowid ASC`,
		col(mcols, "harness", "''"), col(mcols, "model", "''"), col(mcols, "meta", "''"),
		col(mcols, "posted_from", "''"), col(mcols, "from_agent_id", "''"),
	))
	if err != nil {
		return nil, fmt.Errorf("query skishes messages: %w", err)
	}
	defer mRows.Close()
	for mRows.Next() {
		var (
			id, threadID, role, text, activitiesJSON, status, errText string
			provider, model, metaJSON, postedFrom, fromAgentID        string
			createdMs, completedMs                                    int64
		)
		if err := mRows.Scan(&id, &threadID, &role, &text, &activitiesJSON, &status, &errText, &createdMs, &completedMs,
			&provider, &model, &metaJSON, &postedFrom, &fromAgentID); err != nil {
			return nil, err
		}
		th := threads[threadID]
		// Cards are Skishes notices (approvals, reports) rather than conversation turns.
		if th == nil || (role != "user" && role != "assistant") {
			continue
		}
		sess := th.sess
		if completedMs > th.endedMs {
			th.endedMs = completedMs
		}
		if createdMs > th.endedMs {
			th.endedMs = createdMs
		}
		if role == "user" && th.firstUser == "" && fromAgentID == "" {
			th.firstUser = text
		}

		var meta skishesMeta
		if metaJSON != "" {
			_ = json.Unmarshal([]byte(metaJSON), &meta)
		}
		resolved := model
		if meta.ResolvedModel != nil && *meta.ResolvedModel != "" {
			resolved = *meta.ResolvedModel
		}
		if resolved == "" && role == "assistant" {
			resolved = th.model
		}
		if provider != "" {
			th.providers[provider] = true
		}

		ts := msToTime(createdMs)
		msgID := stableID("msg", sess.ID, id)
		stop := ""
		if meta.StopReason != nil {
			stop = *meta.StopReason
		}
		if stop == "" && (status == "failed" || status == "interrupted") {
			stop = status
		}
		msgMeta := map[string]any{
			"provider":      provider,
			"error":         errText,
			"posted_from":   postedFrom,
			"from_agent_id": fromAgentID,
		}
		if status != "complete" {
			msgMeta["status"] = status
		}
		if fromAgentID != "" {
			msgMeta["from_agent_name"] = agentName(th.personID, fromAgentID)
		}
		rec := protocol.MessageRecord{
			ID:              msgID,
			SessionID:       sess.ID,
			Ordinal:         th.ordinal,
			NativeMessageID: id,
			Role:            role,
			ContentText:     text,
			StopReason:      stop,
			Timestamp:       &ts,
			DurationMs:      wholeCount(meta.DurationMs),
			MetadataJSON:    compactJSON(msgMeta),
		}
		if role == "assistant" {
			rec.Model = resolved
		}
		th.ordinal++

		var activities []skishesActivity
		if activitiesJSON != "" && activitiesJSON != "[]" {
			_ = json.Unmarshal([]byte(activitiesJSON), &activities)
		}
		var thinking []string
		for i, a := range activities {
			if a.Kind == "reasoning" {
				if d := strings.TrimSpace(a.Detail); d != "" {
					thinking = append(thinking, d)
				}
				continue
			}
			input := map[string]any{"title": a.Title}
			output := a.Detail
			if a.Delegation != nil {
				input["target_agent_id"] = a.Delegation.TargetAgentID
				input["target_agent_name"] = a.Delegation.TargetAgentName
				input["prompt"] = a.Delegation.Prompt
				if a.Delegation.Reply != nil && output == "" {
					output = *a.Delegation.Reply
				}
				if a.Delegation.Error != "" && output == "" {
					output = a.Delegation.Error
				}
			}
			inputJSON := marshalUnescaped(input)
			started := int64(a.StartedAt)
			var tsPtr *time.Time
			if started > 0 {
				t := msToTime(started)
				tsPtr = &t
			}
			var dur int64
			if a.CompletedAt > a.StartedAt && a.StartedAt > 0 {
				dur = int64(a.CompletedAt - a.StartedAt)
			}
			bundle.ToolCalls = append(bundle.ToolCalls, protocol.ToolCallRecord{
				ID:         stableID("tc", sess.ID, id, a.ID, fmt.Sprintf("%d", i)),
				SessionID:  sess.ID,
				MessageID:  msgID,
				Ordinal:    th.toolOrdinal,
				CallID:     a.ID,
				ToolName:   a.Kind,
				InputJSON:  inputJSON,
				OutputText: output,
				Status:     a.Status,
				IsError:    a.Status == "failed",
				Timestamp:  tsPtr,
				DurationMs: dur,
			})
			th.toolOrdinal++
		}
		rec.ThinkingText = strings.Join(thinking, "\n\n")
		bundle.Messages = append(bundle.Messages, rec)

		// Usage: Skishes' own report counts finished answers written in this thread. A posted
		// copy of another thread's answer repeats that answer's usage, so it is skipped.
		if role != "assistant" || postedFrom != "" || status == "streaming" || meta.Usage == nil {
			continue
		}
		total := toSkishesRequest(meta.Usage)
		if total.isZero() {
			continue
		}
		var last *skishesRequest
		contextWindow := wholeCount(meta.Usage.ContextWindow)
		if meta.LastModelRequest != nil {
			if meta.LastModelRequest.Usage != nil {
				l := toSkishesRequest(meta.LastModelRequest.Usage)
				last = &l
			}
			if contextWindow == 0 {
				contextWindow = wholeCount(meta.LastModelRequest.ContextWindow)
			}
		}
		requests := splitSkishesTurn(total, last, int(wholeCount(meta.Turns)))

		tier := ""
		if meta.Fast {
			tier = "priority"
		}
		effort := ""
		if meta.Effort != nil {
			effort = *meta.Effort
		}
		costs := make([]float64, len(requests))
		var estSum float64
		for i, q := range requests {
			costs[i] = r.Pricing.EstimateCostWithTier(resolved, tier, q.uncached(), q.cached, q.write, 0, q.out)
			estSum += costs[i]
		}
		// A provider-reported cost (OpenRouter, for example) is the billed amount. It wins over
		// the rate table unless the user saved a manual rate for the model.
		if meta.CostUSD != nil && *meta.CostUSD > 0 {
			th.reported += *meta.CostUSD
			th.hasReported = true
			if !r.Pricing.HasOverride(resolved) {
				for i := range costs {
					if estSum > 0 {
						costs[i] = *meta.CostUSD * costs[i] / estSum
					} else {
						costs[i] = *meta.CostUSD / float64(len(costs))
					}
				}
			}
		}
		usageTS := ts
		if completedMs > 0 {
			usageTS = msToTime(completedMs)
		}
		for i, q := range requests {
			ev := protocol.UsageEventRecord{
				ID:                 stableID("use", sess.ID, id, fmt.Sprintf("%d", i)),
				SessionID:          sess.ID,
				DeviceID:           in.DeviceID,
				Harness:            protocol.SourceSkishes,
				Model:              resolved,
				RequestID:          id,
				Timestamp:          usageTS,
				InputTokens:        q.uncached(),
				CachedInputTokens:  q.cached,
				CacheWrite5mTokens: q.write,
				OutputTokens:       q.out,
				ReasoningTokens:    q.reasoning,
				ContextWindow:      contextWindow,
				Effort:             effort,
				ServiceTier:        tier,
				EstimatedCostUSD:   costs[i],
			}
			if i == 0 {
				ev.TTFTMs = wholeCount(meta.FirstTokenMs)
				if raw, err := json.Marshal(meta.Usage); err == nil {
					ev.RawUsageJSON = string(raw)
				}
			}
			bundle.Usage = append(bundle.Usage, ev)

			sess.APICallCount++
			sess.InputTokens += ev.InputTokens
			sess.CachedInputTokens += ev.CachedInputTokens
			sess.CacheWrite5mTokens += ev.CacheWrite5mTokens
			sess.OutputTokens += ev.OutputTokens
			sess.ReasoningTokens += ev.ReasoningTokens
			sess.EstimatedCostUSD += ev.EstimatedCostUSD
			th.modelUse[resolved] += q.in + q.out
		}
	}
	if err := mRows.Err(); err != nil {
		return nil, err
	}

	for _, id := range order {
		th := threads[id]
		sess := th.sess
		if th.ordinal == 0 {
			continue // a thread with no conversation yet
		}
		sess.MessageCount = th.ordinal
		sess.ToolCallCount = th.toolOrdinal
		if th.endedMs > 0 {
			t := msToTime(th.endedMs)
			sess.EndedAt = &t
		}
		if th.hasReported {
			v := th.reported
			sess.ReportedCostUSD = &v
		}
		sess.ModelPrimary = th.model
		var best int64 = -1
		for m, n := range th.modelUse {
			if m != "" && (n > best || (n == best && m < sess.ModelPrimary)) {
				best, sess.ModelPrimary = n, m
			}
		}
		if sess.Title == "" && strings.TrimSpace(th.firstUser) != "" {
			sess.Title = truncateTitle(th.firstUser, 100)
		}
		if sess.Title == "" {
			sess.Title = "Skishes " + id
		}
		if len(th.providers) > 0 {
			var meta map[string]any
			if sess.MetadataJSON == "" || json.Unmarshal([]byte(sess.MetadataJSON), &meta) != nil {
				meta = map[string]any{}
			}
			providers := make([]string, 0, len(th.providers))
			for p := range th.providers {
				providers = append(providers, p)
			}
			slices.Sort(providers)
			meta["providers"] = providers
			sess.MetadataJSON = marshalUnescaped(meta)
		}
		bundle.Sessions = append(bundle.Sessions, *sess)
	}
	return bundle, nil
}
