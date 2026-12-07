# Catalogue des modèles

Un dossier par modèle : `catalog/<nom>/model.yml`. Le nom du dossier est le
nom du modèle. `make release-catalog` les range dans `catalog.tar.gz`, listé
dans `SHA256SUMS` donc couvert par la signature de la version.

Seuls `<nom>/` et `<nom>/model.yml` entrent dans l'archive ; tout autre fichier du dossier reste au dépôt tant que la liste admise ne le nomme pas (R-D6-15, T08-04).
Le format d'un modèle est celui de `internal/view/manifest` (`ReadModel`).
