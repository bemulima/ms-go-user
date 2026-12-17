//go:build erl_student_test

package postgres

import (
	"context"
	"database/sql"
	"errors"

	"github.com/example/user-service/internal/domain"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// StudentActivation uses the same dedicated owner pool as the inspector.
// A lost response must be reconciled with a new read, never by retrying.
func StudentActivation(db *gorm.DB) (func(context.Context, string, string, func() bool) error, error) {
	denied := errors.New("student activation unverified")
	if db == nil || db.Config == nil || db.Statement == nil || db.Error != nil ||
		db.DryRun || db.Dialector == nil || db.Dialector.Name() != "postgres" ||
		db.Statement.Model != nil || len(db.Statement.Clauses) != 0 {
		return nil, denied
	}
	pool, ok := db.Statement.ConnPool.(*sql.DB)
	if !ok || pool == nil || db.Config.ConnPool != pool {
		return nil, denied
	}
	clean := db.Session(&gorm.Session{NewDB: true, SkipHooks: true, Logger: logger.Discard})
	return func(ctx context.Context, id, email string, current func() bool) error {
		if ctx == nil || current == nil || ctx.Err() != nil || !current() {
			return denied
		}
		if _, ok := ctx.Deadline(); !ok {
			return denied
		}
		err := clean.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			if !current() {
				return denied
			}
			result := tx.Exec(`UPDATE "user" SET status = ?, is_active = TRUE, updated_at = CURRENT_TIMESTAMP
				WHERE id = ? AND email = ? AND status = ? AND is_active = TRUE
				AND EXISTS (SELECT 1 FROM user_profile WHERE user_id = ?)`,
				domain.UserStatusActive, id, email, domain.UserStatusNew, id)
			if result.Error != nil || result.RowsAffected != 1 || ctx.Err() != nil || !current() {
				return denied
			}
			return nil
		}, &sql.TxOptions{Isolation: sql.LevelSerializable})
		if err != nil || ctx.Err() != nil {
			return denied
		}
		return nil
	}, nil
}
