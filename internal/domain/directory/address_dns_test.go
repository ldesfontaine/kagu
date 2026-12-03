package directory

import (
	"context"
	"errors"
	"net"
	"regexp"
	"strings"
	"testing"
)

// T07-06 : ce que Kagu dit de l'enregistrement DNS (D5 R-D5-22, R-ADR-2).
// Kagu n'écrit jamais dans une zone : il dit l'enregistrement et vérifie.
// `address.todo_a_record` et `address.todo_a_record_box` sont celles de T07-04.

const (
	todoCNAME     = "address.todo_cname_record"
	todoA         = "address.todo_a_record"     // T07-04
	todoABox      = "address.todo_a_record_box" // T07-04 : machine sans adresse publique
	machinePublic = "203.0.113.7"
)

// Le test qui ferme R-D5-22 : un sous-domaine reçoit un CNAME vers le nom
// public de la machine, un domaine nu un A vers son adresse (un domaine nu
// n'admet pas de CNAME).
func TestR_D5_22(t *testing.T) {
	key, args := nameSentenceForTest(t, nameCase{Host: "www.client.example.org", PublicName: "vps-1.example.org", MachineAddress: machinePublic})
	if key != todoCNAME || args["host"] != "www.client.example.org" || args["target"] != "vps-1.example.org" {
		t.Errorf("sous-domaine : %q %v, attendu un CNAME www.client.example.org -> vps-1.example.org", key, args)
	}
	key, args = nameSentenceForTest(t, nameCase{Host: "client.example.org", PublicName: "vps-1.example.org", MachineAddress: machinePublic})
	if key != todoA || args["host"] != "client.example.org" || args["ip"] != machinePublic {
		t.Errorf("domaine nu : %q %v, attendu un A client.example.org -> %s", key, args, machinePublic)
	}
}

// Sans nom public, rien ne change : l'enregistrement A de T07-04, pour un
// sous-domaine comme pour un domaine nu.
func TestR_D5_22_WithoutAPublicNameTheSentenceIsTheARecord(t *testing.T) {
	for _, host := range []string{"www.client.example.org", "client.example.org"} {
		key, args := nameSentenceForTest(t, nameCase{Host: host, MachineAddress: machinePublic})
		if key != todoA || args["ip"] != machinePublic {
			t.Errorf("%s : %q %v", host, key, args)
		}
	}
}

// L'adresse de la machine est celle que voit serve : elle peut porter un port
// (machines.address, RecordConnection). L'enregistrement A n'a pas de port.
func TestR_D5_22_TheARecordCarriesNoPort(t *testing.T) {
	_, args := nameSentenceForTest(t, nameCase{Host: "client.example.org", MachineAddress: machinePublic + ":443"})
	if args["ip"] != machinePublic {
		t.Errorf("ip %q, attendu %q", args["ip"], machinePublic)
	}
}

// Négatif : une machine derrière une box n'a pas d'adresse publique. Un A vers
// 192.168.x ne marcherait pour personne et dirait l'adresse du réseau de la
// personne : c'est la phrase de la box (T07-04), jamais l'adresse privée.
func TestR_D5_22_APrivateMachineAddressIsNeverWrittenInASentence(t *testing.T) {
	for _, address := range []string{"192.168.1.20", "10.0.0.4:22", "127.0.0.1", "172.17.0.1", "100.64.0.9", ""} {
		key, args := nameSentenceForTest(t, nameCase{Host: "client.example.org", MachineAddress: address})
		if key != todoABox {
			t.Errorf("adresse %q : clé %q, attendu %q", address, key, todoABox)
		}
		for name, value := range args {
			if address != "" && strings.Contains(value, strings.Split(address, ":")[0]) {
				t.Errorf("adresse %q : l'argument %s la dit : %q", address, name, value)
			}
		}
	}
}

// Un sous-domaine d'un nom public qui n'a plus d'adresse publique garde son
// CNAME : le nom public suffit, et c'est son A, posé une fois, qui porte
// l'adresse. Sa phrase ne dépend donc pas de l'adresse de la machine.
func TestR_D5_22_ACNAMEDoesNotNeedThePublicAddressOfTheMachine(t *testing.T) {
	key, _ := nameSentenceForTest(t, nameCase{Host: "www.client.example.org", PublicName: "vps-1.example.org", MachineAddress: "192.168.1.20"})
	if key != todoCNAME {
		t.Errorf("clé %q, attendu %q", key, todoCNAME)
	}
}

