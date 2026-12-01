// @vitest-environment happy-dom
import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { WalletShell } from './PublicApp';
import { validView } from './protocol';
import { node, view } from './test-fixtures';
import type { Page, View } from './types';

let root: Root | undefined, host: HTMLDivElement;
// Match immutable IPC snapshots rather than mutate props held by a prior view.
async function render(state: View, emit = vi.fn()) { await act(async () => { if (!root) root = createRoot(host); root.render(<WalletShell view={structuredClone(state)} status="" emit={emit}/>); }); }
async function click(element: Element | null) { expect(element).not.toBeNull(); await act(async () => { element!.dispatchEvent(new MouseEvent('click', { bubbles: true })); }); }
function rootPage(id: string, title: string): Page {
  return { ID: `root/${id}`, Title: title, Nodes: [node('heading', '', title), node('button', 'lock', 'Lock wallet'), node('entry', `field/recoverFrom/${id}`, 'Recover indexes from', '0'), node('button', `recoverWalletAccounts/${id}`, 'Recover deterministic accounts')] };
}
function accountPage(id: string, root: string, index: number): Page {
  return { ID: `group/${id}`, Title: `Account ${index}`, ParentID: `root/${root}`, Nodes: [node('label', 'networkCount', '9 networks'), node('button', `renameGroup/${id}`, 'Rename'), node('button', `deleteGroup/${id}`, 'Delete')] };
}
function layout(): View {
  return { ...view(), Active: 'wallet/main-near-1', AccountGroupID: 'group/1', HeaderActions: [node('button', 'importWallet', 'Import')], Pages: [
    rootPage('0', 'Main wallet'), rootPage('2147483648', 'Imported 1'),
    accountPage('0', '0', 0), accountPage('1', '0', 1),
    accountPage('2147483648', '2147483648', 0), accountPage('2147483668', '2147483648', 1),
    { ID: 'wallet/main-eth-0', Title: 'Ethereum', ParentID: 'group/0', Nodes: [] },
    { ID: 'wallet/main-near-1', Title: 'NEAR', ParentID: 'group/1', Nodes: [] },
    { ID: 'wallet/imported-btc-1', Title: 'Bitcoin', ParentID: 'group/2147483668', Nodes: [] },
    ...['exchange', 'addressbook', 'settings'].map(ID => ({ ID, Title: ID === 'addressbook' ? 'Address book' : ID[0].toUpperCase() + ID.slice(1), Nodes: [] })),
  ] };
}
function titles(selector: string): (string | null)[] { return [...host.querySelectorAll(selector + ' [role="tab"]')].map(tab => tab.textContent); }
beforeEach(() => { Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true }); document.body.innerHTML = ''; host = document.createElement('div'); document.body.append(host); });
afterEach(async () => { if (root) await act(async () => root!.unmount()); root = undefined; });

