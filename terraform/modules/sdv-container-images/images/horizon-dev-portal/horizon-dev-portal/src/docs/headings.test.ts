// Copyright (c) 2026 Accenture, All Rights Reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//         http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
//
// @vitest-environment jsdom
import { describe, expect, it } from 'vitest';
import { documentTitle, extractHeadings, plainHeadingText } from './headings';

describe('plainHeadingText', () => {
  it('strips markdown formatting, links, code spans, and inline HTML', () => {
    expect(plainHeadingText('**Bold** _italic_ `code` [Link](https://example.com)')).toBe(
      'Bold italic code Link'
    );
    expect(plainHeadingText('<span>Hello &amp; Welcome</span>')).toBe('Hello & Welcome');
  });
});

describe('extractHeadings', () => {
  it('extracts ATX headings, ignores fenced code blocks, and deduplicates slugs', () => {
    const md = [
      '# Main Title',
      '',
      '```markdown',
      '## Ignored Inside Fence',
      '```',
      '',
      '## Setup',
      '### Setup',
      '## Trailing Hashes ##',
    ].join('\n');

    expect(extractHeadings(md)).toEqual([
      { depth: 1, text: 'Main Title', id: 'main-title' },
      { depth: 2, text: 'Setup', id: 'setup' },
      { depth: 3, text: 'Setup', id: 'setup-1' },
      { depth: 2, text: 'Trailing Hashes', id: 'trailing-hashes' },
    ]);
  });

  it('extracts single-line and multi-line HTML headings and preserves explicit ids', () => {
    const md = [
      '<h2 id="custom-id">Custom Section</h2>',
      '<h3 class="sub">',
      '  Multi-line Heading',
      '</h3>',
    ].join('\n');

    expect(extractHeadings(md)).toEqual([
      { depth: 2, text: 'Custom Section', id: 'custom-id' },
      { depth: 3, text: 'Multi-line Heading', id: 'multi-line-heading' },
    ]);
  });
});

describe('documentTitle', () => {
  it('returns the first level-1 heading or the fallback', () => {
    expect(
      documentTitle(
        [
          { depth: 2, text: 'Sub', id: 'sub' },
          { depth: 1, text: 'Guide Title', id: 'guide-title' },
        ],
        'fallback.md'
      )
    ).toBe('Guide Title');

    expect(documentTitle([{ depth: 2, text: 'Sub', id: 'sub' }], 'fallback.md')).toBe(
      'fallback.md'
    );
  });
});
