/**
 * The `orchestrai-visual` spec: validation and the plain-text form.
 *
 * Schema: docs/VISUAL_REPLIES.md. Mirrors
 * agents-python/orchestration/unified/visual_spec.py; both are held to
 * backend-go/testdata/visual_reply_vectors.json. Change them together.
 * clients/acp-bridge/src/visual-spec.ts is a copy of this file (a package of
 * its own; a test there compares the two).
 */

export const VISUAL_LANG = 'orchestrai-visual';
export const VISUAL_VERSION = 1;
export const INVALID_TEXT = '(A visual in this reply could not be displayed.)';

export type ChartKind = 'bar' | 'line' | 'stacked_bar';
export type NodeStatus = 'existing' | 'new' | 'changed' | 'removed';
export type Cell = string | number | null;

interface CommonSpec {
  version: 1;
  title: string;
  description?: string;
  notes?: string[];
}
export interface ChartSpec extends CommonSpec {
  kind: ChartKind;
  unit?: string;
  categories: string[];
  series: { name: string; values: (number | null)[] }[];
}
export interface TableSpec extends CommonSpec {
  kind: 'table';
  columns: { label: string; unit?: string }[];
  rows: Cell[][];
}
export interface DiagramNode {
  id: string;
  label: string;
  detail?: string;
  group?: string;
  status?: NodeStatus;
}
export interface DiagramSpec extends CommonSpec {
  kind: 'diagram';
  nodes: DiagramNode[];
  edges?: { from: string; to: string; label?: string }[];
  groups?: { id: string; label: string }[];
}
export type VisualSpec = ChartSpec | TableSpec | DiagramSpec;

const CHART_KINDS = ['bar', 'line', 'stacked_bar'];
const STATUSES = ['existing', 'new', 'changed', 'removed'];
const MAX_JSON_CHARS = 20_000;
const MAX_LABEL = 80;
const MAX_UNIT = 12;

// Controls, line separators, zero-width, bidi, lone surrogates.
const BAD_CHARS =
  // eslint-disable-next-line no-control-regex
  /[\u0000-\u001f\u007f-\u009f\u200b-\u200f\u2028-\u202e\u2060-\u2069\ufeff\u{d800}-\u{dfff}]/u;
const ID_RE = /^[A-Za-z0-9_-]{1,40}$/;
const CURRENCY_RE = /^[A-Z]{3}$/;

export class SpecError extends Error {}

type Obj = Record<string, unknown>;

const has = (o: object, key: string) =>
  Object.prototype.hasOwnProperty.call(o, key);

function fail(message: string): never {
  throw new SpecError(message);
}

function obj(
  value: unknown,
  where: string,
  required: string[],
  optional: string[] = []
): Obj {
  if (!value || typeof value !== 'object' || Array.isArray(value)) {
    fail(`${where} must be an object`);
  }
  for (const key of required) {
    if (!has(value, key)) fail(`${where}.${key} is required`);
  }
  for (const key of Object.keys(value)) {
    if (!required.includes(key) && !optional.includes(key)) {
      fail(`${where} has an unknown field`);
    }
  }
  return value as Obj;
}

function text(value: unknown, where: string, limit: number): string {
  if (typeof value !== 'string' || !value.trim()) {
    fail(`${where} must be a non-empty string`);
  }
  if ([...value].length > limit) {
    fail(`${where} is longer than ${limit} characters`);
  }
  if (BAD_CHARS.test(value)) fail(`${where} contains control characters`);
  return value;
}

function list(
  value: unknown,
  where: string,
  low: number,
  high: number
): unknown[] {
  if (!Array.isArray(value) || value.length < low || value.length > high) {
    fail(`${where} must be a list of ${low} to ${high} items`);
  }
  return value;
}

function number(value: unknown, where: string): number | null {
  if (value === null) return null;
  if (typeof value !== 'number' || !Number.isFinite(value)) {
    fail(`${where} must be a number or null`);
  }
  const abs = Math.abs(value);
  if (abs > 1e15 || (value !== 0 && abs < 1e-6)) {
    fail(`${where} is out of range`);
  }
  return value;
}

function id(value: unknown, where: string): string {
  if (typeof value !== 'string' || !ID_RE.test(value)) {
    fail(`${where} must be an id of letters, digits, _ or -`);
  }
  return value;
}

