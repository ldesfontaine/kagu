package verb

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func valid() Verb {
	return Verb{
		ID: "thing.start", Route: "POST /api/things/{id}/actions/start", Params: []string{"id"}, Target: TargetMachine, Label: "l", Summary: "s", Reverse: "thing.stop",
		Level: 1, Token: true,
	}
}

func TestRegister_RefusesAVerbWithoutReverse(t *testing.T) {
	v := valid()
	v.Reverse = ""
	if err := (&Registry{}).Register(v); !errors.Is(err, ErrNoReverse) {
		t.Fatalf("got %v, want ErrNoReverse", err)
	}
}

func confirmable() Verb {
	return Verb{ID: "thing.delete", Route: "DELETE /api/things/{id}", Params: []string{"id"}, Target: TargetMachine, Label: "l", Summary: "s", Level: 2, Token: true}
}

// closed est un geste de niveau 3 : inscrit pour que son niveau se lise, fermé
// aux jetons.
func closed() Verb {
	return Verb{ID: "thing.purge", Route: "DELETE /api/things/{id}/all", Params: []string{"id"}, Target: TargetMachine, Label: "l", Summary: "s", Level: 3, Reason: "r"}
}

// Un verbe de niveau 2 remplace l'inverse par la confirmation : il n'en a
// pas, et sa route peut être un DELETE ou un PUT.
func TestRegister_AcceptsAVerbToConfirmWithoutReverse(t *testing.T) {
	registry := &Registry{}
	registry.MustRegister(confirmable())
	put := confirmable()
	put.ID, put.Route = "thing.replace", "PUT /api/things/{id}"
	registry.MustRegister(put)
	if err := registry.Check(); err != nil {
		t.Fatalf("a verb to confirm has no reverse to check: %v", err)
	}
}

func TestRegister_RefusesMalformedVerbsToConfirm(t *testing.T) {
	cases := map[string]struct {
		mutate func(*Verb)
		want   error
	}{
		"with a reverse":   {func(v *Verb) { v.Reverse = "thing.create" }, ErrConfirmReverse},
		"a read":           {func(v *Verb) { v.Route = "GET /api/things/{id}" }, ErrRouteInvalid},
		"outside api":      {func(v *Verb) { v.Route = "DELETE /agent/things/{id}" }, ErrRouteInvalid},
		"not on a machine": {func(v *Verb) { v.Target = TargetProbe }, ErrConfirmTarget},
	}
	for name, c := range cases {
		v := confirmable()
		c.mutate(&v)
		if err := (&Registry{}).Register(v); !errors.Is(err, c.want) {
			t.Errorf("%s: got %v, want %v", name, err, c.want)
		}
	}
}

// Une écriture de niveau 1 peut être un PUT ou un DELETE : link.remove,
// inverse de link.declare, est un DELETE.
func TestRegister_AcceptsAPutOrADeleteAtLevelOne(t *testing.T) {
	for _, route := range []string{"PUT /api/things/{id}", "DELETE /api/things/{id}"} {
		v := valid()
		v.Route = route
		if err := (&Registry{}).Register(v); err != nil {
			t.Errorf("%s: %v", route, err)
		}
	}
}

// A4 §5 : dix cibles. Chacune trouve son objet par le segment {id}, ou par un
// champ du corps pour une route sans {id} ; « aucune » ne nomme rien.
func TestRegister_AcceptsTheTenTargets(t *testing.T) {
	targets := []Target{
		TargetMachine, TargetProbe, TargetJob, TargetResticLink, TargetService,
		TargetEnvironment, TargetProject, TargetSuite, TargetPlan,
	}
	for _, target := range targets {
		byPath := valid()
		byPath.Target = target
		if err := (&Registry{}).Register(byPath); err != nil {
			t.Errorf("%s by {id}: %v", target, err)
		}
		byBody := valid()
		byBody.Route, byBody.Params, byBody.Body = "POST /api/things", []string{}, []string{"thing_id", "port"}
		byBody.Target, byBody.TargetField = target, "thing_id"
		if err := (&Registry{}).Register(byBody); err != nil {
			t.Errorf("%s by a body field: %v", target, err)
		}
	}
	none := valid()
	none.Route, none.Params, none.Body, none.Target = "POST /api/things", []string{}, []string{"name"}, TargetNone
	if err := (&Registry{}).Register(none); err != nil {
		t.Errorf("none: %v", err)
	}
	if got := len(targets) + 1; got != 10 {
		t.Errorf("%d targets, A4 §5 says ten", got)
	}
}

