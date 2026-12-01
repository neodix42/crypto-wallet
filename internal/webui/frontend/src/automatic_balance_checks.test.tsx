// @vitest-environment happy-dom
import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { PublicNode } from './PublicApp';
import { isAutomaticBalanceChecks } from './AutomaticBalanceChecks';
import { node } from './test-fixtures';
import type { Node } from './types';

let root: Root, host: HTMLDivElement;
beforeEach(() => { Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true }); host = document.createElement('div'); document.body.append(host); root = createRoot(host); });
afterEach(async () => { await act(async () => root.unmount()); host.remove(); });

function row(...cells: string[]): Node { return { ...node('row'), Children: cells.map(text => node('label', '', text)) }; }
function comparisons(): Node {
  const group = node('column', 'bybitAutomaticBalanceChecks', 'Funding and Unified balance checks', 'saved-workflow-one');
  group.Children = [node('heading', '', group.Text), node('label', '', 'Balances accompany verification of the exact original operation IDs.')];
  const amounts = [
    [1, 'Deposit to Bybit', 'USDT', '1535.606', '2535.606', '0', '0'],
    [2, 'Funding → Unified', 'USDT', '2535.606', '1535.606', '0', '1000'],
    [4, 'Unified → Funding', 'APT', '5', '125', '120', '0'],
    [5, 'Withdraw to selected wallet', 'APT', '125', '5', '0', '0'],
  ] as const;
  for (const [stage, title, coin, beforeFunding, afterFunding, beforeUnified, afterUnified] of amounts) {
    const check = node('column', `automaticBalanceCheck/${stage}`, `Stage ${stage}: ${title}`, 'MATCHED');
    const metadata = row(check.Text, coin, 'Balance change matched'); metadata.ID = `automaticBalanceHeading/${stage}`;
    check.Children = [metadata, row('Account', 'Before', 'After'), row('Funding', beforeFunding, afterFunding), row('Unified', beforeUnified, afterUnified), node('label', '', `Original operation: original-stage-${stage}`), node('label', '', 'Exact original operation evidence remains required.'), node('label', '', 'Last checked (UTC): 2026-12-01 06:00:00')];
    group.Children.push(check);
  }
  return group;
}

it('defaults to one collapsed row and expands all exact balance comparisons without emitting a wallet action', async () => {
  const emit = vi.fn(); await act(async () => root.render(<PublicNode node={comparisons()} emit={emit}/>));
  const toggle = host.querySelector<HTMLButtonElement>('.automatic-balance-toggle')!;
  expect(toggle.textContent).toBe('Funding and Unified balance checks4 stages'); expect(toggle.getAttribute('aria-expanded')).toBe('false');
  expect(host.querySelector('table')).toBeNull(); expect(host.querySelector('#' + CSS.escape(toggle.getAttribute('aria-controls')!))?.hasAttribute('hidden')).toBe(true);
  await act(async () => { toggle.focus(); toggle.click(); });
  expect(document.activeElement).toBe(toggle); expect(toggle.getAttribute('aria-expanded')).toBe('true');
  const table = host.querySelector<HTMLTableElement>('table[aria-label="Original operation balance comparisons"]')!;
  expect(table.querySelectorAll('tbody')).toHaveLength(4); expect(table.querySelectorAll('tbody tr:not(.automatic-balance-details)')).toHaveLength(4);
  expect(Array.from(table.querySelectorAll('tbody:first-of-type tr:first-child td')).map(cell => cell.textContent)).toEqual(['USDT', '1535.606', '2535.606', '0', '0', 'Balance change matched']);
  expect(table.textContent).toContain('Stage 5: Withdraw to selected wallet'); expect(table.textContent).toContain('APT');
  expect(table.textContent).toContain('original-stage-1'); expect(table.textContent).toContain('original-stage-5');
  expect(table.textContent).toContain('Exact original operation evidence remains required.'); expect(table.textContent).toContain('2026-12-01 06:00:00');
  expect(host.querySelector('.automatic-balance-note')!.textContent).toContain('exact original operation IDs');
  expect(host.querySelectorAll('button')).toHaveLength(1); expect(host.querySelector('input,select,a,[data-action]')).toBeNull();
  await act(async () => toggle.click()); expect(toggle.getAttribute('aria-expanded')).toBe('false'); expect(host.querySelector('table')).toBeNull(); expect(emit).not.toHaveBeenCalled();
});

it('keeps an open disclosure during readonly updates, preserves unknown amounts and resets for a different saved workflow', async () => {
  const data = comparisons(), emit = vi.fn();
  await act(async () => root.render(<PublicNode node={structuredClone(data)} emit={emit}/>));
  await act(async () => host.querySelector<HTMLButtonElement>('.automatic-balance-toggle')!.click());
  const stage = data.Children![2]; stage.Value = 'UNAVAILABLE'; stage.Children![0].Children![2].Text = 'Balance check unavailable';
  stage.Children![2].Children![2].Text = 'unavailable'; stage.Children![3].Children![2].Text = 'unavailable';
  stage.Children![5].Text = 'Latest check: <script>inert public reason</script>';
  await act(async () => root.render(<PublicNode node={structuredClone(data)} emit={emit}/>));
  expect(host.querySelector('.automatic-balance-toggle')!.getAttribute('aria-expanded')).toBe('true');
  expect(Array.from(host.querySelectorAll('tbody:first-of-type tr:first-child td')).map(cell => cell.textContent)).toEqual(['USDT', '1535.606', 'unavailable', '0', 'unavailable', 'Balance check unavailable']);
  expect(host.textContent).toContain('Latest check: <script>inert public reason</script>'); expect(host.querySelector('script')).toBeNull();
  data.Value = 'saved-workflow-two';
  await act(async () => root.render(<PublicNode node={structuredClone(data)} emit={emit}/>));
  expect(host.querySelector('.automatic-balance-toggle')!.getAttribute('aria-expanded')).toBe('false'); expect(host.querySelector('table')).toBeNull(); expect(emit).not.toHaveBeenCalled();
});

it('recognizes only the complete inert comparison shape', () => {
  const data = comparisons(); expect(isAutomaticBalanceChecks(data)).toBe(true);
  data.Children![2].Children![2].Children![1].Kind = 'button'; expect(isAutomaticBalanceChecks(data)).toBe(false);
  const duplicate = comparisons(); duplicate.Children![3] = structuredClone(duplicate.Children![2]); expect(isAutomaticBalanceChecks(duplicate)).toBe(false);
  const wrongRow = comparisons(); wrongRow.Children![2].Children![3].Children!.pop(); expect(isAutomaticBalanceChecks(wrongRow)).toBe(false);
});
