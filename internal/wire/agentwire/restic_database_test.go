package agentwire

import "testing"

// R-SAUV-2 : la sauvegarde du dossier des archives de la base ne porte rien
// que le serveur puisse diriger : ni dossier, ni volume, ni base, ni invité.
// Le dossier est celui de l'agent (brand.AgentDatabaseBackupsDir), jamais un
// paramètre : un serveur compromis ne fait pas sauvegarder /etc par cet ordre.
func TestR_SAUV_2_TheDatabaseScopeCarriesNoPathNorPart(t *testing.T) {
	external := ExternalRepoFor("0123456789abcdef")
	for name, tested := range map[string]struct {
		params  ResticBackupParams
		isValid bool
	}{
		"le dépôt externe, rien d'autre": {ResticBackupParams{Target: external, Scope: ResticScopeDatabase}, true},
		"un dossier de service":          {ResticBackupParams{Target: external, Scope: ResticScopeDatabase, Service: "ghost"}, false},
		"un chemin remonté":              {ResticBackupParams{Target: external, Scope: ResticScopeDatabase, Service: "../../etc"}, false},
		"un volume":                      {ResticBackupParams{Target: external, Scope: ResticScopeDatabase, Volumes: []string{"data"}}, false},
		"une base":                       {ResticBackupParams{Target: external, Scope: ResticScopeDatabase, Databases: []string{"db"}}, false},
		"un invité":                      {ResticBackupParams{Target: external, Scope: ResticScopeDatabase, VMID: 100, GuestType: "qemu"}, false},
		"le relais forcé":                {ResticBackupParams{Target: external, Scope: ResticScopeDatabase, ForceRelay: true}, false},
		"sans dépôt":                     {ResticBackupParams{Scope: ResticScopeDatabase}, false},
	} {
		if got := tested.params.Validate() == nil; got != tested.isValid {
			t.Errorf("%s : valide = %v, il faut %v", name, got, tested.isValid)
		}
	}
}

// R-SAUV-2 : la base ne part que vers la destination externe : une cible
// (rest-server d'une machine) n'a pas à recevoir ce dossier.
func TestR_SAUV_2_TheDatabaseScopeGoesToAnExternalDestinationOnly(t *testing.T) {
	user, err := ResticUserFor("11111111-2222-4333-8444-555555555555")
	if err != nil {
		t.Fatal(err)
	}
	// Un service, lui, part bien vers une cible : la comparaison tient.
	if err := (ResticBackupParams{Target: user, Scope: ResticScopeService, Service: "ghost"}).Validate(); err != nil {
		t.Fatalf("garde du test : un service vers une cible est valide : %v", err)
	}
	if (ResticBackupParams{Target: user, Scope: ResticScopeDatabase}).Validate() == nil {
		t.Error("la portée database vise une cible rest-server : seul « external:<id> » est admis")
	}
}

// Les portées d'aujourd'hui restent seules à porter un dossier de service :
// ajouter « database » ne les ouvre pas à ce que la nouvelle ne prend pas.
func TestR_SAUV_2_TheOtherScopesAreUnchanged(t *testing.T) {
	external := ExternalRepoFor("0123456789abcdef")
	if err := (ResticBackupParams{Target: external, Scope: ResticScopeService, Service: "ghost"}).Validate(); err != nil {
		t.Errorf("la portée service d'une destination externe : %v", err)
	}
	if err := (ResticBackupParams{Target: external, Scope: "databases"}).Validate(); err == nil {
		t.Error("une portée inconnue est admise")
	}
}