// Un objet se nomme d'une seule façon : {id} ou un champ déclaré du corps,
// jamais les deux, jamais aucun ; « aucune » ne nomme rien.
func TestRegister_RefusesATargetWithoutItsObject(t *testing.T) {
	cases := map[string]func(*Verb){
		"service without {id} nor field": func(v *Verb) { v.Route, v.Params, v.Target = "POST /api/things", []string{}, TargetService },
		"field not in the body": func(v *Verb) {
			v.Route, v.Params, v.Body, v.Target, v.TargetField = "POST /api/things", []string{}, []string{"port"}, TargetService, "thing_id"
		},
		"both {id} and a field": func(v *Verb) { v.Body, v.Target, v.TargetField = []string{"thing_id"}, TargetService, "thing_id" },
		"none with {id}":        func(v *Verb) { v.Target = TargetNone },
		"a link on a machine":   func(v *Verb) { v.ThroughLink = true },
		"a link without {id}": func(v *Verb) {
			v.Route, v.Params, v.Body, v.Target, v.ThroughLink = "POST /api/things", []string{}, []string{"thing_id"}, TargetService, true
		},
		"none with a field": func(v *Verb) {
			v.Route, v.Params, v.Body, v.Target, v.TargetField = "POST /api/things", []string{}, []string{"thing_id"}, TargetNone, "thing_id"
		},
	}
	for name, mutate := range cases {
		v := valid()
		mutate(&v)
		if err := (&Registry{}).Register(v); !errors.Is(err, ErrTargetInvalid) {
			t.Errorf("%s: got %v, want ErrTargetInvalid", name, err)
		}
	}
}

// Une demande nomme l'objet visé : une machine ou, depuis T05-11, un service,
// et depuis T05-13 un projet (project.delete), toujours par {id}. Un autre
// objet attend le premier verbe à confirmer qui le vise.
func TestRegister_AVerbToConfirmTargetsAMachineAServiceOrAProject(t *testing.T) {
	for _, target := range []Target{TargetService, TargetProject} {
		named := confirmable()
		named.Target = target
		if err := (&Registry{}).Register(named); err != nil {
			t.Fatalf("%s: %v", target, err)
		}
	}
	cases := map[string]func(*Verb){
		"an environment": func(v *Verb) { v.Target = TargetEnvironment },
		"a suite":        func(v *Verb) { v.Target = TargetSuite },
		"a service named by the body": func(v *Verb) {
			v.Route, v.Params, v.Body, v.Target, v.TargetField = "POST /api/things", []string{}, []string{"service_id"}, TargetService, "service_id"
		},
		"a service named by a link": func(v *Verb) { v.Target, v.ThroughLink = TargetService, true },
	}
	for name, mutate := range cases {
		v := confirmable()
		mutate(&v)
		if err := (&Registry{}).Register(v); !errors.Is(err, ErrConfirmTarget) {
			t.Errorf("%s: got %v, want ErrConfirmTarget", name, err)
		}
	}
}

// Into nomme une cible connue, qui a un objet : « none » n'est pas une
// arrivée.
func TestRegister_IntoIsATargetWithAnObject(t *testing.T) {
	for _, into := range []Target{"galaxy", TargetNone} {
		v := confirmable()
		v.Target, v.Into = TargetService, into
		if err := (&Registry{}).Register(v); !errors.Is(err, ErrTargetInvalid) {
			t.Errorf("into %q: got %v, want ErrTargetInvalid", into, err)
		}
	}
}

// Le rangement de C1 : service.move et project.update s'inversent eux-mêmes,
// project.create par project.delete, qui se confirme ; service.move range dans
// un environnement, que la portée juge aussi.
func TestDefault_TheDirectoryVerbsOfC1(t *testing.T) {
	move, _ := Default.Lookup(MoveService)
	if move.Level != 1 || move.Reverse != MoveService || move.Target != TargetService || move.Into != TargetEnvironment {
		t.Errorf("service.move : %+v", move)
	}
	create, _ := Default.Lookup(CreateProject)
	if create.Level != 1 || create.Reverse != DeleteProject || create.Target != TargetNone {
		t.Errorf("project.create : %+v", create)
	}
	update, _ := Default.Lookup(UpdateProject)
	if update.Level != 1 || update.Reverse != UpdateProject || update.Target != TargetProject {
		t.Errorf("project.update : %+v", update)
	}
	remove, _ := Default.Lookup(DeleteProject)
	if !remove.AsksConfirmation() || remove.Reverse != "" || remove.Target != TargetProject {
		t.Errorf("project.delete : %+v", remove)
	}
}

