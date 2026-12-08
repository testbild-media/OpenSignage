// Editor for a time schedule rule: scope, zone, weekly window (with a clear explanation of
// windows over midnight) and the list of things it changes: the playlist of
// all screens, the playlist of single display groups, price overrides (of products or whole
// categories), showing a ticker over
// the zone's screens (with a preview in its template) or hiding it; enabled.
import { useMemo, useRef, useState } from 'react';
import { Plus, Trash2 } from 'lucide-react';
import { MAX_SLOT_LENGTH, NO_GROUP_ID, slotName, type GroupPlaylist, type ImageOverride, type PriceOverride, type Rule, type TickerTemplate } from '@opensignage/contracts';
import { formatMoney, getLanguage } from '@opensignage/i18n';
import { patch, post } from '../../lib/api';
import { useAction, useQuery, useT } from '../../lib/hooks';
import { useSession } from '../../lib/session';
import { useToast } from '../../components/feedback';
import { Button, Checkbox, Dialog, ErrorText, Field, IconButton, Select, TextInput } from '../../components/ui';
import { Segmented } from '../../components/controls';
import { currencyDigits, decimalSeparator, formatMoneyInput, parseMoney } from '../products/money';
import { categoryPath, type Category, type Product } from '../products/types';
import { playlistOptions, type PlaylistSummary, type TickerTemplateRecord, type Zone } from '../zones/types';
import { TickerPreview } from '../zones/TickerPreview';
import { MediaPickerButton } from '../presentations/editor/pickers';
import { catalogOrder, moneyRange, productsIn, sortPrices, targetOf } from './prices';
import { WindowFields, draftWindow, windowDraft, windowProblems } from './WindowFields';
import { followingWindow } from './windows';

type Scope = Rule['scope'];
type TickerMode = 'keep' | 'show' | 'hide';

interface PriceRow {
  key: number;
  /** "p:<product id>" or "c:<category id>". */
  target: string;
  price: string;
}

/** An image the rule swaps into a placeholder (while it is edited). */
interface ImageRow {
  key: number;
  slot: string;
  assetId: string;
}

/** A placeholder name and the presentations that have it (GET /api/v1/schedules/slots). */
interface SlotInfo {
  name: string;
  presentations: { id: string; name: string }[];
}
export interface RuleDialogData {
  /** Zones the user may write rules for. */
  zones: Zone[];
  /** Global rules (admins and operators of all zones). */
  globalAllowed: boolean;
  playlists: PlaylistSummary[] | undefined;
  products: Product[];
  archivedProducts: Product[];
  categories: Category[];
  tickerTemplates: TickerTemplateRecord[];
  defaultTicker: TickerTemplate | undefined;
}

/**
 * One group per category (in the order of the catalog): the whole category (with its
 * subcategories), then its products.
 */
function PriceTargetSelect({ value, products, categories, used, onChange, label, missingLabel }: { value: string; products: Product[]; categories: Category[]; used: Set<string>; onChange: (target: string) => void; label: string; missingLabel?: string }) {
  const t = useT();
  const groups = useMemo(() => {
    return catalogOrder(categories)
      .map((c) => {
        const path = categoryPath(categories, c.id);
        return {
          id: c.id,
          label: path,
          whole: t('admin.schedules.prices.whole', { name: path }),
          hasProducts: productsIn(c.id, products, categories).length > 0,
          items: products.filter((p) => p.categoryId === c.id),
        };
      })
      .filter((g) => g.hasProducts);
  }, [products, categories, t]);
  return (
    <select className="input" aria-label={label} value={value} onChange={(e) => onChange(e.target.value)}>
      {missingLabel && <option value={value}>{missingLabel}</option>}
      {groups.map((g) => (
        <optgroup key={g.id} label={g.label}>
          <option value={`c:${g.id}`} disabled={`c:${g.id}` !== value && used.has(`c:${g.id}`)}>
            {g.whole}
          </option>
          {g.items.map((p) => (
            <option key={p.id} value={`p:${p.id}`} disabled={`p:${p.id}` !== value && used.has(`p:${p.id}`)}>
              {p.name}
            </option>
          ))}
        </optgroup>
      ))}
    </select>
  );
}

