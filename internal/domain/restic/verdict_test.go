package restic

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/kit/refusal"
)

// Le jugement des deux essais de « Tester » (R-E3-14, R-E3-15) et ce qu'il
// fait de la destination. Le jugement est UNE fonction pure (judgeVerdict) :
// l'agent rapporte des faits, le serveur les juge, l'écran affiche.
//
// Les faits d'un essai sont une raison fermée par source :
//   objet témoin (une source, ses propres identifiants) :
//     version_protected  l'effacement de la version relue a été REFUSÉ (403)
//     version_deletable  l'effacement de la version a réussi
//     versions_off       aucune version après l'effacement : seau sans versions
//     versions_unreadable les versions ne se listent pas avec ces identifiants
//     write_refused      l'écriture du témoin est refusée
//     inconclusive       réseau, 5xx, délai : rien ne se conclut
//   préfixe voisin (une source liste le préfixe d'une AUTRE source) :
//     refused            accès refusé (403)
//     listed             la liste répond
//     inconclusive       réseau, 5xx, délai

func yes() *bool { return new(true) }
func no() *bool  { return new(false) }

// judge joue judgeVerdict et dit l'échec du test par sa clé.
func judge(t *testing.T, witnesses, neighbours map[string]string) (Verdict, string) {
	t.Helper()
	verdict, err := judgeVerdict(DestinationKindS3, witnesses, neighbours)
	if err != nil {
		key, _ := refusal.KeyOf(err)
		return verdict, key
	}
	return verdict, ""
}

// R-E3-15 : « verrouillé » = chaque source se voit REFUSER l'effacement d'une
// version. Une seule source qui la lève, ou dont l'essai ne conclut pas, fait
// « non verrouillé » avec ce qui a manqué ; jamais « verrouillé » par défaut.
func TestR_E3_15_LockedOnlyWhenEverySourceIsRefusedTheVersionDeletion(t *testing.T) {
	for name, tested := range map[string]struct {
		witnesses map[string]string
		locked    bool
		reason    string
	}{
		"une source, version protégée":     {map[string]string{"A": "version_protected"}, true, ""},
		"deux sources, toutes protégées":   {map[string]string{"A": "version_protected", "B": "version_protected"}, true, ""},
		"une version effaçable":            {map[string]string{"A": "version_deletable"}, false, "version_deletable"},
		"une seule des deux l'efface":      {map[string]string{"A": "version_protected", "B": "version_deletable"}, false, "version_deletable"},
		"seau sans versions":               {map[string]string{"A": "versions_off"}, false, "versions_off"},
		"versions illisibles":              {map[string]string{"A": "versions_unreadable"}, false, "versions_unreadable"},
		"un essai qui ne conclut pas":      {map[string]string{"A": "inconclusive"}, false, "inconclusive"},
		"protégée, l'autre ne conclut pas": {map[string]string{"A": "version_protected", "B": "inconclusive"}, false, "inconclusive"},
		"protégée, l'autre sans issue":     {map[string]string{"A": "version_protected", "B": ""}, false, "inconclusive"},
	} {
		t.Run(name, func(t *testing.T) {
			verdict, _ := judge(t, tested.witnesses, nil)
			if verdict.Locked == nil || *verdict.Locked != tested.locked {
				t.Fatalf("locked = %v, il faut %v", verdict.Locked, tested.locked)
			}
			if verdict.UnlockedReason != tested.reason {
				t.Errorf("raison %q, il faut %q", verdict.UnlockedReason, tested.reason)
			}
		})
	}
}

// R-E3-15 : l'écriture refusée du témoin n'est pas un verdict de verrou : le
// test échoue (les identifiants ne servent à rien), `locked` reste non vérifié.
func TestR_E3_15_AWitnessThatCannotBeWrittenIsAFailedTestNotAVerdict(t *testing.T) {
	verdict, failed := judge(t, map[string]string{"A": "write_refused", "B": "version_protected"}, nil)
	if verdict.Locked != nil {
		t.Errorf("locked = %v : un témoin non écrit ne dit rien du verrou", *verdict.Locked)
	}
	if failed != "restic.destination_write_refused" {
		t.Errorf("le test n'est pas dit échoué par sa clé : %q", failed)
	}
}

