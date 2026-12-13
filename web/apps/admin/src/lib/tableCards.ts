// Tables marked .table-cards become one card per row on small screens (app.css). Every cell
// but the first (the name; drag handles before it do not count) shows its column title next to
// its value: the titles come from the table head and are set here, so the tables need no extra
// markup. Cells with their own data-label keep it.
import { useEffect } from 'react';

export function labelCardTables(root: ParentNode = document): void {
  root.querySelectorAll<HTMLTableElement>('table.table-cards').forEach((table) => {
    const heads = [...table.querySelectorAll('thead th')].map((th) => th.textContent?.trim() ?? '');
    table.querySelectorAll('tbody tr').forEach((tr) => {
      const cells = [...tr.children];
      const first = cells.findIndex((c) => !c.classList.contains('col-handle'));
      let col = 0; // column of the cell in the head (cells can span several)
      cells.forEach((cell, i) => {
        const at = col;
        col += cell instanceof HTMLTableCellElement ? cell.colSpan : 1;
        if (!(cell instanceof HTMLTableCellElement) || i <= first || cell.colSpan > 1 || cell.classList.contains('row-actions')) return;
        if (cell.dataset.label !== undefined && cell.dataset.autoLabel === undefined) return;
        const head = heads[at];
        if (head) {
          cell.dataset.label = head;
          cell.dataset.autoLabel = '';
        } else if (cell.dataset.autoLabel !== undefined) {
          delete cell.dataset.label;
          delete cell.dataset.autoLabel;
        }
      });
    });
  });
}

/** Keeps the labels of card tables up to date while the app renders. */
export function useCardTableLabels(): void {
  useEffect(() => {
    let frame = 0;
    const run = (): void => {
      cancelAnimationFrame(frame);
      frame = requestAnimationFrame(() => labelCardTables());
    };
    run();
    const mo = new MutationObserver(run);
    mo.observe(document.body, { childList: true, subtree: true, characterData: true });
    return () => {
      mo.disconnect();
      cancelAnimationFrame(frame);
    };
  }, []);
}