describe('wallet roots and deterministic account tabs', () => {
  it('keeps wallet roots above their own account tabs and network tabs', async () => {
    const state = layout(); expect(validView(state)).toBe(true);
    await render(state);
    expect(titles('.root-tabs')).toEqual(['Main wallet', 'Imported 1']);
    expect(titles('.account-tabs')).toEqual(['Account 0', 'Account 1']);
    expect(host.querySelector('.root-tabs [aria-selected="true"]')!.textContent).toBe('Main wallet');
    expect(host.querySelector('.account-tabs [aria-selected="true"]')!.textContent).toBe('Account 1');
    expect(titles('.wallet-subtabs')).toEqual(['NEAR']);
    expect(host.querySelector('.wallet-subtabs')!.getAttribute('aria-label')).toBe('Account 1 wallets');
    state.Active = 'wallet/imported-btc-1'; state.AccountGroupID = 'group/2147483668';
    await render(state);
    expect(host.querySelector('.root-tabs [aria-selected="true"]')!.textContent).toBe('Imported 1');
    expect(titles('.account-tabs')).toEqual(['Account 0', 'Account 1']);
    expect(titles('.wallet-subtabs')).toEqual(['Bitcoin']);
    state.Active = 'group/0'; state.AccountGroupID = 'group/0'; await render(state);
    expect(host.querySelector('.account-tabs [aria-selected="true"]')!.textContent).toBe('Account 0');
    expect(titles('.wallet-subtabs')).toEqual(['Ethereum']);
    expect(host.textContent).not.toContain('Imported account');
  });

  it.each([
    ['Main wallet', 'group/1', 'wallet/main-near-1', 'NEAR'],
    ['Imported 1', 'group/2147483668', 'wallet/imported-btc-1', 'Bitcoin'],
  ])('hides wallet child tabs on Exchange and restores %s navigation', async (rootTitle, groupID, walletID, walletTitle) => {
    const state = layout(), emit = vi.fn();
    state.Active = walletID; state.AccountGroupID = groupID;
    const rootID = state.Pages!.find(page => page.ID === groupID)!.ParentID!;
    await render(state, emit);
    expect(host.querySelector('.root-tabs [aria-selected="true"]')!.textContent).toBe(rootTitle);
    expect(host.querySelector('.account-tabs [aria-selected="true"]')!.textContent).toBe('Account 1');
    expect(titles('.wallet-subtabs')).toEqual([walletTitle]);

    await click(host.querySelector('.utility-navigation [aria-label="Exchange"]'));
    expect(emit.mock.calls.at(-1)).toEqual(['tab', 'exchange']);
    state.Active = 'exchange'; await render(state, emit);
    expect(titles('.root-tabs')).toEqual(['Main wallet', 'Imported 1', 'Exchange']);
    expect(host.querySelector('.root-tabs [aria-selected="true"]')!.textContent).toBe('Exchange');
    expect(host.querySelector('.account-tabs')).toBeNull();
    expect(host.querySelector('.wallet-subtabs')).toBeNull();
    expect(host.querySelector('main')!.getAttribute('aria-label')).toBe('Exchange');

    await click([...host.querySelectorAll('.root-tabs [role="tab"]')].find(tab => tab.textContent === rootTitle)!);
    expect(emit.mock.calls.at(-1)).toEqual(['tab', rootID]);
    state.Active = rootID; await render(state, emit);
    expect(titles('.account-tabs')).toEqual(['Account 0', 'Account 1']);
    expect(host.querySelector('.account-tabs [aria-selected="true"]')).toBeNull();
    expect(host.querySelector('.wallet-subtabs')).toBeNull();
    await click([...host.querySelectorAll('.account-tabs [role="tab"]')].find(tab => tab.textContent === 'Account 1')!);
    expect(emit.mock.calls.at(-1)).toEqual(['tab', groupID]);
    state.Active = groupID; await render(state, emit);
    expect(host.querySelector('.account-tabs [aria-selected="true"]')!.textContent).toBe('Account 1');
    expect(titles('.wallet-subtabs')).toEqual([walletTitle]);
    await click(host.querySelector('.wallet-subtabs [role="tab"]'));
    expect(emit.mock.calls.at(-1)).toEqual(['tab', walletID]);
    state.Active = walletID; await render(state, emit);
    expect(host.querySelector('.wallet-subtabs [aria-selected="true"]')!.textContent).toBe(walletTitle);

    await click(host.querySelector('.exchange-tab [role="tab"]'));
    expect(emit.mock.calls.at(-1)).toEqual(['tab', 'exchange']);
    state.Active = 'exchange'; await render(state, emit);
    expect(host.querySelector('.account-tabs')).toBeNull();
    expect(host.querySelector('.wallet-subtabs')).toBeNull();
    await click(host.querySelector('[aria-label="Close Exchange"]'));
    expect(emit.mock.calls.at(-1)).toEqual(['tab', groupID]);
    expect(host.querySelector('.exchange-tab')).toBeNull();
    state.Active = groupID; await render(state, emit);
    expect(host.querySelector('.root-tabs [aria-selected="true"]')!.textContent).toBe(rootTitle);
    expect(host.querySelector('.account-tabs [aria-selected="true"]')!.textContent).toBe('Account 1');
    expect(titles('.wallet-subtabs')).toEqual([walletTitle]);
  });

  it('offers Import only in the top-right actions on account and utility pages', async () => {
    const state = layout(), emit = vi.fn();
    for (const Active of ['group/0', 'root/2147483648', 'settings']) {
      state.Active = Active; await render(state, emit);
      const button = host.querySelector('.utility-navigation [data-action="importWallet"]');
      expect(button?.textContent).toBe('Import'); expect(host.querySelectorAll('[data-action="importWallet"]')).toHaveLength(1);
      expect(host.querySelector('main [data-action="importWallet"]')).toBeNull();
      await click(button);
    }
    expect(emit.mock.calls).toEqual([['importWallet'], ['importWallet'], ['importWallet']]);
    const utilityTabs = host.querySelectorAll('.utility-navigation [role="tab"]');
    expect(utilityTabs[utilityTabs.length - 1].getAttribute('aria-label')).toBe('Settings');
    state.HeaderActions![0].Disabled = true; await render(state, emit);
    await click(host.querySelector('.utility-navigation [data-action="importWallet"]'));
    expect(emit).toHaveBeenCalledTimes(3);
  });

  it('opens wallet management and scopes recovery to that wallet main tab', async () => {
    const state = layout(), emit = vi.fn(); await render(state, emit);
    expect(host.querySelector('main')!.textContent).not.toContain('Recover deterministic accounts');
    await click([...host.querySelectorAll('.root-tabs [role="tab"]')].find(tab => tab.textContent === 'Imported 1')!);
    expect(emit.mock.calls).toEqual([['tab', 'root/2147483648']]);
    state.Active = 'root/2147483648'; await render(state, emit);
    expect(host.querySelector('main')!.getAttribute('aria-label')).toBe('Imported 1');
    expect(host.querySelector('.account-tabs [aria-selected="true"]')).toBeNull();
    expect(titles('.account-tabs')).toEqual(['Account 0', 'Account 1']);
    expect(host.querySelector('.wallet-subtabs')).toBeNull();
    await click(host.querySelector('[data-action="recoverWalletAccounts/2147483648"]'));
    expect(emit.mock.calls.at(-1)).toEqual(['recoverWalletAccounts/2147483648']);
    expect(host.querySelector('[data-action="recoverWalletAccounts/0"]')).toBeNull();
    expect(host.querySelector('.account-add')).toBeNull();
  });

  it('retains the selected root and account through settings without exposing another root network', async () => {
    const state = layout(), emit = vi.fn(); state.Active = 'settings'; state.AccountGroupID = 'group/2147483668';
    await render(state, emit);
    expect(host.querySelector('.root-tabs [aria-selected="true"]')!.textContent).toBe('Imported 1');
    expect(host.querySelector('.account-tabs [aria-selected="true"]')!.textContent).toBe('Account 1');
    expect(titles('.wallet-subtabs')).toEqual(['Bitcoin']);
    await click(host.querySelector('.brand')); expect(emit.mock.calls).toEqual([['tab', 'root/2147483648']]);
  });

  it('rejects malformed root parents and non-button header forms in the public view', () => {
    const state = layout(); expect(validView(state)).toBe(true);
    for (const ID of ['root/01', 'root/1', 'root/2147483668', 'root/-1', 'root/4294967296']) {
      const copy = structuredClone(state); copy.Pages![0].ID = ID; expect(validView(copy)).toBe(false);
    }
    for (const ParentID of ['root/01', 'root/1', 'group/0', null]) {
      const copy = structuredClone(state); copy.Pages![2].ParentID = ParentID as string; expect(validView(copy)).toBe(false);
    }
    for (const action of [node('entry', 'field/phrase'), { ...node('button', 'importWallet', 'Import'), Value: 'phrase' }, { ...node('button', 'importWallet', 'Import'), Children: [node('entry', 'field/password')] }]) expect(validView({ ...state, HeaderActions: [action] })).toBe(false);
    expect(validView({ ...state, HeaderActions: Array(17).fill(node('button', 'importWallet', 'Import')) })).toBe(false);
  });
});

