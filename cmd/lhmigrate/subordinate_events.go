package main

import (
	"flag"
	"fmt"
	"os"
	"strconv"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"gorm.io/gorm"

	"github.com/go-oidfed/lighthouse/storage"
	"github.com/go-oidfed/lighthouse/storage/model"
)

// auditTypeForSubordinateEvent maps a legacy subordinate event type onto the
// admin audit log vocabulary (the types the audit middleware derives for the
// corrosponding v2 routes). Unknown/legacy-only types are kept as-is.
func auditTypeForSubordinateEvent(t string) string {
	switch t {
	case model.EventTypeStatusUpdated:
		return "subordinate_status_replaced"
	case model.SubordinateEventTypeJWKSRefreshed:
		return model.EventTypeJWKSRefreshed
	case model.SubordinateEventTypeJWKSUpdateTriggered:
		return model.EventTypeJWKSUpdateTriggered
	case model.SubordinateEventTypeJWKSUpdated:
		return model.EventTypeJWKSUpdated
	case model.EventTypeJWKAdded:
		return "subordinate_jwks_created"
	case model.EventTypeJWKRemoved:
		return "subordinate_jwks_deleted"
	case model.EventTypeJWKSReplaced:
		return "subordinate_jwks_replaced"
	case model.EventTypeMetadataUpdated:
		return "subordinate_metadata_updated"
	case model.EventTypeMetadataDeleted:
		return "subordinate_metadata_deleted"
	case model.EventTypePolicyUpdated:
		return "subordinate_metadata_policy_updated"
	case model.EventTypePolicyDeleted:
		return "subordinate_metadata_policy_deleted"
	case model.EventTypeConstraintsUpdated:
		return "subordinate_constraints_updated"
	case model.EventTypeConstraintsDeleted:
		return "subordinate_constraints_deleted"
	case model.EventTypeClaimsUpdated:
		return "subordinate_additional_claims_updated"
	case model.EventTypeClaimDeleted:
		return "subordinate_additional_claims_deleted"
	case model.EventTypeLifetimeUpdated:
		return "subordinate_lifetime_updated"
	default:
		// created/updated/deleted already match the audit vocabulary.
		return t
	}
}

// authMethodForSubordinateEvent picks the audit auth_method for a migrated
// subordinate event: background refresher events are system events; anything
// with an actor recorded (the admin user) is treated as basic; rest none.
func authMethodForSubordinateEvent(t string, actor *string) string {
	switch t {
	case model.SubordinateEventTypeJWKSRefreshed,
		model.SubordinateEventTypeJWKSUpdateTriggered,
		model.SubordinateEventTypeJWKSUpdated:
		return model.AuthMethodSystem
	}
	if actor != nil && *actor != "" {
		return model.AuthMethodBasic
	}
	return model.AuthMethodNone
}

// migrateSubordinateEvents converts every SubordinateEvent row into an
// AdminEvent (audit log) entry. Unless keepSource is set, the migrated source
// rows are deleted in the same transaction, making repeated runs idempotent.
// It returns the number of events migrated.
func migrateSubordinateEvents(db *gorm.DB, keepSource bool) (int, error) {
	var events []model.SubordinateEvent
	if err := db.Find(&events).Error; err != nil {
		return 0, err
	}
	if len(events) == 0 {
		log.Info().Msg("no subordinate events to migrate")
		return 0, nil
	}

	subordinateIDs := make([]uint, 0, len(events))
	seen := make(map[uint]struct{}, len(events))
	for i := range events {
		id := events[i].SubordinateID
		if _, ok := seen[id]; !ok {
			seen[id] = struct{}{}
			subordinateIDs = append(subordinateIDs, id)
		}
	}
	type subordinateRef struct {
		ID       uint
		EntityID string
	}
	var refs []subordinateRef
	if err := db.Unscoped().
		Table("subordinates").
		Select("id", "entity_id").
		Where("id IN ?", subordinateIDs).
		Find(&refs).Error; err != nil {
		return 0, err
	}
	entityBySubordinateID := make(map[uint]string, len(refs))
	for i := range refs {
		entityBySubordinateID[refs[i].ID] = refs[i].EntityID
	}

	converted := make([]model.AdminEvent, 0, len(events))
	for i := range events {
		e := events[i]
		audit := model.AdminEvent{
			Timestamp:    e.Timestamp,
			Type:         auditTypeForSubordinateEvent(e.Type),
			ResourceType: "subordinate",
			ResourceID:   strconv.FormatUint(uint64(e.SubordinateID), 10),
			EntityID:     entityBySubordinateID[e.SubordinateID],
			AuthMethod:   authMethodForSubordinateEvent(e.Type, e.Actor),
			Outcome:      model.OutcomeSuccess,
		}
		if e.Actor != nil {
			audit.Actor = *e.Actor
		}
		if e.Message != nil {
			audit.Message = *e.Message
		}
		converted = append(converted, audit)
	}

	err := db.Transaction(
		func(tx *gorm.DB) error {
			if err := tx.Create(&converted).Error; err != nil {
				return err
			}
			if keepSource {
				return nil
			}
			ids := make([]uint, len(events))
			for i := range events {
				ids[i] = events[i].ID
			}
			return tx.Where("id IN ?", ids).Delete(&model.SubordinateEvent{}).Error
		},
	)
	if err != nil {
		return 0, err
	}
	return len(converted), nil
}

