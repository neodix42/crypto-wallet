// @vitest-environment happy-dom
import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { PublicApp } from './PublicApp';
import { node, view } from './test-fixtures';
import type { Node, Page, View, WalletEvent } from './types';

let root: Root | undefined;
let host: HTMLDivElement;
let push: (value: View) => void;
let sent: WalletEvent[];

function group(kind: 'row' | 'column', id: string, children: Node[]): Node {
  return { ...node(kind, id), Children: children };
}

const amountFields = ['freeDepositAmount', 'freeMoveAmount', 'freeTradeAmount', 'freeReturnAmount', 'freeWithdrawAmount'];

function exchangeView(step = 1, networksLoaded = false): View {
  const state = view();
  const account = node('combo', 'field/freeAccount', 'Network / source account', 'bitcoin-mainnet:0');
  account.Options = [{ ID: 'ethereum-mainnet:0', Text: 'Ethereum · Account 0' }, { ID: 'bitcoin-mainnet:0', Text: 'Bitcoin · Account 0' }];
  const asset = node('combo', 'field/freeAsset', 'Asset to deposit', 'bitcoin-mainnet:BTC');
  asset.Options = [{ ID: 'bitcoin-mainnet:BTC', Text: 'BTC' }];
  const amount = node('entry', 'field/' + amountFields[step - 1], 'Amount (BTC)', '1');
  amount.InputMode = 'decimal';
  const steps = group('row', 'exchangeSteps', ['Deposit', 'Funding → Unified', 'Swap', 'Unified → Funding', 'Withdraw'].map((text, index) => node('button', `wizardStep/${index + 1}`, text)));
  steps.Value = String(step);
  const deposit = node('button', 'freeDeposit', 'Deposit');
  deposit.Disabled = true;
  const connection = node('label', 'observationStatus/exchangeConnection', 'Connection', 'idle');
  const address = node('label', 'observationStatus/exchangeDeposit', 'Deposit address', 'loading');
  address.Tooltip = 'Reading the selected Bybit deposit address.';
  const inventoryStatus = node('label', 'observationStatus/exchangeInventory', 'Assets', 'ready');
  inventoryStatus.Tooltip = 'Assets held in Bybit Funding and Unified.';
  state.Active = 'exchange';
  state.Pages = [{ ID: 'exchange', Title: 'Bybit Exchange', Nodes: [
    node('heading', '', 'Bybit Exchange'), steps,
    ...(step !== 1 ? [node('button', 'freeRefreshBalances', 'Refresh balances')] : []),
    group('column', 'freeAutomaticObservations', [connection, address]),
    ...(step === 1 ? [group('row', 'freeSourceSelection', [account, asset])] : []),
    node('label', 'freeSourceUnavailable'),
    node('label', 'freeWalletAvailable', 'Wallet available: 0.75 BTC'),
    group('column', 'freeDepositObservation', []),
    ...(step === 1 ? [group('row', 'freeDepositAmountRow', [amount, deposit])] : [amount, deposit]),
    group('column', 'freeExchangeInventory', [
      inventoryStatus,
      node('check', 'field/freeShowZeroBalances', 'Show zero balances', 'false'),
      ...(step === 1 ? [node('button', 'freeRefreshBalances', 'Refresh balances')] : []),
      group('column', 'freeExchangeBalancesTable', [
        group('row', '', ['Asset', 'Funding balance', 'Unified balance'].map(text => node('label', '', text))),
        group('row', 'freeBalance/BTC', [node('label', '', 'BTC'), node('label', 'fundBTC', '0.75'), node('label', 'unifiedBTC', '0.25')]),
        group('row', 'freeBalance/ETH', [node('label', '', 'ETH'), node('label', 'fundETH', '1.5'), node('label', 'unifiedETH', '2.5')]),
        group('row', 'freeBalance/USDT', [node('label', '', 'USDT'), node('label', 'fundUSDT', '2'), node('label', '', '3')]),
      ]),
      ...([1, 5].includes(step) ? [node('button', 'freeLoadInventory', networksLoaded ? 'Refresh Bybit assets and networks' : 'Load Bybit assets and networks')] : []),
      ...(networksLoaded && [1, 5].includes(step) ? [group('column', 'freeExchangeInventoryTable', [
        group('row', '', ['Asset', 'Funding balance', 'Unified balance', 'Network', 'Deposit', 'Withdrawal'].map(text => node('label', '', text))),
        group('row', 'freeInventory/BTC/0', [node('label', '', 'BTC'), node('label', '', '0.75'), node('label', '', '0.25'), node('label', '', 'Bitcoin Mainnet'), node('label', '', 'Available'), node('label', '', 'Available')]),
      ])] : []),
    ]),
  ] }];
  if (step === 3 || step === 5) {
    const balances = find(state, 'freeExchangeBalancesTable');
    balances.Children = balances.Children!.map(row => ({ ...row, Children: [row.Children![0], row.Children![step === 3 ? 2 : 1]] }));
  }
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

function walletNavigationView(active: string): View {
  const state = exchangeView(), networks = ['Ethereum', 'Base', 'Arbitrum', 'BNB Chain', 'HyperCore Mainnet spot', 'NEAR', 'Solana', 'TON', 'Bitcoin'];
  const main: Page = { ID: 'root/0', Title: 'Main wallet', Nodes: [node('heading', '', 'Main wallet'), node('button', 'addWalletAccount/0', 'Add deterministic account'), node('heading', '', 'Recover deterministic accounts'), group('row', 'rootRecovery/0', [node('entry', 'field/recoverFrom/0', 'Recover indexes from', '0'), node('entry', 'field/recoverCount/0', 'Number of indexes', '10'), node('button', 'recoverWalletAccounts/0', 'Recover deterministic accounts')])] };
  const account: Page = { ID: 'group/0', Title: 'Account 0', ParentID: 'root/0', Nodes: [node('label', 'networkCount', '9 networks'), node('label', 'portfolioValuation', 'Balance: unavailable'), node('button', 'refresh', 'Refresh wallet state'), ...networks.map((name, index) => group('row', 'open/owned-' + index, [node('button', 'open/owned-' + index, name), node('label', '', 'Unknown'), node('label', 'usdBalance/owned-' + index, 'Unavailable', 'unavailable'), node('address', '', '', 'public-owned-address-' + index), group('row', '', [node('button', 'copyReceive/owned-' + index, 'Copy address', 'public-owned-address-' + index), node('button', 'receive/owned-' + index, 'Show receive QR code')])]))] };
  state.Pages![0].Title = 'Exchange';
  state.Pages = [main, account, ...state.Pages!];
  state.AccountGroupID = 'group/0'; state.Active = active;
  return state;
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
  it.each([1, 5])('waits for an explicit catalogue Load and its response on step %i', async step => {
    await mount(exchangeView(step));
    const main = host.querySelector('main')!;
    expect(main.querySelector('table[aria-label="Bybit assets and networks"]')).toBeNull();
    await act(async () => main.querySelector<HTMLButtonElement>('[data-action="freeLoadInventory"]')!.click());
    expect(sent.at(-1)).toEqual({ ID: 'freeLoadInventory', Value: '' });
    expect(main.querySelector('table[aria-label="Bybit assets and networks"]')).toBeNull();
    await act(async () => push(exchangeView(step, true)));
    expect(main.querySelectorAll('table[aria-label="Bybit assets and networks"] tbody tr')).toHaveLength(1);
    expect(main.querySelector('[data-action="freeLoadInventory"]')!.textContent).toBe('Refresh Bybit assets and networks');
  });

  it.each([
    ['exchange', 'exchangeSteps', '1', '3'],
    ['exchange', 'bybitScreens', 'Step-by-Step', 'Automatic Swap'],
    ['settings', 'settingsSections', 'Wallet', 'Appearance'],
    ['wallet/near', 'walletSections/near', 'Wallet', 'Staking'],
  ])('opens a changed subtab at the top of %s while preserving scroll during background updates', async (pageID, selectionID, first, second) => {
    let state = exchangeView();
    state.Active = pageID; state.Pages![0].ID = pageID;
    state.Pages![0].Nodes![1] = { ...node('row', selectionID, 'Sections', first), Children: [node('button', 'first', first), node('button', 'second', second)] };
    await mount(state);
    const main = host.querySelector('main')!;
    main.scrollTop = 700; main.scrollLeft = 23;
    state = await update(state, next => { next.Pages![0].Nodes!.push(group('column', 'fresh-observation', [node('label', '', 'New background result')])); });
    expect([main.scrollTop, main.scrollLeft]).toEqual([700, 23]);
    state = await update(state, next => { find(next, selectionID).Value = second; });
    expect(host.querySelector('main')).toBe(main);
    expect([main.scrollTop, main.scrollLeft]).toEqual([0, 0]);
    main.scrollTop = 275;
    await update(state, next => { next.Pages![0].Nodes!.pop(); });
    expect(main.scrollTop).toBe(275);
  });

  it.each(['root/0', 'group/0'])('restores all main-wallet content through full PublicApp Exchange transitions from %s', async initial => {
    let state = walletNavigationView(initial);
    await mount(state);
    const click = async (target: Element | null) => {
      expect(target).not.toBeNull();
      await act(async () => { (target as HTMLElement).click(); });
    };
    const show = async (active: string) => { state = await update(state, next => { next.Active = active; }); };
    const assertMainRoot = () => {
      expect(host.querySelector('main')!.getAttribute('aria-label')).toBe('Main wallet');
      expect(host.querySelector('main [data-action="addWalletAccount/0"]')!.textContent).toBe('Add deterministic account');
      expect(host.querySelector('main [data-action="recoverWalletAccounts/0"]')!.textContent).toBe('Recover deterministic accounts');
      expect(host.querySelectorAll('main input')).toHaveLength(2);
      expect([...host.querySelectorAll('.account-tabs [role="tab"]')].map(tab => tab.textContent)).toEqual(['Account 0']);
      expect([host.querySelector('main')!.scrollTop, host.querySelector('main')!.scrollLeft]).toEqual([0, 0]);
    };
    const assertAccount = () => {
      expect(host.querySelector('main')!.getAttribute('aria-label')).toBe('Account 0');
      expect(host.querySelectorAll('table.wallet-table tbody tr')).toHaveLength(9);
      expect([...host.querySelectorAll('.network-name button')].map(button => button.textContent)).toEqual(['Ethereum', 'Base', 'Arbitrum', 'BNB Chain', 'HyperCore Mainnet spot', 'NEAR', 'Solana', 'TON', 'Bitcoin']);
      expect(host.querySelectorAll('.wallet-address-actions .icon-button')).toHaveLength(18);
      expect(host.querySelector('thead')!.textContent).toContain('In USD');
      expect(host.querySelector('.account-tabs [aria-selected="true"]')!.textContent).toBe('Account 0');
      expect([host.querySelector('main')!.scrollTop, host.querySelector('main')!.scrollLeft]).toEqual([0, 0]);
    };
    if (initial === 'root/0') assertMainRoot(); else assertAccount();
    await click(host.querySelector('.utility-navigation [aria-label="Exchange"]'));
    expect(sent.at(-1)).toEqual({ ID: 'tab', Value: 'exchange' });
    await show('exchange');
    expect(host.querySelector('main table[aria-label="Bybit assets and networks"]')).toBeNull();
    expect(host.querySelector('[data-action="freeLoadInventory"]')).not.toBeNull();
    expect(host.querySelector('.account-tabs')).toBeNull();
    const workspace = host.querySelector('main')!;
    workspace.scrollTop = 1400; workspace.scrollLeft = 83;
    // A real async inventory push supplies fresh JSON for every page, including
    // the temporarily hidden root/account pages; neither may lose its nodes.
    state = await update(state, next => { next.Pages!.find(page => page.ID === 'exchange')!.Nodes!.push(node('label', 'latestInventory', 'Refreshed public inventory observation')); });
    expect([workspace.scrollTop, workspace.scrollLeft]).toEqual([1400, 83]);
    await click([...host.querySelectorAll('.root-tabs [role="tab"]')].find(tab => tab.textContent === 'Main wallet')!);
    expect(sent.at(-1)).toEqual({ ID: 'tab', Value: 'root/0' });
    await show('root/0'); assertMainRoot();
    await click(host.querySelector('.account-tabs [role="tab"]'));
    expect(sent.at(-1)).toEqual({ ID: 'tab', Value: 'group/0' });
    await show('group/0'); assertAccount();
    await click(host.querySelector('.exchange-tab [role="tab"]'));
    expect(sent.at(-1)).toEqual({ ID: 'tab', Value: 'exchange' });
    await show('exchange');
    workspace.scrollTop = 700; workspace.scrollLeft = 21;
    await click(host.querySelector('[aria-label="Close Exchange"]'));
    expect(sent.at(-1)).toEqual({ ID: 'tab', Value: 'group/0' });
    await show('group/0'); assertAccount();
    await click(host.querySelector('[data-action="open/owned-0"]'));
    expect(sent.at(-1)).toEqual({ ID: 'open/owned-0', Value: '' });
    expect(host.querySelector('main')!.textContent).not.toContain('Refreshed public inventory observation');
  });

  it.each([1, 2, 3, 4, 5])('shows the appropriate compact balances on step %i while preserving its focused draft', async step => {
    let state = exchangeView(step);
    await mount(state);
    const field = 'field/' + amountFields[step - 1];
    const input = host.querySelector<HTMLInputElement>(`[id="wallet-${field}"]`)!;
    const main = host.querySelector('main')!;
    const title = step === 3 ? 'Bybit Unified balances' : step === 5 ? 'Bybit Funding balances' : 'Bybit Funding and Unified balances';
    const table = host.querySelector(`table[aria-label="${title}"]`)!;
    for (const instruction of ['Select an asset with a positive Funding balance.', 'Select an asset in the balances table.', 'Select an asset with a positive Unified balance.']) expect(host.textContent).not.toContain(instruction);
    const inventoryScroll = host.querySelector<HTMLElement>('.exchange-compact-balances')!;
    expect(host.querySelector('table[aria-label="Bybit assets and networks"]')).toBeNull();
    expect(!!host.querySelector('[data-action="freeLoadInventory"]')).toBe([1, 5].includes(step));
    expect([...table.querySelectorAll('thead th')].map(cell => cell.textContent)).toEqual(step === 3 ? ['Asset', 'Unified balance'] : step === 5 ? ['Asset', 'Funding balance'] : ['Asset', 'Funding balance', 'Unified balance']);
    expect([...table.querySelectorAll('tbody th[scope="row"]')].map(cell => cell.textContent)).toEqual(['BTC', 'ETH', 'USDT']);
    expect(table.querySelector('tbody tr:nth-child(1) td')!.textContent).toBe(step === 3 ? '0.25' : '0.75');
    expect(table.querySelector('tbody tr:nth-child(2) td:last-child')!.textContent).toBe(step === 5 ? '1.5' : '2.5');
    expect(host.querySelector('table[aria-label="Bybit available stablecoin funds"]')).toBeNull();
    expect(host.querySelector('[aria-current="step"]')!.textContent).toContain(String(step));
    const draft = `${step}.125`;
    await type(input, draft);
    input.setSelectionRange(2, 2); main.scrollTop = 211; inventoryScroll.scrollTop = 75;
    state = await update(state, next => {
      find(next, step === 3 ? 'unifiedBTC' : 'fundBTC').Text = '0.5';
      find(next, step === 5 ? 'fundETH' : 'unifiedETH').Text = '3.25';
      find(next, 'observationStatus/exchangeInventory').Tooltip = 'Fresh Bybit Funding and Unified observations.';
    });
    expect(host.querySelector(`[id="wallet-${field}"]`)).toBe(input);
    expect(document.activeElement).toBe(input);
    expect(input.value).toBe(draft);
    expect([input.selectionStart, input.selectionEnd]).toEqual([2, 2]);
    expect(host.querySelector('main')).toBe(main); expect(main.scrollTop).toBe(211);
    expect(host.querySelector(`table[aria-label="${title}"]`)).toBe(table);
    expect(host.querySelector('.exchange-compact-balances')).toBe(inventoryScroll); expect(inventoryScroll.scrollTop).toBe(75);
    expect(table.querySelector('tbody tr:nth-child(1) td')!.textContent).toBe('0.5');
    expect(table.querySelector('tbody tr:nth-child(2) td:last-child')!.textContent).toBe('3.25');
    const source = host.querySelector<HTMLSelectElement>('[id="wallet-field/freeAccount"]');
    if (source) expect(source.value).toBe('bitcoin-mainnet:0');
    expect(sent.filter(event => event.ID !== 'activity')).toEqual([{ ID: field, Value: draft }]);
  });

  it('keeps Deposit balances and the active draft when an explicit refresh reports a read failure in the status bar', async () => {
    let state = exchangeView();
    await mount(state);
    const refresh = host.querySelector<HTMLButtonElement>('[data-action="freeRefreshBalances"]')!;
    const table = host.querySelector<HTMLTableElement>('table[aria-label="Bybit Funding and Unified balances"]')!;
    const amount = host.querySelector<HTMLInputElement>('[id="wallet-field/freeDepositAmount"]')!;
    const main = host.querySelector('main')!;
    const tableRegion = host.querySelector<HTMLElement>('.exchange-compact-balances')!;
    const rows = [...table.querySelectorAll('tbody tr')];
    const balances = rows.map(row => row.textContent);
    expect(refresh.compareDocumentPosition(table) & window.Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    await type(amount, '0.12500');
    await act(async () => { refresh.click(); });
    amount.focus(); amount.setSelectionRange(3, 3);
    main.scrollTop = 287; tableRegion.scrollTop = 64;
    state = await update(state, next => {
      find(next, 'freeRefreshBalances').Disabled = true;
      find(next, 'observationStatus/exchangeInventory').Value = 'loading';
      next.Status = 'Refreshing Bybit balances…'; next.StatusRevision++;
    });
    expect(refresh.disabled).toBe(true);
    state = await update(state, next => {
      find(next, 'freeRefreshBalances').Disabled = false;
      find(next, 'observationStatus/exchangeInventory').Value = 'error';
      next.Status = 'Could not refresh Bybit balances. Previously observed balances are retained.'; next.StatusRevision++;
    });
    expect(host.querySelector('[data-action="freeRefreshBalances"]')).toBe(refresh);
    expect(refresh.disabled).toBe(false);
    expect(host.querySelector('table[aria-label="Bybit Funding and Unified balances"]')).toBe(table);
    expect([...table.querySelectorAll('tbody tr')]).toEqual(rows);
    expect(rows.map(row => row.textContent)).toEqual(balances);
    expect(host.querySelector<HTMLInputElement>('[id="wallet-field/freeDepositAmount"]')).toBe(amount);
    expect(amount.value).toBe('0.12500');
    expect(document.activeElement).toBe(amount);
    expect([amount.selectionStart, amount.selectionEnd]).toEqual([3, 3]);
    expect([main.scrollTop, tableRegion.scrollTop]).toEqual([287, 64]);
    expect(host.querySelector('.status-bar')!.textContent).toBe(state.Status);
    expect(host.querySelector('[role="alert"], [role="dialog"]')).toBeNull();
    expect(sent.filter(event => event.ID !== 'activity')).toEqual([{ ID: 'field/freeDepositAmount', Value: '0.12500' }, { ID: 'freeRefreshBalances', Value: '' }]);
  });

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
    const observations = [...main.querySelectorAll('.exchange-inventory-wrap, .content-card > .node-column')];
    const changed: MutationRecord[] = [];
    const observer = new MutationObserver(records => changed.push(...records));
    observer.observe(main, { subtree: true, attributes: true, characterData: true, childList: true });
    try {
      state = await update(state, next => {
        find(next, 'fundUSDT').Text = '8.125';
        find(next, 'observationStatus/exchangeConnection').Value = 'ready';
        find(next, 'observationStatus/exchangeConnection').Tooltip = 'Bybit connection verified.';
        find(next, 'observationStatus/exchangeDeposit').Value = 'ready';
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
      expect(host.textContent).not.toContain('Bybit connection verified.');
      expect(host.querySelector('[data-observation]')).toBeNull();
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
