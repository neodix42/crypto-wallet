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
it('stops only current read-only tracking and disables its action after acknowledgment without another approval', async () => {
  const state = view(), emit = vi.fn(); state.Active = 'intents';
  state.Pages!.push({ ID: 'intents', Title: 'Near intents', Nodes: [
    node('heading', '', 'Near intents'),
    node('label', '', 'Original payment: original-id · Source SUBMITTED'),
    node('label', '', 'The original payment is unchanged and may still complete.'),
    node('button', 'intentsStopTracking', 'Stop tracking'),
    node('button', 'intentsStatus', 'Check original swap status'),
  ] });
  expect(validView(state)).toBe(true);
  await act(async () => root.render(<WalletShell view={structuredClone(state)} status="" emit={emit}/>));
  expect(host.querySelector('[role="dialog"]')).toBeNull(); expect(emit).not.toHaveBeenCalled();
  await act(async () => { host.querySelector<HTMLButtonElement>('[data-action="intentsStopTracking"]')!.click(); });
  expect(emit.mock.calls).toEqual([['intentsStopTracking']]);
  expect(host.querySelector('main')!.getAttribute('aria-label')).toBe('Near intents');
  state.Pages!.at(-1)!.Nodes![3].Disabled = true;
  await act(async () => root.render(<WalletShell view={structuredClone(state)} status="" emit={emit}/>));
  emit.mockClear();
  await act(async () => { host.querySelector<HTMLButtonElement>('[data-action="intentsStopTracking"]')!.click(); });
  expect(emit).not.toHaveBeenCalled();
  await act(async () => { host.querySelector<HTMLButtonElement>('[data-action="intentsStatus"]')!.click(); });
  expect(emit.mock.calls).toEqual([['intentsStatus']]);
  expect(host.textContent).toContain('Original payment: original-id');
  expect(host.querySelector('[role="dialog"]')).toBeNull();
});
