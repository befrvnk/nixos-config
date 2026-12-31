// Command larapaper-export-screens exports read-only device metadata and active
// screen images from LaraPaper's SQLite database for hermi-dashboard.
package main

import (
	"context"
	"flag"
	"log"
	"time"

	"nixos-config/tools/hermidashboard"
)

func main() {
	dbPath := flag.String("db", "/var/lib/larapaper/database/database.sqlite", "Path to LaraPaper SQLite database")
	storageDir := flag.String("storage", "/var/lib/larapaper/storage", "Path to LaraPaper generated images directory")
	outDir := flag.String("out", "/run/hermi-trmnl-screens", "Output directory for exported manifest and images")
	sqlitePath := flag.String("sqlite", "sqlite3", "Path to sqlite3 binary")
	flag.Parse()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	if err := hermidashboard.ExportTRMNLScreens(ctx, hermidashboard.TRMNLExportConfig{
		DBPath:     *dbPath,
		StorageDir: *storageDir,
		OutDir:     *outDir,
		SQLitePath: *sqlitePath,
	}); err != nil {
		log.Fatalf("export failed: %v", err)
	}
}
