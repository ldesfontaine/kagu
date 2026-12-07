import { useState, type ChangeEvent } from "react";

import { importCatalog, previewCatalogImport, type CatalogImport, type ImportRefusal } from "../../api/catalog";
import { ConfirmGesture } from "../../components/ConfirmGesture";
import { Failure } from "../../components/Failure";
import { Input } from "../../components/Field";
import { Pill } from "../../components/Pill";
import { SettingBlock, SettingRow } from "../../components/SettingRow";
import { useAction } from "../../hooks/useAction";
import { useT } from "../../i18n/context";
import { SettingsSection } from "./SettingsSection";

// Le catalogue : le dépôt d'une archive de modèles (R-D6-4), geste de niveau 3.
// La personne choisit l'archive, l'écran montre ce qui entrerait et ce qui est
// refusé avec sa ligne, puis elle confirme : le serveur ne range l'archive que
// si elle porte l'empreinte de celle qu'il a montrée. Les modèles entrent
// marqués « importé ».
export function CatalogSection() {
  const t = useT();
  const choosing = useAction();
  const [chosen, setChosen] = useState<{ file: File; preview: CatalogImport } | null>(null);
  const [done, setDone] = useState<CatalogImport | null>(null);

  const choose = (event: ChangeEvent<HTMLInputElement>) => {
    const file = event.target.files?.[0];
    event.target.value = "";
    if (file === undefined) {
      return;
    }
    setDone(null);
    choosing.run(() => previewCatalogImport(file), { onDone: (preview) => setChosen({ file, preview }) });
  };

  return (
    <SettingsSection id="catalogue" titleKey="settings.section_catalog" text={t("catalog.settings_intro")}>
      <SettingRow label={t("catalog.import_label")} description={t("catalog.import_description")} htmlFor="catalog-archive" block>
        <Input id="catalog-archive" type="file" accept=".gz,.tgz,application/gzip" onChange={choose} disabled={choosing.busy} />
      </SettingRow>
      {(choosing.error !== null || done !== null) && (
        <SettingBlock>
          <Failure error={choosing.error} />
          {done !== null && <Pill tone="ok">{t("catalog.import_done", done.models.filter((model) => model.outcome === "added").length)}</Pill>}
        </SettingBlock>
      )}
      {chosen !== null && (
        <ConfirmGesture
          confirm={{ mode: "click" }}
          title={t("catalog.import_title")}
          question={t("catalog.import_question")}
          confirmLabel={t("catalog.import_confirm")}
          blocked={!chosen.preview.models.some((model) => model.outcome === "added")}
          perform={async () => setDone(await importCatalog(chosen.file, chosen.preview.hash))}
          onDone={() => setChosen(null)}
          onClose={() => setChosen(null)}
        >
          <ImportPreview preview={chosen.preview} />
        </ConfirmGesture>
      )}
    </SettingsSection>
  );
}

// Ce que l'archive donnerait : chaque modèle marqué « importé » (ou « déjà
// là »), puis les modèles refusés. Les titres sont des textes de tiers : du
// texte brut, jamais du HTML.
export function ImportPreview({ preview }: { preview: CatalogImport }) {
  const t = useT();
  return (
    <>
      {preview.models.length === 0 && <p>{t("catalog.import_nothing")}</p>}
      {preview.models.map((model) => (
        <SettingRow key={model.name} label={`${model.name} · ${model.version}`} description={model.title}>
          <Pill tone={model.outcome === "added" ? "accent" : "neutral"}>{t(model.outcome === "added" ? "catalog.import_mark" : "catalog.import_unchanged")}</Pill>
        </SettingRow>
      ))}
      {preview.refusals.length > 0 && <p>{t("catalog.import_refused_title")}</p>}
      {preview.refusals.map((refused) => (
        <SettingRow key={`${refused.model}-${refused.key}-${refused.line}`} label={refused.model} description={refusalText(t, refused)} />
      ))}
    </>
  );
}

// Le refus de l'archive ou d'une image se lit tel quel (catalog.*) ; celui de
// la lecture de model.yml cite sa ligne, et sa clé se lit à côté : son texte
// attend des valeurs que ce refus ne porte pas.
function refusalText(t: (key: string, ...args: (string | number)[]) => string, refused: ImportRefusal): string {
  if (refused.key.startsWith("catalog.")) {
    return refused.line > 0 ? t("catalog.import_refused_line", refused.line, t(refused.key)) : t(refused.key);
  }
  return t("catalog.import_refused_reading", refused.line, refused.key);
}
