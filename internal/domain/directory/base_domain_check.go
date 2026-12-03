package directory

import (
	"context"
	"net"
	"time"

	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/ident"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
)

// Les phrases de l'enregistrement générique absent : un CNAME vers le nom
// public, sinon un A. Un générique admet un CNAME même sous un domaine nu.
const (
	todoBaseDomainCNAME = "address.todo_base_domain_cname"
	todoBaseDomainA     = "address.todo_base_domain_a"
)

// randomNamePrefix : le nom tiré se lit comme celui du produit.
const randomNamePrefix = brand.ID + "-"

// ErrNoBaseDomain : la machine n'a pas de domaine de base à vérifier.
var ErrNoBaseDomain = refusal.Conflict("machine.base_domain_missing", "the machine has no base domain to check")

// BaseDomainVerdict est le relevé de l'enregistrement générique d'un domaine
// de base (R-ADR-2) : le nom tiré au hasard et résolu, et sa ligne, au ton de
// la ligne « Nom ». Le domaine est valide quand la ligne est bonne.
type BaseDomainVerdict struct {
	CheckedAt time.Time
	Name      string
	VerdictLine
}

func (v BaseDomainVerdict) Valid() bool {
	return v.Tone == ToneOK
}

// CheckBaseDomain résout un seul nom, tiré au hasard sous le domaine de base :
// seul l'enregistrement générique y répond. Il ne se connecte à rien. Le
// générique est bon quand il ne pointe que vers la machine (R-D5-23).
func (c AddressChecker) CheckBaseDomain(ctx context.Context, reach MachineReach) BaseDomainVerdict {
	verdict := BaseDomainVerdict{CheckedAt: c.now()}
	random, err := ident.New()
	if err != nil {
		verdict.VerdictLine = VerdictLine{Tone: ToneIdle}
		return verdict
	}
	verdict.Name = randomNamePrefix + random + "." + reach.BaseDomain
	resolved := resolve(ctx, c.resolver, verdict.Name)
	public := publicAddresses(reach.Addresses)
	if len(resolved) == 0 {
		verdict.VerdictLine = missingWildcard(reach.BaseDomain, public, reach.PublicName)
		return verdict
	}
	verdict.VerdictLine = c.judgeName(ctx, verdict.Name, resolved, public, reach.PublicName)
	if foreign := foreignAddress(resolved, public); verdict.Tone == ToneOK && foreign != nil {
		verdict.VerdictLine = VerdictLine{Tone: ToneWarn, Reason: ReasonElsewhere, Todo: &Todo{
			Key: todoElsewhere, Args: map[string]string{"host": verdict.Name, "ip": foreign.String()},
		}}
	}
	return verdict
}

// missingWildcard dit l'enregistrement générique à poser, *.<base>.
func missingWildcard(baseDomain string, machine []net.IP, publicName string) VerdictLine {
	host := "*." + baseDomain
	line := VerdictLine{Tone: ToneDanger, Reason: ReasonUnresolved}
	switch {
	case publicName != "":
		line.Todo = &Todo{Key: todoBaseDomainCNAME, Args: map[string]string{"host": host, "target": publicName}}
	case len(machine) == 0:
		line.Todo = &Todo{Key: todoARecordBox, Args: map[string]string{"host": host}}
	default:
		line.Todo = &Todo{Key: todoBaseDomainA, Args: map[string]string{"host": host, "ip": machine[0].String()}}
	}
	return line
}

// foreignAddress rend la première adresse résolue qui n'est pas la machine.
func foreignAddress(resolved, machine []net.IP) net.IP {
	for _, ip := range resolved {
		ours := false
		for _, address := range machine {
			ours = ours || ip.Equal(address)
		}
		if !ours {
			return ip
		}
	}
	return nil
}

// CheckBaseDomain vérifie le domaine de base d'une machine. C'est une
// lecture : rien n'est écrit. ErrNoBaseDomain sans domaine, machine.ErrNotFound
// pour une machine inconnue ; sans moteur, la ligne n'est pas essayée.
func (d *Directory) CheckBaseDomain(ctx context.Context, machineID string) (BaseDomainVerdict, error) {
	reach, err := d.store.MachineReach(ctx, machineID)
	if err != nil {
		return BaseDomainVerdict{}, err
	}
	if reach.BaseDomain == "" {
		return BaseDomainVerdict{}, ErrNoBaseDomain
	}
	if d.judge == nil {
		return BaseDomainVerdict{CheckedAt: d.now(), VerdictLine: VerdictLine{Tone: ToneIdle}}, nil
	}
	return d.judge.CheckBaseDomain(ctx, reach), nil
}