// R-E3-14 : `scoped = 1` seulement si CHAQUE source s'est vu refuser le
// préfixe d'une autre ; une liste qui répond fait `single_machine = 1` ; un
// essai qui ne conclut pas, ou une seule source (pas de voisin à essayer), ne
// fait ni l'un ni l'autre : « non vérifié », jamais « borné » par défaut.
func TestR_E3_14_ScopedOnlyWhenEveryNeighbourListingIsRefused(t *testing.T) {
	protected := map[string]string{"A": "version_protected", "B": "version_protected"}
	for name, tested := range map[string]struct {
		neighbours map[string]string
		scoped     *bool
		single     *bool
	}{
		"deux refus":                       {map[string]string{"A": "refused", "B": "refused"}, yes(), no()},
		"A liste le préfixe de B":          {map[string]string{"A": "listed", "B": "refused"}, no(), yes()},
		"B liste le préfixe de A":          {map[string]string{"A": "refused", "B": "listed"}, no(), yes()},
		"les deux listent":                 {map[string]string{"A": "listed", "B": "listed"}, no(), yes()},
		"un refus, un essai inconclusif":   {map[string]string{"A": "refused", "B": "inconclusive"}, nil, nil},
		"une liste, un essai inconclusif":  {map[string]string{"A": "listed", "B": "inconclusive"}, no(), yes()},
		"aucun voisin essayé (une source)": {map[string]string{}, nil, nil},
	} {
		t.Run(name, func(t *testing.T) {
			verdict, _ := judge(t, protected, tested.neighbours)
			if !sameFlag(verdict.Scoped, tested.scoped) || !sameFlag(verdict.SingleMachine, tested.single) {
				t.Errorf("scoped = %v, single_machine = %v ; il faut %v et %v", verdict.Scoped, verdict.SingleMachine, tested.scoped, tested.single)
			}
		})
	}
}

func sameFlag(got, want *bool) bool {
	if got == nil || want == nil {
		return got == want
	}
	return *got == *want
}

// R-E3-14, R-E3-15 : les deux essais sont indépendants. Une destination peut
// être verrouillée sans être bornée (versions et rétention, mais un
// identifiant pour tout le seau) et inversement ; l'un ne déduit pas l'autre.
func TestR_E3_14_LockedAndScopedAreIndependentVerdicts(t *testing.T) {
	verdict, _ := judge(t,
		map[string]string{"A": "version_protected", "B": "version_protected"},
		map[string]string{"A": "listed", "B": "listed"})
	if verdict.Locked == nil || !*verdict.Locked || verdict.SingleMachine == nil || !*verdict.SingleMachine {
		t.Errorf("verrouillée mais non bornée : %+v", verdict)
	}
	verdict, _ = judge(t,
		map[string]string{"A": "versions_off", "B": "versions_off"},
		map[string]string{"A": "refused", "B": "refused"})
	if verdict.Locked == nil || *verdict.Locked || verdict.Scoped == nil || !*verdict.Scoped {
		t.Errorf("bornée mais non verrouillée : %+v", verdict)
	}
}

// R-SAUV-8, R-E3-12 (ARB-67) : la vue rend le verdict tel quel, nil pour
// « non vérifié » ; l'écran montre la bande dès que locked n'est pas vrai,
// avec un texte pour « non » et un pour « non vérifié ». Une destination sans
// verdict ne se montre jamais verrouillée.
func TestR_SAUV_8_TheViewCarriesTheVerdictAndNeverInventsALock(t *testing.T) {
	for name, verdict := range map[string]Verdict{
		"jamais testée":   {},
		"verrouillée":     {Locked: yes()},
		"non verrouillée": {Locked: no(), UnlockedReason: "versions_off"},
	} {
		t.Run(name, func(t *testing.T) {
			views := destinationsOf(overviewInputs{destinations: []Destination{{ID: "d1", Verdict: verdict}}}, time.Now())
			got := views[0].Verdict
			if !sameFlag(got.Locked, verdict.Locked) || got.UnlockedReason != verdict.UnlockedReason {
				t.Errorf("verdict vu %+v, établi %+v", got, verdict)
			}
		})
	}
}

// R-SAUV-9 (ARB-67) : la porte d'une destination. Jugée n'ouvrir qu'une
// machine, elle sert sa seule source ; avec deux ou plus, elle est fermée, et
// une seconde ne s'ajoute pas. Bornée, ou jamais testée, elle reste ouverte :
// le refus ne vient que d'un verdict, pas d'une présomption.
func TestR_SAUV_9_ASingleMachineDestinationClosesFromTwoSources(t *testing.T) {
	single := Destination{Verdict: Verdict{Scoped: no(), SingleMachine: yes()}}
	if err := single.JudgeSources(1); err != nil {
		t.Errorf("une seule source : %v", err)
	}
	for _, sources := range []int{2, 3} {
		err := single.JudgeSources(sources)
		if !errors.Is(err, ErrDestinationSingleMachine) {
			t.Errorf("%d sources : %v, il faut ErrDestinationSingleMachine", sources, err)
		}
		if key, _ := refusal.KeyOf(err); key != "restic.destination_single_machine" {
			t.Errorf("clé de refus %q", key)
		}
	}
	for name, open := range map[string]Destination{"bornée": {Verdict: Verdict{Scoped: yes(), SingleMachine: no()}}, "jamais testée": {}} {
		if err := open.JudgeSources(3); err != nil {
			t.Errorf("%s : %v", name, err)
		}
	}
	views := destinationsOf(overviewInputs{
		destinations: []Destination{single},
		externals:    map[repoKey]ExternalSource{{source: "a"}: {MachineID: "a"}, {source: "b"}: {MachineID: "b"}},
	}, time.Now())
	if !views[0].Closed {
		t.Error("la vue ne dit pas fermée une destination single_machine à deux sources")
	}
}