function checkChart(spec: Obj): void {
  const categories = list(spec.categories, 'categories', 1, 60);
  categories.forEach((c, i) => text(c, `categories[${i}]`, MAX_LABEL));
  const names = new Set<string>();
  list(spec.series, 'series', 1, 6).forEach((raw, i) => {
    const series = obj(raw, `series[${i}]`, ['name', 'values']);
    const name = text(series.name, `series[${i}].name`, MAX_LABEL);
    if (names.has(name)) fail('series names must be unique');
    names.add(name);
    const values = series.values;
    if (!Array.isArray(values) || values.length !== categories.length) {
      fail(`series[${i}].values must have one value per category`);
    }
    values.forEach((v, j) => {
      const n = number(v, `series[${i}].values[${j}]`);
      if (spec.kind === 'stacked_bar' && n !== null && n < 0) {
        fail('stacked_bar values must not be negative');
      }
    });
  });
}

function checkTable(spec: Obj): void {
  const columns = list(spec.columns, 'columns', 1, 8);
  columns.forEach((raw, i) => {
    const column = obj(raw, `columns[${i}]`, ['label'], ['unit']);
    text(column.label, `columns[${i}].label`, MAX_LABEL);
    if (has(column, 'unit')) text(column.unit, `columns[${i}].unit`, MAX_UNIT);
  });
  list(spec.rows, 'rows', 1, 50).forEach((row, i) => {
    if (!Array.isArray(row) || row.length !== columns.length) {
      fail(`rows[${i}] must have one cell per column`);
    }
    row.forEach((cell, j) => {
      if (typeof cell === 'string') text(cell, `rows[${i}][${j}]`, 160);
      else number(cell, `rows[${i}][${j}]`);
    });
  });
}

function checkDiagram(spec: Obj): void {
  const groups = new Set<unknown>();
  const optionalList = (key: string, high: number) =>
    has(spec, key) ? list(spec[key], key, 0, high) : [];
  optionalList('groups', 8).forEach((raw, i) => {
    const group = obj(raw, `groups[${i}]`, ['id', 'label']);
    const gid = id(group.id, `groups[${i}].id`);
    if (groups.has(gid)) fail('group ids must be unique');
    groups.add(gid);
    text(group.label, `groups[${i}].label`, MAX_LABEL);
  });
  const nodes = new Set<unknown>();
  list(spec.nodes, 'nodes', 1, 30).forEach((raw, i) => {
    const node = obj(
      raw,
      `nodes[${i}]`,
      ['id', 'label'],
      ['detail', 'group', 'status']
    );
    const nid = id(node.id, `nodes[${i}].id`);
    if (nodes.has(nid)) fail('node ids must be unique');
    nodes.add(nid);
    text(node.label, `nodes[${i}].label`, MAX_LABEL);
    if (has(node, 'detail')) {
      text(node.detail, `nodes[${i}].detail`, MAX_LABEL);
    }
    if (has(node, 'group') && !groups.has(node.group)) {
      fail(`nodes[${i}].group is not a listed group`);
    }
    if (has(node, 'status') && !STATUSES.includes(node.status as string)) {
      fail(`nodes[${i}].status is not a known status`);
    }
  });
  optionalList('edges', 60).forEach((raw, i) => {
    const edge = obj(raw, `edges[${i}]`, ['from', 'to'], ['label']);
    for (const end of ['from', 'to']) {
      if (!nodes.has(edge[end])) fail(`edges[${i}].${end} is not a listed node`);
    }
    if (has(edge, 'label')) text(edge.label, `edges[${i}].label`, MAX_LABEL);
  });
}

/** The spec itself when it is valid, else throws SpecError. */
export function validateSpec(value: unknown): VisualSpec {
  if (!value || typeof value !== 'object' || Array.isArray(value)) {
    fail('the visual must be a JSON object');
  }
  const raw = value as Obj;
  if (raw.version !== VISUAL_VERSION) fail('unsupported version');
  const kind = raw.kind;
  const required = ['version', 'kind', 'title'];
  const common = ['description', 'notes'];
  const isChart = typeof kind === 'string' && CHART_KINDS.includes(kind);
  if (isChart) {
    obj(raw, 'visual', [...required, 'categories', 'series'], [
      ...common,
      'unit',
    ]);
  } else if (kind === 'table') {
    obj(raw, 'visual', [...required, 'columns', 'rows'], common);
  } else if (kind === 'diagram') {
    obj(raw, 'visual', [...required, 'nodes'], [...common, 'edges', 'groups']);
  } else {
    fail('unknown kind');
  }
  text(raw.title, 'title', 120);
  if (has(raw, 'description')) text(raw.description, 'description', 400);
  if (has(raw, 'unit')) text(raw.unit, 'unit', MAX_UNIT);
  if (has(raw, 'notes')) {
    list(raw.notes, 'notes', 0, 4).forEach((n, i) =>
      text(n, `notes[${i}]`, 200)
    );
  }
  if (isChart) checkChart(raw);
  else if (kind === 'table') checkTable(raw);
  else checkDiagram(raw);
  return raw as unknown as VisualSpec;
}

