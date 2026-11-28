import { useEffect, useId, useRef, useState } from 'react';
import { InfoIcon, SettingsIcon } from './icons';
import type { Node } from './types';

const states = { idle: 'Not checked', loading: 'Updating', ready: 'Up to date', error: 'Unavailable' };

// These are public read observations. Tooltip interaction stays local and
// never dispatches a retry, approval, activity pulse or economic action.
export function ObservationStatus({ node }: { node: Node }) {
  const state = Object.hasOwn(states, node.Value) ? node.Value as keyof typeof states : 'error';
  const label = node.Text || 'Background status', detail = node.Tooltip || `${label}: ${states[state]}.`;
  const [hovered, setHovered] = useState(false), [focused, setFocused] = useState(false), [pinned, setPinned] = useState(false), [dismissed, setDismissed] = useState(false);
  const [position, setPosition] = useState({ left: 16, top: 16, maxHeight: 320, transform: 'none' });
  const container = useRef<HTMLSpanElement>(null), button = useRef<HTMLButtonElement>(null), tooltipID = useId();
  const open = (hovered || focused || pinned) && !dismissed;
  const close = () => { setPinned(false); setDismissed(true); };
  const show = () => {
    const bounds = container.current?.getBoundingClientRect();
    if (bounds) {
      const width = Math.min(520, Math.max(0, window.innerWidth - 32)), height = Math.min(320, window.innerHeight * .6);
      const below = window.innerHeight - bounds.bottom >= Math.min(176, height) || bounds.top < window.innerHeight / 2;
      const top = below ? bounds.bottom + 6 : bounds.top - 6;
      setPosition({ left: Math.max(16, Math.min(bounds.left, window.innerWidth - width - 16)), top, maxHeight: Math.max(0, Math.min(height, below ? window.innerHeight - top - 16 : top - 16)), transform: below ? 'none' : 'translateY(-100%)' });
    }
    setDismissed(false);
  };
  useEffect(() => {
    if (!open) return;
    const outside = (event: PointerEvent) => { if (event.target instanceof window.Node && !container.current?.contains(event.target)) close(); };
    const escape = (event: KeyboardEvent) => { if (event.key === 'Escape') { button.current?.focus(); close(); } };
    const moved = (event: Event) => { if (!(event.target instanceof window.Node) || !container.current?.contains(event.target)) close(); };
    document.addEventListener('pointerdown', outside); document.addEventListener('keydown', escape); document.addEventListener('scroll', moved, true); window.addEventListener('resize', close);
    return () => { document.removeEventListener('pointerdown', outside); document.removeEventListener('keydown', escape); document.removeEventListener('scroll', moved, true); window.removeEventListener('resize', close); };
  }, [open]);
  return <span className={`observation-status ${state}`} data-observation={node.ID} ref={container} onMouseEnter={() => { show(); setHovered(true); }} onMouseLeave={() => setHovered(false)} onFocus={() => { show(); setFocused(true); }} onBlur={event => { if (!(event.relatedTarget instanceof window.Node) || !container.current?.contains(event.relatedTarget)) setFocused(false); }}>
    <span className="sr-only" role="status" aria-live="polite" aria-atomic="true">{label}: {states[state]}</span>
    <button type="button" className="observation-status-box" ref={button} aria-label={`${label}: ${states[state]}`} aria-expanded={open} aria-controls={open ? tooltipID : undefined} aria-describedby={open ? tooltipID : undefined} onClick={() => { if (pinned) close(); else { show(); setPinned(true); } }}>
      <span className="observation-gear" aria-hidden="true"><SettingsIcon/></span><span className="observation-state-mark" aria-hidden="true">{state === 'error' ? <InfoIcon/> : state === 'ready' ? '✓' : null}</span>
    </button>
    {open && <span className="observation-tooltip" style={position} role="tooltip" id={tooltipID}>{detail}</span>}
  </span>;
}
