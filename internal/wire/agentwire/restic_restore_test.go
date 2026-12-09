package agentwire

import (
	"strings"
	"testing"
)

func TestResticRestoreParams_AcceptOnlyAFormTheSourceCanRunSafely(t *testing.T) {
	user := "11111111-2222-4333-8444-555555555555"
	id := strings.Repeat("a", 64)
	good := ResticRestoreParams{Target: user, Snapshot: id, Path: "/srv/data/app.ini", Stamp: "20260912-140000"}
	if err := good.Validate(); err != nil {
		t.Fatal(err)
	}
	if RestoreDestination(good.Path, good.Stamp) != "/srv/data/app.ini.restaure-20260912-140000" {
		t.Fatal(RestoreDestination(good.Path, good.Stamp))
	}
	for _, mutate := range []func(p *ResticRestoreParams){
		func(p *ResticRestoreParams) { p.Target = "../x" },
		func(p *ResticRestoreParams) { p.Snapshot = "latest" },
		func(p *ResticRestoreParams) { p.Path = "/" },
		func(p *ResticRestoreParams) { p.Path = "" },
		func(p *ResticRestoreParams) { p.Path = "srv/a" },
		func(p *ResticRestoreParams) { p.Path = "/srv/../etc/shadow" },
		func(p *ResticRestoreParams) { p.Path = "/srv/a/" },
		func(p *ResticRestoreParams) { p.Path = "/srv/a\x00b" },
		func(p *ResticRestoreParams) { p.Stamp = "" },
		func(p *ResticRestoreParams) { p.Stamp = "2026-09-12" },
		func(p *ResticRestoreParams) { p.Stamp = "20260912-140000/../x" },
	} {
		bad := good
		mutate(&bad)
		if bad.Validate() == nil {
			t.Errorf("%+v was accepted", bad)
		}
	}
}

// Jamais en place : pour tout horodatage que la forme admet, la destination
// est un autre chemin que l'original (un nom de plus, sous le même dossier) ;
// et aucun horodatage vide ou truqué n'est admis pour la faire coïncider.
func TestRestoreDestination_IsNeverTheOriginal(t *testing.T) {
	user := "11111111-2222-4333-8444-555555555555"
	id := strings.Repeat("a", 64)
	for _, path := range []string{"/srv/data/app.ini", "/srv/data", "/a"} {
		for _, stamp := range []string{"20260912-140000", "00000000-000000", "99991231-235959"} {
			destination := RestoreDestination(path, stamp)
			if destination == path || !strings.HasPrefix(destination, path+".restaure-") {
				t.Errorf("%s + %s -> %s", path, stamp, destination)
			}
		}
		for _, stamp := range []string{"", ".", "..", "/", "20260912-140000/", "20260912-140000\n", " 20260912-140000"} {
			params := ResticRestoreParams{Target: user, Snapshot: id, Path: path, Stamp: stamp}
			if params.Validate() == nil {
				t.Errorf("l'horodatage %q est admis pour %s", stamp, path)
			}
		}
	}
}

func serviceRestore(mode string, trial bool, parts ...RestorePart) ResticRestoreParams {
	return ResticRestoreParams{Target: "11111111-2222-4333-8444-555555555555", Mode: mode, Trial: trial, Service: "nextcloud", Parts: parts}
}

func partOf(kind, name, snapshot, path string) RestorePart {
	return RestorePart{Kind: kind, Name: name, Snapshot: snapshot, Path: path}
}

