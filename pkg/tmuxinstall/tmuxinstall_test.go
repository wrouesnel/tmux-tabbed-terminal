package tmuxinstall

import (
	"bytes"
	"context"
	"io"
	"os"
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
		argv := Argv(Plan{Script: script(steps(c.cmds...)), done: "It is installed."})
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

// TestAdopt runs the plans that switch the running server, with a tmux whose adopt-server
// succeeds, fails before anything changed, or fails partway, when the server's started
// again.
func TestAdopt(t *testing.T) {
	dir := t.TempDir()
	fake := dir + "/tmux"
	log := dir + "/log"
	for _, c := range []struct {
		rc   string
		want []string
		ok   bool
	}{
		{"0", []string{"now the resumable build"}, true},
		{"1", []string{"wasn't switched"}, false},
		{"2", []string{"stopped partway", "start-server"}, false},
	} {
		body := "#!/bin/sh\necho \"$*\" >> " + log + "\ncase \"$*\" in *adopt-server*) exit " + c.rc + ";; esac\n"
		if err := os.WriteFile(fake, []byte(body), 0o700); err != nil { //nolint:gosec // test
			t.Fatal(err)
		}
		_ = os.Remove(log)
		argv := Argv(AdoptPlan([]string{fake, "-u", "-L", "it's"}))
		cmd := exec.Command(argv[0], argv[1:]...) //nolint:gosec // test
		cmd.Stdin = strings.NewReader("\n")
		var out bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &out
		if err := cmd.Run(); err != nil {
			t.Fatalf("%v: %s", err, out.String())
		}
		calls, _ := os.ReadFile(log)
		got := out.String() + string(calls)
		for _, w := range c.want {
			if !strings.Contains(got, w) {
				t.Errorf("adopt-server exiting %s: no %q in:\n%s", c.rc, w, got)
			}
		}
		if strings.Contains(got, "It failed") == c.ok {
			t.Errorf("adopt-server exiting %s:\n%s", c.rc, got)
		}
		if !strings.Contains(string(calls), "-u -L it's adopt-server") {
			t.Errorf("calls: %s", calls)
		}
	}

	p := WithAdopt(Choose(ParseProbe(probe("ID=ubuntu\nVERSION_CODENAME=noble", "Linux", "x86_64", "1000"))), []string{"/proc/9/exe", "-u"})
	if last := p.Commands[len(p.Commands)-1]; !strings.Contains(last, "'tmux' '-u' adopt-server") {
		t.Errorf("install then adopt: last command %q", last)
	}
}
