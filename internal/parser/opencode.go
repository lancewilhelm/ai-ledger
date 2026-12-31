package parser

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/lancewilhelm/ai-ledger/internal/protocol"
	"github.com/lancewilhelm/ai-ledger/internal/store"
	_ "modernc.org/sqlite"
)

// openCodeAliases maps the bare model aliases that OpenCode providers such as
// claude-agent report (they mirror Claude Code's --model aliases) to the current
// Claude model IDs, so their usage can be priced at API-equivalent rates.
var openCodeAliases = map[string]string{
	"opus":   "claude-opus-5-5",
	"sonnet": "claude-sonnet-5-5",
	"haiku":  "claude-haiku-5-5",
	"fable":  "claude-fable-5-2",
	"best":   "claude-opus-5-5",
}

var openCodeAliasSuffix = regexp.MustCompile(`\[[^\]]*\]$`) // e.g. "opus[1m]"

type openCodeModel struct {
	ID         string `json:"id"`
	ProviderID string `json:"providerID"`
	Variant    string `json:"variant"`
}

// openCodeModelName turns OpenCode's {providerID, id} pair into the model name the
// ledger records. Known Claude aliases become real Claude IDs; anything else keeps
// its provider prefix, which the pricing calculator strips when it looks up rates.
func openCodeModelName(m openCodeModel) string {
	id := strings.TrimSpace(m.ID)
	if id == "" {
		return ""
	}
	bare := strings.ToLower(openCodeAliasSuffix.ReplaceAllString(id, ""))
	if canon, ok := openCodeAliases[bare]; ok {
		return canon
	}
	if m.ProviderID == "" || strings.Contains(id, "/") {
		return id
	}
	return m.ProviderID + "/" + id
}

type openCodeMessageData struct {
	Time struct {
		Created    int64 `json:"created"`
		FirstToken int64 `json:"firstToken"`
		Completed  int64 `json:"completed"`
	} `json:"time"`
	Agent  string        `json:"agent"`
	Model  openCodeModel `json:"model"`
	Text   string        `json:"text"`
	Finish string        `json:"finish"`
	Cost   float64       `json:"cost"`
	Tokens *struct {
		Input     int64 `json:"input"`
		Output    int64 `json:"output"`
		Reasoning int64 `json:"reasoning"`
		Cache     struct {
			Read  int64 `json:"read"`
			Write int64 `json:"write"`
		} `json:"cache"`
	} `json:"tokens"`
}

