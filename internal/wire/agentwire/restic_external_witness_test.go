package agentwire

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
)

// Ce que le fil dit des deux essais de « Tester » (T09-07).
//
// Piège (la raison d'être de ces tests) : l'essai du témoin se fait avec les
// identifiants d'UNE SOURCE, jamais avec ceux d'administration du seau. Le
// serveur n'a donc aucun moyen de donner à l'agent d'autres clés que celles
// que sa mise à disposition lui a laissées : ces deux ordres ne portent AUCUN
// secret, et l'agent relit les siens dans son état 0600.
const (
	witnessParams   = `{"destination_id":"0123456789abcdef"}`
	neighbourParams = `{"destination_id":"0123456789abcdef","neighbour_paths":["kagu/vps-2-1a2b3c4d"]}`
)

func witnessKinds() map[Kind]string {
	return map[Kind]string{KindResticExternalWitness: witnessParams, KindResticExternalNeighbour: neighbourParams}
}

// R-E3-15, R-E3-14 : les deux ordres sont au registre, au droit
// restic.database (le droit étroit du dépôt de la source ; restic.produce le couvre), annoncés une fois (R-B2-8).
func TestR_E3_15_WitnessOrdersAreRegisteredAtTheRepositoryRight(t *testing.T) {
	for kind, params := range witnessKinds() {
		spec, known := SpecOf(kind)
		if !known {
			t.Errorf("%s n'est pas au registre des genres", kind)
			continue
		}
		if spec.Right != agentpolicy.CapabilityResticDatabase {
			t.Errorf("%s : droit %q, il faut %q", kind, spec.Right, agentpolicy.CapabilityResticDatabase)
		}
		if spec.Revision < 1 {
			t.Errorf("%s : révision %d", kind, spec.Revision)
		}
		if _, err := Decode(kind, json.RawMessage(params)); err != nil {
			t.Errorf("%s : les paramètres ne se lisent pas : %v", kind, err)
		}
	}
	announced := AnnouncedKinds()
	for kind := range witnessKinds() {
		if _, found := announced[string(kind)]; !found {
			t.Errorf("%s n'est pas annoncé par l'agent", kind)
		}
	}
}

// R-E3-15, piège : l'ordre ne porte AUCUN secret. Un secret présent est
// refusé à la lecture ; le genre ne déclare pas de champ secret ; aucun champ
// de paramètres ne nomme une clé ; le journal local de l'agent ne retient
// aucun nom d'objet ni de clé.
func TestR_E3_15_WitnessOrdersCarryNoCredentialAndAdminKeysHaveNoWayIn(t *testing.T) {
	for kind, params := range witnessKinds() {
		spec, known := SpecOf(kind)
		if !known {
			t.Errorf("%s n'est pas au registre des genres", kind)
			continue
		}
		if spec.CarriesSecret() {
			t.Errorf("%s déclare un champ secret : l'essai pourrait recevoir d'autres identifiants que ceux de la source", kind)
		}
		smuggled := json.RawMessage(`{"access_key":"AKIAADMIN0T0907ADMIN","secret_key":"admin-secret-0t0907-admin"}`)
		if _, err := DecodeSecret(kind, smuggled); err == nil {
			t.Errorf("%s accepte un secret : des identifiants d'administration entreraient par là", kind)
		}
		order, err := Decode(kind, json.RawMessage(params))
		if err != nil {
			continue
		}
		for _, name := range jsonNamesOf(reflect.TypeOf(order.Params)) {
			for _, banned := range bannedInParams {
				if strings.Contains(strings.ToLower(name), banned) {
					t.Errorf("%s : le champ de paramètres %q est un secret", kind, name)
				}
			}
		}
		withKey := strings.Replace(params, `"destination_id"`, `"access_key":"AKIAADMIN0T0907ADMIN","destination_id"`, 1)
		if _, err := Decode(kind, json.RawMessage(withKey)); err == nil {
			t.Errorf("%s : des paramètres portant access_key se lisent", kind)
		}
	}
}

