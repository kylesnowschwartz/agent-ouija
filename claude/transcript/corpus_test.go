package transcript_test

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/kylesnowschwartz/agent-ouija/claude/transcript"
	"github.com/kylesnowschwartz/agent-ouija/jsonl"
)

// knownTopLevelKeys is the maintained allowlist of top-level JSONL entry
// keys. Seeded empirically from a 5593-file live corpus (Claude Code
// through 2.1.310, 2026-10). A NEW key appearing here is exactly the
// schema-drift signal this test exists to catch: decide whether the
// library must model it, then add it deliberately.
var knownTopLevelKeys = map[string]bool{
	"advisorModel": true, "agentColor": true, "agentId": true,
	"agentName": true, "agentSetting": true, "aiTitle": true,
	"apiErrorStatus": true, "apiRefusalCategory": true,
	"apiRefusalExplanation": true, "attachment": true,
	"attributionAgent": true, "attributionMcpServer": true,
	"attributionMcpTool": true, "attributionPlugin": true,
	"attributionSkill": true, "compactMetadata": true, "content": true,
	"contextLength": true, "customTitle": true, "cwd": true,
	"direction": true, "durationMs": true, "entrypoint": true,
	"error": true, "fallbackModel": true, "forkedFrom": true,
	"gitBranch": true,
	"hasOutput": true, "hookAdditionalContext": true, "hookCount": true,
	"hookErrors": true, "hookInfos": true, "imagePasteIds": true,
	"interruptedMessageId": true, "isApiErrorMessage": true,
	"isCompactSummary": true, "isMeta": true, "isSidechain": true,
	"isSnapshotUpdate": true, "isVisibleInTranscriptOnly": true,
	"key": true, "lastPrompt": true, "leafUuid": true, "level": true,
	"logicalParentUuid": true, "maxRetries": true, "mcpMeta": true,
	"message": true, "messageCount": true, "messageId": true,
	"mode": true, "operation": true, "origin": true,
	"originalModel": true, "parentLastUuid": true,
	"parentSessionId": true, "parentUuid": true,
	"pendingBackgroundAgentCount": true, "pendingWorkflowCount": true,
	"permissionMode": true, "planContent": true, "prNumber": true,
	"prRepository": true, "prUrl": true, "preventedContinuation": true,
	"promptId": true, "promptSource": true, "queuePriority": true,
	"relocatedCwd": true, "requestId": true, "result": true,
	"retryAttempt": true, "retryInMs": true, "sessionId": true,
	"sessionKind": true, "slug": true, "snapshot": true,
	"sourceToolAssistantUUID": true, "sourceToolUseID": true,
	"stopReason": true, "subtype": true, "timestamp": true,
	"toolDenialKind": true, "toolEndsTurn": true, "toolUseID": true,
	"toolUseResult": true, "trigger": true, "type": true,
	"userType": true, "uuid": true, "version": true,
	"worktreeSession": true,

	// Entry type cost-state contains session cost totals.
	"totalCostUSD": true, "totalAPIDuration": true,
	"totalAPIDurationWithoutRetries": true, "totalToolDuration": true,
	"totalLinesAdded": true, "totalLinesRemoved": true,
	"totalDuration": true, "startTime": true, "modelUsage": true,
	"hasUnknownModelCost": true,

	// Entry type file-history-delta contains snapshot tracking details.
	"trackingPath": true, "snapshotMessageId": true, "backup": true,

	// Entry type queue-operation contains an operation reason and the
	// queued command's delivery identifiers.
	"reason": true, "commandUuid": true, "deliveryId": true,
	"stoppedTaskId": true,

	// Entry type atis-latch contains the latch value.
	"atis": true,

	// Entry type last-prompt contains explicit prompt state.
	"explicit": true,

	// Entry type continued-in contains the destination session identifier.
	"continuedInSessionId": true,

	// Entry type dev-mods contains the session's mod folder.
	"folder": true,

	// Entry type api-request records one API request as a delta against
	// an earlier request (base, keep, tail) plus its parameters.
	"id": true, "base": true, "keep": true, "tail": true,
	"params": true, "querySource": true, "cacheControl": true,
	"requestDigest": true, "account": true, "cut": true,
	"cutRequestDigest": true, "echoWireToolInputs": true, "thread": true,

	// Entry type api-request-route contains the provider and credential
	// kind that served a request.
	"provider": true, "credential": true,

	// Entry types session-owner and bridge-session contain the account
	// and organization that own the session, and the bridge's position.
	"accountUuid": true, "organizationUuid": true, "via": true,
	"bridgeSessionId": true, "lastSequenceNum": true,
	"ownerAccountUuid": true, "ownerOrganizationUuid": true,

	// Entry type call-started contains one tool call as it begins.
	"input": true, "lastRowUuid": true, "name": true,
	"promptUuid": true, "toolUseId": true,

	// Entry type frame-link contains a link to a frame of artifacts.
	"artifactCount": true, "frameUrl": true, "path": true, "title": true,

	// Entry types artifact-autoreact-ledger and artifact-comment-monitor
	// contain a versioned list of artifacts.
	"artifacts": true, "v": true,

	// Entry types api-request and api-request-shape contain the system
	// prompt and tool shape, keyed by its hash.
	"shapeHash": true, "shape": true,

	// Entry type api-request-blob contains one content-addressed request
	// message.
	"hash": true,

	// Workflow journal entries contain the agent's label and phase.
	"label": true, "phase": true,

	// Assistant entries contain response lifecycle details.
	"effort": true, "apiBlockIndex": true, "isAbortedMidStream": true,
	"truncatedAfterOutput": true, "supersedesUuids": true,
	"perTurnEffort": true, "serverClassifierRequest": true,
	"wireToolInputs": true, "wireIngestContext": true,
	"requestRef": true, "requestedModel": true,
	"thinkingDisplay": true, "thinkingDurationMs": true,
	"madeBy": true, "promptCacheRequested": true,
	"toolInputStreamMs": true, "answeredWithoutRequest": true,
	"apiError": true, "apiErrorType": true,
	"failedResponseHadNoToolCall": true, "isUnmetered": true,
	"namesPlanFile": true, "refusingModel": true,
	"requestSessionId": true, "staysIfReplyIsCut": true,
	"streamCutCause": true,

	// Entry type tools-used contains the list of tools used.
	"tools": true,

	// User entries contain turn and scheduling details.
	"turnCompanion": true, "queueSkipAttachments": true,
	"classifierMetaLines": true, "userFeedback": true,
	"interruptedByShutdown": true, "scheduledTaskId": true,
	"scheduledFireId": true, "turnOrigin": true,
	"serverClassifierContext": true, "queueOrigin": true,
	"permissionDecision": true, "turnPosition": true, "sandboxed": true,
	"queueSkipSlashCommands": true, "queueTranscriptOnly": true,
	"summarizedTurnPromptUuids": true, "interruptedBySendNow": true,
	"refusedMessageId": true, "joinedNoticeLengths": true,
	"joinedNoticeOwn": true, "joinedNoticeRunIds": true,
	"acceptedSuggestion": true, "brief": true, "clientPlatform": true,
	"executedInput": true, "holdsPersonsWords": true, "hookText": true,
	"hookTextLead": true, "invokedSkill": true, "isVirtual": true,
	"mcpCallNotReadOnly": true, "mcpOutputReplaced": true,
	"ownNote": true, "pluginPrompt": true, "promptRewritten": true,
	"refusalRetry": true, "repeatsCompactSummary": true,
	"reportPointer": true, "resultEndsInWaitingNote": true,
	"rowSource": true, "sentAtMs": true, "shownAs": true,
	"textAuthors": true, "toolDenialAskedLater": true,
	"toolDenialBeforeRun": true, "toolRefusal": true,
	"toolResultFileRefusal": true, "toolResultForClaude": true,
	"toolResultParts": true, "toolResultRemedy": true,
	"toolResultScreened": true, "toolResultWriteKind": true,
	"turnAttributionKey": true, "turnPromptId": true,

	// Assistant, user, and attachment entries contain tool limits and a
	// nested session marker.
	"toolLimits": true, "nestedSession": true,

	// Attachment entries contain rendered injected text.
	"rendered": true, "renderedInHumanTurn": true, "renderedRole": true,
	"renderedBesideToolResult": true,

	// System subtype local_command contains command invocation details.
	"commandRun": true, "commandOutcome": true, "isDisplayOnly": true,

	// System subtype permission_retry contains the retried commands.
	"commands": true, "heardAtNextPrompt": true,

	// System subtype stop_hook_summary contains the failed hooks' indexes.
	"failedHookErrorIndexes": true,

	// System subtype bridge_status contains the bridge address.
	"url": true,

	// System subtype api_error contains the error source.
	"source": true,

	// System subtype scheduled_task_fire contains task scheduling details.
	"cron": true, "cronKind": true, "taskId": true, "taskKind": true,
	"prompt": true,

	// System subtype model_refusal_fallback contains refusal recovery details.
	"scope": true, "retractedMessageUuids": true,
	"refusedUserMessageUuid": true,

	// System subtype informational contains continuation control.
	"preventContinuation": true, "pluginRow": true, "tag": true,

	// Assistant, user, and attachment entries contain a snake-case session identifier.
	"session_id": true,
}

