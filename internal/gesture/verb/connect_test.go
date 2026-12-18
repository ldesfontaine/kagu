package verb

import "testing"

// R-G2-10 : un verbe coché d'avance existe, est de niveau 1 et ouvert aux
// jetons ; la liste ne porte aucun verbe de niveau 2.
func TestR_G2_10_TheVerbsCheckedForAnAgentAreLevelOneAndOpenToTokens(t *testing.T) {
	checked := Default.AgentConnectionVerbs()
	if len(checked) != len(agentConnection)+1 || checked[len(checked)-1] != LogsRead {
		t.Fatalf("checked = %v, want the connection verbs then %s", checked, LogsRead)
	}
	for _, id := range agentConnection {
		found, known := Default.Lookup(id)
		if !known || !found.Token || found.Level != 1 {
			t.Errorf("%s is checked for an agent but is not a level 1 verb open to tokens: %+v", id, found)
		}
	}
}
