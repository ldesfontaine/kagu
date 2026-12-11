package deploy_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/deploy"
	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/edge/store"
	"github.com/ldesfontaine/kagu/internal/edge/store/storetest"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// T06-25 (PREP-T06-25.md) : une valeur saisie part dans le secret scellé de
// l'ordre, sous {"set": {...}} ; les paramètres ne portent que ses noms
// (env_change.set) ; le run et l'audit disent les noms, jamais une valeur.

// variableWitness est une valeur témoin : elle n'est qu'ici et dans le
// secret de l'ordre.
const variableWitness = "TEMOIN-t0625-une-valeur-saisie-ne-se-garde-pas" // gitleaks:allow

const variableMachineID = "11111111-2222-4333-8444-5555555525d3"

// sentOrders garde les ordres que le serveur pousse à l'agent, tels qu'ils
// voyagent (secret scellé).
type sentOrders struct{ bodies []agentwire.OrderBody }

func (s *sentOrders) Command(_ string, command agentwire.Command) error {
	var body agentwire.OrderBody
	if err := json.Unmarshal(command.Order.Body, &body); err != nil {
		return err
	}
	s.bodies = append(s.bodies, body)
	return nil
}

// sealedBench : le composant de déploiement, un vrai composant action sur
// une vraie base, une machine en ligne qui peut déployer.
type sealedBench struct {
	service   *deploy.Service
	serviceID string
	db        *store.DB
	orders    *sentOrders
	logs      *bytes.Buffer
}

