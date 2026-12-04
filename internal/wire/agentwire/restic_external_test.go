package agentwire

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"log/slog"
	"reflect"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
)

// Ce que le fil dit de la destination S3 : les ordres se lisent par leur nom
// de genre et des octets JSON ; l'ordre des clés est celui des champs du type
// (lecture stricte, R-A1-3).
const (
	kindExternalProvision Kind = "restic.external.provision"

	// Faux secrets : cherchés en clair dans tout ce que le type rend de lui.
	externalWitnessAccess   = "AKIAWITNESS0T0906ACCESS"              // gitleaks:allow -- faux secret de test
	externalWitnessSecret   = "secret-key-witness-77d2b3f01a9c4e55"  // gitleaks:allow -- faux secret de test
	externalWitnessPassword = "repo-password-witness-a41b8c0d92e7f3" // gitleaks:allow -- faux secret de test

	externalProvisionParams = `{"destination_id":"0123456789abcdef","kind":"s3","endpoint":"https://s3.example.org","bucket":"kagu-bucket","region":"eu-west-1","repo_path":"kagu/vps-1-0a1b2c3d"}`
	externalProvisionSecret = `{"access_key":"` + externalWitnessAccess + `","secret_key":"` + externalWitnessSecret + `","repo_password":"` + externalWitnessPassword + `"}`

	// restic.retain et restic.verify vers un dépôt externe : le champ `repo`
	// remplace `user`, laissé vide.
	externalRetainParams = `{"user":"","keep_last":3,"keep_daily":7,"keep_weekly":4,"keep_monthly":6,"keep_yearly":0,"repo":"external:0123456789abcdef"}`
	externalVerifyParams = `{"user":"","repo":"external:0123456789abcdef"}`
)

// bannedInParams : un mot qui ne figure dans aucun champ de paramètres, ni
// dans la liste du journal d'un genre « externe » : un secret n'y a pas sa
// place (R-E3-5).
var bannedInParams = []string{"access", "secret", "password", "passphrase", "recovery", "token", "credential"}

// R-E3-5 : l'ordre de mise à disposition est au registre, au droit
// restic.database (ARB-69 : restic.produce le couvre), et porte un champ secret.
func TestR_E3_5_ExternalProvisionIsRegisteredAtTheDatabaseRight(t *testing.T) {
	spec, known := SpecOf(kindExternalProvision)
	if !known {
		t.Fatalf("%s n'est pas au registre des genres", kindExternalProvision)
	}
	if spec.Right != agentpolicy.CapabilityResticDatabase {
		t.Errorf("droit %q, il faut %q", spec.Right, agentpolicy.CapabilityResticDatabase)
	}
	if spec.Revision < 1 {
		t.Errorf("révision %d : un genre nouveau naît à 1 au moins", spec.Revision)
	}
	if _, err := DecodeSecret(kindExternalProvision, json.RawMessage(externalProvisionSecret)); err != nil {
		t.Errorf("le secret (identifiants et mot de passe du dépôt) ne se lit pas : %v", err)
	}
}

// R-E3-5, piège 1 : les identifiants ne sont ni un champ des paramètres ni
// une ligne du journal local de l'agent.
func TestR_E3_5_ExternalProvisionParamsAndJournalHoldNoCredential(t *testing.T) {
	spec, known := SpecOf(kindExternalProvision)
	if !known {
		t.Fatalf("%s n'est pas au registre des genres", kindExternalProvision)
	}
	for _, field := range spec.Journal {
		for _, banned := range bannedInParams {
			if strings.Contains(strings.ToLower(field), banned) {
				t.Errorf("le journal retient le champ %q : un secret entre dans les journaux de l'agent", field)
			}
		}
	}
	order, err := Decode(kindExternalProvision, json.RawMessage(externalProvisionParams))
	if err != nil {
		t.Fatalf("les paramètres proposés ne se lisent pas (adapter la forme proposée, voir le PREP) : %v", err)
	}
	for _, name := range jsonNamesOf(reflect.TypeOf(order.Params)) {
		for _, banned := range bannedInParams {
			if strings.Contains(strings.ToLower(name), banned) {
				t.Errorf("le champ de paramètres %q est un secret : il va dans le secret de l'ordre, jamais dans ses paramètres", name)
			}
		}
	}
	// Des paramètres qui portent un identifiant sont refusés à la lecture.
	smuggled := strings.Replace(externalProvisionParams, `"repo_path":"kagu/vps-1-0a1b2c3d"`, `"repo_path":"kagu/vps-1-0a1b2c3d","access_key":"`+externalWitnessAccess+`"`, 1)
	if _, err := Decode(kindExternalProvision, json.RawMessage(smuggled)); err == nil {
		t.Error("des paramètres portant access_key se lisent : un identifiant passerait dans l'audit")
	}
}

