// @vitest-environment happy-dom
import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { readFileSync } from 'node:fs';
import { WalletShell } from './PublicApp';
import { node, view } from './test-fixtures';

let root: Root | undefined, host: HTMLDivElement, style: HTMLStyleElement;
beforeEach(() => {
  Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
  document.body.innerHTML = '';
  host = document.createElement('div'); host.id = 'root'; document.body.append(host);
  style = document.createElement('style'); style.textContent = readFileSync('src/styles.css', 'utf8'); document.head.append(style);
});
afterEach(async () => {
  if (root) await act(async () => { root!.unmount(); });
  root = undefined; style.remove(); delete document.documentElement.dataset.fontSize;
});

it.each(['14', '18', '24'])('contains all screens in the vertical workspace at %spx', async size => {
  document.documentElement.dataset.fontSize = size;
  const state = view();
  state.Pages = ['group/0', 'wallet/0', 'exchange', 'settings', 'addressbook'].map(ID => ({ ID, Title: ID, Nodes: [node('heading', '', 'Beginning of page'), ...Array.from({ length: 40 }, () => node('label', '', 'Public content')), node('button', 'last-control', 'Last control')] }));
  for (const page of state.Pages) {
    state.Active = page.ID;
    await act(async () => { if (!root) root = createRoot(host); root.render(<WalletShell view={{ ...state }} status="" emit={vi.fn()}/>); });
    const workspace = host.querySelector<HTMLElement>('main')!;
    expect(getComputedStyle(workspace).overflowY).toBe('auto');
    expect(parseFloat(getComputedStyle(workspace).minHeight)).toBe(0);
    for (const ancestor of [document.documentElement, document.body, host]) {
      expect(getComputedStyle(ancestor).overflow).toBe('hidden');
      expect(getComputedStyle(ancestor).height).toBe('100%');
    }
    expect(workspace.querySelector('h2')!.textContent).toBe('Beginning of page');
    expect(workspace.querySelector('[data-action="last-control"]')).not.toBeNull();
    if (page.ID === 'group/0') {
      expect(getComputedStyle(workspace).flexDirection).toBe('column');
      expect(getComputedStyle(workspace).justifyContent).toBe('flex-start');
      const card = workspace.querySelector<HTMLElement>('.welcome-card')!;
      expect(getComputedStyle(card).flexShrink).toBe('0');
      expect(getComputedStyle(card).marginBlock).toBe('auto');
    }
  }
});
