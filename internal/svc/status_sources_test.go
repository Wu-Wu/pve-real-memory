package svc

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Wu-Wu/pve-real-memory/internal/config"
)

func TestSourcesTableVerdicts(t *testing.T) {
	now := time.Now()
	sockets := t.TempDir()
	confDir := t.TempDir()
	ovr := t.TempDir()

	// 101: qga/freebsd, fresh override
	os.WriteFile(filepath.Join(sockets, "101.qga"), nil, 0o600)
	os.WriteFile(filepath.Join(confDir, "101.conf"), []byte("name: opnsense\nostype: other\n"), 0o644)
	writeMem(t, ovr, 101, now.Add(-2*time.Second))

	// 781: talos pinned, stale override BUT running (socket) → red
	os.WriteFile(filepath.Join(sockets, "781.qga"), nil, 0o600)
	os.WriteFile(filepath.Join(confDir, "781.conf"), []byte("name: helios\n"), 0o644)
	writeMem(t, ovr, 781, now.Add(-10*time.Minute))

	// 782: talos pinned, expired override, stopped (no socket, no .status) → normal
	writeMem(t, ovr, 782, now.Add(-30*time.Minute))

	// 202: explicit ssh source, disabled → disabled row
	// 203: auto socket, never got data → red (running, missing file)
	os.WriteFile(filepath.Join(sockets, "203.qga"), nil, 0o600)
	os.WriteFile(filepath.Join(confDir, "203.conf"), []byte("name: ubuntu\n"), 0o644)
	// 204: auto socket but excluded → absent from the table
	os.WriteFile(filepath.Join(sockets, "204.qga"), nil, 0o600)

	cfg, err := config.Parse([]byte(`
overrideDir: "` + ovr + `"
autoDiscovery:
  enabled: true
  exclude: [204]
qga:
  socketDir: "` + sockets + `"
sources:
  - vmid: 101
    method: qga
    os: freebsd
  - vmid: 781
    os: talos
    host: 10.0.5.23:1127
  - vmid: 782
    os: talos
    host: 10.0.5.24
  - vmid: 202
    method: ssh
    os: linux
    host: 10.0.0.9
    enabled: false
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	out := SourcesText(CollectSources(cfg, confDir, now))
	lines := map[string]string{} // by vmid column
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(strings.TrimSpace(line))
		if len(f) > 1 && (f[0] == "(auto)" || strings.TrimLeft(f[0], "0123456789") == "") {
			lines[f[0]] = line
		}
	}
	checks := []struct{ key, want string }{
		{"101", "fresh — hook overrides mem"},
		{"101", "qga/freebsd"},
		{"101", "opnsense"},
		{"781", "http://10.0.5.23:1127/meminfo"},
		{"781", "STALE: hook ignores it"},
		{"781", "journalctl -u pve-real-memory | grep vmid=781"},
		{"782", "http://10.0.5.24:1027/meminfo"},
		{"782", "expired — VM stopped"},
		{"202", "ssh/linux 10.0.0.9"},
		{"202", "disabled by config"},
		{"(auto)", "ubuntu"},
		{"(auto)", "STALE: hook ignores it"}, // 203: socket present, no data
	}
	for _, c := range checks {
		if !strings.Contains(lines[c.key], c.want) {
			t.Errorf("row %q missing %q; rows:\n%s", c.key, c.want, out)
		}
	}
	if _, ok := lines["204"]; ok {
		t.Errorf("excluded vmid appeared:\n%s", out)
	}
	if n := strings.Count(out, "qga (auto)"); n != 1 {
		t.Errorf("want exactly one auto row, got %d:\n%s", n, out)
	}
}

func writeMem(t *testing.T, dir string, vmid int, mtime time.Time) {
	t.Helper()
	p := filepath.Join(dir, strconv.Itoa(vmid)+".mem")
	if err := os.WriteFile(p, []byte("123\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(p, mtime, mtime); err != nil {
		t.Fatal(err)
	}
}
