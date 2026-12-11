import { deployService, saveDeclaredService, useDeployPlan, useServiceFiles, type DeclaredService, type ServiceFilesResponse } from "../../api/directory";
import type { ApiError } from "../../api/client";
import { useAction } from "../../hooks/useAction";
import { serviceFormOf, serviceRequestOf } from "../../lib/directory";
import { withFiles, type FileEdit } from "../../lib/serviceFiles";
import { declaredSecret, saveThenDeploy, withSecret } from "../../lib/variables";

// Écrire les fichiers d'un service, pour l'onglet et pour « Ajouter un fichier
// de configuration » : enregistrer, c'est déclarer (service.declare, un PUT du
// service), jamais écrire la machine ; « et déployer » ajoute le déploiement
// que le plan du serveur dit (redéployer ou déployer). Les variables secrètes
// que l'éditeur vient de citer se déclarent du même enregistrement : le
// serveur refuse un fichier qui cite un nom non déclaré.
export interface FileSaver {
  files: ServiceFilesResponse | null;
  canDeploy: boolean;
  busy: boolean;
  error: ApiError | null;
  save: (unitName: string, edit: FileEdit, secrets: readonly string[], deploy: boolean, onDone: () => void) => void;
}

export function useFileSaver(service: DeclaredService): FileSaver {
  const action = useAction();
  const files = useServiceFiles(service.id).data;
  const plan = useDeployPlan(service.id).data;
  const save: FileSaver["save"] = (unitName, edit, secrets, deploy, onDone) => {
    if (files === null) {
      return;
    }
    const form = secrets.reduce((current, name) => withSecret(current, declaredSecret(name, false)), serviceFormOf(service));
    const write = () => saveDeclaredService(service.id, withFiles(serviceRequestOf(form), unitName, files.files, edit));
    action.run(() => (deploy && plan !== null ? saveThenDeploy(plan.deployed, write, (id, redeploy) => deployService(id, redeploy, null, "")) : write()), {
      topic: "directory",
      onDone,
    });
  };
  return { files, canDeploy: plan !== null, busy: action.busy, error: action.error, save };
}
