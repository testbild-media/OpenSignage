// Time schedules as one table: every time window (with all zones it changes) sorted by its
// start time, filtered by day, date and zone; what runs now in each zone; the default rule of
// every zone. A time window can change several zones at once (an event of several changes).
import { useCallback, useMemo, useState } from 'react';
import { Link, useLocation } from 'react-router';
import { ChevronLeft, ChevronRight, Copy, Pencil, Plus, Trash2 } from 'lucide-react';
import { NO_GROUP_ID, type EventChange, type Rule } from '@opensignage/contracts';
import { getLanguage } from '@opensignage/i18n';
import { del, errorText, patch } from '../../lib/api';
import { useAction, useQuery, useT } from '../../lib/hooks';
import { useEvents } from '../../lib/events';
import { useSession } from '../../lib/session';
import { useConfirm, useToast } from '../../components/feedback';
import { Badge, Button, DataState, IconButton, PageHeader, Select } from '../../components/ui';
import { Segmented, Switch } from '../../components/controls';
import { useRights } from '../../lib/rights';
import type { Category, Product } from '../products/types';
import { playablePlaylists, type PlaylistSummary, type TickerTemplateList, type Zone } from '../zones/types';
import type { ScheduleData } from './ChangeFields';
import { EventDialog } from './EventDialog';
import { NowPanel } from './NowPanel';
import { RuleDialog } from './RuleDialog';
import { filterEntries, previewZone, runningNow, type DayFilter, type EntriesResponse, type ScheduleEntry } from './entries';
import { useNowIn } from './useNowIn';
import { addDays, formatDate, formatDays, hasPeriod, isDate, isoWeekdayOf, midnightInfo, nextOccurrence, periodState, weekdayLabels } from './windows';

type Editing = { kind: 'entry'; entry: ScheduleEntry | null; copy?: ScheduleEntry; zoneId?: string } | { kind: 'default'; rule: Rule | null; zoneId: string } | null;

/** The period of a dated window, its state and a link to the zone preview at its next day. */
function PeriodLine({ entry, today, lang, zoneId }: { entry: ScheduleEntry; today: string; lang: string; zoneId?: string }) {
  const t = useT();
  const w = entry.window;
  const label =
    w.from && w.until
      ? w.from === w.until
        ? formatDate(w.from, lang)
        : `${formatDate(w.from, lang)} – ${formatDate(w.until, lang)}`
      : w.from
        ? t('admin.schedules.periodFrom', { date: formatDate(w.from, lang) })
        : t('admin.schedules.periodUntil', { date: formatDate(w.until!, lang) });
  const state = periodState(w, today);
  const next = state === 'expired' ? null : nextOccurrence(w, today);
  return (
    <div className="rule-period">
      <span>{label}</span>
      {state === 'expired' && <Badge tone="warning">{t('admin.schedules.expired')}</Badge>}
      {state === 'upcoming' && <Badge tone="primary">{t('admin.schedules.upcoming')}</Badge>}
      {next && zoneId && <Link to={`/zones/${encodeURIComponent(zoneId)}/preview?at=${next}T${w.start}`}>{t('admin.schedules.previewOn', { date: formatDate(next, lang, false) })}</Link>}
    </div>
  );
}

