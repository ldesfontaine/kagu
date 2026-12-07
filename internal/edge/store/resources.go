package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/resource"
	"github.com/ldesfontaine/kagu/internal/kit/sampler"
)

// Les colonnes d'un seau agrégé, dans l'ordre où scanReading les lit ; les
// trois requêtes de lecture rendent la même forme, le brut groupé compris.
const rollupColumns = `avg_cpu_percent, cpu_cores, avg_load_1, avg_mem_used, avg_mem_total,
	avg_swap_used, avg_swap_total, avg_disk_used, avg_disk_total, avg_net_rx_per_second, avg_net_tx_per_second`

// Les agrégats du brut : moyennes, et le plus grand nombre de cœurs vu.
const aggregateRaw = `AVG(cpu_percent), MAX(cpu_cores), AVG(load_1),
	CAST(AVG(mem_used) AS INTEGER), CAST(AVG(mem_total) AS INTEGER),
	CAST(AVG(swap_used) AS INTEGER), CAST(AVG(swap_total) AS INTEGER),
	CAST(AVG(disk_used) AS INTEGER), CAST(AVG(disk_total) AS INTEGER),
	CAST(AVG(net_rx_per_second) AS INTEGER), CAST(AVG(net_tx_per_second) AS INTEGER)`

// Les agrégats des heures vers le jour, pondérés par le nombre
// d'échantillons : une heure à 3 échantillons ne pèse pas une heure à 360.
const aggregateHourly = `SUM(avg_cpu_percent * sample_count) / SUM(sample_count), MAX(cpu_cores),
	SUM(avg_load_1 * sample_count) / SUM(sample_count),
	SUM(avg_mem_used * sample_count) / SUM(sample_count), SUM(avg_mem_total * sample_count) / SUM(sample_count),
	SUM(avg_swap_used * sample_count) / SUM(sample_count), SUM(avg_swap_total * sample_count) / SUM(sample_count),
	SUM(avg_disk_used * sample_count) / SUM(sample_count), SUM(avg_disk_total * sample_count) / SUM(sample_count),
	SUM(avg_net_rx_per_second * sample_count) / SUM(sample_count), SUM(avg_net_tx_per_second * sample_count) / SUM(sample_count)`

const rollupUpdate = `ON CONFLICT (machine_id, granularity, bucket) DO UPDATE SET
	avg_cpu_percent = excluded.avg_cpu_percent, cpu_cores = excluded.cpu_cores, avg_load_1 = excluded.avg_load_1,
	avg_mem_used = excluded.avg_mem_used, avg_mem_total = excluded.avg_mem_total,
	avg_swap_used = excluded.avg_swap_used, avg_swap_total = excluded.avg_swap_total,
	avg_disk_used = excluded.avg_disk_used, avg_disk_total = excluded.avg_disk_total,
	avg_net_rx_per_second = excluded.avg_net_rx_per_second, avg_net_tx_per_second = excluded.avg_net_tx_per_second,
	sample_count = excluded.sample_count`

