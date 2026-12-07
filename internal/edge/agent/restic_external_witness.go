package agent

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/ident"
	"github.com/ldesfontaine/kagu/internal/kit/s3probe"
	"github.com/ldesfontaine/kagu/internal/kit/sftpaccess"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Les deux essais de « Tester » (R-E3-14, R-E3-15), joués avec les
// identifiants de CETTE source, ceux que sa mise à disposition a laissés dans
// son état 0600 : l'ordre n'en porte aucun. L'agent rapporte une issue
// fermée, jamais le texte d'une réponse du fournisseur ; le serveur juge.
const (
	// witnessPrefix nomme l'objet témoin, sous le dépôt de la source, suivi
	// d'un aléa : le témoin ne touche jamais une donnée du dépôt.
	witnessPrefix = brand.ID + "-witness-"
	// Un essai fait au plus six requêtes ; le témoin reste chez le
	// fournisseur, en version, et part avec la rétention du seau.
	resticWitnessTimeout = 3 * time.Minute
)

var witnessContent = []byte("objet témoin : son effacement doit laisser une version que cette machine ne peut pas effacer\n")

func (r *orderRunner) acceptResticExternalWitness(order judgedOrder) (agentwire.ActionResult, func(ctx context.Context)) {
	params, ok := order.Params.(agentwire.ResticExternalWitnessParams)
	if !ok || params.Validate() != nil || order.Secret != nil {
		r.journal.notAccepted(order, agentwire.ReasonBadOrder)
		return agentwire.ActionResult{RunID: order.RunID, State: agentwire.ActionFailed, Reason: agentwire.ReasonBadOrder}, nil
	}
	if !r.restic.source.isExternalProvisioned(params.DestinationID) {
		r.journal.notAccepted(order, agentwire.ReasonResticNotProvisioned)
		return agentwire.ActionResult{RunID: order.RunID, State: agentwire.ActionRefused, Reason: agentwire.ReasonResticNotProvisioned}, nil
	}
	return accepted(order), func(ctx context.Context) {
		outcome, err := r.restic.source.probeExternal(ctx, params.DestinationID, externalProbe{s3: witnessOutcome})
		result := r.finishRestic(order, nil, err)
		if err == nil {
			result.Witness = &agentwire.ExternalWitnessReport{Outcome: outcome}
		}
		r.results.push(result)
	}
}

// acceptResticExternalNeighbour refuse, avant toute connexion, un voisin qui
// serait le dépôt de la source elle-même : l'essai n'éprouverait rien.
func (r *orderRunner) acceptResticExternalNeighbour(order judgedOrder) (agentwire.ActionResult, func(ctx context.Context)) {
	refused := func(state agentwire.ActionState, reason string) (agentwire.ActionResult, func(ctx context.Context)) {
		r.journal.notAccepted(order, reason)
		return agentwire.ActionResult{RunID: order.RunID, State: state, Reason: reason}, nil
	}
	params, ok := order.Params.(agentwire.ResticExternalNeighbourParams)
	if !ok || params.Validate() != nil || order.Secret != nil {
		return refused(agentwire.ActionFailed, agentwire.ReasonBadOrder)
	}
	repository, err := r.restic.source.loadExternal(params.DestinationID)
	if err != nil {
		return refused(agentwire.ActionRefused, agentwire.ReasonResticNotProvisioned)
	}
	if slices.Contains(params.NeighbourPaths, repository.repoPath()) {
		return refused(agentwire.ActionFailed, agentwire.ReasonBadOrder)
	}
	return accepted(order), func(ctx context.Context) {
		outcome, err := r.restic.source.probeExternal(ctx, params.DestinationID, externalProbe{
			s3: func(ctx context.Context, client s3probe.Client, _ string) string {
				return neighbourOutcome(ctx, client, params.NeighbourPaths)
			},
			sftp: func(client *sftpaccess.Client) string { return sftpNeighbourOutcome(client, params.NeighbourPaths) },
		})
		result := r.finishRestic(order, nil, err)
		if err == nil {
			result.Neighbour = &agentwire.ExternalNeighbourReport{Outcome: outcome}
		}
		r.results.push(result)
	}
}

// externalProbe est un essai de « Tester », selon la sorte de la destination :
// chez S3 il parle au seau avec les clés de la source, chez SFTP il se
// connecte avec sa clé. Une sorte que l'essai ne connaît pas (le témoin chez
// SFTP, qui n'est jamais verrouillé) refuse l'ordre.
type externalProbe struct {
	s3   func(ctx context.Context, client s3probe.Client, repoPath string) string
	sftp func(client *sftpaccess.Client) string
}

