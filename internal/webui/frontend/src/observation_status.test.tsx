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
beforeEach(() => { Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true }); host = document.createElement('div'); document.body.append(host); root = createRoot(host); });
afterEach(async () => { await act(async () => { root.unmount(); }); host.remove(); vi.restoreAllMocks(); });
async function render(status: Node, emit = vi.fn()) { await act(async () => { root.render(<PublicNode node={structuredClone(status)} emit={emit}/>); }); }

it('keeps one fixed status box through idle, loading, ready and long automatic errors', async () => {
  const style = document.createElement('style'); style.textContent = styles; document.head.append(style);
  const status = node('label', 'observationStatus/exchangeDeposit', 'Deposit address', 'idle'), emit = vi.fn();
  try {
    await render(status, emit);
    const button = host.querySelector('button')!, box = host.querySelector('.observation-status')!;
    for (const state of ['idle', 'loading', 'ready', 'error', 'unrecognized-public-state']) {
      status.Value = state; status.Tooltip = 'Full safe public provider detail. '.repeat(100);
      await render(status, emit);
      expect(host.querySelector('button')).toBe(button);
      expect(host.querySelector('.observation-status')).toBe(box);
      expect([getComputedStyle(box).width, getComputedStyle(box).height]).toEqual(['38px', '38px']);
      expect([getComputedStyle(button).width, getComputedStyle(button).height]).toEqual(['38px', '38px']);
      expect(host.querySelector('.node-label,[role="tooltip"]')).toBeNull();
      expect(host.textContent).not.toContain('Full safe public provider detail.');
      expect(host.querySelector('[role="status"]')!.textContent).toContain('Deposit address:');
    }
    expect(button.getAttribute('aria-label')).toBe('Deposit address: Unavailable');
    expect(host.textContent).not.toContain('unrecognized-public-state');
    expect(emit).not.toHaveBeenCalled();
    // This accessibility rule must turn the actual gear animation off for a
    // user who requests reduced motion; the state label remains available.
    expect([...style.sheet!.cssRules].some(rule => rule instanceof CSSMediaRule && rule.conditionText.includes('prefers-reduced-motion') && [...rule.cssRules].some(child => child.cssText.includes('.observation-status.loading .observation-gear') && child.cssText.includes('animation: none')))).toBe(true);
  } finally { style.remove(); }
});

it.each(['exchangeConnection', 'exchangeInventory', 'exchangeDepositMax', 'spotCatalogue'])('provides complete escaped %s details by hover and focus without coordinator actions', async scope => {
  const status = node('label', 'observationStatus/' + scope, 'Read observation', 'error'), emit = vi.fn();
  status.Tooltip = '<script>public detail</script>\nExact public code: EXCHANGE_READ_COIN_METADATA_IDENTITY';
  await render(status, emit);
  const container = host.querySelector('.observation-status')!, button = host.querySelector('button')!;
  await act(async () => { container.dispatchEvent(new MouseEvent('mouseover', { bubbles: true })); });
  let tooltip = host.querySelector('[role="tooltip"]')!;
  expect(tooltip.textContent).toBe(status.Tooltip); expect(tooltip.querySelector('script')).toBeNull();
  expect(button.getAttribute('aria-describedby')).toBe(tooltip.id);
  await act(async () => { container.dispatchEvent(new MouseEvent('mouseout', { bubbles: true, relatedTarget: document.body })); });
  expect(host.querySelector('[role="tooltip"]')).toBeNull();
  await act(async () => { button.focus(); });
  tooltip = host.querySelector('[role="tooltip"]')!;
  expect(tooltip.textContent).toBe(status.Tooltip);
  await act(async () => { button.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true })); });
  expect(host.querySelector('[role="tooltip"]')).toBeNull(); expect(document.activeElement).toBe(button);
  await act(async () => { button.click(); });
  expect(host.querySelector('[role="tooltip"]')!.textContent).toBe(status.Tooltip);
  await act(async () => { document.body.dispatchEvent(new PointerEvent('pointerdown', { bubbles: true })); });
  expect(host.querySelector('[role="tooltip"]')).toBeNull(); expect(emit).not.toHaveBeenCalled();
});

it('bounds the details to a small viewport and dismisses stale popup geometry after page scrolling', async () => {
  vi.spyOn(window, 'innerWidth', 'get').mockReturnValue(500); vi.spyOn(window, 'innerHeight', 'get').mockReturnValue(600);
  const status = node('label', 'observationStatus/exchangeInventory', 'Assets', 'error'); status.Tooltip = 'Complete safe observation details';
  await render(status);
  vi.spyOn(host.querySelector('.observation-status')!, 'getBoundingClientRect').mockReturnValue({ x: 450, y: 540, left: 450, right: 488, top: 540, bottom: 578, width: 38, height: 38, toJSON() {} });
  await act(async () => { host.querySelector('button')!.focus(); });
  const tooltip = host.querySelector<HTMLElement>('[role="tooltip"]')!;
  expect(tooltip.style.left).toBe('16px'); expect(tooltip.style.transform).toBe('translateY(-100%)');
  expect(parseFloat(tooltip.style.top)).toBeLessThanOrEqual(540); expect(parseFloat(tooltip.style.maxHeight)).toBeLessThanOrEqual(320);
  await act(async () => { document.dispatchEvent(new Event('scroll', { bubbles: true })); });
  expect(host.querySelector('[role="tooltip"]')).toBeNull();
});

it('changes only the status observation while a nearby amount remains focused with its caret and draft', async () => {
  const status = node('label', 'observationStatus/spotCatalogue', 'Spot markets', 'loading'), amount = node('entry', 'field/freeTradeAmount', 'Amount', '1');
  const page: Page = { ID: 'exchange', Title: 'Exchange', Nodes: [status, amount] }, emit = vi.fn();
  await act(async () => { root.render(<PublicContent page={structuredClone(page)} emit={emit}/>); });
  const input = host.querySelector('input')!;
  await act(async () => { input.focus(); Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value')!.set!.call(input, '0.125'); input.dispatchEvent(new InputEvent('input', { bubbles: true, data: '0.125' })); });
  input.setSelectionRange(2, 2);
  status.Value = 'error'; status.Tooltip = 'The public catalogue is temporarily unavailable. Try refreshing Spot markets.';
  await act(async () => { root.render(<PublicContent page={structuredClone(page)} emit={emit}/>); });
  expect(host.querySelector('input')).toBe(input); expect(document.activeElement).toBe(input);
  expect(input.value).toBe('0.125'); expect(input.selectionStart).toBe(2);
  expect(host.querySelector('.node-label,[role="tooltip"]')).toBeNull();
  expect(host.querySelector('button')!.getAttribute('aria-label')).toBe('Spot markets: Unavailable');
  expect(emit.mock.calls).toEqual([['field/freeTradeAmount', '0.125']]);
});
