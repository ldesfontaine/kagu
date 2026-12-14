import { useState } from "react";

import { fetchEnvironmentDeletePlan, fetchProjectDeletePlan } from "../api/directory";
import { confirmVerbRequest, rejectVerbRequest, useVerbRequests, type Declaration, type DeclarationField, type DeclarationFile, type VerbRequest } from "../api/verbRequests";
import { useAction } from "../hooks/useAction";
import { useNow } from "../hooks/useNow";
import { useT } from "../i18n/context";
import { diffLines } from "../lib/lineDiff";
import { declarationLine, declarationWording, deleteEnvironment, deleteProject, installCatalog, requestedBy, requestExpiry, requestPhrase, showsDeclaration } from "../lib/verbRequests";
import { Button } from "./Button";
import { Card, CardBody, CardHeader, KeyValue, Note } from "./Card";
import { ConfirmGesture } from "./ConfirmGesture";
import { DeletePlanDialog } from "./DeletePlanDialog";
import { Failure } from "./Failure";
import { AddsList } from "./AddsList";
import "./VerbRequestsCard.scss";

// La carte « gestes à confirmer » de la vue d'ensemble : ce qu'un agent a
// demandé par un jeton et qui ne se défait pas. Rien n'est fait tant que
// l'opérateur n'a pas confirmé ; la demande expire seule. Sans demande en
// attente, la carte n'est pas là.
export function VerbRequestsCard() {
  const t = useT();
  const requests = useVerbRequests();
  const pending = requests.data?.requests ?? [];
  if (pending.length === 0) {
    return null;
  }
  return (
    <Card>
      <CardHeader title={t("verb_request.title")} />
      <CardBody gap={8}>
        <p className="secondary">{t("verb_request.text")}</p>
        <ul className="verb-request-list">
          {pending.map((request) => (
            <VerbRequestRow key={request.id} request={request} />
          ))}
        </ul>
      </CardBody>
    </Card>
  );
}

function VerbRequestRow({ request }: { request: VerbRequest }) {
  const t = useT();
  const now = useNow();
  const rejection = useAction();
  const [confirming, setConfirming] = useState(false);
  return (
    <li className={request.erases ? "verb-request-item verb-request-erases" : "verb-request-item"}>
      <span className="verb-request-text">
        <b>{requestPhrase(t, request)}</b>
        <span className="secondary">
          {requestedBy(t, request)} · {requestExpiry(t, request, now)}
        </span>
        <Failure error={rejection.error} />
      </span>
      <span className="verb-request-actions">
        <Button small variant="danger" onClick={() => setConfirming(true)}>
          {t("verb_request.confirm")}
        </Button>
        <Button small disabled={rejection.busy} onClick={() => rejection.run(() => rejectVerbRequest(request.id), { topic: "verb_requests" })}>
          {t("verb_request.reject")}
        </Button>
      </span>
      {confirming && <ConfirmRequest request={request} onClose={() => setConfirming(false)} />}
    </li>
  );
}

// La confirmation d'une demande : une déclaration ou un retour montre son
// diff dans la fenêtre commune (mode « request ») ; un retrait de projet ou d'environnement montre son plan
// (ce qui le retient, les services qui deviennent non rangés) ; tout autre verbe, une machine à supprimer comprise, se confirme par la
// fenêtre commune avec le détail de la demande (RequestDetails).
function ConfirmRequest({ request, onClose }: { request: VerbRequest; onClose: () => void }) {
  const t = useT();
  if (showsDeclaration(request)) {
    const wording = declarationWording(request);
    return (
      <ConfirmGesture
        confirm={{ mode: "request" }}
        title={t(wording.title)}
        question={`${requestPhrase(t, request)}. ${t(wording.question)}`}
        confirmLabel={t(wording.confirm)}
        perform={() => confirmVerbRequest(request.id)}
        onDone={onClose}
        onClose={onClose}
      >
        <DeclarationDiff declaration={request.declaration} />
      </ConfirmGesture>
    );
  }
  if (request.verb === installCatalog) {
    return (
      <ConfirmGesture
        confirm={{ mode: "request" }}
        title={t("verb_request.install_title")}
        question={`${requestPhrase(t, request)}. ${t("verb_request.install_question")}`}
        confirmLabel={t("verb_request.install_confirm")}
        perform={() => confirmVerbRequest(request.id)}
        onDone={onClose}
        onClose={onClose}
      >
        {request.adds === null ? <Note tone="danger">{t("verb_request.install_unread")}</Note> : <AddsList adds={request.adds} />}
      </ConfirmGesture>
    );
  }
  if (request.verb === deleteProject) {
    return (
      <DeletePlanDialog
        question={`${requestPhrase(t, request)} ?`}
        confirmLabel={t("project.delete")}
        loadPlan={() => fetchProjectDeletePlan(request.object.id)}
        perform={() => confirmVerbRequest(request.id)}
        topic="all"
        onDone={onClose}
        onClose={onClose}
      />
    );
  }
  if (request.verb === deleteEnvironment) {
    return (
      <DeletePlanDialog
        question={`${requestPhrase(t, request)} ?`}
        confirmLabel={t("environment.delete")}
        loadPlan={() => fetchEnvironmentDeletePlan(request.object.id)}
        perform={() => confirmVerbRequest(request.id)}
        topic="all"
        onDone={onClose}
        onClose={onClose}
      />
    );
  }
  return (
    <ConfirmGesture
      confirm={{ mode: "request" }}
      title={t("verb_request.title")}
      question={`${requestPhrase(t, request)} ?`}
      confirmLabel={t("verb_request.confirm")}
      perform={() => confirmVerbRequest(request.id)}
      onDone={onClose}
      onClose={onClose}
    >
      <RequestDetails request={request} />
    </ConfirmGesture>
  );
}

