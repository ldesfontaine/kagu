import { expect, test } from "vitest";

import type { Translate } from "../i18n/context";
import { deadlineIn, describeEvery, everyOnce, formatClock, formatDay, formatDuration, formatRemaining, formatWhen, lastPing, seenAgo } from "./time";

// Un faux catalogue : la clé et ses arguments, pour lire ce qui est demandé.
const t: Translate = (key, ...args) => [key, ...args].join(":");

const now = Date.parse("2026-09-12T12:00:00Z");

test("formatDuration arrondit à l'unité qui se lit", () => {
  expect(formatDuration(t, 400)).toBe("time.milliseconds:400");
  expect(formatDuration(t, 12_000)).toBe("time.seconds:12");
  expect(formatDuration(t, 5 * 60_000)).toBe("time.minutes:5");
  expect(formatDuration(t, 24 * 3_600_000)).toBe("time.hours:24");
  expect(formatDuration(t, 49 * 3_600_000)).toBe("time.days:2");
  expect(formatDuration(t, -5)).toBe("time.milliseconds:0");
});

test("formatRemaining arrondit vers le haut", () => {
  expect(formatRemaining(t, 24 * 3_600_000 - 900)).toBe("time.hours:24");
  expect(formatRemaining(t, 4 * 60_000 + 1)).toBe("time.minutes:5");
  expect(formatDuration(t, 4 * 60_000 + 1)).toBe("time.minutes:4");
});

test("formatRemaining garde les minutes entre une heure et un jour", () => {
  expect(formatRemaining(t, 70 * 60_000)).toBe("time.hours:1 time.minutes:10");
  expect(formatRemaining(t, 60 * 60_000)).toBe("time.hours:1");
  expect(formatRemaining(t, 2 * 3_600_000)).toBe("time.hours:2");
  expect(formatRemaining(t, 2 * 3_600_000 + 1)).toBe("time.hours:2 time.minutes:1");
  expect(formatRemaining(t, 49 * 3_600_000)).toBe("time.days:3");
});

test("seenAgo distingue jamais vu, à l'instant et il y a", () => {
  expect(seenAgo(t, null, now)).toBe("machine.never_seen");
  expect(seenAgo(t, "2026-09-12T12:00:00Z", now)).toBe("machine.seen_now");
  expect(seenAgo(t, "2026-09-12T11:59:48Z", now)).toBe("machine.seen_ago:time.seconds:12");
});

test("lastPing et deadlineIn parlent des tâches", () => {
  expect(lastPing(t, null, now)).toBe("job.never");
  expect(lastPing(t, "2026-09-12T11:58:00Z", now)).toBe("job.ago:time.minutes:2");
  expect(deadlineIn(t, null, now)).toBe("job.no_deadline");
  expect(deadlineIn(t, "2026-09-12T11:00:00Z", now)).toBe("job.deadline_passed");
  expect(deadlineIn(t, "2026-09-12T12:03:30Z", now)).toBe("job.deadline_in:time.minutes:4");
});

test("everyOnce nomme la période d'une seule unité, laisse les autres au nombre", () => {
  expect(everyOnce(t, 60_000)).toBe("time.every_minute");
  expect(everyOnce(t, 3_600_000)).toBe("time.every_hour");
  expect(everyOnce(t, 5 * 60_000)).toBeNull();
});

test("formatWhen donne l'heure le jour même, la date sinon", () => {
  const noon = new Date(2026, 9, 12, 12, 0, 0).getTime();
  expect(formatWhen(new Date(2026, 9, 12, 9, 50, 8).toISOString(), noon)).toBe("09:50");
  expect(formatWhen(new Date(2026, 9, 11, 23, 5, 0).toISOString(), noon)).toBe("2026-10-11 23:05");
});

test("describeEvery dit la même phrase pour des secondes et des minutes", () => {
  expect(describeEvery(t, 60_000)).toBe("time.every_minute");
  expect(describeEvery(t, 5 * 60_000)).toBe("time.every time.minutes:5");
  expect(describeEvery(t, 300 * 1000)).toBe(describeEvery(t, 5 * 60_000));
});

test("formatClock et formatWhen portent la date de formatDay", () => {
  const at = "2026-09-11T08:05:07";
  expect(formatDay(at)).toBe("2026-09-11");
  expect(formatClock(at)).toBe("2026-09-11 08:05:07");
  expect(formatWhen(at, now)).toBe("2026-09-11 08:05");
});
