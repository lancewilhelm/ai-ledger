package parser

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lancewilhelm/ai-ledger/internal/protocol"
	"github.com/lancewilhelm/ai-ledger/internal/store"
	_ "modernc.org/sqlite"
)

// parseAntigravityDB parses native Antigravity IDE / agy CLI conversation SQLite databases
// (~/.gemini/antigravity/conversations/*.db and ~/.gemini/antigravity-cli/conversations/*.db).
// It decodes only the protobuf usage & timing metadata fields from `steps.metadata` and
// model enum mappings from `gen_metadata`.
func (r *Registry) parseAntigravityDB(ctx context.Context, in FileInput) (*store.ParsedFileBundle, error) {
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

	// 1. Read model enum -> name mappings from gen_metadata (protobuf .1.4.1 -> .1.19)
	modelNames := make(map[uint64]string)
	if gmRows, err := db.QueryContext(ctx, `SELECT data FROM gen_metadata`); err == nil {
		wantInts := map[string]bool{".1.4.1": true}
		wantStrs := map[string]bool{".1.19": true}
		for gmRows.Next() {
			var blob []byte
			if gmRows.Scan(&blob) != nil || len(blob) == 0 {
				continue
			}
			ints, strs := decodePBFields(blob, wantInts, wantStrs, 0, "")
			if enumID, ok := ints[".1.4.1"]; ok {
				if name := strings.TrimSpace(strs[".1.19"]); name != "" {
					modelNames[enumID] = name
				}
			}
		}
		gmRows.Close()
	}

	// 2. Read per-step usage & timestamps from steps.metadata
	// Field 9: 9.1 model enum, 9.2 input, 9.3 output, 9.5 cache read, 9.9 thinking
	// Field 1.1: step created epoch seconds; 8.1: step finished epoch seconds
	wantUsage := map[string]bool{
		".1.1": true,
		".8.1": true,
		".9.1": true,
		".9.2": true,
		".9.3": true,
		".9.5": true,
		".9.9": true,
	}

	rows, err := db.QueryContext(ctx, `SELECT idx, metadata FROM steps ORDER BY idx ASC`)
	if err != nil {
		// Not a recognized Antigravity conversation DB
		return &store.ParsedFileBundle{}, nil
	}
	defer rows.Close()

	base := filepath.Base(in.RelPath)
	base = strings.TrimSuffix(base, ".zst")
	nativeID := strings.TrimSuffix(base, filepath.Ext(base))
	sid := stableID("sess", in.DeviceID, protocol.SourceAntigravity, "db:"+nativeID)

	var (
		startedAt   time.Time
		endedAt     time.Time
		usageEvents []protocol.UsageEventRecord
	)
	modelCounts := make(map[string]int)

	for rows.Next() {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var idx int
		var blob []byte
		if rows.Scan(&idx, &blob) != nil || len(blob) == 0 {
			continue
		}
		ints, _ := decodePBFields(blob, wantUsage, nil, 0, "")
		_, hasIn := ints[".9.2"]
		_, hasOut := ints[".9.3"]
		if !hasIn && !hasOut {
			continue
		}
		startSec := int64(ints[".1.1"])
		endSec := int64(ints[".8.1"])
		atSec := endSec
		if atSec == 0 {
			atSec = startSec
		}
		if atSec <= 0 {
			continue
		}
		evTS := time.Unix(atSec, 0).UTC()
		if startedAt.IsZero() || evTS.Before(startedAt) {
			startedAt = evTS
		}
		if evTS.After(endedAt) {
			endedAt = evTS
		}

		var waitMs int64
		if startSec > 0 && endSec >= startSec {
			waitMs = clampWaitMs((endSec - startSec) * 1000)
		}

		model := "unknown"
		if enumID, ok := ints[".9.1"]; ok {
			if nm, found := modelNames[enumID]; found {
				model = nm
			} else {
				model = fmt.Sprintf("antigravity-model-%d", enumID)
			}
		}
		modelCounts[model]++

		inTok := int64(ints[".9.2"])
		cacheRead := int64(ints[".9.5"])
		thinkTok := int64(ints[".9.9"])
		outTok := int64(ints[".9.3"]) + thinkTok
		cost := r.Pricing.EstimateCost(model, inTok, cacheRead, 0, 0, outTok)

		rawJSON, _ := json.Marshal(map[string]any{
			"step_index":        idx,
			"model":             model,
			"input_tokens":      inTok,
			"cache_read_tokens": cacheRead,
			"output_tokens":     outTok,
			"thinking_tokens":   thinkTok,
		})

		usageEvents = append(usageEvents, protocol.UsageEventRecord{
			ID:                stableID("use", sid, fmt.Sprintf("step:%d", idx)),
			SessionID:         sid,
			DeviceID:          in.DeviceID,
			Harness:           protocol.SourceAntigravity,
			Model:             model,
			Timestamp:         evTS,
			InputTokens:       inTok,
			CachedInputTokens: cacheRead,
			OutputTokens:      outTok,
			ReasoningTokens:   thinkTok,
			EstimatedCostUSD:  cost,
			WaitMs:            waitMs,
			RawUsageJSON:      string(rawJSON),
		})
	}

	if len(usageEvents) == 0 {
		return &store.ParsedFileBundle{}, nil
	}

	var inTok, cachedTok, outTok, reasTok int64
	var estCost float64
	for _, u := range usageEvents {
		inTok += u.InputTokens
		cachedTok += u.CachedInputTokens
		outTok += u.OutputTokens
		reasTok += u.ReasoningTokens
		estCost += u.EstimatedCostUSD
	}
	var endedPtr *time.Time
	if !endedAt.IsZero() {
		tCopy := endedAt
		endedPtr = &tCopy
	}

	sess := protocol.SessionSummary{
		ID:                sid,
		NativeID:          nativeID,
		DeviceID:          in.DeviceID,
		Harness:           protocol.SourceAntigravity,
		SourceFileID:      in.FileID,
		Title:             "Antigravity " + nativeID,
		ModelPrimary:      mostFrequentModel(modelCounts),
		Originator:        "Antigravity",
		StartedAt:         startedAt,
		EndedAt:           endedPtr,
		APICallCount:      len(usageEvents),
		InputTokens:       inTok,
		CachedInputTokens: cachedTok,
		OutputTokens:      outTok,
		ReasoningTokens:   reasTok,
		EstimatedCostUSD:  estCost,
	}

	return &store.ParsedFileBundle{
		Sessions: []protocol.SessionSummary{sess},
		Usage:    usageEvents,
	}, nil
}