/** One line per change: its zones, then what it sets. */
function ChangeSummary({ change, zones, playlists }: { change: EventChange; zones: Zone[]; playlists: PlaylistSummary[] | undefined }) {
  const t = useT();
  const zoneNames = change.allZones ? t('admin.schedules.allZones') : change.zoneIds.map((id) => zones.find((z) => z.id === id)?.name ?? '…').join(', ');
  const playlist = change.playlistId ? (playlists?.find((p) => p.id === change.playlistId)?.name ?? '…') : '';
  const playable = useMemo(() => new Set(playablePlaylists(playlists).map((p) => p.id)), [playlists]);
  const groupName = (id: string): string =>
    id === NO_GROUP_ID ? t('admin.zones.groups.ungrouped') : (zones.find((z) => z.id === change.zoneIds[0])?.groups?.find((g) => g.id === id)?.name ?? '…');
  return (
    <div className="entry-change">
      <span className="entry-zones">{zoneNames}</span>
      <span className="entry-what">
        {playlist ? <span>{playlist}</span> : (change.groupPlaylists ?? []).length === 0 && <span className="muted">{t('admin.schedules.pricesOnly')}</span>}
        {change.playlistId && playlists && !playable.has(change.playlistId) && <Badge tone="warning">{t('admin.schedules.playlistUnavailable')}</Badge>}
        {(change.groupPlaylists ?? []).map((g) => (
          <span key={g.groupId} className="muted">
            {groupName(g.groupId)}: {playlists?.find((p) => p.id === g.playlistId)?.name ?? '…'}
          </span>
        ))}
        {change.prices.length > 0 && <Badge>{t('admin.schedules.summary.prices', { count: change.prices.length })}</Badge>}
        {change.ticker && <Badge tone="primary">{change.ticker.hide ? t('admin.schedules.ticker.hiddenBadge') : t('admin.schedules.ticker.badge')}</Badge>}
        {(change.images ?? []).map((im) => (
          <Badge key={im.slot}>{t('admin.schedules.images.badge', { slot: im.slot })}</Badge>
        ))}
      </span>
    </div>
  );
}

