package main

import (
	"regexp"
	"strconv"
	"strings"
)

// Pi sends no error flag: a tool message is only role, content and tool_call_id.
// So failure is read from the text. The strings below were copied from Pi 1.8.0's
// source; if a Pi update rewords them, the trigger silently stops firing.
var (
	// A regexp is a text pattern, compiled once. (\d+) captures the exit code;
	// $ anchors it to the very end of the output.
	bashExitPattern = regexp.MustCompile(`Command exited with code (\d+)\s*$`)
	// an edit call with several replacements names the one that didn't match
	editsNotFoundPattern = regexp.MustCompile(`Could not find edits\[\d+\] in `)
)

const (
	bashNoOutput       = "(no output)" // what Pi puts where a command printed nothing
	readMissingPrefix  = "ENOENT:"
	editNotFoundSingle = "Could not find the exact text"
)

// toolFailed reports whether a tool result is a failure. Anything not listed
// here is not one; the word "error" in the output is never enough.
func toolFailed(toolName, output string) bool {
	switch toolName {
	case "bash":
		m := bashExitPattern.FindStringSubmatchIndex(output)
		if m == nil {
			return false
		}
		code, err := strconv.Atoi(output[m[2]:m[3]]) // m[2]:m[3] is the captured code
		if err != nil || code == 0 {
			return false
		}
		before := strings.TrimSpace(output[:m[0]])
		// exit 1 with nothing printed is a "no" answer (grep, test -f), not a failure
		return !(code == 1 && (before == "" || before == bashNoOutput))
	case "read":
		// only at the start: a file that merely mentions ENOENT was read fine
		return strings.HasPrefix(output, readMissingPrefix)
	case "edit":
		return strings.Contains(output, editNotFoundSingle) || editsNotFoundPattern.MatchString(output)
	}
	return false
}

// toolFailure is one failed tool result.
type toolFailure struct {
	tool   string
	output string
}

// failedInLatestRound looks at the tool results after the latest assistant
// message (parallel calls are one round) and returns the last one that failed,
// or nil. A result is matched to its tool name through tool_call_id.
func failedInLatestRound(messages []chatMessage) *toolFailure {
	last := -1
	for i, m := range messages {
		if m.Role == "assistant" {
			last = i
		}
	}
	if last == -1 {
		return nil
	}
	names := make(map[string]string) // call id -> tool name
	for _, c := range messages[last].ToolCalls {
		names[c.ID] = c.Function.Name
	}
	var failed *toolFailure
	for _, m := range messages[last+1:] {
		if m.Role != "tool" {
			continue
		}
		output, err := contentToText(m.Content)
		if err != nil {
			continue
		}
		if name := names[m.ToolCallID]; toolFailed(name, output) {
			failed = &toolFailure{tool: name, output: output}
		}
	}
	return failed
}