// decodePBFields walks a raw protobuf wire blob without a schema and extracts varints
// at paths in wantInts and short UTF-8 strings at paths in wantStrs.
func decodePBFields(buf []byte, wantInts, wantStrs map[string]bool, depth int, prefix string) (map[string]uint64, map[string]string) {
	ints := make(map[string]uint64)
	strs := make(map[string]string)
	decodePBInto(buf, wantInts, wantStrs, depth, prefix, ints, strs)
	return ints, strs
}

func decodePBInto(buf []byte, wantInts, wantStrs map[string]bool, depth int, prefix string, ints map[string]uint64, strs map[string]string) {
	i, n := 0, len(buf)
	readVarint := func() (uint64, bool) {
		var val uint64
		var shift uint
		for i < n && shift < 64 {
			b := buf[i]
			i++
			val |= uint64(b&0x7f) << shift
			if b < 0x80 {
				return val, true
			}
			shift += 7
		}
		return 0, false
	}

	for i < n {
		key, ok := readVarint()
		if !ok {
			return
		}
		field := key >> 3
		wire := key & 7
		if field == 0 {
			return
		}
		path := fmt.Sprintf("%s.%d", prefix, field)
		switch wire {
		case 0:
			v, ok := readVarint()
			if !ok {
				return
			}
			if wantInts[path] {
				if _, exists := ints[path]; !exists {
					ints[path] = v
				}
			}
		case 1:
			if i+8 > n {
				return
			}
			i += 8
		case 5:
			if i+4 > n {
				return
			}
			i += 4
		case 2:
			sz, ok := readVarint()
			if !ok || int(sz) < 0 || i+int(sz) > n {
				return
			}
			chunk := buf[i : i+int(sz)]
			i += int(sz)
			if wantStrs != nil && wantStrs[path] && len(chunk) < 80 && utf8.Valid(chunk) {
				if _, exists := strs[path]; !exists {
					strs[path] = string(chunk)
				}
			} else if depth < 3 && (hasPathPrefix(wantInts, path+".") || hasPathPrefix(wantStrs, path+".")) {
				decodePBInto(chunk, wantInts, wantStrs, depth+1, path, ints, strs)
			}
		default:
			return
		}
	}
}

func hasPathPrefix(m map[string]bool, pfx string) bool {
	for k := range m {
		if strings.HasPrefix(k, pfx) {
			return true
		}
	}
	return false
}
