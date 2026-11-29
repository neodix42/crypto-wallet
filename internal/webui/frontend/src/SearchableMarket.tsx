import { useEffect, useId, useLayoutEffect, useRef, useState, type KeyboardEvent } from 'react';
import { inputWithinLimit } from './protocol';
import type { Node, Option } from './types';

type Emit = (id: string, value?: string) => void;
const sameOptions = (before: Option[], after: Option[]) => before.length === after.length && before.every((option, index) => option.ID === after[index].ID && option.Text === after[index].Text);
const validOptions = (options: Option[]) => options.length <= 10000 && new Set(options.map(option => option.ID)).size === options.length && options.every(option => !!option.ID);
function matches(option: Option, query: string): boolean {
  const text = (option.Text + ' ' + option.ID).toLocaleLowerCase();
  return query.toLocaleLowerCase().trim().split(/[\s/·:]+/).filter(Boolean).every(word => text.includes(word));
}

// Search labels are local presentation only. A choice emits exactly one current
// opaque Go-authored option ID; query text never becomes an instrument or order.
export function SearchableMarket({ node, emit }: { node: Node; emit: Emit }) {
  const options = node.Options || [];
  const valid = validOptions(options);
  const choices = valid ? options : [], selected = choices.find(option => option.ID === node.Value);
  const [open, setOpen] = useState(false), [query, setQuery] = useState(''), [activeID, setActiveID] = useState('');
  const [position, setPosition] = useState({ left: 16, top: 16, width: 320, maxHeight: 360, transform: 'none' });
  const input = useRef<HTMLInputElement>(null), container = useRef<HTMLDivElement>(null), popup = useRef<HTMLDivElement>(null), current = useRef(node), requested = useRef('');
  const previous = useRef({ id: node.ID, value: node.Value, options });
  current.current = node;
  const listID = useId(), selectedID = useId(), filtered = choices.filter(option => matches(option, query));
  const activeIndex = filtered.findIndex(option => option.ID === activeID);
  const optionID = (index: number) => `${listID}-${index}`;
  const close = () => { setOpen(false); setQuery(''); setActiveID(''); };
  const show = () => {
    if (current.current.Disabled || !valid) return;
    const bounds = input.current?.getBoundingClientRect();
    if (bounds) {
      const width = Math.min(Math.max(bounds.width, 320), Math.max(0, window.innerWidth - 32)), height = Math.min(360, window.innerHeight * .6);
      const below = window.innerHeight - bounds.bottom >= Math.min(200, height) || bounds.top < window.innerHeight / 2;
      const top = below ? bounds.bottom + 4 : bounds.top - 4;
      setPosition({ left: Math.max(16, Math.min(bounds.left, window.innerWidth - width - 16)), top, width, maxHeight: Math.max(0, Math.min(height, below ? window.innerHeight - top - 16 : top - 16)), transform: below ? 'none' : 'translateY(-100%)' });
    }
    setOpen(true);
  };
  useLayoutEffect(() => {
    if (previous.current.id !== node.ID || node.Disabled || !valid) {
      requested.current = ''; close();
    } else {
      // An async catalogue replacement cannot silently highlight a different
      // market under Enter. Identical observation snapshots keep the query.
      if (!sameOptions(previous.current.options, options)) setActiveID('');
      if (requested.current === node.Value || requested.current && !choices.some(option => option.ID === requested.current)) requested.current = '';
    }
    previous.current = { id: node.ID, value: node.Value, options };
  }, [node.ID, node.Value, node.Disabled, options, valid]);
  useEffect(() => {
    if (!open) return;
    const outside = (event: PointerEvent) => { if (event.target instanceof window.Node && !container.current?.contains(event.target)) close(); };
    const moved = (event: Event) => { if (!(event.target instanceof window.Node) || !popup.current?.contains(event.target)) close(); };
    document.addEventListener('pointerdown', outside); document.addEventListener('scroll', moved, true); window.addEventListener('resize', close);
    return () => { document.removeEventListener('pointerdown', outside); document.removeEventListener('scroll', moved, true); window.removeEventListener('resize', close); };
  }, [open]);
  useEffect(() => {
    if (open && activeIndex >= 0) document.getElementById(optionID(activeIndex))?.scrollIntoView?.({ block: 'nearest' });
  }, [open, activeID, activeIndex]);
  const pick = (presented: Option) => {
    const latest = current.current, latestOptions = latest.Options || [];
    if (latest.Disabled || latest.ID !== node.ID || !validOptions(latestOptions) || !latestOptions.some(option => option.ID === presented.ID && option.Text === presented.Text)) return;
    close();
    if (presented.ID !== latest.Value || requested.current && requested.current !== presented.ID) {
      requested.current = presented.ID;
      emit(latest.ID, presented.ID);
    }
  };
  const edit = (value: string) => {
    if (!inputWithinLimit(value)) { if (input.current) input.current.value = open ? query : selected?.Text || ''; return; }
    show(); setQuery(value); setActiveID(choices.find(option => matches(option, value))?.ID || '');
  };
  const keyboard = (event: KeyboardEvent<HTMLInputElement>) => {
    if (event.key === 'Escape') { if (open) { event.preventDefault(); event.stopPropagation(); close(); } return; }
    if (event.key === 'Tab') { close(); return; }
    if (event.key === 'Enter') {
      event.preventDefault(); event.stopPropagation();
      if (open && activeIndex >= 0) pick(filtered[activeIndex]); else show();
      return;
    }
    if (!['ArrowDown', 'ArrowUp', 'PageDown', 'PageUp'].includes(event.key) || event.ctrlKey || event.metaKey) return;
    event.preventDefault(); event.stopPropagation(); show();
    const offset = event.key === 'PageDown' ? 10 : event.key === 'PageUp' ? -10 : event.key === 'ArrowDown' ? 1 : -1;
    const index = activeIndex < 0 ? offset > 0 ? 0 : filtered.length - 1 : Math.max(0, Math.min(filtered.length - 1, activeIndex + offset));
    setActiveID(filtered[index]?.ID || '');
  };
  const unavailable = !valid || !!node.Value && !selected;
  return <div className="field searchable-market" ref={container} title={node.Tooltip} onBlur={event => { if (!(event.relatedTarget instanceof window.Node) || !container.current?.contains(event.relatedTarget)) close(); }}>
    <label htmlFor={'wallet-' + node.ID}>{node.Text}</label>
    <div className="searchable-market-control"><input ref={input} id={'wallet-' + node.ID} role="combobox" aria-autocomplete="list" aria-expanded={open} aria-controls={open ? listID : undefined} aria-activedescendant={open && activeIndex >= 0 ? optionID(activeIndex) : undefined} aria-describedby={selectedID} aria-invalid={unavailable || undefined} value={open ? query : selected?.Text || ''} disabled={node.Disabled || !valid} autoComplete="off" spellCheck={false} maxLength={4096} placeholder={unavailable ? 'Selected market unavailable' : 'Search Spot markets'} onFocus={show} onChange={event => edit(event.target.value)} onKeyDown={keyboard}/><span aria-hidden="true" className="searchable-market-arrow">⌄</span></div>
    <span className="sr-only" id={selectedID}>{selected ? `Selected market: ${selected.Text}` : unavailable ? 'Market list or selected market unavailable. Refresh Spot markets.' : 'No market selected. Search and choose an exact market and Buy or Sell direction.'}</span>
    {open && <div className="searchable-market-popup" style={position} ref={popup}><ul id={listID} role="listbox" aria-label={node.Text}>{filtered.map((option, index) => <li key={option.ID} id={optionID(index)} role="option" aria-selected={option.ID === node.Value} className={option.ID === activeID ? 'active' : ''} onMouseDown={event => event.preventDefault()} onMouseMove={() => setActiveID(option.ID)} onClick={() => pick(option)}>{option.Text}</li>)}</ul><p className="searchable-market-count" role="status">{!choices.length ? 'Spot markets are not loaded. Refresh Spot markets.' : filtered.length ? `${filtered.length} ${query.trim() ? 'matching Spot markets' : 'Spot markets'}` : 'No markets match your search.'}</p></div>}
  </div>;
}
