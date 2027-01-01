package hermidashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	trmnlManifestFile  = "devices.json"
	defaultSQLiteQuery = `SELECT
  d.id AS id,
  COALESCE(NULLIF(TRIM(d.name), ''), 'Device #' || d.id) AS name,
  COALESCE(dm.label, '') AS model_label,
  COALESCE(dm.width, d.width, 800) AS width,
  COALESCE(dm.height, d.height, 480) AS height,
  (360 - (COALESCE(dm.rotation, d.rotate, 0) % 360)) % 360 AS preview_rotation,
  COALESCE(m.current_screen_image, d.current_screen_image, '') AS image_uuid,
  COALESCE(
    (SELECT p.name FROM plugins p WHERE p.current_image = COALESCE(m.current_screen_image, d.current_screen_image) LIMIT 1),
    (SELECT COALESCE(
        NULLIF(json_extract(pi.mashup, '$.mashup_name'), ''),
        p.name
      )
      FROM playlist_items pi
      JOIN playlists pl ON pl.id = pi.playlist_id
      LEFT JOIN plugins p ON p.id = pi.plugin_id
      WHERE pl.device_id = COALESCE(d.mirror_device_id, d.id)
        AND pi.last_displayed_at IS NOT NULL
      ORDER BY pi.last_displayed_at DESC
      LIMIT 1),
    ''
  ) AS active_plugin,
  d.last_battery_voltage AS battery_voltage,
  d.last_rssi_level AS rssi,
  COALESCE(d.last_refreshed_at, d.updated_at, '') AS last_refreshed_at
FROM devices d
LEFT JOIN devices m ON m.id = d.mirror_device_id
LEFT JOIN device_models dm ON dm.id = d.device_model_id
ORDER BY d.id ASC;`
)

var (
	validImageUUIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	validImageFileRe = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
)

// TRMNLManifest is the read-only snapshot written by larapaper-export-screens
// and consumed by hermi-dashboard.
type TRMNLManifest struct {
	ExportedAt time.Time     `json:"exported_at"`
	Devices    []TRMNLDevice `json:"devices"`
	Plugins    []TRMNLPlugin `json:"plugins,omitempty"`
}

// EffectiveWidth returns the display width after applying PreviewRotation,
// defaulting to 800 when missing or non-positive.
func (d TRMNLDevice) EffectiveWidth() int {
	w := d.Width
	if w <= 0 {
		w = 800
	}
	h := d.Height
	if h <= 0 {
		h = 480
	}
	rot := normalizeRotation(d.PreviewRotation)
	if rot == 90 || rot == 270 {
		return h
	}
	return w
}

// EffectiveHeight returns the display height after applying PreviewRotation,
// defaulting to 480 when missing or non-positive.
func (d TRMNLDevice) EffectiveHeight() int {
	w := d.Width
	if w <= 0 {
		w = 800
	}
	h := d.Height
	if h <= 0 {
		h = 480
	}
	rot := normalizeRotation(d.PreviewRotation)
	if rot == 90 || rot == 270 {
		return w
	}
	return h
}

// IsPortrait reports whether the device's effective display is taller than wide.
func (d TRMNLDevice) IsPortrait() bool {
	return d.EffectiveHeight() > d.EffectiveWidth()
}

// TRMNLDevice describes a single LaraPaper device without credentials or MAC addresses.
type TRMNLDevice struct {
	ID              int      `json:"id"`
	Name            string   `json:"name"`
	ModelLabel      string   `json:"model_label,omitempty"`
	ActivePlugin    string   `json:"active_plugin,omitempty"`
	Width           int      `json:"width"`
	Height          int      `json:"height"`
	PreviewRotation int      `json:"preview_rotation"`
	ImageUUID       string   `json:"image_uuid,omitempty"`
	ImageFile       string   `json:"image_file,omitempty"`
	BatteryPercent  *int     `json:"battery_percent,omitempty"`
	BatteryVoltage  *float64 `json:"battery_voltage,omitempty"`
	RSSI            *int     `json:"rssi,omitempty"`
	WifiBars        int      `json:"wifi_bars"`
	LastRefreshedAt string   `json:"last_refreshed_at,omitempty"`
}

// TRMNLExportConfig configures ExportTRMNLScreens.
type TRMNLExportConfig struct {
	DBPath      string
	StorageDir  string
	OutDir      string
	SQLitePath  string
	RunSQLiteFn func(ctx context.Context, args ...string) ([]byte, error)
	Now         func() time.Time
}

