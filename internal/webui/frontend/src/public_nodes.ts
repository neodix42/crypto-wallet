import type { Node } from './types';

// Public snapshots are immutable JSON. Retain unchanged rendered subtrees while
// balance/status observations arrive, including their focused draft controls.
export function samePublicNode(a: Node, b: Node): boolean {
  if (a === b) return true;
  if (a.Kind !== b.Kind || a.ID !== b.ID || a.Text !== b.Text || a.Value !== b.Value ||
      a.Tooltip !== b.Tooltip || a.Disabled !== b.Disabled || a.Error !== b.Error || a.InputMode !== b.InputMode) return false;
  const beforeOptions = a.Options || [], afterOptions = b.Options || [];
  if (beforeOptions.length !== afterOptions.length || beforeOptions.some((option, index) => option.ID !== afterOptions[index].ID || option.Text !== afterOptions[index].Text)) return false;
  const beforeChildren = a.Children || [], afterChildren = b.Children || [];
  return beforeChildren.length === afterChildren.length && beforeChildren.every((child, index) => samePublicNode(child, afterChildren[index]));
}