func jsonNamesOf(kind reflect.Type) []string {
	for kind.Kind() == reflect.Pointer {
		kind = kind.Elem()
	}
	names := []string{}
	if kind.Kind() != reflect.Struct {
		return names
	}
	for i := range kind.NumField() {
		name, _, _ := strings.Cut(kind.Field(i).Tag.Get("json"), ",")
		if name == "" {
			name = kind.Field(i).Name
		}
		names = append(names, name)
	}
	return names
}

// R-E3-5 : le type du secret ne se laisse pas écrire par un journal ou un
// fmt (String, GoString, LogValue), comme ResticRetainSecret.
func TestR_E3_5_ExternalProvisionSecretIsRedactedWhenPrinted(t *testing.T) {
	secret, err := DecodeSecret(kindExternalProvision, json.RawMessage(externalProvisionSecret))
	if err != nil || secret == nil {
		t.Fatalf("secret illisible : %v", err)
	}
	var logged strings.Builder
	logger := slog.New(slog.NewJSONHandler(&logged, nil))
	logger.LogAttrs(context.Background(), slog.LevelInfo, "order", slog.Any("secret", secret))
	rendered := []string{
		fmt.Sprint(secret), fmt.Sprintf("%v", secret), fmt.Sprintf("%+v", secret), fmt.Sprintf("%#v", secret),
		fmt.Sprintf("%s", secret), logged.String(),
	}
	for _, text := range rendered {
		for _, witness := range []string{externalWitnessAccess, externalWitnessSecret, externalWitnessPassword} {
			if strings.Contains(text, witness) {
				t.Errorf("le secret imprimé rend %q : %s", witness, text)
			}
		}
	}
}

// R-E3-5 : un secret mal formé (champ manquant, champ inconnu) est refusé à
// la lecture ; l'agent ne lance rien avec la moitié d'un identifiant.
func TestR_E3_5_ExternalProvisionSecretIsReadStrictly(t *testing.T) {
	if _, known := SpecOf(kindExternalProvision); !known {
		t.Fatalf("%s n'est pas au registre des genres", kindExternalProvision)
	}
	for name, secret := range map[string]string{
		"un champ manquant": `{"access_key":"` + externalWitnessAccess + `","secret_key":"` + externalWitnessSecret + `"}`,
		"un champ inconnu":  strings.Replace(externalProvisionSecret, `"repo_password"`, `"extra":"x","repo_password"`, 1),
		"vide":              `{}`,
	} {
		decoded, err := DecodeSecret(kindExternalProvision, json.RawMessage(secret))
		if err == nil {
			if validator, ok := decoded.(interface{ Validate() error }); !ok || validator.Validate() == nil {
				t.Errorf("%s : le secret passe la lecture et la validation", name)
			}
		}
	}
}