type rawTRMNLRow struct {
	ID              int      `json:"id"`
	Name            string   `json:"name"`
	ModelLabel      string   `json:"model_label"`
	Width           int      `json:"width"`
	Height          int      `json:"height"`
	PreviewRotation int      `json:"preview_rotation"`
	ImageUUID       string   `json:"image_uuid"`
	ActivePlugin    string   `json:"active_plugin"`
	BatteryVoltage  *float64 `json:"battery_voltage"`
	RSSI            *int     `json:"rssi"`
	LastRefreshedAt string   `json:"last_refreshed_at"`
}

// ExportTRMNLScreens queries LaraPaper's SQLite database read-only, copies only
// active screen images into OutDir, writes devices.json atomically, and prunes
// obsolete exported images.
func ExportTRMNLScreens(ctx context.Context, cfg TRMNLExportConfig) error {
	if cfg.DBPath == "" {
		cfg.DBPath = "/var/lib/larapaper/database/database.sqlite"
	}
	if cfg.StorageDir == "" {
		cfg.StorageDir = "/var/lib/larapaper/storage"
	}
	if cfg.OutDir == "" {
		cfg.OutDir = "/run/hermi-trmnl-screens"
	}
	if cfg.SQLitePath == "" {
		cfg.SQLitePath = "sqlite3"
	}
	if cfg.RunSQLiteFn == nil {
		sqlitePath := cfg.SQLitePath
		cfg.RunSQLiteFn = func(ctx context.Context, args ...string) ([]byte, error) {
			return exec.CommandContext(ctx, sqlitePath, args...).Output()
		}
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}

	if err := os.MkdirAll(cfg.OutDir, 0o755); err != nil {
		return fmt.Errorf("create output dir: %w", err)
	}

	manifest := TRMNLManifest{
		ExportedAt: cfg.Now().UTC(),
		Devices:    []TRMNLDevice{},
	}

	if _, err := os.Stat(cfg.DBPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return writeManifestAtomic(cfg.OutDir, manifest)
		}
		return fmt.Errorf("stat database: %w", err)
	}

	out, err := cfg.RunSQLiteFn(
		ctx,
		"-cmd", ".timeout 2000",
		"-readonly",
		"-json",
		cfg.DBPath,
		defaultSQLiteQuery,
	)
	if err != nil {
		return fmt.Errorf("query sqlite: %w", err)
	}

	trimmed := bytes.TrimSpace(out)
	var rows []rawTRMNLRow
	if len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &rows); err != nil {
			return fmt.Errorf("decode sqlite json: %w", err)
		}
	}

	keepFiles := make(map[string]struct{}, len(rows))
	for _, row := range rows {
		dev := TRMNLDevice{
			ID:              row.ID,
			Name:            strings.TrimSpace(row.Name),
			ModelLabel:      strings.TrimSpace(row.ModelLabel),
			ActivePlugin:    strings.TrimSpace(row.ActivePlugin),
			Width:           row.Width,
			Height:          row.Height,
			PreviewRotation: normalizeRotation(row.PreviewRotation),
			LastRefreshedAt: strings.TrimSpace(row.LastRefreshedAt),
		}
		if dev.Name == "" {
			dev.Name = fmt.Sprintf("Device #%d", row.ID)
		}

		if row.BatteryVoltage != nil && *row.BatteryVoltage > 0 {
			v := math.Round(*row.BatteryVoltage*100) / 100
			pct := batteryPercentFromVoltage(*row.BatteryVoltage)
			dev.BatteryVoltage = &v
			dev.BatteryPercent = &pct
		}

		if row.RSSI != nil && *row.RSSI < 0 {
			r := *row.RSSI
			dev.RSSI = &r
			dev.WifiBars = wifiBarsFromRSSI(r)
		}

		uuid := strings.TrimSpace(row.ImageUUID)
		if validImageUUIDRe.MatchString(uuid) {
			if srcPath, ext, ok := resolveTRMNLSourceImage(cfg.StorageDir, uuid); ok {
				destName := fmt.Sprintf("device-%d-%s.%s", dev.ID, uuid, ext)
				destPath := filepath.Join(cfg.OutDir, destName)
				if _, statErr := os.Stat(destPath); errors.Is(statErr, os.ErrNotExist) {
					if err := copyFileAtomic(srcPath, destPath, 0o644); err != nil {
						return fmt.Errorf("copy screen image for device %d: %w", dev.ID, err)
					}
				} else if statErr != nil {
					return fmt.Errorf("stat exported image %s: %w", destName, statErr)
				}
				dev.ImageUUID = uuid
				dev.ImageFile = destName
				keepFiles[destName] = struct{}{}
			}
		}

		manifest.Devices = append(manifest.Devices, dev)
	}

	if plugins, err := exportTRMNLPlugins(ctx, cfg); err != nil {
		log.Printf("export trmnl plugins: %v", err)
	} else {
		manifest.Plugins = plugins
	}

	if err := writeManifestAtomic(cfg.OutDir, manifest); err != nil {
		return err
	}

	return pruneObsoleteImages(cfg.OutDir, keepFiles)
}

