// Package hooks defines the stdin payload and stdout output shapes for
// Claude Code hook events.
//
// Claude Code pipes a JSON document to a hook command's stdin. The exact
// field set varies by event; Payload models the common superset with
// snake_case JSON tags (hook payloads are snake_case, unlike the camelCase
// native transcript fields — never mix the two conventions in one struct).
// The raw document is preserved so callers can reach unmodeled fields
// without a library release.
package hooks

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
)

// Payload is the common superset of fields Claude Code sends to hook
// commands on stdin. Fields not applicable to a given event are zero.
type Payload struct {
	// HookEventName is the canonical event discriminator, e.g.
	// "PreToolUse", "PostToolUse", "PermissionRequest", "SessionStart",
	// "Stop", "Notification", "UserPromptSubmit".
	HookEventName string `json:"hook_event_name"`

	SessionID      string `json:"session_id"`
	TranscriptPath string `json:"transcript_path"`
	CWD            string `json:"cwd"`
	PermissionMode string `json:"permission_mode"`

	// Tool events.
	ToolName     string          `json:"tool_name"`
	ToolInput    json.RawMessage `json:"tool_input"`
	ToolResponse json.RawMessage `json:"tool_response"`

	// ToolUseID is the tool call's id (e.g.
	// "toolu_01QJ64D2YmpUv3hxksLpj7Pd"), set on PreToolUse, PostToolUse
	// and PostToolUseFailure. The events of one call share the same id.
	ToolUseID string `json:"tool_use_id"`

	// IsInterrupt is sent on PostToolUseFailure: true when an interrupt
	// ended the call, false when the tool failed on its own.
	IsInterrupt bool `json:"is_interrupt"`

	// SessionStart: "startup", "resume", "clear", or "compact".
	Source string `json:"source"`

	// UserPromptSubmit.
	Prompt string `json:"prompt"`

	// Notification.
	Message string `json:"message"`

	// NotificationType names the kind of Notification, e.g. "idle_prompt"
	// or "permission_prompt".
	NotificationType string `json:"notification_type"`

	// AgentID and AgentType are set only on hooks fired inside a subagent
	// (e.g. "a2a8ce650582eee46" and "general-purpose"). Those hooks carry
	// the parent session's session_id; both are empty for main-session
	// hooks.
	AgentID   string `json:"agent_id"`
	AgentType string `json:"agent_type"`

	// Stop / SubagentStop.
	StopHookActive bool `json:"stop_hook_active"`

	// LastAssistantMessage is the text of the assistant message that
	// ended the turn, set on Stop and SubagentStop.
	LastAssistantMessage string `json:"last_assistant_message"`

	// BackgroundTasks is the session's background work at the moment of a
	// Stop or SubagentStop. It is nil when the payload has no
	// background_tasks key (Claude Code versions that do not send it, and
	// every other event), and non-nil and empty when the key is present
	// with no entries: nothing is running in the background.
	BackgroundTasks []BackgroundTask `json:"background_tasks"`

	// SessionCrons is the session's scheduled tasks at the moment of a
	// Stop or SubagentStop. Nil and empty differ as for BackgroundTasks.
	SessionCrons []SessionCron `json:"session_crons"`

	// Raw is the complete JSON document as received, for fields this
	// struct does not model. Populated by Decode; ignored by Marshal.
	Raw json.RawMessage `json:"-"`
}

// BackgroundTask is one entry of a payload's background_tasks array: a
// piece of work the session started that runs outside the turn.
//
// Decoding an entry never fails: a field of an unexpected JSON type stays
// zero, and Raw holds the entry either way.
type BackgroundTask struct {
	// ID is the task's id. A subagent's id equals the agent_id of its
	// hooks (e.g. "a9de070bc47af3cd6"); a shell's id is a short token
	// (e.g. "bfpn0539a").
	ID string `json:"id"`

	// Type is Claude Code's label for the kind of work: "subagent",
	// "shell", "monitor". Claude Code sends other labels too; a caller
	// reads an unlisted label as a kind it does not know.
	Type string `json:"type"`

	// Status is Claude Code's state label, e.g. "running".
	Status string `json:"status"`

	// Description is the task's one-line summary.
	Description string `json:"description"`

	// Command is the shell command line; set on shell entries.
	Command string `json:"command"`

	// AgentType is the subagent's type (e.g. "general-purpose"); set on
	// subagent entries.
	AgentType string `json:"agent_type"`

	// Raw is the entry as received, for keys this struct does not model.
	// Populated by decoding; ignored by Marshal.
	Raw json.RawMessage `json:"-"`
}

