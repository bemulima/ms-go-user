//go:build erl_test_owner

// Package erltest composes a single private owner for the isolated TEST runner.
// No server registration, credentials, command line or connection discovery.
package erltest

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"database/sql"
	"errors"

	"github.com/example/user-service/internal/domain"
	pg "github.com/example/user-service/internal/infrastructure/persistence/postgres"
	"github.com/example/user-service/internal/usecase/fixture"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

var denied = errors.New("TEST owner not verified")

type Scope = fixture.Scope
type Observation = fixture.Observation
type Allocation = fixture.Reviewed
type Receipt = pg.ReceiptQuery

type Config struct {
	GrantKey, OwnerKey, PeerKey ed25519.PublicKey
	Guard                       fixture.Guard
	Approval                    fixture.CurrentApproval
	Decisions                   fixture.Decisions
	Receipt                     pg.CurrentReceipt
}
type Owner struct {
	pool               *sql.DB
	grant, owner, peer ed25519.PublicKey
	db                 *gorm.DB
	reader             *fixture.AdmissionReader
	writer             *fixture.Writer
	target             *pg.FixtureTarget
	receipt            pg.CurrentReceipt
}

// Bind requires one dedicated, independently attested database. The read
// adapter opens read-only transactions against that same pool.
func Bind(db *gorm.DB, c Config) (*Owner, error) {
	if c.Receipt == nil || c.Decisions == nil {
		return nil, denied
	}
	t, e := pg.BindFixtureTarget(db)
	if e != nil {
		return nil, denied
	}
	i, e := pg.NewFixtureInspector(db, c.GrantKey, c.Guard)
	if e != nil {
		return nil, denied
	}
	r, e := i.BindAdmission(c.OwnerKey, c.Approval)
	if e != nil {
		return nil, denied
	}
	w, e := r.BindWriter(c.PeerKey, func(ctx context.Context, id string) (Allocation, []byte, []byte, error) {
		a, s1, s2, err := c.Decisions(ctx, id)
		a.Target = t.Identity()
		return a, s1, s2, err
	})
	if e != nil {
		return nil, denied
	}
	o := &Owner{pool: db.Statement.ConnPool.(*sql.DB), grant: bytes.Clone(c.GrantKey), owner: bytes.Clone(c.OwnerKey), peer: bytes.Clone(c.PeerKey), db: db.Session(&gorm.Session{NewDB: true, Initialized: true, Logger: logger.Discard}), reader: r, writer: w, target: t, receipt: c.Receipt}

	return o, nil
}
func (o *Owner) Read(ctx context.Context, raw, sig []byte, lease, key, email string) (string, error) {
	if o == nil || o.reader == nil {
		return "", denied
	}
	return o.reader.Read(ctx, raw, sig, lease, key, email)
}

// Confirm checks the protected intent on each read. A marker alone never
// substitutes for independent readback of role, credentials and status.
func (o *Owner) Confirm(ctx context.Context, id, lease, principal, action string) error {
	if o == nil || o.receipt == nil {
		return denied
	}
	return o.target.ConfirmFixtureCommit(ctx, func(c context.Context) (Receipt, error) {
		q, e := o.receipt(c)
		if e != nil || q.Decision != id || q.OriginalLease != lease || q.Principal != principal || q.Action != action {
			return Receipt{}, denied
		}
		q.Target = o.target.Identity()
		return q, nil
	})
}

func (o *Owner) Apply(ctx context.Context, raw, sig []byte, lease, key, email, id, principal, action string, check func() bool) error {
	if o == nil || o.writer == nil || check == nil {
		return denied
	}
	c, e := o.writer.Prepare(ctx, raw, sig, lease, key, email)
	if e != nil || c.DecisionID() != id || c.Allocation().Principal != principal || c.Grant().Action != action {
		return denied
	}
	if o.target.ApplyChecked(ctx, c, check) != nil || !c.Current(ctx) {
		return denied
	}
	u, e := pg.NewUserRepository(o.db.Session(&gorm.Session{NewDB: true})).FindByID(ctx, principal)
	want := domain.UserStatusNew
	if action == "activate" {
		want = domain.UserStatusActive
	}
	if e != nil || u == nil || u.ID != principal || u.Email != email || !u.IsActive || u.Status != want || u.Profile == nil || u.Profile.UserID != principal || !c.Current(ctx) {
		return denied
	}
	return nil
}

// Matches and SamePool compare composition identities without exposing the pool.
func (o *Owner) Matches(grant, owner, peer ed25519.PublicKey) bool {
	return o != nil && o.pool != nil && bytes.Equal(o.grant, grant) && bytes.Equal(o.owner, owner) && bytes.Equal(o.peer, peer)
}
func (o *Owner) SamePool(other *Owner) bool {
	return o != nil && other != nil && o.pool != nil && o.pool == other.pool
}
