package agent

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"

	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// L'image du conteneur jetable de docker.purge (D1 §11) : busybox 1.37.0,
// fixée par l'empreinte de son index (relevée sur Docker Hub le 01/12/2026).
// Un tag seul se déplacerait sous le pied de l'agent. Elle ne monte que le
// dossier du service, sous purgeMount.
const (
	purgeImage = "docker.io/library/busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec"
	purgeMount = "/purge"
)

// serviceGesture est un ordre jugé sur le dossier d'un service déployé :
// arrêter, relancer, retirer, purger, ou juger sa santé. La racine vient du fichier de
// l'agent, jamais de l'ordre.
type serviceGesture struct {
	kind   agentwire.Kind
	params agentwire.ServiceParams
	root   string
}

// readServiceOrder juge l'ordre avant de l'accepter : le dossier est celui
// d'un service (IsServiceFolder) et le projet est celui qui s'en déduit
// (R-D1-7). Un « -p » d'un autre projet arrêterait ou retirerait ses
// conteneurs.
func readServiceOrder(order judgedOrder, root string) (serviceGesture, *agentwire.ActionResult) {
	params, ok := order.Params.(agentwire.ServiceParams)
	if !ok || !agentwire.IsServiceFolder(params.Folder) || !agentwire.IsComposeProject(params.Project) ||
		params.Project != agentwire.ComposeProjectOf(params.Folder) {
		return serviceGesture{}, &agentwire.ActionResult{RunID: order.RunID, State: agentwire.ActionFailed, Reason: agentwire.ReasonBadOrder}
	}
	return serviceGesture{kind: order.Kind, params: params, root: root}, nil
}

func (r *orderRunner) acceptServiceGesture(order judgedOrder) (agentwire.ActionResult, func(ctx context.Context)) {
	gesture, refused := readServiceOrder(order, r.servicesRoot())
	if refused != nil {
		r.journal.notAccepted(order, refused.Reason)
		return *refused, nil
	}
	return accepted(order), func(ctx context.Context) {
		if gesture.kind == agentwire.KindDockerHealth {
			r.judgeHealthInBackground(ctx, order, gesture)
			return
		}
		output, err := r.docker.runServiceGesture(ctx, gesture)
		// Un geste sur un service n'est pas un déploiement : ni étapes, ni
		// section deploy.
		r.finishDocker(order, output, deployTrail{}, err)
	}
}

// judgeHealthInBackground fait dans la file les contrôles rapides de
// docker.health (openServiceDir), puis juge la santé dans une goroutine qui
// vit avec l'agent (ctx), comme la fenêtre d'une montée : la file des ordres
// longs n'attend pas le verdict (R-D1-6). Un arrêt de l'agent n'est pas un
// verdict : rien n'est rapporté.
func (r *orderRunner) judgeHealthInBackground(ctx context.Context, order judgedOrder, gesture serviceGesture) {
	base, dir, _, err := r.docker.openServiceDir(ctx, gesture)
	if base != nil {
		_ = base.Close()
	}
	if err != nil {
		r.finishDocker(order, nil, deployTrail{}, err)
		return
	}
	go func() {
		defer dir.Close()
		output, err := r.docker.judgeServiceHealth(ctx, dir, gesture.params.Project)
		if isAgentStopping(err) {
			r.logger.Warn("agent stopping during a service health check", "run_id", order.RunID)
			return
		}
		r.finishDocker(order, output, deployTrail{}, err)
	}()
}

// openServiceDir fait les contrôles rapides d'un geste : racine propre,
// compte de l'agent, dossier du service ouvert étage par étage, sans suivre
// de lien (serviceDir), avant tout appel à Docker. Un dossier absent est
// refusé, sauf pour une purge : dir reste nil, rien à purger. La purge libère
// d'abord la place du proxy (released). base, s'il est ouvert, est à fermer.
func (t dockerTools) openServiceDir(ctx context.Context, gesture serviceGesture) (base, dir *os.Root, released []agentwire.OutputLine, err error) {
	if !agentpolicy.ValidCapabilityPath(gesture.root) {
		return nil, nil, nil, failWith(agentwire.ReasonPathUnwritable, fmt.Errorf("services root %q is not a clean absolute path", gesture.root))
	}
	if err := t.checkAccount(ctx, gesture.root); err != nil {
		return nil, nil, nil, err
	}
	if base, err = judgeRoot(gesture.root); err != nil {
		return nil, nil, nil, err
	}
	if gesture.kind == agentwire.KindDockerPurge {
		if released, err = t.releaseProxySeat(ctx, gesture.params.ServiceID); err != nil {
			return base, nil, released, err
		}
	}
	if base != nil {
		if dir, err = serviceDir(base, gesture.params.Folder, openStages); err != nil {
			return base, nil, released, err
		}
	}
	if dir == nil && gesture.kind != agentwire.KindDockerPurge {
		return base, nil, released, failWith(agentwire.ReasonServiceDirMissing, fmt.Errorf("%s does not exist", gesture.params.Folder))
	}
	return base, dir, released, nil
}

