import { useState, type ReactNode } from "react";

import { useResourceHistory, type Current, type Disk, type Reading, type WindowName } from "../api/resources";
import type { ResourceName } from "../api/session";
import { useNow } from "../hooks/useNow";
import { useI18n, useThresholds } from "../i18n/context";
import { fullestFirst } from "../lib/disks";
import { ago } from "../lib/time";
import type { StateTone } from "../lib/tone";
import { bytesIn, bytesQuantity, formatBytes, formatDecimal, formatRate, meterTone, percentOf, rateQuantity } from "../lib/units";
import { Button } from "./Button";
import { Card, CardBody, CardHeader, Meter, Stat } from "./Card";
import { Chart, type ChartSeries } from "./Chart";
import { Dot } from "./Pill";
import "./Resources.scss";

// Les quatre chiffres clés d'une machine : processeur, mémoire, disque,
// réseau, en tuiles compactes (#141). Sans mesure fraîche, un tiret et la
// raison, jamais un zéro. Les pourcentages sont dans les pieds, dans la
// couleur qu'avait la jauge (un disque presque plein se voit encore) ; les
// jauges par volume sont dans la carte Stockage (MachineStorage).
export function ResourceStats({ current, failed = false }: { current: Current | null; failed?: boolean }) {
  const { t, language } = useI18n();
  const thresholds = useThresholds();
  const now = useNow();
  const sample = current?.available ? current.sample : null;
  const foot = failed ? t("resource.read_failed") : unavailableFoot(t, now, current);
  const memory = sample ? bytesQuantity(t, language, sample.mem_total) : null;
  const disk = sample ? bytesQuantity(t, language, sample.disk_total) : null;
  const rate = sample ? rateQuantity(t, language, sample.net_rx_per_second + sample.net_tx_per_second) : null;
  const memPercent = sample ? percentOf(sample.mem_used, sample.mem_total) : 0;
  const diskPercent = sample ? percentOf(sample.disk_used, sample.disk_total) : 0;
  const volumes = sample?.disks ?? [];
  // Plusieurs volumes : la couleur du plus plein, comme sa jauge en tête de
  // la carte Stockage.
  const diskTonePercent = volumes.length > 1 ? Math.max(...volumes.map((volume) => percentOf(volume.used, volume.total))) : diskPercent;
  return (
    <div className="grid-4 resource-stats">
      <Stat
        compact
        wideFoot
        icon="cpu"
        label={t("resource.cpu")}
        value={sample ? Math.round(sample.cpu_percent) : "–"}
        unit="%"
        foot={sample ? toned(t("resource.cpu_foot", sample.cpu_cores, formatDecimal(language, sample.load_1)), meterTone(sample.cpu_percent, thresholds.cpu)) : foot}
      />
      <Stat
        compact
        wideFoot
        icon="memory"
        label={t("resource.memory")}
        value={sample && memory ? bytesIn(language, sample.mem_used, sample.mem_total) : "–"}
        unit={memory ? `${memory.unit} / ${memory.value}` : undefined}
        foot={sample ? toned(memoryFoot(t, language, sample, memPercent), meterTone(memPercent, thresholds.memory)) : foot}
      />
      <Stat
        compact
        wideFoot
        icon="disk"
        label={t("resource.disk")}
        value={sample && disk ? bytesIn(language, sample.disk_used, sample.disk_total) : "–"}
        unit={disk ? `${disk.unit} / ${disk.value}` : undefined}
        foot={sample ? toned(diskFoot(t, sample, volumes.length, diskPercent, foot), meterTone(diskTonePercent, thresholds.disk)) : foot}
      />
      <Stat
        compact
        wideFoot
        icon="network"
        label={t("resource.network")}
        value={rate ? rate.value : "–"}
        unit={rate?.unit}
        foot={sample ? t("resource.net_foot", formatRate(t, language, sample.net_rx_per_second), formatRate(t, language, sample.net_tx_per_second)) : foot}
      />
    </div>
  );
}

