package main

import (
	"database/sql"
	"flag"
	"fmt"
	"log"

	"basic_agent/internal/store"
)

func main() {
	dbPath := flag.String("db", "./data/agent.db", "SQLite database path")
	checkOnly := flag.Bool("check-only", false, "report memory migration state without applying migrations")
	flag.Parse()

	if *checkOnly {
		reportCurrentState(*dbPath)
		return
	}

	db, err := store.InitDB(*dbPath)
	if err != nil {
		log.Fatalf("apply database migrations: %v", err)
	}
	defer db.Close()

	var versionApplied int
	if err := db.QueryRow(`
		SELECT COUNT(*) FROM schema_migrations
		WHERE version = 2 AND name = 'unify_legacy_memory'
	`).Scan(&versionApplied); err != nil {
		log.Fatalf("verify memory migration version: %v", err)
	}
	var migratedMemories int
	if err := db.QueryRow(`
		SELECT COUNT(*) FROM long_term_memories
		WHERE origin = 'legacy_migration'
	`).Scan(&migratedMemories); err != nil {
		log.Fatalf("count migrated memories: %v", err)
	}
	var legacyTables int
	if err := db.QueryRow(`
		SELECT COUNT(*) FROM sqlite_master
		WHERE type = 'table' AND name = 'memories'
	`).Scan(&legacyTables); err != nil {
		log.Fatalf("verify legacy memory table: %v", err)
	}

	fmt.Printf(
		"database migrations complete: version_2=%t migrated_memories=%d legacy_table_present=%t\n",
		versionApplied == 1,
		migratedMemories,
		legacyTables != 0,
	)
}

func reportCurrentState(dbPath string) {
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		log.Fatalf("open database: %v", err)
	}
	defer db.Close()

	legacyRows := countIfTableExists(db, "memories")
	managedRows := countIfTableExists(db, "long_term_memories")
	fmt.Printf(
		"memory migration state: legacy_rows=%d managed_rows=%d\n",
		legacyRows,
		managedRows,
	)
}

func countIfTableExists(db *sql.DB, table string) int {
	var exists int
	if err := db.QueryRow(`
		SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?
	`, table).Scan(&exists); err != nil {
		log.Fatalf("check table %s: %v", table, err)
	}
	if exists == 0 {
		return 0
	}
	var count int
	if err := db.QueryRow("SELECT COUNT(*) FROM " + table).Scan(&count); err != nil {
		log.Fatalf("count table %s: %v", table, err)
	}
	return count
}
