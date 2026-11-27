// @vitest-environment happy-dom
import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { PublicApp } from './PublicApp';
import { node, view } from './test-fixtures';
import type { Node, View, WalletEvent } from './types';

let root: Root | undefined;
let host: HTMLDivElement;
let push: (value: View) => void;
let sent: WalletEvent[];

function group(kind: 'row' | 'column', id: string, children: Node[]): Node {
  return { ...node(kind, id), Children: children };
}

function exchangeView(): View {
  const state = view();
  const account = node('combo', 'field/freeAccount', 'Network / source account', 'bitcoin-mainnet:0');
  account.Options = [{ ID: 'ethereum-mainnet:0', Text: 'Ethereum · Account 0' }, { ID: 'bitcoin-mainnet:0', Text: 'Bitcoin · Account 0' }];
  const asset = node('combo', 'field/freeAsset', 'Asset to deposit', 'bitcoin-mainnet:BTC');
  asset.Options = [{ ID: 'bitcoin-mainnet:BTC', Text: 'BTC' }];
  const amount = node('entry', 'field/freeDepositAmount', 'Deposit amount (BTC)', '1');
  amount.InputMode = 'decimal';
  const steps = group('row', 'exchangeSteps', ['Deposit', 'Funding → Unified', 'Swap', 'Unified → Funding', 'Withdraw'].map((text, index) => node('button', `wizardStep/${index + 1}`, text)));
  steps.Value = '1';
  const deposit = node('button', 'freeDeposit', 'Deposit');
  deposit.Disabled = true;
  state.Active = 'exchange';
  state.Pages = [{ ID: 'exchange', Title: 'Bybit Exchange', Nodes: [
    node('heading', '', 'Bybit Exchange'), steps,
    group('column', 'freeStablecoinBalances', [
      group('row', '', ['Asset', 'Funding available', 'Unified available'].map(text => node('label', '', text))),
      group('row', '', [node('label', '', 'USDT'), node('label', 'fundUSDT', '2'), node('label', '', '3')]),
      group('row', '', [node('label', '', 'USDC'), node('label', '', '4'), node('label', '', '5')]),
    ]),
    group('column', 'freeAutomaticObservations', [node('label', 'freeAutomaticStatus'), node('label', 'freeAutomaticDeposit', 'Reading the selected Bybit deposit address…')]),
    group('row', 'freeSourceSelection', [account, asset]),
    node('label', 'freeSourceUnavailable'),
    node('label', 'freeWalletAvailable', 'Wallet available: 0.75 BTC'),
    group('column', 'freeDepositObservation', []), amount, deposit,
  ] }];
  return state;
}

function find(state: View, id: string): Node {
  const walk = (nodes: Node[]): Node | undefined => {
    for (const candidate of nodes) {
      if (candidate.ID === id) return candidate;
      const nested = walk(candidate.Children || []);
      if (nested) return nested;
    }
  };
  const found = walk(state.Pages![0].Nodes!);
  if (!found) throw new Error(`Missing test node ${id}`);
  return found;
}

async function mount(state: View) {
  window.go = { webui: { PublicBridge: { Snapshot: async () => state, Event: vi.fn(async event => { sent.push(event); return true; }) } } };
  await act(async () => { root = createRoot(host); root.render(<PublicApp/>); });
}

async function update(state: View, edit: (state: View) => void): Promise<View> {
  // A coordinator push is fresh JSON, never the same object reference.
  const next = JSON.parse(JSON.stringify(state)) as View;
  edit(next);
  await act(async () => { push(next); });
  return next;
}

async function type(input: HTMLInputElement, value: string) {
  await act(async () => {
    input.focus();
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value')!.set!.call(input, value);
    input.dispatchEvent(new InputEvent('input', { bubbles: true, inputType: 'insertText', data: value }));
  });
}

beforeEach(() => {
  Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
  document.body.innerHTML = '';
  host = document.createElement('div'); document.body.append(host);
  sent = [];
  window.runtime = { EventsOn: vi.fn((name, callback) => {
    if (name === 'wallet:view') push = callback;
    return () => {};
  }) };
});