/** The validated spec of one block body, else throws SpecError. */
export function parseSpec(body: string): VisualSpec {
  if (body.length > MAX_JSON_CHARS * 2 || [...body].length > MAX_JSON_CHARS) {
    fail('the visual is too large');
  }
  let data: unknown;
  try {
    data = JSON.parse(body);
  } catch {
    fail('the visual is not valid JSON');
  }
  return validateSpec(data);
}

export const isCurrency = (unit?: string) => CURRENCY_RE.test(unit ?? '');

const SYMBOLS = new Map([
  ['USD', '$'],
  ['EUR', '€'],
  ['GBP', '£'],
]);

/** A cell as every client prints it. Unknown is words, never zero. */
export function formatValue(value: Cell, unit = ''): string {
  if (value === null) return isCurrency(unit) ? 'not estimated' : 'no data';
  if (typeof value === 'string') return value;
  const [whole = '', rawFraction = ''] = String(Math.abs(value)).split('.');
  const fraction =
    isCurrency(unit) && rawFraction ? rawFraction.padEnd(2, '0') : rawFraction;
  const digits =
    whole.replace(/\B(?=(\d{3})+$)/g, ',') + (fraction ? `.${fraction}` : '');
  const sign = value < 0 ? '-' : '';
  const symbol = SYMBOLS.get(unit);
  if (symbol) return `${sign}${symbol}${digits}`;
  if (unit === '%') return `${sign}${digits}%`;
  return unit ? `${sign}${digits} ${unit}` : `${sign}${digits}`;
}

/** Header and formatted rows of a chart or table spec. */
export function tableOf(spec: ChartSpec | TableSpec): {
  header: string[];
  rows: string[][];
} {
  if (spec.kind === 'table') {
    return {
      header: spec.columns.map(c => c.label),
      rows: spec.rows.map(row =>
        row.map((cell, j) => formatValue(cell, spec.columns[j]?.unit))
      ),
    };
  }
  return {
    header: ['Item', ...spec.series.map(s => s.name)],
    rows: spec.categories.map((label, i) => [
      label,
      ...spec.series.map(s => formatValue(s.values[i] ?? null, spec.unit)),
    ]),
  };
}

/** One line per node, then one per connection. */
export function diagramLines(spec: DiagramSpec): string[] {
  const groups = new Map((spec.groups ?? []).map(g => [g.id, g.label]));
  const labels = new Map(spec.nodes.map(n => [n.id, n.label]));
  return [
    ...spec.nodes.map(
      n =>
        n.label +
        (n.detail ? `: ${n.detail}` : '') +
        (n.group ? ` [${groups.get(n.group)}]` : '') +
        (n.status ? ` (${n.status})` : '')
    ),
    ...(spec.edges ?? []).map(
      e =>
        `${labels.get(e.from)} -> ${labels.get(e.to)}` +
        (e.label ? `: ${e.label}` : '')
    ),
  ];
}

/** Compact text of a valid spec: a table, or the parts of a diagram. */
export function specText(spec: VisualSpec): string {
  const lines = [spec.title];
  if (spec.description) lines.push(spec.description);
  if (spec.kind === 'diagram') {
    lines.push(...diagramLines(spec).map(l => `- ${l}`));
  } else {
    const { header, rows } = tableOf(spec);
    const all = [header, ...rows];
    const size = (s: string) => [...s].length;
    const widths = header.map((_, i) => Math.max(...all.map(r => size(r[i] ?? ''))));
    all.forEach((row, n) => {
      lines.push(
        row
          .map((c, i) => c + ' '.repeat((widths[i] ?? 0) - size(c)))
          .join(' | ')
          .trimEnd()
      );
      if (n === 0) lines.push(widths.map(w => '-'.repeat(w)).join('-+-'));
    });
  }
  lines.push(...(spec.notes ?? []).map(n => `Note: ${n}`));
  // Backticks would close the code fence the text is shown in.
  return lines.join('\n').replace(/`/g, "'");
}

const VISUAL_BLOCK = /^```orchestrai-visual[ \t]*\n([\s\S]*?)\n```[ \t]*$/gm;

/** `text` with every visual block replaced by its text form (or, for a one-line
 *  preview, its title), so the JSON never shows where charts are not drawn. */
export function visualsAsText(
  text: string,
  form: 'text' | 'title' = 'text'
): string {
  if (!text.includes(VISUAL_LANG)) return text;
  return text.replace(VISUAL_BLOCK, (_block, body: string) => {
    try {
      const spec = parseSpec(body);
      return form === 'title'
        ? spec.title
        : '```text\n' + specText(spec) + '\n```';
    } catch {
      return '';
    }
  });
}
