package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

func parseMessages(t *testing.T, messages string) []chatMessage {
	t.Helper()
	var out []chatMessage
	if err := json.Unmarshal([]byte(messages), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func calls(names ...string) msg {
	var list []any
	for i, n := range names {
		list = append(list, msg{"id": fmt.Sprint(i), "type": "function", "function": msg{"name": n}})
	}
	return msg{"role": "assistant", "content": nil, "tool_calls": list}
}

func TestBuildDossierSections(t *testing.T) {
	msgs := parseMessages(t, conv(t,
		msg{"role": "system", "content": "SYSTEM PROMPT"},
		user("oldest, dropped"), user("third"), assistant("an old answer"),
		calls("a1", "a2", "a3", "a4", "a5"),
		user("second"), assistant("should I implement ticket 1123?"),
		calls("b1", "b2", "b3", "b4"),
		user("yes go"), calls("edit")))

	got := buildDossier(msgs, nil)
	want := "User messages (newest first):\n- yes go\n- second\n- third\n\n" +
		"Last answer (start … end):\nshould I implement ticket 1123?\n\n" +
		"Recent tools:\na3, a4, a5, b1, b2, b3, b4, edit" // the last 8 of 10 calls
	if got != want {
		t.Errorf("dossier:\n%q\nwant:\n%q", got, want)
	}
	for _, banned := range []string{"SYSTEM PROMPT", "openai/", "Tool error"} {
		if strings.Contains(got, banned) {
			t.Errorf("dossier contains %q", banned)
		}
	}
}

// Cyrillic letters are 2 bytes each: every limit counts characters.
func TestBuildDossierLimitsOnCharacters(t *testing.T) {
	long := func(s string, n int) string { return strings.Repeat(s, n) }
	answer := long("н", 300) + long("м", 2000) + long("к", 500)
	var lines []string
	for i := 1; i <= 30; i++ {
		lines = append(lines, fmt.Sprintf("строка %d", i))
	}
	msgs := parseMessages(t, conv(t,
		user(long("а", 5000)), user(long("б", 5000)), user(long("в", 5000)), assistant(answer)))

	got := buildDossier(msgs, &toolFailure{tool: "bash", output: strings.Join(lines, "\n") + "\n"})

	for _, want := range []string{
		"- " + long("в", 600) + "\n- " + long("б", 600) + "\n- " + long("а", 600) + "\n\n",
		long("н", 300) + " … " + long("к", 500),
		"Tool error:\nbash\nстрока 11\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("dossier misses %.60q...", want)
		}
	}
	for _, banned := range []string{long("а", 601), "м", "строка 10\n"} {
		if strings.Contains(got, banned) {
			t.Errorf("dossier should have cut %.40q", banned)
		}
	}
	if !strings.HasSuffix(got, "строка 30") || !utf8.ValidString(got) {
		t.Errorf("bad end or broken UTF-8")
	}

	// 20 enormous lines are still capped, and the whole stays under 8,000
	huge := &toolFailure{tool: "bash", output: long(long("я", 1000)+"\n", 20)}
	if n := utf8.RuneCountInString(buildDossier(msgs, huge)); n > 8000 {
		t.Errorf("dossier has %d characters", n)
	}
}
