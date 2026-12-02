#!/usr/bin/env python3
"""Dit si une branche touche un fichier de la liste de sécurité.

Usage : python3 -I scripts/securite-fichiers.py --base origin/dev --list <liste>

Lit `git diff --name-only <base>...HEAD`, imprime chaque fichier touché avec
le motif qui l'attrape, puis « arbitre : oui » ou « arbitre : non ».
Sortie : 0 « arbitre : non », 3 « arbitre : oui », 2 usage ou liste illisible.

Format de la liste : une expression régulière Python par ligne, comparée au
chemin entier (re.fullmatch) ; « # » commente. Un test (*_test.go,
*.test.ts, *.test.tsx) compte comme le fichier qu'il teste.

Une ligne qui n'attrape aucun fichier de `git ls-tree -r HEAD` est signalée :
après un renommage, elle laisserait passer sans bruit. Le signalement ne
change pas la sortie.
"""

import argparse
import re
import subprocess
import sys

EXIT_NO = 0
EXIT_USAGE = 2
EXIT_YES = 3

TEST_SUFFIXES = (
    ("_test.go", ".go"),
    (".test.tsx", ".tsx"),
    (".test.ts", ".ts"),
)


def run_git(*args):
    result = subprocess.run(
        ["git", *args], capture_output=True, text=True, check=False
    )
    if result.returncode != 0:
        raise RuntimeError("git %s : %s" % (" ".join(args), result.stderr.strip()))
    return [line for line in result.stdout.split("\n") if line]


def read_patterns(list_path):
    patterns = []
    with open(list_path, encoding="utf-8") as handle:
        for number, line in enumerate(handle, start=1):
            text = line.strip()
            if not text or text.startswith("#"):
                continue
            try:
                patterns.append((number, text, re.compile(text)))
            except re.error as error:
                raise ValueError("%s:%d : motif invalide (%s)" % (list_path, number, error))
    return patterns


def tested_file(path):
    # Un test pèse comme le fichier qu'il teste.
    for test_suffix, source_suffix in TEST_SUFFIXES:
        if path.endswith(test_suffix):
            return path[: -len(test_suffix)] + source_suffix
    return path


def catching_pattern(path, patterns):
    target = tested_file(path)
    for _, text, compiled in patterns:
        if compiled.fullmatch(target):
            return text
    return None


def dead_lines(patterns, tree_paths):
    dead = []
    for number, text, compiled in patterns:
        if not any(compiled.fullmatch(path) for path in tree_paths):
            dead.append((number, text))
    return dead


def main():
    parser = argparse.ArgumentParser(description=__doc__.split("\n")[0])
    parser.add_argument("--base", required=True, help="référence de comparaison")
    parser.add_argument("--list", required=True, dest="list_path", help="liste de motifs")
    args = parser.parse_args()

    try:
        patterns = read_patterns(args.list_path)
        # --no-renames : un fichier déplacé compte sous son ancien nom aussi.
        touched = run_git("diff", "--name-only", "--no-renames", args.base + "...HEAD")
        tree_paths = run_git("ls-tree", "-r", "--name-only", "HEAD")
    except (OSError, ValueError, RuntimeError) as error:
        print("erreur : %s" % error, file=sys.stderr)
        return EXIT_USAGE

    for number, text in dead_lines(patterns, tree_paths):
        print("ligne morte : %s:%d %s" % (args.list_path, number, text))

    caught = 0
    for path in sorted(touched):
        pattern = catching_pattern(path, patterns)
        if pattern is not None:
            caught += 1
            print("%s  <-  %s" % (path, pattern))

    if caught:
        print("arbitre : oui")
        return EXIT_YES
    print("arbitre : non")
    return EXIT_NO


if __name__ == "__main__":
    sys.exit(main())
