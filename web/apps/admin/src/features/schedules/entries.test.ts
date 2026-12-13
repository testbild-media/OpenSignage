import { describe, expect, it } from 'vitest';
import { filterEntries, isExpired, matchesDay, matchesZone, previewZone, runningNow, type ScheduleEntry } from './entries';

const entry = (id: string, window: ScheduleEntry['window'], changes: ScheduleEntry['changes'], enabled = true): ScheduleEntry => ({
  id,
  kind: 'event',
  revision: 1,
  name: id,
  window,
  enabled,
  editable: true,
  changes,
});
const party = entry('party', { days: [5, 6], start: '20:00', end: '02:00' }, [
  { zoneIds: ['bar', 'terrace'], playlistId: 'a', prices: [] },
  { zoneIds: ['hall'], playlistId: 'b', prices: [] },
]);
const brunch = entry('brunch', { days: [7], start: '10:00', end: '13:00' }, [{ zoneIds: ['terrace'], playlistId: 'c', prices: [] }]);
const xmas = entry('xmas', { days: [4], start: '18:00', end: '22:00', from: '2026-12-24', until: '2026-12-24' }, [{ zoneIds: [], allZones: true, prices: [] }]);

describe('schedule entries', () => {
  it('filter by weekday, date and zone', () => {
    expect(matchesDay(party, { kind: 'weekday', day: 5 })).toBe(true);
    expect(matchesDay(party, { kind: 'weekday', day: 7 })).toBe(false);
    expect(matchesDay(xmas, { kind: 'date', date: '2026-12-24' })).toBe(true); // a Thursday in its period
    expect(matchesDay(xmas, { kind: 'date', date: '2026-12-31' })).toBe(false); // Thursday, outside
    expect(matchesZone(party, 'hall')).toBe(true);
    expect(matchesZone(brunch, 'hall')).toBe(false);
    expect(matchesZone(xmas, 'hall')).toBe(true); // all zones
    expect(matchesZone(brunch, '')).toBe(true);
  });

  it('sorts by start time; from today on hides expired periods, all shows them', () => {
    const all = [party, xmas, brunch];
    expect(filterEntries(all, { day: { kind: 'from', date: '2026-12-13' }, zoneId: '', today: '2026-12-13' }).map((e) => e.id)).toEqual(['brunch', 'xmas', 'party']);
    expect(isExpired(xmas, '2026-12-25')).toBe(true);
    expect(filterEntries(all, { day: { kind: 'from', date: '2026-12-25' }, zoneId: '', today: '2026-12-25' }).map((e) => e.id)).toEqual(['brunch', 'party']);
    expect(filterEntries(all, { day: { kind: 'all' }, zoneId: '', today: '2026-12-25' })).toHaveLength(3);
    expect(filterEntries(all, { day: { kind: 'weekday', day: 4 }, zoneId: '', today: '2026-12-25' })).toHaveLength(0); // xmas is over
    expect(filterEntries(all, { day: { kind: 'weekday', day: 6 }, zoneId: 'terrace', today: '2026-12-13' }).map((e) => e.id)).toEqual(['party']);
    expect(filterEntries(all, { day: { kind: 'date', date: '2026-12-24' }, zoneId: '', today: '2026-12-13' }).map((e) => e.id)).toEqual(['xmas']);
  });

  it('knows what runs now, across midnight and in the period', () => {
    // 2026-12-12 is a Saturday; Berlin is UTC+1.
    expect(runningNow(party, new Date('2026-12-12T20:30:00Z'), 'Europe/Berlin')).toBe(true); // Sat 21:30
    expect(runningNow(party, new Date('2026-12-13T00:30:00Z'), 'Europe/Berlin')).toBe(true); // Sun 01:30, started Sat
    expect(runningNow(party, new Date('2026-12-13T09:30:00Z'), 'Europe/Berlin')).toBe(false);
    expect(runningNow({ ...party, enabled: false }, new Date('2026-12-12T20:30:00Z'), 'Europe/Berlin')).toBe(false);
    expect(runningNow(xmas, new Date('2026-12-24T18:00:00Z'), 'Europe/Berlin')).toBe(true);
    expect(runningNow(xmas, new Date('2026-12-31T18:00:00Z'), 'Europe/Berlin')).toBe(false);
  });

  it('opens the preview of the first zone', () => {
    expect(previewZone(party, ['x'])).toBe('bar');
    expect(previewZone(xmas, ['x', 'y'])).toBe('x');
  });
});
