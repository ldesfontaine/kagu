// Lire un .env collé, dans le navigateur, comme la bibliothèque dotenv de
// Compose le lit (compose-go v2.17.0, la lecture de l'agent) : les cas de
// testdata/dotenv/ tiennent les deux lectures ensemble (R-SEC-8). Ce fichier
// ne parle à personne : le texte collé n'est ni envoyé, ni gardé.

type DotenvGroup = "setting" | "secret";
export type SecretBirth = "typed" | "generated";

// Une ligne lue : le nom, la valeur telle que Compose la lit, l'aide (les
// lignes # contiguës au-dessus), le groupe proposé, et si le nom tient le
// motif des noms de variable (sinon la ligne se montre refusée).
export interface DotenvEntry {
  name: string;
  value: string;
  help: string;
  group: DotenvGroup;
  nameAllowed: boolean;
}

// Un texte que Compose refuse est refusé entier.
export type DotenvReading = { ok: true; entries: DotenvEntry[] } | { ok: false };

// Une ligne de l'aperçu : la lecture, le groupe éventuellement changé d'un
// clic, la naissance choisie pour un secret.
export interface PasteLine extends DotenvEntry {
  birth: SecretBirth;
}

// Ce que « Appliquer » écrit dans la déclaration (réglages, leurs aides, noms
// de secrets) et, à part, les valeurs de secret collées : elles ne vont que
// dans le secret de l'ordre de déploiement.
export interface PasteChanges {
  settings: Record<string, string>;
  settingHelp: Record<string, string>;
  secrets: { name: string; birth: SecretBirth; help: string }[];
  secretValues: Record<string, string>;
}

const MAX_HELP_LENGTH = 200;
// Le motif d'un nom de variable (agentwire.IsComposeEnvKey) : tenu par les cas
// dorés, qui disent les noms que le navigateur refuse.
const ENV_NAME = /^[A-Za-z_][A-Za-z0-9_]{0,63}$/;
const SECRET_NAME_PARTS = ["PASSWORD", "PASSWD", "SECRET", "KEY", "TOKEN"];

class Refused extends Error {}

// Les espaces de Go (unicode.IsSpace) : ni \s de JavaScript, qui compte le
// BOM, ni trim(), qui l'ôte.
const SPACE = /[\t\n\v\f\r \u0085\u00a0\u1680\u2000-\u200a\u2028\u2029\u202f\u205f\u3000]/;
// Un espace qui n'est pas un saut de ligne (isSpace du lecteur de Compose).
const BLANK = /[\t\v\f\r \u0085\u00a0]/;

function isSpace(char: string): boolean {
  return SPACE.test(char);
}

function isBlank(char: string): boolean {
  return BLANK.test(char);
}

function trimEndSpace(text: string): string {
  let end = text.length;
  while (end > 0 && isSpace(text[end - 1] as string)) {
    end--;
  }
  return text.slice(0, end);
}

function skipBlanks(text: string, from: number): number {
  let at = from;
  while (at < text.length && isBlank(text[at] as string)) {
    at++;
  }
  return at;
}

// Le début de la prochaine instruction : les espaces et les lignes de
// commentaire sautent. -1 : plus rien.
function statementStart(src: string, from: number): number {
  let at = from;
  for (;;) {
    while (at < src.length && isSpace(src[at] as string)) {
      at++;
    }
    if (at >= src.length) {
      return -1;
    }
    if (src[at] !== "#") {
      return at;
    }
    const lineEnd = src.indexOf("\n", at);
    if (lineEnd === -1) {
      return -1;
    }
    at = lineEnd;
  }
}

interface KeyName {
  key: string;
  // Où la valeur commence, espaces ôtés.
  valueAt: number;
  // Un nom seul sur sa ligne : Compose le prend à l'environnement, qui est
  // vide ici.
  inherited: boolean;
}

const EXPORT_PREFIX = /export[\t\n\f\r ]+/y;
const NAME_CHAR = /^[\p{L}\p{N}_.\-[\]]$/u;

function locateKeyName(src: string, from: number): KeyName {
  let at = from;
  EXPORT_PREFIX.lastIndex = at;
  if (EXPORT_PREFIX.test(src)) {
    at += "export".length;
    while (at < src.length && isBlank(src[at] as string)) {
      at++;
    }
  }
  if (at >= src.length) {
    throw new Refused("zero length string");
  }
  let terminator = -1;
  let inherited = false;
  for (let index = at; index < src.length; ) {
    const char = String.fromCodePoint(src.codePointAt(index) as number);
    if (isBlank(char)) {
      index += char.length;
      continue;
    }
    if (char === "=" || char === ":" || char === "\n") {
      terminator = index;
      inherited = char === "\n";
      break;
    }
    if (!NAME_CHAR.test(char)) {
      throw new Refused("unexpected character in variable name");
    }
    index += char.length;
  }
  let keyEnd = terminator;
  if (terminator === -1) {
    keyEnd = src.length;
    inherited = true;
  }
  const key = trimEndSpace(src.slice(at, keyEnd));
  if (key === "") {
    throw new Refused("key cannot be empty");
  }
  if (key.includes(" ")) {
    throw new Refused("key cannot contain a space");
  }
  const after = terminator === -1 ? src.length : terminator + 1;
  return { key, valueAt: skipBlanks(src, after), inherited };
}

