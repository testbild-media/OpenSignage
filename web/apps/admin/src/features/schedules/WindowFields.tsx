// The time window of a schedule rule or of a playlist item: weekdays, start and end (with a
// clear note on windows over midnight) and, if wanted, a period of dates. Same rules as the
// server (internal/contracts Window).
import { useMemo } from 'react';
import type { Window } from '@opensignage/contracts';
import { getLanguage } from '@opensignage/i18n';
import { useT } from '../../lib/hooks';
import { Field, TextInput } from '../../components/ui';
import { Segmented } from '../../components/controls';
import { formatDate, isDate, isoWeekdayOf, midnightInfo, parseHHMM, periodProblem, weekdayLabels } from './windows';
import './schedules.css';

/** A window while it is edited: every week, or only between two dates (either may stay open). */
export interface WindowDraft {
  days: number[];
  start: string;
  end: string;
  dated: boolean;
  from: string;
  until: string;
}

/** The draft of a window (a new one: Monday to Friday, start and end as given). */
export function windowDraft(w: Window | undefined, start: string, end: string): WindowDraft {
  return { days: w?.days ?? [1, 2, 3, 4, 5], start: w?.start ?? start, end: w?.end ?? end, dated: !!(w?.from || w?.until), from: w?.from ?? '', until: w?.until ?? '' };
}

/** The window a draft describes. */
export function draftWindow(d: WindowDraft): Window {
  return { days: [...d.days].sort((a, b) => a - b), start: d.start, end: d.end, ...(d.dated && d.from ? { from: d.from } : {}), ...(d.dated && d.until ? { until: d.until } : {}) };
}

/** What is wrong with a draft, as translation keys (none = it can be saved). */
export function windowProblems(d: WindowDraft): string[] {
  const out: string[] = [];
  if (d.days.length === 0) out.push('admin.schedules.problem.days');
  if (parseHHMM(d.start) === null || parseHHMM(d.end) === null) out.push('admin.schedules.problem.time');
  if (d.dated) {
    if (!d.from && !d.until) out.push('admin.schedules.problem.periodEmpty');
    if ((d.from && !isDate(d.from)) || (d.until && !isDate(d.until))) out.push('admin.schedules.problem.periodDate');
    const period = periodProblem(d.days, d.from, d.until);
    if (period === 'order') out.push('admin.schedules.problem.period');
    if (period === 'days') out.push('admin.schedules.problem.periodDays');
  }
  return out;
}

export function WindowFields({ value, onChange }: { value: WindowDraft; onChange: (d: WindowDraft) => void }) {
  const t = useT();
  const lang = getLanguage();
  const labels = useMemo(() => weekdayLabels(lang), [lang]);
  const longLabels = useMemo(() => weekdayLabels(lang, 'long'), [lang]);
  const { days, start, end, dated, from, until } = value;
  const set = (patch: Partial<WindowDraft>): void => onChange({ ...value, ...patch });
  const toggleDay = (d: number): void => set({ days: days.includes(d) ? days.filter((x) => x !== d) : [...days, d] });
  const info = midnightInfo(start, end);
  const period = dated ? periodProblem(days, from, until) : null;
  return (
    <>
      <Field label={t('admin.schedules.field.days')}>
        <div className="day-toggles" role="group" aria-label={t('admin.schedules.field.days')}>
          {[1, 2, 3, 4, 5, 6, 7].map((d) => (
            <button key={d} type="button" className={days.includes(d) ? 'active' : ''} aria-pressed={days.includes(d)} title={longLabels[d]} onClick={() => toggleDay(d)}>
              {labels[d]}
            </button>
          ))}
          <span className="day-presets">
            <button type="button" className="link-btn" onClick={() => set({ days: [1, 2, 3, 4, 5] })}>
              {t('admin.schedules.preset.weekdays')}
            </button>
            <button type="button" className="link-btn" onClick={() => set({ days: [6, 7] })}>
              {t('admin.schedules.preset.weekend')}
            </button>
            <button type="button" className="link-btn" onClick={() => set({ days: [1, 2, 3, 4, 5, 6, 7] })}>
              {t('admin.schedules.preset.daily')}
            </button>
          </span>
        </div>
      </Field>
      <div className="form-row">
        <TextInput label={t('admin.schedules.field.start')} type="time" step={60} value={start} onChange={(e) => set({ start: e.target.value.slice(0, 5) })} />
        <TextInput label={t('admin.schedules.field.end')} type="time" step={60} value={end} onChange={(e) => set({ end: e.target.value.slice(0, 5) })} />
      </div>
      {info && (
        <div className={`midnight-hint ${info === 'same_day' ? '' : 'emphasis'}`}>
          {t(`admin.schedules.midnight.${info}`, { start, end })}
          {info !== 'same_day' && <div className="faint">{t('admin.schedules.midnight.daysNote')}</div>}
        </div>
      )}
      <Field label={t('admin.schedules.field.period')}>
        <Segmented
          value={dated ? 'dates' : 'weekly'}
          onChange={(v) => set({ dated: v === 'dates' })}
          options={[
            { value: 'weekly', label: t('admin.schedules.period.weekly') },
            { value: 'dates', label: t('admin.schedules.period.dates') },
          ]}
        />
      </Field>
      {dated && (
        <>
          <div className="form-row">
            <TextInput label={t('admin.schedules.field.from')} type="date" value={from} onChange={(e) => set({ from: e.target.value })} />
            <TextInput label={t('admin.schedules.field.until')} type="date" value={until} min={from || undefined} onChange={(e) => set({ until: e.target.value })} />
          </div>
          <div className="faint">{t('admin.schedules.period.hint')}</div>
          {period === 'days' && from && isDate(from) && (
            <div className="midnight-hint emphasis">
              {t('admin.schedules.problem.periodDays')}{' '}
              <button type="button" className="link-btn" onClick={() => set({ days: [isoWeekdayOf(from)] })}>
                {t('admin.schedules.period.useDay', { day: `${longLabels[isoWeekdayOf(from)]} ${formatDate(from, lang)}` })}
              </button>
            </div>
          )}
        </>
      )}
    </>
  );
}
