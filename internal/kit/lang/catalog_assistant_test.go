package lang

import (
	"regexp"
	"slices"
	"strings"
	"testing"
)

// PREP T08-04 : les mots de l'assistant, des verbes et de la carte de demande.
// Les clés sont proposées (PREP-T08-04.md §4, P11) ; le test suit le nom que
// le code retiendra en les changeant ici, rien d'autre. Le vocabulaire est
// celui de 05-vocabulaire.md : « mode », « observé », « géré », « libre » ne
// s'affichent jamais.

var assistantKeys = []string{
	// Les verbes du registre (api_token.* : Label et Summary).
	"api_token.verb_catalog_install", "api_token.verb_catalog_install_text",
	"api_token.verb_service_discard", "api_token.verb_service_discard_text",
	// La carte de demande d'un jeton.
	"verb_request.catalog_install",
	// L'assistant : les quatre champs, le repli, les machines grisées.
	"catalog.field_project", "catalog.field_environment", "catalog.field_address", "catalog.field_secrets",
	"catalog.secrets_drawn", "catalog.secret_typed_required", "catalog.no_index",
	"catalog.service_name", "catalog.machine_choice", "catalog.machine_update_agent",
	// Les refus.
	"catalog.secret_required", "catalog.secret_unknown", "catalog.model_changed",
	"catalog.infra_closed_to_tokens", "catalog.token_secret_forbidden",
	// R-D6-14 (b).
	"catalog.first_account_warning",
}

func TestR_D6_6_TheAssistantAndItsVerbsSpeakInBothLanguages(t *testing.T) {
	catalogs, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, code := range Codes() {
		catalog := catalogs[code]
		for _, key := range assistantKeys {
			if !slices.Contains(catalog.Keys(), key) || strings.TrimSpace(catalog.Get(key)) == "" {
				t.Errorf("%s has no text for %s", code, key)
			}
		}
	}
}

// R-D6-6 : les mots visibles de l'assistant sont ceux de 05-vocabulaire.md ;
// les quatre mots interdits n'y sont pas (« mode », « observé », « géré »,
// « libre »), ni le mot d'un produit (le modèle est remplaçable).
func TestR_D6_6_TheAssistantWordsAvoidTheForbiddenVocabulary(t *testing.T) {
	catalogs, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	forbidden := regexp.MustCompile(`(?i)\b(mode|observ[ée]s?|g[ée]r[ée]s?|libres?|managed|observed|free mode)\b`)
	for _, key := range assistantKeys {
		if !strings.HasPrefix(key, "catalog.") {
			continue
		}
		if text := catalogs[French].Get(key); forbidden.MatchString(text) {
			t.Errorf("fr %s = %q: a word of the forbidden vocabulary", key, text)
		}
	}
}

// R-D6-14 (b) : l'avertissement dit la phrase de la fiche : « Créez votre compte
// maintenant : tant que ce n'est pas fait, le premier venu peut le faire ».
func TestR_D6_14_TheFirstAccountWarningSaysItPlainly(t *testing.T) {
	catalogs, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	text := catalogs[French].Get("catalog.first_account_warning")
	for _, part := range []string{"Créez votre compte maintenant", "le premier venu"} {
		if !strings.Contains(text, part) {
			t.Errorf("fr catalog.first_account_warning = %q: want %q", text, part)
		}
	}
	if english := catalogs[English].Get("catalog.first_account_warning"); strings.TrimSpace(english) == "" || strings.Contains(english, "premier venu") {
		t.Errorf("en catalog.first_account_warning = %q: want an English sentence", english)
	}
}

// « tirés sur la machine » : le mot du champ « Secrets » (D6 §5, R-D6-6).
func TestR_D6_6_TheSecretsFieldSaysDrawnOnTheMachine(t *testing.T) {
	catalogs, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if text := catalogs[French].Get("catalog.secrets_drawn"); !strings.Contains(text, "tirés sur la machine") {
		t.Errorf("fr catalog.secrets_drawn = %q: want « tirés sur la machine »", text)
	}
}