type Mapping = Map<string, string>;

// L'interpolation de template.Substitute (compose-go) : ${A}, $A, $$, et les
// défauts :-, -, :+, +, :?, ?. Le motif est celui de la bibliothèque.
const NAMED = "[_a-z][_a-z0-9]*";
const BRACED = "[_a-z][_a-z0-9]*(?::?[-+?]([^\\n]*))?";
const PATTERN_TEXT = `\\$(?:(\\$)|(${NAMED})|\\{(?:(${BRACED})\\}|()))`;

function firstBraceClosing(text: string): number {
  let open = 0;
  for (let index = 0; index < text.length; index++) {
    if (text[index] === "}") {
      open--;
      if (open === 0) {
        return index;
      }
    }
    if (text[index] === "{") {
      open++;
      index++;
    }
  }
  return -1;
}

// Où l'opérateur s'écrit en premier dans le gabarit : c'est lui qui juge.
const OPERATORS = [":?", "?", ":-", "-", ":+", "+"];

function operatorOf(template: string): string | undefined {
  let best: string | undefined;
  let bestIndex = -1;
  for (const operator of OPERATORS) {
    const index = template.indexOf(operator);
    if (index >= 0 && (bestIndex === -1 || index < bestIndex)) {
      best = operator;
      bestIndex = index;
    }
  }
  return best;
}

function partition(text: string, separator: string): [string, string] {
  const index = text.indexOf(separator);
  return index === -1 ? [text, ""] : [text.slice(0, index), text.slice(index + separator.length)];
}

// Le résultat d'un opérateur : undefined quand il ne s'applique pas.
function applyOperator(operator: string, substitution: string, mapping: Mapping): string | undefined {
  if (!substitution.includes(operator)) {
    return undefined;
  }
  const [name, rest] = partition(substitution, operator);
  const value = mapping.get(name);
  const set = value !== undefined;
  switch (operator) {
    case ":?":
    case "?":
      if (!set || (operator === ":?" && value === "")) {
        substitute(rest, mapping);
        throw new Refused("required variable is missing a value");
      }
      return value;
    case ":-":
    case "-":
      if (!set || (operator === ":-" && value === "")) {
        return substitute(rest, mapping);
      }
      return value;
    default:
      if (set && (operator === "+" || value !== "")) {
        return substitute(rest, mapping);
      }
      return value ?? "";
  }
}

function substitute(template: string, mapping: Mapping): string {
  const pattern = new RegExp(PATTERN_TEXT, "gi");
  return template.replace(pattern, (matched: string) => replacement(matched, mapping));
}

function replacement(matched: string, mapping: Mapping): string {
  let substring = matched;
  let rest = "";
  const closing = firstBraceClosing(substring);
  if (closing > -1) {
    rest = substring.slice(closing + 1);
    substring = substring.slice(0, closing + 1);
  }
  const groups = new RegExp(`^${PATTERN_TEXT}`, "i").exec(substring);
  if (groups === null) {
    throw new Refused("invalid template");
  }
  const escaped = groups[1] ?? "";
  if (escaped !== "") {
    return "$";
  }
  let substitution = groups[2] ?? "";
  let braced = false;
  if (substitution === "") {
    substitution = groups[3] ?? "";
    braced = true;
  }
  if (substitution === "") {
    throw new Refused("invalid template");
  }
  if (braced) {
    const operator = operatorOf(matched);
    const applied = operator === undefined ? undefined : applyOperator(operator, substitution, mapping);
    if (applied !== undefined) {
      return applied + substitute(rest, mapping);
    }
  }
  return mapping.get(substitution) ?? "";
}

