import type { FirstStepLine } from "../api/firstSteps";
import { useT } from "../i18n/context";
import { Button } from "./Button";
import { Card, CardBody, CardHeader } from "./Card";
import { Checklist } from "./Checklist";

// « Premiers pas » (06 §4.3) : les lignes que le serveur rend, cochées quand
// il les dit faites ; une ligne à faire mène à son geste. Le serveur rend une
// liste vide quand tout est fait : la carte n'est alors pas là.
export function FirstSteps({ lines }: { lines: readonly FirstStepLine[] }) {
  const t = useT();
  if (lines.length === 0) {
    return null;
  }
  const items = lines.map((line) => ({
    id: line.step,
    title: t(`home.step_${line.step}`),
    content: line.done ? null : (
      <Button small to={line.screen}>
        {t("home.step_open")}
      </Button>
    ),
  }));
  const done = lines.filter((line) => line.done).map((line) => line.step);
  return (
    <Card>
      <CardHeader title={t("home.first_steps")} aside={t("home.first_steps_hint")} />
      <CardBody>
        <Checklist items={items} done={done} />
      </CardBody>
    </Card>
  );
}
