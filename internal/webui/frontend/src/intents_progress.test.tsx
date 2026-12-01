// @vitest-environment happy-dom
import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { PublicNode } from './PublicApp';
import { node } from './test-fixtures';

let host: HTMLDivElement, root: Root;
beforeEach(() => { Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true }); host = document.createElement('div'); document.body.append(host); root = createRoot(host); });
afterEach(async () => { await act(async () => root.unmount()); host.remove(); });
const titles = ['Quote ready', 'Source payment sent', 'Source payment confirmed', 'NEAR Intents processing', 'Wallet receipt verified'];
function progress(states = ['complete', 'complete', 'current', 'complete', 'current']) {
  const result = node('column', 'intentsProgress', '', String(states.filter(state => state === 'complete').length));
  result.Children = states.map((state, index) => { const row = node('row', `intentsStage/${index + 1}`, '', state); row.Children = [node('label', '', titles[index]), node('label', '', `Original evidence ${index + 1}: <unsafe text>` )]; return row; });
  return result;
}
it('shows independent verified checks and full descriptions without claiming source finality from provider success', async () => {
  const emit = vi.fn(); await act(async () => root.render(<PublicNode node={progress()} emit={emit}/>));
  const rows = host.querySelectorAll('ol li'); expect(rows).toHaveLength(5);
  expect(rows[0].textContent).toContain('✓'); expect(rows[1].textContent).toContain('✓'); expect(rows[3].textContent).toContain('✓');
  expect(rows[2].textContent).not.toContain('✓'); expect(rows[4].textContent).not.toContain('✓');
  expect(host.querySelector('[role="progressbar"]')!.getAttribute('aria-valuenow')).toBe('3');
  expect(host.querySelectorAll('[aria-current="step"]')).toHaveLength(1);
  expect(rows[4].textContent).toContain('Original evidence 5: <unsafe text>'); expect(host.querySelector('unsafe')).toBeNull();
  expect(host.querySelectorAll('button')).toHaveLength(0); expect(emit).not.toHaveBeenCalled();
  await act(async () => root.render(<PublicNode node={progress(Array(5).fill('complete'))} emit={emit}/>));
  expect(host.querySelectorAll('[aria-label="Completed"]')).toHaveLength(5);
  expect(host.querySelector('[role="progressbar"]')!.getAttribute('aria-valuenow')).toBe('5');
});
it('rejects inconsistent completion counts or injected action children without rendering another approval', async () => {
  const wrongCount = progress(); wrongCount.Value = '5';
  const foreignStage = progress(); foreignStage.Children![0].ID = 'intentsStage/9';
  for (const invalid of [wrongCount, foreignStage]) {
    const emit = vi.fn(); await act(async () => root.render(<PublicNode node={invalid} emit={emit}/>));
    expect(host.textContent).toContain('Swap progress is unavailable'); expect(host.querySelector('button')).toBeNull(); expect(emit).not.toHaveBeenCalled();
  }
  const forged = progress(); forged.Children![0].Children![1] = node('button', 'intentsReview', 'Review swap');
  await act(async () => root.render(<PublicNode node={forged} emit={vi.fn()}/>));
  expect(host.querySelector('button')).toBeNull(); expect(host.querySelector('[role="progressbar"]')).toBeNull();
});