func TestDefault_MachineDeleteAsksForAConfirmation(t *testing.T) {
	found, ok := Default.ByRoute("DELETE /api/machines/{id}")
	if !ok || found.ID != "machine.delete" || !found.AsksConfirmation() || found.Reverse != "" {
		t.Fatalf("got %+v %v", found, ok)
	}
}

func TestRegister_RefusesMalformedVerbs(t *testing.T) {
	cases := map[string]func(*Verb){
		"id without dot": func(v *Verb) { v.ID = "start" },
		"id uppercase":   func(v *Verb) { v.ID = "Thing.Start" },
		"read route":     func(v *Verb) { v.Route = "GET /api/things" },
		"outside api":    func(v *Verb) { v.Route = "POST /agent/things" },
		"no target":      func(v *Verb) { v.Target = "" },
		"unknown target": func(v *Verb) { v.Target = "disk" },
		"no label":       func(v *Verb) { v.Label = "" },
		"no summary":     func(v *Verb) { v.Summary = "" },
		"missing param":  func(v *Verb) { v.Params = nil },
		"invented param": func(v *Verb) { v.Params = []string{"id", "vmid"} },
	}
	for name, mutate := range cases {
		v := valid()
		mutate(&v)
		if err := (&Registry{}).Register(v); err == nil {
			t.Errorf("%s: registered", name)
		}
	}
}

func TestRegister_RefusesDuplicates(t *testing.T) {
	registry := &Registry{}
	registry.MustRegister(valid())
	if err := registry.Register(valid()); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("same id: %v", err)
	}
	other := valid()
	other.ID = "thing.other"
	if err := registry.Register(other); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("same route: %v", err)
	}
}

func TestCheck_CatchesAReverseThatDoesNotExist(t *testing.T) {
	registry := &Registry{}
	registry.MustRegister(valid())
	if err := registry.Check(); !errors.Is(err, ErrUnknownReverse) {
		t.Fatalf("got %v, want ErrUnknownReverse", err)
	}
}

// Le garde-fou de la décision 19 : tout verbe de niveau 1 déclare un inverse
// qui existe, et l'inverse de l'inverse est le verbe lui-même quand l'inverse
// est lui aussi de niveau 1.
func TestDefault_EveryVerbHasARealReverse(t *testing.T) {
	if err := Default.Check(); err != nil {
		t.Fatal(err)
	}
	for _, v := range Default.All() {
		back, _ := Default.Lookup(v.Reverse)
		if v.Level != 1 || back.Level != 1 {
			continue
		}
		if back.Reverse != v.ID {
			t.Errorf("%s -> %s -> %s: the reverse does not come back", v.ID, back.ID, back.Reverse)
		}
	}
}

func TestDefault_AcknowledgeStaysWithTheOperator(t *testing.T) {
	if acknowledge, found := Default.Lookup("alert.acknowledge"); !found || acknowledge.Token || acknowledge.Level < 3 {
		t.Fatalf("alert.acknowledge has no reverse: it must be registered closed to tokens, got %+v %v", acknowledge, found)
	}
}

func TestByRoute_FindsTheVerbOfARoute(t *testing.T) {
	found, ok := Default.ByRoute("POST /api/probes/{id}/actions/pause")
	if !ok || found.ID != "probe.pause" {
		t.Fatalf("got %+v %v", found, ok)
	}
	if deletion, ok := Default.ByRoute("DELETE /api/probes/{id}"); !ok || deletion.Token {
		t.Fatalf("a deletion without confirmation is registered closed to tokens, got %+v %v", deletion, ok)
	}
}

// Params et Body sont déclarés dans le registre : chaque verbe offert dit
// les segments de son chemin sans qu'on parse de texte.
func TestDefault_ParamsMatchTheRoutePath(t *testing.T) {
	for _, v := range Default.All() {
		if got := PathParams(v.Route); !slices.Equal(got, v.Params) {
			t.Errorf("%s: params %v, route says %v", v.ID, v.Params, got)
		}
	}
}

