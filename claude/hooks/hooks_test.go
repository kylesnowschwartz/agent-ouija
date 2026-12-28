package hooks

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestDecode(t *testing.T) {
	doc := `{"hook_event_name":"PermissionRequest","session_id":"s1","cwd":"/proj","tool_name":"Bash","tool_input":{"command":"ls"},"future_field":42}`
	p, err := Decode(strings.NewReader(doc))
	if err != nil {
		t.Fatal(err)
	}
	if p.HookEventName != "PermissionRequest" || p.SessionID != "s1" || p.CWD != "/proj" || p.ToolName != "Bash" {
		t.Errorf("Decode = %+v", p)
	}
	if string(p.ToolInput) != `{"command":"ls"}` {
		t.Errorf("ToolInput not preserved: %s", p.ToolInput)
	}
	// Raw must carry unmodeled fields.
	if !strings.Contains(string(p.Raw), "future_field") {
		t.Error("Raw does not preserve unmodeled fields")
	}
}

func TestDecode_SubagentHook(t *testing.T) {
	doc := `{"hook_event_name":"PostToolUse","session_id":"parent-s1","agent_id":"a2a8ce650582eee46","agent_type":"general-purpose","tool_name":"Read"}`
	p, err := Decode(strings.NewReader(doc))
	if err != nil {
		t.Fatal(err)
	}
	if p.AgentID != "a2a8ce650582eee46" || p.AgentType != "general-purpose" {
		t.Errorf("agent fields = %q, %q", p.AgentID, p.AgentType)
	}
	if p.SessionID != "parent-s1" {
		t.Errorf("SessionID = %q, want parent session", p.SessionID)
	}
	if !p.IsSubagent() {
		t.Error("IsSubagent = false for subagent hook")
	}
}

func TestDecode_MainSessionHookHasNoAgent(t *testing.T) {
	doc := `{"hook_event_name":"PostToolUse","session_id":"s1","tool_name":"Read"}`
	p, err := Decode(strings.NewReader(doc))
	if err != nil {
		t.Fatal(err)
	}
	if p.AgentID != "" || p.AgentType != "" {
		t.Errorf("agent fields = %q, %q, want empty", p.AgentID, p.AgentType)
	}
	if p.IsSubagent() {
		t.Error("IsSubagent = true for main-session hook")
	}
}

func TestDecode_BackgroundTasksAbsentVsEmpty(t *testing.T) {
	tests := []struct {
		name    string
		doc     string
		wantNil bool
	}{
		{"key absent", `{"hook_event_name":"Stop","session_id":"s1","stop_hook_active":false}`, true},
		{"key null", `{"hook_event_name":"Stop","session_id":"s1","background_tasks":null,"session_crons":null}`, true},
		{"present and empty", `{"hook_event_name":"Stop","session_id":"s1","background_tasks":[],"session_crons":[]}`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, err := Decode(strings.NewReader(tt.doc))
			if err != nil {
				t.Fatal(err)
			}
			if got := p.BackgroundTasks == nil; got != tt.wantNil {
				t.Errorf("BackgroundTasks == nil is %v, want %v", got, tt.wantNil)
			}
			if got := p.SessionCrons == nil; got != tt.wantNil {
				t.Errorf("SessionCrons == nil is %v, want %v", got, tt.wantNil)
			}
			if len(p.BackgroundTasks) != 0 || len(p.SessionCrons) != 0 {
				t.Errorf("got %d tasks and %d crons, want none", len(p.BackgroundTasks), len(p.SessionCrons))
			}
		})
	}
}