// R-E3-14 : une paire par machine. Deux sources à la même clé d'accès sont
// refusées à la saisie, avant qu'un identifiant ne parte vers un agent ; une
// source ajoutée sans ses identifiants est refusée à la forme, avant toute
// lecture de la base.
func TestR_E3_14_EachSourceHasItsOwnCredentials(t *testing.T) {
	definition := DestinationDefinition{
		Name: "coffre", Endpoint: "https://s3.example.org", Bucket: "kagu-bucket", Region: "eu-west-1", Prefix: "kagu",
		Sources: []SourceCredentials{
			{MachineID: "a", AccessKey: "AKIASHARED0T0907", SecretKey: "secret-a-0t0907"},
			{MachineID: "b", AccessKey: "AKIASHARED0T0907", SecretKey: "secret-b-0t0907"},
		},
	}
	if err := definition.Validate(); !errors.Is(err, ErrDestinationSameCredential) {
		t.Errorf("deux machines, la même clé d'accès : %v, il faut ErrDestinationSameCredential", err)
	}
	definition.Sources[1].AccessKey = "AKIAOTHER0T0907"
	if err := definition.Validate(); err != nil {
		t.Errorf("deux paires distinctes : %v", err)
	}
	destination := Destination{ID: "0123456789abcdef", Kind: DestinationKindS3}
	if err := (&Service{store: destinationOnly{destination: destination}}).AddSource(context.Background(), destination.ID, SourceCredentials{MachineID: "c"}); !errors.Is(err, ErrDestinationCredential) {
		t.Errorf("une source ajoutée sans identifiants : %v, il faut ErrDestinationCredential", err)
	}
	destination.Kind = DestinationKindSFTP
	if err := (&Service{store: destinationOnly{destination: destination}}).AddSource(context.Background(), destination.ID, SourceCredentials{MachineID: "c", AccessKey: "compte-c", SecretKey: "secret-key-1234"}); !errors.Is(err, ErrDestinationSFTPAccount) {
		t.Errorf("une source SFTP avec une clé secrète : %v, il faut ErrDestinationSFTPAccount", err)
	}
}

// destinationOnly ne sait que rendre une destination : la forme d'une source
// ajoutée se juge sur sa sorte, avant toute autre lecture de la base.
type destinationOnly struct {
	Store
	destination Destination
}

func (s destinationOnly) GetExternalDestination(context.Context, string) (Destination, error) {
	return s.destination, nil
}

// R-E3-14 (ARB-67) : chaque source essaie le dépôt de chacune des autres,
// jamais le sien : avec trois machines, deux dépôts chacune (un anneau n'en
// donnerait qu'un, et un motif trop large sur le troisième passerait).
func TestR_E3_14_EachSourceTriesEveryOtherRepository(t *testing.T) {
	sources := []ExternalSource{{MachineID: "a", RepoPath: "kagu/a"}, {MachineID: "b", RepoPath: "kagu/b"}, {MachineID: "c", RepoPath: "kagu/c"}}
	for machine, want := range map[string]string{"a": "kagu/b kagu/c", "b": "kagu/a kagu/c", "c": "kagu/a kagu/b"} {
		if got := strings.Join(neighbourPathsOf(sources, machine), " "); got != want {
			t.Errorf("%s essaie %q, il faut %q", machine, got, want)
		}
	}
}

// R-E3-14, « Stockage verrouillé » : une destination SFTP n'est jamais
// verrouillée, quoi que les issues disent. Elle porte sa raison, que la bande
// orange dit ; le bornage se juge comme chez S3, par le voisin.
func TestR_E3_14_AnSFTPDestinationIsNeverLocked(t *testing.T) {
	for name, tested := range map[string]struct {
		witnesses  map[string]string
		neighbours map[string]string
		scoped     *bool
	}{
		"sans essai":                   {nil, nil, nil},
		"un témoin qui dirait protégé": {map[string]string{"A": "version_protected"}, nil, nil},
		"deux voisins refusés":         {nil, map[string]string{"A": "refused", "B": "refused"}, yes()},
		"un voisin qui répond":         {nil, map[string]string{"A": "listed", "B": "refused"}, no()},
		"un voisin qui ne conclut pas": {nil, map[string]string{"A": "inconclusive", "B": "refused"}, nil},
		"tout protégé, tout refusé":    {map[string]string{"A": "version_protected", "B": "version_protected"}, map[string]string{"A": "refused", "B": "refused"}, yes()},
	} {
		verdict, err := judgeVerdict(DestinationKindSFTP, tested.witnesses, tested.neighbours)
		if err != nil {
			t.Errorf("%s : %v", name, err)
			continue
		}
		if verdict.Locked == nil || *verdict.Locked || verdict.UnlockedReason != UnlockedSFTP {
			t.Errorf("%s : verrouillée %v (%q), une destination SFTP ne l'est jamais", name, verdict.Locked, verdict.UnlockedReason)
		}
		if (verdict.Scoped == nil) != (tested.scoped == nil) || (tested.scoped != nil && *verdict.Scoped != *tested.scoped) {
			t.Errorf("%s : scoped %v, attendu %v", name, verdict.Scoped, tested.scoped)
		}
	}
}
