// Package fixture verifies one signed TEST student fixture against the User
// owner's read ports. It has no write capability or public transport.
package fixture

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/example/user-service/internal/domain"
)

// Scope is shared with Auth. Field order is part of the signed v1 contract.
type Scope struct {
	Namespace     string `json:"namespace"`
	RunID         string `json:"run_id"`
	AuthRevision  string `json:"auth_revision"`
	UserRevision  string `json:"user_revision"`
	DataSHA256    string `json:"data_sha256"`
	FixtureSHA256 string `json:"fixture_sha256"`
	PrincipalID   string `json:"principal_id"`
	Action        string `json:"action"`
	Status        string `json:"status"`
}

// Grant is signed as json.Marshal(Grant) by the TEST owner.
type Grant struct {
	Schema string `json:"schema"`
	Scope
	IssuedAt  int64 `json:"issued_at"`
	ExpiresAt int64 `json:"expires_at"`
}

// Observation must come from a live, independently verified owner lease.
// The caller must never derive these fields from the submitted grant.
type Observation struct {
	Scope
	Tier                string
	Role                string
	Isolated, DataReady bool
}

// Guard rechecks the held TEST lease, owner identity, data and exact operation.
type Guard func(context.Context) (Observation, error)

// Reader exposes only the two User lookup operations. Record absence requires
// the explicit ErrNotFound sentinel. A nil record alone is inconclusive.
type Reader interface {
	FindByEmail(context.Context, string) (*domain.User, error)
	FindByID(context.Context, string) (*domain.User, error)
}

// ErrNotFound is returned only for a definitive owner lookup miss.
var ErrNotFound = errors.New("fixture not found")

// State is safe to report without disclosing any fixture identifiers.
type State string

// Possible fixture observation states.
const (
	Absent   State = "ABSENT"
	Present  State = "PRESENT"
	Conflict State = "CONFLICT"
	Unknown  State = "UNKNOWN"
)

var (
	errDenied        = errors.New("user fixture unverified")
	errMismatch      = errors.New("user fixture conflict")
	namespacePattern = regexp.MustCompile(`^erl-[a-z0-9-]{1,59}$`)
	uuidPattern      = regexp.MustCompile(`^[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}$`)
	keyPattern       = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)
	emailPattern     = regexp.MustCompile(`^[a-z0-9][a-z0-9._+-]{0,63}@[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*\.(test|invalid)$`)
)

func nonzeroHex(s string, n int) bool {
	if len(s) != n || strings.Trim(s, "0") == "" {
		return false
	}
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func (g Grant) valid(key, email string) bool {
	if g.Schema != "fixture.test.v1" || !namespacePattern.MatchString(g.Namespace) ||
		!nonzeroHex(g.RunID, 32) || !nonzeroHex(g.AuthRevision, 40) || !nonzeroHex(g.UserRevision, 40) ||
		!nonzeroHex(g.DataSHA256, 64) || g.IssuedAt <= 0 || g.ExpiresAt <= g.IssuedAt || g.ExpiresAt-g.IssuedAt > 300 ||
		!keyPattern.MatchString(key) || len(email) > 254 || !emailPattern.MatchString(email) ||
		strings.Contains(email, "..") || strings.Contains(email, ".@") ||
		(g.Status != string(domain.UserStatusNew) && g.Status != string(domain.UserStatusActive)) {
		return false
	}
	pin := sha256.Sum256([]byte(key + "\x00" + email))
	if g.FixtureSHA256 != hex.EncodeToString(pin[:]) {
		return false
	}
	if g.Action == "seed" {
		return g.PrincipalID == ""
	}
	return uuidPattern.MatchString(g.PrincipalID) && g.PrincipalID != "00000000-0000-0000-0000-000000000000" &&
		(g.Action == "reuse" || (g.Action == "activate" && g.Status == string(domain.UserStatusActive)))
}

// Inspector binds trusted dependencies at owner composition, never per request.
type Inspector struct {
	key   ed25519.PublicKey
	guard Guard
	users Reader
	now   func() time.Time
}

// NewInspector requires an independently provisioned TEST verification key.
func NewInspector(key ed25519.PublicKey, guard Guard, users Reader) (*Inspector, error) {
	if len(key) != ed25519.PublicKeySize || guard == nil || users == nil {
		return nil, errDenied
	}
	point := [ed25519.PublicKeySize]byte(key)
	if point == [ed25519.PublicKeySize]byte{} || point == [ed25519.PublicKeySize]byte{1} {
		return nil, errDenied
	}
	return &Inspector{key: append(ed25519.PublicKey(nil), key...), guard: guard, users: users, now: time.Now}, nil
}

func (i *Inspector) trusted(ctx context.Context, g Grant) bool {
	if ctx.Err() != nil {
		return false
	}
	live, err := i.guard(ctx)
	now := i.now().Unix()
	return err == nil && ctx.Err() == nil && now >= g.IssuedAt && now < g.ExpiresAt &&
		live.Scope == g.Scope && live.Tier == "TEST" && live.Role == "student" && live.Isolated && live.DataReady
}

// Inspect verifies authority before any lookup and rechecks it before release.
// A seed can confirm absence only. Activation requires a distinct signed grant
// for the UUID allocated by Auth and the current NEW_USER record.
func (i *Inspector) Inspect(ctx context.Context, g Grant, signature []byte, key, email string) (State, error) {
	if i == nil || i.now == nil || ctx == nil || ctx.Err() != nil || !g.valid(key, email) {
		return Unknown, errDenied
	}
	if _, ok := ctx.Deadline(); !ok {
		return Unknown, errDenied
	}
	raw, err := json.Marshal(g)
	now := i.now()
	if err != nil || now.Unix() < g.IssuedAt || now.Unix() >= g.ExpiresAt || !ed25519.Verify(i.key, raw, signature) {
		return Unknown, errDenied
	}
	ctx, cancel := context.WithTimeout(ctx, time.Unix(g.ExpiresAt, 0).Sub(now))
	defer cancel()
	if !i.trusted(ctx, g) {
		return Unknown, errDenied
	}
	state := i.check(ctx, g, email)
	if !i.trusted(ctx, g) || state == Unknown {
		return Unknown, errDenied
	}
	if state == Conflict {
		return Conflict, errMismatch
	}
	return state, nil
}

func (i *Inspector) check(ctx context.Context, g Grant, email string) State {
	user, err := i.users.FindByEmail(ctx, email)
	if user == nil && err == ErrNotFound {
		if g.Action == "seed" {
			return Absent
		}
		return Conflict
	}
	if user == nil || err != nil {
		return Unknown
	}
	expected := domain.UserStatus(g.Status)
	if g.Action == "activate" {
		expected = domain.UserStatusNew
	}
	matches := func(u *domain.User) bool {
		return u.ID == g.PrincipalID && u.Email == email && u.Status == expected && u.IsActive &&
			u.Profile != nil && u.Profile.UserID == u.ID
	}
	if g.Action == "seed" || !matches(user) {
		return Conflict
	}
	updated, profile := user.UpdatedAt, user.Profile.ID
	if !i.trusted(ctx, g) {
		return Unknown
	}
	byID, err := i.users.FindByID(ctx, g.PrincipalID)
	if byID == nil && err == ErrNotFound {
		return Conflict
	}
	if byID == nil || err != nil {
		return Unknown
	}
	if !matches(byID) || !byID.UpdatedAt.Equal(updated) || byID.Profile.ID != profile {
		return Conflict
	}
	return Present
}
