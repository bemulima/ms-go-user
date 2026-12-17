//go:build erl_student_test

package erlstudent

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

func privateDirectory(path string) bool {
	actual, err := filepath.EvalSymlinks(path)
	if err != nil || actual != path || !filepath.IsAbs(path) {
		return false
	}
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == os.Geteuid()
}

// The owner mounts one durable, private decision directory for this TEST.
// A crash even before fsync leaves no permission to retry automatically.
func spend(path string) func(context.Context, Decision) error {
	return func(ctx context.Context, d Decision) error {
		if ctx.Err() != nil || !privateDirectory(path) || !validPin(d.Plan) {
			return denied
		}
		dir, err := os.Open(path)
		if err != nil {
			return denied
		}
		defer dir.Close()
		file, err := os.OpenFile(filepath.Join(path, "activate-"+d.Plan+".spent"),
			os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return denied
		}
		_, written := fmt.Fprintf(file, "%x\n", sha256.Sum256(d.Grant))
		synced, closed := file.Sync(), file.Close()
		if written != nil || synced != nil || closed != nil || dir.Sync() != nil || ctx.Err() != nil {
			return denied
		}
		return nil
	}
}