// Le cadrage #366 : un jeton lance, vérifie, parcourt et restaure à côté ;
// il ne crée, ne modifie ni ne supprime une cible, une sauvegarde ou une
// rétention. La liste des verbes restic ouverts à un jeton est exacte : un
// verbe restic de plus fait échouer ce test, et c'est à Lucas de le décider.
// Un verbe restic qui crée, modifie ou supprime (une destination externe, son
// plan) est de niveau 3 et fermé aux jetons : il n'est pas dans la liste, et le
// test le vérifie.
func TestDefault_ResticVerbsAreTheFourOfTheTicketAndNoWrite(t *testing.T) {
	want := []string{"restic.backup.run", "restic.backup.verify", "restic.backup.restore", "restic.backup.browse"}
	var got []string
	for _, offered := range Default.All() {
		if strings.HasPrefix(offered.ID, "restic.") && offered.Token {
			got = append(got, offered.ID)
		}
		if strings.HasPrefix(offered.ID, "restic.") && !offered.Token && offered.Level < 3 {
			t.Errorf("%s : un verbe restic fermé aux jetons est de niveau 3 ou 4", offered.ID)
		}
		// Un geste fermé aux jetons s'inscrit aussi (R-A4-1) : seul un verbe
		// ouvert ne touche à rien de cela.
		route := strings.ToLower(offered.Route)
		for _, forbidden := range []string{"retain", "forget", "prune", "restic-target", "retention"} {
			if offered.Token && strings.Contains(route, forbidden) {
				t.Errorf("%s : la route %s ouvre %s à un jeton", offered.ID, offered.Route, forbidden)
			}
		}
		if strings.HasPrefix(offered.ID, "restic.") && offered.Token && strings.HasPrefix(offered.Route, "PUT ") {
			t.Errorf("%s : un verbe restic ne modifie rien", offered.ID)
		}
		if strings.HasPrefix(offered.ID, "restic.") && offered.Token && strings.HasPrefix(offered.Route, "DELETE ") {
			t.Errorf("%s : un verbe restic ne supprime rien", offered.ID)
		}
	}
	if !slices.Equal(got, want) {
		t.Errorf("verbes restic %v, attendus %v", got, want)
	}
}

// Un verbe de dépôt restic vise le lien : {id} est la source, la cible suit.
func TestRegister_JudgesTheTargetKind(t *testing.T) {
	link := valid()
	link.Target = TargetResticLink
	if err := (&Registry{}).Register(link); err != nil {
		t.Fatalf("restic_link: %v", err)
	}
	unknown := valid()
	unknown.Target = "elsewhere"
	if err := (&Registry{}).Register(unknown); !errors.Is(err, ErrTargetInvalid) {
		t.Fatalf("unknown target: got %v, want ErrTargetInvalid", err)
	}
}

// R-A4-11 : verify et browse envoient leur ordre à la cible du dépôt, run et
// restore à la source seule.
func TestDefault_ResticVerbsThatReachTheTargetJudgeTheLink(t *testing.T) {
	for id, want := range map[string]Target{
		"restic.backup.verify": TargetResticLink, "restic.backup.browse": TargetResticLink,
		"restic.backup.run": TargetMachine, "restic.backup.restore": TargetMachine,
	} {
		found, ok := Default.Lookup(id)
		if !ok || found.Target != want {
			t.Errorf("%s: target %q, want %q", id, found.Target, want)
		}
	}
}

// R-A4-1 : chaque geste du registre a un niveau, de 1 à 4 ; le niveau 0 est
// une lecture (T11-01), et un niveau absent vaut 0 : refusé comme un inconnu.
func TestR_A4_1_EveryRegisteredGestureHasALevel(t *testing.T) {
	for _, v := range Default.All() {
		if v.Level < 1 || v.Level > 4 {
			t.Errorf("%s: level %d", v.ID, v.Level)
		}
	}
	for _, level := range []int{0, -1, 5} {
		v := valid()
		v.Level = level
		if err := (&Registry{}).Register(v); !errors.Is(err, ErrLevelInvalid) {
			t.Errorf("level %d: got %v, want ErrLevelInvalid", level, err)
		}
	}
}

