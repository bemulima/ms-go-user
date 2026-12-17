package postgres

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/example/user-service/internal/domain"
	"github.com/example/user-service/internal/usecase/fixture"
)

func TestOnlyExactGormAbsenceIsAdmitted(t *testing.T) {
	for _, err := range []error{nil, fixture.ErrNotFound, errors.New(gorm.ErrRecordNotFound.Error()), errors.Join(gorm.ErrRecordNotFound, context.Canceled)} {
		if _, got := fixtureResult(nil, err); got == fixture.ErrNotFound {
			t.Fatal("ambiguous absence")
		}
	}
	if _, got := fixtureResult(&domain.User{}, gorm.ErrRecordNotFound); got == fixture.ErrNotFound {
		t.Fatal("contradictory lookup")
	}
	if _, got := fixtureResult(nil, gorm.ErrRecordNotFound); got != fixture.ErrNotFound {
		t.Fatal("lost explicit miss")
	}
}

// No network, SQL or live grant. The fake driver only supports read-only
// transactions and never returns a real connection.
type driverStub struct {
	driver.Driver
	driver.Conn
	failCommit bool
	reads      int
}

func (d *driverStub) Connect(context.Context) (driver.Conn, error) { return d, nil }
func (d *driverStub) Close() error                                 { return nil }
func (d *driverStub) BeginTx(_ context.Context, opts driver.TxOptions) (driver.Tx, error) {
	if !opts.ReadOnly || opts.Isolation != driver.IsolationLevel(sql.LevelRepeatableRead) {
		return nil, errors.New("wrong transaction options")
	}
	d.reads++
	return d, nil
}
func (d *driverStub) Rollback() error { return nil }
func (d *driverStub) Commit() error {
	if d.failCommit {
		return errors.New("private commit error")
	}
	return nil
}

type connectorStub struct{ db *driverStub }

func (c connectorStub) Driver() driver.Driver                            { return c.db }
func (c connectorStub) Connect(ctx context.Context) (driver.Conn, error) { return c.db.Connect(ctx) }

type dialectStub struct{ gorm.Dialector }

func (dialectStub) Name() string              { return "postgres" }
func (dialectStub) Initialize(*gorm.DB) error { return nil }

// Exercise the actual GORM repository up to a synthetic query callback.
func TestFixtureAdapterUsesSilentOwnerLookup(t *testing.T) {
	d := &driverStub{}
	pool := sql.OpenDB(connectorStub{db: d})
	defer func() {
		if err := pool.Close(); err != nil {
			t.Error(err)
		}
	}()
	db, err := gorm.Open(dialectStub{}, &gorm.Config{DisableAutomaticPing: true, ConnPool: pool})
	if err != nil {
		t.Fatal(err)
	}
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().Unix()
	g := fixture.Grant{Schema: "fixture.test.v1", IssuedAt: now, ExpiresAt: now + 60, Scope: fixture.Scope{
		Namespace: "erl-fixture", RunID: strings.Repeat("1", 32), AuthRevision: strings.Repeat("a", 40),
		UserRevision: strings.Repeat("b", 40), DataSHA256: strings.Repeat("c", 64), Action: "seed", Status: "ACTIVE",
		FixtureSHA256: "14e78b71c63069a3e97f17bd8b1951137fab84237c0dc25869cf12a4bfac5598"}}
	binding := fixture.Observation{Scope: g.Scope, Tier: "TEST", Role: "student", Isolated: true, DataReady: true}
	guard := func(context.Context) (fixture.Observation, error) { return binding, nil }
	calls := 0
	err = db.Callback().Query().Register("test:fixture", func(q *gorm.DB) {
		calls++
		if q.Logger != logger.Discard || !q.Statement.SkipHooks || q.Statement.Table != "user" || !q.Statement.RaiseErrorOnNotFound {
			t.Fatal("lost owner query safeguards")
		}
		if g.Action == "activate" {
			u := q.Statement.Dest.(*domain.User)
			u.ID = g.PrincipalID
			u.Status = domain.UserStatusNew
			u.IsActive = true
			u.Email = "student@example.test"
			u.Profile = &domain.UserProfile{ID: "profile", UserID: u.ID}
			return
		}
		if err := q.AddError(gorm.ErrRecordNotFound); !errors.Is(err, gorm.ErrRecordNotFound) {
			t.Fatalf("unexpected query error: %v", err)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	inspector, err := NewFixtureInspector(db, pub, guard)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	raw, _ := json.Marshal(g)
	authority, signer, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(signer)
	lease := strings.Repeat("3", 64)
	// Render the owner decision independently of the inspector's encoder.
	message := fmt.Sprintf(`{"schema":"fixture.approval.v1","owner":"ms-go-user","lease_sha256":"%s","grant_key_sha256":"%x","permission":"student.seed","before":"ABSENT","grant":%s}`, lease, sha256.Sum256(pub), raw)
	approval := ed25519.Sign(signer, []byte(message))
	defer clear(approval)
	reads := 0
	admission, err := inspector.BindAdmission(authority, func(context.Context) (string, []byte, error) { reads++; return lease, approval, nil })
	if err != nil {
		t.Fatal(err)
	}
	state, err := admission.Read(ctx, raw, ed25519.Sign(priv, raw), lease, "student", "student@example.test")

	if state != "ABSENT" || reads != 2 || err != nil || calls != 1 || d.reads != 1 || db.Logger == logger.Discard {
		t.Fatalf("read %s %v calls=%d", state, err, calls)
	}
	d.failCommit = true
	if state, err := inspector.Inspect(ctx, g, ed25519.Sign(priv, raw), "student", "student@example.test"); state != fixture.Unknown || err == nil {
		t.Fatal("failed commit asserted absence")
	}
	d.failCommit = false
	g.Action = "activate"
	g.PrincipalID = "12341234-1234-4000-8000-123456789abc"
	binding.Scope = g.Scope
	raw, _ = json.Marshal(g)
	if state, err := inspector.Inspect(ctx, g, ed25519.Sign(priv, raw), "student", "student@example.test"); state != fixture.Present || err != nil || d.reads != 4 || calls != 4 {
		t.Fatal("both owner lookups required")
	}
	tx := db.Begin(&sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	defer tx.Rollback()
	if tx.Error != nil {
		t.Fatal(tx.Error)
	}
	if _, err := NewFixtureInspector(tx, pub, guard); err == nil {
		t.Fatal("nested transaction accepted")
	}
	if _, err := NewFixtureInspector(db.Model(&domain.User{}), pub, guard); err == nil {
		t.Fatal("filtered handle accepted")
	}
	if _, err := NewFixtureInspector(db.Session(&gorm.Session{DryRun: true}), pub, guard); err == nil {
		t.Fatal("dry run accepted")
	}
}
