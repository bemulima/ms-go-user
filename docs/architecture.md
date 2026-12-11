# Architecture

ms-go-user owns user lifecycle/status and profile data. Authentication credentials and tokens were split to ms-go-auth by migration 0006; roles belong to ms-go-rbac; file bytes and image derivatives belong to their respective services.

HTTP transport exposes authenticated user routes, admin/moderator routes, and a token-protected internal active-user batch. Infrastructure implements PostgreSQL, NATS, auth/RBAC, file, image, and avatar-provider integration; `cmd/user-service` is the composition root. Core NATS user.create-user provisions an idempotent user/profile pair and may import missing OAuth profile fields. Provider avatars are limited to HTTPS allowlisted hosts, 5 MB, and JPEG/PNG/WebP before storage.

Two ownership conflicts remain. user_identity/user_provider and user-facing identity endpoints coexist with ms-go-auth auth_identity. Also AuthMiddleware accepts X-User-Id and X-User-Role as trusted without checking the caller/proxy. Direct service exposure therefore permits header spoofing. These are current risks requiring separate compatibility and security work.

`MS_RBAC` and native `USER_NATIVE_RBAC_URL` contain only the RBAC origin,
`scheme://host[:port]`. The RBAC adapter composes the provider-declared `/api/v1`
mount and the principal operation suffix. Existing configurations containing
`/api/v1` must be changed to the origin when adopting this adapter. The mount is
verified from ms-go-rbac router source, rather than inferred from other services.

The adapter rejects non-HTTP(S) URLs, missing hosts, invalid ports, credentials,
paths (including a trailing slash), queries, and fragments before any HTTP call.
The constructor keeps the Client interface and returns configuration errors from
all client operations.

## TEST student inspection

[Business #87](https://github.com/bemulima/learning-platform-business/issues/87)
adds an in-process read operation. In a trusted TEST composition use
`postgres.NewFixtureInspector(db, publicKey, guard)` with a dedicated read-only
User PostgreSQL pool and an independently provisioned Ed25519 verification key.
The composition must keep the owner lease and data isolation in force through
both owner inspections. Each User lookup includes profile loading under
read-only repeatable-read isolation. A nested transaction or failed commit
cannot establish absence. Supply a deadline to
`Inspect(ctx, grant, signature, seedKey, email)`. No endpoint, CLI flag,
automatic startup, write permission or new persistence object is added.

Both owners verify the same Ed25519 signature over the exact bytes of
`json.Marshal(fixture.Grant)` in [field order](../internal/usecase/fixture/inspect.go).
Schema `fixture.test.v1` includes both pinned revisions, the namespace, run ID,
reviewed data digest, SHA-256 of seed key + NUL + exact test email, principal,
action, target status and issued/expiry Unix seconds. The maximum lifetime is
300 seconds. The empty seed principal is serialized explicitly. A future wire
adapter must reject noncanonical or ambiguous input before creating this value.

The owner guard must independently check the current dedicated database,
revisions, active lease, reviewed run and fixture, applicable owner authority,
isolation, student role and data readiness. It runs before the first lookup,
between email and ID lookups, and before returning a result. A guard derived
from caller fields, an environment flag or a health check is invalid.
Signing, key provisioning and qualification of the protected host remain
separate operator responsibilities. Never include the input, signatures,
private data or repository diagnostics in evidence.

| Signed action | Required User observation |
| --- | --- |
| `seed` | Empty principal. Only an explicit missing record yields ABSENT. The request can target NEW_USER or ACTIVE. |
| `reuse` | PRESENT requires the signed UUID, email, profile ownership, active flag and exact NEW_USER or ACTIVE status. |
| `activate` | After allocation, a fresh grant must name that UUID and target ACTIVE. PRESENT requires the same account currently in NEW_USER. |

A mismatch yields CONFLICT. Unverified state, failed lookup, expired authority
or isolation drift yields UNKNOWN. Both stop the operation. Auth separately
checks the matching account and credentials under the same grant. Only matched
owner observations within the same lease can support an admission decision.
This check never authorizes a subsequent unconditional PATCH. Any future write
must enforce the same principal and expected status atomically at application
time and use the approved Gateway path.

The [grant tests](../internal/usecase/fixture/inspect_test.go) and
[adapter tests](../internal/infrastructure/persistence/postgres/user_fixture_test.go)
use ephemeral keys and synthetic reads. They require no live data.
