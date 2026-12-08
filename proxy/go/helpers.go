package main

import (
	"encoding/json"
	"strings"
)

func contentToText(content json.RawMessage) (string, error) {
	var text string
	if err := json.Unmarshal(content, &text); err == nil {
		return text, nil
	}

	var parts []struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(content, &parts); err != nil {
		return "", err
	}

	var task strings.Builder
	for _, part := range parts {
		task.WriteString(part.Text)
	}
	return task.String(), nil
}

type chatMessage struct {
	Role       string          `json:"role"`
	Content    json.RawMessage `json:"content"`
	ToolCalls  []toolCallRef   `json:"tool_calls"`   // on assistant messages
	ToolCallID string          `json:"tool_call_id"` // on tool results
}

// toolCallRef is the part of an assistant's tool call that we read.
type toolCallRef struct {
	ID       string `json:"id"`
	Function struct {
		Name string `json:"name"`
	} `json:"function"`
}

// lastUserTask returns the text of the newest user message, or "" if there is none.
func lastUserTask(messages []chatMessage) string {
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role == "user" {
			text, err := contentToText(messages[i].Content)
			if err != nil {
				return ""
			}
			return text
		}
	}
	return ""
}

const (
	taskGoalMaxChars    = 500
	userMessageMaxChars = 1000
	responseEdgeChars   = 200 // kept from each end of a long response
)

// messageText returns a message's text, or "" when it has none: content null or
// missing, unreadable, empty or only whitespace.
func messageText(m chatMessage) string {
	text, err := contentToText(m.Content) // JSON null gives "" with no error
	if err != nil || strings.TrimSpace(text) == "" {
		return ""
	}
	return text
}

// conversationContext picks the three context fields of the request log. It only
// reads messages; routing doesn't use it. Each result is nil when there is no text.
// (Naming the results in the signature lets a bare "return" send them, all nil
// unless assigned.)
func conversationContext(messages []chatMessage) (taskGoal, userMessage, lastResponse *string) {
	first, latest := -1, -1 // positions of the first and latest user message
	for i, m := range messages {
		if m.Role != "user" {
			continue
		}
		if first == -1 {
			first = i
		}
		latest = i
	}
	if latest == -1 {
		return
	}

	goal, _ := truncateChars(messageText(messages[first]), taskGoalMaxChars)
	current, _ := truncateChars(messageText(messages[latest]), userMessageMaxChars)
	taskGoal, userMessage = optional(goal), optional(current)

	// walk back from the latest user message to an assistant message with text
	for i := latest - 1; i >= 0; i-- {
		if messages[i].Role != "assistant" {
			continue
		}
		if text := messageText(messages[i]); text != "" {
			short := headAndTail(text, responseEdgeChars, responseEdgeChars)
			lastResponse = &short
			break
		}
	}
	return
}

// optional turns "" into nil, so the log writes null instead of "".
func optional(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// headAndTail keeps the first head and last tail characters and drops the middle.
// []rune has one element per character, so no UTF-8 character is cut in half.
func headAndTail(s string, head, tail int) string {
	r := []rune(s)
	if len(r) <= head+tail {
		return s
	}
	return string(r[:head]) + " … " + string(r[len(r)-tail:])
}
