// Le texte base64 d'octets : ce que l'API attend d'un fichier binaire dans un
// corps JSON. Par tranches, pour ne pas dépasser la pile sur une archive.
export function bytesToBase64(bytes: Uint8Array): string {
  const slice = 0x8000;
  let binary = "";
  for (let offset = 0; offset < bytes.length; offset += slice) {
    binary += String.fromCharCode(...bytes.subarray(offset, offset + slice));
  }
  return btoa(binary);
}
