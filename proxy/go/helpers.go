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
