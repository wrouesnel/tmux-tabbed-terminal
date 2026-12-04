package tmuxinstall

import (
	"bytes"
	"context"
	"io"
	"os/exec"
	"strings"
	"testing"
)

func probe(release, system, machine, uid string) string {
	return release + "\n" + probeSep + "\n" + system + "\n" + machine + "\n" + uid + "\n"
}

func TestChoose(t *testing.T) {
	cases := []struct {
		name, out string
		method    Method
		sudo      bool
	}{
		{"noble", probe("NAME=\"Ubuntu\"\nID=ubuntu\nID_LIKE=debian\nVERSION_ID=\"24.04\"\nVERSION_CODENAME=noble", "Linux", "x86_64", "1000"), Apt, true},
		{"noble as root", probe("ID=ubuntu\nVERSION_CODENAME=noble", "Linux", "aarch64", "0"), Apt, false},
		{"jammy", probe("ID=ubuntu\nVERSION_CODENAME=jammy", "Linux", "x86_64", "1000"), Static, true},
		{"debian", probe("ID=debian\nVERSION_CODENAME=trixie", "Linux", "x86_64", "1000"), Static, true},
		{"mint", probe("ID=linuxmint\nID_LIKE=\"ubuntu debian\"\nVERSION_CODENAME=xia\nUBUNTU_CODENAME=noble", "Linux", "x86_64", "1000"), Static, true},
		{"fedora 44", probe("ID=fedora\nVERSION_ID=44", "Linux", "x86_64", "1000"), Copr, true},
		{"fedora 40", probe("ID=fedora\nVERSION_ID=40", "Linux", "x86_64", "1000"), Static, true},
		{"alma 9", probe("ID=\"almalinux\"\nID_LIKE=\"rhel centos fedora\"\nVERSION_ID=\"9.5\"", "Linux", "aarch64", "1000"), Copr, true},
		{"rocky 8", probe("ID=\"rocky\"\nID_LIKE=\"rhel centos fedora\"\nVERSION_ID=\"8.10\"", "Linux", "x86_64", "0"), Copr, false},
		{"rhel 7", probe("ID=\"rhel\"\nVERSION_ID=\"7.9\"", "Linux", "x86_64", "1000"), Static, true},
		{"no os-release", probe("", "Linux", "x86_64", "1000"), Static, true},
		{"mac", probe("", "Darwin", "arm64", "501"), Unsupported, false},
		{"riscv", probe("ID=ubuntu\nVERSION_CODENAME=noble", "Linux", "riscv64", "1000"), Unsupported, false},
		{"garbage", "nothing here", Unsupported, false},
	}
	for _, c := range cases {
		p := Choose(ParseProbe(c.out))
		if p.Method != c.method {
			t.Errorf("%s: method %d, want %d", c.name, p.Method, c.method)
			continue
		}
		if p.Method == Unsupported {
			continue
		}
		if got := strings.Contains(p.Script, "sudo "); got != c.sudo {
			t.Errorf("%s: sudo %v, want %v", c.name, got, c.sudo)
		}
		if len(p.Commands) == 0 || p.Source == "" {
			t.Errorf("%s: %+v", c.name, p)
		}
	}
}

// TestProbe runs the probe here.
func TestProbe(t *testing.T) {
	run := func(ctx context.Context, stdin io.Reader, stdout io.Writer, argv ...string) error {
		cmd := exec.CommandContext(ctx, argv[0], argv[1:]...) //nolint:gosec // test
		cmd.Stdin, cmd.Stdout = stdin, stdout
		return cmd.Run()
	}
	h, err := Probe(context.Background(), run)
	if err != nil {
		t.Fatal(err)
	}
	if h.System == "" || h.Machine == "" {
		t.Errorf("%+v", h)
	}
}

// TestArgv runs a plan's script the way a terminal would, with steps that pass and with
// one that fails, and checks the steps after a failure don't run.
func TestArgv(t *testing.T) {
	for _, c := range []struct {
		cmds []string
		want string
		not  string
	}{
		{[]string{"echo one", "echo 'two'"}, "is installed", "failed"},
		{[]string{"echo one", "false", "echo never-run"}, "failed", "never-run"},
	} {
		argv := Argv(Plan{Script: script(steps(c.cmds...))})
		cmd := exec.Command(argv[0], argv[1:]...) //nolint:gosec // test
		cmd.Stdin = strings.NewReader("\n")
		var out bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &out
		if err := cmd.Run(); err != nil {
			t.Fatalf("%v: %s", err, out.String())
		}
		got := out.String()
		if !strings.Contains(got, c.want) || strings.Contains(got, c.not+"\n") || !strings.Contains(got, "$ echo one") {
			t.Errorf("%v:\n%s", c.cmds, got)
		}
		if strings.ContainsAny(argv[2], "\n'") {
			t.Errorf("the command isn't one plain line: %q", argv[2])
		}
	}
}
