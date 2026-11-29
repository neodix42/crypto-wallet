// @vitest-environment happy-dom
import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { PublicContent } from './PublicApp';
import { node } from './test-fixtures';
import type { Node, Page } from './types';

let root: Root, host: HTMLDivElement;
beforeEach(() => { Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true }); host = document.createElement('div'); document.body.append(host); root = createRoot(host); });
afterEach(async () => { await act(async () => { root.unmount(); }); host.remove(); });
function market(): Node {
  const field = node('combo', 'field/freePair', 'Spot market', 'BTCUSDT');
  field.Options = [{ ID: 'BTCUSDT', Text: 'BTC / USDT · BTCUSDT' }, { ID: 'ETHUSDT', Text: 'ETH / USDT · ETHUSDT' }, { ID: 'BTCETH', Text: 'BTC / ETH · BTCETH' }, { ID: 'ZENUSDT', Text: 'ZEN / USDT · ZENUSDT' }];
  return field;
}

it('opens the full catalogue with no implicit search and only filters after text entry', async () => {
  const field = market(), emit = vi.fn(); field.ID = 'field/autoSwapMarket';
  await render(field, emit); await focus();
  expect(input().value).toBe('');
  expect([...host.querySelectorAll('[role="option"]')].map(option => option.textContent)).toEqual(field.Options!.map(option => option.Text));
  expect(host.textContent).toContain('4 Spot markets');
  await type('zen');
  expect(host.querySelectorAll('[role="option"]')).toHaveLength(1);
  await type('');
  expect(host.querySelectorAll('[role="option"]')).toHaveLength(4);
  expect(emit).not.toHaveBeenCalled();
});

it('distinguishes an unloaded catalogue from an unmatched search and fills an open unfiltered list when markets arrive', async () => {
  const field = market(), options = field.Options, emit = vi.fn();
  field.ID = 'field/autoSwapMarket'; field.Options = []; field.Value = '';
  await render(field, emit); await focus();
  expect(host.textContent).toContain('Spot markets are not loaded. Refresh Spot markets.');
  expect(host.textContent).not.toContain('No markets match your search.');
  field.Options = options;
  await render(field, emit);
  expect(input().value).toBe('');
  expect(host.querySelectorAll('[role="option"]')).toHaveLength(4);
  expect(emit).not.toHaveBeenCalled();
});

it('uses the same searchable market list in Automatic Swap with independent Buy/Sell and deposit amount', async () => {
  const field = market(), emit = vi.fn(), submitted = vi.fn(); field.ID = 'field/autoSwapMarket';
  const side = node('combo', 'field/autoSwapSide', 'Buy / Sell', 'Buy'); side.Options = [{ ID: 'Buy', Text: 'Buy' }, { ID: 'Sell', Text: 'Sell' }];
  const automatic: Page = { ID: 'exchange', Title: 'Automatic Swap', Nodes: [field, side, node('entry', 'field/autoSwapAmount', 'Amount to send (USDT)', '10.25')] };
  await act(async () => root.render(<form onSubmit={event => { event.preventDefault(); submitted(); }}><PublicContent page={automatic} emit={emit}/></form>));
  expect(input().id).toBe('wallet-field/autoSwapMarket');
  await focus(); await type('zen/usdt');
  expect([...host.querySelectorAll('[role="option"]')].map(option => option.textContent)).toEqual(['ZEN / USDT · ZENUSDT']);
  await key('Enter');
  expect(emit.mock.calls).toEqual([['field/autoSwapMarket', 'ZENUSDT']]);
  const direction = host.querySelector<HTMLSelectElement>('[id="wallet-field/autoSwapSide"]')!;
  await act(async () => { direction.value = 'Sell'; direction.dispatchEvent(new Event('change', { bubbles: true })); });
  expect(emit.mock.calls.at(-1)).toEqual(['field/autoSwapSide', 'Sell']);
  expect(host.querySelector<HTMLInputElement>('[id="wallet-field/autoSwapAmount"]')!.value).toBe('10.25');
  expect(submitted).not.toHaveBeenCalled();
});

