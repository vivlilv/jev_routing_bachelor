package main

import (
	"os"
	"reflect"
	"strings"
	"testing"
)

const sample = "# demo\n\nIntro text with a block that is not a message:\n\n```\nignored\n```\n\n" +
	"## 1\n\n```\nFirst message.\n```\n\n" +
	"## 2\n\nSome notes.\n\n```text\nSecond line one.\n  indented \"quoted\" line\n```\n\n```\nsecond block ignored\n```\n\n" +
	"## What each step tests\n\n```\nnot a message\n```\n"

func TestParsePrompts(t *testing.T) {
	got, err := parsePrompts(strings.NewReader(sample))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"First message.", "Second line one.\n  indented \"quoted\" line"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestParsePromptsErrors(t *testing.T) {
	for name, md := range map[string]string{
		"no sections":     "# x\n\ntext\n",
		"gap in numbers":  "## 1\n```\na\n```\n## 3\n```\nb\n```\n",
		"no block":        "## 1\n```\na\n```\n## 2\njust text\n## Notes\n",
		"no block at end": "## 1\njust text\n",
		"unclosed":        "## 1\n```\na\n",
		"empty message":   "## 1\n```\n\n```\n",
	} {
		if _, err := parsePrompts(strings.NewReader(md)); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

// The real scenario files must parse, with the expected number of messages.
func TestScenarioFiles(t *testing.T) {
	for name, want := range map[string]int{"mixed": 6, "trivial": 1, "plan-tools-summary": 3, "failing-loop": 1} {
		f, err := os.Open("../scenarios/" + name + ".md")
		if err != nil {
			t.Fatal(err)
		}
		got, err := parsePrompts(f)
		f.Close()
		if err != nil || len(got) != want {
			t.Errorf("%s: %d messages, err %v; want %d", name, len(got), err, want)
		}
	}
}
