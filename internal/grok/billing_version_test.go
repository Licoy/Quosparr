package grok

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// An npm shim leaves a descendant that inherits stdout when it is killed.
func TestGrokVersionReturnsWhenDescendantHoldsOutput(t *testing.T) {
	dir := t.TempDir()
	name, script := "grok", "#!/bin/sh\n/bin/sleep 8 &\nwait\n"
	if runtime.GOOS == "windows" {
		name, script = "grok.cmd", "@\"%SystemRoot%\\System32\\ping.exe\" -n 9 127.0.0.1\r\n"
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	start := time.Now()
	// Long enough for the shim to start its descendant before it is killed.
	version := readGrokVersion(2 * time.Second)
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("version lookup returned after %v", elapsed)
	}
	if version != fallbackClientVersion {
		t.Fatalf("version = %q, want the fallback", version)
	}
}
