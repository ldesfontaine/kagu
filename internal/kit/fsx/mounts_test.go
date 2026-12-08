package fsx

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

const mountTable = "29 1 8:1 / / rw,relatime shared:1 - ext4 /dev/sda1 rw\n" +
	"40 29 8:17 / /srv/services/nextcloud/data rw,relatime shared:5 - ext4 /dev/sdb1 rw\n" +
	"41 29 8:33 / /srv/services/nextcloud-2 rw,relatime shared:6 - ext4 /dev/sdc1 rw\n" +
	"42 29 8:1 /bind /srv/services/blog rw,relatime shared:1 - ext4 /dev/sda1 rw\n" +
	"43 29 8:49 / /srv/services/with\\040space/data rw - ext4 /dev/sdd1 rw\n" +
	"not a mount line\n"

func TestMountPointsAtOrBelow(t *testing.T) {
	cases := map[string]struct {
		folder string
		want   []string
	}{
		"a mount below":               {"/srv/services/nextcloud", []string{"/srv/services/nextcloud/data"}},
		"the folder itself (a bind)":  {"/srv/services/blog", []string{"/srv/services/blog"}},
		"an escaped space":            {"/srv/services/with space", []string{"/srv/services/with space/data"}},
		"a sibling sharing a prefix":  {"/srv/services/nextcloud-3", nil},
		"a parent is not below":       {"/srv/services/nextcloud/data/deeper", nil},
		"no mount":                    {"/srv/services/other", nil},
		"a trailing slash is ignored": {"/srv/services/nextcloud/", []string{"/srv/services/nextcloud/data"}},
	}
	for name, test := range cases {
		got, err := MountPointsAtOrBelow(strings.NewReader(mountTable), test.folder)
		if err != nil || !slices.Equal(got, test.want) {
			t.Errorf("%s: got %v (%v), want %v", name, got, err, test.want)
		}
	}
}

func TestReadMounts_RefusesATableOverTheBound(t *testing.T) {
	lastLine := "40 29 8:17 / /srv/services/nextcloud/data rw - ext4 /dev/sdb1 rw\n"
	// Des lignes courtes : la coupe tombe au milieu de la table, pas sur une
	// ligne trop longue.
	fillerSize := maxMountBytes + 1 - len(lastLine)
	shortLine := "not a mount line\n"
	filler := strings.Repeat(shortLine, fillerSize/len(shortLine)-1)
	filler += strings.Repeat("x", fillerSize-len(filler)-1) + "\n"
	table := filler + lastLine
	if len(table) != maxMountBytes+1 {
		t.Fatalf("table of %d bytes, want %d", len(table), maxMountBytes+1)
	}
	points, err := MountPointsAtOrBelow(strings.NewReader(table), "/srv/services/nextcloud")
	if !errors.Is(err, ErrTooLarge) || points != nil {
		t.Errorf("got %v (%v), want no point and ErrTooLarge", points, err)
	}
}
