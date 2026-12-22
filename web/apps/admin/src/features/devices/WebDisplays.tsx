// Web Displays management section inside the Devices page.
// Handles direct-link creation, live status (with multi-tab connection count),
// edit (zone, group, position, scale mode, rotation, blackout), remote reload,
// token rotation, and deletion.
import { useState } from 'react';
import { Copy, ExternalLink, Globe, Moon, Pencil, Plus, RefreshCw, RotateCcw, Sun, Trash2 } from 'lucide-react';
import type { ScaleMode } from '@opensignage/contracts';
import { del, patch, post } from '../../lib/api';
import { useAction, useQuery, useT } from '../../lib/hooks';
import { useEvents } from '../../lib/events';
import { useConfirm, useToast } from '../../components/feedback';
import { Badge, Button, Checkbox, Dialog, ErrorText, IconButton, Select, TextInput } from '../../components/ui';
import { formatDate } from '../media/model';
import { useRights } from '../../lib/rights';
import { MAX_PLACE } from '../zones/ZoneScreens';

export interface WebDisplay {
  id: string;
  kind: 'web_display';
  name: string;
  zoneId: string | null;
  zoneName: string;
  groupId: string | null;
  groupName: string;
  position: number;
  scaleMode: ScaleMode;
  rotation: 0 | 90 | 180 | 270;
  blackout: boolean;
  online: boolean;
  connections: number;
  lastSeenAt: string | null;
  createdAt: string;
  updatedAt: string;
}

interface ZoneOption {
  id: string;
  name: string;
  groups?: { id: string; name: string }[];
}

export function isWebPairingClaim(res: unknown): res is { kind: 'web_display'; webDisplay: WebDisplay } {
  return !!res && typeof res === 'object' && (res as { kind?: string }).kind === 'web_display';
}

export function connectionLabel(online: boolean, connections: number, labels: { online: string; onlineCount: string; offline: string }): string {
  if (!online) return labels.offline;
  return connections > 1 ? labels.onlineCount.replace('{count}', String(connections)) : labels.online;
}

export function rotationLabel(rotation: number): string {
  return rotation === 0 ? '0°' : `${rotation}°`;
}

export function copyText(text: string): Promise<void> {
  if (navigator.clipboard?.writeText) return navigator.clipboard.writeText(text);
  return Promise.reject(new Error('Clipboard unavailable'));
}

function TokenRevealDialog({
  title,
  url,
  note,
  onClose,
}: {
  title: string;
  url: string;
  note: string;
  onClose: () => void;
}) {
  const t = useT();
  const toast = useToast();
  const handleCopy = async (): Promise<void> => {
    try {
      await copyText(url);
      toast(t('devices.web.copied'));
    } catch {
      toast(t('devices.web.copyFailed'));
    }
  };
  return (
    <Dialog
      title={title}
      onClose={onClose}
      footer={
        <>
          <a href={url} target="_blank" rel="noreferrer" className="btn btn-secondary">
            <ExternalLink size={16} />
            {t('devices.web.open')}
          </a>
          <Button variant="primary" icon={<Copy size={16} />} onClick={() => void handleCopy()}>
            {t('devices.web.copyLink')}
          </Button>
          <Button onClick={onClose}>{t('common.action.close')}</Button>
        </>
      }
    >
      <div className="form">
        <p className="muted">{note}</p>
        <TextInput label={t('devices.web.urlLabel')} value={url} readOnly onFocus={(e) => e.currentTarget.select()} />
      </div>
    </Dialog>
  );
}