function intentsLayout(): View {
  const state = layout();
  state.HeaderActions!.push(node('button', 'nearIntents', 'Near intents'));
  state.Pages!.push({ ID: 'intents', Title: 'Near intents', Nodes: [node('heading', '', 'Near intents'), node('entry', 'field/intentsAmount', 'Amount to pay'), node('button', 'intentsQuote', 'Get quote')] });
  return state;
}

describe('Near intents header navigation', () => {
  it.each([
    ['Main wallet', 'group/1', 'wallet/main-near-1'],
    ['Imported 1', 'group/2147483668', 'wallet/imported-btc-1'],
  ])('opens independently of Exchange while retaining the %s selection', async (title, groupID, walletID) => {
    const state = intentsLayout(), emit = vi.fn();
    state.AccountGroupID = groupID; state.Active = walletID;
    expect(validView(state)).toBe(true); await render(state, emit);
    const button = host.querySelector<HTMLButtonElement>('.utility-navigation [data-action="nearIntents"]')!;
    expect(button.tagName).toBe('BUTTON'); expect(button.type).toBe('button'); expect(button.textContent).toBe('Near intents');
    expect(host.querySelectorAll('[data-action="nearIntents"]')).toHaveLength(1);
    expect(host.querySelector('.utility-navigation [data-action="importWallet"]')).not.toBeNull();
    button.focus(); expect(document.activeElement).toBe(button);
    await click(button); expect(emit.mock.calls).toEqual([['nearIntents']]);
    state.Active = 'intents'; await render(state, emit);
    expect(host.querySelector('main')!.getAttribute('aria-label')).toBe('Near intents');
    expect(host.querySelectorAll('main h1,main h2,main h3')).toHaveLength(1);
    expect(host.querySelector('.exchange-tab')).toBeNull();
    expect(host.querySelector('.account-tabs')).toBeNull(); expect(host.querySelector('.wallet-subtabs')).toBeNull();
    expect(host.querySelector('.root-tabs [aria-selected="true"]')!.textContent).toBe(title);
    await click(host.querySelector('.utility-navigation [data-action="nearIntents"]'));
    expect(emit.mock.calls).toEqual([['nearIntents'], ['nearIntents']]);
    expect(host.querySelectorAll('main')).toHaveLength(1);
    const rootID = state.Pages!.find(page => page.ID === groupID)!.ParentID!;
    await click([...host.querySelectorAll('.root-tabs [role="tab"]')].find(tab => tab.textContent === title)!);
    expect(emit.mock.calls.at(-1)).toEqual(['tab', rootID]);
    state.Active = groupID; await render(state, emit);
    expect(host.querySelector('.account-tabs [aria-selected="true"]')!.textContent).toBe('Account 1');
    expect(host.querySelector('.wallet-subtabs [aria-selected="true"]')).toBeNull();
  });

  it('retains the exact global button on utility pages and rejects disabled or malformed actions', async () => {
    const state = intentsLayout(), emit = vi.fn();
    for (const Active of ['root/0', 'group/2147483668', 'settings', 'exchange', 'intents']) {
      state.Active = Active; await render(state, emit);
      expect(host.querySelectorAll('[data-action="nearIntents"]')).toHaveLength(1);
      expect(host.querySelector('main [data-action="nearIntents"]')).toBeNull();
    }
    state.HeaderActions![1].Disabled = true; await render(state, emit);
    await click(host.querySelector('[data-action="nearIntents"]')); expect(emit).not.toHaveBeenCalled();
    const bad = structuredClone(state); bad.HeaderActions![1].Text = 'Near Intents'; expect(validView(bad)).toBe(false);
    bad.HeaderActions![1].Text = 'Near intents'; bad.HeaderActions!.push(bad.HeaderActions![1]); expect(validView(bad)).toBe(false);
  });
});
