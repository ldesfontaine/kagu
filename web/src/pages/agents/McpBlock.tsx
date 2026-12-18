import type { MCPCheck, MCPCheckState } from "../../api/mcpCheck";
import { Button } from "../../components/Button";
import { TokenBox } from "../../components/Copy";
import { Pill } from "../../components/Pill";
import { SettingBlock, SettingRow } from "../../components/SettingRow";
import { useNow } from "../../hooks/useNow";
import { useT } from "../../i18n/context";
import type { Tone } from "../../lib/tone";
import { ago } from "../../lib/time";
import { agentsBlockAnchors } from "../../lib/agentsPage";
import { SettingsSection } from "../settings/SettingsSection";

// La pastille de chaque verdict : joignable va ; sans ses outils ou une
// réponse inattendue demandent un regard ; rien qui répond est un danger ;
// non réglé n'est pas un défaut, Kagu marche sans.
const tones: Record<MCPCheckState, Tone> = {
  not_configured: "neutral",
  reachable: "ok",
  group_missing: "warn",
  unreachable: "danger",
  invalid_answer: "warn",
};

// Le bloc « Point MCP » (décision #578) : ce que GET /api/settings/mcp dit
// encore de mcp-maison, s'il répond et combien d'outils il sert. T11-21 lui
// donne l'adresse /mcp du serveur. Rien n'est vérifié en fond : la ligne relit à
// l'ouverture et au bouton.
export function McpBlock({ check, reload }: { check: MCPCheck; reload: () => void }) {
  const t = useT();
  return (
    <SettingsSection id={agentsBlockAnchors.mcp} titleKey="agents.mcp_title" text={t("ai_agent.intro")}>
      <MCPCheckRows check={check} reload={reload} />
    </SettingsSection>
  );
}

function MCPCheckRows({ check, reload }: { check: MCPCheck; reload: () => void }) {
  const t = useT();
  const now = useNow();
  const reachable = check.state === "reachable";
  return (
    <>
      <SettingBlock>
        <p className="secondary">{t("ai_agent.never")}</p>
      </SettingBlock>
      <SettingRow label={t("ai_agent.title")} description={t("ai_agent.checked_at", ago(t, check.checked_at, now))}>
        <Pill tone={tones[check.state]}>{t(`ai_agent.state_${check.state}`)}</Pill>
        <Button icon="refresh" onClick={reload}>
          {t("ai_agent.check")}
        </Button>
      </SettingRow>
      {check.url !== "" && (
        <SettingRow label={t("ai_agent.url_label")}>
          <span className="mono">{check.url}</span>
        </SettingRow>
      )}
      {reachable && (
        <SettingRow label={t("ai_agent.version_label")} description={t("ai_agent.tools", check.kagu_tools)}>
          <span className="mono">{check.version === "" ? t("ai_agent.version_unknown") : check.version}</span>
        </SettingRow>
      )}
      {!reachable && (
        <SettingBlock>
          <p className="secondary">{t(`ai_agent.hint_${check.state}`)}</p>
        </SettingBlock>
      )}
      {check.state === "not_configured" && (
        <SettingRow label={t("ai_agent.suggest")} block>
          <TokenBox value={`mcp_url = "${check.suggested_url}"`} />
        </SettingRow>
      )}
    </>
  );
}
