// jevcheck asks JEV to classify each test message twice, once with the old and once
// with the new follow/build/think wording, and prints a comparison table.
// It sends each case as its own request, so the two wordings can't influence each other.
//
// Run from the repo root:  go run bench/jevcheck/main.go
// Other cases file:        go run bench/jevcheck/main.go -cases path/to/cases.json
//
// The JEV key comes from the environment variable jev_api_key, or from the repo's .env
// file. It is never printed.
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const endpoint = "https://api.typesafe.ai/v1/systemone"

type wording struct {
	Instructions string `json:"instructions"`
	Follow       string `json:"follow"`
	Build        string `json:"build"`
	Think        string `json:"think"`
}

type testCase struct {
	Name   string   `json:"name"`
	Expect []string `json:"expect"`
	State  string   `json:"state"`
}

type answer struct {
	Choice        string             `json:"choice"`
	Probabilities map[string]float64 `json:"probabilities"`
}

func (a answer) top() float64 {
	t := 0.0
	for _, p := range a.Probabilities {
		t = max(t, p)
	}
	return t
}

func main() {
	casesPath := flag.String("cases", "bench/jevcheck/cases.json", "test cases and the two wordings")
	envPath := flag.String("env", ".env", "file to read jev_api_key from if it isn't in the environment")
	flag.Parse()

	key := os.Getenv("jev_api_key")
	if key == "" {
		key = readEnvFile(*envPath, "jev_api_key")
	}
	if key == "" {
		fail("jev_api_key is not set (environment or %s). Run from the repo root.", *envPath)
	}

	raw, err := os.ReadFile(*casesPath)
	if err != nil {
		fail("read cases: %v", err)
	}
	var file struct {
		Wordings map[string]wording `json:"wordings"`
		Cases    []testCase         `json:"cases"`
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		fail("parse %s: %v", *casesPath, err)
	}
	oldW, okOld := file.Wordings["old"]
	newW, okNew := file.Wordings["new"]
	if !okOld || !okNew {
		fail("%s needs wordings \"old\" and \"new\"", *casesPath)
	}

	fmt.Printf("%-24s %-14s %-14s %-14s %s\n", "CASE", "EXPECTED", "OLD", "NEW", "NEW OK?")
	hitsNew, hitsOld := 0, 0
	type row struct {
		Case     string   `json:"case"`
		Expect   []string `json:"expect"`
		Old, New answer
	}
	var rows []row
	for _, c := range file.Cases {
		o, errO := classify(key, oldW, c.State)
		n, errN := classify(key, newW, c.State)
		if errO != nil || errN != nil {
			fail("case %q: %v %v", c.Name, errO, errN)
		}
		okN := slices.Contains(c.Expect, n.Choice)
		if okN {
			hitsNew++
		}
		if slices.Contains(c.Expect, o.Choice) {
			hitsOld++
		}
		mark := "✗"
		if okN {
			mark = "✓"
		}
		fmt.Printf("%-24s %-14s %-14s %-14s %s\n", cut(c.Name, 24), strings.Join(c.Expect, "|"),
			fmt.Sprintf("%s %.2f", o.Choice, o.top()), fmt.Sprintf("%s %.2f", n.Choice, n.top()), mark)
		rows = append(rows, row{c.Name, c.Expect, o, n})
	}

	total := len(file.Cases)
	fmt.Printf("\nMatches expected: old %d/%d, new %d/%d\n", hitsOld, total, hitsNew, total)
	if total >= 12 && hitsNew >= 10 {
		fmt.Println("Verdict: new wording passes (at least 10 of 12). Ready to put into code.")
	} else {
		fmt.Println("Verdict: below the agreed bar (10 of 12). Adjust the wording and run again.")
	}

	// keep the full answers (all probabilities) for later; bench/data is gitignored
	out := filepath.Join("bench", "data", "jevcheck-"+time.Now().Format("20060102-150405")+".json")
	if b, err := json.MarshalIndent(rows, "", "  "); err == nil && os.MkdirAll(filepath.Dir(out), 0o700) == nil {
		if os.WriteFile(out, b, 0o600) == nil {
			fmt.Println("Full answers saved to", out)
		}
	}
}

func classify(key string, w wording, state string) (answer, error) {
	payload := map[string]any{
		"model": "jev-latest",
		"state": state,
		"questions": map[string]any{
			"task_tier": map[string]any{
				"type":         "choice",
				"instructions": w.Instructions,
				"criteria":     map[string]string{"follow": w.Follow, "build": w.Build, "think": w.Think},
			},
		},
	}
	body, _ := json.Marshal(payload)
	req, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return answer{}, err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
	if err != nil {
		return answer{}, err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode/100 != 2 {
		return answer{}, fmt.Errorf("JEV returned %s: %s", resp.Status, data)
	}
	var result struct {
		Answers map[string]answer `json:"answers"`
	}
	if err := json.Unmarshal(data, &result); err != nil {
		return answer{}, err
	}
	a, ok := result.Answers["task_tier"]
	if !ok {
		return answer{}, fmt.Errorf("response has no task_tier")
	}
	return a, nil
}

// readEnvFile finds KEY=value in a .env file; quotes around the value are removed.
func readEnvFile(path, name string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		k, v, found := strings.Cut(line, "=")
		if found && strings.TrimSpace(strings.TrimPrefix(k, "export ")) == name {
			return strings.Trim(strings.TrimSpace(v), `"'`)
		}
	}
	return ""
}

func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

func fail(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(1)
}
