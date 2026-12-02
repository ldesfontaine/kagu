// Fait enregistrer un texte dans un fichier par le navigateur, sans passer
// par le serveur ni par une adresse : le texte ne quitte pas la page.
export function downloadText(fileName: string, text: string): void {
  const url = URL.createObjectURL(new Blob([text], { type: "text/plain;charset=utf-8" }));
  const link = document.createElement("a");
  link.href = url;
  link.download = fileName;
  document.body.appendChild(link);
  link.click();
  link.remove();
  // Le navigateur a lu l'adresse au clic ; elle ne doit pas survivre au geste.
  setTimeout(() => URL.revokeObjectURL(url), 0);
}
