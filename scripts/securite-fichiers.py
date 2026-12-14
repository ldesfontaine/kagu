#!/usr/bin/env python3
"""Dit si une branche touche un fichier de la liste de sécurité.

Usage : python3 -I scripts/securite-fichiers.py --base origin/dev --list <liste>

Lit `git diff --name-only <base>...HEAD`, imprime chaque fichier touché avec
le motif qui l'attrape, puis « arbitre : oui » ou « arbitre : non ».
Sortie : 0 « arbitre : non », 3 « arbitre : oui », 2 usage ou liste illisible.

Format de la liste : une expression régulière Python par ligne, comparée au
chemin entier (re.fullmatch) ; « # » commente. Un test (*_test.go,
*.test.ts, *.test.tsx) compte comme le fichier qu'il teste.

Une ligne peut s'écrire `<motif de chemin> :: <motif de contenu>` : le fichier
n'est attrapé que si son chemin passe re.fullmatch ET si re.search du second
motif trouve dans son contenu (`git show HEAD:<chemin>` ou, si le terme
a été retiré, `git show <base>:<chemin>`). Un test est lu avec le fichier qu'il teste.
Contenu illisible : le doute ferme, le fichier est attrapé.

Une ligne dont le motif de chemin n'attrape aucun fichier de `git ls-tree -r HEAD` est signalée :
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

CONTENT_SEPARATOR = " :: "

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


def read_text(*args):
    result = subprocess.run(
        ["git", *args], capture_output=True, text=True, errors="replace", check=False
    )
    if result.returncode != 0:
        return None
    return result.stdout


def read_patterns(list_path):
    patterns = []
    with open(list_path, encoding="utf-8") as handle:
        for number, line in enumerate(handle, start=1):
            text = line.strip()
            if not text or text.startswith("#"):
                continue
            path_text, separator, content_text = text.partition(CONTENT_SEPARATOR)
            try:
                path_pattern = re.compile(path_text.strip())
                content_pattern = re.compile(content_text.strip()) if separator else None
                patterns.append((number, text, path_pattern, content_pattern))
            except re.error as error:
                raise ValueError("%s:%d : motif invalide (%s)" % (list_path, number, error))
    return patterns


def tested_file(path):
    # Un test pèse comme le fichier qu'il teste.
    for test_suffix, source_suffix in TEST_SUFFIXES:
        if path.endswith(test_suffix):
            return path[: -len(test_suffix)] + source_suffix
    return path


def versions_of(path, base):
    # HEAD et base : retirer le terme surveillé d'un fichier doit l'attraper
    # aussi. Fichier ajouté ou supprimé : une seule des deux existe.
    texts = [read_text("show", "HEAD:" + path), read_text("show", base + ":" + path)]
    return [text for text in texts if text is not None]


def content_matches(path, content_pattern, base):
    # Un test est lu avec le fichier qu'il teste.
    candidates = {path, tested_file(path)}
    readable = [text for candidate in sorted(candidates) for text in versions_of(candidate, base)]
    if not readable:
        return True  # le doute ferme
    return any(content_pattern.search(text) for text in readable)


def catching_pattern(path, patterns, base):
    target = tested_file(path)
    for _, text, path_pattern, content_pattern in patterns:
        if not path_pattern.fullmatch(target):
            continue
        if content_pattern is None or content_matches(path, content_pattern, base):
            return text
    return None


def dead_lines(patterns, tree_paths):
    dead = []
    for number, text, compiled, _ in patterns:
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
        pattern = catching_pattern(path, patterns, args.base)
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
