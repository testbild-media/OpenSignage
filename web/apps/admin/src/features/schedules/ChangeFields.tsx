// What a default rule or one change of a time window sets: the playlist of all screens,
// the playlists of single display groups (one zone only), price overrides (products or whole
// categories), swapped images and the ticker (shown with a preview in its template, or
// hidden). Shared by the time window editor and the default rule editor.
import { useMemo } from 'react';
import { Plus, Trash2 } from 'lucide-react';
import {
  MAX_SLOT_LENGTH,
  NO_GROUP_ID,
  slotName,
  type EventChange,
  type GroupPlaylist,
  type ImageOverride,
  type PriceOverride,
  type RuleTicker,
  type TickerTemplate,
} from '@opensignage/contracts';
import { formatMoney, getLanguage } from '@opensignage/i18n';
import { useT } from '../../lib/hooks';
import { Button, Field, IconButton, Select } from '../../components/ui';
import { Segmented } from '../../components/controls';
import { currencyDigits, decimalSeparator, formatMoneyInput, parseMoney } from '../products/money';
import { categoryPath, type Category, type Product } from '../products/types';
import { playlistOptions, type PlaylistSummary, type TickerTemplateRecord, type Zone } from '../zones/types';
import { TickerPreview } from '../zones/TickerPreview';
import { MediaPickerButton } from '../presentations/editor/pickers';
import { catalogOrder, moneyRange, productsIn, sortPrices, targetOf } from './prices';

export type TickerMode = 'keep' | 'show' | 'hide';

/** Everything the editors need from the server. */
export interface ScheduleData {
  /** Zones the user may write rules for. */
  zones: Zone[];
  /** Changes of all zones (global rules: admins and operators of all zones). */
  globalAllowed: boolean;
  playlists: PlaylistSummary[] | undefined;
  products: Product[];
  archivedProducts: Product[];
  categories: Category[];
  tickerTemplates: TickerTemplateRecord[];
  defaultTicker: TickerTemplate | undefined;
}

/** A placeholder name and the presentations that have it (GET /api/v1/schedules/slots). */
export interface SlotInfo {
  name: string;
  presentations: { id: string; name: string }[];
}

interface PriceRow {
  key: number;
  /** "p:<product id>" or "c:<category id>". */
  target: string;
  price: string;
}

interface ImageRow {
  key: number;
  slot: string;
  assetId: string;
}

/** A change while it is edited. */
export interface ChangeDraft {
  key: number;
  zoneIds: string[];
  allZones: boolean;
  playlistId: string;
  groupPls: Record<string, string>;
  prices: PriceRow[];
  tickerMode: TickerMode;
  tickerText: string;
  tickerTemplateId: string;
  images: ImageRow[];
}

let keys = 1;
const nextKey = (): number => keys++;

/** The draft of a change (or of what a default rule sets). */
export function changeDraft(c: Partial<EventChange> | undefined, categories: Category[], lang: string): ChangeDraft {
  const sep = decimalSeparator(lang);
  return {
    key: nextKey(),
    zoneIds: [...(c?.zoneIds ?? [])],
    allZones: !!c?.allZones,
    playlistId: c?.playlistId ?? '',
    groupPls: Object.fromEntries((c?.groupPlaylists ?? []).map((g) => [g.groupId, g.playlistId])),
    // Whole categories first (in the order of the catalog), then single products.
    prices: sortPrices(c?.prices ?? [], categories).map((p) => ({ key: nextKey(), target: targetOf(p), price: formatMoneyInput(p.price.amount, currencyDigits(p.price.currency), sep) })),
    tickerMode: c?.ticker ? (c.ticker.hide ? 'hide' : 'show') : 'keep',
    tickerText: c?.ticker?.text ?? '',
    tickerTemplateId: c?.ticker?.templateId ?? '',
    images: (c?.images ?? []).map((im) => ({ key: nextKey(), slot: im.slot, assetId: im.assetId })),
  };
}

/** A copy of a draft with new keys (a duplicated change). */
export function copyDraft(d: ChangeDraft): ChangeDraft {
  return { ...d, key: nextKey(), zoneIds: [...d.zoneIds], groupPls: { ...d.groupPls }, prices: d.prices.map((p) => ({ ...p, key: nextKey() })), images: d.images.map((i) => ({ ...i, key: nextKey() })) };
}