// UnmarshalJSON decodes the modeled keys and keeps the entry in Raw.
func (t *BackgroundTask) UnmarshalJSON(data []byte) error {
	type fields BackgroundTask
	var f fields
	// A type mismatch leaves that field zero and decodes the rest.
	_ = json.Unmarshal(data, &f)
	*t = BackgroundTask(f)
	t.Raw = bytes.Clone(data)
	return nil
}

// SessionCron is one entry of a payload's session_crons array: a task
// scheduled in the session that submits a prompt when it fires.
//
// Decoding an entry never fails: a field of an unexpected JSON type stays
// zero, and Raw holds the entry either way.
type SessionCron struct {
	// ID is the scheduled task's id (e.g. "98aa26ae").
	ID string `json:"id"`

	// Schedule is the cron expression, e.g. "0 9 * * *".
	Schedule string `json:"schedule"`

	// Recurring is true for a task that fires on every match of Schedule
	// and false for one that fires once.
	Recurring bool `json:"recurring"`

	// Prompt is the text submitted when the task fires.
	Prompt string `json:"prompt"`

	// NextFireAt is the next fire time in Unix milliseconds.
	NextFireAt int64 `json:"next_fire_at"`

	// Raw is the entry as received, for keys this struct does not model.
	// Populated by decoding; ignored by Marshal.
	Raw json.RawMessage `json:"-"`
}

// UnmarshalJSON decodes the modeled keys and keeps the entry in Raw.
func (c *SessionCron) UnmarshalJSON(data []byte) error {
	type fields SessionCron
	var f fields
	// A type mismatch leaves that field zero and decodes the rest.
	_ = json.Unmarshal(data, &f)
	*c = SessionCron(f)
	c.Raw = bytes.Clone(data)
	return nil
}

// Decode reads a hook payload from r (conventionally os.Stdin), preserving
// the raw bytes in Payload.Raw.
func Decode(r io.Reader) (Payload, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return Payload{}, err
	}
	var p Payload
	if err := json.Unmarshal(data, &p); err != nil {
		return Payload{}, err
	}
	p.Raw = data
	return p, nil
}

// EffectiveSessionID returns the payload's session_id, falling back to the
// CLAUDE_CODE_SESSION_ID environment variable when the payload omits it.
// Some hook invocations arrive with an empty session_id; without the
// fallback, session-keyed side effects (breadcrumbs, registries) silently
// no-op.
func (p Payload) EffectiveSessionID() string {
	if p.SessionID != "" {
		return p.SessionID
	}
	return os.Getenv("CLAUDE_CODE_SESSION_ID")
}

// IsSubagent reports whether the hook fired inside a subagent rather than
// the main session.
func (p Payload) IsSubagent() bool {
	return p.AgentID != ""
}

// TerminalSequenceOutput is a hook-output document carrying a raw terminal
// escape sequence. terminalSequence is a top-level hook-output field
// (Claude Code 2.1.141+) written directly to the terminal — used for
// bells and OSC desktop notifications.
type TerminalSequenceOutput struct {
	TerminalSequence string `json:"terminalSequence"`
}

// SessionStartOutput is the SessionStart hook-output document. sessionTitle
// (Claude Code 2.1.152+) sets the terminal session title; Claude Code
// honors it only when the session source is "startup" or "resume".
type SessionStartOutput struct {
	HookSpecificOutput struct {
		HookEventName string `json:"hookEventName"`
		SessionTitle  string `json:"sessionTitle"`
	} `json:"hookSpecificOutput"`
}

// NewSessionStartOutput builds a SessionStartOutput with the event name
// pre-filled.
func NewSessionStartOutput(title string) SessionStartOutput {
	var out SessionStartOutput
	out.HookSpecificOutput.HookEventName = "SessionStart"
	out.HookSpecificOutput.SessionTitle = title
	return out
}
