#!/bin/bash
# make ci ne fait jamais tourner deux étapes lourdes en mémoire à la fois
# (Makefile, cible ci ; un processus de 2 Go tué par le noyau a fait tomber la
# VM de 8 Go le 30/11/2026). Le vrai make ci est joué, ses recettes passent
# par un faux shell qui note début et fin de chaque étape lourde sans rien
# lancer. Rouge si deux étapes lourdes se chevauchent, ou si l'une manque.
# Usage : scripts/ci-lourdes-test.sh      exit 0 vert, 1 rouge
set -euo pipefail
export LC_ALL=C

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
sandbox="$(mktemp -d)"
trap 'rm -rf -- "$sandbox"' EXIT

# Les étapes lourdes et la commande qui les trahit dans leur recette.
heavy_steps="e2e vet vulncheck staticcheck gosec test"
cat >"$sandbox/shell" <<'FAKE'
#!/bin/bash
# Appelé par make : shell -c '<ligne de recette>'.
command="$2"
case "$command" in
	*"npm run e2e"*) step=e2e ;;
	*"go vet ./..."*) step=vet ;;
	*govulncheck*) step=vulncheck ;;
	*staticcheck@*) step=staticcheck ;;
	*gosec/v2*) step=gosec ;;
	*"go test ./..."*) step=test ;;
	*) exit 0 ;;
esac
echo "debut $step" >>"$LOURDES_JOURNAL"
sleep 0.3
echo "fin $step" >>"$LOURDES_JOURNAL"
FAKE
chmod +x "$sandbox/shell"

# Appelé depuis make ci (scripts-test) : le make d'ici ne doit pas hériter du
# serveur de tâches du make appelant.
journal="$sandbox/journal"
: >"$journal"
if ! env -u MAKEFLAGS -u MFLAGS -u MAKELEVEL LOURDES_JOURNAL="$journal" \
	make -s -C "$root" ci SHELL="$sandbox/shell" >"$sandbox/sortie" 2>&1; then
	echo "ROUGE : make ci ne va pas au bout avec le faux shell :" >&2
	cat "$sandbox/sortie" >&2
	exit 1
fi

running=""
while read -r event step; do
	if [ "$event" = debut ]; then
		if [ -n "$running" ]; then
			echo "ROUGE : $step démarre pendant $running (deux étapes lourdes ensemble)" >&2
			cat "$journal" >&2
			exit 1
		fi
		running="$step"
	else
		running=""
	fi
done <"$journal"

for step in $heavy_steps; do
	if ! grep -q "^debut $step$" "$journal"; then
		echo "ROUGE : l'étape lourde $step n'est plus dans make ci" >&2
		exit 1
	fi
done
echo "VERT : make ci joue $heavy_steps une à une"
