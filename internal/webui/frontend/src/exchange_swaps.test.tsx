// @vitest-environment happy-dom
import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { readFileSync } from 'node:fs';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { PublicNode } from './PublicApp';
import { node } from './test-fixtures';
import type { Node } from './types';

let root: Root, host: HTMLDivElement;
beforeEach(() => { Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true }); host = document.createElement('div'); document.body.append(host); root = createRoot(host); });
afterEach(async () => { await act(async () => root.unmount()); host.remove(); });

function swaps(count = 10): Node {
  const table = node('column', 'freeRecentSwapsTable');
  table.Children = [
    ['Pair', 'Direction', 'Price', 'Amount', 'Time (UTC)'],
    ...Array.from({ length: count }, (_, index) => ['APTUSDT', index % 2 ? 'Sell' : 'Buy', '2.123456789123456789 USDT', '9007199254740993.12345678 APT', `2026-11-29 11:${String(59 - index).padStart(2, '0')}:00`]),
  ].map((cells, index) => ({ ...node('row', index ? `recentSwap/${index}` : ''), Children: cells.map(text => node('label', '', text)) }));
  if (count) table.Children[1].Children![2].Tooltip = 'Average execution price, in USDT per APT.';
  return table;
}

it('shows ten recent swaps with exact price/amount units, direction and UTC time in an inert table', async () => {
  const data = swaps(), emit = vi.fn();
  await act(async () => root.render(<PublicNode node={data} emit={emit}/>));
  const table = host.querySelector('table[aria-label="Recent Bybit swaps"]')!;
  expect(table.querySelector('caption')!.textContent).toBe('Recent swaps');
  expect([...table.querySelectorAll('thead th[scope="col"]')].map(cell => cell.textContent)).toEqual(['Pair', 'Direction', 'Price', 'Amount', 'Time (UTC)']);
  expect([...table.querySelectorAll('tbody tr')].map(row => [...row.children].map(cell => cell.textContent))).toEqual(data.Children!.slice(1).map(row => row.Children!.map(cell => cell.Text)));
  expect(table.querySelector('tbody td:nth-child(3)')!.getAttribute('title')).toBe(data.Children![1].Children![2].Tooltip);
  expect(table.querySelector('button,input,select,a,[data-action]')).toBeNull();
  await act(async () => table.querySelector('tbody td')!.dispatchEvent(new MouseEvent('click', { bubbles: true })));
  expect(emit).not.toHaveBeenCalled();
});

it('keeps exact history values selectable in a keyboard-accessible horizontal scroll region', async () => {
  const style = document.createElement('style'); style.textContent = readFileSync('src/styles.css', 'utf8'); document.head.append(style);
  try {
    await act(async () => root.render(<PublicNode node={swaps()} emit={vi.fn()}/>));
    const region = host.querySelector<HTMLElement>('[role="region"]')!;
    expect(region.getAttribute('aria-label')).toBe('Recent Bybit swaps'); expect(region.tabIndex).toBe(0);
    region.focus(); expect(document.activeElement).toBe(region);
    expect(getComputedStyle(region).overflowX).toBe('auto');
    expect(getComputedStyle(host.querySelector('tbody td')!).userSelect).toBe('text');
  } finally { style.remove(); }
});

it('updates history without interpreting provider text as markup or keeping old swaps', async () => {
  const data = swaps(1), emit = vi.fn();
  await act(async () => root.render(<PublicNode node={structuredClone(data)} emit={emit}/>));
  data.Children![1].Children![0].Text = '<img src=x onerror=alert(1)>';
  await act(async () => root.render(<PublicNode node={structuredClone(data)} emit={emit}/>));
  expect(host.querySelector('tbody td')!.textContent).toBe('<img src=x onerror=alert(1)>'); expect(host.querySelector('img')).toBeNull();
  await act(async () => root.render(<PublicNode node={swaps(0)} emit={emit}/>));
  expect(host.querySelectorAll('tbody tr')).toHaveLength(0); expect(emit).not.toHaveBeenCalled();
});

it('keeps an unexpected interactive node visible through the ordinary renderer', async () => {
  const data = swaps(1), emit = vi.fn(); data.Children![1].Children![0] = node('button', 'freeRefreshSwaps', 'Refresh swaps');
  await act(async () => root.render(<PublicNode node={data} emit={emit}/>));
  expect(host.querySelector('table')).toBeNull();
  await act(async () => host.querySelector('button')!.click()); expect(emit.mock.calls).toEqual([['freeRefreshSwaps']]);
});