// Ce que la personne confirme, sans rien déduire : le verbe, la cible, chaque
// champ du corps avec son libellé (R-A4-7, R-G2-2), le jeton, pour qui il dit
// appeler (déclaré par le jeton, non vérifié) et le temps qui reste. Un verbe
// que le registre ne connaît plus montre son corps brut. Les valeurs viennent
// du jeton : texte brut.
function RequestDetails({ request }: { request: VerbRequest }) {
  const t = useT();
  const now = useNow();
  const unknownBody = request.fields.length === 0 && Object.keys(request.body).length > 0;
  return (
    <>
      <KeyValue label={t("verb_request.detail_verb")} value={request.verb} mono />
      <KeyValue label={t("verb_request.detail_target")} value={request.object.name} />
      {request.fields.map((field) => (
        <KeyValue key={field.name} label={field.label} value={field.value} mono />
      ))}
      {unknownBody && <KeyValue label={t("verb_request.detail_body")} value={<pre className="verb-request-file-lines">{JSON.stringify(request.body)}</pre>} />}
      <KeyValue label={t("verb_request.detail_token")} value={request.token_name} />
      {request.on_behalf_of !== "" && <KeyValue label={t("verb_request.detail_for")} value={request.on_behalf_of} />}
      <KeyValue label={t("verb_request.detail_expiry")} value={requestExpiry(t, request, now)} />
    </>
  );
}

// Le diff d'une déclaration, tel que le serveur l'a classé : en tête et en
// rouge, ce qui change ce que le service exécute ; puis le reste. Les valeurs
// viennent du jeton : elles s'affichent en texte brut.
function DeclarationDiff({ declaration }: { declaration: Declaration | null }) {
  const t = useT();
  if (declaration === null) {
    return <Note tone="danger">{t("verb_request.declaration_unread")}</Note>;
  }
  return (
    <>
      {declaration.redefines.length > 0 && (
        <Note tone="danger">
          <b>{t("verb_request.declaration_redefines")}</b>
          <DeclarationLines fields={declaration.redefines} />
        </Note>
      )}
      {declaration.safe.length > 0 && (
        <Note tone="neutral">
          <b>{t("verb_request.declaration_safe")}</b>
          <DeclarationLines fields={declaration.safe} />
        </Note>
      )}
      {declaration.files.length > 0 && (
        <Note tone="danger">
          <b>{t("verb_request.declaration_files")}</b>
          {declaration.files.map((file, index) => (
            <DeclarationFileDiff key={`${file.unit}-${file.name}-${index}`} file={file} />
          ))}
        </Note>
      )}
    </>
  );
}

function DeclarationLines({ fields }: { fields: DeclarationField[] }) {
  const t = useT();
  return (
    <ul className="verb-request-diff">
      {fields.map((field, index) => (
        <li key={`${field.field}-${index}`}>{declarationLine(t, field)}</li>
      ))}
    </ul>
  );
}

// Un fichier déclaré demandé : son état, le signal d'un secret cité, puis ses
// lignes, celles qui partent et celles qui arrivent. Le contenu vient du
// jeton : texte brut, jamais interprété.
function DeclarationFileDiff({ file }: { file: DeclarationFile }) {
  const t = useT();
  return (
    <div className="verb-request-file">
      <b>{t("verb_request.file_head", file.unit, file.name, t(`verb_request.file_${file.change}`))}</b>
      {file.path !== "" && <span className="secondary">{t("verb_request.file_path", file.path)}</span>}
      {file.refs.length > 0 && <span>{t("verb_request.files_cites_secret", file.refs.join(", "))}</span>}
      <pre className="verb-request-file-lines">
        {diffLines(file.before, file.after).map((line, index) => (
          <span key={index} className={`verb-request-line-${line.kind}`}>
            {`${linePrefix[line.kind]} ${line.text}`}
          </span>
        ))}
      </pre>
    </div>
  );
}

const linePrefix = { same: " ", added: "+", removed: "-" } as const;
