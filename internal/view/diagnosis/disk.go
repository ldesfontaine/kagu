package diagnosis

import (
	"context"
	"slices"
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/kit/untrusted"
)

// FullPercent : un montage qui dépasse ce pourcentage est dit plein ; il
// passe en tête, c'est souvent la cause.
const FullPercent = 95

// Disk : la dernière lecture de la machine, par montage. Une lecture vieille
// est montrée avec son âge : fresh dit si elle vaut « maintenant ».
type Disk struct {
	State      string    `json:"state"`
	SampledAt  time.Time `json:"sampled_at,omitzero"`
	AgeSeconds *int64    `json:"age_seconds"`
	Fresh      bool      `json:"fresh"`
	// Full : au moins un montage dépasse FullPercent.
	Full   bool    `json:"full"`
	Mounts []Mount `json:"mounts"`
}

// Mount : un montage, en octets.
type Mount struct {
	MountPoint  untrusted.Text `json:"mount_point"`
	Used        int64          `json:"used"`
	Free        int64          `json:"free"`
	Total       int64          `json:"total"`
	UsedPercent int            `json:"used_percent"`
	Full        bool           `json:"full"`
}

func diskOf(ctx context.Context, sources Sources, found machine.Status) (Disk, error) {
	current, err := sources.Resources.Current(ctx, found.ID)
	if err != nil {
		return Disk{}, err
	}
	notObserved := Disk{State: StateNotObserved, Mounts: []Mount{}}
	if current.Sample == nil {
		return notObserved, nil
	}
	reading := current.Sample.Reading
	notObserved.SampledAt, notObserved.AgeSeconds = reading.SampledAt.UTC(), ageSeconds(reading.SampledAt, sources.Now)
	if len(reading.Disks) == 0 {
		return notObserved, nil
	}
	disk := notObserved
	disk.State, disk.Fresh = StateObserved, current.Available
	for _, volume := range reading.Disks {
		mount := Mount{MountPoint: marked(untrusted.HostName, volume.MountPoint, sources.Catalog), Used: volume.Used, Free: max(volume.Total-volume.Used, 0), Total: volume.Total}
		if volume.Total > 0 {
			mount.UsedPercent = int(volume.Used * 100 / volume.Total)
			mount.Full = volume.Used*100 > volume.Total*FullPercent
		}
		disk.Full = disk.Full || mount.Full
		disk.Mounts = append(disk.Mounts, mount)
	}
	// Les montages pleins d'abord ; les autres gardent l'ordre de la lecture.
	slices.SortStableFunc(disk.Mounts, func(a, b Mount) int {
		switch {
		case a.Full == b.Full:
			return 0
		case a.Full:
			return -1
		}
		return 1
	})
	return disk, nil
}