// subordinateEventsCmd is the `lhmigrate subordinate-events` subcommand: it
// migrates the legacy per-subordinate event history into the admin audit log.
// Intended for deployments switching from the v1 admin API (subordinate
// history) to the v2 audit log.
func subordinateEventsCmd(args []string) int {
	fs := flag.NewFlagSet("subordinate-events", flag.ExitOnError)
	var (
		dbType     string
		destDir    string
		dbDSN      string
		dbDebug    bool
		keepSource bool
		dryRun     bool
		verbose    bool
	)
	fs.StringVar(&dbType, "db-type", "sqlite", "Database type: sqlite|mysql|postgres")
	fs.StringVar(&destDir, "db-dir", "", "Destination data directory (for sqlite)")
	fs.StringVar(&destDir, "dest", "", "Destination data directory (for sqlite)")
	fs.StringVar(&destDir, "d", "", "Destination data directory (shorthand)")
	fs.StringVar(&dbDSN, "db-dsn", "", "Destination DSN (for mysql/postgres)")
	fs.BoolVar(&dbDebug, "db-debug", false, "Enable GORM debug logging")
	fs.BoolVar(&keepSource, "keep-source", false, "Keep the migrated subordinate event rows (default: delete them after a successful migration)")
	fs.BoolVar(&dryRun, "dry-run", false, "Preview only, don't make changes")
	fs.BoolVar(&verbose, "verbose", false, "Verbose logging")
	fs.BoolVar(&verbose, "v", false, "Verbose logging (shorthand)")

	fs.Usage = func() {
		fmt.Fprintf(os.Stderr, "Usage: lhmigrate subordinate-events [options]\n\n")
		fmt.Fprintf(os.Stderr, "Migrate the legacy subordinate event history into the admin audit log.\n")
		fmt.Fprintf(os.Stderr, "Run this when switching from the v1 admin API (subordinate history) to the v2 audit log.\n\n")
		fmt.Fprintf(os.Stderr, "Options:\n")
		fs.PrintDefaults()
		fmt.Fprintf(os.Stderr, "\nExamples:\n")
		fmt.Fprintf(os.Stderr, "  # Migrate events in an SQLite data directory and delete the source rows (idempotent)\n")
		fmt.Fprintf(os.Stderr, "  lhmigrate subordinate-events --db-type sqlite --db-dir /var/lib/lighthouse\n\n")
		fmt.Fprintf(os.Stderr, "  # Preview only\n")
		fmt.Fprintf(os.Stderr, "  lhmigrate subordinate-events --db-dir /var/lib/lighthouse --dry-run\n\n")
		fmt.Fprintf(os.Stderr, "  # PostgreSQL, keeping the source rows (re-running would duplicate)\n")
		fmt.Fprintf(os.Stderr, "  lhmigrate subordinate-events --db-type=postgres --db-dsn='host=localhost user=lh dbname=lighthouse' --keep-source\n")
	}

	if err := fs.Parse(args); err != nil {
		return 2
	}
	if verbose {
		zerolog.SetGlobalLevel(zerolog.DebugLevel)
	}

	driver, err := storage.ParseDriverType(dbType)
	if err != nil {
		fmt.Fprintf(os.Stderr, "invalid --db-type: %s\n", err)
		return 2
	}
	if err = validateDBFlags(driver, destDir, dbDSN); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}

	if dryRun {
		log.Info().Msg("DRY RUN - no changes will be made")
	}

	cfg := storage.Config{
		Driver:  driver,
		DSN:     dbDSN,
		DataDir: destDir,
		Debug:   dbDebug,
	}
	backends, err := storage.LoadStorageBackends(cfg)
	if err != nil {
		log.Error().Err(err).Msg("failed to connect to database")
		return 1
	}

	if dryRun {
		var events []model.SubordinateEvent
		if err := backends.DB.Find(&events).Error; err != nil {
			log.Error().Err(err).Msg("failed to read subordinate events")
			return 1
		}
		log.Info().Int("events", len(events)).Msg("would migrate N subordinate events to the audit log")
		return 0
	}

	count, err := migrateSubordinateEvents(backends.DB, keepSource)
	if err != nil {
		log.Error().Err(err).Msg("failed to migrate subordinate events")
		return 1
	}
	log.Info().
		Int("migrated", count).
		Bool("keep_source", keepSource).
		Msg("subordinate events migrated to the admin audit log")
	return 0
}
