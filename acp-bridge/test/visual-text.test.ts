import assert from 'node:assert/strict';
import { existsSync, readFileSync } from 'node:fs';
import { describe, it } from 'node:test';
import { messageToUpdates } from '../src/render.js';
import { VisualTextFilter, visualsToText } from '../src/visual-text.js';

const root = new URL('../../../', import.meta.url);
const read = (path: string) => readFileSync(new URL(path, root), 'utf8');
const vectorsPath = 'backend-go/testdata/visual_reply_vectors.json';
// The public repository publishes this package without the shared test data.
const skip = existsSync(new URL(vectorsPath, root)) ? false : 'shared vectors not in this checkout';
const vectors = (skip ? { degrade: [] } : JSON.parse(read(vectorsPath))) as {
  degrade: { name: string; in: string; fenced: string }[];
};

describe('visual replies as text', () => {
  for (const v of vectors.degrade) {
    it(v.name, () => {
      assert.equal(visualsToText(v.in), v.fenced);
      for (const size of [1, 3, 7]) {
        const filter = new VisualTextFilter();
        let out = '';
        for (let i = 0; i < v.in.length; i += size) out += filter.write(v.in.slice(i, i + size));
        assert.equal(out + filter.end(), v.fenced);
      }
    });
  }

  it('does not delay ordinary text', () => {
    const filter = new VisualTextFilter();
    assert.equal(filter.write('Hello `code`') + filter.write(' and'), 'Hello `code` and');
  });

  it('applies to replayed messages', { skip }, () => {
    const ctx = { myUserId: 'u', names: new Map<string, string>(), webUrl: 'https://x', projectId: 'p', conversationId: 'c' };
    const message = { id: 'm', role: 'assistant', content: vectors.degrade[1]!.in, metadata: {} };
    const shown = JSON.stringify(messageToUpdates(message as never, ctx as never));
    assert.match(shown, /not estimated/);
    assert.doesNotMatch(shown, /orchestrai-visual/);
  });

  it('uses the same spec as the web app', { skip }, () => {
    assert.equal(read('clients/acp-bridge/src/visual-spec.ts'), read('web-qwik/src/lib/visual-spec.ts'));
  });
});
