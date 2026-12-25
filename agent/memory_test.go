package agent_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The ZFS cache is memory the system can take back, but the kernel's MemAvailable leaves it out.
func TestAgent_memoryLeavesOutZFSCache(t *testing.T) {
	t.Parallel()
	requireShell(t)
	raw, err := os.ReadFile("agent.sh")
	if err != nil {
		t.Fatal(err)
	}
	prefix, _, ok := strings.Cut(string(raw), "\nwhile true; do\n  delay=")
	if !ok {
		t.Fatal("agent.sh has no loop that sends heartbeats")
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "agent.sh")
	if err := os.WriteFile(script, []byte(prefix+"\nlinux_mem \"$1\" \"$2\"\n"), 0o600); err != nil { //nolint:gosec // G703: in a temp dir.
		t.Fatal(err)
	}
	meminfo := filepath.Join(dir, "meminfo")
	const info = "MemTotal:        8388608 kB\nMemFree:          100000 kB\nMemAvailable:    6291456 kB\n" +
		"SwapTotal:       2097152 kB\nSwapFree:        1048576 kB\n"
	if err := os.WriteFile(meminfo, []byte(info), 0o600); err != nil {
		t.Fatal(err)
	}

	const gib = 1 << 30
	const hdr = "13 1 0x01 147 39984 1000000 2000000\nname                            type data\n"
	line := func(key string, v uint64) string { return fmt.Sprintf("%-31s 4    %d\n", key, v) }
	tests := []struct {
		name string
		arc  string // "" is no file
		used uint64 // the second number printed
	}{
		{"no ZFS", "", 2 * gib},
		{"reclaimable cache", hdr + line("size", gib) + line("c_min", gib/4), gib + gib/4},
		{"not KiB aligned", hdr + line("size", gib+1000) + line("c_min", gib/4), gib + gib/4},
		{"size below c_min", hdr + line("size", gib/4) + line("c_min", gib), 2 * gib},
		{"more than is used", hdr + line("size", 4*gib) + line("c_min", 0), 0},
		{"only size", hdr + line("size", gib), 2 * gib},
		{"size not a number", hdr + "size 4 abc\n" + line("c_min", 5), 2 * gib},
		{"c_min not a number", hdr + line("size", gib) + "c_min 4 x\n", 2 * gib},
		{"last line wins", hdr + "size 4 1\n" + line("size", gib) + line("c_min", gib/4), gib + gib/4},
		{"empty file", "\n", 2 * gib},
	}
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			arc := filepath.Join(dir, fmt.Sprintf("arcstats%d", i)) // Not written for no ZFS.
			if tt.arc != "" {
				if err := os.WriteFile(arc, []byte(tt.arc), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			cmd := exec.CommandContext(t.Context(), "bash", script, meminfo, arc) //nolint:gosec // G204: bash is the one on PATH.
			cmd.Env = agentEnv(dir, filepath.Join(dir, "state"), "SERVER_URL=http://127.0.0.1:1")
			out, err := cmd.Output()
			if err != nil {
				t.Fatalf("linux_mem: %v", err)
			}
			want := fmt.Sprintf("%d %d %d %d", 8*gib, tt.used, 2*gib, gib)
			if got := strings.TrimSpace(string(out)); got != want {
				t.Errorf("linux_mem printed %q, want %q", got, want)
			}
		})
	}
}
