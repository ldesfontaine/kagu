# Catalogue des modèles

Un dossier par modèle : `catalog/<nom>/model.yml`. Le nom du dossier est le
nom du modèle. `make release-catalog` les range dans `catalog.tar.gz`, listé
dans `SHA256SUMS` donc couvert par la signature de la version.

Seuls les dossiers entrent dans l'archive ; ce fichier n'y est pas.
Le format d'un modèle est celui de `internal/view/manifest` (`ReadModel`).
