package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/migrate"
	"github.com/virtuos/keyosk/internal/database/migrations"
)

type Store struct {
	db *bun.DB
}

func NewStore(db *bun.DB) *Store {
	return &Store{db: db}
}

// Close releases the underlying database handle.
func (s *Store) Close() error { return s.db.Close() }

// newMigrator records a migration as applied only once it has succeeded. By
// default bun records it first, so a migration that failed halfway would be
// skipped on the next start.
func newMigrator(db *bun.DB, ms *migrate.Migrations) *migrate.Migrator {
	return migrate.NewMigrator(db, ms, migrate.WithMarkAppliedOnSuccess(true))
}

// RunMigrations brings the schema up to date. A database last used by 0.9.0
// gets the baseline recorded in place of the migrations it replaced first; one
// left by an earlier release is refused.
func (s *Store) RunMigrations(ctx context.Context) error {
	migrator := newMigrator(s.db, migrations.Migrations)
	if err := migrator.Init(ctx); err != nil {
		return fmt.Errorf("init migrator: %w", err)
	}
	if err := s.takeOverReleasedMigrations(ctx); err != nil {
		return err
	}
	group, err := migrator.Migrate(ctx)
	if err != nil {
		return fmt.Errorf("run migrations: %w", err)
	}
	if !group.IsZero() {
		fmt.Printf("migrated to %s\n", group)
	}
	return nil
}

