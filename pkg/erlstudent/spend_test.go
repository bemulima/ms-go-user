//go:build erl_student_test

package erlstudent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDecisionRaceAndRestart(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil || os.Chmod(root, 0700) != nil {
		t.Fatal("private directory")
	}
	d := Decision{Plan: strings.Repeat("a", 64), Grant: []byte("synthetic")}
	out := make(chan error, 2)
	for i := 0; i < 2; i++ {
		go func() { out <- spend(root)(context.Background(), d) }()
	}
	if (<-out == nil) == (<-out == nil) || spend(root)(context.Background(), d) == nil {
		t.Fatal("expected exactly one durable decision")
	}
}
