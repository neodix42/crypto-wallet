// @vitest-environment happy-dom
import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { readFileSync } from 'node:fs';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { PublicContent } from './PublicApp';
import { node } from './test-fixtures';
import type { Node, Page } from './types';

let root: Root, host: HTMLDivElement, style: HTMLStyleElement;
beforeEach(() => { Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true }); host = document.createElement('div'); document.body.append(host); root = createRoot(host); style = document.createElement('style'); style.textContent = readFileSync('src/styles.css', 'utf8'); document.head.append(style); });
afterEach(async () => { await act(async () => { root.unmount(); }); host.remove(); style.remove(); });

function transferPage(pool = 'FUND'): Page {
  const table = node('column', 'freeExchangeBalancesTable', '', 'USDT');
  const header = node('row'); header.Children = ['Asset', 'Funding balance', 'Unified balance'].map(text => node('label', '', text));
  table.Children = [header, ...['USDT', 'BTC', 'HYPE'].map(coin => {
    const row = node('row', 'freeBalance/' + coin), selection = node('button', 'freeSelectTransfer/' + pool + '/' + coin, coin);
    selection.Disabled = coin === 'HYPE';
    row.Children = [selection, node('label', '', coin === 'USDT' ? '1549.606' : coin === 'BTC' ? '0.12345678' : '0'), node('label', '', coin === 'USDT' ? '5.0940127' : coin === 'HYPE' ? '1' : '0')];
    return row;
  })];
  const row = node('row', 'freeTransferAmountRow/' + pool);
  row.Children = [node('entry', pool === 'FUND' ? 'field/freeMoveAmount' : 'field/freeReturnAmount', 'Amount to move', '1549.606'), node('button', pool === 'FUND' ? 'freeMove' : 'freeReturn', pool === 'FUND' ? 'Move to Unified' : 'Move to Funding')];
  return { ID: 'exchange', Title: 'Exchange', Nodes: [node('check', 'field/freeShowZeroBalances', 'Show zero balances', 'false'), table, row] };
}
async function render(page: Page, emit = vi.fn()) { await act(async () => { root.render(<PublicContent page={structuredClone(page)} emit={emit}/>); }); }

it.each(['FUND', 'UNIFIED'])('selects and reselects only exact authored %s balance actions without submitting a transfer', async pool => {
  const page = transferPage(pool), emit = vi.fn(); await render(page, emit);
  const rows = host.querySelectorAll('tbody tr'), radios = host.querySelectorAll<HTMLInputElement>('input[type="radio"]');
  expect(radios).toHaveLength(3); expect(radios[0].checked).toBe(true); expect(radios[1].checked).toBe(false);
  expect(rows[0].classList.contains('selected')).toBe(true);
  expect(radios[0].labels![0].textContent).toBe('USDT'); expect(radios[0].name).toBe('wallet-freeExchangeBalancesTable');
  await act(async () => { radios[0].click(); });
  expect(emit.mock.calls).toEqual([['freeSelectTransfer/' + pool + '/USDT']]);
  emit.mockClear();
  await act(async () => { radios[1].click(); });
  expect(emit.mock.calls).toEqual([['freeSelectTransfer/' + pool + '/BTC']]);
  emit.mockClear();
  await act(async () => { rows[1].querySelector('td')!.click(); });
  expect(emit.mock.calls).toEqual([['freeSelectTransfer/' + pool + '/BTC']]);
  emit.mockClear();
  await act(async () => { radios[2].click(); rows[2].querySelector('td')!.click(); });
  expect(radios[2].disabled).toBe(true); expect(emit).not.toHaveBeenCalled();
  expect(emit.mock.calls.every(([id]) => id !== 'freeMove' && id !== 'freeReturn')).toBe(true);
  page.Nodes![1].Value = 'BTC';
  await render(page, emit);
  expect(host.querySelectorAll('tbody tr')[1]).toBe(rows[1]);
  expect(rows[1].classList.contains('selected')).toBe(true); expect(radios[1].checked).toBe(true); expect(radios[0].checked).toBe(false);
});

it('selects an unowned SLP funding row for withdrawal without inventing a wallet, route or economic request', async () => {
  const page = transferPage(), emit = vi.fn(), table = page.Nodes![1];
  page.Nodes!.pop();
  const slp = table.Children![1]; slp.ID = 'freeBalance/SLP'; slp.Children![0].Text = 'SLP';
  for (const row of table.Children!.slice(1)) row.Children![0].ID = 'freeSelectWithdrawal/' + row.ID.slice('freeBalance/'.length);
  for (const row of table.Children!) row.Children = row.Children!.slice(0, 2);
  table.Value = '';
  await render(page, emit);
  const rows = host.querySelectorAll('tbody tr'), radios = host.querySelectorAll<HTMLInputElement>('input[type="radio"]');
  expect(host.querySelector('table')!.getAttribute('aria-label')).toBe('Bybit Funding balances');
  expect([...host.querySelectorAll('thead th')].map(cell => cell.textContent)).toEqual(['Asset', 'Funding balance']);
  expect(host.textContent).not.toContain('Unified');
  expect(radios).toHaveLength(3); expect(radios[0].labels![0].textContent).toBe('SLP');
  await act(async () => { rows[0].querySelector('td')!.click(); });
  expect(emit.mock.calls).toEqual([['freeSelectWithdrawal/SLP']]);
  table.Value = 'SLP'; await render(page, emit);
  expect(host.querySelector('tbody tr')).toBe(rows[0]); expect(rows[0].classList.contains('selected')).toBe(true); expect(radios[0].checked).toBe(true);
  emit.mockClear();
  await act(async () => { radios[0].click(); });
  expect(emit.mock.calls).toEqual([['freeSelectWithdrawal/SLP']]);
  emit.mockClear();
  await act(async () => { radios[2].click(); rows[2].querySelector('td')!.click(); });
  expect(emit).not.toHaveBeenCalled();
  expect(host.querySelector('[data-action="freeWithdraw"],input[type="text"],select')).toBeNull();
});