// Le pied d'une tuile dans le ton de la jauge qu'elle remplace : rien de
// plus sous le seuil d'attention.
function toned(text: string, tone: StateTone | undefined): ReactNode {
  return tone === undefined ? text : <b className={tone}>{text}</b>;
}

// Une jauge par volume, la plus pleine en tête, nommée par son point de
// montage ; le périphérique et les octets sont dans l'info-bulle.
export function DiskVolumes({ disks }: { disks: Disk[] }) {
  const { t, language } = useI18n();
  const thresholds = useThresholds().disk;
  return (
    <div className="disk-volumes">
      {fullestFirst(disks).map((disk) => {
        const percent = percentOf(disk.used, disk.total);
        const detail = `${disk.device} · ${formatBytes(t, language, disk.used)} / ${formatBytes(t, language, disk.total)}`;
        return (
          <div className="meter-row" key={disk.mount_point} title={detail}>
            <div className="kv">
              <span className="k mono">{disk.mount_point}</span>
              <span className="mono">{percent} %</span>
            </div>
            <Meter percent={percent} tone={meterTone(percent, thresholds)} />
          </div>
        );
      })}
    </div>
  );
}

// Le cache ZFS à part quand l'agent le dit : il est déjà hors du pourcentage,
// et se rend dès qu'un programme demande de la mémoire.
function memoryFoot(t: ReturnType<typeof useI18n>["t"], language: ReturnType<typeof useI18n>["language"], sample: Reading, percent: number): string {
  const swapUsed = formatBytes(t, language, sample.swap_used);
  const swapTotal = formatBytes(t, language, sample.swap_total);
  if (sample.zfs_cache === undefined) {
    return t("resource.mem_foot", percent, swapUsed, swapTotal);
  }
  return t("resource.mem_foot_zfs", percent, formatBytes(t, language, sample.zfs_cache), swapUsed, swapTotal);
}

// Un seul volume : son pourcentage ; plusieurs : leur nombre et le total.
function diskFoot(t: ReturnType<typeof useI18n>["t"], sample: Reading | null, volumes: number, percent: number, unavailable: string): string {
  if (!sample) {
    return unavailable;
  }
  if (volumes > 1) {
    return t("resource.disks_foot", volumes, percent);
  }
  return t("resource.disk_foot", percent);
}

// Pourquoi il n'y a pas de chiffre : jamais mesuré, ou mesuré trop tôt.
function unavailableFoot(t: ReturnType<typeof useI18n>["t"], now: number, current: Current | null): string {
  if (current?.sample) {
    return t("resource.last_measure", ago(t, current.sample.sampled_at, now));
  }
  return t("resource.unavailable_text");
}

// Les jauges d'une machine : côte à côte, chacune son étiquette et son chiffre
// au-dessus de sa barre. Les trois sur la vue d'ensemble et le tableau ;
// `only` en garde deux sur une tuile (G-3 : deux mesures au plus).
export function MachineMeters({ current, only }: { current: Current | undefined; only?: readonly ResourceName[] }) {
  const { t } = useI18n();
  const thresholds = useThresholds();
  const sample = current?.available ? current.sample : null;
  const all: { key: string; resource: ResourceName; percent: number }[] = [
    { key: "resource.cpu", resource: "cpu", percent: sample ? Math.round(sample.cpu_percent) : 0 },
    { key: "resource.memory", resource: "memory", percent: sample ? percentOf(sample.mem_used, sample.mem_total) : 0 },
    { key: "resource.disk", resource: "disk", percent: sample ? percentOf(sample.disk_used, sample.disk_total) : 0 },
  ];
  const rows = only === undefined ? all : all.filter((row) => only.includes(row.resource));
  return (
    <div className={sample ? "meters" : "meters meters-unavailable"}>
      {rows.map((row) => (
        <div className="meters-item" key={row.key}>
          <div className="meters-text">
            <span className="k">{t(row.key)}</span>
            <span className={sample ? "mono" : "muted"}>{sample ? `${row.percent} %` : t("resource.unavailable")}</span>
          </div>
          <Meter percent={row.percent} tone={sample ? meterTone(row.percent, thresholds[row.resource]) : undefined} />
        </div>
      ))}
    </div>
  );
}

