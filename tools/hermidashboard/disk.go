package hermidashboard

import "syscall"

// defaultDiskUsage reports filesystem usage for path using statfs.
// Explicit uint64 casts keep this portable across Linux (int64) and Darwin (int32).
func defaultDiskUsage(path string) (DiskStats, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return DiskStats{Mount: path}, err
	}

	bsize := uint64(st.Bsize)
	blocks := uint64(st.Blocks)
	bfree := uint64(st.Bfree)
	bavail := uint64(st.Bavail)

	total := blocks * bsize
	avail := bavail * bsize
	var used uint64
	if blocks > bfree {
		used = (blocks - bfree) * bsize
	}
	var usedPct float64
	if total > 0 {
		usedPct = float64(used) / float64(total) * 100
	}

	return DiskStats{
		Mount:          path,
		TotalBytes:     total,
		UsedBytes:      used,
		AvailableBytes: avail,
		UsedPercent:    usedPct,
	}, nil
}
