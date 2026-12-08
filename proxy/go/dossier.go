package main

import (
	"strings"
	"unicode/utf8"
)

// What JEV is asked about. Each PART has its own limit (in characters, not
// bytes), which keeps the whole under about 8,000.
const (
	dossierUserMessages = 3
	dossierUserChars    = 600
	dossierAnswerHead   = 300
	dossierAnswerTail   = 500
	dossierToolNames    = 8
	dossierErrorLines   = 20
	dossierErrorChars   = 4000 // 20 lines can still be huge
)

// buildDossier turns the conversation into the "state" text for JEV. failure is
// non-nil only when a tool error triggered the call. It never names a model or
// tier, so JEV can't just copy the current one.
func buildDossier(messages []chatMessage, failure *toolFailure) string {
	var users, tools []string
	answer := ""
	// newest first, so the loop can stop collecting once it has enough
	for i := len(messages) - 1; i >= 0; i-- {
		m := messages[i]
		switch m.Role {
		case "user":
			if text := messageText(m); text != "" && len(users) < dossierUserMessages {
				short, _ := truncateChars(text, dossierUserChars)
				users = append(users, short)
			}
		case "assistant":
			if answer == "" {
				answer = messageText(m)
			}
			for j := len(m.ToolCalls) - 1; j >= 0 && len(tools) < dossierToolNames; j-- {
				// putting it in front keeps the list oldest -> newest
				tools = append([]string{m.ToolCalls[j].Function.Name}, tools...)
			}
		}
	}

	// strings.Builder collects pieces of text without copying on every step
	var b strings.Builder
	section := func(title, body string) {
		if body == "" {
			return
		}
		if b.Len() > 0 {
			b.WriteString("\n\n")
		}
		b.WriteString(title + ":\n" + body)
	}

	numbered := make([]string, len(users))
	for i, u := range users {
		numbered[i] = "- " + u
	}
	section("User messages (newest first)", strings.Join(numbered, "\n"))
	section("Last answer (start … end)", headAndTail(answer, dossierAnswerHead, dossierAnswerTail))
	section("Recent tools", strings.Join(tools, ", "))
	if failure != nil {
		lines := strings.Split(strings.TrimRight(failure.output, "\n"), "\n")
		lines = lines[max(0, len(lines)-dossierErrorLines):]
		section("Tool error", failure.tool+"\n"+lastChars(strings.Join(lines, "\n"), dossierErrorChars))
	}
	return b.String()
}

// lastChars keeps the last n characters of s.
func lastChars(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[len(r)-n:])
}
