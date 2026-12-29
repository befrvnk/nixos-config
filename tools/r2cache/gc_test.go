package r2cache

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestParseListObjectsJSON(t *testing.T) {
	raw := []byte(`{
		"Contents": [
			{"Key": "a.narinfo", "Size": 100, "LastModified": "2026-12-01T10:00:00.123Z"},
			{"Key": "nar/a.nar.zst", "Size": 2048, "LastModified": "2026-12-01T10:00:00+00:00"}
		]
	}`)
	objs, err := ParseListObjectsJSON(raw)
	if err != nil {
		t.Fatalf("ParseListObjectsJSON error = %v", err)
	}
	if len(objs) != 2 || objs[0].Key != "a.narinfo" || objs[1].Size != 2048 {
		t.Fatalf("objs = %+v", objs)
	}

	empty, err := ParseListObjectsJSON([]byte(`{}`))
	if err != nil || len(empty) != 0 {
		t.Fatalf("empty bucket = (%v, %v)", empty, err)
	}
}

func TestPlanGCTransitiveReferencesAndOrdering(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	oldTime := now.Add(-60 * 24 * time.Hour)
	recentNarinfoTime := now.Add(-5 * 24 * time.Hour)
	recentNarTime := now.Add(-2 * time.Hour)

	objects := []BucketObject{
		{Key: "nix-cache-info", Size: 50, LastModified: oldTime},
		{Key: "unknown-meta", Size: 10, LastModified: oldTime},
		{Key: "root.narinfo", Size: 100, LastModified: oldTime},
		{Key: "nar/root.nar.zst", Size: 1000, LastModified: oldTime},
		{Key: "dep.narinfo", Size: 100, LastModified: oldTime},
		{Key: "nar/dep.nar.zst", Size: 500, LastModified: oldTime},
		{Key: "recent.narinfo", Size: 100, LastModified: recentNarinfoTime},
		{Key: "nar/recent.nar.zst", Size: 400, LastModified: oldTime},
		{Key: "nar/orphan-fresh.nar.zst", Size: 300, LastModified: recentNarTime},
		{Key: "stale.narinfo", Size: 120, LastModified: oldTime},
		{Key: "nar/stale.nar.zst", Size: 900, LastModified: oldTime},
	}
	narinfos := map[string]string{
		"root.narinfo":   "URL: nar/root.nar.zst\nReferences: dep-1.0\n",
		"dep.narinfo":    "URL: nar/dep.nar.zst\nReferences:\n",
		"recent.narinfo": "URL: nar/recent.nar.zst\nReferences:\n",
	}
	plan, err := PlanGC(objects, []string{"root"}, func(key string) (string, error) {
		return narinfos[key], nil
	}, now, 30)
	if err != nil {
		t.Fatalf("PlanGC error = %v", err)
	}
	if plan.ActiveMatched != 1 || plan.RecentNarinfos != 1 {
		t.Fatalf("counts mismatch: %+v", plan)
	}
	if !slices.Equal(plan.DeleteNarinfos, []string{"stale.narinfo"}) {
		t.Fatalf("DeleteNarinfos = %v", plan.DeleteNarinfos)
	}
	if !slices.Equal(plan.DeleteNars, []string{"nar/stale.nar.zst"}) {
		t.Fatalf("DeleteNars = %v", plan.DeleteNars)
	}
}

func TestPlanGCAbortsWhenZeroActiveTargetsMatch(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	objects := []BucketObject{
		{Key: "stale.narinfo", Size: 100, LastModified: now.Add(-60 * 24 * time.Hour)},
	}
	_, err := PlanGC(objects, []string{"other"}, func(string) (string, error) { return "", nil }, now, 30)
	if err == nil || !strings.Contains(err.Error(), "aborting GC") {
		t.Fatalf("PlanGC error = %v, want aborting GC", err)
	}
}

func TestRunGCDryRunVsLiveOrder(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	oldNow := nowFunc
	nowFunc = func() time.Time { return now }
	t.Cleanup(func() { nowFunc = oldNow })

	listJSON := `{
		"Contents": [
			{"Key": "root.narinfo", "Size": 100, "LastModified": "2026-10-01T00:00:00Z"},
			{"Key": "nar/root.nar.zst", "Size": 500, "LastModified": "2026-10-01T00:00:00Z"},
			{"Key": "stale.narinfo", "Size": 100, "LastModified": "2026-10-01T00:00:00Z"},
			{"Key": "nar/stale.nar.zst", "Size": 500, "LastModified": "2026-10-01T00:00:00Z"}
		]
	}`

	runScenario := func(dryRun bool) []string {
		overridePublishSeams(t, map[string]string{
			"R2_ACCOUNT_ID":        "acct",
			"R2_ACCESS_KEY_ID":     "key",
			"R2_SECRET_ACCESS_KEY": "secret",
		})
		nixEvalOutPath = func(_ context.Context, _ bool, ref string) (string, error) {
			if ref == LinuxTargets[0] {
				return "/nix/store/root-1.0", nil
			}
			return "/nix/store/missing-1.0", nil
		}
		var deletes []string
		runAWS = func(_ context.Context, _ bool, _ []string, args ...string) ([]byte, error) {
			if len(args) >= 2 && args[0] == "s3api" && args[1] == "list-objects-v2" {
				return []byte(listJSON), nil
			}
			if len(args) >= 2 && args[0] == "s3" && args[1] == "cp" {
				localPath := args[len(args)-1]
				return nil, os.WriteFile(localPath, []byte("URL: nar/root.nar.zst\n"), 0o644)
			}
			if len(args) >= 2 && args[0] == "s3" && args[1] == "rm" {
				deletes = append(deletes, args[len(args)-1])
				return nil, nil
			}
			return nil, nil
		}
		var args []string
		if dryRun {
			args = append(args, "--dry-run")
		}
		if err := RunGC(context.Background(), args); err != nil {
			t.Fatalf("RunGC(dryRun=%v) error = %v", dryRun, err)
		}
		return deletes
	}

	if deletes := runScenario(true); len(deletes) != 0 {
		t.Fatalf("dry-run performed deletes: %v", deletes)
	}
	want := []string{"s3://nix-cache/stale.narinfo", "s3://nix-cache/nar/stale.nar.zst"}
	if deletes := runScenario(false); !slices.Equal(deletes, want) {
		t.Fatalf("live deletes = %v, want %v", deletes, want)
	}
}
