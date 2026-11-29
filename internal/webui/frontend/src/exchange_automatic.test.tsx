// @vitest-environment happy-dom
import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { PublicNode } from './PublicApp';
import { node } from './test-fixtures';
import type { Node } from './types';

let root: Root, host: HTMLDivElement;
beforeEach(() => { Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true }); host = document.createElement('div'); document.body.append(host); root = createRoot(host); });
afterEach(async () => { await act(async () => root.unmount()); host.remove(); });

function progress(done: number): Node {
  const table = node('column', 'bybitAutomaticProgress', '', String(done));
  table.Children = ['Deposit', 'Move to Unified', 'Swap', 'Move to Funding', 'Withdraw'].map((name, index) => ({ ...node('row', 'auto-stage/' + index), Children: [node('label', '', name), node('label', '', index < done ? 'Completed' : index === done ? 'Waiting for confirmation' : 'Not started')] }));
  return table;
}

it('offers Bybit Step-by-Step and Automatic Swap navigation without starting an economic action', async () => {
  const tabs = node('row', 'bybitScreens', 'Bybit exchange screens', 'Step-by-Step'), emit = vi.fn();
  tabs.Children = [node('button', 'bybitScreen/step-by-step', 'Step-by-Step'), node('button', 'bybitScreen/automatic', 'Automatic Swap')];
  await act(async () => root.render(<PublicNode node={tabs} emit={emit}/>));
  const buttons = host.querySelectorAll<HTMLButtonElement>('[role="tab"]');
  expect(host.querySelector('[role="tablist"]')!.getAttribute('aria-label')).toBe('Bybit exchange screens');
  expect(buttons[0].getAttribute('aria-selected')).toBe('true');
  await act(async () => buttons[1].click()); expect(emit.mock.calls).toEqual([['bybitScreen/automatic']]);
});

it.each([0, 1, 2, 3, 4, 5])('shows %i confirmed stages with five named stages and an accessible progress bar', async done => {
  const emit = vi.fn(); await act(async () => root.render(<PublicNode node={progress(done)} emit={emit}/>));
  const bar = host.querySelector<HTMLElement>('[role="progressbar"]')!;
  expect(bar.getAttribute('aria-valuemin')).toBe('0'); expect(bar.getAttribute('aria-valuemax')).toBe('5');
  expect(bar.getAttribute('aria-valuenow')).toBe(String(done)); expect(bar.getAttribute('aria-valuetext')).toBe(`${done} of 5 stages completed`);
  expect(bar.querySelector<HTMLElement>('span')!.style.width).toBe(`${done * 20}%`);
  expect(host.querySelectorAll('ol li')).toHaveLength(5);
  expect(host.querySelectorAll('button,input,select,a')).toHaveLength(0); expect(emit).not.toHaveBeenCalled();
});

it('keeps a stopped stage reason visible without counting it as completed or rendering provider markup', async () => {
  const data = progress(2); data.Children![2].Children![1].Text = 'Stopped: <script>unverified fill</script>';
  await act(async () => root.render(<PublicNode node={data} emit={vi.fn()}/>));
  expect(host.querySelector('[role="progressbar"]')!.getAttribute('aria-valuenow')).toBe('2');
  expect(host.querySelector('ol li:nth-child(3)')!.textContent).toContain('Stopped: <script>unverified fill</script>'); expect(host.querySelector('script')).toBeNull();
});