it.each(['mismatched-coin', 'mixed-kind'])('does not specialize withdrawal rows with %s action identity', async scenario => {
  const page = transferPage(), table = page.Nodes![1];
  for (const row of table.Children!) row.Children = row.Children!.slice(0, 2);
  if (scenario === 'mismatched-coin') table.Children![1].Children![0].ID = 'freeSelectWithdrawal/SLP';
  else table.Children![1].Children![0].ID = 'freeSelectWithdrawal/USDT';
  await render(page);
  expect(host.querySelector('table,input[type="radio"]')).toBeNull();
});

it('preserves selected row, zero-balance checkbox and edited amount through a balance-only refresh', async () => {
  const page = transferPage(), emit = vi.fn(); await render(page, emit);
  const input = host.querySelector<HTMLInputElement>('[id="wallet-field/freeMoveAmount"]')!, checkbox = host.querySelector<HTMLInputElement>('input[type="checkbox"]')!, selected = host.querySelector('tbody tr')!, radio = selected.querySelector('input')!;
  await act(async () => { input.focus(); Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value')!.set!.call(input, '12.345'); input.dispatchEvent(new InputEvent('input', { bubbles: true, data: '12.345' })); });
  input.setSelectionRange(3, 3);
  page.Nodes![1].Children![1].Children![1].Text = '1500';
  page.Nodes![1].Children![2].Children![2].Text = '0.00000001';
  await render(page, emit);
  expect(host.querySelector('[id="wallet-field/freeMoveAmount"]')).toBe(input); expect(input.value).toBe('12.345');
  expect(document.activeElement).toBe(input); expect(input.selectionStart).toBe(3);
  expect(host.querySelector('tbody tr')).toBe(selected); expect(selected.querySelector('input')).toBe(radio);
  expect(host.querySelector('input[type="checkbox"]')).toBe(checkbox); expect(checkbox.checked).toBe(false);
  expect(host.textContent).toContain('1500');
  expect(emit.mock.calls).toEqual([['field/freeMoveAmount', '12.345']]);
  await act(async () => { checkbox.click(); });
  expect(emit.mock.calls.at(-1)).toEqual(['field/freeShowZeroBalances', 'true']);
  // Coin filtering and maximum amounts are authored by Go, never calculated
  // by comparing or parsing the rendered Funding and Unified strings.
  page.Nodes![0].Value = 'true';
  const zero = node('row', 'freeBalance/ZERO'), selection = node('button', 'freeSelectTransfer/FUND/ZERO', 'ZERO'); selection.Disabled = true;
  zero.Children = [selection, node('label', '', '0'), node('label', '', '0')];
  page.Nodes![1].Children!.push(zero);
  await render(page, emit);
  expect(checkbox.checked).toBe(true); expect(host.querySelectorAll('tbody tr')).toHaveLength(4);
  expect(host.querySelectorAll('tbody tr')[3].textContent).toBe('ZERO00');
});

it.each(['FUND', 'UNIFIED'])('keeps the narrow %s amount and action together with one error below the row', async pool => {
  const page = transferPage(pool), emit = vi.fn(), row = page.Nodes![2];
  row.Children![0].Error = 'Enter a positive amount within available funds.';
  await render(page, emit);
  const container = host.querySelector<HTMLElement>('.exchange-transfer-amount')!, input = container.querySelector('input')!, button = container.querySelector('button')!, error = container.querySelector('[role="alert"]')!;
  expect(getComputedStyle(container).display).toBe('grid');
  expect(getComputedStyle(container).gridTemplateColumns).toBe('minmax(0,18rem) max-content');
  expect(getComputedStyle(container).maxWidth).toBe('612px'); expect(getComputedStyle(container).alignItems).toBe('end');
  expect(container.children[0]).toBe(input.closest('label')); expect(container.children[1]).toBe(button); expect(container.children[2]).toBe(error);
  expect(input.getAttribute('aria-describedby')).toBe(error.id); expect(container.querySelectorAll('[role="alert"]')).toHaveLength(1);
  expect(getComputedStyle(error).gridColumn.replace(/\s/g, '')).toBe('1/-1');
  await act(async () => { button.click(); });
  expect(emit.mock.calls).toEqual([[pool === 'FUND' ? 'freeMove' : 'freeReturn']]);
});

it.each(['coin', 'pool', 'cell', 'row'])('does not specialize malformed %s selection authority', async bad => {
  const page = transferPage();
  if (bad === 'coin') page.Nodes![1].Children![1].Children![0].ID = 'freeSelectTransfer/FUND/BTC';
  if (bad === 'pool') page.Nodes![1].Children![1].Children![0].ID = 'freeSelectTransfer/UNIFIED/USDT';
  if (bad === 'cell') page.Nodes![1].Children![1].Children![1] = node('button', 'freeMove', 'Unexpected authority');
  if (bad === 'row') page.Nodes![2].Children![1].ID = 'freeReturn';
  await render(page);
  if (bad === 'row') expect(host.querySelector('.exchange-transfer-amount')).toBeNull();
  else expect(host.querySelector('table,input[type="radio"]')).toBeNull();
});