/** The display groups of the one zone a change is for (plus the screens without group). */
function groupTargets(d: ChangeDraft, data: ScheduleData, ungrouped: string): { id: string; name: string }[] {
  if (d.allZones || d.zoneIds.length !== 1) return [];
  const groups = data.zones.find((z) => z.id === d.zoneIds[0])?.groups ?? [];
  return groups.length ? [...groups.map((g) => ({ id: g.id, name: g.name })), { id: NO_GROUP_ID, name: ungrouped }] : [];
}

interface ParsedPrice {
  row: PriceRow;
  id: string;
  category?: Category;
  prod?: Product;
  covered: Product[];
  missing?: string;
  currency: string;
  amount: number | null;
}

function parsePrices(rows: PriceRow[], data: ScheduleData, productById: Map<string, Product>, serverCurrency: string, archived: (name: string) => string): ParsedPrice[] {
  return rows.map((row) => {
    const id = row.target.slice(2);
    const isCategory = row.target.startsWith('c:');
    const category = isCategory ? data.categories.find((c) => c.id === id) : undefined;
    const prod = isCategory ? undefined : productById.get(id);
    // Category prices apply to the products in the server's currency.
    const currency = isCategory ? serverCurrency : (prod?.price.currency ?? serverCurrency);
    const inCategory = category ? productsIn(category.id, data.products, data.categories) : [];
    // The products a category price applies to (those in another currency keep their price).
    const covered = inCategory.filter((p) => p.price.currency === currency);
    // Not offered in the list (archived product, category without products): own option.
    const missing = isCategory ? (category ? (inCategory.length > 0 ? undefined : categoryPath(data.categories, id)) : '?') : prod && !prod.archived ? undefined : archived(prod?.name ?? '?');
    const amount = row.price.trim() ? parseMoney(row.price, currencyDigits(currency)) : null;
    return { row, id, category, prod, covered, missing, currency, amount };
  });
}

function productMap(data: ScheduleData): Map<string, Product> {
  return new Map([...data.archivedProducts, ...data.products].map((p) => [p.id, p]));
}

/** What the draft sets, as the server takes it, and what is wrong with it (translated). */
export function changeResult(d: ChangeDraft, data: ScheduleData, serverCurrency: string, t: (k: string) => string): { change: EventChange; problems: string[] } {
  const groupPlaylists: GroupPlaylist[] = groupTargets(d, data, '')
    .filter((g) => d.groupPls[g.id])
    .map((g) => ({ groupId: g.id, playlistId: d.groupPls[g.id]! }));
  const parsed = parsePrices(d.prices, data, productMap(data), serverCurrency, (name) => name);
  const prices = parsed.map((p): PriceOverride => ({ ...(p.row.target.startsWith('c:') ? { categoryId: p.id } : { productId: p.id }), price: { amount: p.amount ?? 0, currency: p.currency } }));
  const ticker: RuleTicker | undefined = d.tickerMode === 'show' ? { text: d.tickerText.trim(), templateId: d.tickerTemplateId } : d.tickerMode === 'hide' ? { hide: true, text: '' } : undefined;
  const images = d.images.map((r): ImageOverride => ({ slot: slotName(r.slot), assetId: r.assetId }));
  const problems: string[] = [];
  if (!d.playlistId && groupPlaylists.length === 0 && d.prices.length === 0 && d.tickerMode === 'keep' && d.images.length === 0) problems.push(t('admin.schedules.problem.content'));
  const slots = images.map((i) => i.slot);
  if (images.some((im, i) => !im.slot || !im.assetId || slots.indexOf(im.slot) !== i)) problems.push(t('admin.schedules.problem.images'));
  if (d.tickerMode === 'show' && !d.tickerText.trim()) problems.push(t('admin.schedules.problem.tickerText'));
  if (!parsed.every((p) => p.amount !== null && !!p.id)) problems.push(t('admin.schedules.problem.prices'));
  const change: EventChange = {
    zoneIds: d.allZones ? [] : d.zoneIds,
    ...(d.allZones ? { allZones: true } : {}),
    ...(d.playlistId ? { playlistId: d.playlistId } : {}),
    ...(groupPlaylists.length ? { groupPlaylists } : {}),
    prices,
    ...(ticker ? { ticker } : {}),
    ...(images.length ? { images } : {}),
  };
  return { change, problems };
}

