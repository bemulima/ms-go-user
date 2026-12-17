//go:build erl_student_test

package postgres

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"strings"
	"testing"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

type activationDB struct {
	driver.Conn
	rows                     int64
	commit, rollback, update bool
}

func (d *activationDB) Driver() driver.Driver                        { return d }
func (d *activationDB) Open(string) (driver.Conn, error)             { return d, nil }
func (d *activationDB) Connect(context.Context) (driver.Conn, error) { return d, nil }
func (d *activationDB) Close() error                                 { return nil }
func (d *activationDB) BeginTx(_ context.Context, opts driver.TxOptions) (driver.Tx, error) {
	if opts.ReadOnly || opts.Isolation != driver.IsolationLevel(sql.LevelSerializable) {
		return nil, errors.New("wrong isolation")
	}
	return d, nil
}
func (d *activationDB) Commit() error   { d.commit = true; return nil }
func (d *activationDB) Rollback() error { d.rollback = true; return nil }
func (d *activationDB) ExecContext(_ context.Context, q string, args []driver.NamedValue) (driver.Result, error) {
	if d.update || len(args) != 5 || args[0].Value != "ACTIVE" || args[3].Value != "NEW_USER" ||
		args[1].Value != args[4].Value || !strings.Contains(q, "email = $3 AND status = $4") ||
		!strings.Contains(q, "FROM user_profile") {
		return nil, errors.New("wrong conditional update")
	}
	d.update = true
	return driver.RowsAffected(d.rows), nil
}

func TestStudentActivation(t *testing.T) {
	for _, tc := range []struct {
		rows   int64
		revoke bool
		ok     bool
	}{{1, false, true}, {0, false, false}, {2, false, false}, {1, true, false}} {
		d := &activationDB{rows: tc.rows}
		pool := sql.OpenDB(d)
		db, err := gorm.Open(postgres.New(postgres.Config{Conn: pool}), &gorm.Config{DisableAutomaticPing: true})
		if err != nil {
			t.Fatal(err)
		}
		fn, err := StudentActivation(db)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		err = fn(ctx, "11111111-1111-4111-8111-111111111111", "student@example.test",
			func() bool { return !tc.revoke || !d.update })
		cancel()
		pool.Close()
		if !d.update || (err == nil) != tc.ok || d.commit != tc.ok || d.rollback == tc.ok {
			t.Fatalf("unexpected transaction result %+v", tc)
		}
	}
}