// knownMessageKeys is the allowlist for keys inside the nested message
// object.
var knownMessageKeys = map[string]bool{
	"container": true, "content": true, "context_management": true,
	"diagnostics": true, "id": true, "model": true, "role": true,
	"stop_details": true, "stop_reason": true, "stop_sequence": true,
	"type": true, "usage": true,

	// Assistant messages contain request input transformations.
	"input_transformations": true,

	// api-request-blob messages contain request output and clearing
	// settings.
	"output_config": true, "clear_at": true,
}

// TestCorpus is the gated schema-drift detector. Point CLAUDE_CORPUS_DIR
// at a directory of session JSONL files (the private sanitized corpus, or
// a live ~/.claude/projects) and every line must:
//
//  1. be valid JSON that ParseEntryLenient accepts, and
//  2. contain no top-level or message-level keys outside the allowlists.
//
// Unset, the test skips — CI stays green without the corpus; the gated
// run is the drift alarm.
func TestCorpus(t *testing.T) {
	dir := os.Getenv("CLAUDE_CORPUS_DIR")
	if dir == "" {
		t.Skip("CLAUDE_CORPUS_DIR not set; skipping gated corpus run")
	}

	unknownTop := map[string]string{} // key -> first file seen
	unknownMsg := map[string]string{}
	var files, lines int

	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".jsonl") {
			return nil
		}
		files++
		f, err := os.Open(path)
		if err != nil {
			t.Errorf("open %s: %v", path, err)
			return nil
		}
		defer f.Close()

		lineNo := 0
		scanErr := jsonl.ScanLines(f, func(line string) bool {
			lineNo++
			lines++
			if _, ok := transcript.ParseEntryLenient([]byte(line)); !ok {
				t.Errorf("%s:%d: line does not parse", path, lineNo)
				return true
			}
			var obj map[string]json.RawMessage
			if json.Unmarshal([]byte(line), &obj) != nil {
				return true // non-object JSONL line (never observed; parse already flagged)
			}
			for k := range obj {
				if !knownTopLevelKeys[k] {
					if _, seen := unknownTop[k]; !seen {
						unknownTop[k] = path
					}
				}
			}
			if raw, ok := obj["message"]; ok {
				var m map[string]json.RawMessage
				if json.Unmarshal(raw, &m) == nil {
					for k := range m {
						if !knownMessageKeys[k] {
							if _, seen := unknownMsg[k]; !seen {
								unknownMsg[k] = path
							}
						}
					}
				}
			}
			return true
		})
		if scanErr != nil {
			t.Errorf("scan %s: %v", path, scanErr)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	report := func(label string, unknown map[string]string) {
		if len(unknown) == 0 {
			return
		}
		keys := make([]string, 0, len(unknown))
		for k := range unknown {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			t.Errorf("schema drift: unknown %s key %q (first seen in %s) — decide whether to model it, then extend the allowlist", label, k, unknown[k])
		}
	}
	report("top-level", unknownTop)
	report("message", unknownMsg)

	t.Logf("corpus: %d files, %d lines scanned", files, lines)
}
