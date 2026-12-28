package agents

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kylesnowschwartz/agent-ouija/internal/pat"
	"github.com/kylesnowschwartz/agent-ouija/jsonl"
)

// SubagentMeta is a lightweight subagent record built from file metadata
// alone: directory listing, the JSONL's first line, and the .meta.json
// sidecar. No chunk pipeline, no full parse.
type SubagentMeta struct {
	ID          string    // hex UUID from the agent-{id}.jsonl filename
	AgentType   string    // from the .meta.json sidecar ("Explore", "rb-worker", ...)
	Description string    // from the .meta.json sidecar (human task name)
	Model       string    // newest assistant entry's message.model within the bounded tail; "" when none seen yet
	FirstTime   time.Time // first entry's timestamp; zero when unparseable
	ModTime     time.Time // transcript file mtime
	Size        int64     // transcript file size in bytes

	// Finished is the sidecar's "finished" key. It is true once the run
	// has ended on its own (normally, refused, or failed). It is false
	// while the run is in progress, when the sidecar is missing, and when
	// the user stopped the run. Claude Code removes the key when a
	// finished agent receives a follow-up message and sets it again when
	// that run ends.
	//
	// Finished, StoppedByUser and Interrupted combine as follows:
	//   - Finished alone: the latest run ended on its own.
	//   - StoppedByUser and Interrupted, Finished false: the user stopped
	//     the latest run and nothing has run since.
	//   - StoppedByUser and Finished, Interrupted false: the user stopped
	//     an earlier run, and a later run ended on its own.
	Finished bool

	// StoppedByUser is the sidecar's "stoppedByUser" key. Claude Code
	// sets it when the user stops the agent and keeps it when the agent
	// runs again, so it is true for an agent the user stopped at any
	// time, not only for one that is stopped now. It is false when the
	// key or the sidecar is missing.
	StoppedByUser bool

	// Interrupted is true when the last parseable entry in the bounded
	// transcript tail is a user entry whose text starts with
	// "[Request interrupted by user" (string content or text blocks).
	// Any later assistant or tool line makes it false.
	Interrupted bool
}

// ScanSubagentMeta scans {session}/subagents/ for agent transcripts and
// returns metadata-only records. Warmup agents, compact agents
// ("acompact*"), and empty files are filtered — matching DiscoverSubagents'
// filtering — but nothing is parsed beyond each file's first line.
//
// This is a DIFFERENT algorithm from DiscoverSubagents, on purpose: the
// full-parse variant runs every subagent JSONL through the chunk pipeline,
// which is far too slow for callers on a sub-second tick (tail-claude-hud
// invokes this every ~300ms). Status/duration heuristics built on ModTime
// stay caller-side.
//
// Ordering is part of the contract: results come back in directory-name
// (lexical) order, stable across calls for an unchanged directory.
// tail-claude-hud assigns display colors by slice position, so a reorder
// would visibly reshuffle agent colors between ticks.
//
// Ported from tail-claude-hud@f6959f1 internal/gather/gather.go
// discoverSubagents, with the display-name and status policy removed.
func ScanSubagentMeta(sessionPath string) []SubagentMeta {
	dir := filepath.Dir(sessionPath)
	base := strings.TrimSuffix(filepath.Base(sessionPath), ".jsonl")
	subagentsDir := filepath.Join(dir, base, "subagents")

	entries, err := os.ReadDir(subagentsDir)
	if err != nil {
		return nil
	}

	var agents []SubagentMeta
	for _, de := range entries {
		if de.IsDir() {
			continue
		}
		name := de.Name()
		if !strings.HasPrefix(name, "agent-") || !strings.HasSuffix(name, ".jsonl") {
			continue
		}

		agentID := strings.TrimPrefix(name, "agent-")
		agentID = strings.TrimSuffix(agentID, ".jsonl")

		// Filter compact agents (context compaction artifacts).
		if strings.HasPrefix(agentID, "acompact") {
			continue
		}

		info, err := de.Info()
		if err != nil || info.Size() == 0 {
			continue
		}

		// Filter warmup agents and parse the first-entry timestamp.
		first := scanFirstEntry(filepath.Join(subagentsDir, name))
		if first.isWarmup {
			continue
		}

		meta := readSidecarMeta(filepath.Join(subagentsDir, "agent-"+agentID+".meta.json"))
		tail := scanTail(filepath.Join(subagentsDir, name))

		agents = append(agents, SubagentMeta{
			ID:            agentID,
			AgentType:     meta.agentType,
			Description:   meta.description,
			Model:         tail.model,
			FirstTime:     first.timestamp,
			ModTime:       info.ModTime(),
			Size:          info.Size(),
			Finished:      meta.finished,
			StoppedByUser: meta.stoppedByUser,
			Interrupted:   tail.interrupted,
		})
	}

	return agents
}

