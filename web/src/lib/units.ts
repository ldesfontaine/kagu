import type { Translate } from "../i18n/context";
import type { StateTone } from "./tone";

// Les octets se lisent en puissances de 1024, comme df et htop : un disque
// de 80 Go affiché ici est celui que la machine annonce.
const step = 1024;
const unitKeys = ["unit.b", "unit.kb", "unit.mb", "unit.gb", "unit.tb"];

interface Quantity {
  value: string;
  unit: string;
}

// Une décimale sous 10, aucune au-delà : « 3,1 Go », « 41 Go », « 768 Mo ».
function formatNumber(value: number, locale: string): string {
  const digits = value < 10 && value !== Math.floor(value) ? 1 : 0;
  return new Intl.NumberFormat(locale, { minimumFractionDigits: digits, maximumFractionDigits: digits }).format(value);
}

// Choisit l'unité qui garde le nombre sous 1024.
export function bytesQuantity(t: Translate, locale: string, bytes: number): Quantity {
  let value = Math.max(0, bytes);
  let index = 0;
  while (value >= step && index < unitKeys.length - 1) {
    value /= step;
    index += 1;
  }
  return { value: formatNumber(value, locale), unit: t(unitKeys[index] ?? "unit.b") };
}

// Comme bytesQuantity, mais dans l'unité d'une autre quantité : « 3,1 » à
// côté de « 8 Go », pour lire « 3,1 Go / 8 ».
export function bytesIn(locale: string, bytes: number, unitOf: number): string {
  let divisor = 1;
  let reference = Math.max(0, unitOf);
  while (reference >= step && divisor < step ** (unitKeys.length - 1)) {
    reference /= step;
    divisor *= step;
  }
  return formatNumber(Math.max(0, bytes) / divisor, locale);
}

export function formatBytes(t: Translate, locale: string, bytes: number): string {
  const quantity = bytesQuantity(t, locale, bytes);
  return `${quantity.value} ${quantity.unit}`;
}

// Un débit : « 1,2 Mo/s ».
export function formatRate(t: Translate, locale: string, bytesPerSecond: number): string {
  const quantity = bytesQuantity(t, locale, bytesPerSecond);
  return `${quantity.value} ${t("unit.per_second", quantity.unit)}`;
}

// La part d'un tout, en entier ; un tout nul ne donne rien plutôt que
// l'infini.
export function percentOf(part: number, total: number): number {
  if (total <= 0) {
    return 0;
  }
  return Math.min(100, Math.round((part / total) * 100));
}

export function formatDecimal(locale: string, value: number, digits = 1): string {
  return new Intl.NumberFormat(locale, { minimumFractionDigits: digits, maximumFractionDigits: digits }).format(value);
}

// Le processeur d'un conteneur, en % d'un cœur comme docker stats : une
// décimale sous 10 %, aucune au-dessus ; une mesure non nulle sous 0,1 %
// s'écrit « < 0,1 % », jamais « 0 % ».
export function formatCPU(locale: string, percent: number): string {
  if (percent <= 0) {
    return `${formatDecimal(locale, 0, 0)} %`;
  }
  if (percent < 0.1) {
    return `< ${formatDecimal(locale, 0.1, 1)} %`;
  }
  return `${formatDecimal(locale, percent, percent < 10 ? 1 : 0)} %`;
}

// Une jauge passe en attention à 85 %, en danger à 95 % : le seuil de la
// planche « Machine ». Le disque prend les seuils réglés de son alerte.
const defaultThresholds = { attention: 85, danger: 95 };

export function meterTone(percent: number, thresholds = defaultThresholds): StateTone | undefined {
  if (percent >= thresholds.danger) {
    return "danger";
  }
  if (percent >= thresholds.attention) {
    return "warn";
  }
  return undefined;
}