func TestDecode_BackgroundTasks(t *testing.T) {
	const subagent = `{"id":"a9de070bc47af3cd6","type":"subagent","status":"running","description":"Sleep 8 seconds","agent_type":"general-purpose"}`
	const shell = `{"id":"bfpn0539a","type":"shell","status":"running","description":"Sleep for 12 seconds","command":"sleep 12"}`
	const unknown = `{"id":"w1","type":"future_kind","status":"paused","description":"later","extra":{"n":1}}`
	const mistyped = `{"id":"m1","type":"shell","status":"running","description":{"text":"nested"},"command":"sleep 1"}`

	doc := `{"hook_event_name":"SubagentStop","session_id":"s1","agent_id":"aacdc6c2ad867851c","stop_hook_active":false,` +
		`"last_assistant_message":"done","background_tasks":[` + subagent + `,` + shell + `,` + unknown + `,` + mistyped + `,"not an object"]}`
	p, err := Decode(strings.NewReader(doc))
	if err != nil {
		t.Fatal(err)
	}
	if p.LastAssistantMessage != "done" {
		t.Errorf("LastAssistantMessage = %q, want done", p.LastAssistantMessage)
	}

	want := []BackgroundTask{
		{ID: "a9de070bc47af3cd6", Type: "subagent", Status: "running", Description: "Sleep 8 seconds", AgentType: "general-purpose", Raw: json.RawMessage(subagent)},
		{ID: "bfpn0539a", Type: "shell", Status: "running", Description: "Sleep for 12 seconds", Command: "sleep 12", Raw: json.RawMessage(shell)},
		// An unknown type decodes like any other; its extra key stays in Raw.
		{ID: "w1", Type: "future_kind", Status: "paused", Description: "later", Raw: json.RawMessage(unknown)},
		// A key of an unexpected JSON type stays zero; the rest decodes.
		{ID: "m1", Type: "shell", Status: "running", Command: "sleep 1", Raw: json.RawMessage(mistyped)},
		{Raw: json.RawMessage(`"not an object"`)},
	}
	if !reflect.DeepEqual(p.BackgroundTasks, want) {
		t.Errorf("BackgroundTasks =\n%+v\nwant\n%+v", p.BackgroundTasks, want)
	}
}

func TestDecode_SessionCrons(t *testing.T) {
	const cron = `{"id":"98aa26ae","schedule":"0 9 * * *","recurring":true,"prompt":"say hello","next_fire_at":1798489800000,"extra":"kept"}`
	doc := `{"hook_event_name":"Stop","session_id":"s1","background_tasks":[],"session_crons":[` + cron + `,{"id":7}]}`
	p, err := Decode(strings.NewReader(doc))
	if err != nil {
		t.Fatal(err)
	}
	want := []SessionCron{
		{ID: "98aa26ae", Schedule: "0 9 * * *", Recurring: true, Prompt: "say hello", NextFireAt: 1798489800000, Raw: json.RawMessage(cron)},
		{Raw: json.RawMessage(`{"id":7}`)},
	}
	if !reflect.DeepEqual(p.SessionCrons, want) {
		t.Errorf("SessionCrons =\n%+v\nwant\n%+v", p.SessionCrons, want)
	}
}

func TestDecode_ToolFailureFields(t *testing.T) {
	doc := `{"hook_event_name":"PostToolUseFailure","session_id":"s1","tool_name":"Bash","tool_use_id":"toolu_01QJ64D2YmpUv3hxksLpj7Pd","error":"Exit code 1","is_interrupt":true}`
	p, err := Decode(strings.NewReader(doc))
	if err != nil {
		t.Fatal(err)
	}
	if p.ToolUseID != "toolu_01QJ64D2YmpUv3hxksLpj7Pd" {
		t.Errorf("ToolUseID = %q", p.ToolUseID)
	}
	if !p.IsInterrupt {
		t.Error("IsInterrupt = false, want true")
	}
}

func TestDecode_NotificationType(t *testing.T) {
	doc := `{"hook_event_name":"Notification","session_id":"s1","message":"Claude is waiting for your input","notification_type":"idle_prompt"}`
	p, err := Decode(strings.NewReader(doc))
	if err != nil {
		t.Fatal(err)
	}
	if p.NotificationType != "idle_prompt" {
		t.Errorf("NotificationType = %q, want idle_prompt", p.NotificationType)
	}
}

func TestDecode_Invalid(t *testing.T) {
	if _, err := Decode(strings.NewReader(`{`)); err == nil {
		t.Error("expected error for invalid JSON")
	}
}

func TestEffectiveSessionID(t *testing.T) {
	if got := (Payload{SessionID: "explicit"}).EffectiveSessionID(); got != "explicit" {
		t.Errorf("got %q, want explicit", got)
	}

	t.Setenv("CLAUDE_CODE_SESSION_ID", "from-env")
	if got := (Payload{}).EffectiveSessionID(); got != "from-env" {
		t.Errorf("got %q, want from-env (env fallback)", got)
	}
}

func TestSessionStartOutputShape(t *testing.T) {
	out := NewSessionStartOutput("proj · main")
	if out.HookSpecificOutput.HookEventName != "SessionStart" {
		t.Error("event name not pre-filled")
	}
	if out.HookSpecificOutput.SessionTitle != "proj · main" {
		t.Error("title not set")
	}
}