func batteryPercentFromVoltage(volts float64) int {
	const minVolt = 3.0
	const maxVolt = 4.2
	if volts <= minVolt {
		return 0
	}
	if volts >= maxVolt {
		return 100
	}
	return int(math.Round(((volts - minVolt) / (maxVolt - minVolt)) * 100))
}

func wifiBarsFromRSSI(rssi int) int {
	switch {
	case rssi >= 0:
		return 0
	case rssi <= -80:
		return 1
	case rssi <= -60:
		return 2
	default:
		return 3
	}
}

func normalizeRotation(rot int) int {
	r := ((rot % 360) + 360) % 360
	switch r {
	case 90, 180, 270:
		return r
	default:
		return 0
	}
}

func resolveTRMNLSourceImage(storageDir, uuid string) (string, string, bool) {
	for _, ext := range []string{"png", "bmp"} {
		candidate := filepath.Join(storageDir, uuid+"."+ext)
		info, err := os.Stat(candidate)
		if err == nil && !info.IsDir() {
			return candidate, ext, true
		}
	}
	return "", "", false
}

func copyFileAtomic(srcPath, destPath string, mode os.FileMode) error {
	src, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer src.Close()

	tmp, err := os.CreateTemp(filepath.Dir(destPath), ".tmp-screen-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := io.Copy(tmp, src); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, destPath); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func writeManifestAtomic(outDir string, manifest TRMNLManifest) error {
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return fmt.Errorf("encode manifest: %w", err)
	}
	data = append(data, '\n')

	destPath := filepath.Join(outDir, trmnlManifestFile)
	tmp, err := os.CreateTemp(outDir, ".tmp-manifest-*")
	if err != nil {
		return fmt.Errorf("create temp manifest: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp manifest: %w", err)
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod temp manifest: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp manifest: %w", err)
	}
	if err := os.Rename(tmpPath, destPath); err != nil {
		return fmt.Errorf("rename manifest: %w", err)
	}
	cleanup = false
	return nil
}

func pruneObsoleteImages(outDir string, keep map[string]struct{}) error {
	entries, err := os.ReadDir(outDir)
	if err != nil {
		return fmt.Errorf("read output dir for pruning: %w", err)
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !strings.HasPrefix(name, "device-") {
			continue
		}
		if !strings.HasSuffix(name, ".png") && !strings.HasSuffix(name, ".bmp") {
			continue
		}
		if _, ok := keep[name]; !ok {
			_ = os.Remove(filepath.Join(outDir, name))
		}
	}
	return nil
}

func isValidTRMNLImageFile(name string) bool {
	if name == "" || filepath.Base(name) != name || !validImageFileRe.MatchString(name) {
		return false
	}
	lower := strings.ToLower(name)
	return strings.HasSuffix(lower, ".png") || strings.HasSuffix(lower, ".bmp")
}

func loadTRMNLManifest(dir string) ([]TRMNLDevice, []TRMNLPlugin) {
	if dir == "" {
		return nil, nil
	}
	data, err := os.ReadFile(filepath.Join(dir, trmnlManifestFile))
	if err != nil {
		return nil, nil
	}
	var manifest TRMNLManifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		return nil, nil
	}
	for i := range manifest.Devices {
		if !isValidTRMNLImageFile(manifest.Devices[i].ImageFile) {
			manifest.Devices[i].ImageFile = ""
			manifest.Devices[i].ImageUUID = ""
		}
	}
	return manifest.Devices, manifest.Plugins
}
