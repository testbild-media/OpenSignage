// Editor of a time window: name, weekdays and times (a period of dates if wanted), on/off,
// and its changes – every change sets things for some zones (or all zones), e.g. zones 1–3
// get playlist A, zone 4 playlist B with a ticker. Saved as one event; a standalone rule
// opened here becomes an event when it is saved.
import { useState } from 'react';
import { Copy, Plus, Trash2 } from 'lucide-react';
import { getLanguage } from '@opensignage/i18n';
import { ApiError, errorText, patch, post } from '../../lib/api';
import { useAction, useQuery, useT } from '../../lib/hooks';
import { useSession } from '../../lib/session';
import { useToast } from '../../components/feedback';
import { Button, Checkbox, Dialog, Field, IconButton, TextInput } from '../../components/ui';
import { ChangeFields, changeDraft, changeResult, copyDraft, type ChangeDraft, type ScheduleData, type SlotInfo } from './ChangeFields';
import { WindowFields, draftWindow, windowDraft, windowProblems } from './WindowFields';
import { followingWindow } from './windows';
import type { ScheduleEntry } from './entries';

export function EventDialog({
  entry,
  copy,
  zoneId,
  data,
  onClose,
  onSaved,
}: {
  /** The entry to change (null: a new time window). */
  entry: ScheduleEntry | null;
  /** A new time window as a copy of this one, right after it. */
  copy?: ScheduleEntry;
  /** Zone of the first change of a new time window. */
  zoneId?: string;
  data: ScheduleData;
  onClose: () => void;
  onSaved: () => void;
}) {
  const t = useT();
  const toast = useToast();
  const { server } = useSession();
  const lang = getLanguage();
  const serverCurrency = server?.currency ?? 'EUR';
  const slotsQ = useQuery<{ slots: SlotInfo[] }>('/api/v1/schedules/slots');
  const src = entry ?? copy ?? null;
  const [name, setName] = useState(copy ? t('admin.schedules.copyName', { name: copy.name }) : (entry?.name ?? ''));
  const [win, setWin] = useState(() => windowDraft(copy ? followingWindow(copy.window) : entry?.window, '17:00', '19:00'));
  const [enabled, setEnabled] = useState(src?.enabled ?? true);
  const [changes, setChanges] = useState<ChangeDraft[]>(() =>
    src ? src.changes.map((c) => changeDraft(c, data.categories, lang)) : [changeDraft({ zoneIds: zoneId ? [zoneId] : [] }, data.categories, lang)],
  );

  const results = changes.map((d) => changeResult(d, data, serverCurrency, t));
  const problems: string[] = [];
  if (!name.trim()) problems.push(t('admin.schedules.problem.name'));
  problems.push(...windowProblems(win).map((k) => t(k)));
  changes.forEach((d, i) => {
    const n = i + 1;
    if (!d.allZones && d.zoneIds.length === 0) problems.push(t('admin.schedules.problem.zones', { n }));
    for (const p of results[i]!.problems) problems.push(t('admin.schedules.problem.change', { n, problem: p }));
  });

  const save = useAction(async () => {
    const body = { name: name.trim(), window: draftWindow(win), enabled, changes: results.map((r) => r.change) };
    if (entry?.kind === 'event') await patch(`/api/v1/schedule-events/${entry.id}`, { ...body, revision: entry.revision });
    else if (entry) await post('/api/v1/schedule-events', { ...body, replaceRule: { id: entry.id, revision: entry.revision } });
    else await post('/api/v1/schedule-events', body);
    toast(t('admin.saved'));
    onSaved();
  });
  // Errors of one change name it ("Change 2: …").
  const err = save.error;
  const part = err instanceof ApiError && typeof err.params.part === 'number' ? err.params.part : null;
  const errText = err ? (part !== null ? t('admin.schedules.problem.change', { n: part + 1, problem: errorText(err) }) : errorText(err)) : '';

  const setChange = (key: number, next: ChangeDraft): void => setChanges((cs) => cs.map((c) => (c.key === key ? next : c)));
  const toggleZone = (d: ChangeDraft, z: string): void =>
    setChange(d.key, { ...d, zoneIds: d.zoneIds.includes(z) ? d.zoneIds.filter((x) => x !== z) : [...d.zoneIds, z] });

  return (
    <Dialog
      title={entry ? t('admin.schedules.event.edit') : t('admin.schedules.addEntry')}
      onClose={onClose}
      wide
      footer={
        <>
          <Button onClick={onClose}>{t('common.action.cancel')}</Button>
          <Button variant="primary" type="submit" form="event-form" busy={save.busy} disabled={problems.length > 0}>
            {t('common.action.save')}
          </Button>
        </>
      }
    >
      <form
        id="event-form"
        className="event-form"
        onSubmit={(e) => {
          e.preventDefault();
          if (problems.length === 0) void save.run();
        }}
      >
        <div className="form event-head">
          {copy && <div className="midnight-hint">{t('admin.schedules.copyHint', { name: copy.name })}</div>}
          <TextInput label={t('admin.schedules.field.name')} value={name} maxLength={200} placeholder={t('admin.schedules.namePlaceholder')} onChange={(e) => setName(e.target.value)} />
          <WindowFields value={win} onChange={setWin} />
          <Checkbox label={t('admin.schedules.field.enabled')} checked={enabled} onChange={setEnabled} />
        </div>
        <div className="event-changes">
          <div className="rule-prices-head">
            <h3>{t('admin.schedules.col.changes')}</h3>
          </div>
          <p className="faint">{t('admin.schedules.event.changesHint')}</p>
          {changes.map((d, i) => (
            <section key={d.key} className="event-change card">
              <div className="event-change-head">
                <h4>{t('admin.schedules.event.change', { n: i + 1 })}</h4>
                <div className="row-actions">
                  <IconButton label={t('admin.schedules.event.copyChange')} onClick={() => setChanges((cs) => [...cs.slice(0, i + 1), { ...copyDraft(d), zoneIds: [], allZones: false }, ...cs.slice(i + 1)])}>
                    <Copy size={16} />
                  </IconButton>
                  {changes.length > 1 && (
                    <IconButton label={t('admin.schedules.event.removeChange')} onClick={() => setChanges((cs) => cs.filter((c) => c.key !== d.key))}>
                      <Trash2 size={16} />
                    </IconButton>
                  )}
                </div>
              </div>
              <Field label={t('admin.schedules.event.zones')} hint={d.allZones ? t('admin.schedules.event.allZonesHint') : undefined}>
                <div className="day-toggles zone-toggles" role="group" aria-label={t('admin.schedules.event.zones')}>
                  {data.globalAllowed && (
                    <button type="button" className={d.allZones ? 'active' : ''} aria-pressed={d.allZones} onClick={() => setChange(d.key, { ...d, allZones: !d.allZones })}>
                      {t('admin.schedules.allZones')}
                    </button>
                  )}
                  {!d.allZones &&
                    data.zones.map((z) => (
                      <button key={z.id} type="button" className={d.zoneIds.includes(z.id) ? 'active' : ''} aria-pressed={d.zoneIds.includes(z.id)} onClick={() => toggleZone(d, z.id)}>
                        {z.name}
                      </button>
                    ))}
                </div>
              </Field>
              <ChangeFields value={d} onChange={(next) => setChange(d.key, next)} data={data} slots={slotsQ.data?.slots} serverCurrency={serverCurrency} />
            </section>
          ))}
          <div>
            <Button icon={<Plus size={16} />} onClick={() => setChanges((cs) => [...cs, changeDraft({ zoneIds: [] }, data.categories, lang)])}>
              {t('admin.schedules.event.addChange')}
            </Button>
          </div>
        </div>
        <div className="rule-form-foot">
          {problems.length > 0 && (
            <ul className="rule-problems">
              {problems.map((p) => (
                <li key={p}>{p}</li>
              ))}
            </ul>
          )}
          {errText && (
            <div className="form-error" role="alert">
              {errText}
            </div>
          )}
        </div>
      </form>
    </Dialog>
  );
}
