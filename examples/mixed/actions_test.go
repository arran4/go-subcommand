package mixed_test

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

func TestCLI(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "mixed")
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	// Build with the same toolchain that runs this test, including Go 1.22 in CI.
	build := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), "build", "-o", binary, "./cmd/mixed")
	build.Env = append(os.Environ(), "GOTOOLCHAIN=local", "GOWORK=off")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build mixed: %v\n%s", err, output)
	}

	cases := []struct {
		name   string
		args   []string
		stdout string
		stderr string
		status int
	}{
		{
			name: "defaults",
			args: []string{"run", "input.txt", "a"},
			stdout: `input "input.txt"
profile "local"
tag "plain"
word "a"
`,
		},
		{
			name: "interspersed repeated options and literals",
			args: []string{
				"run", "input.txt", "a", "--tag=red", "--limit=2", "b",
				"--profile=ci", "-t", "blue", "--foreign=x", "--", "--tag=literal",
			},
			stdout: `input "input.txt"
profile "ci"
word "a"
tag "red"
limit 2
word "b"
tag "blue"
foreign "--foreign=x"
word "--tag=literal"
`,
		},
		{
			name:   "standalone unmatched collector",
			args:   []string{"collect", "input.txt", "--foreign=x", "extra"},
			stdout: "input \"input.txt\", foreign [\"--foreign=x\" \"extra\"]\n",
		},
		{
			name:   "invalid integer",
			args:   []string{"run", "input.txt", "a", "--limit=no"},
			stderr: "Error: invalid value for flag --limit=no: strconv.Atoi: parsing \"no\": invalid syntax\n",
			status: 1,
		},
		{
			name:   "missing value",
			args:   []string{"run", "input.txt", "a", "--limit"},
			stderr: "Error: flag --limit requires a value\n",
			status: 1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			cli := exec.Command(binary, tc.args...)
			cli.Stdout, cli.Stderr = &stdout, &stderr
			status := 0
			if err := cli.Run(); err != nil {
				var exitErr *exec.ExitError
				if !errors.As(err, &exitErr) {
					t.Fatalf("execute mixed: %v", err)
				}
				status = exitErr.ExitCode()
			}
			if status != tc.status {
				t.Errorf("exit status = %d, want %d", status, tc.status)
			}
			if got := stdout.String(); got != tc.stdout {
				t.Errorf("stdout = %q, want %q", got, tc.stdout)
			}
			if got := stderr.String(); got != tc.stderr {
				t.Errorf("stderr = %q, want %q", got, tc.stderr)
			}
		})
	}
}
