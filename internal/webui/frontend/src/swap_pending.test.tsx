// @vitest-environment happy-dom
import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { WalletShell } from './PublicApp';
import { validView } from './protocol';
import { node, view } from './test-fixtures';

let host: HTMLDivElement, root: Root;
beforeEach(() => { Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true }); host = document.createElement('div'); document.body.append(host); root = createRoot(host); });
afterEach(async () => { await act(async () => root.unmount()); host.remove(); });
it.each(['intents', 'bybit'])('shows %s original blocker details and emits only explicit bound resolution/read actions', async kind => {
  const emit = vi.fn(), state = view();
  const original = 'evm:1111111111111111111111111111111111111111111111111111111111111111';
  const source = '0x3333333333333333333333333333333333333333';
  const recipient = '0x4444444444444444444444444444444444444444';
  state.Active = kind === 'intents' ? 'intents' : 'exchange';
  state.Pages!.push({ ID: state.Active, Title: kind === 'intents' ? 'Near intents' : 'Exchange', Nodes: [
    node('heading', '', 'Original pending payment'),
    node('label', '', `Wallet: Main wallet · Ethereum\nWallet address: ${source}`),
    node('label', '', `Original operation: ${original}\nState: PREPARED\nTo: ${recipient}\nAmount: 0.002 ETH\nNear intents workflow: <inert>`),
    node('button', `swapPendingResolve/${kind}`, 'Resolve original unsigned payment'),
    node('button', `swapPendingRefresh/${kind}`, 'Refresh original pending payment'),
  ] });
  expect(validView(state)).toBe(true);
  await act(async () => root.render(<WalletShell view={structuredClone(state)} status="" emit={emit}/>));
  expect(host.textContent).toContain(original); expect(host.textContent).toContain(source); expect(host.textContent).toContain(recipient);
  expect(host.textContent).toContain('PREPARED'); expect(host.textContent).toContain('0.002 ETH'); expect(host.querySelector('inert')).toBeNull();
  expect(host.querySelector('[role="dialog"]')).toBeNull(); expect(emit).not.toHaveBeenCalled();
  const buttons = [...host.querySelectorAll('main button')];
  expect(buttons.map(button => button.textContent)).toEqual(['Resolve original unsigned payment', 'Refresh original pending payment']);
  await act(async () => { (buttons[0] as HTMLButtonElement).click(); });
  expect(emit.mock.calls).toEqual([[`swapPendingResolve/${kind}`]]);
  await act(async () => { (buttons[1] as HTMLButtonElement).click(); });
  expect(emit.mock.calls.at(-1)).toEqual([`swapPendingRefresh/${kind}`]);
  for (const action of state.Pages!.at(-1)!.Nodes!.filter(n => n.Kind === 'button')) action.Disabled = true;
  await act(async () => root.render(<WalletShell view={structuredClone(state)} status="" emit={emit}/>));
  emit.mockClear();
  for (const button of host.querySelectorAll('main button')) await act(async () => { (button as HTMLButtonElement).click(); });
  expect(emit).not.toHaveBeenCalled();
});

it.each(['intents', 'bybit'])('checks a submitted %s original inline with one read-only event and no page switch', async kind => {
  const emit = vi.fn(), state = view();
  state.Active = kind === 'intents' ? 'intents' : 'exchange';
  state.Pages!.push({ ID: state.Active, Title: kind === 'intents' ? 'Near intents' : 'Exchange', Nodes: [
    node('heading', '', 'Original pending payment'),
    node('label', '', 'Original operation: original-id\nState: SUBMITTED\nOriginal transaction: original-hash'),
    node('button', `swapPendingCheck/${kind}`, 'Check original transaction status'),
    node('button', `swapPendingRefresh/${kind}`, 'Refresh original pending payment'),
  ] });
  expect(validView(state)).toBe(true);
  await act(async () => root.render(<WalletShell view={structuredClone(state)} status="" emit={emit}/>));
  expect(host.textContent).toContain('SUBMITTED');
  const check = [...host.querySelectorAll('main button')].find(button => button.textContent === 'Check original transaction status');
  await act(async () => { (check as HTMLButtonElement).click(); });
  expect(emit.mock.calls).toEqual([[`swapPendingCheck/${kind}`]]);
  expect(host.querySelector('[role="dialog"]')).toBeNull();
  expect(host.querySelector('main')!.getAttribute('aria-label')).toBe(kind === 'intents' ? 'Near intents' : 'Exchange');
  expect(host.textContent).not.toContain('Review original payment');
  expect(host.textContent).not.toContain('Broadcast');
});
