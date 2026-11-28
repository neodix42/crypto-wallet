// @vitest-environment happy-dom
import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { PublicNode } from './PublicApp';
import { node } from './test-fixtures';
import type { Node } from './types';

let root: Root, host: HTMLDivElement;
beforeEach(() => { Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true }); host = document.createElement('div'); document.body.append(host); root = createRoot(host); });
afterEach(async () => { await act(async () => { root.unmount(); }); host.remove(); });
function balances(): Node {
  const table = node('column', 'freeExchangeBalancesTable');
  table.Children = [['Asset', 'Funding balance', 'Unified balance'], ['BTC', '9007199254740993.12345678', 'Not reported'], ['ZEN', '0', 'Unavailable']].map((values, index) => {
    const row = node('row', index ? 'freeBalance/' + values[0] : ''); row.Children = values.map(text => node('label', '', text)); return row;
  });
  table.Children[1].Children![1].Tooltip = 'Transferable: 9007199254740993.12345678 BTC';
  return table;
}
async function render(table: Node, emit = vi.fn()) { await act(async () => { root.render(<PublicNode node={structuredClone(table)} emit={emit}/>); }); }

it('shows exact all-asset balances in three accessible compact columns with no network catalogue or action authority', async () => {
  const data = balances(), emit = vi.fn(); await render(data, emit);
  const table = host.querySelector('table[aria-label="Bybit Funding and Unified balances"]')!;
  expect(table.querySelector('caption')!.textContent).toBe('Bybit Funding and Unified balances');
  expect([...table.querySelectorAll('thead th[scope="col"]')].map(cell => cell.textContent)).toEqual(['Asset', 'Funding balance', 'Unified balance']);
  expect([...table.querySelectorAll('tbody tr')].map(row => [...row.children].map(cell => cell.textContent))).toEqual([['BTC', '9007199254740993.12345678', 'Not reported'], ['ZEN', '0', 'Unavailable']]);
  expect(table.querySelector('tbody td')!.getAttribute('title')).toBe('Transferable: 9007199254740993.12345678 BTC');
  expect(table.querySelector('button,input,select,a,[data-action]')).toBeNull();
  expect(host.textContent).not.toContain('Network');
  const region = host.querySelector<HTMLElement>('[role="region"]')!; region.focus(); expect(document.activeElement).toBe(region);
  await act(async () => { table.querySelector('td')!.dispatchEvent(new MouseEvent('click', { bubbles: true })); });
  expect(emit).not.toHaveBeenCalled();
});

it('updates one exact observation to unknown without preserving a formerly observed zero', async () => {
  const table = balances(), emit = vi.fn(); await render(table, emit);
  const row = host.querySelector('tbody tr:last-child')!;
  table.Children![2].Children![1].Text = 'Unavailable';
  await render(table, emit);
  expect(host.querySelector('tbody tr:last-child')).toBe(row);
  expect(row.textContent).toBe('ZENUnavailableUnavailable');
  expect(row.querySelectorAll('th[scope="row"]')).toHaveLength(1);
});

it('shows only Unified balances on Swap without deriving transfer actions from the table', async () => {
  const table = balances(), emit = vi.fn();
  table.Children = table.Children!.map(row => ({ ...row, Children: [row.Children![0], row.Children![2]] }));
  table.Children[1].Children![1].Text = '9007199254740993.12345678';
  await render(table, emit);
  const rendered = host.querySelector('table[aria-label="Bybit Unified balances"]')!;
  expect(rendered.querySelector('caption')!.textContent).toBe('Bybit Unified balances');
  expect([...rendered.querySelectorAll('thead th')].map(cell => cell.textContent)).toEqual(['Asset', 'Unified balance']);
  expect([...rendered.querySelectorAll('tbody tr')].map(row => [...row.children].map(cell => cell.textContent))).toEqual([['BTC', '9007199254740993.12345678'], ['ZEN', 'Unavailable']]);
  expect(host.textContent).not.toContain('Funding');
  expect(host.querySelector('button,input,select,a,[data-action]')).toBeNull();
  await act(async () => { rendered.querySelector('td')!.dispatchEvent(new MouseEvent('click', { bubbles: true })); });
  expect(emit).not.toHaveBeenCalled();
});

it('does not specialize a Unified-only snapshot containing an unexpected action cell', async () => {
  const table = balances();
  table.Children = table.Children!.map(row => ({ ...row, Children: [row.Children![0], row.Children![2]] }));
  table.Children[1].Children![0] = node('button', 'freeSelectTransfer/UNIFIED/BTC', 'BTC');
  await render(table);
  expect(host.querySelector('table,input[type="radio"]')).toBeNull();
});

