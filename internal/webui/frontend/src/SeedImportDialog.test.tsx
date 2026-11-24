// @vitest-environment happy-dom
// Recovery words and passwords below are public fixtures, never user secrets.
import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { DialogHost } from './Dialog';
import { id, phrase } from './test-fixtures';
import type { Prompt, Reply } from './types';

const phrase24 = [...Array<string>(23).fill('abandon'), 'art'].join(' ');
const importPrompt: Prompt = { id, kind: 'input', title: 'Import wallet by seed phrase', labels: ['App password', 'English BIP39 seed phrase', 'Optional original BIP39 passphrase'] };
const nextID = 'b'.repeat(32);
let root: Root | undefined, host: HTMLDivElement;
const events = new Map<string, (...args: unknown[]) => void>();

function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>(accept => { resolve = accept; });
  return { promise, resolve };
}
function bridge(value: unknown = importPrompt) {
  const api = { Snapshot: vi.fn(async () => value), Reply: vi.fn(async (_reply: Reply) => true), Copy: vi.fn(async (_id: string) => true), Activity: vi.fn(async (_id: string) => true) };
  const publicEvent = vi.fn(async () => true);
  window.go = { webui: { DialogBridge: api, PublicBridge: { Snapshot: vi.fn(async () => null), Event: publicEvent } } };
  const clipboard = vi.fn(async () => phrase);
  window.runtime!.ClipboardGetText = clipboard;
  return { api, clipboard, publicEvent };
}
async function mount() { await act(async () => { root = createRoot(host); root.render(<DialogHost/>); }); }
async function dispatch(target: EventTarget, event: Event) { await act(async () => { target.dispatchEvent(event); }); }
async function push(value: unknown) { await act(async () => { events.get('wallet:dialog')!(value); }); }
async function click(label: string) {
  const button = [...host.querySelectorAll('button')].find(candidate => candidate.textContent === label);
  expect(button, label).toBeDefined(); await dispatch(button!, new MouseEvent('click', { bubbles: true }));
}
async function submit() { await dispatch(host.querySelector('form')!, new Event('submit', { bubbles: true, cancelable: true })); }
function wordInputs(): HTMLInputElement[] { return [...host.querySelectorAll<HTMLInputElement>('input[name^="seed-word-"]')]; }
function password(): HTMLInputElement { return host.querySelector<HTMLInputElement>('input[name="dialog-0"]')!; }
function passphrase(): HTMLInputElement { return host.querySelector<HTMLInputElement>('input[name="dialog-2"]')!; }
async function selectCount(count: 12 | 24) {
  const select = host.querySelector<HTMLSelectElement>('select[aria-label="Seed phrase length"]')!;
  select.value = String(count); await dispatch(select, new Event('change', { bubbles: true }));
}
function fillWords(value = phrase) { value.split(' ').forEach((word, index) => { wordInputs()[index].value = word; }); }

beforeEach(() => {
  Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
  document.body.innerHTML = ''; host = document.createElement('div'); document.body.append(host);
  events.clear(); delete window.go;
  window.runtime = { EventsOn: (name, callback) => { events.set(name, callback); return () => { events.delete(name); }; } };
});
afterEach(async () => { if (root) await act(async () => root!.unmount()); root = undefined; vi.restoreAllMocks(); });