export function RuleDialog({
  rule,
  preset,
  copy,
  data,
  onClose,
  onSaved,
}: {
  rule: Rule | null;
  preset?: { scope: Scope; zoneId?: string };
  /** A new rule as a copy of this one, its window right after the original's. */
  copy?: Rule;
  data: RuleDialogData;
  onClose: () => void;
  onSaved: () => void;
}) {
  const t = useT();
  const toast = useToast();
  const { server } = useSession();
  const lang = getLanguage();
  const sep = decimalSeparator(lang);
  // Category prices apply to the products in the server's currency.
  const serverCurrency = server?.currency ?? 'EUR';
  const productById = useMemo(() => new Map([...data.archivedProducts, ...data.products].map((p) => [p.id, p])), [data.products, data.archivedProducts]);
  const nextKey = useRef(1);

  // A copy starts with everything of the original, its window right after the original's.
  const src = rule ?? copy ?? null;
  const [name, setName] = useState(copy ? t('admin.schedules.copyName', { name: copy.name }) : (rule?.name ?? ''));
  const [scope, setScope] = useState<Scope>(src?.scope ?? preset?.scope ?? 'zone');
  const [zoneId, setZoneId] = useState(src?.zoneId ?? preset?.zoneId ?? data.zones[0]?.id ?? '');
  const [win, setWin] = useState(() => windowDraft(copy?.window ? followingWindow(copy.window) : rule?.window, '17:00', '19:00'));
  const [playlistId, setPlaylistId] = useState(src?.playlistId ?? '');
  const [enabled, setEnabled] = useState(src?.enabled ?? true);
  const [tickerMode, setTickerMode] = useState<TickerMode>(src?.ticker ? (src.ticker.hide ? 'hide' : 'show') : 'keep');
  const tickerOn = tickerMode === 'show';
  const [groupPls, setGroupPls] = useState<Record<string, string>>(() => Object.fromEntries((src?.groupPlaylists ?? []).map((g) => [g.groupId, g.playlistId])));
  const [tickerText, setTickerText] = useState(src?.ticker?.text ?? '');
  const [tickerTemplateId, setTickerTemplateId] = useState(src?.ticker?.templateId ?? '');
  const [images, setImages] = useState<ImageRow[]>(() => (src?.images ?? []).map((im) => ({ key: nextKey.current++, slot: im.slot, assetId: im.assetId })));
  const slotsQ = useQuery<{ slots: SlotInfo[] }>('/api/v1/schedules/slots');
  const slotList = slotsQ.data?.slots ?? [];
  // Whole categories first (in the order of the catalog), then single products.
  const [prices, setPrices] = useState<PriceRow[]>(() =>
    sortPrices(src?.prices ?? [], data.categories).map((p) => ({ key: nextKey.current++, target: targetOf(p), price: formatMoneyInput(p.price.amount, currencyDigits(p.price.currency), sep) })),
  );

  const windowed = scope !== 'default';
  // Display groups of the zone plus the screens without group.
  const zoneGroups = scope === 'global' ? [] : (data.zones.find((z) => z.id === zoneId)?.groups ?? []);
  const groupTargets = zoneGroups.length ? [...zoneGroups.map((g) => ({ id: g.id, name: g.name })), { id: NO_GROUP_ID, name: t('admin.zones.groups.ungrouped') }] : [];
  const groupPlaylists: GroupPlaylist[] = groupTargets.filter((g) => groupPls[g.id]).map((g) => ({ groupId: g.id, playlistId: groupPls[g.id]! }));
  const used = new Set(prices.map((p) => p.target));
  const parsed = prices.map((row) => {
    const id = row.target.slice(2);
    const isCategory = row.target.startsWith('c:');
    const category = isCategory ? data.categories.find((c) => c.id === id) : undefined;
    const prod = isCategory ? undefined : productById.get(id);
    const currency = isCategory ? serverCurrency : (prod?.price.currency ?? serverCurrency);
    const inCategory = category ? productsIn(category.id, data.products, data.categories) : [];
    // The products a category price applies to (those in another currency keep their price).
    const covered = inCategory.filter((p) => p.price.currency === currency);
    // Not offered in the list (archived product, category without products): own option.
    const missing = isCategory ? (category ? (inCategory.length > 0 ? undefined : categoryPath(data.categories, id)) : '?') : prod && !prod.archived ? undefined : t('admin.schedules.prices.archived', { name: prod?.name ?? '?' });
    const amount = row.price.trim() ? parseMoney(row.price, currencyDigits(currency)) : null;
    return { row, id, category, prod, covered, missing, currency, amount };
  });
  const pricesOk = parsed.every((p) => p.amount !== null && !!p.id);
  const hasCategoryPrice = parsed.some((p) => p.row.target.startsWith('c:'));
  const problems: string[] = [];
  if (!name.trim()) problems.push(t('admin.schedules.problem.name'));
  if (scope !== 'global' && !zoneId) problems.push(t('admin.schedules.problem.zone'));
  if (windowed) problems.push(...windowProblems(win).map((k) => t(k)));
  if (!playlistId && groupPlaylists.length === 0 && prices.length === 0 && tickerMode === 'keep' && images.length === 0) problems.push(t('admin.schedules.problem.content'));
  const imageSlots = images.map((r) => slotName(r.slot));
  if (images.some((r, i) => !imageSlots[i] || !r.assetId || imageSlots.indexOf(imageSlots[i]!) !== i)) problems.push(t('admin.schedules.problem.images'));
  if (tickerOn && !tickerText.trim()) problems.push(t('admin.schedules.problem.tickerText'));
  if (!pricesOk) problems.push(t('admin.schedules.problem.prices'));

  const save = useAction(async () => {
    const body = {
      name: name.trim(),
      scope,
      zoneId: scope === 'global' ? null : zoneId,
      window: windowed ? draftWindow(win) : null,
      playlistId: playlistId || null,
      groupPlaylists,
      prices: parsed.map((p): PriceOverride => ({ ...(p.row.target.startsWith('c:') ? { categoryId: p.id } : { productId: p.id }), price: { amount: p.amount ?? 0, currency: p.currency } })),
      ticker: tickerMode === 'show' ? { text: tickerText.trim(), templateId: tickerTemplateId } : tickerMode === 'hide' ? { hide: true, text: '' } : null,
      images: images.map((r): ImageOverride => ({ slot: slotName(r.slot), assetId: r.assetId })),
      enabled,
    };
    if (rule) await patch(`/api/v1/schedules/${rule.id}`, { ...body, revision: rule.revision });
    else await post('/api/v1/schedules', body);
    toast(t('admin.saved'));
    onSaved();
  });

  // The style the screens will use: the rule's template, else the zone's, else the default.
  const zoneTemplateId = scope === 'global' ? '' : (data.zones.find((z) => z.id === zoneId)?.tickerTemplateId ?? '');
  const previewTemplate =
    data.tickerTemplates.find((x) => x.id === (tickerTemplateId || zoneTemplateId))?.template ?? data.defaultTicker;

  const addPrice = (): void => {
    const first = data.products.find((p) => !used.has(`p:${p.id}`));
    if (!first) return;
    setPrices((ps) => [...ps, { key: nextKey.current++, target: `p:${first.id}`, price: formatMoneyInput(first.price.amount, currencyDigits(first.price.currency), sep) }]);
  };
  const addImage = (): void => {
    const free = slotList.find((s) => !imageSlots.includes(s.name));
    setImages((rows) => [...rows, { key: nextKey.current++, slot: free?.name ?? '', assetId: '' }]);
  };
  const setImage = (key: number, patch: Partial<ImageRow>): void => setImages((rows) => rows.map((r) => (r.key === key ? { ...r, ...patch } : r)));
  // Categories that contain products, in the order of the catalog.
  const priceCategories = catalogOrder(data.categories).filter((c) => productsIn(c.id, data.products, data.categories).length > 0);
  const addCategoryPrice = (): void => {
    const first = priceCategories.find((c) => !used.has(`c:${c.id}`));
    if (!first) return;
    setPrices((ps) => [...ps, { key: nextKey.current++, target: `c:${first.id}`, price: '' }]);
  };

  return (
    <Dialog
      title={rule ? t('admin.schedules.edit') : t('admin.schedules.add')}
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
        className="rule-form"
        onSubmit={(e) => {
          e.preventDefault();
          if (problems.length === 0) void save.run();
        }}
      >
        <div className="form">
          {copy && <div className="midnight-hint">{t('admin.schedules.copyHint', { name: copy.name })}</div>}
          <TextInput label={t('admin.schedules.field.name')} value={name} maxLength={200} placeholder={t('admin.schedules.namePlaceholder')} onChange={(e) => setName(e.target.value)} />
          <Field label={t('admin.schedules.field.scope')} hint={t(`admin.schedules.scopeHint.${scope}`)}>
            <div>
              <Segmented
                value={scope}
                label={t('admin.schedules.field.scope')}
                onChange={setScope}
                options={(['zone', 'global', 'default'] as Scope[]).filter((s) => s !== 'global' || data.globalAllowed || scope === 'global').map((s) => ({ value: s, label: t(`admin.schedules.scope.${s}`) }))}
              />
            </div>
          </Field>
          {scope !== 'global' && (
            <Select
              label={t('admin.schedules.field.zone')}
              value={zoneId}
              onChange={(e) => setZoneId(e.target.value)}
              options={[...(zoneId ? [] : [{ value: '', label: '—' }]), ...data.zones.map((z) => ({ value: z.id, label: z.name }))]}
            />
          )}
          {windowed && <WindowFields value={win} onChange={setWin} />}
          <Select
            label={groupTargets.length ? t('admin.schedules.field.playlistAll') : t('admin.schedules.field.playlist')}
            value={playlistId}
            hint={playlistId ? t('admin.schedules.playlistHint') : t('admin.schedules.pricesOnlyHint')}
            onChange={(e) => setPlaylistId(e.target.value)}
            options={playlistOptions(data.playlists, playlistId, t('admin.schedules.pricesOnlyOption'), (n) => t('admin.zones.notPublished', { name: n }))}
          />
          {groupTargets.length > 0 && (
            <Field label={t('admin.schedules.groups.title')} hint={t('admin.schedules.groups.hint')}>
              <div className="rule-groups">
                {groupTargets.map((g) => (
                  <label key={g.id} className="rule-group-row">
                    <span>{g.name}</span>
                    <select className="input" value={groupPls[g.id] ?? ''} onChange={(e) => setGroupPls((m) => ({ ...m, [g.id]: e.target.value }))}>
                      {playlistOptions(data.playlists, groupPls[g.id], t('admin.schedules.groups.keep'), (n) => t('admin.zones.notPublished', { name: n })).map((o) => (
                        <option key={o.value} value={o.value}>
                          {o.label}
                        </option>
                      ))}
                    </select>
                  </label>
                ))}
              </div>
            </Field>
          )}
          <Checkbox label={t('admin.schedules.field.enabled')} checked={enabled} onChange={setEnabled} />
        </div>
        <div className="form rule-prices">
          <div className="rule-prices-head">
            <h3>{t('admin.schedules.prices.title')}</h3>
            <div className="rule-prices-add">
              <Button icon={<Plus size={16} />} disabled={priceCategories.every((c) => used.has(`c:${c.id}`))} onClick={addCategoryPrice}>
                {t('admin.schedules.prices.addCategory')}
              </Button>
              <Button icon={<Plus size={16} />} disabled={data.products.every((p) => used.has(`p:${p.id}`))} onClick={addPrice}>
                {t('admin.schedules.prices.add')}
              </Button>
            </div>
          </div>
          <p className="faint">{t('admin.schedules.prices.hint')}</p>
          {hasCategoryPrice && <p className="faint">{t('admin.schedules.prices.categoryHint')}</p>}
          {prices.length === 0 ? (
            <div className="state state-empty state-compact">{t('admin.schedules.prices.empty')}</div>
          ) : (
            <table className="table price-table">
              <thead>
                <tr>
                  <th>{t('admin.schedules.prices.target')}</th>
                  <th>{t('admin.schedules.prices.price')}</th>
                  <th />
                </tr>
              </thead>
              <tbody>
                {parsed.map(({ row, category, prod, covered, missing, currency, amount }) => (
                  <tr key={row.key}>
                    <td>
                      <PriceTargetSelect
                        value={row.target}
                        products={data.products}
                        categories={data.categories}
                        used={used}
                        label={t('admin.schedules.prices.target')}
                        missingLabel={missing}
                        onChange={(target) => setPrices((ps) => ps.map((p) => (p.key === row.key ? { ...p, target } : p)))}
                      />
                      <div className="price-base faint">
                        {category
                          ? [t('admin.products.count', { count: covered.length }), moneyRange(covered, lang)].filter(Boolean).join(' · ')
                          : prod
                            ? t('admin.schedules.prices.baseValue', { price: formatMoney(prod.price.amount, prod.price.currency, lang) })
                            : ''}
                      </div>
                    </td>
                    <td>
                      <div className="price-input">
                        <input
                          className={`input ${row.price.trim() && amount === null ? 'invalid' : ''}`}
                          inputMode="decimal"
                          aria-label={t('admin.schedules.prices.price')}
                          aria-invalid={amount === null}
                          value={row.price}
                          onChange={(e) => setPrices((ps) => ps.map((p) => (p.key === row.key ? { ...p, price: e.target.value } : p)))}
                        />
                        <span className="faint">{currency}</span>
                      </div>
                    </td>
                    <td className="row-actions">
                      <IconButton label={t('admin.schedules.prices.remove')} onClick={() => setPrices((ps) => ps.filter((p) => p.key !== row.key))}>
                        <Trash2 size={16} />
                      </IconButton>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
        </div>
        <div className="form rule-images">
          <div className="rule-prices-head">
            <h3>{t('admin.schedules.images.title')}</h3>
            <div className="rule-prices-add">
              <Button icon={<Plus size={16} />} onClick={addImage}>
                {t('admin.schedules.images.add')}
              </Button>
            </div>
          </div>
          <p className="faint">{t('admin.schedules.images.hint')}</p>
          {images.length === 0 ? (
            <div className="state state-empty state-compact">{t('admin.schedules.images.empty')}</div>
          ) : (
            <table className="table price-table">
              <thead>
                <tr>
                  <th>{t('admin.schedules.images.slot')}</th>
                  <th>{t('admin.schedules.images.image')}</th>
                  <th />
                </tr>
              </thead>
              <tbody>
                {images.map((row) => {
                  const name = slotName(row.slot);
                  const known = slotList.find((s) => s.name === name);
                  return (
                    <tr key={row.key}>
                      <td>
                        <input
                          className="input"
                          list="rule-slots"
                          maxLength={MAX_SLOT_LENGTH}
                          aria-label={t('admin.schedules.images.slot')}
                          placeholder={t('admin.schedules.images.slotPlaceholder')}
                          value={row.slot}
                          onChange={(e) => setImage(row.key, { slot: e.target.value })}
                        />
                        <div className="price-base faint">
                          {known ? t('admin.schedules.images.usedIn', { names: known.presentations.map((p) => p.name).join(', ') }) : name && slotsQ.data ? t('admin.schedules.images.unknownSlot') : ''}
                        </div>
                      </td>
                      <td>
                        <MediaPickerButton kind="image" value={row.assetId} onChange={(id) => setImage(row.key, { assetId: id })} />
                      </td>
                      <td className="row-actions">
                        <IconButton label={t('admin.schedules.prices.remove')} onClick={() => setImages((rows) => rows.filter((r) => r.key !== row.key))}>
                          <Trash2 size={16} />
                        </IconButton>
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          )}
          <datalist id="rule-slots">
            {slotList.map((s) => (
              <option key={s.name} value={s.name} />
            ))}
          </datalist>
        </div>
        <div className="form rule-ticker">
          <h3>{t('admin.schedules.ticker.title')}</h3>
          <p className="faint">{t('admin.schedules.ticker.hint')}</p>
          <div>
            <Segmented
              value={tickerMode}
              label={t('admin.schedules.ticker.title')}
              onChange={setTickerMode}
              options={(['keep', 'show', 'hide'] as TickerMode[]).map((m) => ({ value: m, label: t(`admin.schedules.ticker.mode.${m}`) }))}
            />
          </div>
          {tickerMode === 'hide' && <p className="muted">{t('admin.schedules.ticker.hideHint')}</p>}
          {tickerOn && (
            <>
              <Field label={t('admin.schedules.ticker.text')}>
                <textarea
                  className="input"
                  rows={2}
                  maxLength={2000}
                  value={tickerText}
                  placeholder={t('admin.schedules.ticker.placeholder')}
                  onChange={(e) => setTickerText(e.target.value)}
                />
              </Field>
              <Select
                label={t('admin.schedules.ticker.template')}
                value={tickerTemplateId}
                hint={scope === 'global' ? t('admin.schedules.ticker.templateHintGlobal') : t('admin.schedules.ticker.templateHint')}
                onChange={(e) => setTickerTemplateId(e.target.value)}
                options={[
                  { value: '', label: t('admin.schedules.ticker.zoneTemplate') },
                  ...data.tickerTemplates.map((x) => ({ value: x.id, label: x.name })),
                ]}
              />
              {previewTemplate && (
                <TickerPreview
                  template={previewTemplate}
                  text={tickerText.trim() || t('admin.schedules.ticker.placeholder')}
                  animate
                  label={t('admin.schedules.ticker.preview')}
                />
              )}
            </>
          )}
        </div>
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
