/**
 * Charts and diagrams in agent replies, as text. Editors speaking ACP show
 * Markdown, not our visuals, so an `orchestrai-visual` block becomes a compact
 * table inside a plain code fence, never raw JSON.
 */
import { INVALID_TEXT, VISUAL_LANG, parseSpec, specText } from './visual-spec.js';

const OPEN_RE = new RegExp(`^ {0,3}\`{3,}${VISUAL_LANG}[ \\t\\r]*$`);
const CLOSE_RE = /^ {0,3}`{3,}[ \t\r]*$/;
/** An unfinished line that may still become an opening fence. */
const MAYBE_RE = /^ {0,3}(`*|`{3,}[a-z-]*[ \t\r]*)$/;

function blockText(body: string): string {
  try {
    return `\`\`\`\n${specText(parseSpec(body))}\n\`\`\``;
  } catch {
    return INVALID_TEXT;
  }
}

/** Streaming form: holds back only a possible fence line and the block. */
export class VisualTextFilter {
  private pending = '';
  private midLine = false;
  private body: string[] | null = null;

  /** The text that can be shown now. */
  write(chunk: string): string {
    this.pending += chunk;
    let out = '';
    let at = this.pending.indexOf('\n');
    while (at >= 0) {
      const line = this.pending.slice(0, at);
      this.pending = this.pending.slice(at + 1);
      out += this.line(line, '\n');
      at = this.pending.indexOf('\n');
    }
    if (this.pending && !this.body && (this.midLine || !MAYBE_RE.test(this.pending))) {
      out += this.pending;
      this.pending = '';
      this.midLine = true;
    }
    return out;
  }

  /** The rest; a block that never closed cannot be shown. */
  end(): string {
    let out = '';
    if (this.pending) {
      const line = this.pending;
      this.pending = '';
      out = this.line(line, '');
    }
    if (this.body) out += INVALID_TEXT;
    this.body = null;
    this.midLine = false;
    return out;
  }

  private line(line: string, end: string): string {
    const start = !this.midLine;
    this.midLine = false;
    if (this.body) {
      if (!CLOSE_RE.test(line)) {
        this.body.push(line);
        return '';
      }
      const shown = blockText(this.body.join('\n'));
      this.body = null;
      return shown + end;
    }
    if (start && OPEN_RE.test(line)) {
      this.body = [];
      return '';
    }
    return line + end;
  }
}

export function visualsToText(text: string): string {
  if (!text.includes(VISUAL_LANG)) return text;
  const filter = new VisualTextFilter();
  return filter.write(text) + filter.end();
}
