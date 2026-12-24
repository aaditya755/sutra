package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// Exercise main in a subprocess because it exits on invalid input. The caller
// explicitly removes the database setting, even if it is configured locally.
func TestCLIWithoutSettings(t *testing.T) {
	if os.Getenv("SUTRA_TEST_CLI_CHILD") == "1" {
		os.Args = append([]string{"sutra"}, os.Args[3:]...)
		main()
		os.Exit(0)
	}

	for _, tt := range []struct {
		name string
		args []string
		code int
		want string
		help bool
	}{
		{name: "help", args: []string{"help"}, help: true},
		{name: "short help", args: []string{"-h"}, help: true},
		{name: "long help", args: []string{"--help"}, help: true},
		{name: "unknown", args: []string{"typo"}, code: 2, want: `unknown command "typo"`, help: true},
		{name: "no command", code: 2, help: true},
		{name: "version", args: []string{"version"}, want: version + "\n"},
		{name: "server", args: []string{"server"}, code: 2, want: "config: SUTRA_DATABASE_URL is required"},
		{name: "migrate", args: []string{"migrate"}, code: 2, want: "config: SUTRA_DATABASE_URL is required"},
		{name: "verify payloads", args: []string{"verify-payloads"}, code: 2, want: "config: SUTRA_DATABASE_URL is required"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cmd := exec.Command(os.Args[0], append([]string{"-test.run=^TestCLIWithoutSettings$", "--"}, tt.args...)...)
			cmd.Env = append(cmd.Environ(), "SUTRA_TEST_CLI_CHILD=1", "SUTRA_DATABASE_URL=")
			var stdout, stderr bytes.Buffer
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			code := 0
			if err := cmd.Run(); err != nil {
				var exit *exec.ExitError
				if !errors.As(err, &exit) {
					t.Fatal(err)
				}
				code = exit.ExitCode()
			}
			if code != tt.code {
				t.Errorf("exit code = %d, want %d (stdout=%q, stderr=%q)", code, tt.code, stdout.String(), stderr.String())
			}
			out, other := stdout.String(), stderr.String()
			if tt.code != 0 {
				out, other = other, out
			}
			if other != "" || !strings.Contains(out, tt.want) {
				t.Errorf("output = %q, other stream = %q; want %q on the expected stream only", out, other, tt.want)
			}
			if tt.help {
				for _, part := range []string{"usage: sutra", "server", "migrate", "verify-payloads", "version", "--help"} {
					if !strings.Contains(out, part) {
						t.Errorf("help missing %q: %q", part, out)
					}
				}
				if strings.Contains(out, "SUTRA_DATABASE_URL") {
					t.Errorf("help unexpectedly reads configuration: %q", out)
				}
			}
		})
	}
}
