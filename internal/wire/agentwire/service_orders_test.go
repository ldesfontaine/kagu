package agentwire

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
)

// Les genres qui visent un service déployé (D1 § « Ordres »).
var serviceOrderKinds = []Kind{KindDockerStop, KindDockerStart, KindDockerRemove, KindDockerPurge, KindDockerHealth}

// serviceOrderSample est ce que le serveur signe pour ces genres (R-D1-7) :
// le service, son projet Compose et son dossier, dans cet ordre. Le type réel
// du registre doit s'écrire ainsi par json.Marshal, champ pour champ.
type serviceOrderSample struct {
	ServiceID string `json:"service_id"`
	Project   string `json:"project"`
	Folder    string `json:"folder"`
}

func nestedServiceSample() serviceOrderSample {
	return serviceOrderSample{ServiceID: "svc_1", Project: "jiffy_nextcloud-production", Folder: "jiffy/nextcloud-production"}
}

// R-D1-7, R-A1-1 : chaque genre est déclaré une fois, avec le droit d'un
// ordre sur un dossier qui existe (docker.update, rien de nouveau), sans
// secret, et son journal garde le service, le projet et le dossier.
func TestR_D1_7_ServiceOrdersCarryTheirFolder(t *testing.T) {
	for _, kind := range serviceOrderKinds {
		t.Run(string(kind), func(t *testing.T) {
			spec, known := SpecOf(kind)
			if !known {
				t.Fatalf("%s is not in the registry", kind)
			}
			if spec.Right != agentpolicy.CapabilityDockerUpdate || spec.RightIsComputed() {
				t.Errorf("right %q (computed %v), want %s", spec.Right, spec.RightIsComputed(), agentpolicy.CapabilityDockerUpdate)
			}
			if spec.CarriesSecret() {
				t.Error("an order on an existing folder carries no secret")
			}
			if want := []string{"service_id", "project", "folder"}; !reflect.DeepEqual(spec.Journal, want) {
				t.Errorf("journal %v, want %v", spec.Journal, want)
			}
			order, err := Decode(kind, encodeSample(t, nestedServiceSample()))
			if err != nil {
				t.Fatalf("decode: %v", err)
			}
			want := map[string]string{"service_id": "svc_1", "project": "jiffy_nextcloud-production", "folder": "jiffy/nextcloud-production"}
			if got := order.JournalValues(); !reflect.DeepEqual(got, want) {
				t.Errorf("journal values %v, want %v", got, want)
			}
		})
	}
}

// Un ordre qui vise un dossier existant n'apporte rien d'autre : ni compose,
// ni .env, ni option de Compose. Un champ de plus, un secret, ou des octets
// qui ne sont pas ceux de json.Marshal sont refusés avant tout jugement
// (R-A1-2, R-A1-4) : « down -v » ne se glisse pas dans docker.remove.
func TestR_D1_7_ServiceOrdersCarryNothingElse(t *testing.T) {
	smuggled := []string{
		`{"service_id":"svc_1","project":"jiffy_nextcloud-production","folder":"jiffy/nextcloud-production","volumes":true}`,
		`{"service_id":"svc_1","project":"jiffy_nextcloud-production","folder":"jiffy/nextcloud-production","compose":"services: {}"}`,
		`{"folder":"jiffy/nextcloud-production","project":"jiffy_nextcloud-production","service_id":"svc_1"}`,
		`{"service_id":"svc_1","project":"jiffy_nextcloud-production","folder":"jiffy/nextcloud-production"} `,
	}
	for _, kind := range serviceOrderKinds {
		if _, known := SpecOf(kind); !known {
			t.Errorf("%s is not in the registry", kind)
			continue
		}
		for _, raw := range smuggled {
			if _, err := Decode(kind, json.RawMessage(raw)); !errors.Is(err, ErrNotCanonical) {
				t.Errorf("%s accepted %s: %v", kind, raw, err)
			}
		}
		if _, err := DecodeSecret(kind, json.RawMessage(`{"env":"A=1"}`)); !errors.Is(err, ErrNotCanonical) {
			t.Errorf("%s accepted a secret: %v", kind, err)
		}
	}
}

// Les genres sont annoncés par l'agent (R-B2-8) : le serveur ne les envoie
// qu'à un agent qui les sait.
func TestR_D1_7_ServiceOrdersAreAnnounced(t *testing.T) {
	announced := AnnouncedKinds()
	for _, kind := range serviceOrderKinds {
		if revision, found := announced[string(kind)]; !found || revision < 1 {
			t.Errorf("%s is not announced (%d)", kind, revision)
		}
	}
}
