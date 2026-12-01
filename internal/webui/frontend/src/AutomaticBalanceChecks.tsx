import { useId, useState } from 'react';
import type { Node } from './types';

const labels = (row: Node, count: number): boolean => row.Kind === 'row' && row.Children?.length === count && row.Children.every(cell => cell.Kind === 'label' && !cell.Children?.length && !cell.Options?.length);

export function isAutomaticBalanceChecks(node: Node): boolean {
  const [heading, description, ...checks] = node.Children || [];
  if (node.ID !== 'bybitAutomaticBalanceChecks' || heading?.Kind !== 'heading' || description?.Kind !== 'label' || !checks.length || checks.length > 4) return false;
  const stages = new Set<string>();
  return checks.every(check => {
    if (check.Kind !== 'column' || !/^automaticBalanceCheck\/[1245]$/.test(check.ID) || stages.has(check.ID)) return false;
    stages.add(check.ID);
    const [metadata, header, funding, unified, ...details] = check.Children || [];
    return !!metadata && !!header && !!funding && !!unified
      && metadata.ID === check.ID.replace('automaticBalanceCheck/', 'automaticBalanceHeading/') && labels(metadata, 3)
      && labels(header, 3) && header.Children!.every((cell, index) => cell.Text === ['Account', 'Before', 'After'][index])
      && labels(funding, 3) && funding.Children![0].Text === 'Funding'
      && labels(unified, 3) && unified.Children![0].Text === 'Unified'
      && details.every(detail => detail.Kind === 'label' && !detail.Children?.length && !detail.Options?.length);
  });
}

// Disclosure affects only local presentation. It emits no wallet event and
// never turns balance observations into authority to advance an operation.
export function AutomaticBalanceChecks({ node }: { node: Node }) {
  const [expanded, setExpanded] = useState(false), contentID = useId();
  const [, description, ...checks] = node.Children!;
  return <section className="automatic-balance-checks">
    <button type="button" className="automatic-balance-toggle" aria-expanded={expanded} aria-controls={contentID} onClick={() => setExpanded(value => !value)}>
      <svg viewBox="0 0 20 20" fill="none" aria-hidden="true"><path d={expanded ? 'm5 7 5 5 5-5' : 'm7 5 5 5-5 5'} stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round"/></svg>
      <span>{node.Text}</span><span className="automatic-balance-count">{checks.length} {checks.length === 1 ? 'stage' : 'stages'}</span>
    </button>
    <div id={contentID} hidden={!expanded}>{expanded && <>
      <p className="automatic-balance-note">{description.Text}</p>
      <div className="automatic-balance-table-wrap" role="region" aria-label={node.Text} tabIndex={0}>
        <table className="automatic-balance-table" aria-label="Original operation balance comparisons">
          <thead><tr><th scope="col" rowSpan={2}>Stage</th><th scope="col" rowSpan={2}>Asset</th><th scope="colgroup" colSpan={2}>Funding</th><th scope="colgroup" colSpan={2}>Unified</th><th scope="col" rowSpan={2}>Status</th></tr><tr>{['Funding', 'Unified'].flatMap(account => ['Before', 'After'].map(time => <th key={account + time} scope="col">{time}</th>))}</tr></thead>
          {checks.map(check => {
            const [metadata, , funding, unified, ...details] = check.Children!, [stage, coin, state] = metadata.Children!;
            return <tbody key={check.ID}><tr><th scope="row">{stage.Text}</th><td>{coin.Text}</td>{[...funding.Children!.slice(1), ...unified.Children!.slice(1)].map((cell, index) => <td key={index} className="automatic-balance-amount">{cell.Text}</td>)}<td>{state.Text}</td></tr>
              {details.some(detail => detail.Text) && <tr className="automatic-balance-details"><td colSpan={7}>{details.filter(detail => detail.Text).map((detail, index) => <span key={index}>{detail.Text}</span>)}</td></tr>}
            </tbody>;
          })}
        </table>
      </div>
    </>}</div>
  </section>;
}