// Q-T09-06-2, R-E3-19 : le droit exigé par restic.retain et restic.verify
// dépend du dépôt. Le dépôt d'une source sur une cible garde son droit
// (restic.target, restic.verify) ; le dépôt externe est au droit
// restic.produce, que « Gérer » pose. Le droit se calcule sur les
// paramètres (R-A1-1) : jamais le serveur ne le décide à l'envoi.
func TestR_E3_19_ExternalRetainAndVerifyAreJudgedAtTheDatabaseRight(t *testing.T) {
	for _, tested := range []struct {
		kind     Kind
		external string
		user     string
		userHeld string
	}{
		{KindResticRetain, externalRetainParams, `{"user":"` + sampleUser(t) + `","keep_last":0,"keep_daily":7,"keep_weekly":4,"keep_monthly":6,"keep_yearly":0}`, agentpolicy.CapabilityResticTarget},
		{KindResticVerify, externalVerifyParams, `{"user":"` + sampleUser(t) + `"}`, agentpolicy.CapabilityResticVerify},
	} {
		external, err := Decode(tested.kind, json.RawMessage(tested.external))
		if err != nil {
			t.Errorf("%s : le dépôt externe ne se lit pas (forme proposée, voir le PREP) : %v", tested.kind, err)
			continue
		}
		if got := external.Right(); got != agentpolicy.CapabilityResticDatabase {
			t.Errorf("%s vers un dépôt externe exige %q, il faut %q", tested.kind, got, agentpolicy.CapabilityResticDatabase)
		}
		held, err := Decode(tested.kind, json.RawMessage(tested.user))
		if err != nil {
			t.Fatalf("%s : le dépôt d'une cible ne se lit plus : %v", tested.kind, err)
		}
		if got := held.Right(); got != tested.userHeld {
			t.Errorf("%s vers une cible exige %q, il faut garder %q", tested.kind, got, tested.userHeld)
		}
	}
}

// Piège 3 (Lucas, Q-T09-06-2) : le serveur ne fixe pas la rétention externe
// sous le plancher ; les paramètres externes sont valides ou refusés à la
// lecture, le plancher de 3 est celui de l'agent (voir le test de l'agent).
// Ici : une rétention externe tout à zéro reste refusée comme celle d'une
// cible.
func TestR_E3_6_ExternalRetainWithNothingKeptIsRefusedAtTheWire(t *testing.T) {
	order, err := Decode(KindResticRetain, json.RawMessage(externalRetainParams))
	if err != nil {
		t.Fatalf("la rétention externe ne se lit pas : %v", err)
	}
	validator, ok := order.Params.(interface{ Validate() error })
	if !ok {
		t.Fatal("les paramètres de restic.retain n'ont plus de Validate")
	}
	if err := validator.Validate(); err != nil {
		t.Fatalf("une rétention externe valable est refusée : %v", err)
	}
	empty := strings.NewReplacer(`"keep_last":3`, `"keep_last":0`, `"keep_daily":7`, `"keep_daily":0`, `"keep_weekly":4`, `"keep_weekly":0`, `"keep_monthly":6`, `"keep_monthly":0`).Replace(externalRetainParams)
	zero, err := Decode(KindResticRetain, json.RawMessage(empty))
	if err != nil {
		return // refusée à la lecture : acceptable aussi.
	}
	if zero.Params.(interface{ Validate() error }).Validate() == nil {
		t.Error("une rétention externe qui ne garde rien est valide")
	}
}

// R-E3-2 : une destination n'a pas d'utilisateur de dépôt de cible. Un ordre
// qui nomme à la fois `user` et `repo`, ou ni l'un ni l'autre, est refusé.
func TestR_E3_2_ExactlyOneOfUserAndRepoNamesTheRepository(t *testing.T) {
	if _, err := Decode(KindResticVerify, json.RawMessage(externalVerifyParams)); err != nil {
		t.Fatalf("le dépôt externe ne se lit pas (forme proposée, voir le PREP) : %v", err)
	}
	both := strings.Replace(externalVerifyParams, `"user":""`, `"user":"`+sampleUser(t)+`"`, 1)
	neither := `{"user":"","repo":""}`
	for name, params := range map[string]string{"les deux": both, "aucun": neither} {
		order, err := Decode(KindResticVerify, json.RawMessage(params))
		if err != nil {
			continue
		}
		if validator, ok := order.Params.(interface{ Validate() error }); !ok || validator.Validate() == nil {
			t.Errorf("restic.verify avec %s : accepté", name)
		}
	}
}

// sampleUser rend un nom d'utilisateur de dépôt de la forme admise.
func sampleUser(t *testing.T) string {
	t.Helper()
	user, err := ResticUserFor("m-0123456789abcdef")
	if err != nil {
		t.Skipf("ResticUserFor refuse l'identifiant d'essai : %v (adapter l'identifiant)", err)
	}
	return user
}

