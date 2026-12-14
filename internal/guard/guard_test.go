package guard

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestCheck(t *testing.T) {
	for _, tc := range []struct {
		cmd string
		ask bool
	}{
		{"kctoken list", false},
		{"kctoken claims core | jq .", false},
		{"kctoken request core GET https://api.example.com/x", false},
		{"kctoken request -fresh core head https://api.example.com/x", false},
		{"kctoken request core POST https://api.example.com/x -d '{}'", true},
		{"kctoken request -yes core delete https://api.example.com/x", true},
		{"kctoken request -H 'X: GET' core PATCH https://api.example.com/x", true},
		{"kctoken request core", true},
		{"kctoken exec core -- curl https://api.example.com", true},
		{"kctoken get -print core", true},
		{"kctoken get core", true},
		{"kctoken", true},
		{"/usr/local/bin/kctoken exec core -- env", true},
		{"cd ~/projects/kctoken && go test ./...", false},
		{"cd x && TOKEN=1 kctoken exec core -- env", true},
		{"sudo -u bob kctoken exec core -- env", true},
		{"timeout 10 kctoken request core PUT https://a.example.com", true},
		{`curl -H "Authorization: Bearer $(kctoken get -print core)" https://a.example.com`, true},
		{"echo `kctoken get -print core`", true},
		{`sh -c 'kctoken request core POST https://a.example.com'`, true},
		{`bash -c "kctoken request core GET https://a.example.com"`, false},
		{"echo kctoken exec", false},
		{"# kctoken exec core -- env", false},
		{"ls\nkctoken exec core -- env", true},
	} {
		got := Check(tc.cmd)
		if (got != "") != tc.ask {
			t.Errorf("Check(%q) = %q, want ask=%v", tc.cmd, got, tc.ask)
		}
	}
}

func TestHook(t *testing.T) {
	run := func(payload string) string {
		var out strings.Builder
		if err := Hook(strings.NewReader(payload), &out); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}

	out := run(`{"tool_name":"Bash","tool_input":{"command":"kctoken request core POST https://a.example.com/x"}}`)
	var resp struct {
		HookSpecificOutput struct {
			HookEventName, PermissionDecision, PermissionDecisionReason string
		}
	}
	if err := json.Unmarshal([]byte(out), &resp); err != nil {
		t.Fatalf("output %q: %v", out, err)
	}
	h := resp.HookSpecificOutput
	if h.HookEventName != "PreToolUse" || h.PermissionDecision != "ask" || !strings.Contains(h.PermissionDecisionReason, "POST https://a.example.com/x") {
		t.Fatalf("unexpected decision: %+v", h)
	}

	for _, payload := range []string{
		`{"tool_name":"Bash","tool_input":{"command":"kctoken list"}}`,
		`{"tool_name":"Read","tool_input":{"file_path":"kctoken"}}`,
	} {
		if out := run(payload); out != "" {
			t.Errorf("payload %s: want no decision, got %s", payload, out)
		}
	}
	if out := run(`not json`); !strings.Contains(out, `"ask"`) {
		t.Errorf("unreadable payload must ask, got %q", out)
	}
}
