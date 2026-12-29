package r2cache

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const defaultRetentionDays = 30

// BucketObject represents one object returned by S3 ListObjectsV2.
type BucketObject struct {
	Key          string
	Size         int64
	LastModified time.Time
}

// GCPlan summarizes objects to keep and delete during garbage collection.
type GCPlan struct {
	ActiveMatched  int
	RecentNarinfos int
	KeepCount      int
	KeepBytes      int64
	DeleteNarinfos []string
	DeleteNars     []string
	DeleteBytes    int64
}

// ParseListObjectsJSON parses AWS `s3api list-objects-v2 --output json` output.
func ParseListObjectsJSON(raw []byte) ([]BucketObject, error) {
	var resp struct {
		Contents []struct {
			Key          string `json:"Key"`
			Size         int64  `json:"Size"`
			LastModified string `json:"LastModified"`
		} `json:"Contents"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, err
	}
	objs := make([]BucketObject, 0, len(resp.Contents))
	for _, entry := range resp.Contents {
		ts, err := time.Parse(time.RFC3339Nano, entry.LastModified)
		if err != nil {
			return nil, fmt.Errorf("parse LastModified %q for %s: %w", entry.LastModified, entry.Key, err)
		}
		objs = append(objs, BucketObject{
			Key:          entry.Key,
			Size:         entry.Size,
			LastModified: ts,
		})
	}
	return objs, nil
}

// PlanGC computes a safe mark-and-sweep plan that keeps nix-cache-info, active
// roots, recent .narinfo files (< retentionDays), their transitive References
// inside R2, recent orphan NARs (< 24h), and unknown metadata objects.
func PlanGC(
	objects []BucketObject,
	activeHashes []string,
	fetchNarinfo func(key string) (string, error),
	now time.Time,
	retentionDays int,
) (*GCPlan, error) {
	objSize := make(map[string]int64, len(objects))
	objMtime := make(map[string]time.Time, len(objects))
	allNarinfos := make(map[string]struct{})
	for _, obj := range objects {
		objSize[obj.Key] = obj.Size
		objMtime[obj.Key] = obj.LastModified
		if strings.HasSuffix(obj.Key, ".narinfo") {
			allNarinfos[obj.Key] = struct{}{}
		}
	}

	retentionCutoff := now.Add(-time.Duration(retentionDays) * 24 * time.Hour)
	orphanNarCutoff := now.Add(-24 * time.Hour)

	keepKeys := map[string]struct{}{
		"nix-cache-info": {},
	}
	queued := make(map[string]struct{})
	var queue []string
	enqueue := func(key string) {
		if _, exists := allNarinfos[key]; !exists {
			return
		}
		if _, seen := queued[key]; seen {
			return
		}
		queued[key] = struct{}{}
		queue = append(queue, key)
	}

	plan := &GCPlan{}
	for _, hash := range activeHashes {
		key := hash + ".narinfo"
		if _, ok := allNarinfos[key]; ok {
			enqueue(key)
			plan.ActiveMatched++
		}
	}

	if len(allNarinfos) > 0 && plan.ActiveMatched == 0 {
		return nil, errors.New("0 active main targets matched existing R2 .narinfo entries; aborting GC as a safety precaution")
	}

	for key := range allNarinfos {
		if !objMtime[key].Before(retentionCutoff) {
			enqueue(key)
			plan.RecentNarinfos++
		}
	}

	for i := 0; i < len(queue); i++ {
		key := queue[i]
		keepKeys[key] = struct{}{}
		body, err := fetchNarinfo(key)
		if err != nil {
			return nil, fmt.Errorf("fetch %s: %w", key, err)
		}
		narURL, refs := ParseNarinfo(body)
		if narURL != "" {
			keepKeys[narURL] = struct{}{}
		}
		for _, refEntry := range refs {
			refHash, _, _ := strings.Cut(refEntry, "-")
			if refHash != "" {
				enqueue(refHash + ".narinfo")
			}
		}
	}

	for _, obj := range objects {
		if _, keep := keepKeys[obj.Key]; keep {
			plan.KeepCount++
			plan.KeepBytes += obj.Size
			continue
		}
		switch {
		case strings.HasSuffix(obj.Key, ".narinfo"):
			plan.DeleteNarinfos = append(plan.DeleteNarinfos, obj.Key)
			plan.DeleteBytes += obj.Size
		case strings.HasPrefix(obj.Key, "nar/"):
			if !obj.LastModified.Before(orphanNarCutoff) {
				plan.KeepCount++
				plan.KeepBytes += obj.Size
			} else {
				plan.DeleteNars = append(plan.DeleteNars, obj.Key)
				plan.DeleteBytes += obj.Size
			}
		default:
			// Never delete unexpected metadata objects automatically.
			plan.KeepCount++
			plan.KeepBytes += obj.Size
		}
	}
	sort.Strings(plan.DeleteNarinfos)
	sort.Strings(plan.DeleteNars)
	return plan, nil
}

var nowFunc = time.Now

// RunGC implements the `r2-cache-gc` CLI.
func RunGC(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("r2-cache-gc", flag.ContinueOnError)
	dryRunDefault := envOrDefault("R2_GC_DRY_RUN", "false") == "true"
	dryRun := fs.Bool("dry-run", dryRunDefault, "Report objects that would be deleted without removing them")

	retentionDefault := defaultRetentionDays
	if raw := envOrDefault("R2_GC_RETENTION_DAYS", ""); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v < 0 {
			return fmt.Errorf("R2_GC_RETENTION_DAYS must be a non-negative integer (got %q)", raw)
		}
		retentionDefault = v
	}
	retentionDays := fs.Int("retention-days", retentionDefault, "Keep unreferenced objects newer than this many days")
	bucket := fs.String("bucket", envOrDefault("R2_BUCKET", defaultBucket), "R2 bucket name")
	publicURL := fs.String("public-url", envOrDefault("R2_PUBLIC_URL", defaultPublicURL), "Public cache URL")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *retentionDays < 0 {
		return fmt.Errorf("retention-days must be a non-negative integer (got %d)", *retentionDays)
	}

	accountID, _ := lookupEnv("R2_ACCOUNT_ID")
	accessKey, _ := lookupEnv("R2_ACCESS_KEY_ID")
	secretKey, _ := lookupEnv("R2_SECRET_ACCESS_KEY")
	if accountID == "" || accessKey == "" || secretKey == "" {
		return errors.New("R2_ACCOUNT_ID, R2_ACCESS_KEY_ID, and R2_SECRET_ACCESS_KEY must be set")
	}

	endpointURL, env := awsEnv(accountID, accessKey, secretKey)
	fmt.Fprintf(stdout, "Listing objects in s3://%s...\n", *bucket)
	rawObjects, err := runAWS(ctx, true, env,
		"s3api", "list-objects-v2",
		"--bucket", *bucket,
		"--endpoint-url", endpointURL,
		"--region", "auto",
		"--output", "json",
	)
	if err != nil {
		return fmt.Errorf("list objects: %w", err)
	}
	objects, err := ParseListObjectsJSON(rawObjects)
	if err != nil {
		return err
	}

	var narinfoCount, narCount int
	for _, obj := range objects {
		if strings.HasSuffix(obj.Key, ".narinfo") {
			narinfoCount++
		} else if strings.HasPrefix(obj.Key, "nar/") {
			narCount++
		}
	}
	fmt.Fprintf(stdout, "Found %d object(s) (%d .narinfo, %d nar/*).\n", len(objects), narinfoCount, narCount)
	if narinfoCount == 0 && narCount == 0 {
		fmt.Fprintln(stdout, "Bucket has no cache entries to collect.")
		return nil
	}

	allTargets, err := ResolveTargets("all", nil)
	if err != nil {
		return err
	}
	fmt.Fprintln(stdout, "Evaluating active main targets (Linux + Darwin + hermi)...")
	activeHashes := make([]string, 0, len(allTargets))
	for _, ref := range allTargets {
		outPath, err := nixEvalOutPath(ctx, true, ref)
		if err != nil {
			return err
		}
		hash, ok := StorePathHash(outPath)
		if !ok {
			return fmt.Errorf("invalid store path for %s: %s", ref, outPath)
		}
		activeHashes = append(activeHashes, hash)
	}

	workDir, err := os.MkdirTemp("", "r2-cache-gc-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(workDir)

	fetchNarinfo := func(key string) (string, error) {
		localPath := filepath.Join(workDir, filepath.Base(key))
		if _, err := runAWS(ctx, true, env,
			"s3", "cp",
			"--endpoint-url", endpointURL,
			"--region", "auto",
			"--only-show-errors",
			fmt.Sprintf("s3://%s/%s", *bucket, key),
			localPath,
		); err != nil {
			return "", err
		}
		data, err := os.ReadFile(localPath)
		if err != nil {
			return "", err
		}
		return string(data), nil
	}

	plan, err := PlanGC(objects, activeHashes, fetchNarinfo, nowFunc(), *retentionDays)
	if err != nil {
		return err
	}

	fmt.Fprintf(stdout, "Marked %d active target root(s) and %d recent .narinfo(s) (< %dd).\n",
		plan.ActiveMatched, plan.RecentNarinfos, *retentionDays)
	totalDeletes := len(plan.DeleteNarinfos) + len(plan.DeleteNars)
	keptMiB := float64(plan.KeepBytes) / 1048576
	deletedMiB := float64(plan.DeleteBytes) / 1048576
	fmt.Fprintf(stdout, "GC plan: keep %d object(s) (%.2f MiB), delete %d object(s) (%.2f MiB).\n",
		plan.KeepCount, keptMiB, totalDeletes, deletedMiB)

	if totalDeletes > 0 {
		if *dryRun {
			fmt.Fprintln(stdout, "Dry run enabled; would delete:")
			for _, key := range append(append([]string(nil), plan.DeleteNarinfos...), plan.DeleteNars...) {
				fmt.Fprintf(stdout, "  [dry-run] %s\n", key)
			}
		} else {
			// Delete .narinfo files first, then NAR files, so clients never see dangling .narinfos.
			for _, key := range plan.DeleteNarinfos {
				fmt.Fprintf(stdout, "Deleting %s...\n", key)
				if _, err := runAWS(ctx, true, env,
					"s3", "rm",
					"--endpoint-url", endpointURL,
					"--region", "auto",
					"--only-show-errors",
					fmt.Sprintf("s3://%s/%s", *bucket, key),
				); err != nil {
					return fmt.Errorf("delete %s: %w", key, err)
				}
			}
			for _, key := range plan.DeleteNars {
				fmt.Fprintf(stdout, "Deleting %s...\n", key)
				if _, err := runAWS(ctx, true, env,
					"s3", "rm",
					"--endpoint-url", endpointURL,
					"--region", "auto",
					"--only-show-errors",
					fmt.Sprintf("s3://%s/%s", *bucket, key),
				); err != nil {
					return fmt.Errorf("delete %s: %w", key, err)
				}
			}
		}
	}

	mode := "live"
	action := "Deleted"
	if *dryRun {
		mode = "dry-run"
		action = "Would delete"
	}
	writeStepSummary(fmt.Sprintf(
		"### R2 binary cache GC (%s)\n- Mode: `%s`\n- Retention grace window: `%d days`\n- Active `main` targets matched: `%d`\n- Kept: `%d` object(s) (`%.2f MiB`)\n- %s: `%d` object(s) (`%.2f MiB`)\n",
		*publicURL, mode, *retentionDays, plan.ActiveMatched, plan.KeepCount, keptMiB, action, totalDeletes, deletedMiB,
	))
	return nil
}