// R-E3-14 : le préfixe voisin est un chemin de dépôt calculé par le serveur,
// jamais une adresse libre : « .. », un chemin absolu, un seau ou un autre
// point d'accès sont refusés à la lecture, avant que l'agent n'ouvre une
// connexion.
func TestR_E3_14_TheNeighbourPathIsARepositoryPathAndNothingElse(t *testing.T) {
	if _, known := SpecOf(KindResticExternalNeighbour); !known {
		t.Fatalf("%s n'est pas au registre des genres", KindResticExternalNeighbour)
	}
	for name, path := range map[string]string{
		"remontée":         "kagu/../autre",
		"chemin absolu":    "/kagu/vps-2-1a2b3c4d",
		"vide":             "",
		"une URL":          "https://evil.example/kagu",
		"un espace":        "kagu/vps 2",
		"majuscules":       "Kagu/VPS",
		"trop de segments": "a/b/c/d/e",
	} {
		raw := strings.Replace(neighbourParams, "kagu/vps-2-1a2b3c4d", path, 1)
		order, err := Decode(KindResticExternalNeighbour, json.RawMessage(raw))
		if err != nil {
			continue
		}
		validator, ok := order.Params.(interface{ Validate() error })
		if !ok || validator.Validate() == nil {
			t.Errorf("%s : le chemin voisin %q passe la lecture et la validation", name, path)
		}
	}
	for name, paths := range map[string][]string{
		"aucun dépôt":        {},
		"deux fois le même":  {"kagu/nas-1a2b3c4d", "kagu/nas-1a2b3c4d"},
		"un bon, un mauvais": {"kagu/nas-1a2b3c4d", "../kagu"},
	} {
		if (ResticExternalNeighbourParams{DestinationID: "0123456789abcdef", NeighbourPaths: paths}).Validate() == nil {
			t.Errorf("%s : la liste %q passe la validation", name, paths)
		}
	}
}

// R-E3-14, R-SAUV-9 : un ordre « voisin » vers son PROPRE dépôt n'essaie rien
// de ce qu'il dit essayer ; l'agent le refuse, le serveur ne l'envoie pas.
// Le test vérifie la forme : la validation ne rend pas de chemin voisin égal
// au dépôt de la source (qui n'est pas dans l'ordre : c'est l'agent qui le
// compare, voir le test de l'agent). Ici, seulement que le chemin voisin
// respecte la forme d'un chemin de dépôt (IsExternalRepoPath).
func TestR_E3_14_AValidNeighbourPathHasTheFormOfARepositoryPath(t *testing.T) {
	order, err := Decode(KindResticExternalNeighbour, json.RawMessage(neighbourParams))
	if err != nil {
		t.Fatal(err)
	}
	if validator, ok := order.Params.(interface{ Validate() error }); !ok || validator.Validate() != nil {
		t.Error("le chemin voisin proposé est refusé")
	}
	if !IsExternalRepoPath("kagu/vps-2-1a2b3c4d") {
		t.Error("IsExternalRepoPath ne reconnaît plus un chemin de dépôt")
	}
}

// R-E3-15 : le rapport de l'agent est FERMÉ. Une issue venue d'une liste
// connue, des comptes, jamais le texte d'une réponse du fournisseur (non
// fiable : kit/untrusted) ni un nom d'objet. Une issue hors liste est refusée
// à la lecture ; toutes celles de la liste passent.
func TestR_E3_15_TheWitnessReportIsAClosedVocabulary(t *testing.T) {
	for _, outcome := range []string{"version_protected", "version_deletable", "versions_off", "versions_unreadable", "write_refused", "inconclusive"} {
		if err := validateWitnessOutcome(t, outcome); err != nil {
			t.Errorf("l'issue %q du témoin est refusée : %v", outcome, err)
		}
	}
	for _, outcome := range []string{"", "locked", "AccessDenied: Object is WORM protected", "version_protected\n", strings.Repeat("a", 300)} {
		if err := validateWitnessOutcome(t, outcome); err == nil {
			t.Errorf("l'issue %q est admise : un texte libre du fournisseur entrerait dans le rapport", outcome)
		}
	}
}

// R-E3-14 : même chose pour le voisin.
func TestR_E3_14_TheNeighbourReportIsAClosedVocabulary(t *testing.T) {
	for _, outcome := range []string{"refused", "listed", "inconclusive"} {
		if err := validateNeighbourOutcome(t, outcome); err != nil {
			t.Errorf("l'issue %q du voisin est refusée : %v", outcome, err)
		}
	}
	for _, outcome := range []string{"", "scoped", "single_machine", "403 Forbidden", strings.Repeat("a", 300)} {
		if err := validateNeighbourOutcome(t, outcome); err == nil {
			t.Errorf("l'issue %q est admise", outcome)
		}
	}
}

func validateWitnessOutcome(t *testing.T, outcome string) error {
	t.Helper()
	return ExternalWitnessReport{Outcome: outcome}.Validate()
}

func validateNeighbourOutcome(t *testing.T, outcome string) error {
	t.Helper()
	return ExternalNeighbourReport{Outcome: outcome}.Validate()
}
