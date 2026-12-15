import { useState } from "react";

import { createAPIToken, deleteAPIToken, revokeAllAPITokens, resumeAPITokenRequests, type APIToken, type APITokenResponse, type APITokensState } from "../../api/apiTokens";
import { Button } from "../../components/Button";
import { Note } from "../../components/Card";
import { Pill } from "../../components/Pill";
import { ConfirmInline } from "../../components/ConfirmInline";
import { CopyButton } from "../../components/Copy";
import { Failure } from "../../components/Failure";
import { Input } from "../../components/Field";
import { Select } from "../../components/Select";
import { SettingBlock, SettingFoot, SettingRow } from "../../components/SettingRow";
import { Table } from "../../components/Table";
import { useAction } from "../../hooks/useAction";
import { useForm } from "../../hooks/useForm";
import { useNow } from "../../hooks/useNow";
import { useT } from "../../i18n/context";
import { emptyTokenForm, envBlock, hasProxmoxVerb, reachLines, scopeLabel, toggleVerb, tokenRequestOf } from "../../lib/apiTokens";
import { ago, formatClock } from "../../lib/time";
import { settingsBlockAnchors } from "../../lib/settingsSections";
import { ReachChoices } from "./ReachChoices";
import { ReachEditor } from "./ReachEditor";
import { ReadChoices } from "./ReadChoices";
import { VerbChoices } from "./VerbChoices";