// R-A4-2 : un geste de niveau 3 ou 4 n'est jamais offert à un jeton, et dit
// pourquoi. Il s'inscrit fermé, sans inverse, pour que son niveau se lise.
func TestR_A4_2_RegisterRefusesALevelThreeOrFourOpenToAToken(t *testing.T) {
	for _, level := range []int{3, 4} {
		open := closed()
		open.Level, open.Token = level, true
		if err := (&Registry{}).Register(open); !errors.Is(err, ErrTokenLevel) {
			t.Errorf("level %d open to a token: got %v, want ErrTokenLevel", level, err)
		}
		silent := closed()
		silent.Level, silent.Reason = level, ""
		if err := (&Registry{}).Register(silent); !errors.Is(err, ErrReasonMissing) {
			t.Errorf("level %d without a reason: got %v, want ErrReasonMissing", level, err)
		}
		reversible := closed()
		reversible.Level, reversible.Reverse = level, "thing.start"
		if err := (&Registry{}).Register(reversible); !errors.Is(err, ErrConfirmReverse) {
			t.Errorf("level %d with a reverse: got %v, want ErrConfirmReverse", level, err)
		}
		registry := &Registry{}
		accepted := closed()
		accepted.Level = level
		if err := registry.Register(accepted); err != nil {
			t.Errorf("level %d closed to tokens: %v", level, err)
		}
		if found, ok := registry.ByRoute(accepted.Route); !ok || found.Level != level || found.Token {
			t.Errorf("level %d: route reads %+v %v", level, found, ok)
		}
	}
	for _, v := range Default.All() {
		if v.Level >= 3 && v.Token {
			t.Errorf("%s: level %d open to a token", v.ID, v.Level)
		}
	}
}

// R-A4-4 : un verbe de niveau 1 nomme un inverse qui existe ; l'inverse peut
// être de niveau 2. Un inverse qui ne rend pas l'état exact n'en est pas un :
// supprimer un instantané passe au niveau 2, sans inverse.
func TestR_A4_4_ALevelOneVerbNamesARegisteredReverse(t *testing.T) {
	withoutReverse := valid()
	withoutReverse.Reverse = ""
	if err := (&Registry{}).Register(withoutReverse); !errors.Is(err, ErrNoReverse) {
		t.Fatalf("level 1 without a reverse: got %v, want ErrNoReverse", err)
	}
	registry := &Registry{}
	registry.MustRegister(valid())
	if err := registry.Check(); !errors.Is(err, ErrUnknownReverse) {
		t.Fatalf("unknown reverse: got %v, want ErrUnknownReverse", err)
	}
	stop := confirmable()
	stop.ID, stop.Route = "thing.stop", "POST /api/things/{id}/actions/stop"
	registry.MustRegister(stop)
	if err := registry.Check(); err != nil {
		t.Fatalf("a reverse of level 2: %v", err)
	}
	snapshot, _ := Default.Lookup("proxmox.vm.snapshot")
	deletion, _ := Default.Lookup("proxmox.vm.snapshot_delete")
	if snapshot.Level != 1 || snapshot.Reverse != deletion.ID || deletion.Level != 2 || deletion.Reverse != "" {
		t.Fatalf("snapshot %+v, snapshot_delete %+v", snapshot, deletion)
	}
	if err := Default.Check(); err != nil {
		t.Fatal(err)
	}
}

// declaring est un geste à deux routes : créer sans {id}, modifier sur {id}.
func declaring() Verb {
	return Verb{
		ID: "thing.declare", Route: "POST /api/things", Params: []string{}, Body: []string{"name"}, Target: TargetNone,
		Label: "l", Summary: "s", Reverse: "thing.declare", Level: 1, Token: true, Bounded: true,
		Also: []Form{{Route: "PUT /api/things/{id}", Params: []string{"id"}, Target: TargetService}},
	}
}

// Chaque route d'un geste se lit par ByRoute, avec ses segments et sa
// cible ; ByParams retrouve celle d'une demande par ses segments.
func TestRegister_AVerbHasEachOfItsRoutes(t *testing.T) {
	registry := &Registry{}
	registry.MustRegister(declaring())
	create, found := registry.ByRoute("POST /api/things")
	if !found || create.ID != "thing.declare" || create.Target != TargetNone || len(create.Params) != 0 {
		t.Fatalf("create %+v %v", create, found)
	}
	update, found := registry.ByRoute("PUT /api/things/{id}")
	if !found || update.ID != "thing.declare" || update.Target != TargetService || !slices.Equal(update.Params, []string{"id"}) {
		t.Fatalf("update %+v %v", update, found)
	}
	if byParams, found := registry.ByParams("thing.declare", []string{"id"}); !found || byParams.Route != update.Route {
		t.Fatalf("by params {id}: %+v %v", byParams, found)
	}
	if byParams, found := registry.ByParams("thing.declare", nil); !found || byParams.Route != create.Route {
		t.Fatalf("by no params: %+v %v", byParams, found)
	}
	if _, found := registry.ByParams("thing.declare", []string{"vmid"}); found {
		t.Fatal("params of no route found a route")
	}
}

