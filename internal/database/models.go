package database

import (
	"time"

	"github.com/uptrace/bun"

	"github.com/virtuos/keyosk/internal/keyprovider"
)

type Profile struct {
	bun.BaseModel `bun:"table:profiles"`

	ID             int64    `bun:"id,pk,autoincrement"`
	Name           string   `bun:"name,unique,notnull"`
	Description    string   `bun:"description,notnull"`
	Models         []string `bun:"models,type:text"` // stored as JSON
	TPMLimit       *int64   `bun:"tpm_limit"`
	RPMLimit       *int64   `bun:"rpm_limit"`
	MaxBudget      *float64 `bun:"max_budget"`      // retained for commercial models
	BudgetDuration *string  `bun:"budget_duration"` // retained for commercial models

	// KeyDurationDays is how long a generated key stays valid. Zero means fall
	// back to the server-wide KEY_DURATION_DAYS.
	KeyDurationDays int `bun:"key_duration_days,notnull"`

	// Quotas are the fair-use allowances, each reset on its own period. Empty
	// means unlimited. Several windows apply at once, so the tightest one
	// binds — LiteLLM enforces each independently.
	//
	// Bun loads it only when a query asks with Relation("Quotas"). Without
	// that, it scans empty with no error, and the profile looks unlimited.
	Quotas []ProfileQuota `bun:"rel:has-many,join:id=profile_id"`

	IsDefault bool `bun:"is_default,notnull"`

	// LimitsRev goes up whenever the limits a key carries change: the models,
	// the TPM/RPM limits or the quota windows. Keys record the revision they
	// were last pushed with, so a key is out of date exactly when its owner's
	// profile has moved past it. Name, description and key validity do not
	// count, because they change nothing upstream.
	LimitsRev int64 `bun:"limits_rev,notnull"`

	CreatedAt time.Time `bun:"created_at,notnull"`
	UpdatedAt time.Time `bun:"updated_at,notnull"`
}

// ProfileQuota is one allowance window on a profile.
//
// Budget is spend per period in the unit the gateway prices models in, not a
// token count: LiteLLM enforces spend, and with models priced differently a
// token figure could not be exact.
type ProfileQuota struct {
	bun.BaseModel `bun:"table:profile_quotas"`

	ID        int64   `bun:"id,pk,autoincrement"`
	ProfileID int64   `bun:"profile_id,notnull"`
	Budget    float64 `bun:"budget,notnull"`
	Period    string  `bun:"period,notnull"` // "1h" | "24h" | "7d" | "30d"
}

type User struct {
	bun.BaseModel `bun:"table:users"`

	ID        int64    `bun:"id,pk,autoincrement"`
	OIDCSub   string   `bun:"oidc_sub,unique,notnull"`
	Email     string   `bun:"email,notnull"`
	Name      string   `bun:"name,notnull"`
	ProfileID *int64   `bun:"profile_id"`
	Profile   *Profile `bun:"rel:belongs-to,join:profile_id=id"`

	// ProfileExpiresAt ends the current assignment. Null means permanent,
	// which is every assignment made before this existed.
	ProfileExpiresAt *time.Time `bun:"profile_expires_at"`

	// ProfileAfterExpiry is where the user lands when the deadline passes.
	// Null means the default profile — never "no access", and never the key
	// being deleted, which is RevokeKeyAtExpiry's job alone.
	ProfileAfterExpiry *int64 `bun:"profile_after_expiry"`

	// RevokeKeyAtExpiry deletes the key instead of switching profiles. Chosen
	// explicitly by the admin; it is never implied by an unset destination.
	RevokeKeyAtExpiry bool `bun:"revoke_key_at_expiry,notnull"`

	// IsAdmin opens the admin panel, and is the only thing that does (issue
	// #107). It is never derived from an address. With ADMIN_GROUP set, every
	// login writes it from the IdP's group claim; otherwise another admin sets
	// it in the panel, or the operator with one command on the server.
	IsAdmin bool `bun:"is_admin,notnull"`

	CreatedAt time.Time `bun:"created_at,notnull"`
	UpdatedAt time.Time `bun:"updated_at,notnull"`
}

type APIKey struct {
	bun.BaseModel `bun:"table:api_keys"`

	ID        int64     `bun:"id,pk,autoincrement"`
	UserID    int64     `bun:"user_id,notnull"`
	KeyRef    string    `bun:"key_ref,notnull"`
	KeyPrefix string    `bun:"key_prefix,notnull"`
	ExpiresAt time.Time `bun:"expires_at,notnull"`
	CreatedAt time.Time `bun:"created_at,notnull"`

	// SyncedProfileID and SyncedRev are the profile and its LimitsRev whose
	// limits this key last received upstream. Null means never, and the key
	// is then pending like any other out-of-date key.
	SyncedProfileID *int64 `bun:"synced_profile_id"`
	SyncedRev       *int64 `bun:"synced_rev"`

	// SyncedOwnerName and SyncedOwnerEmail are the owner's name and email as
	// they were when this key was last pushed. The push labels the owner's
	// gateway user with them, so the key is pending again when either changes.
	// The email is recorded whether or not LITELLM_USER_EMAIL sends it.
	SyncedOwnerName  *string `bun:"synced_owner_name"`
	SyncedOwnerEmail *string `bun:"synced_owner_email"`

	// SyncError and SyncFailedAt describe the last failed push. Both are
	// cleared when a push succeeds.
	SyncError    string     `bun:"sync_error,notnull"`
	SyncFailedAt *time.Time `bun:"sync_failed_at"`

	// MissingSince is when the gateway first reported the key as gone, or nil
	// for a key it has. A marked key is neither pushed nor reminded about: the
	// limit sync unmarks it if it returns and removes it once the grace period
	// has passed.
	MissingSince *time.Time `bun:"missing_since"`

	// ExpirySetAt is when ExpiresAt was last set, by creating or extending the
	// key. The expiry reminder measures the key's validity from here.
	ExpirySetAt time.Time `bun:"expiry_set_at"`
}

