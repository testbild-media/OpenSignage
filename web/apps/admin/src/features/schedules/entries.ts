// Entries of the schedule page (GET /api/v1/schedule-entries): events and standalone rules
// with a time window, plus the pure helpers of the page – filters by day, date and zone,
// expired periods and "running now".
import type { Event, Rule } from '@opensignage/contracts';
import { inPeriod, isoWeekdayOf, nowInTimezone, periodState, windowSegments } from './windows';

/** An event, or a standalone rule shown as an event with one change (kind "rule", id = the rule's). */
export interface ScheduleEntry extends Event {
  kind: 'event' | 'rule';
  /** The user may change every zone the entry changes. */
  editable: boolean;
}

export interface EntriesResponse {
  entries: ScheduleEntry[];
  defaults: Rule[];
}

/**
 * Day filter: everything (expired periods included), what still runs from a date on, a weekday
 * (1 = Monday) or one date (YYYY-MM-DD; "today" is a date).
 */
export type DayFilter = { kind: 'all' } | { kind: 'from'; date: string } | { kind: 'weekday'; day: number } | { kind: 'date'; date: string };

/** Whether the entry's window starts on the filtered day (on a date: inside its period too). */
export function matchesDay(e: ScheduleEntry, f: DayFilter): boolean {
  switch (f.kind) {
    case 'all':
      return true;
    case 'from':
      return !isExpired(e, f.date);
    case 'weekday':
      return e.window.days.includes(f.day);
    case 'date':
      return e.window.days.includes(isoWeekdayOf(f.date)) && inPeriod(e.window, f.date);
  }
}

/** Whether the entry changes the zone ("" = every zone matches). */
export function matchesZone(e: ScheduleEntry, zoneId: string): boolean {
  return !zoneId || e.changes.some((c) => c.allZones || c.zoneIds.includes(zoneId));
}

/** A dated entry whose last day lies before today. */
export function isExpired(e: ScheduleEntry, today: string): boolean {
  return periodState(e.window, today) === 'expired';
}

/** Whether the entry applies at the instant (switched on, inside its window and period). */
export function runningNow(e: ScheduleEntry, at: Date, timeZone: string): boolean {
  if (!e.enabled) return false;
  const { day, minute, date } = nowInTimezone(at, timeZone);
  return windowSegments(e.window).some((s) => {
    if (s.day !== day || minute < s.start || minute >= s.end) return false;
    const start = s.continued ? previousDate(date) : date;
    return inPeriod(e.window, start);
  });
}

function previousDate(date: string): string {
  return new Date(Date.parse(`${date}T00:00:00Z`) - 86_400_000).toISOString().slice(0, 10);
}

/** Entries for the filters, sorted by start time, then end, then name. A weekday shows no
 *  expired periods; "all" shows them too (e.g. to duplicate an old event). */
export function filterEntries(entries: ScheduleEntry[], f: { day: DayFilter; zoneId: string; today: string }): ScheduleEntry[] {
  return entries
    .filter((e) => matchesDay(e, f.day) && matchesZone(e, f.zoneId) && (f.day.kind !== 'weekday' || !isExpired(e, f.today)))
    .sort((a, b) => a.window.start.localeCompare(b.window.start) || a.window.end.localeCompare(b.window.end) || a.name.localeCompare(b.name) || a.id.localeCompare(b.id));
}

/** The zone a link to the zone preview should open (the first zone of the entry). */
export function previewZone(e: ScheduleEntry, zoneIds: string[]): string | undefined {
  for (const c of e.changes) {
    if (c.zoneIds.length) return c.zoneIds[0];
  }
  return e.changes.some((c) => c.allZones) ? zoneIds[0] : undefined;
}
