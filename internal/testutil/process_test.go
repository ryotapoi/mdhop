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

func TestCaptureProcessOutputRejectsParallelTests(t *testing.T) {
	t.Run("parallel test", func(t *testing.T) {
		t.Parallel()
		assertParallelCapturePanics(t)
	})
	t.Run("parallel ancestor", func(t *testing.T) {
		t.Parallel()
		t.Run("child", assertParallelCapturePanics)
	})
}

func assertParallelCapturePanics(t *testing.T) {
	t.Helper()
	original := os.Stdout
	defer func() {
		value, ok := recover().(string)
		if !ok || !strings.Contains(value, "t.Parallel") {
			t.Errorf("parallel capture panic = %q, want testing.T parallel rejection", value)
		}
		if os.Stdout != original {
			t.Error("parallel capture replaced stdout before rejecting the test")
		}
	}()
	CaptureProcessOutput(t, Stdout, func() error {
		t.Error("parallel capture ran its callback")
		return nil
	})
}
