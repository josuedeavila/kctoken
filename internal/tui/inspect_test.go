package tui

import (
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
)

func TestChipsWrapToWidth(t *testing.T) {
	roles := []string{"offline_access", "default-roles-demo", "uma_authorization", "manage-account", "view-profile", "role-x"}
	out := chips(roles, 40, func(string) bool { return false })
	if strings.Count(out, "\n") == 0 {
		t.Fatalf("expected chips to wrap:\n%s", out)
	}
	for _, line := range strings.Split(out, "\n") {
		if w := lipgloss.Width(line); w > 40 {
			t.Fatalf("line wider than 40 (%d): %q", w, line)
		}
	}
	for _, r := range roles {
		if !strings.Contains(out, r) {
			t.Fatalf("role %q lost", r)
		}
	}
}

func TestWrapPathBreaksOnSlashes(t *testing.T) {
	got := wrapPath("/integrations/[integration_id]/credentials/[credential_id]/", 32)
	want := "/integrations/[integration_id]/\n  credentials/[credential_id]/"
	if got != want {
		t.Fatalf("wrapPath =\n%s\nwant\n%s", got, want)
	}
	if got := wrapPath("/orders/", 32); got != "/orders/" {
		t.Fatalf("short path changed: %q", got)
	}
}