// R-E3-9 : l'ordre d'un service restaure par l'identifiant COMPLET de chaque
// instantané, jamais « latest » ; la destination vient du service, jamais
// d'un chemin de l'ordre ; en place, jamais un volume.
func TestResticRestoreParams_AServiceOrderNamesEachSnapshotAndNoFreePath(t *testing.T) {
	id := strings.Repeat("a", 64)
	folder := partOf(ResticPartFolder, "", id, "")
	database := partOf(ResticPartDatabase, "db-1", id, "/database-db-1.sql")
	volume := partOf(ResticPartVolume, "app_data", id, "/volume-app_data.tar")
	for _, good := range []ResticRestoreParams{
		serviceRestore(RestoreModeInPlace, false, folder),
		serviceRestore(RestoreModeInPlace, false, folder, database),
		serviceRestore(RestoreModeReplace, false, folder, database),
		serviceRestore(RestoreModeBeside, true, folder, volume, database),
		serviceRestore(RestoreModeBeside, true, partOf(ResticPartDatabase, "mongo-1", id, "/database-mongo-1.archive")),
	} {
		if err := good.Validate(); err != nil {
			t.Errorf("%+v : %v", good, err)
		}
	}
	external := serviceRestore(RestoreModeInPlace, false, folder)
	external.Target = ExternalRepoFor("0123456789abcdef")
	if err := external.Validate(); err != nil {
		t.Errorf("a destination externe : %v", err)
	}
	for name, bad := range map[string]ResticRestoreParams{
		"latest":                    serviceRestore(RestoreModeInPlace, false, partOf(ResticPartFolder, "", "latest", "")),
		"short snapshot":            serviceRestore(RestoreModeInPlace, false, partOf(ResticPartFolder, "", "abcdef", "")),
		"in place on a volume":      serviceRestore(RestoreModeInPlace, false, folder, volume),
		"replace on a volume":       serviceRestore(RestoreModeReplace, false, folder, volume),
		"replace and trial":         serviceRestore(RestoreModeReplace, true, folder),
		"a path for the folder":     serviceRestore(RestoreModeInPlace, false, partOf(ResticPartFolder, "", id, "/etc")),
		"a free path as export":     serviceRestore(RestoreModeInPlace, false, folder, partOf(ResticPartDatabase, "db-1", id, "/etc/shadow")),
		"an export of another name": serviceRestore(RestoreModeInPlace, false, folder, partOf(ResticPartDatabase, "db-1", id, "/database-db-2.sql")),
		"the same part twice":       serviceRestore(RestoreModeInPlace, false, folder, folder),
		"no part":                   serviceRestore(RestoreModeInPlace, false),
		"in place and trial":        serviceRestore(RestoreModeInPlace, true, folder),
		"beside without trial":      serviceRestore(RestoreModeBeside, false, folder),
		"no mode":                   serviceRestore("", false, folder),
		"an unknown mode":           serviceRestore("overwrite", false, folder),
		"a service with a slash":    {Target: external.Target, Mode: RestoreModeInPlace, Service: "../etc", Parts: []RestorePart{folder}},
		"a path with the service":   {Target: external.Target, Mode: RestoreModeInPlace, Service: "nextcloud", Path: "/etc", Parts: []RestorePart{folder}},
	} {
		if bad.Validate() == nil {
			t.Errorf("%s was accepted: %+v", name, bad)
		}
	}
	// L'ordre classique ne porte ni mode d'écrasement ni essai : « en place »
	// ne s'ouvre pas sur un chemin libre.
	classic := ResticRestoreParams{Target: "11111111-2222-4333-8444-555555555555", Snapshot: id, Path: "/srv/a", Stamp: "20260912-140000"}
	for _, mutate := range []func(*ResticRestoreParams){
		func(p *ResticRestoreParams) { p.Mode = RestoreModeInPlace },
		func(p *ResticRestoreParams) { p.Trial = true },
		func(p *ResticRestoreParams) { p.Mode = "overwrite" },
	} {
		bad := classic
		mutate(&bad)
		if bad.Validate() == nil {
			t.Errorf("a free path restores in place or on trial: %+v", bad)
		}
	}
}

// Un rapport de partie ne dit un instantané que de la forme d'un identifiant.
func TestResticPartReport_SnapshotIDIsAFullIdentifierOrNothing(t *testing.T) {
	part := ResticPartReport{Kind: ResticPartFolder, State: ResticPartOK}
	if part.Validate() != nil {
		t.Fatal("a part without a snapshot (a pass from before the field) is valid")
	}
	part.SnapshotID = strings.Repeat("b", 64)
	if part.Validate() != nil {
		t.Fatal("a full identifier is valid")
	}
	for _, bad := range []string{"latest", strings.Repeat("b", 63), strings.Repeat("B", 64), strings.Repeat("b", 64) + "\n"} {
		part.SnapshotID = bad
		if part.Validate() == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}
