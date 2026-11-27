// @vitest-environment happy-dom
import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { readFileSync } from 'node:fs';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { PublicContent, PublicNode } from './PublicApp';
import { node } from './test-fixtures';
import type { Node, Page } from './types';

let root: Root, host: HTMLDivElement;
const styles = readFileSync('src/styles.css', 'utf8');

function inventory(): Node {
  const table = node('column', 'freeExchangeInventoryTable');
  table.Children = [
    ['Asset', 'Funding balance', 'Unified balance', 'Network', 'Deposit', 'Withdrawal'],
    ['BTC · Bitcoin', '9007199254740993.12345678', 'Not yet verified', 'Bitcoin Mainnet', 'Available', 'Available'],
    ['USDT · Tether USD', '0', '12.345678', 'Ethereum Mainnet (ERC-20)', 'Available', 'Suspended'],
    ['USDT · Tether USD', '0', '12.345678', 'The Open Network with a complete provider network name', 'Unknown', 'Unavailable'],
  ].map((cells, index) => {
    const row = node('row', index === 0 ? '' : `freeInventory/${index === 1 ? 'BTC' : 'USDT'}/${index}`);
    row.Children = cells.map(text => node('label', '', text));
    return row;
  });
  table.Children[2].Children![3].Tooltip = 'Exact contract: 0xdAC17F958D2ee523a2206206994597C13D831ec7';
  return table;
}

async function render(table: Node, emit = vi.fn()) {
  await act(async () => { root.render(<PublicNode node={structuredClone(table)} emit={emit}/>); });
}

beforeEach(() => {
  Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
  host = document.createElement('div'); document.body.append(host); root = createRoot(host);
});
afterEach(async () => { await act(async () => { root.unmount(); }); host.remove(); });

it('presents exact assets and per-network observations in an accessible inert table', async () => {
  const data = inventory(), emit = vi.fn();
  await render(data, emit);
  const table = host.querySelector('table[aria-label="Bybit assets and networks"]')!;
  expect(table.querySelector('caption')!.textContent).toBe('Bybit assets and networks');
  expect([...table.querySelectorAll('thead th[scope="col"]')].map(cell => cell.textContent)).toEqual(['Asset', 'Funding balance', 'Unified balance', 'Network', 'Deposit', 'Withdrawal']);
  expect([...table.querySelectorAll('tbody tr')].map(row => [...row.children].map(cell => cell.textContent))).toEqual(data.Children!.slice(1).map(row => row.Children!.map(cell => cell.Text)));
  expect(table.querySelectorAll('tbody th[scope="row"]')).toHaveLength(3);
  expect(table.querySelector('tbody tr:nth-child(2) td:nth-child(4)')!.getAttribute('title')).toBe(data.Children![2].Children![3].Tooltip);
  expect(table.querySelector('button,a,input,select,[data-action]')).toBeNull();
  await act(async () => { table.querySelector('tbody td')!.dispatchEvent(new MouseEvent('click', { bubbles: true })); });
  expect(emit).not.toHaveBeenCalled();
});

it('preserves complete long names and exact balances within keyboard-accessible horizontal overflow', async () => {
  const style = document.createElement('style'); style.textContent = styles; document.head.append(style);
  try {
    await render(inventory());
    const scroll = host.querySelector<HTMLElement>('.exchange-inventory-wrap')!;
    const network = host.querySelector('tbody tr:last-child td:nth-child(4)')!;
    expect(scroll.getAttribute('role')).toBe('region');
    expect(scroll.getAttribute('aria-label')).toBe('Bybit assets and networks');
    expect(scroll.tabIndex).toBe(0);
    scroll.focus(); expect(document.activeElement).toBe(scroll);
    expect(getComputedStyle(scroll).overflow).toBe('auto');
    expect(parseFloat(getComputedStyle(scroll).maxHeight)).toBe(24 * parseFloat(getComputedStyle(document.documentElement).fontSize));
    expect(network.textContent).toBe('The Open Network with a complete provider network name');
    expect(getComputedStyle(network).whiteSpace).toBe('pre-wrap');
    expect(getComputedStyle(network).overflowWrap).toBe('anywhere');
    expect(host.querySelector('tbody tr:first-child td:nth-child(2)')!.textContent).toBe('9007199254740993.12345678');
  } finally { style.remove(); }
});

