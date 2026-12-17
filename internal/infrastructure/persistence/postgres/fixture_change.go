//go:build erl_test_owner

package postgres

import (
	"context"
	"database/sql"
	"errors"
	"github.com/example/user-service/internal/domain"
	"github.com/example/user-service/internal/usecase/fixture"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

var errFixtureChange = errors.New("TEST fixture outcome unverified")

func fixturePool(db *gorm.DB) bool {
	if db == nil || db.Config == nil || db.Error != nil || db.Statement == nil || db.DryRun || db.Dialector == nil || db.Dialector.Name() != "postgres" || db.Statement.Model != nil || len(db.Statement.Clauses) != 0 {
		return false
	}
	p, ok := db.Statement.ConnPool.(*sql.DB)
	return ok && p != nil && db.Config.ConnPool == p
}

// FixtureTarget binds an immutable pool handle at trusted composition time.
type FixtureTarget struct {
	db *gorm.DB
	id *fixture.Target
}

func BindFixtureTarget(db *gorm.DB) (*FixtureTarget, error) {
	if !fixturePool(db) {
		return nil, errFixtureChange
	}
	return &FixtureTarget{db.Session(&gorm.Session{NewDB: true, Initialized: true, Logger: logger.Discard}), new(fixture.Target)}, nil
}
func (t *FixtureTarget) Identity() *fixture.Target { return t.id }

// ApplyChecked is a local commit only. Never retry a failed or uncertain commit.
// The supervisor must hold the exclusive lease and bind a dedicated TEST pool.
// The seed allocation must be independently resolved from the Auth reservation.
// ApplyChecked rechecks the supervisor inside the same transaction, after
// the conditional owner write but before either it or the marker can commit.
func (t *FixtureTarget) ApplyChecked(ctx context.Context, c fixture.Change, check func() bool) error {
	if check == nil {
		return errFixtureChange
	}

	if t == nil || t.id == nil || t.id != c.Allocation().Target {
		return errFixtureChange
	}
	db := t.db
	if !fixturePool(db) || !c.Current(ctx) {
		return errFixtureChange
	}
	if _, ok := ctx.Deadline(); !ok {
		return errFixtureChange
	}
	g, r := c.Grant(), c.Allocation()
	err := db.Session(&gorm.Session{Context: ctx, NewDB: true, Logger: logger.Discard, SkipHooks: true, DisableNestedTransaction: true}).Transaction(func(tx *gorm.DB) error {
		q := tx.Exec("INSERT INTO public.erl_test_user_decision (decision_id,lease,principal,action) VALUES (?,?,?,?)", c.DecisionID(), c.Lease(), r.Principal, g.Action)
		if q.Error != nil || q.RowsAffected != 1 || !c.Current(ctx) {
			return errFixtureChange
		}
		switch g.Action {
		case "seed":
			u := domain.User{ID: r.Principal, Email: c.Email()}
			if u.SetStatus(domain.UserStatusNew) != nil {
				return errFixtureChange
			}
			q = tx.Create(&u)
			if q.Error != nil || q.RowsAffected != 1 {
				return errFixtureChange
			}
			q = tx.Create(&domain.UserProfile{UserID: r.Principal})
		case "activate":
			var p domain.UserProfile
			q = tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("user_id = ?", r.Principal).Take(&p)
			if q.Error != nil || q.RowsAffected != 1 || p.UserID != r.Principal {
				return errFixtureChange
			}
			q = tx.Model(&domain.User{}).Where("id = ? AND email = ? AND status = ? AND is_active = TRUE", g.PrincipalID, c.Email(), domain.UserStatusNew).Update("status", domain.UserStatusActive)
		default:
			return errFixtureChange
		}
		if q.Error != nil || q.RowsAffected != 1 {
			return errFixtureChange
		}
		if !c.Current(ctx) || !check() || !c.Current(ctx) {
			return errFixtureChange
		}
		return nil
	}, &sql.TxOptions{Isolation: sql.LevelSerializable})
	if err != nil || ctx.Err() != nil {
		return errFixtureChange
	}
	return nil
}

// ReceiptQuery is reconstructed from the protected intent by a fresh owner
// session. It cannot be passed to ApplyFixture or authorize another operation.
type ReceiptQuery struct {
	Decision, OriginalLease, Principal, Action string
	Target                                     *fixture.Target
}
type CurrentReceipt func(context.Context) (ReceiptQuery, error)

// ConfirmFixtureCommit only confirms the local transaction. Independent
// observation of both services and role is still required after recovery.
func (t *FixtureTarget) ConfirmFixtureCommit(ctx context.Context, current CurrentReceipt) error {
	if t == nil || !fixturePool(t.db) || ctx == nil || ctx.Err() != nil || current == nil {
		return errFixtureChange
	}
	if _, ok := ctx.Deadline(); !ok {
		return errFixtureChange
	}
	r, e := current(ctx)
	if e != nil || r.Target != t.id || len(r.Decision) != 64 || len(r.OriginalLease) != 64 || len(r.Principal) != 36 || (r.Action != "seed" && r.Action != "activate") {
		return errFixtureChange
	}
	var count int64
	q := t.db.Session(&gorm.Session{Context: ctx, NewDB: true, Logger: logger.Discard}).Raw("SELECT count(*) FROM public.erl_test_user_decision WHERE decision_id=? AND lease=? AND principal=? AND action=?", r.Decision, r.OriginalLease, r.Principal, r.Action).Scan(&count)
	if q.Error != nil || q.RowsAffected != 1 || count != 1 {
		return errFixtureChange
	}
	if again, err := current(ctx); err != nil || again != r || ctx.Err() != nil {
		return errFixtureChange
	}
	return nil
}
