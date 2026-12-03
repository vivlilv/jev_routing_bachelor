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
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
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
