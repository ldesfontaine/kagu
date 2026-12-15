import { useState } from "react";

import { createAPIToken, useAPITokens, type APITokenResponse } from "../../api/apiTokens";
import type { DeclaredServiceDetail } from "../../api/directory";
import { Button } from "../../components/Button";
import { KeyValue, Note } from "../../components/Card";
import { Choice } from "../../components/Choice";
import { CommandLine, TokenBox } from "../../components/Copy";
import { Failure } from "../../components/Failure";
import { Fold, FoldSection } from "../../components/Disclosure";
import { useAction } from "../../hooks/useAction";
import { useT } from "../../i18n/context";
import { ciExample, ciExamples, ciTokenOf, ciTokenRequest, ciUnitName, deployLine, deployScriptName, deployScript, waitLine, type CIExample } from "../../lib/ciDeploy";
import { formatClock } from "../../lib/time";

// « Déployer depuis la CI » (D8) : le jeton qui ne déploie que ce service, et
// ce qu'on colle dans la CI. Un pli fermé de la fiche, sous « Automatiser ».
// Le jeton ne se montre qu'une fois, à sa création : relu, il n'a que son
// préfixe.
export function CIDeploy({ service, address }: { service: DeclaredServiceDetail; address: string }) {
  const t = useT();
  const tokens = useAPITokens();
  const creating = useAction();
  const [created, setCreated] = useState<APITokenResponse | null>(null);
  const [example, setExample] = useState<CIExample>("github");
  const token = tokens.data === null ? undefined : ciTokenOf(tokens.data.tokens, service.id);
  const target = { address, serviceID: service.id, unit: ciUnitName(service.units) };
  const create = () => {
    if (tokens.data === null) {
      return;
    }
    const request = ciTokenRequest(service.id, service.name, tokens.data.lifetimes.days);
    creating.run(() => createAPIToken(request), {
      onDone: (response) => {
        setCreated(response);
        tokens.reload();
      },
    });
  };
  return (
    <Fold label={t("ci.fold")} hint={t("ci.fold_hint")} initiallyOpen={false}>
      <FoldSection title={t("ci.title")} text={t("ci.explain")}>
        {token === undefined ? (
          <>
            <Failure error={creating.error} />
            <div className="cluster">
              <Button variant="primary" disabled={creating.busy || tokens.data === null} onClick={create}>
                {t("ci.create")}
              </Button>
            </div>
          </>
        ) : (
          <>
            {created !== null && created.item.id === token.id && (
              <>
                <Note tone="warn">{t("ci.once")}</Note>
                <TokenBox value={created.token} />
              </>
            )}
            <KeyValue label={t("ci.token")} value={`${token.masked} · ${token.name}`} mono />
            <KeyValue label={t("ci.expires")} value={formatClock(token.expires_at)} mono />
            <Note tone="neutral">{t("ci.label_hint")}</Note>
            <span className="field-label">{t("ci.line_title")}</span>
            <TokenBox lines value={deployLine(target)} />
            <span className="field-label">{t("ci.wait_title")}</span>
            <CommandLine command={waitLine(address)} />
            <span className="field-label">
              {deployScriptName} · {t("ci.script_title")}
            </span>
            <TokenBox lines value={deployScript(target, t)} />
            <Choice label={t("ci.examples_title")} name={`ci-example-${service.id}`} choices={ciExamples} value={example} text={(choice) => t(`ci.example_${choice}`)} onChange={setExample} />
            <TokenBox lines value={ciExample(example)} />
          </>
        )}
      </FoldSection>
    </Fold>
  );
}
