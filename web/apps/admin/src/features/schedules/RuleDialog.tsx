// Editor of the default rule of a zone (no time window: it runs whenever no time window of the
// zone changes the playlist): name and what it sets – playlist, display group playlists,
// prices, images, ticker.
import { useState } from 'react';
import type { Rule } from '@opensignage/contracts';
import { getLanguage } from '@opensignage/i18n';
import { patch, post } from '../../lib/api';
import { useAction, useQuery, useT } from '../../lib/hooks';
import { useSession } from '../../lib/session';
import { useToast } from '../../components/feedback';
import { Button, Dialog, ErrorText, TextInput } from '../../components/ui';
import { ChangeFields, changeDraft, changeResult, type ScheduleData, type SlotInfo } from './ChangeFields';

export function RuleDialog({ rule, zoneId, data, onClose, onSaved }: { rule: Rule | null; zoneId: string; data: ScheduleData; onClose: () => void; onSaved: () => void }) {
  const t = useT();
  const toast = useToast();
  const { server } = useSession();
  const lang = getLanguage();
  const slotsQ = useQuery<{ slots: SlotInfo[] }>('/api/v1/schedules/slots');
  const zone = rule?.zoneId ?? zoneId;
  const zoneName = data.zones.find((z) => z.id === zone)?.name ?? '';
  const [name, setName] = useState(rule?.name ?? t('admin.schedules.scope.default'));
  const [draft, setDraft] = useState(() => changeDraft({ ...rule, zoneIds: [zone] }, data.categories, lang));
  const { change, problems: changeProblems } = changeResult(draft, data, server?.currency ?? 'EUR', t);
  const problems = [...(name.trim() ? [] : [t('admin.schedules.problem.name')]), ...changeProblems];

  const save = useAction(async () => {
    const body = {
      name: name.trim(),
      scope: 'default',
      zoneId: zone,
      window: null,
      playlistId: change.playlistId ?? null,
      groupPlaylists: change.groupPlaylists ?? [],
      prices: change.prices,
      ticker: change.ticker ?? null,
      images: change.images ?? [],
      enabled: true,
    };
    if (rule) await patch(`/api/v1/schedules/${rule.id}`, { ...body, revision: rule.revision });
    else await post('/api/v1/schedules', body);
    toast(t('admin.saved'));
    onSaved();
  });

  return (
    <Dialog
      title={t('admin.schedules.defaultTitle', { zone: zoneName })}
      onClose={onClose}
      wide
      footer={
        <>
          <Button onClick={onClose}>{t('common.action.cancel')}</Button>
          <Button variant="primary" type="submit" form="rule-form" busy={save.busy} disabled={problems.length > 0}>
            {t('common.action.save')}
          </Button>
        </>
      }
    >
      <form
        id="rule-form"
        className="event-form"
        onSubmit={(e) => {
          e.preventDefault();
          if (problems.length === 0) void save.run();
        }}
      >
        <div className="form event-head">
          <p className="muted">{t('admin.schedules.scopeHint.default')}</p>
          <TextInput label={t('admin.schedules.field.name')} value={name} maxLength={200} onChange={(e) => setName(e.target.value)} />
        </div>
        <ChangeFields value={draft} onChange={setDraft} data={data} slots={slotsQ.data?.slots} serverCurrency={server?.currency ?? 'EUR'} />
        <div className="rule-form-foot">
          {problems.length > 0 && (
            <ul className="rule-problems">
              {problems.map((p) => (
                <li key={p}>{p}</li>
              ))}
            </ul>
          )}
          <ErrorText error={save.error} />
        </div>
      </form>
    </Dialog>
  );
}