// Garde de lecture : le genre n'est annoncé que s'il est au registre, et le
// registre n'a pas deux fois le nom (le serveur n'envoie que ce que l'agent
// annonce, R-B2-8).
func TestR_E3_5_ExternalProvisionIsAnnouncedOnce(t *testing.T) {
	kinds := AnnouncedKinds()
	if _, ok := kinds[string(kindExternalProvision)]; !ok {
		t.Fatalf("%s n'est pas annoncé", kindExternalProvision)
	}
	count := 0
	for _, spec := range registry {
		if spec.Kind == kindExternalProvision {
			count++
		}
	}
	if count != 1 {
		t.Errorf("%s est %d fois au registre", kindExternalProvision, count)
	}
}

// R-E3-5 : l'adresse d'un stockage est jugée une fois, pour le serveur et pour
// l'agent : https, un hôte, rien d'autre ; http seulement vers la boucle
// locale. Une adresse qui porte des identifiants ou un chemin est refusée.
func TestR_E3_5_AnS3EndpointIsAnHTTPSAddressAndNothingElse(t *testing.T) {
	for _, good := range []string{"https://s3.example.org", "https://s3.example.org:9000", "https://s3.example.org/", "http://127.0.0.1:9000", "http://[::1]:9000"} {
		if _, err := ParseS3Endpoint(good); err != nil {
			t.Errorf("%q refusée : %v", good, err)
		}
	}
	for _, bad := range []string{
		"", "s3.example.org", "ftp://s3.example.org", "http://s3.example.org", "http://10.0.0.1:9000",
		"https://user:pass@s3.example.org", "https://s3.example.org/seau", "https://s3.example.org?x=1", "https://s3.example.org#frag",
		"https://s3.example.org:99999", "https://s3.example.org:port", "https://", "https://exemple espace.test",
		"https://" + strings.Repeat("a", 300) + ".test",
	} {
		if _, err := ParseS3Endpoint(bad); err == nil {
			t.Errorf("%q acceptée", bad)
		}
	}
}

// R-E3-2 : le dépôt d'une destination se nomme « external:<id> » et d'aucune
// autre façon ; un identifiant hors forme n'en est pas un.
func TestR_E3_2_AnExternalRepositoryIsNamedByItsDestinationAndNothingElse(t *testing.T) {
	if id, ok := ExternalDestinationOf(ExternalRepoFor("0123456789abcdef")); !ok || id != "0123456789abcdef" {
		t.Fatalf("aller-retour : %q %v", id, ok)
	}
	for _, bad := range []string{"", "external:", "external:../etc", "external:0123456789ABCDEF", "external:0123456789abcde", "ext:0123456789abcdef", "0123456789abcdef"} {
		if _, ok := ExternalDestinationOf(bad); ok {
			t.Errorf("%q est prise pour un dépôt externe", bad)
		}
	}
	// Un nom de dépôt externe n'est pas un utilisateur de cible : ni « : » ni
	// majuscules ne passent IsResticUser.
	if IsResticUser(ExternalRepoFor("0123456789abcdef")) {
		t.Error("un dépôt externe passe pour un utilisateur de cible")
	}
	backup := ResticBackupParams{Target: ExternalRepoFor("0123456789abcdef"), Scope: ResticScopeService, Service: "ghost"}
	if err := backup.Validate(); err != nil {
		t.Errorf("une sauvegarde vers un dépôt externe est refusée : %v", err)
	}
	backup.Target = "external:evil"
	if backup.Validate() == nil {
		t.Error("une sauvegarde vers un dépôt externe mal nommé est acceptée")
	}
}