type Session struct {
	bun.BaseModel `bun:"table:sessions"`

	ID        int64     `bun:"id,pk,autoincrement"`
	UserID    int64     `bun:"user_id,notnull"`
	Token     string    `bun:"token,unique,notnull"`
	IDToken   string    `bun:"id_token,notnull"`
	ExpiresAt time.Time `bun:"expires_at,notnull"`
	CreatedAt time.Time `bun:"created_at,notnull"`
}

// AuditAction values recorded in AuditEvent.Action.
const (
	AuditKeyGenerated   = "key.generated"
	AuditKeyExtended    = "key.extended"
	AuditKeyDeleted     = "key.deleted"
	AuditKeyRevoked     = "key.revoked" // by an admin, not the owner
	AuditKeyMissing     = "key.missing" // first found gone from the gateway; it is marked, not yet removed
	AuditKeyFound       = "key.found"   // a key marked missing is back in the gateway
	AuditKeyGone        = "key.gone"    // a key marked missing stayed missing past the grace period; its record was removed
	AuditProfileSet     = "user.profile_set"
	AuditProfileExpired = "user.profile_expired" // by the deadline, not an admin
	AuditAdminGranted   = "admin.granted"
	AuditAdminRevoked   = "admin.revoked"

	// A key a new key replaced, whose revocation failed at the time, revoked
	// by the job that retries it.
	AuditOldKeyRevoked = "key.old_revoked"

	// The profile actions name the profile as the subject, in SubjectEmail,
	// and leave SubjectID empty: it always holds a user ID.
	AuditProfileCreated = "profile.created"
	AuditProfileUpdated = "profile.updated"
	AuditProfileDeleted = "profile.deleted"
)

// AuditEvent is an append-only record of a key or profile change.
//
// Emails are stored rather than referenced so history survives the deletion of
// the user or key it describes.
type AuditEvent struct {
	bun.BaseModel `bun:"table:audit_events"`

	ID           int64     `bun:"id,pk,autoincrement"`
	CreatedAt    time.Time `bun:"created_at,notnull"`
	Action       string    `bun:"action,notnull"`
	ActorEmail   string    `bun:"actor_email,notnull"`   // who performed it
	SubjectEmail string    `bun:"subject_email,notnull"` // whose key/profile it was
	SubjectID    *int64    `bun:"subject_id"`
	Detail       string    `bun:"detail,notnull"`
}

// ExpiryNotice records that a user was warned about a key nearing expiry,
// so the reminder job does not mail them again for the same threshold.
type ExpiryNotice struct {
	bun.BaseModel `bun:"table:expiry_notices"`

	ID         int64     `bun:"id,pk,autoincrement"`
	APIKeyID   int64     `bun:"api_key_id,notnull"`
	DaysBefore int       `bun:"days_before,notnull"`
	SentAt     time.Time `bun:"sent_at,notnull"`
}

// PendingRevocation is a key that a new key replaced but that the gateway
// could not revoke at the time. The revocation job retries it until the
// gateway has no such key or the key has expired.
//
// The owner's ID and address are copied, as in AuditEvent, so that the key is
// still revoked, and the revocation recorded, after the account is gone.
type PendingRevocation struct {
	bun.BaseModel `bun:"table:pending_revocations"`

	ID           int64      `bun:"id,pk,autoincrement"`
	UserID       int64      `bun:"user_id,notnull"`
	SubjectEmail string     `bun:"subject_email,notnull"`
	KeyRef       string     `bun:"key_ref,notnull"`
	KeyPrefix    string     `bun:"key_prefix,notnull"`
	ExpiresAt    time.Time  `bun:"expires_at,notnull"`
	CreatedAt    time.Time  `bun:"created_at,notnull"`
	Attempts     int        `bun:"attempts,notnull"`
	LastError    string     `bun:"last_error,notnull"`
	LastTriedAt  *time.Time `bun:"last_tried_at"`
}

// ExpiringKey pairs a key with its owner, for the reminder job.
type ExpiringKey struct {
	APIKey
	Email string
	Name  string
}

// Limits maps a profile onto the provider-neutral limits applied to a key.
//
// It lives here, on the profile, because two callers need it and they must not
// disagree: key creation applies limits to a new key, and the limit sync
// re-applies them when a profile or assignment changes. Two copies would drift
// the moment a field was added to keyprovider.Limits and wired into only one
// of them, and the same user would then get different limits depending on
// which path last touched their key.
//
// A nil profile means no restriction, which is what an unassigned user gets.
func (p *Profile) Limits() keyprovider.Limits {
	if p == nil {
		return keyprovider.Limits{}
	}
	windows := make([]keyprovider.QuotaWindow, 0, len(p.Quotas))
	for _, q := range p.Quotas {
		windows = append(windows, keyprovider.QuotaWindow{Budget: q.Budget, Period: q.Period})
	}
	return keyprovider.Limits{
		Models:            p.Models,
		TokensPerMinute:   p.TPMLimit,
		RequestsPerMinute: p.RPMLimit,
		Quotas:            windows,
	}
}