it('shows exact Funding-only withdrawal observations without exposing Unified balances', async () => {
  const table = balances(), emit = vi.fn();
  table.Children = table.Children!.map(row => ({ ...row, Children: row.Children!.slice(0, 2) }));
  table.Children[2].Children![1].Text = 'Not reported';
  await render(table, emit);
  const rendered = host.querySelector('table[aria-label="Bybit Funding balances"]')!;
  expect(rendered.querySelector('caption')!.textContent).toBe('Bybit Funding balances');
  expect([...rendered.querySelectorAll('thead th')].map(cell => cell.textContent)).toEqual(['Asset', 'Funding balance']);
  expect([...rendered.querySelectorAll('tbody tr')].map(row => [...row.children].map(cell => cell.textContent))).toEqual([['BTC', '9007199254740993.12345678'], ['ZEN', 'Not reported']]);
  expect(rendered.querySelector('tbody td')!.getAttribute('title')).toBe('Transferable: 9007199254740993.12345678 BTC');
  expect(rendered.textContent).not.toContain('Unified');
  await act(async () => { rendered.querySelector('td')!.dispatchEvent(new MouseEvent('click', { bubbles: true })); });
  expect(emit).not.toHaveBeenCalled();
});

it.each(['FUND', 'UNIFIED'])('does not specialize a Funding-only snapshot containing a %s transfer action', async pool => {
  const table = balances();
  table.Children = table.Children!.map(row => ({ ...row, Children: row.Children!.slice(0, 2) }));
  table.Children[1].Children![0] = node('button', `freeSelectTransfer/${pool}/BTC`, 'BTC');
  await render(table);
  expect(host.querySelector('table,input[type="radio"]')).toBeNull();
});

it.each(['header', 'width', 'duplicate', 'interactive'])('preserves generic public nodes when a compact balance table has malformed %s data', async bad => {
  const table = balances(), emit = vi.fn();
  if (bad === 'header') table.Children![0].Children![1].Text = 'Unexpected balance';
  if (bad === 'width') table.Children![1].Children!.push(node('label', '', 'Unexpected column'));
  if (bad === 'duplicate') table.Children![2].ID = table.Children![1].ID;
  if (bad === 'interactive') table.Children![1].Children![1] = node('button', 'freeRefreshBalances', 'Refresh balances');
  await render(table, emit); expect(host.querySelector('table')).toBeNull(); expect(host.textContent).toContain('BTC');
  if (bad === 'interactive') { await act(async () => { host.querySelector('button')!.click(); }); expect(emit.mock.calls).toEqual([['freeRefreshBalances']]); }
});

it('renders untrusted venue labels as inert text and retains full exact tooltip data', async () => {
  const table = balances(); table.Children![1].Children![0].Text = '<img src=x onerror=alert(1)>'; table.Children![1].Children![1].Tooltip = '<script>exact public detail</script>';
  await render(table); expect(host.querySelector('img,script')).toBeNull();
  expect(host.querySelector('tbody th')!.textContent).toBe('<img src=x onerror=alert(1)>');
  expect(host.querySelector('tbody td')!.getAttribute('title')).toBe('<script>exact public detail</script>');
});

// Retain compatibility coverage for older public snapshots while the native
// producer now supplies the all-asset compact table on each Exchange step.
function legacyBalances(funding = '3.25', unified = '5'): Node {
  const table = node('column', 'freeStablecoinBalances');
  table.Children = [['Asset', 'Funding available', 'Unified available'], ['USDT', funding, unified], ['USDC', 'not yet verified', '0']].map(cells => {
    const row = node('row'); row.Children = cells.map(text => node('label', '', text)); return row;
  });
  return table;
}
it('retains aligned legacy stablecoin pools with column and asset row headers and no economic controls', async () => {
  const emit = vi.fn(); await render(legacyBalances(), emit);
  const table = host.querySelector('table[aria-label="Bybit available stablecoin funds"]')!;
  expect([...table.querySelectorAll('thead th')].map(cell => cell.textContent)).toEqual(['Asset', 'Funding available', 'Unified available']);
  expect([...table.querySelectorAll('tbody th[scope="row"]')].map(cell => cell.textContent)).toEqual(['USDT', 'USDC']);
  expect([...table.querySelectorAll('tbody td')].map(cell => cell.textContent)).toEqual(['3.25', '5', 'not yet verified', '0']);
  expect(table.querySelector('button,input,select')).toBeNull(); expect(emit).not.toHaveBeenCalled();
});
it('replaces a legacy numeric observation with unavailable without fabricating zero', async () => {
  const emit = vi.fn(); await render(legacyBalances(), emit); await render(legacyBalances('not yet verified', 'not yet verified'), emit);
  expect([...host.querySelectorAll('tbody td')].map(cell => cell.textContent)).toEqual(['not yet verified', 'not yet verified', 'not yet verified', '0']);
  expect(host.textContent).not.toContain('3.25'); expect(emit).not.toHaveBeenCalled();
});
it('keeps unexpected legacy balance nodes in the generic renderer instead of hiding a control', async () => {
  const malformed = legacyBalances(), emit = vi.fn(); malformed.Children![1].Children![1] = node('button', 'freeRefreshFunding', 'Refresh balances');
  await render(malformed, emit); expect(host.querySelector('table')).toBeNull();
  await act(async () => { host.querySelector('button')!.click(); }); expect(emit.mock.calls).toEqual([['freeRefreshFunding']]);
});
