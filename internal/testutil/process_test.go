package testutil

import (
	"errors"
	"os"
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