func newSealedBench(t *testing.T) *sealedBench {
	t.Helper()
	ctx := context.Background()
	db := storetest.Open(t)
	logs := &bytes.Buffer{}
	logger := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	machines := machine.New(db, machine.NewSessions(), logger)
	enrolled := storetest.EnrollMachine(t, machines, variableMachineID, "vps-paris-1")
	session, err := machines.Connect(ctx, enrolled, "192.0.2.1", "v0.0.1", "observe,docker.deploy,docker.update", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { machines.Disconnect(session) })
	storetest.AnnounceKinds(t, machines, enrolled.Agent.ID)
	if err := machines.NoteRootDir(ctx, session.AgentID, "/srv/apps"); err != nil {
		t.Fatal(err)
	}
	orders := &sentOrders{}
	actions := action.New(db, machines, logger)
	actions.SetAuditor(audit.New(db, logger))
	actions.SetKey(action.GenerateKey())
	actions.SetCommander(orders)

	// L'annuaire et les lectures de la base, câblés comme le serveur
	// (cmd/kagu/components.go) : le run se rattache à un service qui existe.
	declared := directory.New(db, logger)
	project, err := declared.CreateProject(ctx, directory.ProjectDefinition{Name: "cloud"})
	if err != nil {
		t.Fatal(err)
	}
	created, err := declared.CreateService(ctx, directory.ServiceDefinition{
		MachineID: variableMachineID, Name: "nextcloud", Nature: directory.NatureApplication, Origin: directory.OriginCompose,
		ComposeProject: "nextcloud", EnvironmentID: project.Environments[0].ID,
		Units: []directory.UnitDefinition{
			{Name: "app", Image: "nextcloud", Version: "29.0.4", Ports: []string{"8080:80"}, DataMounts: []directory.DataMount{{Name: "data", Path: "/var/www/html"}}},
			{Name: "db", Image: "postgres", Version: "16.4"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	deployer := deploy.New(db, declared, machines, db, db, actions, logger)
	actions.SetServiceUpdates(deployer)
	actions.SetServiceLives(deployer)
	return &sealedBench{service: deployer, serviceID: created.ID, db: db, orders: orders, logs: logs}
}

// R-D3-2 : la valeur voyage dans le secret scellé de l'ordre, et seulement
// là. Le secret ouvert est exactement {"set": {"SMTP_PASSWORD": témoin}} ;
// les paramètres de l'ordre, action_runs.params, l'audit et le journal du
// serveur portent le nom, jamais la valeur ; l'audit ne dit plus « env: sent ».
func TestR_D3_2_AValueTravelsOnlyInTheSealedSecretOfTheOrder(t *testing.T) {
	b := newSealedBench(t)
	ctx := context.Background()
	run, err := sendVariables(ctx, b.service, b.serviceID, map[string]string{"SMTP_PASSWORD": variableWitness}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.orders.bodies) != 1 {
		t.Fatalf("%d orders left", len(b.orders.bodies))
	}
	body := b.orders.bodies[0]

	// Le secret, ouvert comme l'agent l'ouvre.
	opened, err := storetest.OpenedOrder(body)
	if err != nil {
		t.Fatal(err)
	}
	var secret map[string]map[string]string
	if err := json.Unmarshal(opened.Secret, &secret); err != nil {
		t.Fatalf("secret %s: %v", opened.Secret, err)
	}
	if len(secret) != 1 || len(secret["set"]) != 1 || secret["set"]["SMTP_PASSWORD"] != variableWitness {
		t.Fatalf("the secret is not {\"set\": {\"SMTP_PASSWORD\": …}}: %s", opened.Secret)
	}
	// Ce qui voyage : le champ scellé, jamais la valeur en clair.
	if travelled, _ := json.Marshal(body); bytes.Contains(travelled, []byte(variableWitness)) {
		t.Fatal("the value travels in the clear")
	}

	// Les paramètres disent le nom, dans env_change.set.
	var params struct {
		EnvChange struct {
			Set []string `json:"set"`
		} `json:"env_change"`
	}
	if err := json.Unmarshal(body.Params, &params); err != nil {
		t.Fatal(err)
	}
	if len(params.EnvChange.Set) != 1 || params.EnvChange.Set[0] != "SMTP_PASSWORD" {
		t.Fatalf("env_change.set: %s", body.Params)
	}

	stored, err := b.db.GetActionRun(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(stored.Params, []byte(variableWitness)) || !bytes.Contains(stored.Params, []byte("SMTP_PASSWORD")) {
		t.Fatalf("action_runs.params: %s", stored.Params)
	}

	events, err := b.db.ListAuditEvents(ctx, audit.Query{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	named := false
	for _, event := range events {
		text := fmt.Sprintf("%+v", event)
		if strings.Contains(text, variableWitness) {
			t.Fatalf("the audit holds the value: %s", text)
		}
		if event.Action != audit.ActionOrder {
			continue
		}
		if event.Details["env"] == "sent" {
			t.Errorf("the audit still says env: sent: %s", text)
		}
		named = named || strings.Contains(fmt.Sprint(event.Details), "SMTP_PASSWORD")
	}
	if !named {
		t.Errorf("no order event names SMTP_PASSWORD: %+v", events)
	}
	if strings.Contains(b.logs.String(), variableWitness) {
		t.Fatalf("the server log holds the value:\n%s", b.logs.String())
	}
}

// Un redéploiement porte le changement comme un premier déploiement.
func TestR_D3_2_ARedeployCarriesTheChangeToo(t *testing.T) {
	b := newBench("observe,docker.deploy,docker.update", fakeRuns{folder: succeededRun()})
	if _, err := sendVariables(context.Background(), b.service, serviceID, map[string]string{"SMTP_PASSWORD": variableWitness}, true); err != nil {
		t.Fatal(err)
	}
	order := b.sender.sent[0]
	if order.Kind != agentwire.KindDockerUpdate || !bytes.Contains(order.Secret, []byte(variableWitness)) {
		t.Fatalf("order %s, secret %s", order.Kind, order.Secret)
	}
	if bytes.Contains(order.Params, []byte(variableWitness)) || !bytes.Contains(order.Params, []byte(`"env_change"`)) {
		t.Fatalf("params %s", order.Params)
	}
}

// Sans valeur, aucun secret ne part : le .env de la machine reste (R-SEC-5).
func TestR_D3_2_WithoutVariablesNoSecretLeaves(t *testing.T) {
	for name, variables := range map[string]map[string]string{"absentes": nil, "vides": {}} {
		b := newBench("observe,docker.deploy", fakeRuns{})
		if _, err := sendVariables(context.Background(), b.service, serviceID, variables, false); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if order := b.sender.sent[0]; order.Secret != nil || order.SecretLabel != "" {
			t.Fatalf("%s: a secret left without a value: %+v", name, order)
		}
	}
}

// Une valeur se juge à la saisie, avant tout ordre (D3 §5, §6) : 4 Kio au
// plus, sans retour à la ligne, sans ' ni caractère nul ; un nom au motif de
// D3 §5. Le refus a sa clé et ne répète jamais la valeur.
func TestR_D3_2_AValueIsJudgedBeforeAnyOrder(t *testing.T) {
	const tail = "-TEMOIN-REFUS" // gitleaks:allow
	cases := []struct {
		name      string
		variables map[string]string
	}{
		{"retour à la ligne", map[string]string{"SMTP_PASSWORD": "a\nB=b" + tail}},
		{"retour chariot", map[string]string{"SMTP_PASSWORD": "a\rb" + tail}},
		{"guillemet simple", map[string]string{"SMTP_PASSWORD": "l'apostrophe" + tail}},
		{"caractère nul", map[string]string{"SMTP_PASSWORD": "a\x00b" + tail}},
		{"pas de l'UTF-8", map[string]string{"SMTP_PASSWORD": "\xff\xfe" + tail}},
		{"antislash final impair", map[string]string{"SMTP_PASSWORD": "fin" + tail + `\`}},
		{"4 Kio et un octet", map[string]string{"SMTP_PASSWORD": strings.Repeat("v", 4<<10+1-len(tail)) + tail}},
		{"nom hors motif", map[string]string{"1SMTP": "valeur" + tail}},
		{"nom avec un égal", map[string]string{"A=B": "valeur" + tail}},
		{"nom vide", map[string]string{"": "valeur" + tail}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b := newBench("observe,docker.deploy", fakeRuns{})
			_, err := sendVariables(context.Background(), b.service, serviceID, c.variables, false)
			if key, ok := refusal.KeyOf(err); !ok || key != "deploy.variable_invalid" {
				t.Fatalf("got %v, want deploy.variable_invalid", err)
			}
			if strings.Contains(err.Error(), tail) {
				t.Fatalf("the refusal repeats the value: %v", err)
			}
			if len(b.sender.sent) != 0 {
				t.Fatal("an order left")
			}
		})
	}

	// Le témoin : la plus grande valeur admise passe.
	b := newBench("observe,docker.deploy", fakeRuns{})
	largest := strings.Repeat("v", 4<<10-len(" #$\"")) + " #$\""
	if _, err := sendVariables(context.Background(), b.service, serviceID, map[string]string{"smtp_password": largest}, false); err != nil {
		t.Fatalf("the largest value is refused: %v", err)
	}
	if !bytes.Contains(b.sender.sent[0].Secret, []byte("smtp_password")) {
		t.Fatalf("the value did not reach the secret: %s", b.sender.sent[0].Secret)
	}
}

// Des valeurs qui, ensemble, ne tiennent pas dans le secret d'un ordre sont
// refusées avant l'envoi (la clé est un point ouvert, P6).
func TestR_D3_2_ValuesThatDoNotFitAnOrderAreRefused(t *testing.T) {
	variables := map[string]string{}
	for index := range agentwire.MaxSecretBytes/(4<<10) + 1 {
		variables[fmt.Sprintf("VALEUR_%02d", index)] = strings.Repeat("v", 4<<10)
	}
	b := newBench("observe,docker.deploy", fakeRuns{})
	_, err := sendVariables(context.Background(), b.service, serviceID, variables, false)
	if _, ok := refusal.KeyOf(err); !ok {
		t.Fatalf("got %v, want a refusal", err)
	}
	if len(b.sender.sent) != 0 {
		t.Fatal("an order left")
	}
}

// R-D3-8 : avant l'envoi, le serveur refuse une variable obligatoire qui
// manque et ne se tire pas, avec son nom ; une valeur posée par ce geste la
// fait passer ; une tirée qui manque part (T06-26 la tire) ; une facultative
// qui manque aussi.
func TestR_D3_8_AMissingRequiredVariableThatIsNotDrawnIsRefusedBeforeSending(t *testing.T) {
	missing, seen := new(false), new(true)
	cases := []struct {
		name      string
		variable  declaredVariable
		variables map[string]string
		refused   bool
	}{
		{"obligatoire saisie, manque", declaredVariable{name: "SMTP_PASSWORD", required: true, present: missing}, nil, true},
		{"obligatoire saisie, posée par ce geste", declaredVariable{name: "SMTP_PASSWORD", required: true, present: missing}, map[string]string{"SMTP_PASSWORD": "valeur"}, false},
		{"obligatoire saisie, un autre nom posé", declaredVariable{name: "SMTP_PASSWORD", required: true, present: missing}, map[string]string{"SMTP_HINT": "x"}, true},
		{"obligatoire saisie, vue sur la machine", declaredVariable{name: "SMTP_PASSWORD", required: true, present: seen}, nil, false},
		{"obligatoire tirée, manque", declaredVariable{name: "DB_PASSWORD", required: true, generated: true, present: missing}, nil, false},
		{"facultative saisie, manque", declaredVariable{name: "SMTP_PASSWORD", present: missing}, nil, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			service := withVariables(nextcloud(), c.variable)
			sender := &fakeSender{}
			s := deploy.New(fakeServices{service: service}, nil, &fakeMachines{status: activeMachine("observe,docker.deploy")}, &fakeRuns{}, nil, sender, slog.New(slog.DiscardHandler))
			_, err := sendVariables(context.Background(), s, serviceID, c.variables, false)
			if !c.refused {
				if err != nil || len(sender.sent) != 1 {
					t.Fatalf("refused: %v", err)
				}
				return
			}
			if key, ok := refusal.KeyOf(err); !ok || key != "deploy.variable_missing" {
				t.Fatalf("got %v, want deploy.variable_missing", err)
			}
			var names *deploy.MissingVariablesError
			if !errors.As(err, &names) || !slices.Equal(names.Names, []string{c.variable.name}) {
				t.Errorf("the refusal does not carry the name %s: %v", c.variable.name, err)
			}
			if len(sender.sent) != 0 {
				t.Fatal("an order left")
			}
		})
	}
}

// Une erreur du composant action passe telle quelle : le témoin que le pont
// n'avale rien.
func TestR_D3_2_TheSenderRefusalPassesOn(t *testing.T) {
	b := newBench("observe,docker.deploy", fakeRuns{})
	b.sender.err = action.ErrMachineOffline
	if _, err := sendVariables(context.Background(), b.service, serviceID, map[string]string{"SMTP_PASSWORD": "valeur"}, false); !errors.Is(err, action.ErrMachineOffline) {
		t.Fatalf("got %v", err)
	}
}
