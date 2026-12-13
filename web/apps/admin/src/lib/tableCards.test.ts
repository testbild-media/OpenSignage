import { describe, expect, it } from 'vitest';
import { labelCardTables } from './tableCards';

describe('card tables', () => {
  it('labels every cell but the first and the actions with its column title', () => {
    document.body.innerHTML = `
      <table class="table table-cards">
        <thead><tr><th>Name</th><th>Zone</th><th>State</th><th></th></tr></thead>
        <tbody><tr><td>Bar</td><td>North</td><td data-label="Own">open</td><td class="row-actions">x</td></tr></tbody>
      </table>
      <table class="table"><thead><tr><th>A</th><th>B</th></tr></thead><tbody><tr><td>1</td><td>2</td></tr></tbody></table>`;
    labelCardTables();
    const cells = [...document.querySelectorAll<HTMLTableCellElement>('.table-cards td')];
    expect(cells.map((c) => c.dataset.label)).toEqual([undefined, 'Zone', 'Own', undefined]);
    expect(document.querySelectorAll('[data-label]')).toHaveLength(2); // plain tables untouched
    // A new language: the automatic labels follow the head.
    document.querySelectorAll('.table-cards th')[1]!.textContent = 'Zona';
    labelCardTables();
    expect(cells[1]!.dataset.label).toBe('Zona');
  });

  it('treats the cell after a drag handle as the name', () => {
    document.body.innerHTML = `
      <table class="table table-cards">
        <thead><tr><th class="col-handle"></th><th>Name</th><th>Price</th></tr></thead>
        <tbody>
          <tr><td class="col-handle">::</td><td>Mojito</td><td>9.50</td></tr>
          <tr><td class="col-handle"></td><td colspan="1">Large</td><td>11.00</td></tr>
        </tbody>
      </table>
      <table class="table table-cards">
        <thead><tr><th>Name</th><th>Qty</th><th>Price</th><th>Status</th></tr></thead>
        <tbody><tr><td colspan="3">Variant</td><td>on</td></tr></tbody>
      </table>`;
    labelCardTables();
    const cells = [...document.querySelectorAll<HTMLTableCellElement>('.table-cards td')];
    expect(cells.map((c) => c.dataset.label)).toEqual([undefined, undefined, 'Price', undefined, undefined, 'Price', undefined, 'Status']);
  });
});
