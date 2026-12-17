//go:build erl_student_test

package fixture

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
)

// CurrentActivation revalidates the signed operation at the write boundary.
// It never reads the user from a second connection inside the transaction.
func (a *AdmissionReader) CurrentActivation(ctx context.Context, raw, signature []byte, lease, email string) bool {
	if a == nil || ctx == nil || ctx.Err() != nil || len(raw) > 1024 || !nonzeroHex(lease, 64) ||
		a.current == nil || !ed25519.Verify(a.inspector.key, raw, signature) {
		return false
	}
	if _, ok := ctx.Deadline(); !ok {
		return false
	}
	var g Grant
	if json.Unmarshal(raw, &g) != nil || g.Action != "activate" || !g.valid("student-v1", email) {
		return false
	}
	canonical, err := json.Marshal(g)
	if err != nil || !bytes.Equal(canonical, raw) || !a.inspector.trusted(ctx, g) {
		return false
	}
	statement, err := approvalBytes(g, lease, a.inspector.key)
	if err != nil {
		return false
	}
	held, sig, err := a.current(ctx)
	return err == nil && held == lease && ed25519.Verify(a.ownerKey, statement, sig) &&
		a.inspector.trusted(ctx, g) && ctx.Err() == nil
}