// takeOverReleasedMigrations records the baseline in place of the migrations
// it replaced, on a database that has all of them and so has the schema the
// baseline builds. It does both in one transaction, so a crash leaves either
// the old records or the new one.
//
// A database with only some of them was last used by a release before 0.9.0,
// and the migrations that would bring it to 0.9.0's schema are gone. It is
// refused and left as it is, so that 0.9.0 can still upgrade it.
//
// A database with the baseline recorded and some of them too was started
// with 0.9.0 again after the takeover. That recorded the migrations 0.9.0
// could run on this schema, which change nothing on it, and failed on the
// first that adds a column. Those records are removed, and the start goes on.
//
// The records are read outside a transaction first. A transaction starts
// with BEGIN IMMEDIATE, and nearly every start finds nothing to do, which
// must not wait for a write an admin command is making. They are read again
// inside the transaction before anything is changed.
func (s *Store) takeOverReleasedMigrations(ctx context.Context) error {
	found, err := readReleasedRecords(ctx, s.db)
	if err != nil {
		return err
	}
	if write, err := found.needsWrite(); !write {
		return err
	}
	return s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		found, err := readReleasedRecords(ctx, tx)
		if err != nil {
			return err
		}
		if write, err := found.needsWrite(); !write {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			`DELETE FROM bun_migrations WHERE name IN (?)`, bun.In(migrations.ReplacedByBaseline)); err != nil {
			return fmt.Errorf("remove the migrations the baseline replaced: %w", err)
		}
		if found.baseline {
			slog.Warn("removed the migration records a 0.9.0 start left after this release had taken the database over")
			return nil
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO bun_migrations (name, group_id) VALUES (?, 1)`, migrations.BaselineName); err != nil {
			return fmt.Errorf("record the baseline: %w", err)
		}
		slog.Info("recorded the baseline in place of the migrations up to 0.9.0")
		return nil
	})
}

// releasedRecords is what bun_migrations holds of the migrations up to 0.9.0
// and of the baseline that replaced them.
type releasedRecords struct {
	// baseline is whether the baseline is recorded.
	baseline bool
	// replaced is how many of the replaced migrations are recorded, counted
	// by name: bun's table does not make the name unique.
	replaced int
}

func readReleasedRecords(ctx context.Context, db bun.IDB) (releasedRecords, error) {
	names := append(slices.Clone(migrations.ReplacedByBaseline), migrations.BaselineName)
	var recorded []string
	if err := db.NewRaw(`SELECT DISTINCT name FROM bun_migrations WHERE name IN (?)`, bun.In(names)).
		Scan(ctx, &recorded); err != nil {
		return releasedRecords{}, fmt.Errorf("read applied migrations: %w", err)
	}
	var r releasedRecords
	for _, name := range recorded {
		if name == migrations.BaselineName {
			r.baseline = true
		} else {
			r.replaced++
		}
	}
	return r, nil
}

// needsWrite says whether the records call for changing bun_migrations, or
// for refusing the database.
func (r releasedRecords) needsWrite() (bool, error) {
	switch {
	case r.replaced == 0:
		return false, nil
	case !r.baseline && r.replaced < len(migrations.ReplacedByBaseline):
		return false, errors.New("this database was last used by a Keyosk release before 0.9.0, " +
			"which this one cannot upgrade: upgrade to 0.9.0 and start it once, then to this release")
	}
	return true, nil
}

// SeedDefaultProfile makes sure a default profile exists.
//
// A fresh database gets an unlimited profile named "default". A database with
// profiles but no default, left by a version that let the default be removed
// or by a hand edit, has the profile named "default" promoted instead, since
// inserting another would collide with its name. If there is none, it refuses
// rather than add an unlimited default that every unassigned user would get.
func (s *Store) SeedDefaultProfile(ctx context.Context) error {
	return s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		hasDefault, err := tx.NewSelect().Model((*Profile)(nil)).
			Where("is_default <> 0").Exists(ctx)
		if err != nil || hasDefault {
			return err
		}

		profiles, err := tx.NewSelect().Model((*Profile)(nil)).Count(ctx)
		if err != nil {
			return err
		}
		if profiles == 0 {
			now := time.Now()
			_, err := tx.NewInsert().Model(&Profile{
				Name:        "default",
				Description: "Default profile — no rate or budget limits.",
				IsDefault:   true,
				LimitsRev:   1,
				CreatedAt:   now,
				UpdatedAt:   now,
			}).Value("models", "?", "[]").Exec(ctx)
			return err
		}

		res, err := tx.NewUpdate().Model((*Profile)(nil)).
			Set("is_default = ?", true).
			Set("updated_at = ?", time.Now()).
			Where("name = ?", "default").Exec(ctx)
		if err != nil {
			return fmt.Errorf("promote profile %q: %w", "default", err)
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return errors.New(`no default profile, and none named "default" to promote: ` +
				`mark one as default, e.g. UPDATE profiles SET is_default = 1 WHERE name = '<name>'`)
		}
		slog.Warn(`no default profile; promoted the profile named "default"`)
		return nil
	})
}

// --- Profiles ---

// ErrDefaultProfile is returned for a change that would leave no default
// profile: deleting the default, or saving it as not the default. Users with no
// profile of their own get their keys from the default, so without one key
// generation, the limit sync and the profile-expiry job all fail. The default
// moves by marking another profile as default instead.
var ErrDefaultProfile = errors.New("the default profile cannot be deleted or un-defaulted")

// ProfileInUseError is returned for deleting a profile that users are still
// assigned to. They would otherwise be left pointing at a missing profile,
// which the foreign key rejects with an error that names neither cause nor fix.
type ProfileInUseError struct {
	Users int
}

func (e *ProfileInUseError) Error() string {
	return fmt.Sprintf("profile is assigned to %d user(s)", e.Users)
}

// ErrMoveTarget is returned for deleting a profile and moving its users to one
// that does not exist, or to the profile that is being deleted.
var ErrMoveTarget = errors.New("the profile to move users to does not exist")

// ListProfiles returns every profile with its quota windows.
//
// The relation is loaded here, not left to the caller: the admin table and the
// edit form both render straight from this, so a profile without its windows
// silently reads as unlimited.
func (s *Store) ListProfiles(ctx context.Context) ([]Profile, error) {
	var profiles []Profile
	err := s.db.NewSelect().Model(&profiles).
		Relation("Quotas").
		OrderExpr("is_default DESC, name ASC").Scan(ctx)
	if err != nil {
		return nil, err
	}
	return profiles, nil
}

func (s *Store) GetProfile(ctx context.Context, id int64) (*Profile, error) {
	p := &Profile{}
	err := s.db.NewSelect().Model(p).Relation("Quotas").Where("profile.id = ?", id).Scan(ctx)
	if err != nil {
		return nil, err
	}
	return p, nil
}

// setProfileQuotasTx replaces a profile's allowance windows.
//
// Replace rather than merge: a window an admin removed must stop being
// enforced. It runs in the transaction that saves the profile, so a profile is
// never saved without its windows, which would read as unlimited.
//
// A set that differs from the stored one raises the profile's LimitsRev, which
// marks every key on the profile for the limit sync. Saving the same windows
// again does not, so re-saving a profile for an unrelated edit does not push
// to every key it covers.
func setProfileQuotasTx(ctx context.Context, tx bun.Tx, profileID int64, quotas []ProfileQuota) error {
	rows := make([]ProfileQuota, 0, len(quotas))
	for _, q := range quotas {
		if q.Budget <= 0 || q.Period == "" {
			continue
		}
		q.ID, q.ProfileID = 0, profileID
		rows = append(rows, q)
	}

	var current []ProfileQuota
	if err := tx.NewSelect().Model(&current).
		Where("profile_id = ?", profileID).Scan(ctx); err != nil {
		return fmt.Errorf("read profile quotas: %w", err)
	}
	if sameQuotaWindows(current, rows) {
		return nil
	}

	if _, err := tx.NewDelete().Model((*ProfileQuota)(nil)).
		Where("profile_id = ?", profileID).Exec(ctx); err != nil {
		return fmt.Errorf("clear profile quotas: %w", err)
	}
	if len(rows) > 0 {
		if _, err := tx.NewInsert().Model(&rows).Exec(ctx); err != nil {
			return fmt.Errorf("insert profile quotas: %w", err)
		}
	}
	if _, err := tx.NewUpdate().Model((*Profile)(nil)).
		Set("limits_rev = limits_rev + 1").
		Where("id = ?", profileID).Exec(ctx); err != nil {
		return fmt.Errorf("bump limits revision: %w", err)
	}
	return nil
}

// sameQuotaWindows reports whether two sets of windows enforce the same thing,
// regardless of order.
func sameQuotaWindows(a, b []ProfileQuota) bool {
	if len(a) != len(b) {
		return false
	}
	key := func(q ProfileQuota) string { return fmt.Sprintf("%s/%g", q.Period, q.Budget) }
	counts := make(map[string]int, len(a))
	for _, q := range a {
		counts[key(q)]++
	}
	for _, q := range b {
		if counts[key(q)] == 0 {
			return false
		}
		counts[key(q)]--
	}
	return true
}

// GetDefaultProfile returns the fallback profile, with its quota windows.
//
// Users with no profile of their own are issued keys from this one, so
// dropping the windows here would issue keys that enforce no quota at all.
func (s *Store) GetDefaultProfile(ctx context.Context) (*Profile, error) {
	p := &Profile{}
	err := s.db.NewSelect().Model(p).
		Relation("Quotas").
		Where("is_default <> 0").Limit(1).Scan(ctx)
	if err != nil {
		return nil, err
	}
	return p, nil
}

// CreateProfile inserts a profile with its quota windows, in one transaction:
// a failure at either step saves nothing. Marking it default demotes the
// previous default, since the database permits only one, and returns the names
// of the profiles it demoted, which the audit log records.
func (s *Store) CreateProfile(ctx context.Context, p *Profile, quotas []ProfileQuota) (demoted []string, err error) {
	err = s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		var err error
		if demoted, err = demotedDefaults(ctx, tx, p); err != nil {
			return err
		}
		if err := createProfileTx(ctx, tx, p); err != nil {
			return err
		}
		return setProfileQuotasTx(ctx, tx, p.ID, quotas)
	})
	if err != nil {
		return nil, err
	}
	return demoted, nil
}

func createProfileTx(ctx context.Context, tx bun.Tx, p *Profile) error {
	now := time.Now()
	p.CreatedAt = now
	p.UpdatedAt = now
	if p.LimitsRev == 0 {
		p.LimitsRev = 1
	}
	modelsJSON, err := json.Marshal(p.Models)
	if err != nil {
		return err
	}
	if p.IsDefault {
		if err := clearDefaultProfile(ctx, tx, 0); err != nil {
			return err
		}
	}
	_, err = tx.NewInsert().Model(p).
		Value("models", "?", string(modelsJSON)).
		Exec(ctx)
	return err
}

// demotedDefaults returns the names of the profiles that saving p demotes
// from default: none unless p is marked as the default.
func demotedDefaults(ctx context.Context, tx bun.Tx, p *Profile) ([]string, error) {
	if !p.IsDefault {
		return nil, nil
	}
	var names []string
	if err := tx.NewSelect().Model((*Profile)(nil)).Column("name").
		Where("is_default <> 0 AND id <> ?", p.ID).
		Order("id").Scan(ctx, &names); err != nil {
		return nil, fmt.Errorf("read default profile: %w", err)
	}
	return names, nil
}

// clearDefaultProfile demotes every default profile except keepID (0 keeps none).
func clearDefaultProfile(ctx context.Context, tx bun.Tx, keepID int64) error {
	q := tx.NewUpdate().Model((*Profile)(nil)).
		Set("is_default = ?", false).
		Where("is_default <> 0")
	if keepID != 0 {
		q = q.Where("id <> ?", keepID)
	}
	_, err := q.Exec(ctx)
	return err
}

// UpdateProfile saves an existing profile and replaces its quota windows, in
// one transaction: a failure at either step saves nothing. It never creates a
// profile; for an ID that does not exist it returns an error wrapping
// sql.ErrNoRows. Marking the profile default demotes any other default, and
// saving the default as not the default returns ErrDefaultProfile.
//
// A change to the models or the TPM/RPM limits raises LimitsRev, as does a
// change to the windows, which marks every key on the profile for the limit
// sync.
//
// It returns the profile as it was before, with its windows, read in the same
// transaction, so the audit log can say what changed, and the names of the
// profiles the save demoted from default, which the log records as well.
func (s *Store) UpdateProfile(ctx context.Context, p *Profile, quotas []ProfileQuota) (prev *Profile, demoted []string, err error) {
	err = s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		var err error
		if demoted, err = demotedDefaults(ctx, tx, p); err != nil {
			return err
		}
		if prev, err = updateProfileTx(ctx, tx, p); err != nil {
			return err
		}
		return setProfileQuotasTx(ctx, tx, p.ID, quotas)
	})
	if err != nil {
		return nil, nil, err
	}
	return prev, demoted, nil
}

// updateProfileTx saves p and returns the profile as it was before, with its
// quota windows.
func updateProfileTx(ctx context.Context, tx bun.Tx, p *Profile) (*Profile, error) {
	p.UpdatedAt = time.Now()
	modelsJSON, err := json.Marshal(p.Models)
	if err != nil {
		return nil, err
	}
	current := &Profile{}
	if err := tx.NewSelect().Model(current).Relation("Quotas").
		Where("profile.id = ?", p.ID).Scan(ctx); err != nil {
		return nil, fmt.Errorf("read profile: %w", err)
	}
	if current.IsDefault && !p.IsDefault {
		return nil, ErrDefaultProfile
	}
	p.LimitsRev = current.LimitsRev
	if !slices.Equal(current.Models, p.Models) ||
		!sameLimit(current.TPMLimit, p.TPMLimit) ||
		!sameLimit(current.RPMLimit, p.RPMLimit) {
		p.LimitsRev++
	}

	if p.IsDefault {
		if err := clearDefaultProfile(ctx, tx, p.ID); err != nil {
			return nil, err
		}
	}
	_, err = tx.NewUpdate().Model(p).
		Set("name = ?", p.Name).
		Set("description = ?", p.Description).
		Set("models = ?", string(modelsJSON)).
		Set("tpm_limit = ?", p.TPMLimit).
		Set("rpm_limit = ?", p.RPMLimit).
		Set("max_budget = ?", p.MaxBudget).
		Set("budget_duration = ?", p.BudgetDuration).
		Set("key_duration_days = ?", p.KeyDurationDays).
		Set("is_default = ?", p.IsDefault).
		Set("limits_rev = ?", p.LimitsRev).
		Set("updated_at = ?", p.UpdatedAt).
		Where("id = ?", p.ID).
		Exec(ctx)
	if err != nil {
		return nil, err
	}
	return current, nil
}

// sameLimit compares two optional limits, where nil means unlimited.
func sameLimit(a, b *int64) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// DeleteProfile removes a profile and the quota windows belonging to it. It
// refuses to remove the default profile with ErrDefaultProfile, and one that
// users are assigned to with a *ProfileInUseError; DeleteProfileAndMoveUsers
// removes that one.
func (s *Store) DeleteProfile(ctx context.Context, id int64) error {
	return s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := refuseDefaultProfile(ctx, tx, id); err != nil {
			return err
		}
		assigned, err := tx.NewSelect().Model((*User)(nil)).
			Where("profile_id = ?", id).Count(ctx)
		if err != nil {
			return fmt.Errorf("count assigned users: %w", err)
		}
		if assigned > 0 {
			return &ProfileInUseError{Users: int(assigned)}
		}
		// A user due to land on this profile falls back to the default, which
		// is what an unset destination has always meant.
		if err := redirectDestinations(ctx, tx, id, nil); err != nil {
			return err
		}
		return deleteProfileRows(ctx, tx, id)
	})
}

// DeleteProfileAndMoveUsers removes a profile like DeleteProfile, after moving
// the users assigned to it to another one. A nil target leaves them without a
// profile of their own, following the default. It returns the moved users with
// their new assignment.
//
// Only the profile changes: a deadline stays, and so does what follows it.
// The exception is a deadline that would take the user to the profile they
// have just been moved to. It has nothing left to do and is dropped, or their
// account page would announce a change that is none.
//
// It refuses the default profile with ErrDefaultProfile and a target that is
// missing or the profile itself with ErrMoveTarget. One transaction, so a
// failure leaves nobody moved.
func (s *Store) DeleteProfileAndMoveUsers(ctx context.Context, id int64, to *int64) ([]User, error) {
	var moved []User
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := refuseDefaultProfile(ctx, tx, id); err != nil {
			return err
		}
		if to != nil {
			ok, err := tx.NewSelect().Model((*Profile)(nil)).
				Where("id = ? AND id <> ?", *to, id).Exists(ctx)
			if err != nil {
				return fmt.Errorf("read target profile: %w", err)
			}
			if !ok {
				return ErrMoveTarget
			}
		}

		// Whoever was due to land on this profile lands on the target too.
		if err := redirectDestinations(ctx, tx, id, to); err != nil {
			return err
		}
		idle := tx.NewUpdate().Model((*User)(nil)).
			Set("profile_expires_at = NULL").
			Set("profile_after_expiry = NULL").
			Where("profile_id = ? AND revoke_key_at_expiry = ?", id, false)
		if to == nil {
			idle = idle.Where("profile_after_expiry IS NULL")
		} else {
			idle = idle.Where("profile_after_expiry = ?", *to)
		}
		if _, err := idle.Exec(ctx); err != nil {
			return fmt.Errorf("drop deadlines without effect: %w", err)
		}

		if err := tx.NewSelect().Model(&moved).
			Where("profile_id = ?", id).OrderExpr("id ASC").Scan(ctx); err != nil {
			return fmt.Errorf("read assigned users: %w", err)
		}
		now := time.Now()
		if _, err := tx.NewUpdate().Model((*User)(nil)).
			Set("profile_id = ?", to).
			Set("updated_at = ?", now).
			Where("profile_id = ?", id).Exec(ctx); err != nil {
			return fmt.Errorf("move assigned users: %w", err)
		}
		for i := range moved {
			moved[i].ProfileID, moved[i].UpdatedAt = to, now
		}
		return deleteProfileRows(ctx, tx, id)
	})
	if err != nil {
		return nil, err
	}
	return moved, nil
}

// refuseDefaultProfile returns ErrDefaultProfile when id is the default.
func refuseDefaultProfile(ctx context.Context, tx bun.Tx, id int64) error {
	isDefault, err := tx.NewSelect().Model((*Profile)(nil)).
		Where("id = ? AND is_default <> 0", id).Exists(ctx)
	if err != nil {
		return fmt.Errorf("read profile: %w", err)
	}
	if isDefault {
		return ErrDefaultProfile
	}
	return nil
}

// redirectDestinations points users due to land on a profile at another one,
// or at the default for nil. Without it they would keep a dangling reference
// once the profile is deleted. The deadline itself stays.
func redirectDestinations(ctx context.Context, tx bun.Tx, from int64, to *int64) error {
	if _, err := tx.NewUpdate().Model((*User)(nil)).
		Set("profile_after_expiry = ?", to).
		Where("profile_after_expiry = ?", from).Exec(ctx); err != nil {
		return fmt.Errorf("redirect pending profile destinations: %w", err)
	}
	return nil
}

// deleteProfileRows removes a profile nobody is assigned to, and its windows.
//
// Open enables foreign keys, so ON DELETE CASCADE would remove the windows on
// its own. They are still deleted explicitly so that a handle opened without
// the pragma, as the tests do, does not leave orphaned rows behind for a
// reused profile id to inherit.
func deleteProfileRows(ctx context.Context, tx bun.Tx, id int64) error {
	if _, err := tx.NewDelete().Model((*ProfileQuota)(nil)).
		Where("profile_id = ?", id).Exec(ctx); err != nil {
		return fmt.Errorf("delete profile quotas: %w", err)
	}
	_, err := tx.NewDelete().Model((*Profile)(nil)).Where("id = ?", id).Exec(ctx)
	return err
}

// --- Users ---

// GetOrCreateUser records a login: it creates the account on the first one
// and takes the name and email from the IdP on every later one.
//
// It updates first and inserts only when no account matched. A plain upsert
// would do in one statement, but SQLite's AUTOINCREMENT uses up an id on
// every insert that ends in the conflict, which would be every login. The
// insert still resolves the conflict itself, because two first logins for
// the same subject, such as from two tabs, can both find no account.
//
// Both statements return the model's columns, not *: bun fails on a column
// the struct lacks, so after a rollback to a release older than the schema,
// RETURNING * would break every login.
func (s *Store) GetOrCreateUser(ctx context.Context, sub, email, name string) (*User, error) {
	now := time.Now()
	user := &User{}
	err := s.db.NewUpdate().Model(user).
		Set("email = ?", email).
		Set("name = ?", name).
		Set("updated_at = ?", now).
		Where("oidc_sub = ?", sub).
		Returning("?Columns").Scan(ctx)
	if err == nil {
		return user, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("update user: %w", err)
	}

	user = &User{
		OIDCSub:   sub,
		Email:     email,
		Name:      name,
		CreatedAt: now,
		UpdatedAt: now,
	}
	_, err = s.db.NewInsert().Model(user).
		On("CONFLICT (oidc_sub) DO UPDATE").
		Set("email = EXCLUDED.email").
		Set("name = EXCLUDED.name").
		Set("updated_at = EXCLUDED.updated_at").
		Returning("?Columns").Exec(ctx)
	if err != nil {
		return nil, fmt.Errorf("create user: %w", err)
	}
	return user, nil
}

func (s *Store) GetUserByID(ctx context.Context, id int64) (*User, error) {
	user := &User{}
	err := s.db.NewSelect().Model(user).
		Where("id = ?", id).
		Scan(ctx)
	return user, err
}

func (s *Store) ListUsers(ctx context.Context) ([]User, error) {
	var users []User
	if err := s.db.NewSelect().Model(&users).OrderExpr("email ASC").Scan(ctx); err != nil {
		return nil, err
	}
	// Collect unique profile IDs and load them in one query.
	var profileIDs []int64
	for _, u := range users {
		if u.ProfileID != nil {
			profileIDs = append(profileIDs, *u.ProfileID)
		}
	}
	if len(profileIDs) > 0 {
		var profiles []Profile
		if err := s.db.NewSelect().Model(&profiles).
			Where("id IN (?)", bun.In(profileIDs)).
			Scan(ctx); err != nil {
			return nil, err
		}
		pm := make(map[int64]*Profile, len(profiles))
		for i := range profiles {
			pm[profiles[i].ID] = &profiles[i]
		}
		for i := range users {
			if users[i].ProfileID != nil {
				users[i].Profile = pm[*users[i].ProfileID]
			}
		}
	}
	return users, nil
}

// SetUserProfileUntil assigns a profile, optionally with a deadline.
//
// A nil expiresAt makes the assignment permanent and clears any deadline that
// was set, so an admin can take a deadline off by clearing the date field. A
// nil afterExpiry means the user falls back to the default profile when the
// deadline passes — it is resolved then rather than now, so the row does not
// go stale if the default changes in between.
func (s *Store) SetUserProfileUntil(ctx context.Context, userID int64, profileID *int64,
	expiresAt *time.Time, afterExpiry *int64, revokeKey bool) error {

	// A deadline is what makes the other two fields meaningful; without one
	// they would sit in the row describing an expiry that never comes.
	if expiresAt == nil {
		afterExpiry, revokeKey = nil, false
	}
	_, err := s.db.NewUpdate().Model((*User)(nil)).
		Set("profile_id = ?", profileID).
		Set("profile_expires_at = ?", expiresAt).
		Set("profile_after_expiry = ?", afterExpiry).
		Set("revoke_key_at_expiry = ?", revokeKey).
		Set("updated_at = ?", time.Now()).
		Where("id = ?", userID).Exec(ctx)
	return err
}

// UsersWithPassedDeadline returns users whose assignment has run out.
//
// Takes the time rather than reading the clock so a test can place a deadline
// either side of it without sleeping.
func (s *Store) UsersWithPassedDeadline(ctx context.Context, now time.Time) ([]User, error) {
	var users []User
	err := s.db.NewSelect().Model(&users).
		Where("profile_expires_at IS NOT NULL AND profile_expires_at <= ?", now).
		OrderExpr("id ASC").Scan(ctx)
	if err != nil {
		return nil, err
	}
	return users, nil
}

// ApplyProfileExpiry moves a user to their post-deadline profile and clears the
// deadline.
//
// One transaction: a user left with a passed deadline and the old profile still
// attached would be reverted again on the next run, and a user whose deadline
// was cleared without the profile moving would keep the elevated limits for
// good. A nil newProfileID means the default profile.
func (s *Store) ApplyProfileExpiry(ctx context.Context, userID int64, newProfileID *int64) error {
	_, err := s.db.NewUpdate().Model((*User)(nil)).
		Set("profile_id = ?", newProfileID).
		Set("profile_expires_at = NULL").
		Set("profile_after_expiry = NULL").
		Set("revoke_key_at_expiry = ?", false).
		Set("updated_at = ?", time.Now()).
		Where("id = ?", userID).Exec(ctx)
	return err
}

func (s *Store) GetUserByOIDCSub(ctx context.Context, sub string) (*User, error) {
	user := &User{}
	err := s.db.NewSelect().Model(user).Where("oidc_sub = ?", sub).Scan(ctx)
	return user, err
}

// --- API Keys ---

// GetAPIKeyByUser returns the user's key, or (nil, nil) when they have none.
// A missing key is an ordinary state here, not an error.
func (s *Store) GetAPIKeyByUser(ctx context.Context, userID int64) (*APIKey, error) {
	key := &APIKey{}
	err := s.db.NewSelect().Model(key).Where("user_id = ?", userID).Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return key, nil
}

// ReplaceAPIKey atomically swaps a user's key row: the old row (if any) is
// removed and the new one inserted in one transaction. The unique index on
// user_id means a non-transactional delete-then-insert could otherwise leave
// the user with no key at all if the insert failed.
func (s *Store) ReplaceAPIKey(ctx context.Context, k *APIKey) error {
	k.CreatedAt = time.Now()
	k.ExpirySetAt = k.CreatedAt
	return s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if _, err := tx.NewDelete().Model((*APIKey)(nil)).
			Where("user_id = ?", k.UserID).Exec(ctx); err != nil {
			return fmt.Errorf("remove previous key: %w", err)
		}
		if _, err := tx.NewInsert().Model(k).Exec(ctx); err != nil {
			return fmt.Errorf("insert new key: %w", err)
		}
		return nil
	})
}

// UpdateAPIKeyExpiry moves a key's expiry date and clears the expiry notices
// already sent for it. Those notices were about the old date; leaving them
// would make the reminder job skip every warning for the new one. The key's
// validity now starts over, so expiry_set_at moves to now.
func (s *Store) UpdateAPIKeyExpiry(ctx context.Context, keyID int64, expiresAt time.Time) error {
	return s.SetAPIKeyExpiry(ctx, keyID, time.Now(), expiresAt)
}

// SetAPIKeyExpiry is UpdateAPIKeyExpiry with the date set as of setAt rather
// than now, for a dev instance that shows a key partway through its validity.
func (s *Store) SetAPIKeyExpiry(ctx context.Context, keyID int64, setAt, expiresAt time.Time) error {
	return s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if _, err := tx.NewUpdate().Model((*APIKey)(nil)).
			Set("expires_at = ?", expiresAt).
			Set("expiry_set_at = ?", setAt).
			Where("id = ?", keyID).
			Exec(ctx); err != nil {
			return fmt.Errorf("update expiry: %w", err)
		}
		if _, err := tx.NewDelete().Model((*ExpiryNotice)(nil)).
			Where("api_key_id = ?", keyID).Exec(ctx); err != nil {
			return fmt.Errorf("clear expiry notices: %w", err)
		}
		return nil
	})
}

func (s *Store) DeleteAPIKey(ctx context.Context, keyID int64) error {
	_, err := s.db.NewDelete().Model((*APIKey)(nil)).Where("id = ?", keyID).Exec(ctx)
	return err
}

// MarkKeyMissing records that the gateway no longer has a key, and writes the
// first sighting to the audit log. The key row stays: a gateway that was wrong
// or restored would otherwise make the portal forget keys that come back, and
// the limit sync removes it only once it has stayed missing for the grace
// period (see RemoveMissingKey).
//
// It reports whether this call marked the key. A key already marked keeps its
// first timestamp, which starts the grace period, and nothing more is
// recorded: the dashboard, an extend and the sync may all notice the same key.
func (s *Store) MarkKeyMissing(ctx context.Context, keyID, ownerID int64, ownerEmail, detail string) (bool, error) {
	marked := false
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		res, err := tx.NewUpdate().Model((*APIKey)(nil)).
			Set("missing_since = ?", time.Now()).
			Where("id = ?", keyID).
			Where("missing_since IS NULL").Exec(ctx)
		if err != nil {
			return fmt.Errorf("mark key missing: %w", err)
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			return err
		}
		marked = true
		return recordKeyAudit(ctx, tx, AuditKeyMissing, ownerID, ownerEmail, detail)
	})
	return marked, err
}

// ClearKeyMissing unmarks a key the gateway has again, and records that. The
// key is also made out of date, so the limit sync pushes it its owner's limits
// again: whatever changed while it was gone has not reached it.
//
// It reports whether the key was marked: the sync and nothing else clears
// markers, but two runs may overlap.
func (s *Store) ClearKeyMissing(ctx context.Context, keyID, ownerID int64, ownerEmail, detail string) (bool, error) {
	cleared := false
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		res, err := tx.NewUpdate().Model((*APIKey)(nil)).
			Set("missing_since = NULL").
			Set("synced_rev = NULL").
			Where("id = ?", keyID).
			Where("missing_since IS NOT NULL").Exec(ctx)
		if err != nil {
			return fmt.Errorf("clear missing key: %w", err)
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			return err
		}
		cleared = true
		return recordKeyAudit(ctx, tx, AuditKeyFound, ownerID, ownerEmail, detail)
	})
	return cleared, err
}

// RemoveMissingKey drops the record of a key that has been missing from the
// gateway since before missingBefore, and records that in the audit log. Such
// a key was deleted outside the portal, or the gateway lost it; it cannot be
// restored, so keeping the row would only leave the owner with a key that does
// not work. The owner can generate a new key.
//
// The grace period is checked in the same statement that deletes, so a key
// that was unmarked meanwhile is kept. It reports whether it removed anything:
// another run may have dropped the row first, and then there is nothing to
// record.
func (s *Store) RemoveMissingKey(ctx context.Context, keyID, ownerID int64, ownerEmail, detail string, missingBefore time.Time) (bool, error) {
	removed := false
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		res, err := tx.NewDelete().Model((*APIKey)(nil)).
			Where("id = ?", keyID).
			Where("missing_since IS NOT NULL").
			Where("missing_since <= ?", missingBefore).Exec(ctx)
		if err != nil {
			return fmt.Errorf("delete key row: %w", err)
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			return err
		}
		removed = true
		return recordKeyAudit(ctx, tx, AuditKeyGone, ownerID, ownerEmail, detail)
	})
	return removed, err
}

// recordKeyAudit writes an audit entry for something that happened to a key
// without anybody in the portal doing it, inside the caller's transaction.
func recordKeyAudit(ctx context.Context, tx bun.Tx, action string, ownerID int64, ownerEmail, detail string) error {
	_, err := tx.NewInsert().Model(&AuditEvent{
		CreatedAt:    time.Now(),
		Action:       action,
		ActorEmail:   "system", // nobody in the portal did it
		SubjectEmail: ownerEmail,
		SubjectID:    &ownerID,
		Detail:       detail,
	}).Exec(ctx)
	return err
}

// MissingKey is a key marked as missing from the gateway, with its owner.
type MissingKey struct {
	KeyID        int64     `bun:"key_id"`
	KeyRef       string    `bun:"key_ref"`
	KeyPrefix    string    `bun:"key_prefix"`
	MissingSince time.Time `bun:"missing_since"`
	UserID       int64     `bun:"user_id"`
	Email        string    `bun:"email"`
}

// ListMissingKeys returns every key marked as missing, oldest first.
func (s *Store) ListMissingKeys(ctx context.Context) ([]MissingKey, error) {
	var rows []MissingKey
	err := s.db.NewSelect().Model((*APIKey)(nil)).
		ColumnExpr("api_key.id AS key_id, api_key.key_ref, api_key.key_prefix, api_key.missing_since").
		ColumnExpr("u.id AS user_id, u.email AS email").
		Join("JOIN users AS u ON u.id = api_key.user_id").
		Where("api_key.missing_since IS NOT NULL").
		OrderExpr("api_key.missing_since, api_key.id").
		Scan(ctx, &rows)
	return rows, err
}

// CountMissingKeys returns how many keys are marked as missing.
func (s *Store) CountMissingKeys(ctx context.Context) (int, error) {
	n, err := s.db.NewSelect().Model((*APIKey)(nil)).
		Where("missing_since IS NOT NULL").Count(ctx)
	return int(n), err
}

// --- Sessions ---

func (s *Store) CreateSession(ctx context.Context, userID int64, token, idToken string, expiresAt time.Time) error {
	sess := &Session{
		UserID:    userID,
		Token:     token,
		IDToken:   idToken,
		ExpiresAt: expiresAt,
		CreatedAt: time.Now(),
	}
	_, err := s.db.NewInsert().Model(sess).Exec(ctx)
	return err
}

func (s *Store) GetSessionByToken(ctx context.Context, token string) (*Session, error) {
	sess := &Session{}
	err := s.db.NewSelect().Model(sess).Where("token = ?", token).Scan(ctx)
	return sess, err
}

func (s *Store) DeleteSession(ctx context.Context, sessionID int64) error {
	_, err := s.db.NewDelete().Model((*Session)(nil)).Where("id = ?", sessionID).Exec(ctx)
	return err
}

func (s *Store) DeleteSessionsByOIDCSub(ctx context.Context, sub string) error {
	_, err := s.db.NewDelete().TableExpr("sessions").
		Where("user_id IN (SELECT id FROM users WHERE oidc_sub = ?)", sub).
		Exec(ctx)
	return err
}

func (s *Store) DeleteExpiredSessions(ctx context.Context) error {
	_, err := s.db.NewDelete().Model((*Session)(nil)).
		Where("expires_at < ?", time.Now()).
		Exec(ctx)
	return err
}

// --- Audit log ---

// RecordAudit appends an audit event. Failures are returned but callers should
// treat them as non-fatal: losing an audit row must not fail the user's action.
func (s *Store) RecordAudit(ctx context.Context, e *AuditEvent) error {
	e.CreatedAt = time.Now()
	_, err := s.db.NewInsert().Model(e).Exec(ctx)
	return err
}

// ListAuditEvents returns the most recent events, newest first.
func (s *Store) ListAuditEvents(ctx context.Context, limit int) ([]AuditEvent, error) {
	if limit <= 0 {
		limit = 100
	}
	var events []AuditEvent
	err := s.db.NewSelect().Model(&events).
		OrderExpr("created_at DESC, id DESC").
		Limit(int64(limit)).
		Scan(ctx)
	return events, err
}

// ListAPIKeys returns every stored key, for the admin overview.
func (s *Store) ListAPIKeys(ctx context.Context) ([]APIKey, error) {
	var keys []APIKey
	err := s.db.NewSelect().Model(&keys).Scan(ctx)
	return keys, err
}

// CountAPIKeys returns how many keys are stored and how many of them expire
// within the next withinDays days. Already-expired keys count towards the total
// only.
func (s *Store) CountAPIKeys(ctx context.Context, withinDays int) (total, expiring int, err error) {
	now := time.Now()
	all, err := s.db.NewSelect().Model((*APIKey)(nil)).Count(ctx)
	if err != nil {
		return 0, 0, err
	}
	soon, err := s.db.NewSelect().Model((*APIKey)(nil)).
		Where("expires_at > ?", now).
		Where("expires_at <= ?", now.AddDate(0, 0, withinDays)).
		Count(ctx)
	if err != nil {
		return 0, 0, err
	}
	return int(all), int(soon), nil
}

// --- Expiry notifications ---

// KeysExpiringWithin returns keys expiring in the next window that have not yet
// had a notice recorded for daysBefore, joined to their owner.
//
// A notice for a narrower threshold counts as well: once a key was told it
// expires tomorrow, a wider "expires in 3 days" is stale. A key inside several
// windows, for instance after downtime, so gets only the most urgent notice.
//
// Already-expired keys are excluded: a warning after the fact is noise, and the
// user has already discovered the problem.
func (s *Store) KeysExpiringWithin(ctx context.Context, daysBefore int) ([]ExpiringKey, error) {
	cutoff := time.Now().AddDate(0, 0, daysBefore)

	var rows []ExpiringKey
	err := s.db.NewSelect().
		Model((*APIKey)(nil)).
		ColumnExpr("api_key.*").
		ColumnExpr("u.email AS email").
		ColumnExpr("u.name AS name").
		Join("JOIN users AS u ON u.id = api_key.user_id").
		Where("api_key.expires_at <= ?", cutoff).
		Where("api_key.expires_at > ?", time.Now()).
		// A key the gateway does not have is not worth a reminder to extend
		// it. The notice is not recorded, so it goes out if the key returns.
		Where("api_key.missing_since IS NULL").
		Where(`NOT EXISTS (
			SELECT 1 FROM expiry_notices n
			WHERE n.api_key_id = api_key.id AND n.days_before <= ?
		)`, daysBefore).
		Scan(ctx, &rows)
	return rows, err
}

// MarkExpiryNoticeSent records a delivered warning. It also covers the wider
// thresholds, see KeysExpiringWithin. A notice already recorded, by a
// concurrent run, is left alone.
func (s *Store) MarkExpiryNoticeSent(ctx context.Context, keyID int64, daysBefore int) error {
	_, err := s.db.NewInsert().Model(&ExpiryNotice{
		APIKeyID:   keyID,
		DaysBefore: daysBefore,
		SentAt:     time.Now(),
	}).On("CONFLICT (api_key_id, days_before) DO NOTHING").Exec(ctx)
	return err
}