describe('seed phrase import dialog', () => {
  it.each([12, 24] as const)('submits %i numbered words as one phrase through the private input reply', async count => {
    const { api, clipboard, publicEvent } = bridge(); let sent: Reply | undefined;
    api.Reply.mockImplementation(async reply => { sent = structuredClone(reply); expect(host.querySelector('input')).toBeNull(); return true; });
    await mount();
    const selector = host.querySelector<HTMLSelectElement>('select[aria-label="Seed phrase length"]')!;
    expect([...selector.options].map(option => option.textContent)).toEqual(['12 words', '24 words']);
    expect(selector.value).toBe('12');
    if (count === 24) await selectCount(24);
    const words = wordInputs();
    expect(words).toHaveLength(count);
    words.forEach((input, index) => { expect(input.type).toBe('password'); expect(input.getAttribute('aria-label')).toBe(`Word ${index + 1}`); });
    expect(password().type).toBe('password'); expect(passphrase().type).toBe('password');
    password().value = 'PUBLIC-test-app-password'; passphrase().value = 'PUBLIC optional passphrase';
    const value = count === 12 ? phrase : phrase24; fillWords(value);
    const held = [...host.querySelectorAll<HTMLInputElement>('input')];
    await submit();
    expect(sent).toEqual({ promptId: id, accepted: true, values: ['PUBLIC-test-app-password', value, 'PUBLIC optional passphrase'] });
    expect(held.every(input => input.value === '')).toBe(true);
    expect(clipboard).not.toHaveBeenCalled(); expect(publicEvent).not.toHaveBeenCalled(); expect(api.Copy).not.toHaveBeenCalled();
  });

  it.each([12, 24] as const)('pastes %i words only on request, sets the count, and preserves both passwords', async count => {
    const { api, clipboard, publicEvent } = bridge(); let sent: Reply | undefined;
    const value = count === 12 ? phrase : phrase24;
    clipboard.mockResolvedValue(` \n${value.split(' ').join('\t\n ')}\n `);
    api.Reply.mockImplementation(async reply => { sent = structuredClone(reply); return true; });
    await mount(); if (count === 12) await selectCount(24);
    password().value = 'PUBLIC-password'; passphrase().value = 'PUBLIC-passphrase';
    expect(clipboard).not.toHaveBeenCalled();
    await click('Paste from clipboard');
    expect(clipboard).toHaveBeenCalledOnce();
    expect(host.querySelector<HTMLSelectElement>('select')!.value).toBe(String(count));
    expect(wordInputs().map(input => input.value).join(' ')).toBe(value);
    expect(password().value).toBe('PUBLIC-password'); expect(passphrase().value).toBe('PUBLIC-passphrase');
    expect(api.Reply).not.toHaveBeenCalled(); expect(publicEvent).not.toHaveBeenCalled();
    await submit();
    expect(sent?.values).toEqual(['PUBLIC-password', value, 'PUBLIC-passphrase']);
  });

  it('clears word fields when the user switches phrase length, including detached word references', async () => {
    bridge(); await mount(); await selectCount(24); fillWords(phrase24);
    password().value = 'PUBLIC-password'; passphrase().value = 'PUBLIC-passphrase';
    const held = wordInputs(); await selectCount(12);
    expect(held.every(input => input.value === '')).toBe(true);
    expect(wordInputs()).toHaveLength(12); expect(wordInputs().every(input => input.value === '')).toBe(true);
    expect(password().value).toBe('PUBLIC-password'); expect(passphrase().value).toBe('PUBLIC-passphrase');
    await selectCount(24); expect(wordInputs().every(input => input.value === '')).toBe(true);
  });

  it.each(['missing word', 'multiple words', 'non-English word'] as const)('refuses %s locally without sending or erasing a valid draft', async invalid => {
    const { api } = bridge(); await mount(); fillWords();
    password().value = 'PUBLIC-password';
    wordInputs()[5].value = invalid === 'missing word' ? '' : invalid === 'multiple words' ? 'abandon about' : 'é';
    await submit();
    expect(api.Reply).not.toHaveBeenCalled(); expect(host.querySelector('[role="alert"]')).not.toBeNull();
    expect(password().value).toBe('PUBLIC-password'); expect(wordInputs()[0].value).toBe('abandon');
  });

  it.each(['11 words', '25 words', 'invalid words', 'oversized', 'failure', 'unavailable'] as const)('keeps the entered draft and gives a safe error for clipboard %s', async mode => {
    const { api, clipboard, publicEvent } = bridge(); await mount(); fillWords();
    password().value = 'PUBLIC-password'; passphrase().value = 'PUBLIC-passphrase';
    const original = wordInputs().map(input => input.value);
    if (mode === 'failure') clipboard.mockRejectedValue(new Error('CANARY-private-clipboard-error'));
    else if (mode === 'unavailable') delete window.runtime!.ClipboardGetText;
    else clipboard.mockResolvedValue(mode === '11 words' ? Array<string>(11).fill('abandon').join(' ') : mode === '25 words' ? Array<string>(25).fill('abandon').join(' ') : mode === 'oversized' ? 'CANARY'.repeat(1000) : ['CANARY', ...Array<string>(11).fill('abandon')].join(' '));
    await click('Paste from clipboard');
    expect(host.querySelector('[role="alert"]')).not.toBeNull(); expect(host.textContent).not.toContain('CANARY');
    expect(wordInputs().map(input => input.value)).toEqual(original);
    expect(password().value).toBe('PUBLIC-password'); expect(passphrase().value).toBe('PUBLIC-passphrase');
    expect(api.Reply).not.toHaveBeenCalled(); expect(publicEvent).not.toHaveBeenCalled();
  });

  it.each(['cancel', 'lock', 'replace', 'unmount'] as const)('ignores an old clipboard result after %s and wipes held word inputs', async action => {
    const { api, clipboard } = bridge(), pending = deferred<string>(); clipboard.mockImplementation(() => pending.promise);
    await mount(); fillWords(); password().value = 'PUBLIC-password';
    const held = [...host.querySelectorAll<HTMLInputElement>('input')];
    await click('Paste from clipboard');
    if (action === 'cancel') await click('Cancel');
    else if (action === 'lock') await push(null);
    else if (action === 'replace') await push({ ...importPrompt, id: nextID });
    else { await act(async () => root!.unmount()); root = undefined; }
    expect(held.every(input => input.value === '')).toBe(true);
    await act(async () => { pending.resolve(phrase24); });
    expect(held.every(input => input.value === '')).toBe(true);
    expect(wordInputs()).toHaveLength(action === 'replace' ? 12 : 0);
    expect(wordInputs().every(input => input.value === '')).toBe(true);
    if (action === 'cancel') expect(api.Reply.mock.calls).toEqual([[{ promptId: id, accepted: false }]]);
    else expect(api.Reply).not.toHaveBeenCalled();
  });

  it.each(['edit', 'length change'] as const)('ignores clipboard text if the user makes a newer %s', async action => {
    const { clipboard } = bridge(), pending = deferred<string>(); clipboard.mockImplementation(() => pending.promise);
    await mount(); fillWords(); await click('Paste from clipboard');
    if (action === 'edit') { const input = wordInputs()[0]; input.value = 'legal'; await dispatch(input, new Event('input', { bubbles: true })); }
    else await selectCount(24);
    await act(async () => { pending.resolve(phrase); });
    if (action === 'edit') { expect(wordInputs()[0].value).toBe('legal'); expect(wordInputs()).toHaveLength(12); }
    else { expect(wordInputs()).toHaveLength(24); expect(wordInputs().every(input => input.value === '')).toBe(true); }
  });

  it('clears removed word fields when pasting a shorter phrase', async () => {
    bridge(); await mount(); await selectCount(24); fillWords(phrase24);
    const removed = wordInputs().slice(12);
    await click('Paste from clipboard');
    expect(wordInputs()).toHaveLength(12);
    expect(wordInputs().map(input => input.value).join(' ')).toBe(phrase);
    expect(removed.every(input => input.value === '')).toBe(true);
  });

  it('waits for clipboard input before allowing submission', async () => {
    const { api, clipboard } = bridge(), pending = deferred<string>(); clipboard.mockImplementation(() => pending.promise);
    let sent: Reply | undefined; api.Reply.mockImplementation(async reply => { sent = structuredClone(reply); return true; });
    await mount(); fillWords(); password().value = 'PUBLIC-password';
    await click('Paste from clipboard');
    expect(host.querySelector<HTMLButtonElement>('button.primary')!.disabled).toBe(true);
    await submit(); expect(api.Reply).not.toHaveBeenCalled();
    await act(async () => { pending.resolve(phrase24); });
    expect(host.querySelector<HTMLButtonElement>('button.primary')!.disabled).toBe(false);
    expect(host.querySelector('[role="alert"]')).toBeNull();
    await submit(); expect(sent?.values).toEqual(['PUBLIC-password', phrase24, '']);
  });

  it('keeps other password dialogs on the ordinary input path', async () => {
    const { api, clipboard } = bridge({ id, kind: 'input', title: 'Unlock local wallet', labels: ['App password'] });
    let sent: Reply | undefined; api.Reply.mockImplementation(async reply => { sent = structuredClone(reply); return true; });
    await mount(); expect(host.querySelector('select')).toBeNull(); expect(wordInputs()).toHaveLength(0);
    const input = host.querySelector('input')!; input.value = 'PUBLIC-password'; await submit();
    expect(sent).toEqual({ promptId: id, accepted: true, values: ['PUBLIC-password'] }); expect(clipboard).not.toHaveBeenCalled();
  });
});
