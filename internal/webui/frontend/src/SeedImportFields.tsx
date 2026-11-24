import { useEffect, useRef, useState } from 'react';
import { flushSync } from 'react-dom';
import type { Prompt } from './types';
import { inputWithinLimit } from './protocol';

export function isSeedImportPrompt(prompt: Prompt | null): boolean {
  return prompt?.kind === 'input' && prompt.title === 'Import wallet by seed phrase' && prompt.labels?.length === 3;
}

// The word grid is a presentation of the existing three private input values.
// It never changes the signer's recovery-input protocol.
export function seedImportValues(form: HTMLFormElement | null): string[] | null {
  const count = form?.querySelector<HTMLSelectElement>('select[name="seed-word-count"]')?.value;
  if (count !== '12' && count !== '24') return null;
  const inputs = Array.from(form?.querySelectorAll<HTMLInputElement>('input[data-seed-word]') || []);
  const words = inputs.map(input => input.value.trim());
  if (words.length !== Number(count) || !words.every(word => /^[a-z]+$/.test(word) && inputWithinLimit(word))) {
    words.fill('');
    return null;
  }
  const phrase = words.join(' ');
  words.fill('');
  return [form?.querySelector<HTMLInputElement>('input[name="dialog-0"]')?.value || '', phrase, form?.querySelector<HTMLInputElement>('input[name="dialog-2"]')?.value || ''];
}

export interface SeedImportLifecycle {
  isCurrent?: () => boolean;
  onPastingChange?: (pending: boolean) => void;
  onInteraction?: () => void;
}

export function SeedImportFields({ prompt, isCurrent, onPastingChange, onInteraction }: { prompt: Prompt } & SeedImportLifecycle) {
  const [wordCount, setWordCount] = useState<12 | 24>(12), [pasting, setPasting] = useState(false), [error, setError] = useState('');
  const container = useRef<HTMLDivElement>(null), revision = useRef(0), mounted = useRef(false), pending = useRef(false);
  const lifecycle = useRef({ isCurrent, onPastingChange, onInteraction });
  lifecycle.current = { isCurrent, onPastingChange, onInteraction };
  const setPending = (value: boolean) => {
    pending.current = value; setPasting(value); lifecycle.current.onPastingChange?.(value);
  };
  const clearWords = () => container.current?.querySelectorAll<HTMLInputElement>('input[data-seed-word]').forEach(input => { input.value = ''; });
  const invalidatePaste = () => {
    revision.current++;
    if (pending.current) setPending(false);
    setError(''); lifecycle.current.onInteraction?.();
  };
  useEffect(() => {
    mounted.current = true;
    const content = container.current;
    return () => {
      mounted.current = false; revision.current++;
      content?.querySelectorAll('input').forEach(input => { input.value = ''; });
      if (pending.current && lifecycle.current.isCurrent?.() !== false) lifecycle.current.onPastingChange?.(false);
      pending.current = false;
    };
  }, []);
  const paste = async () => {
    if (pending.current) return;
    const request = ++revision.current;
    const current = () => mounted.current && container.current?.isConnected && revision.current === request && lifecycle.current.isCurrent?.() !== false;
    setPending(true); setError(''); lifecycle.current.onInteraction?.();
    let text = '', words: string[] = [];
    try {
      const read = window.runtime?.ClipboardGetText;
      if (!read) throw new Error('clipboard unavailable');
      text = await read();
      if (!current()) return;
      if (typeof text !== 'string' || !inputWithinLimit(text)) {
        setError('Clipboard must contain a 12- or 24-word English seed phrase.'); return;
      }
      words = text.trim().split(/\s+/);
      if ((words.length !== 12 && words.length !== 24) || !words.every(word => /^[a-z]+$/.test(word))) {
        setError('Clipboard must contain a 12- or 24-word English seed phrase.'); return;
      }
      const nextCount = words.length as 12 | 24;
      // Commit the required number of empty inputs before filling them. Words
      // remain transient local values, never React state or persistent storage.
      clearWords();
      flushSync(() => setWordCount(nextCount));
      if (!current()) return;
      container.current?.querySelectorAll<HTMLInputElement>('input[data-seed-word]').forEach((input, index) => { input.value = words[index]; });
    } catch {
      if (current()) setError('Could not read the clipboard. Paste the words manually or try again.');
    } finally {
      text = ''; words.fill('');
      if (current()) setPending(false);
    }
  };
  return <div className="dialog-fields seed-import-fields" ref={container} onInput={invalidatePaste}>
    <label className="field"><span>{prompt.labels![0]}</span><input name="dialog-0" type="password" autoComplete="off" autoCorrect="off" autoCapitalize="none" spellCheck={false} maxLength={4096}/></label>
    <div className="seed-import-toolbar"><label className="field"><span>Seed phrase length</span><select name="seed-word-count" aria-label="Seed phrase length" value={wordCount} onChange={event => { invalidatePaste(); clearWords(); setWordCount(event.target.value === '24' ? 24 : 12); }}><option value="12">12 words</option><option value="24">24 words</option></select></label><button type="button" onClick={() => void paste()} disabled={pasting}>{pasting ? 'Reading clipboard…' : 'Paste from clipboard'}</button></div>
    <fieldset className="seed-word-fields"><legend>English seed phrase</legend><div className="seed-word-grid">{Array.from({ length: wordCount }, (_, index) => <label className="field seed-word-field" key={index}><span>{index + 1}.</span><input data-seed-word name={`seed-word-${index}`} aria-label={`Word ${index + 1}`} type="password" autoComplete="off" autoCorrect="off" autoCapitalize="none" spellCheck={false} maxLength={4096}/></label>)}</div></fieldset>
    <label className="field"><span>{prompt.labels![2]}</span><input name="dialog-2" type="password" autoComplete="off" autoCorrect="off" autoCapitalize="none" spellCheck={false} maxLength={4096}/></label>
    {error && <p className="dialog-error" role="alert">{error}</p>}
  </div>;
}