// Les jetons d'API, sous le réglage de l'agent IA : « Tout révoquer », la
// liste, où chaque jeton se révoque sur sa ligne après une confirmation en
// ligne, puis le
// formulaire qui en crée un. Le jeton neuf ne se montre qu'une fois, avec
// les lignes du .env de mcp-maison, dans l'état de la section ; relue, elle
// ne montre que le masque.
export function APITokensBlock({ state, reload }: { state: APITokensState; reload: () => void }) {
  const t = useT();
  const now = useNow();
  const { values, change, update } = useForm(emptyTokenForm(state.lifetimes.default_days));
  const [created, setCreated] = useState<APITokenResponse | null>(null);
  const creating = useAction();
  const revoking = useAction();
  const resuming = useAction();
  // Le jeton dont on modifie la portée, s'il y en a un.
  const [editingId, setEditingId] = useState<string | null>(null);
  const editing = state.tokens.find((token) => token.id === editingId);
  // Nul tant qu'un numéro d'invité tapé est invalide.
  const request = tokenRequestOf(values);

  const create = () => {
    if (request === null) {
      return;
    }
    creating.run(() => createAPIToken(request), {
      onDone: (response) => {
        setCreated(response);
        update(emptyTokenForm(state.lifetimes.default_days));
        reload();
      },
    });
  };
  const revoke = (token: APIToken) => {
    const perform = () => {
      // Une fois confirmé, le jeton montré une seule fois ne se montre plus.
      if (created?.item.id === token.id) {
        setCreated(null);
      }
      return deleteAPIToken(token.id);
    };
    revoking.run(perform, { onDone: reload });
  };
  const revokeAll = () => {
    const perform = () => {
      // Plus aucun jeton ne vit : celui montré une seule fois non plus.
      setCreated(null);
      return revokeAllAPITokens();
    };
    revoking.run(perform, { onDone: reload });
  };
  const resume = (token: APIToken) => resuming.run(() => resumeAPITokenRequests(token.id), { onDone: reload });
  const lines = created === null ? "" : envBlock(state.env, created.token);
  const labelOfVerb = (id: string) => {
    const offer = [...state.verbs, ...state.reads].find((candidate) => candidate.id === id);
    return offer === undefined ? id : t(offer.label);
  };
  return (
    <>
      <div className="setting-subhead" id={settingsBlockAnchors.apiTokens}>
        <span className="card-t">{t("api_token.title")}</span>
        <span className="secondary">{t("api_token.text")}</span>
      </div>
      {state.tokens.length > 0 && (
        <SettingBlock>
          <div className="cluster">
            <ConfirmInline variant="danger" disabled={revoking.busy} question={t("api_token.revoke_all_confirm", state.tokens.length)} onConfirm={revokeAll}>
              {t("api_token.revoke_all")}
            </ConfirmInline>
          </div>
        </SettingBlock>
      )}
      {revoking.error !== null && (
        <SettingBlock>
          <Failure error={revoking.error} />
        </SettingBlock>
      )}
      {resuming.error !== null && (
        <SettingBlock>
          <Failure error={resuming.error} />
        </SettingBlock>
      )}
      {created !== null && (
        <SettingBlock>
          <Note tone="warn">{t("api_token.once")}</Note>
          <div className="kv">
            <span className="field-label">
              {t("api_token.env_label")} · {created.item.name}
            </span>
            <CopyButton text={lines} ghost />
          </div>
          <pre className="snippet mono">{lines}</pre>
        </SettingBlock>
      )}
      {state.tokens.length === 0 ? (
        <SettingBlock>
          <p className="secondary">{t("api_token.empty")}</p>
        </SettingBlock>
      ) : (
        <Table>
          <thead>
            <tr>
              <th>{t("api_token.col_token")}</th>
              <th>{t("api_token.col_scope")}</th>
              <th className="nowrap">{t("api_token.col_created")}</th>
              <th className="nowrap">{t("api_token.col_expires")}</th>
              <th className="nowrap">{t("api_token.col_last_used")}</th>
              <th className="th-end" />
            </tr>
          </thead>
          <tbody>
            {state.tokens.map((token) => (
              <tr key={token.id}>
                <td>
                  {token.name} <span className="mono secondary">{token.masked}</span>
                  <div className="secondary">{token.client}</div>
                </td>
                <td className="secondary">
                  {scopeLabel(t, token, labelOfVerb)}
                  {reachLines(t, token, state).map((line) => (
                    <div key={line}>{line}</div>
                  ))}
                  {token.narrowed_at !== null && <Note tone="warn">{t("api_token.narrowed", formatClock(token.narrowed_at))}</Note>}

                  {token.requests_suspended_at !== null && <div><Pill tone="danger" small>{t("api_token.requests_suspended")}</Pill></div>}
                </td>
                <td className="secondary nowrap">{formatClock(token.created_at)}</td>
                <td className="secondary nowrap">{formatClock(token.expires_at)}</td>
                <td className="secondary nowrap">{token.last_used_at === null ? t("api_token.never_used") : ago(t, token.last_used_at, now)}</td>
                <td className="td-end">
                  {token.scope === "write" && (
                    <Button variant="ghost" small onClick={() => setEditingId(token.id)}>
                      {t("api_token.reach_edit")}
                    </Button>
                  )}
                  {token.requests_suspended_at !== null && (
                    <Button variant="ghost" small disabled={resuming.busy} onClick={() => resume(token)}>
                      {t("api_token.requests_resume")}
                    </Button>
                  )}
                  <ConfirmInline variant="ghost" small disabled={revoking.busy} question={t("api_token.revoke_confirm", token.name)} onConfirm={() => revoke(token)}>
                    {t("api_token.revoke")}
                  </ConfirmInline>
                </td>
              </tr>
            ))}
          </tbody>
        </Table>
      )}
      {editing !== undefined && (
        <ReachEditor
          key={editing.id}
          token={editing}
          choices={state}
          onCancel={() => setEditingId(null)}
          onDone={() => {
            setEditingId(null);
            reload();
          }}
        />
      )}
      {state.tokens.length < state.limit && (
        <form
          className="setting-stack"
          onSubmit={(event) => {
            event.preventDefault();
            create();
          }}
        >
          <SettingBlock>
            <p className="secondary">{t("api_token.home")}</p>
          </SettingBlock>
          <SettingRow label={t("api_token.name_label")} description={t("api_token.name_help")} htmlFor="api-token-name" width="medium">
            <Input id="api-token-name" type="text" value={values.name} onChange={(event) => change("name", event.target.value)} maxLength={80} autoComplete="off" required />
          </SettingRow>
          <SettingRow label={t("api_token.client_label")} description={t("api_token.client_help")} htmlFor="api-token-client" width="medium">
            <Input id="api-token-client" type="text" value={values.client} onChange={(event) => change("client", event.target.value)} maxLength={64} autoComplete="off" required />
          </SettingRow>
          <SettingRow label={t("api_token.scope_label")} description={t("api_token.scope_help")} htmlFor="api-token-scope">
            <Select
              id="api-token-scope"
              value={values.scope}
              options={[
                { value: "read", label: t("api_token.scope_read") },
                { value: "write", label: t("api_token.scope_write") },
              ]}
              onChange={(chosen) => change("scope", chosen === "write" ? "write" : "read")}
            />
          </SettingRow>
          <SettingBlock>
            <ReadChoices offers={state.reads} chosen={values.reads} onToggle={(id) => change("reads", toggleVerb(values.reads, id))} />
          </SettingBlock>
          {values.scope === "write" && (
            <SettingBlock>
              <Note tone="warn">{t("api_token.write_warn")}</Note>
              <VerbChoices offers={state.verbs} chosen={values.verbs} onToggle={(id) => change("verbs", toggleVerb(values.verbs, id))} />
              <ReachChoices
                machines={state.machines}
                environments={state.environments}
                services={state.services}
                values={values}
                withGuests={hasProxmoxVerb(values.verbs)}
                idPrefix="api-token-reach"
                onChange={update}
              />
            </SettingBlock>
          )}
          <SettingRow label={t("api_token.lifetime_label")} description={t("api_token.lifetime_help")} htmlFor="api-token-lifetime">
            <Select
              id="api-token-lifetime"
              value={String(values.days)}
              options={state.lifetimes.days.map((value) => ({ value: String(value), label: t("api_token.lifetime_days", value) }))}
              onChange={(chosen) => change("days", Number(chosen))}
            />
          </SettingRow>
          {creating.error !== null && (
            <SettingBlock>
              <Failure error={creating.error} />
            </SettingBlock>
          )}
          <SettingFoot>
            <Button type="submit" variant="primary" icon="plus" disabled={creating.busy || request === null}>
              {t("api_token.create")}
            </Button>
          </SettingFoot>
        </form>
      )}
    </>
  );
}
