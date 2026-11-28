// @vitest-environment happy-dom
import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { PublicContent, PublicNode } from './PublicApp';
import { node } from './test-fixtures';
import type { Page } from './types';

let root: Root, host: HTMLDivElement;
beforeEach(() => { Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true }); host = document.createElement('div'); document.body.append(host); root = createRoot(host); });
afterEach(async () => { await act(async () => { root.unmount(); }); host.remove(); });

it.each(['exchangeConnection', 'exchangeDeposit', 'exchangeInventory', 'exchangeDepositMax', 'spotCatalogue', 'spotMarket', 'transferOptions/FUND', 'transferOptions/UNIFIED'])('does not display the retired %s observation button, gear or automatic detail paragraph', async scope => {
  const status = node('label', 'observationStatus/' + scope, 'Read observation', 'loading'), emit = vi.fn();
  for (const state of ['idle', 'loading', 'ready', 'error']) {
    status.Value = state;
    status.Tooltip = '<script>untrusted detail</script>\nLong safe provider error. '.repeat(100);
    await act(async () => { root.render(<PublicNode node={structuredClone(status)} emit={emit}/>); });
    expect(host.childElementCount).toBe(0);
    expect(host.querySelector('button,svg,[role="tooltip"],script,[data-observation]')).toBeNull();
    expect(host.textContent).toBe('');
  }
  expect(emit).not.toHaveBeenCalled();
});

it('keeps the amount DOM, draft, focus and caret stable when retired observation states change', async () => {
  const status = node('label', 'observationStatus/spotCatalogue', 'Spot markets', 'loading'), amount = node('entry', 'field/freeTradeAmount', 'Amount', '1');
  const page: Page = { ID: 'exchange', Title: 'Exchange', Nodes: [status, amount] }, emit = vi.fn();
  await act(async () => { root.render(<PublicContent page={structuredClone(page)} emit={emit}/>); });
  const input = host.querySelector('input')!;
  await act(async () => { input.focus(); Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value')!.set!.call(input, '0.125'); input.dispatchEvent(new InputEvent('input', { bubbles: true, data: '0.125' })); });
  input.setSelectionRange(2, 2);
  status.Value = 'error'; status.Tooltip = 'The public catalogue is temporarily unavailable. '.repeat(80);
  await act(async () => { root.render(<PublicContent page={structuredClone(page)} emit={emit}/>); });
  expect(host.querySelector('input')).toBe(input); expect(document.activeElement).toBe(input);
  expect(input.value).toBe('0.125'); expect(input.selectionStart).toBe(2);
  expect(host.querySelector('button,svg,.node-label,[role="tooltip"]')).toBeNull();
  expect(host.textContent).not.toContain('temporarily unavailable');
  expect(emit.mock.calls).toEqual([['field/freeTradeAmount', '0.125']]);
});