afterEach(async () => {
  if (root) await act(async () => { root!.unmount(); });
  root = undefined;
  delete window.go; delete window.runtime;
});

describe('Exchange read-only refresh continuity', () => {
  it.each(['0.12500', ''])('updates observations while retaining the focused %j draft, selection, caret and scroll', async draft => {
    let state = exchangeView();
    await mount(state);
    const amount = host.querySelector<HTMLInputElement>('[id="wallet-field/freeDepositAmount"]')!;
    const account = host.querySelector<HTMLSelectElement>('[id="wallet-field/freeAccount"]')!;
    const asset = host.querySelector<HTMLSelectElement>('[id="wallet-field/freeAsset"]')!;
    const main = host.querySelector('main')!;
    await type(amount, draft);
    const caret = Math.min(3, draft.length);
    amount.setSelectionRange(caret, caret);
    main.scrollTop = 287; main.scrollLeft = 13;
    const controls = [amount, account, asset];
    const observations = [...main.querySelectorAll('.exchange-balances-wrap, .content-card > .node-column')];
    const changed: MutationRecord[] = [];
    const observer = new MutationObserver(records => changed.push(...records));
    observer.observe(main, { subtree: true, attributes: true, characterData: true, childList: true });
    try {
      state = await update(state, next => {
        find(next, 'fundUSDT').Text = '8.125';
        find(next, 'freeAutomaticStatus').Text = 'Bybit connection verified.';
        find(next, 'freeAutomaticDeposit').Text = '';
        find(next, 'freeDepositObservation').Children = [node('address', 'freeDepositAddress', 'Bybit deposit address', 'bc1qpublicfixture')];
      });
      expect(host.querySelector('[id="wallet-field/freeDepositAmount"]')).toBe(amount);
      expect(host.querySelector('[id="wallet-field/freeAccount"]')).toBe(account);
      expect(host.querySelector('[id="wallet-field/freeAsset"]')).toBe(asset);
      expect(document.activeElement).toBe(amount);
      expect(amount.value).toBe(draft);
      expect([amount.selectionStart, amount.selectionEnd]).toEqual([caret, caret]);
      expect([account.value, asset.value]).toEqual(['bitcoin-mainnet:0', 'bitcoin-mainnet:BTC']);
      expect(host.querySelector('main')).toBe(main);
      expect([main.scrollTop, main.scrollLeft]).toEqual([287, 13]);
      expect(host.textContent).toContain('8.125');
      expect(host.textContent).toContain('Bybit connection verified.');
      expect(host.querySelector('code')!.textContent).toBe('bc1qpublicfixture');
      expect(changed.length).toBeGreaterThan(0);
      expect(changed.every(record => observations.some(observation => record.target === observation || observation.contains(record.target)))).toBe(true);
      // An observation push must neither replace an owning control subtree
      // nor write properties/attributes inside unrelated controls.
      expect(changed.some(record => controls.some(control => record.target === control || control.contains(record.target) || [...record.removedNodes].some(removed => removed === control || removed.contains(control))))).toBe(false);
      expect(sent.filter(event => event.ID !== 'activity')).toEqual([{ ID: 'field/freeDepositAmount', Value: draft }]);
      state = await update(state, next => { find(next, 'field/freeDepositAmount').Value = draft; });
      expect(amount.value).toBe(draft);
      expect(document.activeElement).toBe(amount);
      expect([amount.selectionStart, amount.selectionEnd]).toEqual([caret, caret]);
    } finally { observer.disconnect(); }
  });

  it('keeps a newly selected Bitcoin source through an unrelated push and then accepts its exact acknowledgement', async () => {
    let state = exchangeView();
    find(state, 'field/freeAccount').Value = 'ethereum-mainnet:0';
    find(state, 'field/freeAsset').Value = 'ethereum-mainnet:native';
    find(state, 'field/freeAsset').Options = [{ ID: 'ethereum-mainnet:native', Text: 'ETH' }];
    await mount(state);
    const account = host.querySelector<HTMLSelectElement>('[id="wallet-field/freeAccount"]')!;
    await act(async () => { account.focus(); account.value = 'bitcoin-mainnet:0'; account.dispatchEvent(new Event('change', { bubbles: true })); });
    state = await update(state, next => { find(next, 'fundUSDT').Text = '9'; });
    expect(host.querySelector('[id="wallet-field/freeAccount"]')).toBe(account);
    expect(account.value).toBe('bitcoin-mainnet:0');
    expect(document.activeElement).toBe(account);
    state = await update(state, next => {
      find(next, 'field/freeAccount').Value = 'bitcoin-mainnet:0';
      find(next, 'field/freeAsset').Value = 'bitcoin-mainnet:BTC';
      find(next, 'field/freeAsset').Options = [{ ID: 'bitcoin-mainnet:BTC', Text: 'BTC' }];
    });
    expect(host.querySelector('[id="wallet-field/freeAccount"]')).toBe(account);
    expect(account.value).toBe('bitcoin-mainnet:0');
    expect(host.querySelector<HTMLSelectElement>('[id="wallet-field/freeAsset"]')!.value).toBe('bitcoin-mainnet:BTC');
    expect(sent.filter(event => event.ID !== 'activity')).toEqual([{ ID: 'field/freeAccount', Value: 'bitcoin-mainnet:0' }]);
  });

  it('propagates authoritative disabled controls, validation, options and values after memoized observation pushes', async () => {
    let state = exchangeView();
    await mount(state);
    const amount = host.querySelector<HTMLInputElement>('[id="wallet-field/freeDepositAmount"]')!;
    const account = host.querySelector<HTMLSelectElement>('[id="wallet-field/freeAccount"]')!;
    const deposit = host.querySelector<HTMLButtonElement>('[data-action="freeDeposit"]')!;
    state = await update(state, next => { find(next, 'field/freeDepositAmount').Error = 'Available funds changed. Review the exact amount.'; });
    expect(amount.getAttribute('aria-invalid')).toBe('true');
    expect(host.querySelector('[role="alert"]')!.textContent).toBe('Available funds changed. Review the exact amount.');
    state = await update(state, next => { find(next, 'field/freeAccount').Options![1].Text = 'Bitcoin · Imported 1 / Account 0'; });
    expect(account.selectedOptions[0].textContent).toBe('Bitcoin · Imported 1 / Account 0');
    state = await update(state, next => { find(next, 'field/freeAccount').Options!.push({ ID: 'bitcoin-mainnet:1', Text: 'Bitcoin · Account 1' }); });
    expect(account.options).toHaveLength(3);
    state = await update(state, next => { find(next, 'field/freeAccount').Value = 'bitcoin-mainnet:1'; });
    expect(account.value).toBe('bitcoin-mainnet:1');
    state = await update(state, next => { find(next, 'field/freeDepositAmount').Value = '0.25'; });
    expect(amount.value).toBe('0.25');
    state = await update(state, next => { find(next, 'freeDeposit').Disabled = false; });
    expect(deposit.disabled).toBe(false);
    state = await update(state, next => { find(next, 'field/freeDepositAmount').Disabled = true; });
    expect(amount.disabled).toBe(true);
    state = await update(state, next => { find(next, 'field/freeAccount').Disabled = true; });
    expect(account.disabled).toBe(true);
    state = await update(state, next => { find(next, 'freeDeposit').Disabled = true; });
    expect(deposit.disabled).toBe(true);
    await act(async () => { deposit.click(); });
    expect(sent.filter(event => event.ID !== 'activity')).toEqual([]);
    state = await update(state, next => { find(next, 'field/freeDepositAmount').Error = ''; });
    expect(amount.getAttribute('aria-invalid')).toBeNull();
    expect(host.querySelector('[role="alert"]')).toBeNull();
    expect(host.querySelector('[id="wallet-field/freeDepositAmount"]')).toBe(amount);
    expect(host.querySelector('[id="wallet-field/freeAccount"]')).toBe(account);
    expect(host.querySelector('[data-action="freeDeposit"]')).toBe(deposit);
  });
});
