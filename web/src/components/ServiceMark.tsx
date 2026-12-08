import type { ServiceMark as Mark } from "../api/directory";
import { useT } from "../i18n/context";
import { Pill } from "./Pill";

const markWords: Record<Exclude<Mark, "">, string> = {
  unmanaged: "service.unmanaged",
  free: "service.free_mark",
};

// Qui a écrit le Compose (G-18), à côté de la puce d'état : « non géré » ou
// « Compose à vous ». Le serveur rend la marque ; un service que Kagu déploie
// n'en porte pas.
export function ServiceMark({ mark }: { mark: Mark }) {
  const t = useT();
  if (mark === "") {
    return null;
  }
  return (
    <Pill tone="neutral" dot={false} title={mark === "unmanaged" ? t("service.unmanaged_hint") : undefined}>
      {t(markWords[mark])}
    </Pill>
  );
}