// Un nom qui serait le nom public lui-même ne se renvoie pas à lui-même.
func TestR_D5_22_TheAddressThatIsThePublicNameGetsTheARecord(t *testing.T) {
	key, _ := nameSentenceForTest(t, nameCase{Host: "vps-1.example.org", PublicName: "vps-1.example.org", MachineAddress: machinePublic})
	if key != todoA {
		t.Errorf("clé %q, attendu %q (un CNAME sur soi-même est une boucle)", key, todoA)
	}
}

// « Domaine nu » est l'apex d'une zone : le nom porte des NS (ARB-49, point
// 1), sans liste de suffixes. client.shop.example.org en est un ; un sous-domaine délégué
// (apps.client.example.org, avec ses NS) n'admet pas de CNAME non plus.
func TestR_D5_22_ADomainUnderASecondLevelRegistryIsBareToo(t *testing.T) {
	for _, host := range []string{"client.shop.example.org", "apps.client.example.org"} {
		key, args := nameSentenceForTest(t, nameCase{Host: host, PublicName: "vps-1.example.org", MachineAddress: machinePublic})
		if key != todoA || args["ip"] != machinePublic {
			t.Errorf("%s : %q %v, attendu un A", host, key, args)
		}
	}
	key, _ := nameSentenceForTest(t, nameCase{Host: "www.client.shop.example.org", PublicName: "vps-1.example.org", MachineAddress: machinePublic})
	if key != todoCNAME {
		t.Errorf("www.client.shop.example.org : %q, attendu un CNAME", key)
	}
}

// Dans le doute (le DNS ne dit pas si le nom porte des NS), un A : il vaut
// partout, un CNAME sur un apex serait refusé par le registraire.
func TestR_D5_22_WhenTheDNSDoesNotAnswerTheSentenceIsTheARecord(t *testing.T) {
	checker := AddressChecker{resolver: failingNS{}}
	line := checker.judgeName(context.Background(), "www.client.example.org", nil, publicAddresses([]string{machinePublic}), "vps-1.example.org")
	if line.Todo == nil || line.Todo.Key != todoA {
		t.Errorf("DNS muet : %+v, attendu un A", line.Todo)
	}
}

type failingNS struct{ tableResolver }

func (failingNS) LookupNS(context.Context, string) ([]*net.NS, error) {
	return nil, &net.DNSError{Err: "i/o timeout", Name: "www.client.example.org", IsTimeout: true}
}

// --- R-ADR-2 : la vérification de l'enregistrement générique ---------------

var randomName = regexp.MustCompile(`^kagu-[0-9a-f]{16}\.apps\.example\.org$`)

// Le test qui ferme R-ADR-2 : le nom tiré au hasard qui pointe vers la machine
// valide le domaine de base. Un seul nom est résolu, et c'est celui-là.
func TestR_ADR_2(t *testing.T) {
	result := checkBaseDomainForTest(t, baseDomainCheck{Base: "apps.example.org", MachineAddress: machinePublic, Wildcard: []string{machinePublic}})
	if !result.Valid || result.Tone != "ok" || result.TodoKey != "" {
		t.Fatalf("le générique pointe vers la machine : %+v", result)
	}
	if len(result.Lookups) != 1 || !randomName.MatchString(result.Lookups[0]) {
		t.Errorf("noms résolus %v, attendu un seul kagu-<16 hexadécimaux>.apps.example.org (ident.New)", result.Lookups)
	}
}

// Le nom est tiré à chaque vérification : un nom fixe se pré-enregistrerait.
func TestR_ADR_2_TheRandomNameIsDrawnAtEachCheck(t *testing.T) {
	seen := map[string]bool{}
	for range 5 {
		result := checkBaseDomainForTest(t, baseDomainCheck{Base: "apps.example.org", MachineAddress: machinePublic, Wildcard: []string{machinePublic}})
		for _, host := range result.Lookups {
			if seen[host] {
				t.Fatalf("le nom %s a servi deux fois", host)
			}
			seen[host] = true
		}
	}
}