// probeExternal réserve le dépôt de la destination (R-E3-8 : jamais un essai
// pendant une sauvegarde), relit ses identifiants et joue l'essai avec eux.
func (s *resticSource) probeExternal(ctx context.Context, id string, probe externalProbe) (string, error) {
	if !s.claimExternal(id) {
		return "", refuseWith(agentwire.ReasonBusy, errors.New("the repository is busy"))
	}
	defer s.releaseExternal(id)
	repository, err := s.loadExternal(id)
	if err != nil {
		return "", refuseWith(agentwire.ReasonResticNotProvisioned, err)
	}
	ctx, cancel := context.WithTimeout(ctx, resticWitnessTimeout)
	defer cancel()
	if repository.sftp != nil {
		if probe.sftp == nil {
			return "", refuseWith(agentwire.ReasonBadOrder, errors.New("this probe does not apply to an sftp destination"))
		}
		client, err := s.dialSFTP(ctx, id, repository.sftp)
		if err != nil {
			return "", err
		}
		defer client.Close()
		return probe.sftp(client), nil
	}
	endpoint, err := agentwire.ParseS3Endpoint(repository.s3.Endpoint)
	if err != nil {
		return "", failWith(agentwire.ReasonBadOrder, err)
	}
	client := s3probe.New(endpoint, repository.s3.Bucket, repository.s3.Region, repository.s3.AccessKey, repository.s3.SecretKey)
	return probe.s3(ctx, client, repository.s3.Path), nil
}

// witnessOutcome écrit le témoin, l'efface, cherche la version qui demeure,
// la relit (la signature avec versionId est alors prouvée bonne), puis tente
// de l'effacer. Seul un refus de ce dernier geste vaut version_protected ;
// une erreur de réseau ou un statut inattendu ne conclut rien.
func witnessOutcome(ctx context.Context, client s3probe.Client, repoPath string) string {
	suffix, err := ident.New()
	if err != nil {
		return agentwire.WitnessInconclusive
	}
	key := repoPath + "/" + witnessPrefix + suffix
	status, err := client.Put(ctx, key, witnessContent)
	switch {
	case err != nil:
		return agentwire.WitnessInconclusive
	case status == http.StatusForbidden:
		return agentwire.WitnessWriteRefused
	case !isSuccess(status):
		return agentwire.WitnessInconclusive
	}
	if status, err := client.Delete(ctx, key, ""); err != nil || !isSuccess(status) {
		return agentwire.WitnessInconclusive
	}
	versions, status, err := client.ListVersions(ctx, key)
	switch {
	case err != nil:
		return agentwire.WitnessInconclusive
	case status == http.StatusForbidden:
		return agentwire.WitnessVersionsUnreadable
	case status != http.StatusOK:
		return agentwire.WitnessInconclusive
	}
	versionID := remainingVersion(versions, key)
	if versionID == "" {
		return agentwire.WitnessVersionsOff
	}
	status, err = client.Head(ctx, key, versionID)
	switch {
	case err != nil:
		return agentwire.WitnessInconclusive
	case status == http.StatusForbidden:
		return agentwire.WitnessVersionsUnreadable
	case status != http.StatusOK:
		return agentwire.WitnessInconclusive
	}
	status, err = client.Delete(ctx, key, versionID)
	switch {
	case err != nil:
		return agentwire.WitnessInconclusive
	case status == http.StatusForbidden:
		return agentwire.WitnessVersionProtected
	case isSuccess(status):
		return agentwire.WitnessVersionDeletable
	}
	return agentwire.WitnessInconclusive
}

// remainingVersion rend la version du témoin qui demeure après l'effacement ;
// « null » est l'objet d'un seau sans versions.
func remainingVersion(versions []s3probe.Version, key string) string {
	for _, version := range versions {
		if version.Key == key && version.ID != "" && version.ID != "null" {
			return version.ID
		}
	}
	return ""
}

// neighbourOutcome liste chaque dépôt voisin, sans rien lire, écrire ni
// effacer : une liste qui répond quelque part suffit à dire listed ; refused
// ne se dit que si tous refusent.
func neighbourOutcome(ctx context.Context, client s3probe.Client, paths []string) string {
	outcome := agentwire.NeighbourRefused
	for _, path := range paths {
		status, err := client.ListObjects(ctx, path+"/")
		switch {
		case err == nil && isSuccess(status):
			return agentwire.NeighbourListed
		case err != nil || status != http.StatusForbidden:
			outcome = agentwire.NeighbourInconclusive
		}
	}
	return outcome
}

func isSuccess(status int) bool {
	return status >= 200 && status < 300
}