it('preserves the Automatic Swap search through observations and rejects selections after its flow locks', async () => {
  const field = market(), emit = vi.fn(); field.ID = 'field/autoSwapMarket';
  const renderAutomatic = async () => { await act(async () => root.render(<PublicContent page={{ ID: 'exchange', Title: 'Automatic Swap', Nodes: [structuredClone(field)] }} emit={emit}/>)); };
  await renderAutomatic(); await focus(); await type('eth');
  const control = input(); control.setSelectionRange(1, 1);
  field.Tooltip = 'Fresh complete catalogue'; await renderAutomatic();
  expect(input()).toBe(control); expect(control.value).toBe('eth'); expect(control.selectionStart).toBe(1); expect(document.activeElement).toBe(control);
  const old = host.querySelector<HTMLElement>('[role="option"]')!;
  field.Disabled = true; await renderAutomatic();
  await act(async () => old.click());
  expect(control.disabled).toBe(true); expect(host.querySelector('[role="listbox"]')).toBeNull(); expect(emit).not.toHaveBeenCalled();
});
function page(field: Node, amount = '1.25'): Page {
  const side = node('combo', 'field/freeSpotSide', 'Direction', 'Sell'); side.Options = [{ ID: 'Buy', Text: 'Buy' }, { ID: 'Sell', Text: 'Sell' }];
  return { ID: 'exchange', Title: 'Exchange', Nodes: [field, side, node('entry', 'field/freeTradeAmount', 'Amount to spend', amount)] };
}
async function render(field: Node, emit: (id: string, value?: string) => void, amount = '1.25', submitted = vi.fn()) {
  await act(async () => { root.render(<form onSubmit={event => { event.preventDefault(); submitted(); }}><PublicContent page={structuredClone(page(field, amount))} emit={emit}/></form>); });
}
function input(): HTMLInputElement { return host.querySelector('[role="combobox"]')!; }
async function focus() { await act(async () => { input().focus(); }); }
async function type(value: string) {
  await act(async () => { Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value')!.set!.call(input(), value); input().dispatchEvent(new InputEvent('input', { bubbles: true, data: value })); });
}
async function key(value: string): Promise<KeyboardEvent> {
  const event = new KeyboardEvent('keydown', { key: value, bubbles: true, cancelable: true });
  await act(async () => { input().dispatchEvent(event); }); return event;
}
async function choose(label: string) {
  const option = [...host.querySelectorAll('[role="option"]')].find(option => option.textContent === label)!;
  expect(option).toBeDefined();
  await act(async () => { (option as HTMLElement).click(); });
}

it('searches every returned venue market independently of wallet assets and emits only its exact symbol', async () => {
  const field = market(), emit = vi.fn(); await render(field, emit); await focus();
  expect(input().getAttribute('aria-autocomplete')).toBe('list'); expect(input().getAttribute('aria-expanded')).toBe('true');
  expect(host.querySelectorAll('[role="option"]')).toHaveLength(4);
  await type('zen/usdt');
  expect([...host.querySelectorAll('[role="option"]')].map(option => option.textContent)).toEqual(['ZEN / USDT · ZENUSDT']);
  await choose('ZEN / USDT · ZENUSDT');
  expect(emit.mock.calls).toEqual([['field/freePair', 'ZENUSDT']]);
  expect(input().getAttribute('aria-expanded')).toBe('false'); expect(document.activeElement).toBe(input());
  // Until Go acknowledges it, the closed control reflects the current exact
  // coordinator selection rather than pretending the requested one succeeded.
  expect(input().value).toBe('BTC / USDT · BTCUSDT');
  field.Value = 'ZENUSDT'; await render(field, emit);
  expect(input().value).toBe('ZEN / USDT · ZENUSDT');
  expect(host.querySelector<HTMLInputElement>('[id="wallet-field/freeTradeAmount"]')!.value).toBe('1.25');
});

it('supports exact keyboard choices and an independent Buy/Sell selector without submitting a form', async () => {
  const field = market(), emit = vi.fn(), submitted = vi.fn(); await render(field, emit, '1.25', submitted); await focus(); await type('eth');
  expect(input().getAttribute('aria-activedescendant')).toBe(host.querySelector('[role="option"]')!.id);
  await key('ArrowDown');
  const active = document.getElementById(input().getAttribute('aria-activedescendant')!)!;
  expect(active.textContent).toBe('BTC / ETH · BTCETH');
  expect((await key('Enter')).defaultPrevented).toBe(true);
  expect(emit.mock.calls).toEqual([['field/freePair', 'BTCETH']]); expect(submitted).not.toHaveBeenCalled();
  const side = host.querySelector<HTMLSelectElement>('[id="wallet-field/freeSpotSide"]')!;
  await act(async () => { side.value = 'Buy'; side.dispatchEvent(new Event('change', { bubbles: true })); });
  expect(emit.mock.calls.at(-1)).toEqual(['field/freeSpotSide', 'Buy']);
  expect(submitted).not.toHaveBeenCalled();
});

it('preserves the query, focus, caret and adjacent amount draft through unrelated observations and delayed acknowledgements', async () => {
  const field = market(), emit = vi.fn(); await render(field, emit); await focus(); await type('btc');
  const control = input(); control.setSelectionRange(1, 1);
  field.Tooltip = 'A fresh catalogue observation with unchanged markets';
  await render(field, emit);
  expect(input()).toBe(control); expect(document.activeElement).toBe(control); expect(control.value).toBe('btc'); expect(control.selectionStart).toBe(1);
  field.Value = 'ETHUSDT'; await render(field, emit);
  expect(input()).toBe(control); expect(document.activeElement).toBe(control); expect(control.value).toBe('btc'); expect(control.selectionStart).toBe(1);
  expect(document.getElementById(control.getAttribute('aria-describedby')!)!.textContent).toBe('Selected market: ETH / USDT · ETHUSDT');
  expect(emit).not.toHaveBeenCalled();
  expect(host.querySelector<HTMLInputElement>('[id="wallet-field/freeTradeAmount"]')!.value).toBe('1.25');
  // A deliberate Go reset of the amount remains authoritative.
  await render(field, emit, '');
  expect(host.querySelector<HTMLInputElement>('[id="wallet-field/freeTradeAmount"]')!.value).toBe('');
  expect(control.value).toBe('btc');
});

it('drops an old active choice after a catalogue replacement rather than choosing the new first result under Enter', async () => {
  const field = market(), emit = vi.fn(); await render(field, emit); await focus(); await type('eth');
  const old = host.querySelector<HTMLElement>('[role="option"]')!;
  field.Options = [{ ID: 'ETHBTC', Text: 'ETH / BTC · ETHBTC' }]; field.Value = '';
  await render(field, emit);
  expect(input().value).toBe('eth'); expect(input().getAttribute('aria-activedescendant')).toBeNull();
  await act(async () => { old.click(); }); await key('Enter');
  expect(emit).not.toHaveBeenCalled();
  await key('ArrowDown'); await key('Enter');
  expect(emit.mock.calls).toEqual([['field/freePair', 'ETHBTC']]);
});

it('closes a disabled or ambiguous market list and rejects stale option clicks without changing the amount', async () => {
  const field = market(), emit = vi.fn(); await render(field, emit); await focus(); await type('zen');
  const old = host.querySelector<HTMLElement>('[role="option"]')!, control = input();
  field.Disabled = true; await render(field, emit);
  expect(input()).toBe(control); expect(control.disabled).toBe(true); expect(host.querySelector('[role="listbox"]')).toBeNull();
  await act(async () => { old.click(); }); expect(emit).not.toHaveBeenCalled();
  field.Disabled = false; field.Options = [field.Options![0], { ...field.Options![0], Text: 'Conflicting public market identity' }]; await render(field, emit);
  expect(control.disabled).toBe(true); expect(control.getAttribute('aria-invalid')).toBe('true');
  expect(host.querySelector<HTMLInputElement>('[id="wallet-field/freeTradeAmount"]')!.value).toBe('1.25');
  expect(emit).not.toHaveBeenCalled();
});

it('keeps a removed canonical symbol explicitly unavailable without silently selecting another market', async () => {
  const field = market(), emit = vi.fn(); await render(field, emit);
  field.Options = [{ ID: 'ZENUSDT', Text: 'ZEN / USDT · ZENUSDT' }]; await render(field, emit);
  expect(input().value).toBe(''); expect(input().placeholder).toBe('Selected market unavailable');
  expect(input().getAttribute('aria-invalid')).toBe('true');
  await focus(); await key('Enter'); expect(emit).not.toHaveBeenCalled();
  await key('ArrowDown'); await key('Enter'); expect(emit.mock.calls).toEqual([['field/freePair', 'ZENUSDT']]);
});

it('orders rapid different selections and does not turn an older acknowledgement into an edit of a newer query', async () => {
  const field = market(), emit = vi.fn(); await render(field, emit); await focus(); await type('zen'); await choose('ZEN / USDT · ZENUSDT');
  await key('ArrowDown'); await type('btcusdt'); await choose('BTC / USDT · BTCUSDT');
  expect(emit.mock.calls).toEqual([['field/freePair', 'ZENUSDT'], ['field/freePair', 'BTCUSDT']]);
  await key('ArrowDown'); await type('eth'); const control = input(); control.setSelectionRange(1, 1);
  field.Value = 'ZENUSDT'; await render(field, emit);
  field.Value = 'BTCUSDT'; await render(field, emit);
  expect(input()).toBe(control); expect(document.activeElement).toBe(control); expect(control.value).toBe('eth'); expect(control.selectionStart).toBe(1);
  expect(emit).toHaveBeenCalledTimes(2);
});

it('treats unmatched text, Escape, Tab and an already selected exact option as presentation only', async () => {
  const field = market(), emit = vi.fn(), submitted = vi.fn(); await render(field, emit, '1.25', submitted); await focus(); await type('not-a-market');
  expect(host.querySelector('[role="option"]')).toBeNull(); expect(host.textContent).toContain('No markets match your search.');
  await key('Enter'); expect(emit).not.toHaveBeenCalled(); expect(submitted).not.toHaveBeenCalled();
  expect((await key('Escape')).defaultPrevented).toBe(true); expect(host.querySelector('[role="listbox"]')).toBeNull();
  await key('ArrowDown'); await type('btcusdt'); await choose('BTC / USDT · BTCUSDT'); expect(emit).not.toHaveBeenCalled();
  await key('ArrowDown'); expect((await key('Tab')).defaultPrevented).toBe(false); expect(host.querySelector('[role="listbox"]')).toBeNull();
});

it('searches beyond the visible first rows of a complete large venue catalogue without ticker parsing', async () => {
  const field = market(), emit = vi.fn(); field.Value = '';
  field.Options = Array.from({ length: 1500 }, (_, index) => ({ ID: 'OPAQUE' + index, Text: `COIN${index} / USDT · actual-market-${index}` }));
  await render(field, emit); await focus(); await type('coin1499/usdt');
  expect(host.querySelectorAll('[role="option"]')).toHaveLength(1);
  await key('Enter'); expect(emit.mock.calls).toEqual([['field/freePair', 'OPAQUE1499']]);
});

it('matches the exact opaque symbol case-insensitively even when the human label contains only the separated base and quote', async () => {
  const field = market(), emit = vi.fn(); field.Options = [{ ID: 'BTCUSDT', Text: 'BTC / USDT' }, { ID: 'BTCETH', Text: 'BTC / ETH' }];
  await render(field, emit); await focus(); await type('btceth');
  expect([...host.querySelectorAll('[role="option"]')].map(option => option.textContent)).toEqual(['BTC / ETH']);
  await key('Enter'); expect(emit.mock.calls).toEqual([['field/freePair', 'BTCETH']]);
});

it('escapes labels and never emits search text or an oversized/NUL query as a market choice', async () => {
  const field = market(), emit = vi.fn(); field.Options![3].Text = '<img src=x onerror=alert(1)> ZEN';
  await render(field, emit); await focus(); await type('zen');
  expect(host.querySelector('img')).toBeNull(); expect(host.querySelector('[role="option"]')!.textContent).toBe('<img src=x onerror=alert(1)> ZEN');
  await type('x'.repeat(4097)); expect(input().value).toBe('zen');
  await type('bad\0query'); expect(input().value).toBe('zen');
  expect(emit).not.toHaveBeenCalled();
});