// Une autre route se juge comme la première ; deux routes aux mêmes
// segments ne se distingueraient pas à la confirmation ; seul un verbe de
// niveau 1 ouvert aux jetons est borné.
func TestRegister_RefusesMalformedRoutesAndBounds(t *testing.T) {
	cases := map[string]struct {
		mutate func(*Verb)
		want   error
	}{
		"also a read":       {func(v *Verb) { v.Also[0].Route = "GET /api/things/{id}" }, ErrRouteInvalid},
		"also wrong params": {func(v *Verb) { v.Also[0].Params = []string{} }, ErrParamsMismatch},
		"also no target":    {func(v *Verb) { v.Also[0].Target = "" }, ErrTargetInvalid},
		"same params": {func(v *Verb) {
			v.Also[0].Route, v.Also[0].Params, v.Also[0].Target = "PUT /api/things", []string{}, TargetNone
		}, ErrFormsAmbiguous},
		"bounded level 2": {func(v *Verb) { v.Level, v.Reverse, v.Target = 2, "", TargetMachine }, ErrBoundedLevel},
		"bounded closed":  {func(v *Verb) { v.Token = false }, ErrBoundedLevel},
	}
	for label, c := range cases {
		v := declaring()
		v.Also = slices.Clone(v.Also)
		c.mutate(&v)
		if err := (&Registry{}).Register(v); !errors.Is(err, c.want) {
			t.Errorf("%s: got %v, want %v", label, err, c.want)
		}
	}
	registry := &Registry{}
	registry.MustRegister(valid())
	taken := declaring()
	taken.Also = []Form{{Route: valid().Route, Params: []string{"id"}, Target: TargetMachine}}
	if err := registry.Register(taken); !errors.Is(err, ErrDuplicate) {
		t.Errorf("a second route already opened: got %v, want ErrDuplicate", err)
	}
}

// R-OBJ-8 : un service partagé se montre par un lien « dépend de ». Le lien
// se déclare et se retire par verbe, au niveau 1, l'un défaisant l'autre ; les
// deux visent le service qui dépend, le second par l'extrémité from du lien.
func TestR_OBJ_8_LinkVerbsAreLevelOneAndReverseEachOther(t *testing.T) {
	declare, declared := Default.Lookup("link.declare")
	remove, removed := Default.Lookup("link.remove")
	if !declared || !removed {
		t.Fatalf("link.declare %v, link.remove %v: both are registered", declared, removed)
	}
	if declare.Route != "POST /api/directory/links" || remove.Route != "DELETE /api/directory/links/{id}" {
		t.Errorf("routes: %q, %q", declare.Route, remove.Route)
	}
	for _, v := range []Verb{declare, remove} {
		if v.Level != 1 || !v.Token || v.AsksConfirmation() {
			t.Errorf("%s: level %d, token %v, want level 1 open to tokens", v.ID, v.Level, v.Token)
		}
		if v.Target != TargetService {
			t.Errorf("%s: target %q, want the service that depends", v.ID, v.Target)
		}
	}
	if declare.Reverse != remove.ID || remove.Reverse != declare.ID {
		t.Errorf("reverses: %s -> %s, %s -> %s", declare.ID, declare.Reverse, remove.ID, remove.Reverse)
	}
	if declare.TargetField != "from_service_id" || declare.ThroughLink {
		t.Errorf("link.declare judges %q (through a link: %v), want from_service_id", declare.TargetField, declare.ThroughLink)
	}
	if !remove.ThroughLink || remove.TargetField != "" {
		t.Errorf("link.remove: through a link %v, field %q, want the from end of the link", remove.ThroughLink, remove.TargetField)
	}
	if err := Default.Check(); err != nil {
		t.Errorf("check: %v", err)
	}
}