// Les échappements d'une valeur entre guillemets doubles : ceux de Go, et
// eux seuls (\a \b \f \n \r \t \v \\ \$ \0NNN).
const ESCAPE = /\\(?:[abcfnrtv$"\\]|0\d{0,3})/g;
const SIMPLE_ESCAPES: Record<string, string> = { a: "\x07", b: "\b", f: "\f", n: "\n", r: "\r", t: "\t", v: "\v", "\\": "\\", '"': '"' };

function unescapeMatch(matched: string): string {
  if (matched === "\\$") {
    return "$$";
  }
  const rewritten = matched.startsWith("\\0") ? "\\" + matched.slice(2) : matched;
  const letter = rewritten[1] ?? "";
  const simple = SIMPLE_ESCAPES[letter];
  if (simple !== undefined) {
    return simple;
  }
  if (/^\\[0-7][0-7][0-7]$/.test(rewritten)) {
    const code = Number.parseInt(rewritten.slice(1), 8);
    return code > 255 ? rewritten : String.fromCodePoint(code);
  }
  return rewritten;
}

function expandEscapes(text: string): string {
  return text.replace(ESCAPE, unescapeMatch);
}

interface Value {
  value: string;
  next: number;
}

function extractValue(src: string, from: number, mapping: Mapping): Value {
  const quote = src[from];
  if (quote !== '"' && quote !== "'") {
    const lineEnd = src.indexOf("\n", from);
    const line = src.slice(from, lineEnd === -1 ? src.length : lineEnd);
    const commentAt = line.indexOf(" #");
    const kept = trimEndSpace(commentAt === -1 ? line : line.slice(0, commentAt));
    return { value: substitute(kept, mapping), next: lineEnd === -1 ? src.length : lineEnd + 1 };
  }
  let escaping = false;
  let chars = "";
  for (let index = from + 1; index < src.length; index++) {
    const char = src[index] as string;
    if (char !== quote) {
      if (!escaping && char === "\\") {
        escaping = true;
        continue;
      }
      if (escaping) {
        escaping = false;
        chars += "\\";
      }
      chars += char;
      continue;
    }
    if (escaping) {
      escaping = false;
      chars += char;
      continue;
    }
    const value = quote === '"' ? substitute(expandEscapes(chars), mapping) : chars;
    return { value, next: index + 1 };
  }
  throw new Refused("unterminated quoted value");
}

// L'aide d'une ligne : les lignes # qui la touchent par le dessus, leur # et
// leurs espaces ôtés, jointes par une espace.
function helpAbove(src: string, statementAt: number): string {
  const lines = src.slice(0, statementAt).split("\n");
  // La dernière case est le début de la ligne de l'instruction elle-même.
  lines.pop();
  const pieces: string[] = [];
  while (lines.length > 0) {
    const line = (lines.pop() as string).replace(/^[ \t]+/, "");
    if (!line.startsWith("#")) {
      break;
    }
    // Un caractère de contrôle n'a rien à faire dans une aide : le serveur le refuserait.
    const text = line.slice(1).replace(/[\u0000-\u001f\u007f-\u009f]+/g, " ").trim();
    if (text !== "") {
      pieces.unshift(text);
    }
  }
  return Array.from(pieces.join(" ")).slice(0, MAX_HELP_LENGTH).join("");
}

function nameLooksSecret(name: string): boolean {
  const upper = name.toUpperCase();
  return SECRET_NAME_PARTS.some((part) => upper.includes(part));
}

function proposedGroup(name: string, value: string): DotenvGroup {
  return value === "" || nameLooksSecret(name) ? "secret" : "setting";
}

export function readDotenv(text: string): DotenvReading {
  const values: Mapping = new Map();
  const helps = new Map<string, string>();
  let at = 0;
  try {
    for (;;) {
      const start = statementStart(text, at);
      if (start === -1) {
        break;
      }
      const located = locateKeyName(text, start);
      if (located.inherited) {
        at = located.valueAt;
        continue;
      }
      const extracted = extractValue(text, located.valueAt, values);
      values.set(located.key, extracted.value);
      helps.set(located.key, helpAbove(text, start));
      at = extracted.next;
    }
  } catch (error) {
    if (error instanceof Refused) {
      return { ok: false };
    }
    throw error;
  }
  const entries = Array.from(values, ([name, value]): DotenvEntry => ({ name, value, help: helps.get(name) ?? "", group: proposedGroup(name, value), nameAllowed: ENV_NAME.test(name) }));
  return { ok: true, entries };
}

// « Appliquer » seul ne déploie pas : la page ne reçoit aucune valeur.
export function withoutSecretValues(changes: PasteChanges): PasteChanges {
  return { ...changes, secretValues: {} };
}

// Ce que « Appliquer » écrit. Une ligne au nom refusé ne part nulle part. Un
// secret « tiré » n'envoie pas la valeur collée ; une valeur vide n'est pas
// une valeur saisie.
export function pasteChanges(lines: readonly PasteLine[]): PasteChanges {
  const changes: PasteChanges = { settings: {}, settingHelp: {}, secrets: [], secretValues: {} };
  for (const line of lines) {
    if (!line.nameAllowed) {
      continue;
    }
    if (line.group === "setting") {
      changes.settings[line.name] = line.value;
      if (line.help !== "") {
        changes.settingHelp[line.name] = line.help;
      }
      continue;
    }
    changes.secrets.push({ name: line.name, birth: line.birth, help: line.help });
    if (line.birth === "typed" && line.value !== "") {
      changes.secretValues[line.name] = line.value;
    }
  }
  return changes;
}