/** One group per category (in the order of the catalog): the whole category, then its products. */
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

export function ChangeFields({
  value: d,
  onChange,
  data,
  slots,
  serverCurrency,
}: {
  value: ChangeDraft;
  onChange: (d: ChangeDraft) => void;
  data: ScheduleData;
  /** Placeholder names (undefined while loading). */
  slots: SlotInfo[] | undefined;
  serverCurrency: string;
}) {
  const t = useT();
  const lang = getLanguage();
  const sep = decimalSeparator(lang);
  const set = (patch: Partial<ChangeDraft>): void => onChange({ ...d, ...patch });
  const productById = useMemo(() => productMap(data), [data]);
  const targets = groupTargets(d, data, t('admin.zones.groups.ungrouped'));
  // Several zones, one of them with display groups: their playlists need a change of their own.
  const groupsElsewhere = !d.allZones && d.zoneIds.length > 1 && d.zoneIds.some((z) => (data.zones.find((x) => x.id === z)?.groups ?? []).length > 0);
  const parsed = parsePrices(d.prices, data, productById, serverCurrency, (name) => t('admin.schedules.prices.archived', { name }));
  const used = new Set(d.prices.map((p) => p.target));
  const hasCategoryPrice = parsed.some((p) => p.row.target.startsWith('c:'));
  const priceCategories = catalogOrder(data.categories).filter((c) => productsIn(c.id, data.products, data.categories).length > 0);
  const setPrice = (key: number, patch: Partial<PriceRow>): void => set({ prices: d.prices.map((p) => (p.key === key ? { ...p, ...patch } : p)) });
  const addPrice = (): void => {
    const first = data.products.find((p) => !used.has(`p:${p.id}`));
    if (first) set({ prices: [...d.prices, { key: nextKey(), target: `p:${first.id}`, price: formatMoneyInput(first.price.amount, currencyDigits(first.price.currency), sep) }] });
  };
  const addCategoryPrice = (): void => {
    const first = priceCategories.find((c) => !used.has(`c:${c.id}`));
    if (first) set({ prices: [...d.prices, { key: nextKey(), target: `c:${first.id}`, price: '' }] });
  };
  const slotList = slots ?? [];
  const imageSlots = d.images.map((r) => slotName(r.slot));
  const setImage = (key: number, patch: Partial<ImageRow>): void => set({ images: d.images.map((r) => (r.key === key ? { ...r, ...patch } : r)) });
  const addImage = (): void => {
    const free = slotList.find((s) => !imageSlots.includes(s.name));
    set({ images: [...d.images, { key: nextKey(), slot: free?.name ?? '', assetId: '' }] });
  };
  // The style the screens will use: the change's template, else the zone's, else the default.
  const zoneTemplateId = !d.allZones && d.zoneIds.length === 1 ? (data.zones.find((z) => z.id === d.zoneIds[0])?.tickerTemplateId ?? '') : '';
  const previewTemplate = data.tickerTemplates.find((x) => x.id === (d.tickerTemplateId || zoneTemplateId))?.template ?? data.defaultTicker;
  const slotListId = `slots-${d.key}`;

  return (
    <div className="change-fields">
      <div className="form">
        <Select
          label={targets.length ? t('admin.schedules.field.playlistAll') : t('admin.schedules.field.playlist')}
          value={d.playlistId}
          hint={d.playlistId ? t('admin.schedules.playlistHint') : t('admin.schedules.pricesOnlyHint')}
          onChange={(e) => set({ playlistId: e.target.value })}
          options={playlistOptions(data.playlists, d.playlistId, t('admin.schedules.pricesOnlyOption'), (n) => t('admin.zones.notPublished', { name: n }))}
        />
        {targets.length > 0 && (
          <Field label={t('admin.schedules.groups.title')} hint={t('admin.schedules.groups.hint')}>
            <div className="rule-groups">
              {targets.map((g) => (
                <label key={g.id} className="rule-group-row">
                  <span>{g.name}</span>
                  <select className="input" value={d.groupPls[g.id] ?? ''} onChange={(e) => set({ groupPls: { ...d.groupPls, [g.id]: e.target.value } })}>
                    {playlistOptions(data.playlists, d.groupPls[g.id], t('admin.schedules.groups.keep'), (n) => t('admin.zones.notPublished', { name: n })).map((o) => (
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
        {groupsElsewhere && <p className="faint">{t('admin.schedules.event.groupsOneZone')}</p>}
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
        {d.prices.length === 0 ? (
          <div className="state state-empty state-compact">{t('admin.schedules.prices.empty')}</div>
        ) : (
          <table className="table price-table table-cards">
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
                      onChange={(target) => setPrice(row.key, { target })}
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
                        onChange={(e) => setPrice(row.key, { price: e.target.value })}
                      />
                      <span className="faint">{currency}</span>
                    </div>
                  </td>
                  <td className="row-actions">
                    <IconButton label={t('admin.schedules.prices.remove')} onClick={() => set({ prices: d.prices.filter((p) => p.key !== row.key) })}>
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
        {d.images.length === 0 ? (
          <div className="state state-empty state-compact">{t('admin.schedules.images.empty')}</div>
        ) : (
          <table className="table price-table table-cards">
            <thead>
              <tr>
                <th>{t('admin.schedules.images.slot')}</th>
                <th>{t('admin.schedules.images.image')}</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {d.images.map((row) => {
                const name = slotName(row.slot);
                const known = slotList.find((s) => s.name === name);
                return (
                  <tr key={row.key}>
                    <td>
                      <input
                        className="input"
                        list={slotListId}
                        maxLength={MAX_SLOT_LENGTH}
                        aria-label={t('admin.schedules.images.slot')}
                        placeholder={t('admin.schedules.images.slotPlaceholder')}
                        value={row.slot}
                        onChange={(e) => setImage(row.key, { slot: e.target.value })}
                      />
                      <div className="price-base faint">
                        {known ? t('admin.schedules.images.usedIn', { names: known.presentations.map((p) => p.name).join(', ') }) : name && slots ? t('admin.schedules.images.unknownSlot') : ''}
                      </div>
                    </td>
                    <td>
                      <MediaPickerButton kind="image" value={row.assetId} onChange={(id) => setImage(row.key, { assetId: id })} />
                    </td>
                    <td className="row-actions">
                      <IconButton label={t('admin.schedules.prices.remove')} onClick={() => set({ images: d.images.filter((r) => r.key !== row.key) })}>
                        <Trash2 size={16} />
                      </IconButton>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        )}
        <datalist id={slotListId}>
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
            value={d.tickerMode}
            label={t('admin.schedules.ticker.title')}
            onChange={(v) => set({ tickerMode: v })}
            options={(['keep', 'show', 'hide'] as TickerMode[]).map((m) => ({ value: m, label: t(`admin.schedules.ticker.mode.${m}`) }))}
          />
        </div>
        {d.tickerMode === 'hide' && <p className="muted">{t('admin.schedules.ticker.hideHint')}</p>}
        {d.tickerMode === 'show' && (
          <>
            <Field label={t('admin.schedules.ticker.text')}>
              <textarea className="input" rows={2} maxLength={2000} value={d.tickerText} placeholder={t('admin.schedules.ticker.placeholder')} onChange={(e) => set({ tickerText: e.target.value })} />
            </Field>
            <Select
              label={t('admin.schedules.ticker.template')}
              value={d.tickerTemplateId}
              hint={d.allZones ? t('admin.schedules.ticker.templateHintGlobal') : t('admin.schedules.ticker.templateHint')}
              onChange={(e) => set({ tickerTemplateId: e.target.value })}
              options={[{ value: '', label: t('admin.schedules.ticker.zoneTemplate') }, ...data.tickerTemplates.map((x) => ({ value: x.id, label: x.name }))]}
            />
            {previewTemplate && <TickerPreview template={previewTemplate} text={d.tickerText.trim() || t('admin.schedules.ticker.placeholder')} animate label={t('admin.schedules.ticker.preview')} />}
          </>
        )}
      </div>
    </div>
  );
}