const windows: WindowName[] = ["1h", "24h", "7d", "30d", "90d"];

// La hauteur d'un graphe (axes compris) : 160 px par défaut, moins ici pour que
// l'historique tienne sous les tuiles sur un portable (#141). Le tracé garde
// plus de 80 px, les axes leur texte de 11 px.
const chartHeight = 120;

// L'historique d'une machine : une fenêtre, quatre graphes sur une rangée
// au-dessus de 1280 px, deux en dessous, un sous 860 px.
export function ResourceHistory({ machineID }: { machineID: string }) {
  const { t, language } = useI18n();
  const [timeWindow, setTimeWindow] = useState<WindowName>("1h");
  const history = useResourceHistory(machineID, timeWindow);
  const now = useNow(10_000);
  const data = history.data;
  const spanMs = (data?.span_seconds ?? 3600) * 1000;
  const stepMs = (data?.step_seconds ?? 10) * 1000;
  const points = data?.points ?? [];
  const to = now;
  const from = to - spanMs;
  const memTotal = Math.max(0, ...points.map((point) => point.mem_total));
  const diskTotal = Math.max(0, ...points.map((point) => point.disk_total));
  const percent = (value: number) => `${Math.round(value)} %`;
  const bytes = (value: number) => formatBytes(t, language, value);
  const rate = (value: number) => formatRate(t, language, value);
  return (
    <Card>
      <CardHeader
        title={t("resource.history_title")}
        aside={
          <span className="segmented">
            {windows.map((name) => (
              <Button key={name} small variant={name === timeWindow ? "primary" : "ghost"} onClick={() => setTimeWindow(name)}>
                {t(`resource.window_${name}`)}
              </Button>
            ))}
          </span>
        }
      />
      <CardBody gap={16}>
        <div className="resource-charts">
          <ChartBlock title={t("resource.cpu")} series={[series("cpu", t("resource.used"), points, (point) => point.cpu_percent)]} from={from} to={to} stepMs={stepMs} max={100} format={percent} height={chartHeight} />
          <ChartBlock title={t("resource.memory")} series={[series("mem", t("resource.used"), points, (point) => point.mem_used)]} from={from} to={to} stepMs={stepMs} max={memTotal} format={bytes} height={chartHeight} />
          <ChartBlock
            title={t("resource.network")}
            series={[
              series("rx", t("resource.received"), points, (point) => point.net_rx_per_second),
              series("tx", t("resource.sent"), points, (point) => point.net_tx_per_second),
            ]}
            from={from}
            to={to}
            stepMs={stepMs}
            format={rate}
            height={chartHeight}
          />
          <ChartBlock title={t("resource.disk")} series={[series("disk", t("resource.used"), points, (point) => point.disk_used)]} from={from} to={to} stepMs={stepMs} max={diskTotal} format={bytes} height={chartHeight} />
        </div>
        <span className="secondary">{t("resource.history_text")}</span>
      </CardBody>
    </Card>
  );
}

function series(key: string, label: string, points: Reading[], pick: (point: Reading) => number): ChartSeries {
  return { key, label, points: points.map((point) => ({ at: Date.parse(point.sampled_at), value: pick(point) })) };
}

function ChartBlock({
  title,
  series,
  from,
  to,
  stepMs,
  max,
  format,
  height,
}: {
  title: string;
  series: ChartSeries[];
  from: number;
  to: number;
  stepMs: number;
  max?: number | undefined;
  format: (value: number) => string;
  height: number;
}) {
  return (
    <div className="chart-block">
      <div className="chart-head">
        <span className="side-label">{title}</span>
        {series.length > 1 && (
          <span className="chart-legend">
            {series.map((line, index) => (
              <span key={line.key}>
                <Dot tone={index === 0 ? "accent" : "ok"} />
                {line.label}
              </span>
            ))}
          </span>
        )}
      </div>
      <Chart series={series} from={from} to={to} stepMs={stepMs} max={max} format={format} height={height} />
    </div>
  );
}