// InsertSamples écrit un lot dans une transaction, chaque échantillon avec
// ses volumes ; un échantillon déjà là, rejoué après une coupure, est
// ignoré, ses volumes avec.
func (db *DB) InsertSamples(ctx context.Context, machineID string, readings []sampler.Reading) error {
	return db.inTx(ctx, "insert samples", func(tx *sql.Tx) error {
		for _, reading := range readings {
			result, err := tx.ExecContext(ctx, `
			INSERT OR IGNORE INTO machine_samples (machine_id, sampled_at, cpu_percent, cpu_cores, load_1,
				mem_used, mem_total, swap_used, swap_total, disk_used, disk_total, net_rx_per_second, net_tx_per_second, zfs_cache)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				machineID, reading.SampledAt.Unix(), reading.CPUPercent, reading.CPUCores, reading.Load1,
				reading.MemUsed, reading.MemTotal, reading.SwapUsed, reading.SwapTotal,
				reading.DiskUsed, reading.DiskTotal, reading.NetRxPerSecond, reading.NetTxPerSecond, reading.ZFSCache)
			if err != nil {
				return fmt.Errorf("insert sample: %w", err)
			}
			if inserted, _ := result.RowsAffected(); inserted == 0 {
				continue
			}
			for _, disk := range reading.Disks {
				_, err := tx.ExecContext(ctx, `
				INSERT INTO machine_disks (machine_id, sampled_at, mount_point, device, disk_used, disk_total)
				VALUES (?, ?, ?, ?, ?, ?)`,
					machineID, reading.SampledAt.Unix(), disk.MountPoint, disk.Device, disk.Used, disk.Total)
				if err != nil {
					return fmt.Errorf("insert disk: %w", err)
				}
			}
		}
		return nil
	})
}

const latestSampleQuery = `
	SELECT machine_id, sampled_at, cpu_percent, cpu_cores, load_1, mem_used, mem_total,
		swap_used, swap_total, disk_used, disk_total, net_rx_per_second, net_tx_per_second, zfs_cache
	FROM machine_samples`

// Le dernier échantillon de chaque machine, par ses deux clés.
const latestOfEachMachine = `SELECT machine_id, MAX(sampled_at) FROM machine_samples GROUP BY machine_id`

func (db *DB) LatestSample(ctx context.Context, machineID string) (resource.Sample, error) {
	row := db.sql.QueryRowContext(ctx, latestSampleQuery+` WHERE machine_id = ? ORDER BY sampled_at DESC LIMIT 1`, machineID)
	sample, err := scanSample(row)
	if errors.Is(err, sql.ErrNoRows) {
		return resource.Sample{}, resource.ErrNoSample
	}
	if err != nil {
		return resource.Sample{}, err
	}
	sample.Disks, err = db.listDisks(ctx, machineID, sample.SampledAt)
	return sample, err
}

// LowestFreeMemory rend le plus bas libre d'une machine depuis `since`, lu
// dans le brut : les étages horaire et journalier ne gardent que des
// moyennes, un creux d'une minute n'y est plus.
func (db *DB) LowestFreeMemory(ctx context.Context, machineID string, since time.Time) (int64, error) {
	var lowest sql.NullInt64
	err := db.sql.QueryRowContext(ctx, `SELECT MIN(mem_total - mem_used) FROM machine_samples
		WHERE machine_id = ? AND sampled_at >= ?`, machineID, since.Unix()).Scan(&lowest)
	if err != nil {
		return 0, fmt.Errorf("read lowest free memory: %w", err)
	}
	if !lowest.Valid {
		return 0, resource.ErrNoSample
	}
	return lowest.Int64, nil
}

// LatestSamples rend le dernier échantillon de chaque machine qui en a un,
// avec ses volumes.
func (db *DB) LatestSamples(ctx context.Context) ([]resource.Sample, error) {
	rows, err := db.sql.QueryContext(ctx, latestSampleQuery+`
		WHERE (machine_id, sampled_at) IN (`+latestOfEachMachine+`) ORDER BY machine_id`)
	if err != nil {
		return nil, fmt.Errorf("list latest samples: %w", err)
	}
	samples, err := collect(rows, scanSample)
	if err != nil {
		return nil, err
	}
	disks, err := db.listLatestDisks(ctx)
	if err != nil {
		return nil, err
	}
	for i := range samples {
		samples[i].Disks = disks[samples[i].MachineID]
	}
	return samples, nil
}

const diskColumns = `machine_id, mount_point, device, disk_used, disk_total`

// listDisks rend les volumes d'un échantillon, par point de montage.
func (db *DB) listDisks(ctx context.Context, machineID string, sampledAt time.Time) ([]sampler.Disk, error) {
	byMachine, err := db.queryDisks(ctx, `SELECT `+diskColumns+` FROM machine_disks
		WHERE machine_id = ? AND sampled_at = ? ORDER BY mount_point`, machineID, sampledAt.Unix())
	if err != nil {
		return nil, err
	}
	return byMachine[machineID], nil
}

// listLatestDisks rend les volumes du dernier échantillon de chaque
// machine, en une requête.
func (db *DB) listLatestDisks(ctx context.Context) (map[string][]sampler.Disk, error) {
	return db.queryDisks(ctx, `SELECT `+diskColumns+` FROM machine_disks
		WHERE (machine_id, sampled_at) IN (`+latestOfEachMachine+`) ORDER BY machine_id, mount_point`)
}

func (db *DB) queryDisks(ctx context.Context, query string, args ...any) (map[string][]sampler.Disk, error) {
	rows, err := db.sql.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list disks: %w", err)
	}
	defer rows.Close()
	byMachine := map[string][]sampler.Disk{}
	for rows.Next() {
		var machineID string
		var disk sampler.Disk
		if err := rows.Scan(&machineID, &disk.MountPoint, &disk.Device, &disk.Used, &disk.Total); err != nil {
			return nil, err
		}
		byMachine[machineID] = append(byMachine[machineID], disk)
	}
	return byMachine, rows.Err()
}

// ListSamples groupe le brut par pas : un point par seau de step, daté du
// début du seau, même forme que les seaux agrégés.
func (db *DB) ListSamples(ctx context.Context, machineID string, from, to time.Time, step time.Duration) ([]sampler.Reading, error) {
	stepSeconds := int64(step / time.Second)
	if stepSeconds <= 0 {
		stepSeconds = 1
	}
	return db.queryReadings(ctx, `
		SELECT (sampled_at / ?) * ? AS bucket, `+aggregateRaw+`
		FROM machine_samples WHERE machine_id = ? AND sampled_at >= ? AND sampled_at <= ?
		GROUP BY bucket ORDER BY bucket`,
		stepSeconds, stepSeconds, machineID, from.Unix(), to.Unix())
}

func (db *DB) ListRollups(ctx context.Context, machineID string, granularity resource.Granularity, from, to time.Time) ([]sampler.Reading, error) {
	return db.queryReadings(ctx, `SELECT bucket, `+rollupColumns+` FROM machine_rollups
		WHERE machine_id = ? AND granularity = ? AND bucket >= ? AND bucket <= ? ORDER BY bucket`,
		machineID, string(granularity), from.Unix(), to.Unix())
}

func (db *DB) queryReadings(ctx context.Context, query string, args ...any) ([]sampler.Reading, error) {
	rows, err := db.sql.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list readings: %w", err)
	}
	return collect(rows, scanReading)
}

// RollupHourly agrège une heure du brut en une seule instruction ; le seau
// existant est réécrit, jamais dupliqué.
func (db *DB) RollupHourly(ctx context.Context, bucketStart, bucketEnd time.Time) error {
	_, err := db.sql.ExecContext(ctx, `
		INSERT INTO machine_rollups (machine_id, granularity, bucket, `+rollupColumns+`, sample_count)
		SELECT machine_id, ?, ?, `+aggregateRaw+`, COUNT(*)
		FROM machine_samples WHERE sampled_at >= ? AND sampled_at < ?
		GROUP BY machine_id `+rollupUpdate,
		string(resource.GranularityHour), bucketStart.Unix(), bucketStart.Unix(), bucketEnd.Unix())
	if err != nil {
		return fmt.Errorf("rollup hourly: %w", err)
	}
	return nil
}

// RollupDaily agrège les heures d'un jour, pondérées par leur nombre
// d'échantillons.
func (db *DB) RollupDaily(ctx context.Context, bucketStart, bucketEnd time.Time) error {
	_, err := db.sql.ExecContext(ctx, `
		INSERT INTO machine_rollups (machine_id, granularity, bucket, `+rollupColumns+`, sample_count)
		SELECT machine_id, ?, ?, `+aggregateHourly+`, SUM(sample_count)
		FROM machine_rollups WHERE granularity = ? AND bucket >= ? AND bucket < ?
		GROUP BY machine_id `+rollupUpdate,
		string(resource.GranularityDay), bucketStart.Unix(),
		string(resource.GranularityHour), bucketStart.Unix(), bucketEnd.Unix())
	if err != nil {
		return fmt.Errorf("rollup daily: %w", err)
	}
	return nil
}

func (db *DB) PurgeSamples(ctx context.Context, rawBefore, hourlyBefore, dailyBefore time.Time) error {
	return db.inTx(ctx, "purge samples", func(tx *sql.Tx) error {
		// Les volumes d'abord, par leur index : la cascade de la clé étrangère
		// ferait le même travail ligne à ligne.
		if _, err := tx.ExecContext(ctx, `DELETE FROM machine_disks WHERE sampled_at < ?`, rawBefore.Unix()); err != nil {
			return fmt.Errorf("purge disks: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM machine_samples WHERE sampled_at < ?`, rawBefore.Unix()); err != nil {
			return fmt.Errorf("purge samples: %w", err)
		}
		const purgeRollups = `DELETE FROM machine_rollups WHERE granularity = ? AND bucket < ?`
		if _, err := tx.ExecContext(ctx, purgeRollups, string(resource.GranularityHour), hourlyBefore.Unix()); err != nil {
			return fmt.Errorf("purge hourly: %w", err)
		}
		if _, err := tx.ExecContext(ctx, purgeRollups, string(resource.GranularityDay), dailyBefore.Unix()); err != nil {
			return fmt.Errorf("purge daily: %w", err)
		}
		return nil
	})
}

func scanSample(row scanner) (resource.Sample, error) {
	var sample resource.Sample
	var sampledAt int64
	var zfsCache sql.NullInt64
	err := row.Scan(&sample.MachineID, &sampledAt, &sample.CPUPercent, &sample.CPUCores, &sample.Load1,
		&sample.MemUsed, &sample.MemTotal, &sample.SwapUsed, &sample.SwapTotal,
		&sample.DiskUsed, &sample.DiskTotal, &sample.NetRxPerSecond, &sample.NetTxPerSecond, &zfsCache)
	if err != nil {
		return resource.Sample{}, err
	}
	if zfsCache.Valid {
		sample.ZFSCache = &zfsCache.Int64
	}
	sample.SampledAt = time.Unix(sampledAt, 0).UTC()
	return sample, nil
}

// Les agrégats reviennent en REAL : la moyenne d'entiers en SQLite.
func scanReading(row scanner) (sampler.Reading, error) {
	var reading sampler.Reading
	var bucket int64
	var memUsed, memTotal, swapUsed, swapTotal, diskUsed, diskTotal, rx, tx float64
	err := row.Scan(&bucket, &reading.CPUPercent, &reading.CPUCores, &reading.Load1,
		&memUsed, &memTotal, &swapUsed, &swapTotal, &diskUsed, &diskTotal, &rx, &tx)
	if err != nil {
		return sampler.Reading{}, err
	}
	reading.SampledAt = time.Unix(bucket, 0).UTC()
	reading.MemUsed, reading.MemTotal = int64(memUsed), int64(memTotal)
	reading.SwapUsed, reading.SwapTotal = int64(swapUsed), int64(swapTotal)
	reading.DiskUsed, reading.DiskTotal = int64(diskUsed), int64(diskTotal)
	reading.NetRxPerSecond, reading.NetTxPerSecond = int64(rx), int64(tx)
	return reading, nil
}
