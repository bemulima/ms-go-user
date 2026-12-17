package fixture

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/example/user-service/internal/domain"
)

const (
	principal = "abcde123-1234-4000-8000-123456789abc"
	address   = "student@example.test"
	key       = "student"
	epoch     = 1700000000
)

type records struct {
	email, id       *domain.User
	emailErr, idErr error
	calls           int
}

func (r *records) FindByEmail(ctx context.Context, email string) (*domain.User, error) {
	if email != address || ctx.Err() != nil {
		panic("unexpected lookup")
	}
	r.calls++
	return r.email, r.emailErr
}
func (r *records) FindByID(ctx context.Context, id string) (*domain.User, error) {
	if id != principal || ctx.Err() != nil {
		panic("unexpected lookup")
	}
	r.calls++
	return r.id, r.idErr
}

func scope() Scope {
	return Scope{Namespace: "erl-fixture", RunID: strings.Repeat("1", 32), AuthRevision: strings.Repeat("a", 40), UserRevision: strings.Repeat("b", 40), DataSHA256: strings.Repeat("c", 64), FixtureSHA256: "14e78b71c63069a3e97f17bd8b1951137fab84237c0dc25869cf12a4bfac5598", Action: "seed", Status: "ACTIVE"}
}

func user(status domain.UserStatus) *domain.User {
	return &domain.User{ID: principal, Email: address, IsActive: true, Status: status, Profile: &domain.UserProfile{ID: "profile", UserID: principal}}
}

type sample struct {
	*Inspector
	query       Grant
	observation Observation
	db          *records
	ctx         context.Context
	signer      ed25519.PrivateKey
}

func setup(t *testing.T, action string) *sample {
	t.Helper()
	pub, signer, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	s := scope()
	s.Action = action
	db := &records{emailErr: ErrNotFound}
	if action != "seed" {
		s.PrincipalID = principal
		status := domain.UserStatusActive
		if action == "activate" {
			status = domain.UserStatusNew
		}
		db = &records{email: user(status), id: user(status)}
	}
	f := &sample{query: Grant{Schema: "fixture.test.v1", Scope: s, IssuedAt: epoch, ExpiresAt: epoch + 300},
		observation: Observation{Scope: s, Tier: "TEST", Role: "student", Isolated: true, DataReady: true}, db: db, ctx: ctx, signer: signer}
	f.Inspector, err = NewInspector(pub, func(context.Context) (Observation, error) { return f.observation, nil }, db)
	if err != nil {
		t.Fatal(err)
	}
	clear(pub)
	f.now = func() time.Time { return time.Unix(epoch+1, 0) }
	return f
}

func (f *sample) sign() []byte {
	raw, err := json.Marshal(f.query)
	if err != nil {
		panic(err)
	}
	return ed25519.Sign(f.signer, raw)
}
func (f *sample) verify(t *testing.T, expected State, calls int) {
	t.Helper()
	got, err := f.Inspect(f.ctx, f.query, f.sign(), key, address)
	check(t, got, err, expected)
	if f.db.calls != calls {
		t.Fatalf("got %d lookups, want %d", f.db.calls, calls)
	}
}
func check(t *testing.T, got State, err error, expected State) {
	t.Helper()
	if got != expected || (expected == Unknown && err != errDenied) || (expected == Conflict && err != errMismatch) ||
		((expected == Present || expected == Absent) && err != nil) {
		t.Fatalf("unexpected state %s (error %v)", got, err)
	}
}

func TestAuthUserGrantCanonicalVector(t *testing.T) {
	f := setup(t, "seed")
	raw, _ := json.Marshal(f.query)
	hash := sha256.Sum256(raw)
	if hex.EncodeToString(hash[:]) != "6a8811629e38834893855cafb06a7b671c5f1562b991addf1211dadd7ed171e1" {
		t.Fatal("cross-owner encoding changed")
	}
	f.verify(t, Absent, 1)
}

func TestPresenceAndActivationOnlyReadUser(t *testing.T) {
	for _, action := range []string{"reuse", "activate"} {
		t.Run(action, func(t *testing.T) {
			f := setup(t, action)
			before := f.db.email.Status
			f.verify(t, Present, 2)
			if f.db.email.Status != before || f.db.id.Status != before {
				t.Fatal("mutation")
			}
		})
	}
	f := setup(t, "reuse")
	f.query.Status = "NEW_USER"
	f.observation.Status = f.query.Status
	f.db.email, f.db.id = user(domain.UserStatusNew), user(domain.UserStatusNew)
	f.verify(t, Present, 2)
}

func TestOnlyExplicitMissMeansAbsent(t *testing.T) {
	for _, err := range []error{nil, errors.New("record not found"), errors.Join(ErrNotFound, errors.New(address))} {
		f := setup(t, "seed")
		f.db.emailErr = err
		f.verify(t, Unknown, 1)
	}
	f := setup(t, "seed")
	f.db.email, f.db.emailErr = user(domain.UserStatusNew), nil
	f.verify(t, Conflict, 1)
	f = setup(t, "reuse")
	f.db.email, f.db.emailErr = nil, ErrNotFound
	f.verify(t, Conflict, 1)
}

