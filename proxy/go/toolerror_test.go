package main

import (
	"encoding/json"
	"testing"
)

// The outputs are shaped as Pi 1.8.0 builds them: a bash failure is
// "<output or (no output)>\n\nCommand exited with code N".
func TestToolFailed(t *testing.T) {
	cases := []struct {
		name, tool, output string
		want               bool
	}{
		{"ls on a missing folder", "bash", "ls: cannot access '/nope': No such file or directory\n\n\nCommand exited with code 2", true},
		{"grep with no match", "bash", "(no output)\n\nCommand exited with code 1", false},
		{"exit 1 with output", "bash", "--- FAIL: TestX\nFAIL\n\n\nCommand exited with code 1", true},
		{"exit 2 with no output", "bash", "(no output)\n\nCommand exited with code 2", true},
		{"prints error but exits 0", "bash", "error: something looked wrong\n", false},
		{"exit message not at the end", "bash", "log says: Command exited with code 2\nall fine", false},
		{"timeout does not count", "bash", "partial\n\nCommand timed out after 5 seconds", false},
		{"read of a missing file", "read", "ENOENT: no such file or directory, access '/tmp/nope.go'", true},
		{"read of a file that mentions ENOENT", "read", "if code == \"ENOENT\" {\n\t// ENOENT: handled\n}", false},
		{"edit with no match", "edit", "Could not find the exact text in main.go. The old text must match exactly including all whitespace and newlines.", true},
		{"one of several edits with no match", "edit", "Could not find edits[1] in main.go. The oldText must match exactly including all whitespace and newlines.", true},
		{"edit text found twice does not count", "edit", "Found 2 occurrences of the text in main.go. The text must be unique. Please provide more context to make it unique.", false},
		{"edit of a missing file does not count", "edit", "Could not edit file: nope.go. Error code: ENOENT.", false},
		{"successful edit", "edit", "Successfully replaced 1 block(s) in main.go.", false},
		{"unknown tool", "grep", "error: Command exited with code 2", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := toolFailed(tc.tool, tc.output); got != tc.want {
				t.Errorf("toolFailed(%q, %q) = %v, want %v", tc.tool, tc.output, got, tc.want)
			}
		})
	}
}

func TestFailedInLatestRound(t *testing.T) {
	const call = `{"role":"assistant","content":null,"tool_calls":[
		{"id":"a","type":"function","function":{"name":"bash","arguments":"{}"}},
		{"id":"b","type":"function","function":{"name":"read","arguments":"{}"}}]}`
	const bashFail = `{"role":"tool","tool_call_id":"a","content":"boom\n\nCommand exited with code 2"}`
	const readOK = `{"role":"tool","tool_call_id":"b","content":"package main"}`

	cases := []struct {
		name, messages, wantTool string // wantTool "" = no failure
	}{
		{"one of two parallel calls failed", `[` + call + `,` + bashFail + `,` + readOK + `]`, "bash"},
		{"all fine", `[` + call + `,` + readOK + `]`, ""},
		{"an older round's failure is ignored", `[` + call + `,` + bashFail + `,` + call + `,` + readOK + `]`, ""},
		{"unmatched call id", `[` + call + `,{"role":"tool","tool_call_id":"zzz","content":"Command exited with code 2"}]`, ""},
		{"no assistant message", `[` + bashFail + `]`, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var msgs []chatMessage
			if err := json.Unmarshal([]byte(tc.messages), &msgs); err != nil {
				t.Fatal(err)
			}
			got := ""
			if f := failedInLatestRound(msgs); f != nil {
				got = f.tool
			}
			if got != tc.wantTool {
				t.Errorf("failed tool = %q, want %q", got, tc.wantTool)
			}
		})
	}
}
