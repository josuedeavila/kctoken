package clip

import (
	"testing"
	"time"
)

func TestRunClearer(t *testing.T) {
	sleep = func(time.Duration) {}
	t.Cleanup(func() { sleep = time.Sleep })

	for name, tc := range map[string]struct {
		current   string
		wantClear bool
	}{
		"still holds the token": {current: "tok-123", wantClear: true},
		"user copied something": {current: "other text", wantClear: false},
		"already empty":         {current: "", wantClear: false},
	} {
		t.Run(name, func(t *testing.T) {
			cleared := false
			readClipboard = func() (string, error) { return tc.current, nil }
			writeClipboard = func(s string) error { cleared = s == ""; return nil }

			if err := RunClearer([]string{"1s", digest("tok-123")}); err != nil {
				t.Fatal(err)
			}
			if cleared != tc.wantClear {
				t.Fatalf("cleared = %v, want %v", cleared, tc.wantClear)
			}
		})
	}
}

func TestOSC52(t *testing.T) {
	if got := osc52("tok"); got != "\x1b]52;c;dG9r\x07" {
		t.Fatalf("osc52 = %q", got)
	}
}