// Le générique ne pointe que vers la machine (R-D5-23) : un générique qui
// donne aussi une autre adresse n'est pas validé.
func TestR_ADR_2_AWildcardThatAlsoPointsElsewhereIsNotValid(t *testing.T) {
	result := checkBaseDomainForTest(t, baseDomainCheck{Base: "apps.example.org", MachineAddress: machinePublic, Wildcard: []string{machinePublic, "198.51.100.4"}})
	if result.Valid {
		t.Errorf("un générique à deux adresses a été validé : %+v", result)
	}
}

// Derrière une box le nom pointe ailleurs : orange, jamais rouge (R-D5-7), et
// non validé : on ne sait pas que c'est la machine.
func TestR_ADR_2_AWildcardThatPointsElsewhereIsOrangeAndNotValid(t *testing.T) {
	result := checkBaseDomainForTest(t, baseDomainCheck{Base: "apps.example.org", MachineAddress: machinePublic, Wildcard: []string{"198.51.100.4"}})
	if result.Valid || result.Tone != "warn" || result.TodoKey != "address.todo_elsewhere" {
		t.Errorf("ailleurs : %+v", result)
	}
}

// Pas d'enregistrement générique : la phrase dit lequel poser. Avec un nom
// public, un CNAME du générique vers lui (un générique admet un CNAME, même
// sur un domaine nu : seul le nom nu lui-même n'en admet pas) ; sans, un A.
func TestR_ADR_2_WithoutAWildcardTheSentenceSaysWhichRecordToPose(t *testing.T) {
	result := checkBaseDomainForTest(t, baseDomainCheck{Base: "apps.example.org", MachineAddress: machinePublic, PublicName: "vps-1.example.org"})
	if result.Valid || result.TodoKey != "address.todo_base_domain_cname" || result.TodoArg["host"] != "*.apps.example.org" || result.TodoArg["target"] != "vps-1.example.org" {
		t.Errorf("avec nom public : %+v", result)
	}
	result = checkBaseDomainForTest(t, baseDomainCheck{Base: "apps.example.org", MachineAddress: machinePublic})
	if result.Valid || result.TodoKey != "address.todo_base_domain_a" || result.TodoArg["host"] != "*.apps.example.org" || result.TodoArg["ip"] != machinePublic {
		t.Errorf("sans nom public : %+v", result)
	}
}

// Négatifs de sécurité. Un générique que la personne (ou un jeton) fait
// pointer vers la boucle locale, un pont Docker ou le réseau privé n'est
// jamais validé, même si la machine se dit à cette adresse : la vérification
// ne sert pas à sonder le réseau de la machine (R-D5-11). Elle ne se connecte
// à rien : elle résout un nom.
func TestR_ADR_2_AWildcardToAForbiddenAddressIsNeverValid(t *testing.T) {
	for _, address := range []string{"127.0.0.1", "::1", "172.17.0.1", "10.0.0.4", "192.168.1.20", "169.254.169.254", "::ffff:127.0.0.1"} {
		result := checkBaseDomainForTest(t, baseDomainCheck{Base: "apps.example.org", MachineAddress: address, Wildcard: []string{address}})
		if result.Valid {
			t.Errorf("%s : validé", address)
		}
		if result.Tone == "ok" {
			t.Errorf("%s : ton ok", address)
		}
	}
}

// Une erreur du DNS (délai, SERVFAIL) n'est ni un succès ni un plantage.
func TestR_ADR_2_AResolverFailureIsNotValidAndDoesNotPanic(t *testing.T) {
	result := checkBaseDomainForTest(t, baseDomainCheck{Base: "apps.example.org", MachineAddress: machinePublic, ResolverFailure: errors.New("i/o timeout")})
	if result.Valid {
		t.Errorf("validé malgré l'erreur : %+v", result)
	}
}

// La vérification ne résout que le nom tiré : jamais le domaine de base seul
// ni son enregistrement générique ni un nom de la personne (sans quoi elle
// sonderait le DNS à la demande).
func TestR_ADR_2_OnlyTheDrawnNameIsResolved(t *testing.T) {
	result := checkBaseDomainForTest(t, baseDomainCheck{Base: "apps.example.org", MachineAddress: machinePublic, PublicName: "vps-1.example.org", Wildcard: []string{machinePublic}})
	for _, host := range result.Lookups {
		if host == "apps.example.org" || host == "vps-1.example.org" || strings.HasPrefix(host, "*") {
			t.Errorf("résolu : %s", host)
		}
	}
}
