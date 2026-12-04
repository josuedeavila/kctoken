// Package clip copies values to the system clipboard and clears them later.
//
// Clearing runs in a detached child process (this same binary, hidden
// subcommand), so it still happens after the TUI or the CLI exits. The child
// only receives a SHA-256 of the value and clears the clipboard only if it
// still holds that value, so anything copied afterwards is left alone.
package clip

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"time"

	"github.com/atotto/clipboard"
)

// ClearerCommand is the hidden subcommand that runs the delayed clear.
const ClearerCommand = "__clear-clipboard"

var (
	readClipboard  = clipboard.ReadAll
	writeClipboard = clipboard.WriteAll
	sleep          = time.Sleep
)

// Copy writes s to the system clipboard.
func Copy(s string) error { return writeClipboard(s) }

// CopyOSC52 asks the terminal to set the clipboard with the OSC52 escape
// sequence. It works over SSH in terminals that support it, but the value
// cannot be read back, so it is never cleared automatically.
func CopyOSC52(s string) error {
	var w io.Writer = os.Stderr
	if tty, err := os.OpenFile("/dev/tty", os.O_WRONLY, 0); err == nil {
		defer tty.Close()
		w = tty
	}
	_, err := fmt.Fprint(w, osc52(s))
	return err
}

func osc52(s string) string {
	return "\x1b]52;c;" + base64.StdEncoding.EncodeToString([]byte(s)) + "\x07"
}

// ScheduleClear clears the clipboard after d if it still holds s.
// A non-positive d disables clearing.
func ScheduleClear(s string, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("resolve executable: %w", err)
	}
	cmd := exec.Command(exe, ClearerCommand, d.String(), digest(s))
	detach(cmd)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start clipboard clearer: %w", err)
	}
	return cmd.Process.Release()
}

// RunClearer is the body of the hidden subcommand: <duration> <sha256-hex>.
func RunClearer(args []string) error {
	if len(args) != 2 {
		return fmt.Errorf("usage: %s <duration> <sha256>", ClearerCommand)
	}
	d, err := time.ParseDuration(args[0])
	if err != nil {
		return fmt.Errorf("invalid duration: %w", err)
	}
	sleep(d)
	current, err := readClipboard()
	if err != nil || current == "" {
		return nil
	}
	if subtle.ConstantTimeCompare([]byte(digest(current)), []byte(args[1])) != 1 {
		return nil
	}
	return writeClipboard("")
}

func digest(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}