// R-E3-19, Q-T09-06-2 : le droit d'un ordre se calcule sur ses paramètres, au
// serveur comme à l'agent (une seule fonction) ; des paramètres illisibles
// d'un genre au droit calculé n'ont aucun droit à juger : refusés, jamais
// retombés sur un droit vide.
func TestR_E3_19_TheRightOfAnOrderIsComputedOnItsParameters(t *testing.T) {
	for _, tested := range []struct {
		kind   Kind
		params string
		want   string
	}{
		{KindResticRetain, externalRetainParams, agentpolicy.CapabilityResticDatabase},
		{KindResticRetain, `{"user":"` + sampleUser(t) + `","keep_last":0,"keep_daily":7,"keep_weekly":4,"keep_monthly":6,"keep_yearly":0}`, agentpolicy.CapabilityResticTarget},
		{KindResticVerify, externalVerifyParams, agentpolicy.CapabilityResticDatabase},
		{KindResticVerify, `{"user":"` + sampleUser(t) + `"}`, agentpolicy.CapabilityResticVerify},
		{KindResticBackup, `{"target":"external:0123456789abcdef","scope":"service","service":"ghost"}`, agentpolicy.CapabilityResticProduce},
		{KindResticBackup, `{"target":"external:0123456789abcdef","scope":"database"}`, agentpolicy.CapabilityResticDatabase},
		{KindAgentPing, ``, agentpolicy.CapabilityObserve},
	} {
		got, err := RightOfParams(tested.kind, json.RawMessage(tested.params))
		if err != nil || got != tested.want {
			t.Errorf("%s %s : droit %q (%v), attendu %q", tested.kind, tested.params, got, err, tested.want)
		}
	}
	for _, kind := range []Kind{KindResticRetain, KindResticVerify, KindRightRequest} {
		for _, malformed := range []string{`pas du json`, ``, `{"user":"","repo":"","extra":1}`, `{"user":"","repo":""}`} {
			if got, err := RightOfParams(kind, json.RawMessage(malformed)); !errors.Is(err, ErrOrderMalformed) || got != "" {
				t.Errorf("%s %q : droit %q (%v), il faut un refus", kind, malformed, got, err)
			}
		}
	}
	if _, err := RightOfParams("pas.un.genre", nil); !errors.Is(err, ErrNotAnOrder) {
		t.Errorf("un genre inconnu : %v", err)
	}
}

// R-B2-8 : restic.retain et restic.verify ne sont envoyés qu'à un agent qui
// annonce leur numéro 2, restic.backup le 3 (la portée « database ») ; l'ordre
// de mise à disposition naît à 1.
func TestR_B2_8_TheWidenedResticKindsAreAnnouncedAtTheirRevision(t *testing.T) {
	kinds := AnnouncedKinds()
	for kind, want := range map[Kind]int{KindResticBackup: ResticDatabaseRevision, KindResticRetain: ResticExternalRevision, KindResticVerify: ResticExternalRevision} {
		if got := kinds[string(kind)]; got != want {
			t.Errorf("%s annoncé au numéro %d, il faut %d", kind, got, want)
		}
	}
	if got := kinds[string(kindExternalProvision)]; got != ResticExternalSFTPRevision {
		t.Errorf("%s annoncé au numéro %d, il faut %d (la sorte sftp)", kindExternalProvision, got, ResticExternalSFTPRevision)
	}
}

// R-B2-8 : un agent du numéro 1 ne reçoit pas d'ordre SFTP (le serveur le dit
// avant l'envoi), mais reste servi pour S3 : seule la sorte sftp est nouvelle.
func TestR_B2_8_OnlyAnSFTPProvisionNeedsTheWidenedRevision(t *testing.T) {
	old := machine.OrderKinds{string(KindResticExternalProvision): 1}
	if KnowsSFTPProvision(old) {
		t.Error("un agent du numéro 1 passe pour savoir l'ordre SFTP")
	}
	if !KnowsSFTPProvision(AnnouncedKinds()) {
		t.Error("l'agent d'aujourd'hui ne sait pas l'ordre SFTP")
	}
	spec, _ := SpecOf(KindResticExternalProvision)
	if spec.Required != 1 {
		t.Errorf("le genre exige le numéro %d de tout agent, S3 compris", spec.Required)
	}
}

