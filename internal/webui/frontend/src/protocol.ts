import type { Appearance, ErrorNotice, Node, Prompt, View } from './types';

const kinds = new Set(['label', 'heading', 'separator', 'row', 'column', 'button', 'entry', 'combo', 'check', 'address', 'transactionTable', 'explorer']);
const transactionCells = ['label', 'address', 'address', 'label', 'explorer', 'label', 'label'];
const encoder = new TextEncoder();
export function boundedText(value: unknown, max: number, empty = true): value is string {
  return typeof value === 'string' && (empty || value.length > 0) && !value.includes('\0') && encoder.encode(value).length <= max;
}
function object(value: unknown): value is Record<string, unknown> { return !!value && typeof value === 'object' && !Array.isArray(value); }
function list(value: unknown, max: number): value is unknown[] | null { return value === null || Array.isArray(value) && value.length <= max; }
export function validAppearance(value: unknown): value is Appearance {
  return object(value) && Object.keys(value).length === 2 && (value.theme === 'light' || value.theme === 'dark') && Number.isInteger(value.fontSize) && Number(value.fontSize) >= 14 && Number(value.fontSize) <= 24 && Number(value.fontSize) % 2 === 0;
}
export function applyAppearance(value?: Appearance): void {
  const appearance = validAppearance(value) ? value : { theme: 'light', fontSize: 18 };
  document.documentElement.dataset.theme = appearance.theme;
  document.documentElement.dataset.fontSize = String(appearance.fontSize);
}
function accountGroup(value: unknown): value is string {
  return typeof value === 'string' && /^group\/(?:0|[1-9][0-9]{0,9})$/.test(value) && Number(value.slice(6)) <= 4294967295;
}
function walletRoot(value: unknown): value is string {
  if (typeof value !== 'string' || !/^root\/(?:0|[1-9][0-9]{0,9})$/.test(value)) return false;
  const root = Number(value.slice(5));
  return root === 0 || root >= 2147483648 && root < 2147483668;
}
export function validErrorNotice(value: unknown): value is ErrorNotice {
  return object(value) && Object.keys(value).length === 5 && boundedText(value.ID, 64, false) && boundedText(value.Title, 256, false) && boundedText(value.Operation, 256) && boundedText(value.Code, 80, false) && boundedText(value.Message, 8192, false);
}
export function validView(value: unknown): value is View {
  if (object(value) && value.ErrorNotice !== undefined && value.ErrorNotice !== null && !validErrorNotice(value.ErrorNotice)) return false;
  if (object(value) && value.AccountGroupID !== undefined && value.AccountGroupID !== '' && !accountGroup(value.AccountGroupID)) return false;
  if (object(value) && value.Appearance !== undefined && !validAppearance(value.Appearance)) return false;
  if (!object(value) || !boundedText(value.Title, 256) || !boundedText(value.Status, 65536) || !boundedText(value.Active, 256) || !Number.isSafeInteger(value.StatusRevision) || Number(value.StatusRevision) < 0 || !list(value.Pages, 1000)) return false;
  let remaining = 20000;
  function nodes(values: unknown[] | null, depth: number): boolean {
    if (depth > 32 || !list(values, 20000)) return false;
    return (values || []).every(n => {
      if (--remaining < 0 || !object(n) || !kinds.has(String(n.Kind)) || !boundedText(n.ID, 256) || !boundedText(n.Text, 65536) || !boundedText(n.Tooltip, 65536) || !boundedText(n.Value, 4096) || typeof n.Disabled !== 'boolean' || !list(n.Options, 10000) || !list(n.Children, 20000)) return false;
      if (n.Error !== undefined && (!boundedText(n.Error, 1024) || n.Error !== '' && n.Kind !== 'entry')) return false;
      if (n.InputMode !== undefined && n.InputMode !== '' && (n.Kind !== 'entry' || n.InputMode !== 'decimal')) return false;
      if (n.Kind === 'entry' && /password|phrase|mnemonic|secret|apikey|api_key|credential|passphrase/i.test(n.ID)) return false;
      if (n.Kind === 'transactionTable' && !validTransactionRows(n.Children as Node[] | null)) return false;
      return (n.Options || []).every(option => object(option) && boundedText(option.ID, 4096) && boundedText(option.Text, 4096)) && nodes(n.Children, depth + 1);
    });
  }
  if (value.HeaderActions !== undefined) {
    if (!list(value.HeaderActions, 16) || !nodes(value.HeaderActions, 0)) return false;
    const headerIDs = new Set<string>();
    for (const action of value.HeaderActions || []) {
      if (!object(action) || action.Kind !== 'button' || !boundedText(action.ID, 256, false) || headerIDs.has(action.ID) || action.ID === 'nearIntents' && action.Text !== 'Near intents' || action.Value !== '' || (action.Children as unknown[] | null)?.length || (action.Options as unknown[] | null)?.length) return false;
      headerIDs.add(action.ID);
    }
  }
  const seen = new Set<string>();
  const pagesValid = (value.Pages || []).every(page => {
    if (!object(page) || !boundedText(page.ID, 256, false) || seen.has(page.ID) || !boundedText(page.Title, 256) || !list(page.Nodes, 20000) || !nodes(page.Nodes, 0)) return false;
    if (String(page.ID).startsWith('root/') && !walletRoot(page.ID)) return false;
    if (page.ParentID !== undefined && page.ParentID !== '' && !(String(page.ID).startsWith('wallet/') && accountGroup(page.ParentID) || accountGroup(page.ID) && walletRoot(page.ParentID))) return false;
    seen.add(page.ID); return true;
  });
  return pagesValid && (value.AccountGroupID === undefined || value.AccountGroupID === '' || accountGroup(value.AccountGroupID) && seen.has(value.AccountGroupID));
}
function validTransactionRows(rows: Node[] | null): boolean {
  return (rows || []).every(row => object(row) && row.Kind === 'row' && Array.isArray(row.Children) && row.Children.length === transactionCells.length && row.Children.every((cell, index) => object(cell) && cell.Kind === transactionCells[index] && (cell.Children === null || Array.isArray(cell.Children) && cell.Children.length === 0)));
}
export function isWalletRow(node: Node): boolean {
  if (node.Kind !== 'row' || !node.ID.startsWith('open/')) return false;
  const cells = node.Children || [];
  return cells.length === 4 && cells[2].Kind === 'address' || cells.length === 5 && cells[2].Kind === 'label' && cells[2].ID === 'usdBalance/' + node.ID.slice('open/'.length) && cells[3].Kind === 'address' && cells[4].Kind === 'row';
}
export function isAssetTable(node: Node): boolean {
  return node.Kind === 'column' && node.ID.startsWith('walletAssets/') && Array.isArray(node.Children) && node.Children.length > 0 && node.Children.every(row => row.Kind === 'row' && row.ID.startsWith('walletAsset/') && row.Children?.length === 3 && row.Children[0].Kind === 'button' && row.Children[1].Kind === 'label' && row.Children[2].Kind === 'label');
}
export function validPrompt(value: unknown): value is Prompt {
  if (!object(value) || typeof value.id !== 'string' || !/^[a-f0-9]{32}$/.test(value.id) || !boundedText(value.title, 256, false)) return false;
  let fields = ['id', 'kind', 'title'];
  if (Object.hasOwn(value, 'appearance')) {
    if (!validAppearance(value.appearance)) return false;
    fields.push('appearance');
  }
  switch (value.kind) {
    case 'input': case 'publicInput':
      fields = fields.concat('labels');
      if (!Array.isArray(value.labels) || value.labels.length < 1 || value.labels.length > 8 || !value.labels.every(v => boundedText(v, 256, false))) return false;
      break;
    case 'recovery': case 'recoveryBackup':
      fields = fields.concat('phrase');
      if (!boundedText(value.phrase, 512, false) || !/^[a-z]+(?: [a-z]+)*$/.test(value.phrase) || ![12, 15, 18, 21, 24].includes(value.phrase.split(' ').length)) return false;
      break;
    case 'receive':
      fields = fields.concat('summary', 'address', 'png');
      if (!boundedText(value.address, 512, false) || !boundedText(value.png, 349528, false) || !/^iVBORw0KGgo[A-Za-z0-9+/]*={0,2}$/.test(value.png)) return false;
      if (!boundedText(value.summary, 65536)) return false;
      break;
    case 'confirm': case 'notice':
      fields = fields.concat('summary');
      if (!boundedText(value.summary, 65536)) return false;
      break;
    case 'pending': {
      fields = fields.concat('summary', 'choices');
      if (!boundedText(value.summary, 65536) || !Array.isArray(value.choices) || value.choices.length < 1 || value.choices.length > 18) return false;
      const ids = new Set<string>();
      for (const choice of value.choices) {
        if (!object(choice) || Object.keys(choice).length !== 3 || typeof choice.id !== 'string' || !/^[a-f0-9]{32}$/.test(choice.id) || ids.has(choice.id) || !boundedText(choice.label, 512, false) || !boundedText(choice.summary, 16384)) return false;
        ids.add(choice.id);
      }
      break;
    }
    default: return false;
  }
  return Object.keys(value).length === fields.length && fields.every(field => Object.hasOwn(value, field));
}
export function inputWithinLimit(value: string): boolean { return boundedText(value, 4096); }
export function phraseWords(prompt: Prompt): string[] { return prompt.kind === 'recovery' || prompt.kind === 'recoveryBackup' ? (prompt.phrase || '').split(' ') : []; }