function CreateWebDisplayDialog({
  zones,
  onClose,
  onCreated,
}: {
  zones: ZoneOption[];
  onClose: () => void;
  onCreated: (url: string, name: string) => void;
}) {
  const t = useT();
  const [name, setName] = useState('');
  const [zoneId, setZoneId] = useState('');
  const [scaleMode, setScaleMode] = useState<ScaleMode>('contain');
  const [rotation, setRotation] = useState<0 | 90 | 180 | 270>(0);
  const save = useAction(async () => {
    const res = await post<{ webDisplay: WebDisplay; token: string; url: string }>('/api/v1/web-displays', {
      name: name.trim(),
      ...(zoneId ? { zoneId } : {}),
      scaleMode,
      rotation,
    });
    onCreated(res.url, res.webDisplay.name);
  });
  return (
    <Dialog
      title={t('devices.web.createTitle')}
      onClose={onClose}
      footer={
        <>
          <Button onClick={onClose}>{t('common.action.cancel')}</Button>
          <Button variant="primary" busy={save.busy} disabled={!name.trim()} onClick={() => void save.run()}>
            {t('devices.web.createLink')}
          </Button>
        </>
      }
    >
      <div className="form">
        <p className="muted">{t('devices.web.createHint')}</p>
        <TextInput label={t('fields.name')} value={name} autoFocus maxLength={100} placeholder={t('devices.web.namePlaceholder')} onChange={(e) => setName(e.target.value)} />
        <Select
          label={t('devices.zone')}
          value={zoneId}
          onChange={(e) => setZoneId(e.target.value)}
          options={[
            { value: '', label: t('devices.web.noZoneYet') },
            ...zones.map((z) => ({ value: z.id, label: z.name })),
          ]}
        />
        <Select
          label={t('admin.defaults.scaleMode')}
          value={scaleMode}
          onChange={(e) => setScaleMode(e.target.value as ScaleMode)}
          options={['contain', 'cover', 'none'].map((v) => ({ value: v, label: t(`admin.scale.${v}`) }))}
        />
        <Select
          label={t('devices.rotation')}
          value={String(rotation)}
          onChange={(e) => setRotation(Number(e.target.value) as 0 | 90 | 180 | 270)}
          options={[0, 90, 180, 270].map((v) => ({ value: String(v), label: t(`devices.web.rotation.${v}`) }))}
        />
        <ErrorText error={save.error} />
      </div>
    </Dialog>
  );
}