export function SchedulesPage() {
  const t = useT();
  const toast = useToast();
  const confirm = useConfirm();
  const location = useLocation();
  const { server } = useSession();
  const tz = server?.timezone || 'UTC';
  const lang = getLanguage();
  const labels = useMemo(() => weekdayLabels(lang), [lang]);
  const longLabels = useMemo(() => weekdayLabels(lang, 'long'), [lang]);
  const now = useNowIn(tz);
  const entriesQ = useQuery<EntriesResponse>('/api/v1/schedule-entries');
  const zonesQ = useQuery<{ zones: Zone[] }>('/api/v1/zones');
  const playlistsQ = useQuery<{ playlists: PlaylistSummary[] }>('/api/v1/playlists');
  const productsQ = useQuery<{ products: Product[] }>('/api/v1/products');
  const archivedQ = useQuery<{ products: Product[] }>('/api/v1/products?archived=1');
  const catsQ = useQuery<{ categories: Category[] }>('/api/v1/categories');
  const tickersQ = useQuery<TickerTemplateList>('/api/v1/ticker-templates');
  useEvents(['zones'], () => {
    entriesQ.reload();
    zonesQ.reload();
  });
  useEvents(['content'], () => playlistsQ.reload());
  useEvents(['products'], () => {
    productsQ.reload();
    archivedQ.reload();
    catsQ.reload();
  });
  const rights = useRights();
  const zones = useMemo(() => zonesQ.data?.zones ?? [], [zonesQ.data]);
  const editZones = zones.filter((z) => rights.canEditZone(z.id));

  // Filters: from today on (the start), one date (today, or stepped day by day), everything
  // (expired periods too, e.g. to duplicate an old event) or a weekday; and a zone – a link
  // from the zone list (/schedules#zone-<id>) selects the zone.
  const linkedZone = /^#zone-(.+)$/.exec(location.hash)?.[1];
  const [zoneFilter, setZoneFilter] = useState(linkedZone ? decodeURIComponent(linkedZone) : '');
  const [mode, setMode] = useState<'from' | 'date' | 'all' | number>('from');
  const [date, setDate] = useState(now.date);
  const day: DayFilter = mode === 'from' ? { kind: 'from', date: now.date } : mode === 'date' ? { kind: 'date', date } : mode === 'all' ? { kind: 'all' } : { kind: 'weekday', day: mode };
  const dayValue = mode === 'from' ? 'from' : mode === 'all' ? 'all' : mode === 'date' ? (date === now.date ? 'today' : '') : String(mode);
  const showDate = (d: string): void => {
    setDate(isDate(d) ? d : now.date);
    setMode('date');
  };

  const [editing, setEditing] = useState<Editing>(null);
  const [toggling, setToggling] = useState<string | null>(null);
  const close = useCallback(() => setEditing(null), []);

  const toggle = useAction(async (e: ScheduleEntry) => {
    setToggling(e.id);
    try {
      const path = e.kind === 'event' ? `/api/v1/schedule-events/${e.id}` : `/api/v1/schedules/${e.id}`;
      await patch(path, { revision: e.revision, enabled: !e.enabled });
      toast(e.enabled ? t('admin.schedules.disabledDone', { name: e.name }) : t('admin.schedules.enabledDone', { name: e.name }));
    } catch (err) {
      toast(errorText(err), 'error');
    } finally {
      setToggling(null);
      entriesQ.reload();
    }
  });
  const remove = useAction(async (e: ScheduleEntry) => {
    const ok = await confirm({ title: t('admin.schedules.delete'), message: t('admin.schedules.deleteConfirm', { name: e.name }), confirmLabel: t('common.action.delete'), danger: true });
    if (!ok) return;
    try {
      await del(e.kind === 'event' ? `/api/v1/schedule-events/${e.id}` : `/api/v1/schedules/${e.id}`);
      toast(t('admin.schedules.deleted', { name: e.name }));
    } catch (err) {
      toast(errorText(err), 'error');
    }
    entriesQ.reload();
  });

  const data: ScheduleData = {
    zones: rights.unrestricted ? zones : editZones,
    globalAllowed: rights.canManageGlobal,
    playlists: playlistsQ.data?.playlists,
    products: productsQ.data?.products ?? [],
    archivedProducts: archivedQ.data?.products ?? [],
    categories: catsQ.data?.categories ?? [],
    tickerTemplates: tickersQ.data?.tickerTemplates ?? [],
    defaultTicker: tickersQ.data?.default,
  };
  const dialogReady = !!zonesQ.data && !!productsQ.data && !!catsQ.data;
  const entries = useMemo(() => entriesQ.data?.entries ?? [], [entriesQ.data]);
  const shown = filterEntries(entries, { day, zoneId: zoneFilter, today: now.date });
  const shownZones = zoneFilter ? zones.filter((z) => z.id === zoneFilter) : zones;
  const defaults = entriesQ.data?.defaults ?? [];
  const at = new Date(); // useNowIn re-renders the page every 30 s ("running now")

  return (
    <div className="page schedules-page">
      <PageHeader
        title={t('admin.schedules.title')}
        subtitle={t('admin.schedules.subtitle')}
        actions={
          (rights.canManageGlobal || editZones.length > 0) && (
            <Button variant="primary" icon={<Plus size={16} />} disabled={!dialogReady} onClick={() => setEditing({ kind: 'entry', entry: null, zoneId: zoneFilter || editZones[0]?.id })}>
              {t('admin.schedules.addEntry')}
            </Button>
          )
        }
      />
      <DataState loading={(entriesQ.loading && !entriesQ.data) || (zonesQ.loading && !zonesQ.data)} error={entriesQ.error ?? zonesQ.error} onRetry={() => (entriesQ.reload(), zonesQ.reload())}>
        {zones.length === 0 ? (
          <div className="state state-empty">
            <div>{t('admin.schedules.noZones')}</div>
            <Link to="/zones" className="btn btn-secondary">
              {t('admin.nav.zones')}
            </Link>
          </div>
        ) : (
          <>
            <section className="card schedule-section">
              <h2>{t('admin.schedules.nowTitle')}</h2>
              <div className="now-grid">
                {shownZones.map((z) => (
                  <div key={z.id} className="now-zone">
                    <div className="strong">
                      {z.name} {z.state === 'CLOSED' && <Badge tone="warning">{t('admin.zones.closed')}</Badge>}
                    </div>
                    <NowPanel zoneId={z.id} rules={[]} />
                  </div>
                ))}
              </div>
            </section>

            <section className="card schedule-section">
              <div className="schedule-section-head">
                <h2>{t('admin.schedules.entriesTitle')}</h2>
              </div>
              <div className="schedule-filters">
                <Segmented
                  value={dayValue}
                  label={t('admin.schedules.filter.day')}
                  onChange={(v) => {
                    if (v === 'today') return showDate(now.date);
                    setDate(now.date);
                    setMode(v === 'from' || v === 'all' ? v : Number(v));
                  }}
                  options={[
                    { value: 'from', label: t('admin.schedules.filter.from') },
                    { value: 'today', label: t('admin.schedules.filter.today') },
                    { value: 'all', label: t('admin.schedules.filter.all') },
                    ...[1, 2, 3, 4, 5, 6, 7].map((d) => ({ value: String(d), label: labels[d]!, title: longLabels[d] })),
                  ]}
                />
                <div className="schedule-date">
                  <span>{t('admin.schedules.filter.date')}</span>
                  <IconButton label={t('admin.schedules.filter.prevDay')} onClick={() => showDate(addDays(date, -1))}>
                    <ChevronLeft size={16} />
                  </IconButton>
                  <input
                    className={`input input-sm ${mode === 'date' ? 'active' : ''}`}
                    type="date"
                    aria-label={t('admin.schedules.filter.date')}
                    value={date}
                    onChange={(e) => showDate(e.target.value)}
                  />
                  <IconButton label={t('admin.schedules.filter.nextDay')} onClick={() => showDate(addDays(date, 1))}>
                    <ChevronRight size={16} />
                  </IconButton>
                  <span className={mode === 'date' ? 'strong' : 'faint'}>{longLabels[isoWeekdayOf(date)]}</span>
                </div>
                <Select
                  label={t('admin.schedules.filter.zone')}
                  value={zoneFilter}
                  onChange={(e) => setZoneFilter(e.target.value)}
                  options={[{ value: '', label: t('admin.schedules.allZones') }, ...zones.map((z) => ({ value: z.id, label: z.name }))]}
                />
                <span className="faint">{t('admin.schedules.timezoneNote', { tz })}</span>
              </div>
              {shown.length === 0 ? (
                <div className="state state-empty state-compact">{entries.length === 0 ? t('admin.schedules.entriesEmpty') : t('admin.schedules.entriesNoMatch')}</div>
              ) : (
                <table className="table rules-table entries-table table-cards">
                  <thead>
                    <tr>
                      <th>{t('admin.schedules.col.time')}</th>
                      <th>{t('admin.schedules.col.days')}</th>
                      <th>{t('admin.schedules.field.name')}</th>
                      <th>{t('admin.schedules.col.changes')}</th>
                      <th>{t('admin.schedules.field.enabled')}</th>
                      <th />
                    </tr>
                  </thead>
                  <tbody>
                    {shown.map((e) => {
                      const info = midnightInfo(e.window.start, e.window.end);
                      const running = runningNow(e, at, tz);
                      return (
                        <tr key={`${e.kind}:${e.id}`} className={`${e.enabled ? '' : 'rule-disabled'} ${running ? 'entry-running' : ''}`}>
                          <td className="nowrap entry-time" data-label={t('admin.schedules.col.time')}>
                            <span className="strong">
                              {e.window.start}–{e.window.end}
                            </span>{' '}
                            {info === 'crosses' && <Badge>{t('admin.schedules.nextDay')}</Badge>}
                            {info === 'full_day' && <Badge>{t('admin.schedules.fullDay')}</Badge>}
                            {running && (
                              <div>
                                <Badge tone="success">{t('admin.schedules.nowBadge')}</Badge>
                              </div>
                            )}
                          </td>
                          <td className="nowrap entry-days" data-label={t('admin.schedules.col.days')}>
                            <div>{formatDays(e.window.days, (d) => labels[d] ?? '')}</div>
                            {hasPeriod(e.window) && <PeriodLine entry={e} today={now.date} lang={lang} zoneId={previewZone(e, zones.map((z) => z.id))} />}
                          </td>
                          <td className="entry-name" data-label={t('admin.schedules.field.name')}>
                            {e.editable ? (
                              <button type="button" className="link-btn strong" onClick={() => setEditing({ kind: 'entry', entry: e })}>
                                {e.name}
                              </button>
                            ) : (
                              <strong>{e.name}</strong>
                            )}
                          </td>
                          <td className="entry-changes" data-label={t('admin.schedules.col.changes')}>
                            {e.changes.map((c, i) => (
                              <ChangeSummary key={i} change={c} zones={zones} playlists={playlistsQ.data?.playlists} />
                            ))}
                          </td>
                          <td className="entry-enabled" data-label={t('admin.schedules.field.enabled')}>
                            {e.editable ? (
                              <Switch checked={e.enabled} busy={toggling === e.id} label={e.enabled ? t('admin.schedules.on') : t('admin.schedules.off')} onChange={() => void toggle.run(e)} />
                            ) : (
                              <span className="muted">{e.enabled ? t('admin.schedules.on') : t('admin.schedules.off')}</span>
                            )}
                          </td>
                          <td className="row-actions">
                            {e.editable ? (
                              <>
                                <IconButton label={t('common.action.edit')} onClick={() => setEditing({ kind: 'entry', entry: e })}>
                                  <Pencil size={16} />
                                </IconButton>
                                <IconButton label={t('editor.duplicate')} onClick={() => setEditing({ kind: 'entry', entry: null, copy: e })}>
                                  <Copy size={16} />
                                </IconButton>
                                <IconButton label={t('common.action.delete')} disabled={remove.busy} onClick={() => void remove.run(e)}>
                                  <Trash2 size={16} />
                                </IconButton>
                              </>
                            ) : (
                              <Badge>{t('admin.readOnly.badge')}</Badge>
                            )}
                          </td>
                        </tr>
                      );
                    })}
                  </tbody>
                </table>
              )}
            </section>

            <section className="card schedule-section">
              <div className="schedule-section-head">
                <div>
                  <h2>{t('admin.schedules.defaultsTitle')}</h2>
                  <div className="muted">{t('admin.schedules.defaultsHint')}</div>
                </div>
              </div>
              <table className="table rules-table table-cards">
                <thead>
                  <tr>
                    <th>{t('admin.schedules.filter.zone')}</th>
                    <th>{t('admin.schedules.field.name')}</th>
                    <th>{t('admin.schedules.col.changes')}</th>
                    <th />
                  </tr>
                </thead>
                <tbody>
                  {shownZones.map((z) => {
                    const rule = defaults.find((r) => r.zoneId === z.id);
                    const canEdit = rights.canEditZone(z.id);
                    return (
                      <tr key={z.id} id={`zone-${z.id}`}>
                        <td className="strong">{z.name}</td>
                        <td data-label={t('admin.schedules.field.name')}>{rule ? rule.name : <span className="muted">{t('admin.schedules.noDefault')}</span>}</td>
                        <td data-label={rule ? t('admin.schedules.col.changes') : undefined}>
                          {rule && (
                            <ChangeSummary
                              change={{ zoneIds: [z.id], playlistId: rule.playlistId, groupPlaylists: rule.groupPlaylists, prices: rule.prices, ticker: rule.ticker, images: rule.images }}
                              zones={zones}
                              playlists={playlistsQ.data?.playlists}
                            />
                          )}
                        </td>
                        <td className="row-actions">
                          {canEdit ? (
                            rule ? (
                              <IconButton label={t('common.action.edit')} disabled={!dialogReady} onClick={() => setEditing({ kind: 'default', rule, zoneId: z.id })}>
                                <Pencil size={16} />
                              </IconButton>
                            ) : (
                              <Button disabled={!dialogReady} onClick={() => setEditing({ kind: 'default', rule: null, zoneId: z.id })}>
                                {t('admin.schedules.addDefault')}
                              </Button>
                            )
                          ) : (
                            <Badge>{t('admin.readOnly.badge')}</Badge>
                          )}
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </section>

            <details className="card priority-card">
              <summary>{t('admin.schedules.priority.title')}</summary>
              <ol className="steps">
                <li>{t('admin.schedules.priority.closed')}</li>
                <li>{t('admin.schedules.priority.zone')}</li>
                <li>{t('admin.schedules.priority.global')}</li>
                <li>{t('admin.schedules.priority.default')}</li>
                <li>{t('admin.schedules.priority.none')}</li>
              </ol>
              <p className="muted">{t('admin.schedules.priority.perItem')}</p>
              <p className="muted">{t('admin.schedules.priority.prices')}</p>
            </details>
          </>
        )}
      </DataState>
      {editing?.kind === 'entry' && dialogReady && (
        <EventDialog
          entry={editing.entry}
          copy={editing.copy}
          zoneId={editing.zoneId}
          data={data}
          onClose={close}
          onSaved={() => {
            setEditing(null);
            entriesQ.reload();
          }}
        />
      )}
      {editing?.kind === 'default' && dialogReady && (
        <RuleDialog
          rule={editing.rule}
          zoneId={editing.zoneId}
          data={data}
          onClose={close}
          onSaved={() => {
            setEditing(null);
            entriesQ.reload();
          }}
        />
      )}
    </div>
  );
}