// modelScanBytes bounds scanTail's reverse read. The model appears on
// every assistant entry, so the newest one sits within the last few entries;
// 32 KiB keeps the per-tick cost flat regardless of transcript size.
const modelScanBytes = 32 * 1024

// tailInfo holds what scanTail reads from a transcript's bounded tail.
type tailInfo struct {
	model       string
	interrupted bool
}

// scanTail reads the bounded tail of a subagent transcript in one reverse
// pass. model is the message.model of the newest assistant entry, or ""
// when none is present (e.g. the agent has not produced an assistant turn
// yet). The sidecar meta.json carries no model field, and the spawning
// tool_use input's model param is absent unless the caller overrode it —
// the transcript is the only authoritative source. interrupted reports
// whether the newest parseable entry is a user interruption.
func scanTail(path string) tailInfo {
	var info tailInfo
	first := true
	_ = jsonl.ReverseScan(path, modelScanBytes, func(line []byte) bool {
		var entry struct {
			Type    string `json:"type"`
			Message struct {
				Model   string          `json:"model"`
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(line, &entry) != nil {
			return true
		}
		if first {
			first = false
			info.interrupted = entry.Type == "user" && isInterruption(entry.Message.Content)
		}
		if entry.Type == "assistant" && entry.Message.Model != "" {
			info.model = entry.Message.Model
			return false
		}
		return true
	})
	return info
}

// isInterruption reports whether user message content (a JSON string or
// an array of content blocks) has a text starting with pat.InterruptedPrefix.
func isInterruption(content json.RawMessage) bool {
	var text string
	if json.Unmarshal(content, &text) == nil {
		return strings.HasPrefix(text, pat.InterruptedPrefix)
	}
	var blocks []pat.TextBlockJSON
	if json.Unmarshal(content, &blocks) != nil {
		return false
	}
	for _, b := range blocks {
		if b.Type == "text" && strings.HasPrefix(b.Text, pat.InterruptedPrefix) {
			return true
		}
	}
	return false
}

// firstEntryInfo holds the parsed results from a subagent JSONL's first line.
type firstEntryInfo struct {
	isWarmup  bool
	timestamp time.Time
}

// scanFirstEntry reads only the first line of a subagent JSONL file and
// returns the warmup status and timestamp. Returns a zero-value
// firstEntryInfo on any read or parse error.
func scanFirstEntry(path string) firstEntryInfo {
	line := readFirstLine(path)
	if line == nil {
		return firstEntryInfo{}
	}

	var entry struct {
		Timestamp string `json:"timestamp"`
		Message   struct {
			Content json.RawMessage `json:"content"`
		} `json:"message"`
	}
	if err := json.Unmarshal(line, &entry); err != nil {
		return firstEntryInfo{}
	}

	var content string
	isWarmup := false
	if err := json.Unmarshal(entry.Message.Content, &content); err == nil {
		isWarmup = content == "Warmup"
	}

	ts, _ := time.Parse(time.RFC3339, entry.Timestamp)
	return firstEntryInfo{
		isWarmup:  isWarmup,
		timestamp: ts,
	}
}

// sidecarMeta holds the parsed fields from a .meta.json sidecar file.
type sidecarMeta struct {
	agentType     string
	description   string
	finished      bool
	stoppedByUser bool
}

// readSidecarMeta reads a .meta.json sidecar file. Returns a zero
// sidecarMeta when the file is missing, empty, or unparseable.
func readSidecarMeta(path string) sidecarMeta {
	data, err := os.ReadFile(path)
	if err != nil {
		return sidecarMeta{}
	}
	var meta struct {
		AgentType     string `json:"agentType"`
		Description   string `json:"description"`
		Finished      bool   `json:"finished"`
		StoppedByUser bool   `json:"stoppedByUser"`
	}
	if json.Unmarshal(data, &meta) != nil {
		return sidecarMeta{}
	}
	return sidecarMeta{
		agentType:     meta.AgentType,
		description:   meta.Description,
		finished:      meta.Finished,
		stoppedByUser: meta.StoppedByUser,
	}
}

// readFirstLine opens a file and returns its first newline-terminated line.
// Returns nil when the file is missing, empty, or unreadable.
func readFirstLine(path string) []byte {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()

	buf := make([]byte, 4096)
	n, _ := f.Read(buf)
	if n == 0 {
		return nil
	}

	line := buf[:n]
	for i, b := range line {
		if b == '\n' {
			line = line[:i]
			break
		}
	}
	return line
}
