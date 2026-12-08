// prompts prints the user messages of a scenario file (bench/scenarios/<name>.md),
// so the .md stays the one source of truth for what the launcher sends.
//
// A message is the first fenced code block under a heading "## 1", "## 2", ...
// The numbers must count up from 1. Any other "## " heading ends the messages.
//
// Usage: prompts FILE.md          messages, each ended by a NUL byte
//
//	prompts -count FILE.md   how many messages
//
// NUL-separated output is what bash's `mapfile -d ”` reads: a message may hold
// newlines and quotes, but never a NUL byte.
package main

import (
	"bufio"
	"flag"
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
)

var numbered = regexp.MustCompile(`^##\s+(\d+)\s*$`)

func parsePrompts(r io.Reader) ([]string, error) {
	var prompts []string
	section := 0       // number of the "## N" we are in; 0 = outside
	found := false     // this section already has its message
	inFence := false   // inside the message's code block
	var block []string // lines of the message being read
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 1<<20) // allow long lines
	lineNo := 0
	for sc.Scan() {
		lineNo++
		line := sc.Text()
		if inFence {
			if strings.HasPrefix(strings.TrimSpace(line), "```") {
				inFence, found = false, true
				prompts = append(prompts, strings.Join(block, "\n"))
				continue
			}
			block = append(block, line)
			continue
		}
		if strings.HasPrefix(line, "## ") || strings.HasPrefix(line, "##\t") {
			if section > 0 && !found {
				return nil, fmt.Errorf("section ## %d has no code block", section)
			}
			m := numbered.FindStringSubmatch(line)
			if m == nil {
				section = 0 // "## What each step tests" etc.: not a message
				continue
			}
			n, _ := strconv.Atoi(m[1])
			if n != len(prompts)+1 {
				return nil, fmt.Errorf("line %d: heading ## %d, want ## %d", lineNo, n, len(prompts)+1)
			}
			section, found = n, false
			continue
		}
		if section > 0 && !found && strings.HasPrefix(strings.TrimSpace(line), "```") {
			inFence, block = true, nil
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if inFence {
		return nil, fmt.Errorf("section ## %d: code block never closed", section)
	}
	if section > 0 && !found {
		return nil, fmt.Errorf("section ## %d has no code block", section)
	}
	if len(prompts) == 0 {
		return nil, fmt.Errorf("no \"## 1\" section with a code block")
	}
	for i, p := range prompts {
		if strings.TrimSpace(p) == "" {
			return nil, fmt.Errorf("message %d is empty", i+1)
		}
		if strings.ContainsRune(p, 0) {
			return nil, fmt.Errorf("message %d contains a NUL byte", i+1)
		}
	}
	return prompts, nil
}

func main() {
	count := flag.Bool("count", false, "print only the number of messages")
	flag.Parse()
	if flag.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: prompts [-count] FILE.md")
		os.Exit(2)
	}
	f, err := os.Open(flag.Arg(0))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer f.Close()
	prompts, err := parsePrompts(f)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", flag.Arg(0), err)
		os.Exit(1)
	}
	if *count {
		fmt.Println(len(prompts))
		return
	}
	w := bufio.NewWriter(os.Stdout)
	for _, p := range prompts {
		w.WriteString(p)
		w.WriteByte(0)
	}
	w.Flush()
}