// runServiceGesture fait le geste une fois le dossier du service ouvert
// (openServiceDir). Un dossier absent : rien à arrêter, relancer ni retirer
// (refusé) ; rien à purger (réussi, la déclaration peut partir).
func (t dockerTools) runServiceGesture(ctx context.Context, gesture serviceGesture) ([]agentwire.OutputLine, error) {
	base, dir, released, err := t.openServiceDir(ctx, gesture)
	if base != nil {
		defer base.Close()
	}
	if err != nil {
		return released, err
	}
	if dir == nil {
		return t.withoutRoute(ctx, gesture, append(released, stdout(gesture.params.Folder+" already erased")), nil)
	}
	_ = dir.Close()
	dirPath, project := path.Join(gesture.root, gesture.params.Folder), gesture.params.Project
	switch gesture.kind {
	case agentwire.KindDockerStop:
		return composeResult(t.compose.Stop(ctx, dirPath, project))
	case agentwire.KindDockerStart:
		return composeResult(t.compose.Start(ctx, dirPath, project))
	case agentwire.KindDockerRemove:
		output, err := composeResult(t.compose.Down(ctx, dirPath, project))
		return t.withoutRoute(ctx, gesture, output, err)
	case agentwire.KindDockerPurge:
		output, err := t.purgeServiceDir(ctx, base, gesture)
		return t.withoutRoute(ctx, gesture, append(released, output...), err)
	}
	return nil, failWith(agentwire.ReasonBadOrder, fmt.Errorf("%s is not a service gesture", gesture.kind))
}

// withoutRoute retire la route d'un service retiré ou purgé (R-D5-12), une
// fois le geste réussi : Traefik ne sert plus une adresse vers rien. Le proxy
// est délié du réseau du service, puis ce réseau part (R-D5-15). Un geste en
// échec laisse le service, sa route et son réseau tels quels.
func (t dockerTools) withoutRoute(ctx context.Context, gesture serviceGesture, output []agentwire.OutputLine, err error) ([]agentwire.OutputLine, error) {
	if err != nil {
		return output, err
	}
	output = append(output, t.settleRoute(ctx, gesture.root, gesture.params.ServiceID, nil, "", nil)...)
	removed, err := t.compose.RemoveServiceNetwork(ctx, gesture.params.ServiceID)
	if err != nil {
		return append(output, removed...), failWith(agentwire.ReasonComposeFailed, err)
	}
	return append(output, removed...), nil
}

// composeResult rend la sortie d'un geste de Compose, et son échec en
// compose_failed.
func composeResult(output []agentwire.OutputLine, err error) ([]agentwire.OutputLine, error) {
	if err != nil {
		return output, failWith(agentwire.ReasonComposeFailed, err)
	}
	return output, nil
}

// purgeServiceDir efface le dossier du service par son parent, jamais celui
// du projet (removeServiceDir). Ce que le compte de l'agent ne peut pas
// retirer (écrit par un conteneur root) part par le conteneur jetable, puis
// l'agent retire le reste. Un dossier qui ne part pas en entier est un échec,
// avec sa raison : le serveur garde la déclaration (R-D1-8).
func (t dockerTools) purgeServiceDir(ctx context.Context, base *os.Root, gesture serviceGesture) ([]agentwire.OutputLine, error) {
	folder := gesture.params.Folder
	err := removeServiceDir(base, folder)
	if err == nil {
		return []agentwire.OutputLine{stdout(folder + " erased")}, nil
	}
	// Seul un refus du système passe au conteneur jetable : un étage jugé
	// autre (un lien posé depuis) ne se monte pas.
	var judged *orderError
	if errors.As(err, &judged) {
		return nil, err
	}
	if !errors.Is(err, fs.ErrPermission) {
		return nil, failWith(agentwire.ReasonPathUnwritable, err)
	}
	output, err := t.compose.EraseAsRoot(ctx, path.Join(gesture.root, folder))
	if err != nil {
		return output, failWith(agentwire.ReasonPathUnwritable, fmt.Errorf("erase %s as root: %w", folder, err))
	}
	if err := removeServiceDir(base, folder); err != nil {
		return output, failWith(agentwire.ReasonPathUnwritable, err)
	}
	return append(output, stdout(folder+" erased")), nil
}