type openCodePartData struct {
	Type  string `json:"type"`
	ID    string `json:"id"`
	Name  string `json:"name"`
	Text  string `json:"text"`
	State struct {
		Status  string          `json:"status"`
		Input   json.RawMessage `json:"input"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		Error string `json:"error"`
	} `json:"state"`
	Time struct {
		Created   int64 `json:"created"`
		Ran       int64 `json:"ran"`
		Completed int64 `json:"completed"`
	} `json:"time"`
}

func (r *Registry) parseOpenCode(ctx context.Context, in FileInput) (*store.ParsedFileBundle, error) {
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

	bundle := &store.ParsedFileBundle{}

	projectNames := make(map[string]string)
	if pRows, err := db.QueryContext(ctx, `SELECT id, COALESCE(name, '') FROM project`); err == nil {
		for pRows.Next() {
			var id, name string
			if pRows.Scan(&id, &name) == nil && name != "" {
				projectNames[id] = name
			}
		}
		pRows.Close()
	}

	sRows, err := db.QueryContext(ctx, `
		SELECT id, COALESCE(project_id, ''), COALESCE(parent_id, ''), COALESCE(directory, ''),
			COALESCE(title, ''), COALESCE(agent, ''), COALESCE(model, ''), COALESCE(cost, 0),
			time_created, time_updated
		FROM session_v2
		ORDER BY time_created ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("query opencode sessions: %w", err)
	}
	sessionMap := make(map[string]int)
	for sRows.Next() {
		var (
			ocID, projectID, parentID, dir, title, agent, modelJSON string
			cost                                                    float64
			created, updated                                        int64
		)
		if err := sRows.Scan(&ocID, &projectID, &parentID, &dir, &title, &agent, &modelJSON, &cost, &created, &updated); err != nil {
			sRows.Close()
			return nil, err
		}
		var m openCodeModel
		_ = json.Unmarshal([]byte(modelJSON), &m)
		sid := stableID("sess", in.DeviceID, protocol.SourceOpenCode, ocID)
		parentSID := ""
		if parentID != "" {
			parentSID = stableID("sess", in.DeviceID, protocol.SourceOpenCode, parentID)
		}
		projectName := projectNames[projectID]
		if projectName == "" {
			projectName = deriveProjectName(dir)
		}
		if title == "" {
			title = "OpenCode " + ocID
		}
		var ended *time.Time
		if t := msToTime(updated); !t.IsZero() {
			ended = &t
		}
		var reported *float64
		if cost > 0 {
			v := cost
			reported = &v
		}
		sessionMap[ocID] = len(bundle.Sessions)
		bundle.Sessions = append(bundle.Sessions, protocol.SessionSummary{
			ID:              sid,
			NativeID:        ocID,
			DeviceID:        in.DeviceID,
			Harness:         protocol.SourceOpenCode,
			SourceFileID:    in.FileID,
			ProjectPath:     dir,
			ProjectName:     projectName,
			Title:           title,
			ModelPrimary:    openCodeModelName(m),
			ParentSessionID: parentSID,
			IsSidechain:     parentID != "",
			Originator:      agent,
			StartedAt:       msToTime(created),
			EndedAt:         ended,
			ReportedCostUSD: reported,
		})
	}
	sRows.Close()
	if err := sRows.Err(); err != nil {
		return nil, err
	}

	// Parts carry the text, reasoning, and tool calls of each message.
	type msgParts struct {
		text, thinking []string
		tools          []openCodePartData
	}
	parts := make(map[string]*msgParts)
	if ptRows, err := db.QueryContext(ctx, `SELECT message_id, data FROM session_part ORDER BY session_id, message_id, ordinal`); err == nil {
		for ptRows.Next() {
			var msgID, data string
			if ptRows.Scan(&msgID, &data) != nil {
				continue
			}
			var p openCodePartData
			if json.Unmarshal([]byte(data), &p) != nil {
				continue
			}
			mp := parts[msgID]
			if mp == nil {
				mp = &msgParts{}
				parts[msgID] = mp
			}
			switch p.Type {
			case "text":
				if strings.TrimSpace(p.Text) != "" {
					mp.text = append(mp.text, p.Text)
				}
			case "reasoning":
				if strings.TrimSpace(p.Text) != "" {
					mp.thinking = append(mp.thinking, p.Text)
				}
			case "tool":
				mp.tools = append(mp.tools, p)
			}
		}
		ptRows.Close()
	}

	mRows, err := db.QueryContext(ctx, `
		SELECT id, session_id, type, time_created, data
		FROM session_message
		WHERE type IN ('user', 'assistant')
		ORDER BY session_id, seq
	`)
	if err != nil {
		return nil, fmt.Errorf("query opencode messages: %w", err)
	}
	defer mRows.Close()

	ordPerSession := make(map[string]int)
	tcOrdPerSession := make(map[string]int)
	modelTokens := make(map[string]map[string]int64)
	for mRows.Next() {
		var (
			mID, ocSID, role, data string
			createdMs              int64
		)
		if mRows.Scan(&mID, &ocSID, &role, &createdMs, &data) != nil {
			continue
		}
		sIdx, ok := sessionMap[ocSID]
		if !ok {
			continue
		}
		sess := &bundle.Sessions[sIdx]
		var md openCodeMessageData
		_ = json.Unmarshal([]byte(data), &md)
		if md.Time.Created > 0 {
			createdMs = md.Time.Created
		}
		ts := msToTime(createdMs)
		tsPtr := &ts
		if !ts.IsZero() && (sess.EndedAt == nil || ts.After(*sess.EndedAt)) {
			t := ts
			sess.EndedAt = &t
		}

		mp := parts[mID]
		if mp == nil {
			mp = &msgParts{}
		}
		model := openCodeModelName(md.Model)
		if model == "" {
			model = sess.ModelPrimary
		}

		content := md.Text
		if content == "" {
			content = strings.Join(mp.text, "\n\n")
		}
		var durationMs int64
		if md.Time.Completed > createdMs && createdMs > 0 {
			durationMs = md.Time.Completed - createdMs
		}
		ord := ordPerSession[sess.ID]
		ordPerSession[sess.ID]++
		msgRecID := stableID("msg", sess.ID, fmt.Sprintf("%d", ord), mID)
		msgModel := ""
		if role == "assistant" {
			msgModel = model
		}
		bundle.Messages = append(bundle.Messages, protocol.MessageRecord{
			ID:              msgRecID,
			SessionID:       sess.ID,
			Ordinal:         ord,
			NativeMessageID: mID,
			Role:            role,
			Model:           msgModel,
			ContentText:     content,
			ThinkingText:    strings.Join(mp.thinking, "\n\n"),
			StopReason:      md.Finish,
			Timestamp:       tsPtr,
			DurationMs:      durationMs,
		})

		for _, p := range mp.tools {
			tcOrd := tcOrdPerSession[sess.ID]
			tcOrdPerSession[sess.ID]++
			var out []string
			for _, c := range p.State.Content {
				if c.Text != "" {
					out = append(out, c.Text)
				}
			}
			output := strings.Join(out, "\n")
			if output == "" {
				output = p.State.Error
			}
			tcTS := msToTime(p.Time.Created)
			if tcTS.IsZero() {
				tcTS = ts
			}
			var tcDur int64
			if p.Time.Completed > p.Time.Created && p.Time.Created > 0 {
				tcDur = p.Time.Completed - p.Time.Created
			}
			input := ""
			if len(p.State.Input) > 0 && string(p.State.Input) != "null" {
				input = string(p.State.Input)
			}
			bundle.ToolCalls = append(bundle.ToolCalls, protocol.ToolCallRecord{
				ID:         stableID("tc", sess.ID, fmt.Sprintf("%d", tcOrd), p.ID),
				SessionID:  sess.ID,
				MessageID:  msgRecID,
				Ordinal:    tcOrd,
				CallID:     p.ID,
				ToolName:   p.Name,
				InputJSON:  input,
				OutputText: output,
				Status:     p.State.Status,
				IsError:    p.State.Status == "error",
				Timestamp:  &tcTS,
				DurationMs: tcDur,
			})
		}

		if role == "user" && ord == 0 && strings.HasPrefix(sess.Title, "OpenCode ") && strings.TrimSpace(content) != "" {
			sess.Title = truncateTitle(content, 100)
		}

		if role != "assistant" || md.Tokens == nil {
			continue
		}
		tk := md.Tokens
		if tk.Input == 0 && tk.Output == 0 && tk.Cache.Read == 0 && tk.Cache.Write == 0 {
			continue
		}
		// API-equivalent cost from the rate table. Subscription providers report $0, so
		// OpenCode's own figure is used only when the rate table has no price for the model.
		cost := r.Pricing.EstimateTotalCost(model, tk.Input, tk.Cache.Read, tk.Cache.Write, 0, tk.Output)
		if cost == 0 && md.Cost > 0 {
			cost = md.Cost
		}
		var ttft int64
		if md.Time.FirstToken > createdMs && createdMs > 0 {
			ttft = md.Time.FirstToken - createdMs
		}
		bundle.Usage = append(bundle.Usage, protocol.UsageEventRecord{
			ID:                 stableID("use", sess.ID, mID),
			SessionID:          sess.ID,
			DeviceID:           in.DeviceID,
			Harness:            protocol.SourceOpenCode,
			Model:              model,
			RequestID:          mID,
			Timestamp:          ts,
			InputTokens:        tk.Input,
			CachedInputTokens:  tk.Cache.Read,
			CacheWrite5mTokens: tk.Cache.Write,
			OutputTokens:       tk.Output,
			ReasoningTokens:    tk.Reasoning,
			Effort:             md.Model.Variant,
			EstimatedCostUSD:   cost,
			TTFTMs:             ttft,
		})
		sess.APICallCount++
		sess.InputTokens += tk.Input
		sess.CachedInputTokens += tk.Cache.Read
		sess.CacheWrite5mTokens += tk.Cache.Write
		sess.OutputTokens += tk.Output
		sess.ReasoningTokens += tk.Reasoning
		sess.EstimatedCostUSD += cost
		if modelTokens[sess.ID] == nil {
			modelTokens[sess.ID] = make(map[string]int64)
		}
		modelTokens[sess.ID][model] += tk.Input + tk.Cache.Read + tk.Cache.Write + tk.Output
	}
	if err := mRows.Err(); err != nil {
		return nil, err
	}

	for i := range bundle.Sessions {
		s := &bundle.Sessions[i]
		s.MessageCount = ordPerSession[s.ID]
		s.ToolCallCount = tcOrdPerSession[s.ID]
		// The primary model is the one that used the most tokens, if any were used.
		var best string
		var bestTok int64 = -1
		for m, t := range modelTokens[s.ID] {
			if t > bestTok || (t == bestTok && m < best) {
				best, bestTok = m, t
			}
		}
		if best != "" {
			s.ModelPrimary = best
		}
	}
	return bundle, nil
}
