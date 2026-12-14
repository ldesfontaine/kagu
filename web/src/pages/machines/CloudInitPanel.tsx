import type { TokenResponse } from "../../api/machines";
import { Note } from "../../components/Card";
import { CommandLine, TokenBox } from "../../components/Copy";
import { useT } from "../../i18n/context";

// L'onglet « cloud-init » (R-E6-1) : le bloc #cloud-config que le serveur
// rend, jeton compris, puis, pour un conteneur LXC qui n'a pas de cloud-init
// (R-E6-2), la ligne join, collée comme sur l'onglet voisin.
export function CloudInitPanel({ token }: { token: TokenResponse }) {
  const t = useT();
  return (
    <>
      <p>{t("machine.join_cloud_init_paste")}</p>
      <TokenBox value={token.cloud_init} lines />
      <p className="secondary">{t("machine.join_cloud_init_block_check")}</p>
      <Note tone="warn">{t("machine.join_cloud_init_check")}</Note>
      <p className="secondary">{t("machine.join_cloud_init_lxc")}</p>
      <CommandLine command={token.command} token={token.token} />
    </>
  );
}
