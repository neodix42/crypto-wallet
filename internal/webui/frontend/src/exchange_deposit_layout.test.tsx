// @vitest-environment happy-dom
import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { readFileSync } from 'node:fs';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { PublicContent, PublicNode } from './PublicApp';
import { node } from './test-fixtures';
import type { Node, Page } from './types';

let root: Root, host: HTMLDivElement, style: HTMLStyleElement;
beforeEach(() => { Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true }); host = document.createElement('div'); document.body.append(host); root = createRoot(host); style = document.createElement('style'); style.textContent = readFileSync('src/styles.css', 'utf8'); document.head.append(style); });
afterEach(async () => { await act(async () => { root.unmount(); }); host.remove(); style.remove(); });
function amountRow(): Node {
  const row = node('row', 'freeDepositAmountRow');
  row.Children = [node('entry', 'field/freeDepositAmount', 'Deposit amount (ETH)', '0.25'), node('button', 'freeDeposit', 'Deposit'), node('button', 'freeDepositMax', 'Deposit max (…)')];
  return row;
}

it('keeps a narrow amount, Deposit on its right and Max together while exact values and hidden observations change', async () => {
  const row = amountRow(), status = node('label', 'observationStatus/exchangeDepositMax', 'Deposit maximum', 'loading');
  const page: Page = { ID: 'exchange', Title: 'Exchange', Nodes: [status, row] }, emit = vi.fn();
  await act(async () => { root.render(<PublicContent page={structuredClone(page)} emit={emit}/>); });
  const container = host.querySelector('.exchange-deposit-amount')!, field = container.querySelector('label')!, input = field.querySelector('input')!, deposit = container.querySelector('[data-action="freeDeposit"]')!, maximum = container.querySelector('[data-action="freeDepositMax"]')!;
  expect(getComputedStyle(container).display).toBe('flex'); expect(getComputedStyle(container).flexWrap).toBe('wrap'); expect(getComputedStyle(container).alignItems).toBe('flex-end');
  expect(getComputedStyle(field).flexBasis).toBe('18rem');
  expect([...container.children]).toEqual([field, deposit, maximum]);
  input.focus(); input.setSelectionRange(2, 2);
  for (const [state, value] of [['ready', '12345678901234567890.123456789012345678'], ['error', '…'], ['loading', '0.000000000000000001']]) {
    row.Children![2].Text = 'Deposit max (' + value + ')'; row.Children![2].Tooltip = 'Full exact amount and native fee reserve calculation.';
    status.Value = state; status.Tooltip = 'Safe automatic detail. '.repeat(100);
    await act(async () => { root.render(<PublicContent page={structuredClone(page)} emit={emit}/>); });
    expect(host.querySelector('.exchange-deposit-amount')).toBe(container); expect(container.querySelector('input')).toBe(input);
    expect([...container.children]).toEqual([field, deposit, maximum]);
    expect(getComputedStyle(field).flexBasis).toBe('18rem');
    expect(maximum.textContent).toBe(row.Children![2].Text); expect(maximum.getAttribute('aria-label')).toBe(row.Children![2].Text);
    expect(maximum.getAttribute('title')).toContain(row.Children![2].Text);
    const text = maximum.querySelector('.deposit-max-label')!;
    expect(getComputedStyle(text).whiteSpace).toBe('nowrap'); expect(getComputedStyle(text).textOverflow).toBe('ellipsis'); expect(getComputedStyle(text).overflow).toBe('hidden');
    expect(host.querySelector('.observation-status,[role="tooltip"]')).toBeNull(); expect(host.textContent).not.toContain('Safe automatic detail.');
    expect(document.activeElement).toBe(input); expect(input.value).toBe('0.25'); expect(input.selectionStart).toBe(2);
  }
  await act(async () => { (maximum as HTMLButtonElement).click(); }); expect(emit.mock.calls).toEqual([['freeDepositMax']]);
  await act(async () => { (deposit as HTMLButtonElement).click(); }); expect(emit.mock.calls.at(-1)).toEqual(['freeDeposit']);
});

it('places one complete error below all three controls and retains the accessible amount description', async () => {
  const row = amountRow(), emit = vi.fn(); row.Children![0].Error = 'Enter an exact positive decimal amount within the verified balance.';
  await act(async () => { root.render(<PublicNode node={structuredClone(row)} emit={emit}/>); });
  const container = host.querySelector('.exchange-deposit-amount')!, input = container.querySelector('input')!, deposit = container.querySelector('[data-action="freeDeposit"]')!, maximum = container.querySelector('[data-action="freeDepositMax"]')!, error = container.querySelector('[role="alert"]')!;
  expect(container.children[1]).toBe(deposit); expect(container.children[2]).toBe(maximum); expect(container.children[3]).toBe(error);
  expect(container.querySelector('label [role="alert"]')).toBeNull(); expect(container.querySelectorAll('[role="alert"]')).toHaveLength(1);
  expect(input.getAttribute('aria-describedby')).toBe(error.id); expect(error.textContent).toBe(row.Children![0].Error);
  expect(getComputedStyle(error).flexBasis).toBe('100%');
  row.Children![0].Error = ''; row.Children![0].Value = '0.5'; row.Children![2].Disabled = true;
  await act(async () => { root.render(<PublicNode node={structuredClone(row)} emit={emit}/>); });
  expect(container.querySelector('input')).toBe(input); expect(container.children[1]).toBe(deposit); expect(container.children[2]).toBe(maximum); expect(container.children).toHaveLength(3);
  expect(input.getAttribute('aria-describedby')).toBeNull(); expect(input.value).toBe('0.5');
  await act(async () => { (maximum as HTMLButtonElement).click(); }); expect(emit).not.toHaveBeenCalled();
});

it('keeps malformed Deposit rows in the ordinary renderer without hiding their original controls', async () => {
  const row = amountRow(), emit = vi.fn(); row.Children![0].ID = 'field/foreignAmount'; row.Children![0].Error = 'Original public validation';
  await act(async () => { root.render(<PublicNode node={row} emit={emit}/>); });
  expect(host.querySelector('.exchange-deposit-amount')).toBeNull(); expect(host.querySelector('input')).not.toBeNull();
  expect(host.querySelector('[role="alert"]')!.textContent).toBe('Original public validation');
  await act(async () => { host.querySelector<HTMLButtonElement>('[data-action="freeDepositMax"]')!.click(); }); expect(emit.mock.calls).toEqual([['freeDepositMax']]);
});

it('still understands an older amount and Max snapshot without inventing a Deposit action', async () => {
  const row = amountRow(); row.Children!.splice(1, 1);
  await act(async () => { root.render(<PublicNode node={row} emit={vi.fn()}/>); });
  expect(host.querySelector('.exchange-deposit-amount')).not.toBeNull();
  expect(host.querySelector('[data-action="freeDeposit"]')).toBeNull();
  expect(host.querySelectorAll('button')).toHaveLength(1);
});
