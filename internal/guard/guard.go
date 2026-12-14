// Package guard is a Claude Code PreToolUse hook: it makes the user confirm
// the Bash commands where an agent would write through an API with a kctoken
// token, or get the raw token to do it some other way.
//
// It is a guard rail against mistakes, not a sandbox: it reads the command
// line, so a binary renamed or called through a variable goes unnoticed.
package guard

import (
	"encoding/json"
	"fmt"
	"io"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/josuedeavila/kctoken/internal/request"
)

// Check returns why the command needs the user's confirmation, or "" when
// it does not use kctoken in a way that could write.
func Check(command string) string {
	var reasons []string
	for _, words := range split(command) {
		if r := checkSimple(words); r != "" && !slices.Contains(reasons, r) {
			reasons = append(reasons, r)
		}
		// Quoted scripts: sh -c '...', eval "...", "$(...)".
		for _, w := range words {
			if strings.Contains(w, "kctoken") && strings.ContainsAny(w, " \t\n;&|()`<>") {
				if r := Check(w); r != "" && !slices.Contains(reasons, r) {
					reasons = append(reasons, r)
				}
			}
		}
	}
	return strings.Join(reasons, "; ")
}

// wrappers run the command that follows them; the value is the set of their
// flags that take an argument.
var wrappers = map[string]map[string]bool{
	"sudo":    {"-u": true, "-g": true, "-C": true, "-D": true, "-h": true, "-p": true, "-r": true, "-t": true, "-U": true},
	"env":     {"-u": true, "-C": true, "-S": true},
	"command": {}, "exec": {}, "nohup": {}, "time": {}, "builtin": {},
	"nice":    {"-n": true},
	"timeout": {"-s": true, "-k": true},
	"xargs":   {"-I": true, "-n": true, "-P": true, "-L": true, "-d": true, "-a": true, "-E": true, "-s": true},
	"watch":   {"-n": true},
	"!":       {}, "{": {}, "then": {}, "do": {}, "else": {}, "elif": {}, "if": {}, "while": {}, "until": {},
}

var assignment = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)

// checkSimple looks at one simple command.
func checkSimple(words []string) string {
	i := 0
	for i < len(words) {
		w := words[i]
		if assignment.MatchString(w) {
			i++
			continue
		}
		argFlags, ok := wrappers[w]
		if !ok {
			break
		}
		i++
		for i < len(words) && strings.HasPrefix(words[i], "-") {
			if argFlags[words[i]] {
				i++
			}
			i++
		}
		if w == "timeout" && i < len(words) {
			i++ // the duration
		}
	}
	if i >= len(words) || path.Base(words[i]) != "kctoken" {
		return ""
	}
	return checkKctoken(words[i+1:])
}

// checkKctoken classifies the arguments of a kctoken invocation.
func checkKctoken(args []string) string {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return "kctoken abre a TUI, que copia tokens"
	}
	switch args[0] {
	case "list", "claims", "help", "completion", "guard":
		return ""
	case "request":
		return checkRequest(args[1:])
	case "exec":
		return "kctoken exec entrega o token a um comando que pode fazer qualquer chamada"
	case "get":
		return "kctoken get expõe o token (clipboard ou stdout)"
	}
	return fmt.Sprintf("comando do kctoken não reconhecido: %q", args[0])
}

// requestValueFlags are the flags of "kctoken request" that take a value.
var requestValueFlags = map[string]bool{"d": true, "H": true}

func checkRequest(args []string) string {
	var pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			pos = append(pos, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(a, "-") || a == "-" {
			pos = append(pos, a)
			continue
		}
		name := strings.TrimLeft(a, "-")
		if strings.Contains(name, "=") {
			continue
		}
		if requestValueFlags[name] {
			i++
		}
	}
	if len(pos) < 3 {
		return "kctoken request sem método e URL reconhecíveis"
	}
	client, method, url := pos[0], pos[1], pos[2]
	if request.Safe(method) {
		return ""
	}
	return fmt.Sprintf("kctoken request %s %s com o token de %s altera dados", strings.ToUpper(method), url, client)
}

// split breaks a shell command line into simple commands made of unquoted
// words. Operators, pipes, subshells and command substitutions all separate
// commands; quoted text stays inside its word.
func split(s string) [][]string {
	var (
		cmds   [][]string
		words  []string
		word   strings.Builder
		inWord bool
	)
	endWord := func() {
		if inWord {
			words = append(words, word.String())
			word.Reset()
			inWord = false
		}
	}
	endCmd := func() {
		endWord()
		if len(words) > 0 {
			cmds = append(cmds, words)
			words = nil
		}
	}
	r := []rune(s)
	for i := 0; i < len(r); i++ {
		c := r[i]
		switch {
		case c == '\\' && i+1 < len(r):
			i++
			if r[i] != '\n' {
				word.WriteRune(r[i])
				inWord = true
			}
		case c == '\'':
			inWord = true
			for i++; i < len(r) && r[i] != '\''; i++ {
				word.WriteRune(r[i])
			}
		case c == '"':
			inWord = true
			for i++; i < len(r) && r[i] != '"'; i++ {
				if r[i] == '\\' && i+1 < len(r) && strings.ContainsRune("\"\\$`", r[i+1]) {
					i++
				}
				word.WriteRune(r[i])
			}
		case c == '$' && i+1 < len(r) && r[i+1] == '(':
			endCmd()
		case strings.ContainsRune(";&|()`<>\n", c):
			endCmd()
		case c == ' ' || c == '\t' || c == '\r':
			endWord()
		case c == '#' && !inWord:
			for i < len(r) && r[i] != '\n' {
				i++
			}
			endCmd()
		default:
			word.WriteRune(c)
			inWord = true
		}
	}
	endCmd()
	return cmds
}

// hookInput is the part of the PreToolUse payload the guard reads.
type hookInput struct {
	ToolName  string `json:"tool_name"`
	ToolInput struct {
		Command string `json:"command"`
	} `json:"tool_input"`
}

// Hook reads a Claude Code PreToolUse payload and, when the Bash command
// needs it, answers "ask" so the user has to confirm it. Otherwise it writes
// nothing and the usual permission rules apply. An unreadable payload asks.
func Hook(in io.Reader, out io.Writer) error {
	var p hookInput
	var reason string
	if err := json.NewDecoder(in).Decode(&p); err != nil {
		reason = "payload do hook ilegível: " + err.Error() // fail closed
	} else if p.ToolName == "Bash" {
		reason = Check(p.ToolInput.Command)
	}
	if reason == "" {
		return nil
	}
	return json.NewEncoder(out).Encode(map[string]any{
		"hookSpecificOutput": map[string]any{
			"hookEventName":            "PreToolUse",
			"permissionDecision":       "ask",
			"permissionDecisionReason": "kctoken guard: " + reason,
		},
	})
}
