package config

import (
	"strings"
	"testing"
	"time"
)

func TestParseDefaults(t *testing.T) {
	cfg, err := Parse([]byte("autoDiscovery:\n  enabled: true\n"))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if cfg.Interval.Duration() != DefaultInterval {
		t.Errorf("interval default = %v, want %v", cfg.Interval, DefaultInterval)
	}
	if cfg.MaxParallel != DefaultMaxParallel {
		t.Errorf("maxParallel default = %d", cfg.MaxParallel)
	}
	if cfg.SSH.User != "root" || cfg.SSH.Port != 22 {
		t.Errorf("ssh defaults wrong: %+v", cfg.SSH)
	}
	if !cfg.StrictHostKeys() {
		t.Error("strictHostKeys must default to true")
	}
	if !cfg.AutoRepairEnabled() {
		t.Error("autoRepair must default to true")
	}
	if cfg.OverrideDir == "" {
		t.Error("overrideDir must default")
	}
}

func TestParseQuotedVMIDNormalizes(t *testing.T) {
	// The legacy config's classic footgun: "vmid": "101" as a string.
	cfg, err := Parse([]byte(`
sources:
  - vmid: "101"
    method: http
    host: 10.0.0.5
`))
	if err != nil {
		t.Fatalf("quoted vmid must be accepted: %v", err)
	}
	if cfg.Sources[0].VMID != 101 {
		t.Errorf("vmid = %d, want 101", cfg.Sources[0].VMID)
	}
}

func TestParseRejectsBadVMID(t *testing.T) {
	for _, s := range []string{`"x"`, `" 10"`, `"10 "`, `"0"`, `"-3"`} {
		if _, err := Parse([]byte("sources:\n  - vmid: " + s + "\n")); err == nil {
			t.Errorf("vmid %s must be rejected", s)
		}
	}
}

func TestSourceDefaultsAndURL(t *testing.T) {
	cfg, err := Parse([]byte(`
sources:
  - vmid: 303
    method: http
    host: 192.168.1.30
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	s := cfg.Sources[0]
	if s.OS != OSAuto {
		t.Errorf("os default = %q", s.OS)
	}
	if !s.EnabledOrTrue() {
		t.Error("enabled must default to true")
	}
	if got := SourceURL(&s); got != "http://192.168.1.30:1027/meminfo" {
		t.Errorf("SourceURL = %q", got)
	}
}

func TestValidateErrors(t *testing.T) {
	tests := map[string]string{
		"duplicate vmid": `
sources:
  - vmid: 101
    method: qga
  - vmid: 101
    method: http
    host: h
`,
		"ssh without host": `
sources:
  - vmid: 101
    method: ssh
`,
		"windows over ssh": `
sources:
  - vmid: 101
    method: ssh
    host: h
    os: windows
`,
		"talos over ssh": `
sources:
  - vmid: 101
    method: ssh
    host: h
    os: talos
`,
		"unknown method": `
sources:
  - vmid: 101
    method: carrier-pigeon
`,
		"unknown field": `
intervalle: 5s
`,
		"bad duration": `
interval: 5secs
`,
		"http without target": `
sources:
  - vmid: 101
    method: http
`,
	}
	for name, body := range tests {
		if _, err := Parse([]byte(body)); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}

func TestSSHAutoDefaultsToLinux(t *testing.T) {
	cfg, err := Parse([]byte(`
sources:
  - vmid: 101
    method: ssh
    host: 10.0.0.1
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if cfg.Sources[0].OS != OSLinux {
		t.Errorf("ssh+auto os = %q, want linux", cfg.Sources[0].OS)
	}
}

func TestDisabledSourceStaysDisabled(t *testing.T) {
	cfg, err := Parse([]byte(`
sources:
  - vmid: 101
    method: qga
    enabled: false
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if cfg.Sources[0].EnabledOrTrue() {
		t.Error("enabled:false must stick")
	}
}

func TestDurationUnitsAreReal(t *testing.T) {
	cfg, err := Parse([]byte("interval: 1m30s\nmaxParallel: 3\n"))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if cfg.Interval.Duration() != 90*time.Second {
		t.Errorf("interval = %v", cfg.Interval)
	}
}

func TestIntervalFloor(t *testing.T) {
	if _, err := Parse([]byte("interval: 100ms\n")); err == nil {
		t.Error("sub-second interval must be rejected")
	} else if !strings.Contains(err.Error(), "at least") {
		t.Errorf("error text = %v", err)
	}
}

func TestTalosOSAccepted(t *testing.T) {
	cfg, err := Parse([]byte(`
sources:
  - vmid: 301
    method: qga
    os: talos
  - vmid: 302
    method: http
    os: talos
    host: 10.0.0.8
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if cfg.Sources[0].OS != OSTalos || cfg.Sources[1].OS != OSTalos {
		t.Errorf("talos os lost: %+v", cfg.Sources)
	}
}

func TestTalosHostPort(t *testing.T) {
	cases := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{"10.0.5.23", "10.0.5.23:1027", false},         // default port
		{"10.0.5.23:1127", "10.0.5.23:1127", false},    // explicit passthrough
		{"node1.example", "node1.example:1027", false}, // name, default port
		{"node1.example:1127", "node1.example:1127", false},
		{"fe80::1", "[fe80::1]:1027", false},   // bare IPv6 gets brackets
		{"[fe80::1]", "[fe80::1]:1027", false}, // already bracketed
		{"[fe80::1]:1127", "[fe80::1]:1127", false},
		{"", "", true},
		{"10.0.5.23:abc", "", true},
		{"10.0.5.23:0", "", true},
		{"10.0.5.23:70000", "", true},
	}
	for _, c := range cases {
		got, err := TalosHostPort(c.in)
		if c.wantErr {
			if err == nil {
				t.Errorf("TalosHostPort(%q) = %q, want error", c.in, got)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Errorf("TalosHostPort(%q) = %q, %v; want %q", c.in, got, err, c.want)
		}
	}
}

func TestSourceURLExplicitPort(t *testing.T) {
	cfg, err := Parse([]byte(`
sources:
  - vmid: 781
    os: talos
    host: 10.0.5.23:1127
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if got := SourceURL(&cfg.Sources[0]); got != "http://10.0.5.23:1127/meminfo" {
		t.Errorf("SourceURL = %q", got)
	}
	if _, err := Parse([]byte(`
sources:
  - vmid: 782
    os: talos
    host: 10.0.5.23:notaport
`)); err == nil {
		t.Error("invalid host:port must fail validation")
	}
}