// R-E3-5 : un identifiant S3 est imprimable et sans espace ; le mot de passe du
// dépôt a la forme d'un mot de passe restic de Kagu.
func TestR_E3_5_TheProvisionSecretHasTheFormOfItsCredentials(t *testing.T) {
	good := ResticExternalProvisionSecret{AccessKey: "AKIAWITNESS0T0906ACCESS", SecretKey: "secret-key-witness-77d2b3f01a9c4e55", RepoPassword: "repo-password-witness-a41b8c0d92e7f3"} // gitleaks:allow -- faux secrets de test
	if err := good.ValidateFor(ExternalKindS3); err != nil {
		t.Fatalf("le secret de référence est refusé : %v", err)
	}
	for name, bad := range map[string]ResticExternalProvisionSecret{
		"clé d'accès avec espace":    {AccessKey: "AKIA WITNESS", SecretKey: good.SecretKey, RepoPassword: good.RepoPassword},
		"clé secrète trop courte":    {AccessKey: good.AccessKey, SecretKey: "court", RepoPassword: good.RepoPassword},
		"clé secrète avec retour":    {AccessKey: good.AccessKey, SecretKey: "secret-key\nwitness-77d2b3f01a9c4e55", RepoPassword: good.RepoPassword},
		"mot de passe du dépôt":      {AccessKey: good.AccessKey, SecretKey: good.SecretKey, RepoPassword: "pas un mot de passe restic !"},
		"mot de passe du dépôt vide": {AccessKey: good.AccessKey, SecretKey: good.SecretKey},
	} {
		if err := bad.ValidateFor(ExternalKindS3); err == nil {
			t.Errorf("%s : accepté", name)
		}
	}
}

func sftpProvisionParams() ResticExternalProvisionParams {
	return ResticExternalProvisionParams{
		DestinationID: "0123456789abcdef", Kind: ExternalKindSFTP, Endpoint: "sftp.example.org:2222",
		RepoPath: "kagu/vps-1-0a1b2c3d", SFTPUser: "compte-vps",
		HostKeyFP: "SHA256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
	}
}

// R-E3-14 : l'ordre de mise à disposition d'un compte SFTP porte le compte de
// la machine, l'hôte, et l'empreinte épinglée (vide au premier test) ; rien de
// S3, et une clé SSH nulle part.
func TestR_E3_14_AnSFTPProvisionOrderCarriesAnAccountAndAHostAndNothingOfS3(t *testing.T) {
	good := sftpProvisionParams()
	if err := good.Validate(); err != nil {
		t.Fatalf("l'ordre de référence est refusé : %v", err)
	}
	good.HostKeyFP = ""
	if err := good.Validate(); err != nil {
		t.Errorf("le premier test n'a pas d'empreinte épinglée : %v", err)
	}
	for name, mutate := range map[string]func(*ResticExternalProvisionParams){
		"un seau":                   func(p *ResticExternalProvisionParams) { p.Bucket = "kagu-bucket" },
		"une région":                func(p *ResticExternalProvisionParams) { p.Region = "eu-west-1" },
		"sans compte":               func(p *ResticExternalProvisionParams) { p.SFTPUser = "" },
		"un compte à tiret initial": func(p *ResticExternalProvisionParams) { p.SFTPUser = "-oProxyCommand=x" },
		"un compte en majuscules":   func(p *ResticExternalProvisionParams) { p.SFTPUser = "Compte" },
		"une adresse https":         func(p *ResticExternalProvisionParams) { p.Endpoint = "https://sftp.example.org" },
		"une adresse à chemin":      func(p *ResticExternalProvisionParams) { p.Endpoint = "sftp.example.org/x" },
		"une adresse à option":      func(p *ResticExternalProvisionParams) { p.Endpoint = "-oProxyCommand=x" },
		"un port hors borne":        func(p *ResticExternalProvisionParams) { p.Endpoint = "sftp.example.org:99999" },
		"une empreinte hors forme":  func(p *ResticExternalProvisionParams) { p.HostKeyFP = "MD5:aa:bb" },
		"un chemin qui remonte":     func(p *ResticExternalProvisionParams) { p.RepoPath = "kagu/../autre" },
	} {
		params := sftpProvisionParams()
		mutate(&params)
		if params.Validate() == nil {
			t.Errorf("%s : accepté", name)
		}
	}
	s3 := externalS3Params()
	s3.SFTPUser = "compte-vps"
	if s3.Validate() == nil {
		t.Error("un ordre S3 avec un compte SFTP : accepté")
	}
	s3 = externalS3Params()
	s3.HostKeyFP = sftpProvisionParams().HostKeyFP
	if s3.Validate() == nil {
		t.Error("un ordre S3 avec une empreinte d'hôte : accepté")
	}
}

