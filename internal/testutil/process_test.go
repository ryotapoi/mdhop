package testutil

import (
	"errors"
	"os"
	"strings"
	"testing"
)

func TestCaptureProcessOutputRestoresStreamOnErrorAndPanic(t *testing.T) {
	original := os.Stdout
	failure := errors.New("command failed")
	output, err := CaptureProcessOutput(t, Stdout, func() error {
		if _, err := os.Stdout.WriteString("before failure"); err != nil {
			return err
		}
		return failure
	})
	if os.Stdout != original || output != "before failure" || !errors.Is(err, failure) {
		t.Fatalf("stdout restored=%t, output=%q, error=%v", os.Stdout == original, output, err)
	}

	func() {
		defer func() {
			if value := recover(); value != failure {
				t.Errorf("capture panic = %v, want %v", value, failure)
			}
		}()
		CaptureProcessOutput(t, Stdout, func() error { panic(failure) })
	}()
	if os.Stdout != original {
		t.Fatal("stdout was not restored after panic")
	}
}

func TestCaptureProcessOutputNestsLargeStreams(t *testing.T) {
	oldStdout, oldStderr := os.Stdout, os.Stderr
	wantStdout := strings.Repeat("stdout\n", 1<<18)
	wantStderr := strings.Repeat("stderr\n", 1<<18)
	var stderr string
	stdout, err := CaptureProcessOutput(t, Stdout, func() error {
		var err error
		stderr, err = CaptureProcessOutput(t, Stderr, func() error {
			if _, err := os.Stdout.WriteString(wantStdout); err != nil {
				return err
			}
			_, err := os.Stderr.WriteString(wantStderr)
			return err
		})
		if os.Stderr != oldStderr {
			t.Error("stderr was not restored after inner capture")
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if stdout != wantStdout {
		t.Errorf("captured stdout differs from expected output (got %d bytes, want %d)", len(stdout), len(wantStdout))
	}
	if stderr != wantStderr {
		t.Errorf("captured stderr differs from expected output (got %d bytes, want %d)", len(stderr), len(wantStderr))
	}
	if os.Stdout != oldStdout || os.Stderr != oldStderr {
		t.Error("stdout or stderr was not restored after capture")
	}
}
