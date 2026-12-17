//go:build erl_test_owner

package fixture

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
)

// Target identifies one dedicated TEST pool in the owner composition.
type Target struct{ identity byte }

// Reviewed is supplied by the supervisor under the exclusive TEST lease.
// Resolve allocation from the Auth reservation, never from scenario arguments.
// For Auth seed the allocation must come from the normal signup proof flow.
type Reviewed struct {
	Target                         *Target
	Variables, Password, Principal string
}
type Decisions func(context.Context, string) (Reviewed, []byte, []byte, error)

type decision struct {
	Schema    string `json:"schema"`
	Lease     string `json:"lease_sha256"`
	GrantKey  string `json:"grant_key_sha256"`
	Variables string `json:"variables_sha256"`
	Password  string `json:"password_sha256"`
	Before    string `json:"before"`
	After     string `json:"after"`
	Grant     Grant  `json:"grant"`
}

func (d decision) message(owner string) []byte {
	b, _ := json.Marshal(struct {
		Owner    string   `json:"owner"`
		Decision decision `json:"decision"`
	}{owner, d})
	return b
}
func digest(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }

// Change is opaque. The persistence adapter must recheck it immediately before commit.
type Change struct {
	grant            Grant
	reviewed         Reviewed
	id, email, lease string
	check            func(context.Context) bool
}

func (c Change) Current(ctx context.Context) bool {
	return ctx != nil && c.check != nil && c.check(ctx)
}
func (c Change) DecisionID() string   { return c.id }
func (c Change) Lease() string        { return c.lease }
func (c Change) Grant() Grant         { return c.grant }
func (c Change) Email() string        { return c.email }
func (c Change) Allocation() Reviewed { return c.reviewed }

// Writer is bound once by trusted composition, independently of the request.
type Writer struct {
	reader    *AdmissionReader
	peer      ed25519.PublicKey
	decisions Decisions
}

func (a *AdmissionReader) BindWriter(peer ed25519.PublicKey, decisions Decisions) (*Writer, error) {
	if a == nil || a.current == nil || decisions == nil || len(peer) != 32 || bytes.Equal(peer, a.ownerKey) || bytes.Equal(peer, a.inspector.key) || [32]byte(peer) == [32]byte{} || [32]byte(peer) == [32]byte{1} {
		return nil, errDenied
	}
	return &Writer{a, bytes.Clone(peer), decisions}, nil
}

func (w *Writer) Prepare(ctx context.Context, raw, sig []byte, lease, fixtureKey, email string) (Change, error) {
	if w == nil || w.reader == nil || len(raw) > 1024 || len(sig) != 64 {
		return Change{}, errDenied
	}
	raw, sig = bytes.Clone(raw), bytes.Clone(sig)
	var g Grant
	if json.Unmarshal(raw, &g) != nil || (g.Action != "seed" && g.Action != "activate") {
		return Change{}, errDenied
	}
	a := w.reader
	state, err := a.Read(ctx, raw, sig, lease, fixtureKey, email)
	before, after, want := "ABSENT", "NEW_USER", Absent
	if g.Action == "activate" {
		before, after, want = "NEW_USER", "ACTIVE", Present
	}
	if err != nil || state != string(want) {
		return Change{}, errDenied
	}
	id := digest(raw)
	r, _, _, err := w.decisions(ctx, id)
	if err != nil || r.Target == nil || !nonzeroHex(r.Variables, 64) || !nonzeroHex(r.Password, 64) || !uuidPattern.MatchString(r.Principal) || strings.Trim(r.Principal, "0-") == "" ||
		(g.Action == "activate" && g.PrincipalID != r.Principal) {
		return Change{}, errDenied
	}
	d := decision{"fixture.change.v1", lease, digest(a.inspector.key), r.Variables, r.Password, before, after, g}
	approval, err := approvalBytes(g, lease, a.inspector.key)
	if err != nil {
		return Change{}, errDenied
	}
	check := func(c context.Context) bool {
		if ctx.Err() != nil || c.Err() != nil {
			return false
		}
		held, signature, e := a.current(c)
		if e != nil || held != lease || !ed25519.Verify(a.ownerKey, approval, signature) {
			return false
		}
		current, auth, user, e := w.decisions(c, id)
		return e == nil && current == r && ed25519.Verify(w.peer, d.message("ms-go-auth"), auth) && ed25519.Verify(a.ownerKey, d.message("ms-go-user"), user) && a.inspector.trusted(c, g) && ctx.Err() == nil
	}
	if !check(ctx) {
		return Change{}, errDenied
	}
	return Change{g, r, id, email, lease, check}, nil
}