func externalS3Params() ResticExternalProvisionParams {
	return ResticExternalProvisionParams{
		DestinationID: "0123456789abcdef", Kind: ExternalKindS3, Endpoint: "https://s3.example.org", Bucket: "kagu-bucket",
		Region: "eu-west-1", RepoPath: "kagu/vps-1-0a1b2c3d",
	}
}

// R-E3-14 : le secret d'un ordre SFTP ne porte que le mot de passe du dépôt ;
// la clé SSH est tirée sur la machine, aucune clé n'arrive par l'ordre.
func TestR_E3_14_AnSFTPProvisionSecretCarriesOnlyTheRepositoryPassword(t *testing.T) {
	good := ResticExternalProvisionSecret{RepoPassword: externalWitnessPassword}
	if err := good.ValidateFor(ExternalKindSFTP); err != nil {
		t.Fatalf("le secret SFTP de référence est refusé : %v", err)
	}
	for name, bad := range map[string]ResticExternalProvisionSecret{
		"une clé d'accès":          {AccessKey: externalWitnessAccess, RepoPassword: externalWitnessPassword},
		"une clé secrète":          {SecretKey: externalWitnessSecret, RepoPassword: externalWitnessPassword},
		"sans mot de passe":        {},
		"un mot de passe invalide": {RepoPassword: "pas un mot de passe restic !"},
	} {
		if bad.ValidateFor(ExternalKindSFTP) == nil {
			t.Errorf("%s : accepté", name)
		}
	}
	if good.ValidateFor(ExternalKindS3) == nil {
		t.Error("un secret sans clés S3 : accepté pour S3")
	}
	if good.ValidateFor("ftp") == nil {
		t.Error("une sorte inconnue : acceptée")
	}
}

// R-E3-14 : ce que la source rapporte de sa clé est la clé PUBLIQUE ed25519 et
// l'empreinte de l'hôte, rien d'autre ; une clé privée ou une autre forme est refusée.
func TestR_E3_14_TheSFTPReportCarriesAPublicKeyAndAFingerprintOnly(t *testing.T) {
	const public = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIHmq0q1YgUQjGaEcpD3oKJb5h1fzXxQf4e0a8nP7wZkV"
	good := ExternalSFTPReport{PublicKey: public, HostKeyFP: sftpProvisionParams().HostKeyFP}
	if err := good.Validate(); err != nil {
		t.Fatalf("le rapport de référence est refusé : %v", err)
	}
	for name, bad := range map[string]ExternalSFTPReport{
		"une clé privée":           {PublicKey: "-----BEGIN OPENSSH PRIVATE KEY-----\nAAAA\n-----END OPENSSH PRIVATE KEY-----", HostKeyFP: good.HostKeyFP},
		"une clé rsa":              {PublicKey: "ssh-rsa AAAAB3NzaC1yc2EAAAADAQABAAABAQC", HostKeyFP: good.HostKeyFP},
		"une clé avec commentaire": {PublicKey: public + " root@machine", HostKeyFP: good.HostKeyFP},
		"deux lignes":              {PublicKey: public + "\n" + public, HostKeyFP: good.HostKeyFP},
		"sans empreinte":           {PublicKey: public},
		"une empreinte hors forme": {PublicKey: public, HostKeyFP: "SHA256:court"},
	} {
		if bad.Validate() == nil {
			t.Errorf("%s : accepté", name)
		}
	}
}

func TestParseSFTPAddress(t *testing.T) {
	for address, want := range map[string]struct {
		host string
		port int
	}{"sftp.example.org": {"sftp.example.org", 22}, "sftp.example.org:2222": {"sftp.example.org", 2222}, "192.0.2.10:22": {"192.0.2.10", 22}} {
		if host, port, err := ParseSFTPAddress(address); err != nil || host != want.host || port != want.port {
			t.Errorf("%q : %q %d %v", address, host, port, err)
		}
	}
	for _, address := range []string{"", ":22", "sftp.example.org:", "sftp.example.org:0", "sftp.example.org:65536", "sftp://sftp.example.org", "a:b:c", "sftp.example.org/x", "-oProxyCommand=x", strings.Repeat("a", 300)} {
		if _, _, err := ParseSFTPAddress(address); err == nil {
			t.Errorf("%q : accepté", address)
		}
	}
}