it('escapes provider names, network text and contract tooltips without creating markup or links', async () => {
  const data = inventory();
  data.Children![1].Children![0].Text = '<img src=x onerror=alert(1)>';
  data.Children![1].Children![3].Text = '<script>public-provider-text</script>';
  data.Children![1].Children![3].Tooltip = '<a href="https://example.invalid">Exact public identity</a>';
  await render(data);
  expect(host.querySelector('img,script,a')).toBeNull();
  expect(host.querySelector('tbody th')!.textContent).toBe('<img src=x onerror=alert(1)>');
  expect(host.querySelector('tbody td:nth-child(4)')!.textContent).toBe('<script>public-provider-text</script>');
  expect(host.querySelector('tbody td:nth-child(4)')!.getAttribute('title')).toBe('<a href="https://example.invalid">Exact public identity</a>');
});

it('updates known rows to honest unknown states without remounting a focused neighboring draft', async () => {
  const data = inventory(), emit = vi.fn();
  const page: Page = { ID: 'exchange', Title: 'Bybit Exchange', Nodes: [data, node('entry', 'field/freeDepositAmount', 'Deposit amount (BTC)', '1')] };
  await act(async () => { root.render(<PublicContent page={structuredClone(page)} emit={emit}/>); });
  const row = host.querySelector('tbody tr')!, input = host.querySelector('input')!, scroll = host.querySelector<HTMLElement>('.exchange-inventory-wrap')!;
  await act(async () => {
    input.focus(); Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value')!.set!.call(input, '0.125');
    input.dispatchEvent(new InputEvent('input', { bubbles: true, data: '0.125' }));
  });
  input.setSelectionRange(3, 3); scroll.scrollLeft = 84;
  data.Children![1].Children![1].Text = 'Not yet verified';
  data.Children![1].Children![4].Text = 'Unknown';
  await act(async () => { root.render(<PublicContent page={structuredClone(page)} emit={emit}/>); });
  expect(host.querySelector('tbody tr')).toBe(row);
  expect(row.querySelector('td:nth-child(2)')!.textContent).toBe('Not yet verified');
  expect(row.querySelector('td:nth-child(5)')!.textContent).toBe('Unknown');
  expect(host.querySelector('input')).toBe(input);
  expect(document.activeElement).toBe(input);
  expect(input.value).toBe('0.125'); expect(input.selectionStart).toBe(3);
  expect(host.querySelector('.exchange-inventory-wrap')).toBe(scroll); expect(scroll.scrollLeft).toBe(84);
  expect(emit.mock.calls).toEqual([['field/freeDepositAmount', '0.125']]);
});

it.each(['wrong-header', 'missing-column', 'duplicate-row', 'interactive-cell'])('retains the generic renderer for malformed %s inventory data', async malformed => {
  const data = inventory(), emit = vi.fn();
  if (malformed === 'wrong-header') data.Children![0].Children![0].Text = 'Unexpected asset heading';
  if (malformed === 'missing-column') data.Children![1].Children!.pop();
  if (malformed === 'duplicate-row') data.Children![2].ID = data.Children![1].ID;
  if (malformed === 'interactive-cell') data.Children![1].Children![5] = node('button', 'freeRefreshBalances', 'Refresh balances');
  await render(data, emit);
  expect(host.querySelector('table')).toBeNull();
  expect(host.textContent).toContain('9007199254740993.12345678');
  if (malformed === 'interactive-cell') {
    await act(async () => { host.querySelector('button')!.click(); });
    expect(emit.mock.calls).toEqual([['freeRefreshBalances']]);
  }
});

it('renders a header-only empty observation without inventing zero balances or available networks', async () => {
  const data = inventory(); data.Children = data.Children!.slice(0, 1);
  await render(data);
  expect(host.querySelector('table caption')!.textContent).toBe('Bybit assets and networks');
  expect(host.querySelector('tbody')!.children).toHaveLength(0);
  expect(host.textContent).not.toContain('Available');
});