func TestPrincipalEmailProfileAndStatusConflict(t *testing.T) {
	for name, change := range map[string]func(*domain.User){
		"UUID":        func(u *domain.User) { u.ID = "other" },
		"email":       func(u *domain.User) { u.Email = "other@example.test" },
		"status":      func(u *domain.User) { u.Status = domain.UserStatusActive },
		"default":     func(u *domain.User) { u.Status = "" },
		"blocked":     func(u *domain.User) { u.Status = domain.UserStatusBlocked },
		"flag":        func(u *domain.User) { u.IsActive = false },
		"no profile":  func(u *domain.User) { u.Profile = nil },
		"wrong owner": func(u *domain.User) { u.Profile.UserID = "other" },
	} {
		t.Run(name, func(t *testing.T) {
			f := setup(t, "activate")
			change(f.db.email)
			f.verify(t, Conflict, 1)
			f = setup(t, "activate")
			change(f.db.id)
			f.verify(t, Conflict, 2)
		})
	}
	f := setup(t, "reuse")
	f.db.id.UpdatedAt = time.Now()
	f.verify(t, Conflict, 2)
	f = setup(t, "reuse")
	f.db.id, f.db.idErr = nil, errors.New(address)
	f.verify(t, Unknown, 2)
}

func TestInvalidSignedScopesDeniedBeforeLookup(t *testing.T) {
	for name, change := range map[string]func(*Grant){
		"schema":                func(g *Grant) { g.Schema = "other" },
		"namespace":             func(g *Grant) { g.Namespace = "main" },
		"run":                   func(g *Grant) { g.RunID = strings.Repeat("0", 32) },
		"auth":                  func(g *Grant) { g.AuthRevision = "main" },
		"user":                  func(g *Grant) { g.UserRevision = "main" },
		"data":                  func(g *Grant) { g.DataSHA256 = "" },
		"fixture":               func(g *Grant) { g.FixtureSHA256 = strings.Repeat("d", 64) },
		"action":                func(g *Grant) { g.Action = "reset" },
		"seed with UUID":        func(g *Grant) { g.PrincipalID = principal },
		"activate without UUID": func(g *Grant) { g.Action = "activate" },
		"zero UUID":             func(g *Grant) { g.Action = "reuse"; g.PrincipalID = "00000000-0000-0000-0000-000000000000" },
		"unsafe status":         func(g *Grant) { g.Status = "BLOCKED" },
		"wrong transition":      func(g *Grant) { g.Action = "activate"; g.PrincipalID = principal; g.Status = "NEW_USER" },
		"future":                func(g *Grant) { g.IssuedAt = epoch + 2 },
		"expired":               func(g *Grant) { g.ExpiresAt = epoch + 1 },
		"ttl":                   func(g *Grant) { g.ExpiresAt = epoch + 301 },
	} {
		t.Run(name, func(t *testing.T) {
			f := setup(t, "seed")
			change(&f.query)
			f.observation.Scope = f.query.Scope
			f.verify(t, Unknown, 0)
		})
	}
}

func TestSignatureContextAndFixtureBinding(t *testing.T) {
	f := setup(t, "seed")
	sig := f.sign()
	for _, pair := range [][2]string{{"other", address}, {key, "other@example.test"}, {key, "a..b@example.test"}, {key, "student@example.com"}} {
		got, err := f.Inspect(f.ctx, f.query, sig, pair[0], pair[1])
		check(t, got, err, Unknown)
	}
	got, err := f.Inspect(context.Background(), f.query, sig, key, address)
	check(t, got, err, Unknown)
	sig[0] ^= 1
	got, err = f.Inspect(f.ctx, f.query, sig, key, address)
	check(t, got, err, Unknown)
	if f.db.calls != 0 {
		t.Fatal("unauthorized lookup")
	}
}

func TestGuardMustMatchBeforeAndAfter(t *testing.T) {
	for name, change := range map[string]func(*Observation){
		"lease":     func(o *Observation) { o.RunID = strings.Repeat("d", 32) },
		"tier":      func(o *Observation) { o.Tier = "MAIN" },
		"role":      func(o *Observation) { o.Role = "admin" },
		"isolation": func(o *Observation) { o.Isolated = false },
		"readiness": func(o *Observation) { o.DataReady = false },
		"action":    func(o *Observation) { o.Action = "activate" },
		"data":      func(o *Observation) { o.DataSHA256 = strings.Repeat("f", 64) },
		"revision":  func(o *Observation) { o.AuthRevision = strings.Repeat("d", 40) },
	} {
		t.Run(name, func(t *testing.T) {
			f := setup(t, "seed")
			change(&f.observation)
			f.verify(t, Unknown, 0)
			f = setup(t, "seed")
			f.guard = func(context.Context) (Observation, error) {
				if f.db.calls > 0 {
					change(&f.observation)
				}
				return f.observation, nil
			}
			f.verify(t, Unknown, 1)
		})
	}
	f := setup(t, "activate")
	f.guard = func(context.Context) (Observation, error) {
		if f.db.calls == 1 {
			f.now = func() time.Time { return time.Unix(f.query.ExpiresAt, 0) }
		}
		return f.observation, nil
	}
	f.verify(t, Unknown, 1)
}
