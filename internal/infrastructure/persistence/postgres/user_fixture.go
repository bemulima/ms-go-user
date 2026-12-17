package postgres

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"errors"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/example/user-service/internal/domain"
	"github.com/example/user-service/internal/usecase/fixture"
)

// NewFixtureInspector binds the existing owner repository to an isolated TEST
// session. The trusted composition must supply a read-only handle to the same
// database covered by guard and hold the lease throughout inspection.
func NewFixtureInspector(db *gorm.DB, key ed25519.PublicKey, guard fixture.Guard) (*fixture.Inspector, error) {
	if db == nil || db.Error != nil || db.Config == nil || db.Statement == nil || db.DryRun ||
		db.Dialector == nil || db.Dialector.Name() != "postgres" ||
		len(db.Statement.Clauses) != 0 || db.Statement.Model != nil {
		return nil, errors.New("user fixture unavailable")
	}
	// Nested transactions can silently inherit a writable isolation level.
	if pool, ok := db.Statement.ConnPool.(*sql.DB); !ok || pool == nil {
		return nil, errors.New("user fixture requires a dedicated pool")
	}
	silent := db.Session(&gorm.Session{NewDB: true, SkipHooks: true, Logger: logger.Discard})
	return fixture.NewInspector(key, guard, fixtureReader{db: silent})
}

type fixtureReader struct{ db *gorm.DB }

// Each observation (including its profile preload) uses a fresh, read-only
// snapshot. The held guard and matching owner records must survive both.
func (r fixtureReader) read(ctx context.Context, lookup func(UserRepository) (*domain.User, error)) (*domain.User, error) {
	var user *domain.User
	var result error
	err := r.db.Session(&gorm.Session{NewDB: true, Context: ctx}).Transaction(func(tx *gorm.DB) error {
		user, result = lookup(NewUserRepository(tx))
		user, result = fixtureResult(user, result)
		if result == fixture.ErrNotFound {
			return nil
		}
		return result
	}, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil || ctx.Err() != nil {
		return nil, errors.New("user fixture unavailable")
	}
	return user, result
}

func (r fixtureReader) FindByEmail(ctx context.Context, email string) (*domain.User, error) {
	return r.read(ctx, func(repo UserRepository) (*domain.User, error) { return repo.FindByEmail(ctx, email) })
}

func (r fixtureReader) FindByID(ctx context.Context, id string) (*domain.User, error) {
	return r.read(ctx, func(repo UserRepository) (*domain.User, error) { return repo.FindByID(ctx, id) })
}

func fixtureResult(user *domain.User, err error) (*domain.User, error) {
	// Never treat strings, wrapped mixed failures, or nil/nil as absence.
	if user == nil && err == gorm.ErrRecordNotFound {
		return nil, fixture.ErrNotFound
	}
	if err != nil || user == nil {
		return nil, errors.New("user fixture unavailable")
	}
	return user, nil
}
