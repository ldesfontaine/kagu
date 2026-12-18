import { useAPITokens } from "../api/apiTokens";
import { useGestures } from "../api/gestures";
import { useMCPCheck } from "../api/mcpCheck";
import { Failure } from "../components/Failure";
import { PageHead } from "../components/PageHead";
import { VerbRequestsCard } from "../components/VerbRequestsCard";
import { useT } from "../i18n/context";
import { agentsBlockAnchors } from "../lib/agentsPage";
import { SettingsSection } from "./settings/SettingsSection";
import { ActivityBlock } from "./agents/ActivityBlock";
import { APITokensBlock } from "./agents/APITokensBlock";
import { GesturesBlock } from "./agents/GesturesBlock";
import { McpBlock } from "./agents/McpBlock";

// « Agents IA » (G2) : tout ce qui touche aux accès par jeton, en cinq blocs
// dans cet ordre : les demandes (masquées sans demande), les jetons (où l'on
// branche un agent IA, une fois pour tout {product}), l'activité, le point
// MCP, la table des gestes. Chaque bloc lit sa ressource : l'une qui échoue ne
// retient pas les autres.
export function AgentsPage() {
  const t = useT();
  const tokens = useAPITokens();
  const check = useMCPCheck();
  const gestures = useGestures();
  return (
    <>
      <PageHead title={t("nav.agents")} subtitle={t("agents.subtitle")} />
      <div id={agentsBlockAnchors.requests}>
        <VerbRequestsCard />
      </div>
      {tokens.data !== null && (
        <SettingsSection id={agentsBlockAnchors.tokens} titleKey="agents.tokens_title" text={t("api_token.text")}>
          <APITokensBlock state={tokens.data} reload={tokens.reload} />
        </SettingsSection>
      )}
      <Failure error={tokens.error} />
      <ActivityBlock tokens={tokens.data?.tokens ?? []} />
      {check.data !== null && <McpBlock check={check.data} reload={check.reload} />}
      <Failure error={check.error} />
      {gestures.data !== null && <GesturesBlock gestures={gestures.data.gestures} />}
      <Failure error={gestures.error} />
    </>
  );
}
