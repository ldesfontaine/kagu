import { useRef } from "react";

import { useFileReference, useT } from "../i18n/context";
import { secretLinesOf } from "../lib/serviceFiles";
import { Button } from "./Button";
import { Note } from "./Card";
import { Textarea } from "./Field";
import "./ServiceFileEditor.scss";

// L'éditeur d'un fichier de configuration (D4, 06 §4.6) : files.intro en tête,
// une zone de texte et, à sa gauche, les numéros de ligne ; files.mount dessous. Il montre le fichier déclaré, avec ses
// {{…}} : le fichier rempli n'existe que sur la machine. Une ligne qui
// ressemble à un secret a son numéro marqué et sa phrase sous l'éditeur, avec
// « Remplacer par une variable » ; la variable se crée à l'enregistrement.
export function ServiceFileEditor({
  label,
  value,
  onChange,
  onReplace,
  disabled = false,
}: {
  label: string;
  value: string;
  onChange: (value: string) => void;
  onReplace: (line: number, key: string) => void;
  disabled?: boolean;
}) {
  const t = useT();
  const reference = useFileReference();
  const margin = useRef<HTMLDivElement>(null);
  const secrets = secretLinesOf(value, reference);
  const flagged = new Set(secrets.map((secret) => secret.line));
  const lines = value.split("\n").map((_, index) => index + 1);
  return (
    <div className="file-editor">
      <p className="secondary">{t("files.intro")}</p>
      <div className="file-editor-box">
        <div className="file-editor-margin" ref={margin} aria-hidden="true">
          {lines.map((line) => (
            <span key={line} className={flagged.has(line) ? "line line-flagged" : "line"}>
              {line}
            </span>
          ))}
        </div>
        <Textarea
          mono
          wrap="off"
          spellCheck={false}
          autoCapitalize="off"
          autoComplete="off"
          aria-label={label}
          value={value}
          disabled={disabled}
          onChange={(event) => onChange(event.target.value)}
          onScroll={(event) => {
            if (margin.current) {
              margin.current.scrollTop = event.currentTarget.scrollTop;
            }
          }}
        />
      </div>
      {secrets.map((secret) => (
        <Note key={secret.line} tone="warn">
          <span className="file-editor-secret">
            {t("files.looks_secret_line", secret.line)}
            <Button small variant="link" disabled={disabled} onClick={() => onReplace(secret.line, secret.key)}>
              {t("files.replace_with_variable")}
            </Button>
          </span>
        </Note>
      ))}
      <p className="secondary">{t("files.mount")}</p>
    </div>
  );
}