function EditWebDisplayDialog({
  display,
  zones,
  onClose,
  onSaved,
}: {
  display: WebDisplay;
  zones: ZoneOption[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const t = useT();
  const toast = useToast();
  const canGlobal = useRights().canManageGlobal;
  const [name, setName] = useState(display.name);
  const [zoneId, setZoneId] = useState(display.zoneId ?? '');
  const [groupId, setGroupId] = useState(display.groupId ?? '');
  const [position, setPosition] = useState(String(display.position || 1));
  const [scaleMode, setScaleMode] = useState<ScaleMode>(display.scaleMode);
  const [rotation, setRotation] = useState<0 | 90 | 180 | 270>(display.rotation);
  const [blackout, setBlackout] = useState(display.blackout);
  const groups = zones.find((z) => z.id === zoneId)?.groups ?? [];

  const save = useAction(async () => {
    const posNum = Math.max(1, Math.min(MAX_PLACE, Number(position) || 1));
    await patch(`/api/v1/web-displays/${encodeURIComponent(display.id)}`, {
      name: name.trim(),
      ...(canGlobal ? { zoneId } : {}),
      groupId: zoneId ? groupId : '',
      position: posNum,
      scaleMode,
      rotation,
      blackout,
    });
    toast(t('devices.web.updated'));
    onSaved();
  });

  return (
    <Dialog
      title={t('devices.web.editTitle', { name: display.name })}
      onClose={onClose}
      footer={
        <>
          <Button onClick={onClose}>{t('common.action.cancel')}</Button>
          <Button variant="primary" busy={save.busy} disabled={!name.trim()} onClick={() => void save.run()}>
            {t('common.action.save')}
          </Button>
        </>
      }
    >
      <div className="form">
        <TextInput label={t('fields.name')} value={name} maxLength={100} onChange={(e) => setName(e.target.value)} />
        <Select
          label={t('devices.zone')}
          value={zoneId}
          disabled={!canGlobal}
          onChange={(e) => {
            setZoneId(e.target.value);
            setGroupId('');
          }}
          options={[
            { value: '', label: t('devices.noZone') },
            ...zones.map((z) => ({ value: z.id, label: z.name })),
          ]}
        />
        {zoneId && groups.length > 0 && (
          <Select
            label={t('devices.group')}
            value={groupId}
            onChange={(e) => setGroupId(e.target.value)}
            options={[
              { value: '', label: t('devices.noGroup') },
              ...groups.map((g) => ({ value: g.id, label: g.name })),
            ]}
          />
        )}
        {zoneId && (
          <TextInput label={t('devices.place')} type="number" min={1} max={MAX_PLACE} value={position} onChange={(e) => setPosition(e.target.value)} />
        )}
        <Select
          label={t('admin.defaults.scaleMode')}
          value={scaleMode}
          onChange={(e) => setScaleMode(e.target.value as ScaleMode)}
          options={['contain', 'cover', 'none'].map((v) => ({ value: v, label: t(`admin.scale.${v}`) }))}
        />
        <Select
          label={t('devices.rotation')}
          value={String(rotation)}
          onChange={(e) => setRotation(Number(e.target.value) as 0 | 90 | 180 | 270)}
          options={[0, 90, 180, 270].map((v) => ({ value: String(v), label: t(`devices.web.rotation.${v}`) }))}
        />
        <Checkbox label={t('devices.web.blackoutScreen')} checked={blackout} onChange={(checked) => setBlackout(checked)} />
        <ErrorText error={save.error} />
      </div>
    </Dialog>
  );
}

export function WebDisplaysSection({ zones }: { zones: ZoneOption[] }) {
  const t = useT();
  const toast = useToast();
  const confirm = useConfirm();
  const manage = useRights().canManageGlobal;
  const list = useQuery<{ webDisplays: WebDisplay[] }>('/api/v1/web-displays');
  const [creating, setCreating] = useState(false);
  const [editing, setEditing] = useState<WebDisplay | null>(null);
  const [reveal, setReveal] = useState<{ title: string; url: string; note: string } | null>(null);

  useEvents(['devices', 'zones'], () => list.reload());

  const reloadRemote = useAction(async (d: WebDisplay) => {
    await post(`/api/v1/web-displays/${encodeURIComponent(d.id)}/reload`, {});
    toast(t('devices.web.reloadSent', { name: d.name }));
  });

  const toggleBlackout = useAction(async (d: WebDisplay) => {
    await patch(`/api/v1/web-displays/${encodeURIComponent(d.id)}`, { blackout: !d.blackout });
    toast(d.blackout ? t('devices.web.restored', { name: d.name }) : t('devices.web.blackedOut', { name: d.name }));
    list.reload();
  });

  const rotate = useAction(async (d: WebDisplay) => {
    const ok = await confirm({
      title: t('devices.web.rotateTitle'),
      message: t('devices.web.rotateConfirm', { name: d.name }),
      confirmLabel: t('devices.web.rotateLink'),
      danger: true,
    });
    if (!ok) return;
    const res = await post<{ webDisplay: WebDisplay; url: string }>(`/api/v1/web-displays/${encodeURIComponent(d.id)}/rotate-token`, {});
    list.reload();
    setReveal({
      title: t('devices.web.urlRotatedTitle', { name: d.name }),
      url: res.url,
      note: t('devices.web.urlRotatedNote'),
    });
  });

  const remove = useAction(async (d: WebDisplay) => {
    const ok = await confirm({
      title: t('devices.web.deleteTitle'),
      message: t('devices.web.deleteConfirm', { name: d.name }),
      confirmLabel: t('common.action.delete'),
      danger: true,
    });
    if (!ok) return;
    await del(`/api/v1/web-displays/${encodeURIComponent(d.id)}`);
    toast(t('devices.web.deleted', { name: d.name }));
    list.reload();
  });

  const rows = list.data?.webDisplays ?? [];

  return (
    <div className="card web-displays-card">
      <div className="wd-header">
        <div>
          <h2>
            <Globe size={18} style={{ verticalAlign: 'text-bottom', marginRight: 6 }} />
            {t('devices.web.title')}
          </h2>
          <p className="muted" style={{ margin: '4px 0 0' }}>
            {t('devices.web.subtitle')}
          </p>
        </div>
        {manage && (
          <Button variant="secondary" icon={<Plus size={16} />} onClick={() => setCreating(true)}>
            {t('devices.web.createLink')}
          </Button>
        )}
      </div>

      {rows.length === 0 ? (
        <p className="faint" style={{ margin: '12px 0 0' }}>
          {t('devices.web.empty', { url: `${location.origin}/display` })}
        </p>
      ) : (
        <table className="table table-cards" style={{ marginTop: 12 }}>
          <thead>
            <tr>
              <th>{t('fields.name')}</th>
              <th>{t('devices.zone')}</th>
              <th>{t('devices.state')}</th>
              <th>{t('devices.web.layout')}</th>
              <th>{t('devices.lastSeen')}</th>
              <th />
            </tr>
          </thead>
          <tbody>
            {rows.map((d) => (
              <tr key={d.id}>
                <td>
                  <b>{d.name}</b> <Badge>{t('devices.web.badge')}</Badge>
                  {d.blackout && (
                    <>
                      {' '}
                      <Badge tone="warning">{t('devices.web.blackout')}</Badge>
                    </>
                  )}
                </td>
                <td className={d.zoneName ? '' : 'faint'}>
                  {d.zoneName || t('devices.noZone')}
                  {d.groupName ? ` / ${d.groupName}` : ''}
                  {d.zoneName && d.position > 1 ? ` #${d.position}` : ''}
                </td>
                <td>
                  <Badge tone={d.online ? 'success' : 'neutral'}>
                    {d.online
                      ? d.connections > 1
                        ? t('devices.web.onlineCount', { count: d.connections })
                        : t('devices.web.online')
                      : t('devices.web.offline')}
                  </Badge>
                </td>
                <td className="faint">
                  {t(`admin.scale.${d.scaleMode}`)} · {rotationLabel(d.rotation)}
                </td>
                <td className="faint">{d.lastSeenAt ? formatDate(d.lastSeenAt) : '—'}</td>
                <td className="row-actions">
                  <IconButton label={t('devices.web.reloadScreen')} disabled={!d.online} onClick={() => void reloadRemote.run(d)}>
                    <RefreshCw size={16} />
                  </IconButton>
                  <IconButton label={d.blackout ? t('devices.web.restoreScreen') : t('devices.web.blackoutScreen')} onClick={() => void toggleBlackout.run(d)}>
                    {d.blackout ? <Sun size={16} /> : <Moon size={16} />}
                  </IconButton>
                  <IconButton label={t('common.action.edit')} onClick={() => setEditing(d)}>
                    <Pencil size={16} />
                  </IconButton>
                  {manage && (
                    <>
                      <IconButton label={t('devices.web.rotateLink')} onClick={() => void rotate.run(d)}>
                        <RotateCcw size={16} />
                      </IconButton>
                      <IconButton label={t('common.action.delete')} onClick={() => void remove.run(d)}>
                        <Trash2 size={16} />
                      </IconButton>
                    </>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}

      {creating && (
        <CreateWebDisplayDialog
          zones={zones}
          onClose={() => setCreating(false)}
          onCreated={(url, name) => {
            setCreating(false);
            list.reload();
            setReveal({
              title: t('devices.web.urlReadyTitle', { name }),
              url,
              note: t('devices.web.urlReadyNote'),
            });
          }}
        />
      )}

      {editing && (
        <EditWebDisplayDialog
          display={editing}
          zones={zones}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            list.reload();
          }}
        />
      )}

      {reveal && <TokenRevealDialog title={reveal.title} url={reveal.url} note={reveal.note} onClose={() => setReveal(null)} />}
    </div>
  );
}
