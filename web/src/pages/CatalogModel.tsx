import { useState } from "react";
import { Outlet, useParams } from "react-router";

import { useCatalogModel } from "../api/catalog";
import { useMachines } from "../api/machines";
import { Breadcrumb } from "../components/Breadcrumb";
import { Card, CardBody, CardHeader, KeyValue } from "../components/Card";
import { Loaded } from "../components/Loaded";
import { MachineSelect } from "../components/MachineSelect";
import { ObjectHead } from "../components/ObjectHead";
import { Pill } from "../components/Pill";
import { useT } from "../i18n/context";
import { Button } from "../components/Button";
import { catalogPagePath, modelInstallPath } from "../lib/hierarchy";
import { AddsList } from "../components/AddsList";

// La fiche d'un modèle (06 §4.7) : son en-tête, puis ce que le modèle ajoute pour
// la machine qu'on choisit. Sans machine, ni mémoire ni disque ni adresse.
// Une lecture : le plan d'apply est demandé au serveur, rien n'est écrit.
export function ModelSheet() {
  const t = useT();
  const { name = "" } = useParams();
  const [machineID, setMachineID] = useState("");
  const machines = useMachines();
  const sheet = useCatalogModel(name, machineID);
  return (
    <Loaded resource={sheet}>
      {(model) => (
        <>
          <Breadcrumb crumbs={[{ label: t("nav.catalog"), to: catalogPagePath }, { label: model.title }]} />
          <ObjectHead
            title={model.title}
            line={model.summary}
            state={<Pill tone={model.source === "release" ? "accent" : "neutral"}>{t(`catalog.source_${model.source}`)}</Pill>}
          />
          <Card>
            <CardHeader title={t("catalog.sheet_title")} />
            <CardBody gap={12}>
              <KeyValue
                label={t("catalog.machine_label")}
                value={
                  <MachineSelect
                    machines={machines.data?.machines ?? []}
                    noneLabel={t("catalog.machine_none")}
                    value={machineID}
                    onChange={setMachineID}
                    aria-label={t("catalog.machine_label")}
                  />
                }
              />
              {machineID === "" && <span className="secondary">{t("catalog.machine_hint")}</span>}
              <AddsList adds={model.adds} />
              <span className="secondary">{t("catalog.sheet_nothing_written")}</span>
              <span className="cluster">
                <Button variant="primary" icon="plus" to={modelInstallPath(model.name)}>
                  {t("catalog.install")}
                </Button>
              </span>
            </CardBody>
          </Card>
          <Outlet />
        </>
      )}
    </Loaded>
  );
}
