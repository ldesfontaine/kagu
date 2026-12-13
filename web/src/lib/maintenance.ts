import type { Maintenance, MaintenanceState } from "../api/maintenance";
import type { Translate } from "../i18n/context";
import { counted } from "./counted";

// Ce que le relevé permet de dire, en phrases (E1 §3). Aucune phrase ne dit
// « à jour » : un compte à zéro n'est qu'un compte, et sans compte fiable
// (non observé, listes trop vieilles) l'écran ne dit que cela (R-E1-5, R-E1-6).

// Les commandes à copier (R-E1-7) : trois textes fixes du catalogue. Elles ne
// dépendent que de l'état et du redémarrage attendu, jamais d'un mot du
// relevé : un nom de paquet ou de noyau ne s'y glisse pas.
export function maintenanceCommands(t: Translate, state: MaintenanceState, rebootExpected: boolean): string[] {
  const commands: string[] = [];
  if (state === "observed") {
    commands.push(t("maintenance.command_upgrade"));
  } else if (state === "lists_stale") {
    commands.push(t("maintenance.command_refresh"));
  }
  if (rebootExpected) {
    commands.push(t("maintenance.command_reboot"));
  }
  return commands;
}

export function isRebootExpected(maintenance: Maintenance): boolean {
  return maintenance.reboot_required === true;
}

// Les comptes : « 14 mises à jour, dont 3 de sécurité ». Sans état observé,
// la phrase dit pourquoi il n'y a pas de compte.
export function countsText(t: Translate, maintenance: Maintenance): string {
  switch (maintenance.state) {
    case "lists_stale":
      return t("maintenance.lists_stale");
    case "not_observed":
      return maintenance.reason === "" ? t("maintenance.not_observed") : t("maintenance.not_observed_reason", t(`maintenance.reason_${maintenance.reason}`));
    case "observed":
      break;
  }
  const pending = maintenance.pending ?? 0;
  if (pending === 0) {
    return t("maintenance.pending_none");
  }
  const security = maintenance.security ?? 0;
  const securityText = security === 0 ? t("maintenance.security_none") : counted(t, "maintenance.security", security);
  return `${counted(t, "maintenance.pending", pending)}, ${securityText}`;
}

// Le redémarrage attendu, jugé sur le noyau par le serveur (R-E1-4) ; vide
// quand rien n'est attendu.
export function rebootText(t: Translate, maintenance: Maintenance): string {
  if (!isRebootExpected(maintenance)) {
    return "";
  }
  if (maintenance.kernel_installed === "" || maintenance.kernel_running === "") {
    return t("maintenance.reboot");
  }
  return t("maintenance.reboot_kernels", maintenance.kernel_installed, maintenance.kernel_running);
}
